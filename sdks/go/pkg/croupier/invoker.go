// Package croupier provides a Go SDK for Croupier game function registration and execution.
package croupier

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	sdkv1 "github.com/cuihairu/croupier/sdks/go/pkg/pb/croupier/sdk/v1"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"google.golang.org/protobuf/proto"

	"github.com/cuihairu/croupier/sdks/go/pkg/croupier/protocol"
	"github.com/cuihairu/croupier/sdks/go/pkg/croupier/transport"
)

// tcpInvoker implements Invoker using TCP transport
type tcpInvoker struct {
	config *InvokerConfig
	client *transport.TCPClient
	mu     sync.RWMutex

	// Function schemas for validation
	schemas map[string]map[string]interface{}

	// Connection state
	connected bool

	// Reconnection state
	isReconnecting      bool
	reconnectAttempts   int
	reconnectCancelCtx  context.CancelFunc
	reconnectCancelFlag bool
}

// NewInvoker creates the independent L3 Server HTTP invoker.
//
// Provider TCP is intentionally not used here: a caller must traverse the
// Server so authorization, scope validation, audit and task persistence cannot
// be bypassed.
func NewInvoker(config *InvokerConfig) Invoker {
	return NewHTTPInvoker(config)
}

// newTCPInvoker exists only to keep protocol-level TCP implementation tests
// focused on the legacy transport while the public L3 entry point uses Server
// HTTP. Product code must use NewInvoker or NewHTTPInvoker.
func newTCPInvoker(config *InvokerConfig) Invoker {
	if config == nil {
		config = &InvokerConfig{
			Address:        "localhost:19090",
			TimeoutSeconds: 30,
			Insecure:       true,
			Reconnect:      DefaultReconnectConfig(),
			Retry:          DefaultRetryConfig(),
		}
	}

	if config.DefaultTimeout == 0 {
		config.DefaultTimeout = time.Duration(config.TimeoutSeconds) * time.Second
	}

	// Set default reconnect config if not provided
	if config.Reconnect == nil {
		config.Reconnect = DefaultReconnectConfig()
	}

	// Set default retry config if not provided
	if config.Retry == nil {
		config.Retry = DefaultRetryConfig()
	}

	return &tcpInvoker{
		config:  config,
		schemas: make(map[string]map[string]interface{}),
	}
}

// Connect implements Invoker.Connect
func (i *tcpInvoker) Connect(ctx context.Context) error {
	err := i.connect(ctx)
	if err != nil {
		// Trigger reconnection if connection error and reconnection is enabled
		if i.isConnectionError(err) {
			i.scheduleReconnectIfNeeded()
		}
		return err
	}
	return nil
}

// connect performs the actual connection without triggering reconnection
func (i *tcpInvoker) connect(ctx context.Context) error {
	// Fast path: read lock to check if already connected
	i.mu.RLock()
	if i.connected {
		i.mu.RUnlock()
		return nil
	}
	// Check if reconnection is in progress
	if i.isReconnecting {
		i.mu.RUnlock()
		return fmt.Errorf("reconnection in progress")
	}
	i.mu.RUnlock()

	// Slow path: need to connect, acquire write lock
	i.mu.Lock()
	defer i.mu.Unlock()

	// Double-check after acquiring write lock
	if i.connected {
		return nil
	}

	// Check again if reconnection started while we were waiting for the lock
	if i.isReconnecting {
		return fmt.Errorf("reconnection in progress")
	}

	return i.connectLocked(ctx)
}

