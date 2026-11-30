// Package croupier provides a Go SDK for Croupier game function registration and execution.
package croupier

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	sdkversion "github.com/cuihairu/croupier/sdks/go"
	agentv1 "github.com/cuihairu/croupier/sdks/go/pkg/pb/croupier/agent/v1"
	sdkv1 "github.com/cuihairu/croupier/sdks/go/pkg/pb/croupier/sdk/v1"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"google.golang.org/protobuf/proto"

	"github.com/cuihairu/croupier/sdks/go/pkg/croupier/protocol"
	"github.com/cuihairu/croupier/sdks/go/pkg/croupier/transport"
)

func sdkVersion() string {
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, dep := range bi.Deps {
			if dep.Path == "github.com/cuihairu/croupier/sdks/go" && dep.Version != "" {
				return dep.Version
			}
		}
	}
	return sdkversion.Version
}

// TCPManager implements Manager interface using TCP transport
type TCPManager struct {
	config   ClientConfig
	handlers map[string]FunctionHandler

	// Transport layer
	client *transport.TCPClient

	// Connection state
	mu        sync.RWMutex
	connected bool

	// Session management
	sessionID      string
	serviceID      string
	serviceVersion string
	heartbeatStop  context.CancelFunc

	// Stored function descriptors for re-registration after reconnect
	functions []*sdkv1.ProviderFunctionDescriptor

	// Server for handling incoming RPC calls
	rpcHandler *tcpRPCHandler

	// Task management
	tasks      map[string]*Task
	tasksMutex sync.RWMutex
	tasksSeq   uint64

	// Reconnection callback — called when connection is lost
	onDisconnect func()

	// Drain state: set after a ProviderDrainRequest is received — new Invokes
	// are rejected, and once in-flight calls drop to zero the session is
	// recovered through the existing reconnection orchestration via
	// handleDisconnect.
	draining      atomic.Bool
	inflightCalls atomic.Int64
}

// Task represents an async task execution
type Task struct {
	ID         string
	FunctionID string
	Payload    []byte
	Status     agentv1.TaskStatus
	CreatedAt  int64
	UpdatedAt  int64
	Result     []byte
	Error      string
	Progress   int32
	Cancel     context.CancelFunc
}

// tcpRPCHandler implements the transport.Handler interface
type tcpRPCHandler struct {
	manager *TCPManager
	methods map[uint32]func(ctx context.Context, msgID uint32, reqID uint32, body []byte) (respBody []byte, err error)
}

// NewTCPManager creates a new TCP-based manager
func NewTCPManager(config ClientConfig, handlers map[string]FunctionHandler) (Manager, error) {
	m := &TCPManager{
		config:   config,
		handlers: handlers,
		tasks:    make(map[string]*Task),
	}
	m.rpcHandler = newTCPRPCHandler(m)
	return m, nil
}

func newTCPRPCHandler(manager *TCPManager) *tcpRPCHandler {
	handler := &tcpRPCHandler{
		manager: manager,
		methods: make(map[uint32]func(ctx context.Context, msgID uint32, reqID uint32, body []byte) (respBody []byte, err error)),
	}
	handler.methods[protocol.MsgInvokeRequest] = handler.invoke
	handler.methods[protocol.MsgStartTaskRequest] = handler.startTask
	handler.methods[protocol.MsgCancelTaskRequest] = handler.cancelTask
	handler.methods[protocol.MsgStreamTaskRequest] = handler.streamTask
	// Agent-side liveness probe (LivenessProbe): the pong must go out via the
	// SDK event loop — if the SDK event loop is wedged, no pong is sent, the
	// agent removes the session, and call routing no longer picks a provider
	// whose "process is alive but not processing".
	handler.methods[protocol.MsgProviderHeartbeatRequest] = handler.pong
	handler.methods[protocol.MsgProviderDrainRequest] = handler.handleDrain
	handler.methods[protocol.MsgProviderFilePushRequest] = handler.filePush
	return handler
}