// connectLocked performs the actual connection. Caller must hold i.mu.
func (i *tcpInvoker) connectLocked(ctx context.Context) error {
	logInfof("Connecting to server/agent at: %s", i.config.Address)

	// Create transport config
	transportCfg := &transport.Config{
		Address:     i.config.Address,
		Insecure:    i.config.Insecure,
		CAFile:      i.config.CAFile,
		CertFile:    i.config.CertFile,
		KeyFile:     i.config.KeyFile,
		ServerName:  i.config.Address, // Use address as server name
		SendTimeout: i.config.DefaultTimeout,
	}

	// Apply TLS config
	if !i.config.Insecure {
		tlsCfg, err := i.buildTLSConfig()
		if err != nil {
			return err
		}
		// Note: transport.Config will use these file paths to create TLS config
		_ = tlsCfg // Will be used by transport layer
	}

	client, err := transport.NewTCPClient(transportCfg)
	if err != nil {
		return fmt.Errorf("failed to create client: %w", err)
	}

	i.client = client
	i.connected = true

	// Reset reconnection attempts on successful connection
	i.reconnectAttempts = 0
	i.isReconnecting = false

	logInfof("Connected to: %s\n", i.config.Address)
	return nil
}

// Invoke implements Invoker.Invoke
func (i *tcpInvoker) Invoke(ctx context.Context, functionID, payload string, options InvokeOptions) (string, error) {
	// Ensure connected
	var err error
	for attempts := 0; attempts < 3; attempts++ {
		err = i.connect(ctx)
		if err == nil {
			break
		}
		if err.Error() == "reconnection in progress" {
			time.Sleep(10 * time.Millisecond)
			continue
		}
		// For other errors, trigger reconnection if needed
		if i.isConnectionError(err) {
			i.scheduleReconnectIfNeeded()
		}
		return "", fmt.Errorf("not connected to server: %w", err)
	}
	// Must return when the retry loop is exhausted (persistent reconnection
	// in progress); previously execution continued with a nil client and panicked.
	if err != nil {
		return "", fmt.Errorf("not connected to server: %w", err)
	}

	// Client-side validation
	if schema, exists := i.schemas[functionID]; exists {
		if err := i.validatePayload(payload, schema); err != nil {
			return "", fmt.Errorf("payload validation failed for function %s: %w", functionID, err)
		}
	}

	// Capture client reference to avoid race during reconnection
	i.mu.RLock()
	client := i.client
	i.mu.RUnlock()

	return i.executeWithRetry(ctx, options, func() (string, error) {
		// Build InvokeRequest
		req := &sdkv1.InvokeRequest{
			FunctionId:     functionID,
			IdempotencyKey: options.IdempotencyKey,
			Payload:        []byte(payload),
			Metadata:       map[string]string{},
		}
		for k, v := range options.Headers {
			req.Metadata[k] = v
		}

		// Marshal request
		reqBytes, err := proto.Marshal(req)
		if err != nil {
			return "", fmt.Errorf("marshal request: %w", err)
		}

		// Call via transport
		callCtx := ctx
		if options.Timeout > 0 {
			var cancel context.CancelFunc
			callCtx, cancel = context.WithTimeout(ctx, options.Timeout)
			defer cancel()
		}

		_, respBody, err := client.Call(callCtx, protocol.MsgInvokeRequest, reqBytes)
		if err != nil {
			return "", err
		}

		// Parse response
		resp := &sdkv1.InvokeResponse{}
		if err := proto.Unmarshal(respBody, resp); err != nil {
			return "", fmt.Errorf("unmarshal response: %w", err)
		}

		return string(resp.Payload), nil
	})
}