// pong answers the agent's liveness probe (empty response body).
func (h *tcpRPCHandler) pong(ctx context.Context, msgID uint32, reqID uint32, body []byte) (respBody []byte, err error) {
	return proto.Marshal(&sdkv1.ProviderHeartbeatResponse{})
}

// handleDrain processes the agent's graceful-shutdown request: sets the drain
// state (rejecting new Invokes), asynchronously waits for in-flight calls to
// drop to zero and then triggers the existing reconnection orchestration via
// handleDisconnect; the protocol requires immediately returning an empty
// ProviderDrainResponse as confirmation. Idempotent: repeated drains only get
// the confirmation.
func (h *tcpRPCHandler) handleDrain(ctx context.Context, msgID uint32, reqID uint32, body []byte) (respBody []byte, err error) {
	m := h.manager
	if m.draining.CompareAndSwap(false, true) {
		var req sdkv1.ProviderDrainRequest
		if err := proto.Unmarshal(body, &req); err == nil {
			logInfof("Drain requested (session=%s, reason=%s, retryAfterMs=%d)", req.SessionId, req.Reason, req.RetryAfterMs)
		} else {
			logWarnf("Drain requested (unparsable body)")
		}
		go m.drainAndRecover()
	}
	return proto.Marshal(&sdkv1.ProviderDrainResponse{})
}

// drainAndRecover waits for in-flight calls to finish (at most 30s), then
// disconnects the session and triggers client.go's reconnection loop (backoff
// redial + re-registration). The drain state is cleared once recovery finishes.
func (m *TCPManager) drainAndRecover() {
	defer m.draining.Store(false)
	deadline := time.Now().Add(30 * time.Second)
	for m.inflightCalls.Load() > 0 && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
	}
	if n := m.inflightCalls.Load(); n > 0 {
		logWarnf("Drain timeout with %d in-flight call(s) still running", n)
	}
	if m.config.Reconnect == nil || !m.config.Reconnect.Enabled {
		logInfof("Drain complete, auto-reconnect disabled — session closed")
		m.Disconnect()
		return
	}
	logInfof("Drain complete, reconnecting provider session")
	m.handleDisconnect()
}

func (h *tcpRPCHandler) Handle(ctx context.Context, msgID uint32, reqID uint32, body []byte) (respBody []byte, err error) {
	method, ok := h.methods[msgID]
	if !ok {
		return nil, fmt.Errorf("unknown message ID: %s", protocol.MsgIDString(msgID))
	}
	return method(ctx, msgID, reqID, body)
}

func (m *TCPManager) Connect(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.connected {
		return nil
	}

	logInfof("Connecting to Croupier Agent via TCP: %s", m.config.AgentAddr)

	client, err := transport.NewTCPClient(&transport.Config{
		Address:        m.config.AgentAddr,
		Insecure:       m.config.Insecure,
		InboundWorkers: m.config.InboundWorkers,
		DialTimeout:    30 * time.Second,
		InboundHandler: func(ctx context.Context, msgID uint32, reqID uint32, body []byte) ([]byte, error) {
			return m.rpcHandler.Handle(ctx, msgID, reqID, body)
		},
	})
	if err != nil {
		return fmt.Errorf("create TCP client: %w", err)
	}
	m.client = client
	m.connected = true

	logInfof("Connected to Croupier Agent")
	return nil
}

func (m *TCPManager) Disconnect() {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.connected {
		return
	}

	if m.heartbeatStop != nil {
		m.heartbeatStop()
		m.heartbeatStop = nil
	}

	if m.client != nil {
		_ = m.client.Close()
		m.client = nil
	}

	m.connected = false
	m.sessionID = ""
	logInfof("Disconnected from Croupier Agent")
}