// StartTask implements Invoker.StartTask
func (i *tcpInvoker) StartTask(ctx context.Context, functionID, payload string, options InvokeOptions) (string, error) {
	// Ensure connected
	var err error
	for attempts := 0; attempts < 3; attempts++ {
		err = i.connect(ctx)
		if err == nil {
			break
		}
		if err.Error() == "reconnection in progress" {
			time.Sleep(10 * time.Millisecond)
			continue
		}
		if i.isConnectionError(err) {
			i.scheduleReconnectIfNeeded()
		}
		return "", fmt.Errorf("not connected to server: %w", err)
	}

	i.mu.RLock()
	client := i.client
	i.mu.RUnlock()

	return i.executeWithRetry(ctx, options, func() (string, error) {
		req := &sdkv1.InvokeRequest{
			FunctionId:     functionID,
			IdempotencyKey: options.IdempotencyKey,
			Payload:        []byte(payload),
			Metadata:       map[string]string{},
		}
		for k, v := range options.Headers {
			req.Metadata[k] = v
		}

		reqBytes, err := proto.Marshal(req)
		if err != nil {
			return "", fmt.Errorf("marshal request: %w", err)
		}

		// Use StartTask message type
		_, respBody, err := client.Call(ctx, protocol.MsgStartTaskRequest, reqBytes)
		if err != nil {
			return "", err
		}

		// For StartTask, response would contain task ID
		// For now, return a placeholder
		return string(respBody), nil
	})
}

// StreamTask implements Invoker.StreamTask using TCP
// Note: Since TCP doesn't support true streaming, this implementation
// polls for task status updates and sends events to the channel.
func (i *tcpInvoker) StreamTask(ctx context.Context, taskID string) (<-chan TaskEvent, error) {
	eventCh := make(chan TaskEvent, 10)

	// Ensure connected
	var err error
	for attempts := 0; attempts < 3; attempts++ {
		err = i.connect(ctx)
		if err == nil {
			break
		}
		if err.Error() == "reconnection in progress" {
			time.Sleep(10 * time.Millisecond)
			continue
		}
		if i.isConnectionError(err) {
			i.scheduleReconnectIfNeeded()
		}
		close(eventCh)
		return eventCh, fmt.Errorf("not connected to server: %w", err)
	}

	// Start polling goroutine for task status
	go func() {
		defer close(eventCh)

		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				// Poll for task status
				req := &sdkv1.TaskStreamRequest{
					TaskId: taskID,
				}

				reqBytes, err := proto.Marshal(req)
				if err != nil {
					eventCh <- TaskEvent{
						EventType: "error",
						TaskID:    taskID,
						Error:     fmt.Sprintf("marshal request: %v", err),
						Done:      true,
					}
					return
				}

				i.mu.RLock()
				client := i.client
				i.mu.RUnlock()

				if client == nil {
					eventCh <- TaskEvent{
						EventType: "error",
						TaskID:    taskID,
						Error:     "connection lost",
						Done:      true,
					}
					return
				}

				_, respBody, err := client.Call(ctx, protocol.MsgStreamTaskRequest, reqBytes)
				if err != nil {
					eventCh <- TaskEvent{
						EventType: "error",
						TaskID:    taskID,
						Error:     fmt.Sprintf("poll task status failed: %v", err),
						Done:      true,
					}
					return
				}

				// Parse task event
				event := &sdkv1.TaskEvent{}
				if err := proto.Unmarshal(respBody, event); err != nil {
					eventCh <- TaskEvent{
						EventType: "error",
						TaskID:    taskID,
						Error:     fmt.Sprintf("unmarshal response: %v", err),
						Done:      true,
					}
					return
				}

				// Send event to channel
				taskEvent := TaskEvent{
					EventType: event.GetType(),
					TaskID:    taskID,
					Payload:   string(event.GetPayload()),
				}
				if event.GetProgress() > 0 {
					taskEvent.Payload = fmt.Sprintf("Progress: %d%%", event.GetProgress())
				}
				if event.GetMessage() != "" {
					taskEvent.Payload = event.GetMessage()
				}

				// Check if task is complete
				if event.GetType() == "done" || event.GetType() == "error" {
					taskEvent.Done = true
					eventCh <- taskEvent
					return
				}

				eventCh <- taskEvent
			}
		}
	}()

	return eventCh, nil
}