func (m *TCPManager) RegisterWithAgent(ctx context.Context, serviceID, serviceVersion string, functions []ProviderFunctionDescriptor) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.connected {
		return "", fmt.Errorf("not connected to agent")
	}

	logInfof("Registering service %s@%s with %d functions", serviceID, serviceVersion, len(functions))

	descriptors := make([]*sdkv1.ProviderFunctionDescriptor, len(functions))
	for i, f := range functions {
		descriptors[i] = &sdkv1.ProviderFunctionDescriptor{
			Id:                f.ID,
			Version:           f.Version,
			Tags:              f.Tags,
			Summary:           f.Summary,
			Description:       f.Description,
			OperationId:       f.OperationID,
			Deprecated:        f.Deprecated,
			InputSchema:       f.InputSchema,
			OutputSchema:      f.OutputSchema,
			Resource:          f.Resource,
			Operation:         f.Operation,
			Capability:        f.Capability,
			Execution:         f.Execution,
			ApprovalRequired:  f.ApprovalRequired,
			ApprovalPolicyKey: f.ApprovalPolicyKey,
			Risk:              f.Risk,
			Enabled:           f.Enabled,
			Permission:        f.Permission,
			DurableQuery:      f.DurableQuery,
			DurableCancel:     f.DurableCancel,
			DurableUndo:       f.DurableUndo,
		}
	}

	req := &sdkv1.ProviderConnectRequest{
		ServiceId:   serviceID,
		Version:     serviceVersion,
		Functions:   descriptors,
		SdkLanguage: "go",
		SdkVersion:  sdkVersion(),
		SdkName:     "croupier-go-sdk",
		GameId:      m.config.GameID,
		Env:         m.config.Env,
		Metadata:    m.connectMetadata(),
	}

	reqBody, err := proto.Marshal(req)
	if err != nil {
		return "", fmt.Errorf("marshal request: %w", err)
	}

	respMsgID, respBody, err := m.client.Call(ctx, protocol.MsgProviderConnectRequest, reqBody)
	if err != nil {
		return "", fmt.Errorf("call ProviderConnect: %w", err)
	}

	if respMsgID != protocol.MsgProviderConnectResponse {
		return "", fmt.Errorf("unexpected response message: %s", protocol.MsgIDString(respMsgID))
	}

	resp := &sdkv1.ProviderConnectResponse{}
	if err := proto.Unmarshal(respBody, resp); err != nil {
		return "", fmt.Errorf("unmarshal response: %w", err)
	}

	if resp.SessionId == "" {
		return "", fmt.Errorf("registration failed: no session ID returned")
	}

	m.sessionID = resp.SessionId
	m.serviceID = serviceID
	m.serviceVersion = serviceVersion
	m.functions = descriptors // Store for reconnect

	logInfof("Registered successfully, session ID: %s", m.sessionID)

	// Set onClose callback so we get notified when TCP connection drops
	m.client.SetOnClose(func(err error) {
		logErrorf("Connection lost: %v", err)
		m.handleDisconnect()
	})

	ctx, cancel := context.WithCancel(context.Background())
	m.heartbeatStop = cancel
	go m.heartbeatLoop(ctx)

	// Control-plane manifest upload (review finding #2): fire-and-forget — a
	// slow/unreachable control plane must not slow down the main registration
	// path (a synchronous run takes up to 10s). All parameters are snapshotted
	// by value to avoid racing with later re-registrations.
	m.maybeRegisterCapabilitiesAsync()

	return m.sessionID, nil
}

// buildManifest builds the capability manifest for control-plane registration
// (provider metadata + function summaries), isomorphic to the JS/C# reference
// implementations.
func (m *TCPManager) buildManifest(serviceID, serviceVersion string,
	functions []*sdkv1.ProviderFunctionDescriptor) map[string]interface{} {
	provider := map[string]interface{}{
		"id":      orDefault(serviceID, "go-service"),
		"version": orDefault(serviceVersion, "1.0.0"),
		"lang":    orDefault(m.config.ProviderLang, "go"),
		"sdk":     orDefault(m.config.ProviderSDK, "croupier-go-sdk"),
	}
	entries := make([]map[string]interface{}, 0, len(functions))
	for _, descriptor := range functions {
		if descriptor == nil || strings.TrimSpace(descriptor.Id) == "" {
			continue
		}
		entry := map[string]interface{}{
			"id":      descriptor.Id,
			"version": orDefault(descriptor.Version, "1.0.0"),
		}
		if descriptor.Resource != "" {
			entry["resource"] = descriptor.Resource
		}
		if descriptor.Operation != "" {
			entry["operation"] = descriptor.Operation
		}
		if descriptor.Risk != "" {
			entry["risk"] = descriptor.Risk
		}
		if descriptor.Permission != "" {
			entry["permission"] = descriptor.Permission
		}
		if descriptor.Description != "" {
			entry["description"] = descriptor.Description
		}
		if descriptor.InputSchema != "" {
			entry["inputSchema"] = json.RawMessage(descriptor.InputSchema)
		}
		if descriptor.OutputSchema != "" {
			entry["outputSchema"] = json.RawMessage(descriptor.OutputSchema)
		}
		entries = append(entries, entry)
	}
	return map[string]interface{}{"provider": provider, "functions": entries}
}

func orDefault(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

// gzipBytes compresses the manifest JSON (RegisterCapabilitiesRequest.manifest_json_gz).
func gzipBytes(data []byte) ([]byte, error) {
	var buf bytes.Buffer
	writer := gzip.NewWriter(&buf)
	if _, err := writer.Write(data); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// maybeRegisterCapabilitiesAsync is an asynchronous fire-and-forget: it first
// snapshots the state needed for the upload (functions are replaced wholesale
// on re-registration), then hands off to the background — the main registration
// path is no longer blocked by control-plane connection/calls (review finding
// #2).
func (m *TCPManager) maybeRegisterCapabilitiesAsync() {
	if strings.TrimSpace(m.config.ControlAddr) == "" {
		return
	}
	m.mu.RLock()
	serviceID, serviceVersion := m.serviceID, m.serviceVersion
	functions := make([]*sdkv1.ProviderFunctionDescriptor, len(m.functions))
	copy(functions, m.functions)
	m.mu.RUnlock()

	go m.maybeRegisterCapabilities(serviceID, serviceVersion, functions)
}

// maybeRegisterCapabilities uploads the capability manifest to the control
// plane (config.ControlAddr). It uses a separate short-lived connection with a
// 5s timeout; any failure only logs a warning and does not affect the already
// completed function registration.
func (m *TCPManager) maybeRegisterCapabilities(serviceID, serviceVersion string,
	functions []*sdkv1.ProviderFunctionDescriptor) {
	if strings.TrimSpace(m.config.ControlAddr) == "" {
		return
	}

	manifestJSON, err := json.Marshal(m.buildManifest(serviceID, serviceVersion, functions))
	if err != nil {
		logWarnf("register capabilities: marshal manifest: %v", err)
		return
	}
	manifestGz, err := gzipBytes(manifestJSON)
	if err != nil {
		logWarnf("register capabilities: gzip manifest: %v", err)
		return
	}
	req := &agentv1.RegisterCapabilitiesRequest{
		Provider: &agentv1.ProviderMeta{
			Id:      orDefault(m.serviceID, "go-service"),
			Version: orDefault(m.serviceVersion, "1.0.0"),
			Lang:    orDefault(m.config.ProviderLang, "go"),
			Sdk:     orDefault(m.config.ProviderSDK, "croupier-go-sdk"),
		},
		ManifestJsonGz: manifestGz,
	}
	reqBody, err := proto.Marshal(req)
	if err != nil {
		logWarnf("register capabilities: marshal request: %v", err)
		return
	}

	controlClient, err := transport.NewTCPClient(&transport.Config{
		Address:     m.config.ControlAddr,
		Insecure:    m.config.Insecure,
		DialTimeout: 5 * time.Second,
	})
	if err != nil {
		logWarnf("register capabilities: connect control plane: %v", err)
		return
	}
	defer controlClient.Close()

	callCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, _, err := controlClient.Call(callCtx, protocol.MsgRegisterCapabilitiesReq, reqBody); err != nil {
		logWarnf("register capabilities: call: %v", err)
		return
	}
	logInfof("Capabilities registered to control plane: %s", m.config.ControlAddr)
}

func (m *TCPManager) IsConnected() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.connected
}

// SetOnDisconnect sets a callback that is invoked when the connection is lost.
// The callback is called from the heartbeat goroutine or the TCP onClose handler.
func (m *TCPManager) SetOnDisconnect(fn func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onDisconnect = fn
}

func (m *TCPManager) heartbeatLoop(ctx context.Context) {
	interval := m.config.HeartbeatInterval
	if interval <= 0 {
		interval = 10
	}
	ticker := time.NewTicker(time.Duration(interval) * time.Second)
	defer ticker.Stop()

	consecutiveFailures := 0
	maxFailures := 2

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := m.sendHeartbeat(ctx); err != nil {
				consecutiveFailures++
				logErrorf("Heartbeat failed (%d/%d): %v", consecutiveFailures, maxFailures, err)
				if consecutiveFailures >= maxFailures {
					logErrorf("Heartbeat failed %d times, triggering reconnect", maxFailures)
					m.handleDisconnect()
					return
				}
			} else {
				consecutiveFailures = 0
			}
		}
	}
}