// CancelTask implements Invoker.CancelTask
func (i *tcpInvoker) CancelTask(ctx context.Context, taskID string) error {
	// Ensure connected
	if err := i.connect(ctx); err != nil {
		if i.isConnectionError(err) {
			i.scheduleReconnectIfNeeded()
		}
		return fmt.Errorf("not connected to server: %w", err)
	}

	i.mu.RLock()
	client := i.client
	i.mu.RUnlock()

	// Build CancelTaskRequest
	req := &sdkv1.CancelTaskRequest{
		TaskId: taskID,
	}

	reqBytes, err := proto.Marshal(req)
	if err != nil {
		return fmt.Errorf("marshal request: %w", err)
	}

	_, _, err = client.Call(ctx, protocol.MsgCancelTaskRequest, reqBytes)
	if err != nil {
		return fmt.Errorf("cancel task failed: %w", err)
	}

	return nil
}

// GetTaskStatus is intentionally unavailable on the legacy Provider TCP
// implementation. Server task state is authoritative and must be queried
// through the public Server HTTP invoker returned by NewInvoker.
func (i *tcpInvoker) GetTaskStatus(_ context.Context, _ string) (*TaskStatus, error) {
	return nil, fmt.Errorf("legacy Provider TCP invoker cannot query Server task status; use NewInvoker")
}

// SetSchema implements Invoker.SetSchema
func (i *tcpInvoker) SetSchema(functionID string, schema map[string]interface{}) error {
	i.mu.Lock()
	defer i.mu.Unlock()

	i.schemas[functionID] = schema
	logDebugf("Set schema for function: %s", functionID)
	return nil
}

// Close implements Invoker.Close
func (i *tcpInvoker) Close() error {
	i.mu.Lock()
	defer i.mu.Unlock()

	// Cancel any pending reconnection
	if i.reconnectCancelCtx != nil {
		i.reconnectCancelCtx()
		i.reconnectCancelCtx = nil
	}

	i.connected = false
	i.client = nil
	i.isReconnecting = false
	i.reconnectAttempts = 0

	if i.client != nil {
		i.client.Close()
		i.client = nil
	}

	i.schemas = make(map[string]map[string]interface{})
	logInfof("Invoker closed")
	return nil
}

// validatePayload validates payload against schema
func (i *tcpInvoker) validatePayload(payload string, schema map[string]interface{}) error {
	if len(schema) == 0 {
		if payload == "" {
			return fmt.Errorf("payload cannot be empty")
		}
		return nil
	}

	schemaBytes, err := json.Marshal(schema)
	if err != nil {
		return fmt.Errorf("failed to marshal schema: %w", err)
	}

	var schemaDoc interface{}
	if err := json.Unmarshal(schemaBytes, &schemaDoc); err != nil {
		return fmt.Errorf("failed to unmarshal schema: %w", err)
	}

	compiler := jsonschema.NewCompiler()
	compiler.DefaultDraft(jsonschema.Draft7)
	if err := compiler.AddResource("schema.json", schemaDoc); err != nil {
		return fmt.Errorf("schema validation error: %w", err)
	}
	sch, err := compiler.Compile("schema.json")
	if err != nil {
		return fmt.Errorf("schema validation error: %w", err)
	}

	var payloadData interface{}
	if err := json.Unmarshal([]byte(payload), &payloadData); err != nil {
		return fmt.Errorf("failed to unmarshal payload: %w", err)
	}

	if err := sch.Validate(payloadData); err != nil {
		if ve, ok := err.(*jsonschema.ValidationError); ok {
			var errs []string
			for _, cause := range ve.Causes {
				errs = append(errs, cause.Error())
			}
			return fmt.Errorf("payload validation failed: %s", strings.Join(errs, "; "))
		}
		return fmt.Errorf("payload validation failed: %s", err.Error())
	}

	return nil
}