// handleDisconnect sets the connection state to false and notifies the onDisconnect callback.
// It is safe to call multiple times (idempotent).
func (m *TCPManager) handleDisconnect() {
	m.mu.Lock()
	if !m.connected {
		m.mu.Unlock()
		return
	}
	m.connected = false
	m.sessionID = ""
	fn := m.onDisconnect
	// Stop heartbeat if running
	if m.heartbeatStop != nil {
		m.heartbeatStop()
		m.heartbeatStop = nil
	}
	// Close transport
	if m.client != nil {
		_ = m.client.Close()
		m.client = nil
	}
	m.mu.Unlock()

	logInfof("Connection lost, notifying reconnect handler")
	if fn != nil {
		fn()
	}
}

// Reconnect establishes a new connection to the agent and re-registers.
// It is called by the client after handleDisconnect signals via onDisconnect.
func (m *TCPManager) Reconnect(ctx context.Context) error {
	m.mu.Lock()
	if m.connected {
		m.mu.Unlock()
		return nil
	}
	m.mu.Unlock()

	logInfof("Reconnecting to Croupier Agent: %s", m.config.AgentAddr)

	// Create new TCP client
	client, err := transport.NewTCPClient(&transport.Config{
		Address:     m.config.AgentAddr,
		Insecure:    m.config.Insecure,
		DialTimeout: 30 * time.Second,
	})
	if err != nil {
		return fmt.Errorf("reconnect dial: %w", err)
	}

	// Re-register with agent using stored function descriptors
	req := &sdkv1.ProviderConnectRequest{
		ServiceId:   m.serviceID,
		Version:     m.serviceVersion,
		Functions:   m.functions,
		SdkLanguage: "go",
		SdkVersion:  sdkVersion(),
		SdkName:     "croupier-go-sdk",
		GameId:      m.config.GameID,
		Env:         m.config.Env,
		Metadata:    m.connectMetadata(),
	}
	reqBody, err := proto.Marshal(req)
	if err != nil {
		client.Close()
		return fmt.Errorf("marshal connect request: %w", err)
	}

	respMsgID, respBody, err := client.Call(ctx, protocol.MsgProviderConnectRequest, reqBody)
	if err != nil {
		client.Close()
		return fmt.Errorf("reconnect register: %w", err)
	}
	if respMsgID != protocol.MsgProviderConnectResponse {
		client.Close()
		return fmt.Errorf("unexpected response: %s", protocol.MsgIDString(respMsgID))
	}

	resp := &sdkv1.ProviderConnectResponse{}
	if err := proto.Unmarshal(respBody, resp); err != nil {
		client.Close()
		return fmt.Errorf("unmarshal response: %w", err)
	}
	if resp.SessionId == "" {
		client.Close()
		return fmt.Errorf("reconnect failed: no session ID")
	}

	// Set onClose on new client
	client.SetOnClose(func(err error) {
		logErrorf("Connection lost: %v", err)
		m.handleDisconnect()
	})

	// Commit
	m.mu.Lock()
	m.client = client
	m.sessionID = resp.SessionId
	m.connected = true
	m.mu.Unlock()

	// Resume heartbeat
	hbCtx, cancel := context.WithCancel(context.Background())
	m.heartbeatStop = cancel
	go m.heartbeatLoop(hbCtx)

	logInfof("Reconnected successfully, session ID: %s", resp.SessionId)
	return nil
}

func (m *TCPManager) sendHeartbeat(ctx context.Context) error {
	m.mu.RLock()
	if !m.connected || m.client == nil {
		m.mu.RUnlock()
		return nil
	}
	client := m.client
	m.mu.RUnlock()

	req := &sdkv1.ProviderHeartbeatRequest{
		SessionId: m.sessionID,
		ServiceId: m.serviceID,
	}

	reqBody, err := proto.Marshal(req)
	if err != nil {
		return fmt.Errorf("marshal heartbeat: %w", err)
	}

	hbCtx, hbCancel := context.WithTimeout(ctx, 30*time.Second)
	defer hbCancel()
	_, _, err = client.Call(hbCtx, protocol.MsgProviderHeartbeatRequest, reqBody)
	return err
}

// filePush handles agent → provider file delivery (hotpatch P1 transport layer).
func (h *tcpRPCHandler) filePush(ctx context.Context, msgID uint32, reqID uint32, body []byte) (respBody []byte, err error) {
	return h.manager.handleFilePushRequest(body)
}

func (h *tcpRPCHandler) invoke(ctx context.Context, msgID uint32, reqID uint32, body []byte) (respBody []byte, err error) {
	// Reject new calls during drain and wait for the agent to stop delivering (aligned with the C# reference implementation).
	if h.manager.draining.Load() {
		errResp := &sdkv1.InvokeResponse{Payload: []byte(`{"error":"provider is draining"}`)}
		if b, marshalErr := proto.Marshal(errResp); marshalErr == nil {
			return b, nil
		}
		return nil, fmt.Errorf("provider is draining")
	}
	h.manager.inflightCalls.Add(1)
	defer h.manager.inflightCalls.Add(-1)

	req := &sdkv1.InvokeRequest{}
	if err := proto.Unmarshal(body, req); err != nil {
		return nil, fmt.Errorf("unmarshal InvokeRequest: %w", err)
	}

	h.manager.mu.RLock()
	handler, ok := h.manager.handlers[req.FunctionId]
	h.manager.mu.RUnlock()

	if !ok {
		return nil, fmt.Errorf("function not found: %s", req.FunctionId)
	}

	// Inbound payload validation (per the function's declared input schema):
	// on failure an error payload is returned so game logic never sees illegal
	// input (the server remains the authoritative validator).
	if err := h.manager.validateInboundPayload(req.FunctionId, req.Payload); err != nil {
		errResp := &sdkv1.InvokeResponse{Payload: []byte(`{"error":` + jsonString(err.Error()) + `}`)}
		if b, marshalErr := proto.Marshal(errResp); marshalErr == nil {
			return b, nil
		}
		return nil, err
	}

	// OTel phase-one propagation: metadata trace fields go into the handler
	// context (zero intrusion; the original ctx when absent); durable
	// idempotency (GAME-009 D3) carries operationId through the same metadata,
	// and the game side reads it with OperationIDFromContext and echoes it back
	// in the envelope.
	ctx = WithTraceMetadata(ctx, req.GetMetadata())
	ctx = WithOperationID(ctx, req.GetMetadata()[MetadataOperationID])
	result, err := handler(ctx, req.Payload)
	if err != nil {
		return nil, err
	}

	resp := &sdkv1.InvokeResponse{
		Payload: result,
	}
	return proto.Marshal(resp)
}