// buildTLSConfig builds TLS configuration from InvokerConfig
func (i *tcpInvoker) buildTLSConfig() (*tls.Config, error) {
	tlsCfg := &tls.Config{
		MinVersion: tls.VersionTLS12,
	}

	// Root CA handling
	if i.config.CAFile != "" {
		caBytes, err := os.ReadFile(i.config.CAFile)
		if err != nil {
			return nil, fmt.Errorf("failed to read CA file: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(caBytes) {
			return nil, fmt.Errorf("failed to append CA certificates")
		}
		tlsCfg.RootCAs = pool
	} else {
		systemPool, err := x509.SystemCertPool()
		if err == nil {
			tlsCfg.RootCAs = systemPool
		}
	}

	// Client certificate (optional)
	if i.config.CertFile != "" && i.config.KeyFile != "" {
		cert, err := tls.LoadX509KeyPair(i.config.CertFile, i.config.KeyFile)
		if err != nil {
			return nil, fmt.Errorf("failed to load client certificate: %w", err)
		}
		tlsCfg.Certificates = []tls.Certificate{cert}
	}

	// Infer server name for TLS verification
	if i.config.Address != "" {
		host := i.config.Address
		if h, _, err := net.SplitHostPort(i.config.Address); err == nil && h != "" {
			host = h
		}
		tlsCfg.ServerName = host
	}

	return tlsCfg, nil
}

// isConnectionError determines if an error is a connection-related error
func (i *tcpInvoker) isConnectionError(err error) bool {
	if err == nil {
		return false
	}
	errStr := err.Error()
	// Check for common connection error patterns
	connectionPatterns := []string{
		"connection refused",
		"connection reset",
		"broken pipe",
		"network is unreachable",
		"no such host",
		"timeout",
		"transport is closing",
		"connection unavailable",
	}
	for _, pattern := range connectionPatterns {
		if strings.Contains(strings.ToLower(errStr), pattern) {
			return true
		}
	}
	return false
}

// scheduleReconnectIfNeeded schedules a reconnection attempt if enabled
func (i *tcpInvoker) scheduleReconnectIfNeeded() {
	i.mu.Lock()
	defer i.mu.Unlock()

	// Check if reconnection is enabled
	if !i.config.Reconnect.Enabled {
		return
	}

	// Check if already reconnecting
	if i.isReconnecting {
		return
	}

	// Check max attempts
	if i.config.Reconnect.MaxAttempts > 0 && i.reconnectAttempts >= i.config.Reconnect.MaxAttempts {
		logInfof("Max reconnection attempts (%d) reached, giving up", i.config.Reconnect.MaxAttempts)
		return
	}

	i.isReconnecting = true
	i.reconnectAttempts++
	attempts := i.reconnectAttempts

	delay := i.calculateReconnectDelay(attempts)
	logInfof("Scheduling reconnection attempt %d in %v", attempts, delay)

	// Create a cancellable context for the reconnection
	reconnectCtx, cancel := context.WithCancel(context.Background())
	i.reconnectCancelCtx = cancel
	i.reconnectCancelFlag = true

	go func() {
		defer func() {
			i.mu.Lock()
			if i.reconnectCancelFlag {
				i.reconnectCancelCtx = nil
				i.reconnectCancelFlag = false
			}
			i.mu.Unlock()
			cancel()
		}()

		select {
		case <-time.After(delay):
			logInfof("Reconnecting... (attempt %d)", attempts)
			if err := i.connect(context.Background()); err != nil {
				logInfof("Reconnection attempt %d failed: %v", attempts, err)
				i.scheduleReconnectIfNeeded()
			} else {
				logInfof("Reconnection successful")
			}
		case <-reconnectCtx.Done():
			logInfof("Reconnection cancelled")
		}
	}()
}

// calculateReconnectDelay calculates the delay before next reconnection attempt
func (i *tcpInvoker) calculateReconnectDelay(attempts int) time.Duration {
	cfg := i.config.Reconnect

	// Calculate base delay using exponential backoff
	baseDelay := time.Duration(cfg.InitialDelayMs) * time.Millisecond
	exponentialDelay := baseDelay * time.Duration(math.Pow(float64(cfg.BackoffMultiplier), float64(attempts-1)))

	// Cap at max delay
	maxDelay := time.Duration(cfg.MaxDelayMs) * time.Millisecond
	if exponentialDelay > maxDelay {
		exponentialDelay = maxDelay
	}

	// Add jitter to prevent thundering herd
	jitter := time.Duration(float64(exponentialDelay) * cfg.JitterFactor)
	randomJitter := time.Duration(float64(jitter) * (2*rand.Float64() - 1))

	finalDelay := exponentialDelay + randomJitter
	// Ensure final delay is within bounds
	if finalDelay < 0 {
		finalDelay = 0
	}
	if finalDelay > maxDelay {
		finalDelay = maxDelay
	}

	return finalDelay
}

// executeWithRetry executes a function with retry logic
func (i *tcpInvoker) executeWithRetry(ctx context.Context, options InvokeOptions, fn func() (string, error)) (string, error) {
	// Use options retry if provided, otherwise use config retry
	retryConfig := options.Retry
	if retryConfig == nil {
		retryConfig = i.config.Retry
	}

	// If retry is disabled, execute directly
	if !retryConfig.Enabled {
		return fn()
	}

	var lastErr error
	maxAttempts := retryConfig.MaxAttempts

	for attempt := 0; attempt < maxAttempts; attempt++ {
		result, err := fn()
		if err == nil {
			return result, nil
		}

		lastErr = err

		// Check if this is a retryable error
		if !i.isRetryableError(err) || attempt >= maxAttempts-1 {
			return "", fmt.Errorf("invoke failed after %d attempts: %w", attempt+1, err)
		}

		// Connection errors should trigger reconnection
		if i.isConnectionError(err) && i.config.Reconnect.Enabled {
			i.mu.Lock()
			i.connected = false
			i.mu.Unlock()
			i.scheduleReconnectIfNeeded()
		}

		// Calculate delay and wait
		delay := i.calculateRetryDelay(attempt, retryConfig)
		logInfof("Invocation attempt %d failed, retrying in %v: %v", attempt+1, delay, err)

		select {
		case <-time.After(delay):
			// Continue to next attempt
		case <-ctx.Done():
			return "", fmt.Errorf("retry cancelled: %w", ctx.Err())
		}
	}

	return "", fmt.Errorf("invoke failed after %d attempts: %w", maxAttempts, lastErr)
}

// isRetryableError checks if an error should trigger a retry
func (i *tcpInvoker) isRetryableError(err error) bool {
	if err == nil {
		return false
	}

	errStr := strings.ToLower(err.Error())

	// Check for common retryable error patterns
	retryablePatterns := []string{
		"unavailable",
		"internal error",
		"deadline exceeded",
		"aborted",
		"transport is closing",
		"timeout",
	}

	for _, pattern := range retryablePatterns {
		if strings.Contains(errStr, pattern) {
			return true
		}
	}

	return false
}

// calculateRetryDelay calculates the delay before next retry attempt
func (i *tcpInvoker) calculateRetryDelay(attempt int, cfg *RetryConfig) time.Duration {
	// Calculate base delay using exponential backoff
	baseDelay := time.Duration(cfg.InitialDelayMs) * time.Millisecond
	exponentialDelay := baseDelay * time.Duration(math.Pow(float64(cfg.BackoffMultiplier), float64(attempt)))

	// Cap at max delay
	maxDelay := time.Duration(cfg.MaxDelayMs) * time.Millisecond
	if exponentialDelay > maxDelay {
		exponentialDelay = maxDelay
	}

	// Add jitter to prevent thundering herd
	jitter := time.Duration(float64(exponentialDelay) * cfg.JitterFactor)
	randomJitter := time.Duration(float64(jitter) * (2*rand.Float64() - 1))

	finalDelay := exponentialDelay + randomJitter
	// Ensure final delay is within bounds
	if finalDelay < 0 {
		finalDelay = 0
	}
	if finalDelay > maxDelay {
		finalDelay = maxDelay
	}

	return finalDelay
}