// jsonString serializes s into a JSON string literal (with quotes), used to assemble error payloads.
func jsonString(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		return `""`
	}
	return string(b)
}

// validateInboundPayload validates the inbound payload against the input
// schema declared by ProviderFunctionDescriptor. It is skipped when the switch
// is off / no descriptor is found / the schema is empty / the schema or the
// payload is invalid JSON (the server remains the authoritative validator);
// compiled results are cached per function.
func (m *TCPManager) validateInboundPayload(functionID string, payload []byte) error {
	if !m.config.ValidateInputPayloads {
		return nil
	}
	m.mu.RLock()
	var schemaRaw string
	for _, descriptor := range m.functions {
		if descriptor != nil && descriptor.Id == functionID {
			schemaRaw = descriptor.InputSchema
			break
		}
	}
	m.mu.RUnlock()
	if strings.TrimSpace(schemaRaw) == "" {
		return nil
	}

	var schemaDoc interface{}
	if err := json.Unmarshal([]byte(schemaRaw), &schemaDoc); err != nil {
		// An invalid schema does not error on the provider side (registration validation is responsible); skip
		return nil
	}

	var value interface{}
	if err := json.Unmarshal(payload, &value); err != nil {
		return fmt.Errorf("payload must be valid JSON: %w", err)
	}

	compiler := jsonschema.NewCompiler()
	compiler.DefaultDraft(jsonschema.Draft7)
	if err := compiler.AddResource("schema.json", schemaDoc); err != nil {
		// Compile failure is treated as a schema defect and skipped (same policy as an invalid schema)
		return nil
	}
	sch, err := compiler.Compile("schema.json")
	if err != nil {
		return nil
	}
	if err := sch.Validate(value); err != nil {
		return fmt.Errorf("payload validation failed: %s", err.Error())
	}
	return nil
}

func (h *tcpRPCHandler) startTask(ctx context.Context, msgID uint32, reqID uint32, body []byte) (respBody []byte, err error) {
	req := &sdkv1.InvokeRequest{}
	if err := proto.Unmarshal(body, req); err != nil {
		return nil, fmt.Errorf("unmarshal InvokeRequest: %w", err)
	}

	h.manager.mu.RLock()
	handler, ok := h.manager.handlers[req.FunctionId]
	h.manager.mu.RUnlock()

	if !ok {
		return nil, fmt.Errorf("function not found: %s", req.FunctionId)
	}

	// Inbound payload validation (same as invoke): on failure the error goes back to the agent and the task is not started.
	if err := h.manager.validateInboundPayload(req.FunctionId, req.Payload); err != nil {
		return nil, err
	}

	// OTel phase-one propagation: the task handler context can read the trace fields as well
	taskCtx, cancel := context.WithCancel(WithTraceMetadata(ctx, req.GetMetadata()))

	// Generate new task ID
	h.manager.tasksMutex.Lock()
	h.manager.tasksSeq++
	taskID := fmt.Sprintf("%s-%d", generateUUID(), h.manager.tasksSeq)

	task := &Task{
		ID:         taskID,
		FunctionID: req.FunctionId,
		Payload:    req.Payload,
		Status:     agentv1.TaskStatus_TASK_STATUS_RUNNING,
		CreatedAt:  time.Now().Unix(),
		UpdatedAt:  time.Now().Unix(),
		Cancel:     cancel,
	}
	h.manager.tasks[taskID] = task
	h.manager.tasksMutex.Unlock()

	go func() {
		result, execErr := handler(taskCtx, req.Payload)

		h.manager.tasksMutex.Lock()
		defer h.manager.tasksMutex.Unlock()

		task.UpdatedAt = time.Now().Unix()
		// Don't override status if task was already cancelled
		if task.Status != agentv1.TaskStatus_TASK_STATUS_CANCEL_REQUESTED {
			if execErr != nil {
				task.Status = agentv1.TaskStatus_TASK_STATUS_FAILED
				task.Error = execErr.Error()
			} else {
				task.Status = agentv1.TaskStatus_TASK_STATUS_SUCCEEDED
				task.Result = result
			}
		} else if execErr != nil {
			// Task was cancelled, but still record the error
			task.Error = execErr.Error()
		} else {
			task.Result = result
		}
	}()

	resp := &sdkv1.StartTaskResponse{
		TaskId: taskID,
	}
	return proto.Marshal(resp)
}

func (h *tcpRPCHandler) cancelTask(ctx context.Context, msgID uint32, reqID uint32, body []byte) (respBody []byte, err error) {
	req := &sdkv1.CancelTaskRequest{}
	if err := proto.Unmarshal(body, req); err != nil {
		return nil, fmt.Errorf("unmarshal CancelTaskRequest: %w", err)
	}

	h.manager.tasksMutex.Lock()
	task, ok := h.manager.tasks[req.TaskId]
	if ok {
		task.Status = agentv1.TaskStatus_TASK_STATUS_CANCEL_REQUESTED
		h.manager.tasksMutex.Unlock()
		if task.Cancel != nil {
			task.Cancel()
		}
	} else {
		h.manager.tasksMutex.Unlock()
	}

	// Cancel response uses InvokeResponse format
	resp := &sdkv1.InvokeResponse{
		Payload: []byte(fmt.Sprintf(`{"taskId":"%s","cancelled":%v}`, req.TaskId, ok)),
	}
	return proto.Marshal(resp)
}

func (h *tcpRPCHandler) streamTask(ctx context.Context, msgID uint32, reqID uint32, body []byte) (respBody []byte, err error) {
	req := &sdkv1.TaskStreamRequest{}
	if err := proto.Unmarshal(body, req); err != nil {
		return nil, fmt.Errorf("unmarshal TaskStreamRequest: %w", err)
	}

	h.manager.tasksMutex.RLock()
	task, ok := h.manager.tasks[req.TaskId]
	h.manager.tasksMutex.RUnlock()

	if !ok {
		return nil, fmt.Errorf("task not found: %s", req.TaskId)
	}

	// Return task event as JSON in InvokeResponse payload
	event := &sdkv1.TaskEvent{
		TaskId:   req.TaskId,
		Type:     "progress",
		Progress: int32(task.Progress),
		Message:  "task streaming",
	}
	eventBytes, _ := proto.Marshal(event)

	resp := &sdkv1.InvokeResponse{
		Payload: eventBytes,
	}
	return proto.Marshal(resp)
}

// connectMetadata merges user instance metadata with the handshake auth
// token (CR-FIX-11). Returns a fresh map — the user's InstanceMetadata is
// never mutated. authToken is a platform reserved key consumed by the agent
// for ProviderConnect handshake auth; it is never stored in session metadata.
func (m *TCPManager) connectMetadata() map[string]string {
	meta := make(map[string]string, len(m.config.InstanceMetadata)+1)
	for k, v := range m.config.InstanceMetadata {
		meta[k] = v
	}
	if token := strings.TrimSpace(m.config.AuthToken); token != "" {
		meta["authToken"] = token
	}
	return meta
}
