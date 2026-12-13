package cmd

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/cuihairu/croupier/internal/analytics/contract"
	"github.com/cuihairu/croupier/internal/analytics/mq"
	redis "github.com/redis/go-redis/v9"
	"github.com/spf13/cobra"
	"golang.org/x/time/rate"
)

// server implements the ingestion HTTP handlers.
type server struct {
	q         mq.Queue
	secret    string
	allowSkew time.Duration
	perSecret map[string]string
	dedupe    redis.Cmdable
	dedupTTL  time.Duration

	// Rate limiting
	limiter   *rate.Limiter
	rateLimit int // requests per second
	rateBurst int // burst size

	// Metrics
	requestsTotal   int64
	requestsSuccess int64
	requestsError   int64
	requestsDropped int64

	// Detailed metrics
	eventsProcessed   int64
	paymentsProcessed int64
	validationErrors  int64
	queueErrors       int64
	authErrors        int64

	// Latency metrics (microseconds)
	latencySum   int64
	latencyCount int64

	// Queue metrics
	queueLastCheck  time.Time
	eventsPending   int64
	paymentsPending int64
	// DATA-047 split backlog readings (retained / undelivered / pendingAck);
	// *Valid/*Known fields are atomic 0/1 flags — a zero flag renders the
	// reading as unknown (null), never as a fake zero.
	eventsPendingValid       int64
	paymentsPendingValid     int64
	eventsRetained           int64
	eventsRetainedValid      int64
	eventsUndelivered        int64
	eventsUndeliveredKnown   int64
	eventsPendingAck         int64
	eventsPendingAckKnown    int64
	paymentsRetained         int64
	paymentsRetainedValid    int64
	paymentsUndelivered      int64
	paymentsUndeliveredKnown int64
	paymentsPendingAck       int64
	paymentsPendingAckKnown  int64

	// Configuration
	maxBodySize  int64 // maximum body size in bytes
	readTimeout  time.Duration
	writeTimeout time.Duration
	idleTimeout  time.Duration

	// Metrics collection
	mu sync.RWMutex

	// metricsInterval / queueCheckInterval are the background inspection
	// periods; zero values fall back to the product defaults (30s / 10s).
	// Tests inject short periods to drive the loop bodies deterministically.
	metricsInterval    time.Duration
	queueCheckInterval time.Duration
}

var (
	Version   = "dev"
	GitCommit = "unknown"
	BuildTime = ""

	listenAddr   string
	sharedSecret string
	skewSeconds  int

	// Rate limiting
	rateLimitRPS int
	rateBurst    int

	// HTTP timeouts
	readTimeoutSec  int
	writeTimeoutSec int
	idleTimeoutSec  int

	// Body size limit
	maxBodySizeMB int
)

var rootCmd = &cobra.Command{
	Use:   "croupier-ingest",
	Short: "Croupier Analytics Ingest 服务",
	Long: `极简 Analytics Intake 服务，负责校验签名并将事件写入 MQ。
支持通过命令行参数覆盖监听地址、签名密钥和时间偏移。`,
	RunE: func(cmd *cobra.Command, args []string) error {
		return runIngest()
	},
}

// waitForShutdownFn is the shutdown-wait seam of runIngest: product code
// always uses waitForShutdown; tests inject a fake implementation to finish
// runIngest instantly and inspect the assembled mux. Tests must restore it
// after use.
var waitForShutdownFn = func(svr *http.Server, sig <-chan os.Signal, serverErr <-chan error) error {
	return waitForShutdown(svr, sig, serverErr)
}

// Execute runs the CLI entrypoint.
func Execute() {
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func init() {
	rootCmd.Version = shortVersion()
	rootCmd.SetVersionTemplate("{{printf \"%s\\n\" .Version}}")

	rootCmd.PersistentFlags().StringVar(&listenAddr, "addr", envOrDefault("INGEST_ADDR", ":8088"), "HTTP 监听地址 (默认读取 INGEST_ADDR)")
	rootCmd.PersistentFlags().StringVar(&sharedSecret, "secret", envOrDefault("ANALYTICS_INGEST_SECRET", ""), "签名校验密钥 (默认读取 ANALYTICS_INGEST_SECRET)")
	rootCmd.PersistentFlags().IntVar(&skewSeconds, "skew", envOrDefaultInt("ANALYTICS_INGEST_SKEW", 300), "允许的时间戳偏差 (秒)")

	// Rate limiting flags
	rootCmd.PersistentFlags().IntVar(&rateLimitRPS, "rate-limit", envOrDefaultInt("ANALYTICS_INGEST_RATE_LIMIT", 1000), "每秒请求限制 (RPS)")
	rootCmd.PersistentFlags().IntVar(&rateBurst, "rate-burst", envOrDefaultInt("ANALYTICS_INGEST_RATE_BURST", 100), "突发请求限制")

	// HTTP timeout flags
	rootCmd.PersistentFlags().IntVar(&readTimeoutSec, "read-timeout", envOrDefaultInt("ANALYTICS_INGEST_READ_TIMEOUT", 10), "读取超时 (秒)")
	rootCmd.PersistentFlags().IntVar(&writeTimeoutSec, "write-timeout", envOrDefaultInt("ANALYTICS_INGEST_WRITE_TIMEOUT", 10), "写入超时 (秒)")
	rootCmd.PersistentFlags().IntVar(&idleTimeoutSec, "idle-timeout", envOrDefaultInt("ANALYTICS_INGEST_IDLE_TIMEOUT", 60), "空闲超时 (秒)")

	// Body size limit
	rootCmd.PersistentFlags().IntVar(&maxBodySizeMB, "max-body-size", envOrDefaultInt("ANALYTICS_INGEST_MAX_BODY_MB", 10), "最大请求体大小 (MB)")

	rootCmd.AddCommand(versionCmd)
}

// validateMQCombination (ARCH-013): a startup precheck that rejects
// unsupported analytics MQ combinations. The built-in analytics-worker
// only consumes Redis streams; ANALYTICS_MQ_TYPE=kafka has no built-in
// consumer on the publishing side — without explicit confirmation of an
// external consumer, events would be published into a queue nobody
// consumes, so startup is rejected. The default Redis chain is unaffected
// (the precheck only applies to kafka); no Kafka consumer is added.
func validateMQCombination() error {
	if strings.TrimSpace(os.Getenv("ANALYTICS_MQ_TYPE")) != "kafka" {
		return nil
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("ANALYTICS_MQ_KAFKA_EXTERNAL_CONSUMER")), "true") {
		return nil
	}
	return fmt.Errorf("ANALYTICS_MQ_TYPE=kafka requires an external Kafka consumer: the built-in analytics-worker only consumes Redis streams; set ANALYTICS_MQ_KAFKA_EXTERNAL_CONSUMER=true to confirm")
}

func runIngest() error {
	if err := validateMQCombination(); err != nil {
		return err
	}
	q, err := mq.NewFromEnv()
	if err != nil {
		return fmt.Errorf("init analytics MQ: %w", err)
	}
	defer func() { _ = q.Close() }()

	secret := strings.TrimSpace(sharedSecret)
	if secret == "" {
		log.Println("[ingest] WARN: ANALYTICS_INGEST_SECRET/--secret 未设置，请求将被拒绝")
	}

	perGameSecrets := loadPerGameSecrets()
	dedupeClient := newDedupeClient()
	dedupeTTL := envDuration("ANALYTICS_INGEST_DEDUPE_TTL", 15*time.Minute)

	// Initialize rate limiter
	rateLimiter := rate.NewLimiter(rate.Limit(rateLimitRPS), rateBurst)

	// Convert MB to bytes
	maxBodySize := int64(maxBodySizeMB) * 1024 * 1024

	s := &server{
		q:         q,
		secret:    secret,
		allowSkew: time.Duration(skewSeconds) * time.Second,
		perSecret: perGameSecrets,
		dedupe:    dedupeClient,
		dedupTTL:  dedupeTTL,

		// Rate limiting
		limiter:   rateLimiter,
		rateLimit: rateLimitRPS,
		rateBurst: rateBurst,

		// Configuration
		maxBodySize:  maxBodySize,
		readTimeout:  time.Duration(readTimeoutSec) * time.Second,
		writeTimeout: time.Duration(writeTimeoutSec) * time.Second,
		idleTimeout:  time.Duration(idleTimeoutSec) * time.Second,
	}

	host, port, err := parseListenAddr(strings.TrimSpace(listenAddr), 8088)
	if err != nil {
		return fmt.Errorf("invalid listen addr %q: %w", listenAddr, err)
	}

	// Create HTTP server with standard library
	mux := http.NewServeMux()

	// Health check endpoint
	mux.HandleFunc("/healthz", s.healthzHandler)

	// Ingest endpoints (wrapped with middleware)
	eventsHandler := s.metricsMiddleware(s.rateLimitMiddleware(http.HandlerFunc(s.ingestEvents)))
	paymentsHandler := s.metricsMiddleware(s.rateLimitMiddleware(http.HandlerFunc(s.ingestPayments)))

	mux.Handle("/api/ingest/events", s.authMiddleware(eventsHandler))
	mux.Handle("/api/ingest/payments", s.authMiddleware(paymentsHandler))

	svr := &http.Server{
		Addr:         net.JoinHostPort(host, strconv.Itoa(port)),
		Handler:      mux,
		ReadTimeout:  s.readTimeout,
		WriteTimeout: s.writeTimeout,
		IdleTimeout:  s.idleTimeout,
	}

	// Register shutdown signals before the ready line: a SIGTERM racing the
	// startup window must reach the graceful path, not the default kill.
	shutdown := notifyShutdownSignals()

	addr := net.JoinHostPort(host, strconv.Itoa(port))
	log.Printf("[ingest] listening on %s (rate: %d rps, burst: %d, max body: %d MB)",
		addr, rateLimitRPS, rateBurst, maxBodySizeMB)

	// Start metrics reporter in background
	go s.reportMetrics(context.Background())

	// Start queue monitoring
	go s.monitorQueueBacklog(context.Background())

	// DATA-045: a listener that fails at startup (port occupied) or dies
	// mid-run must take the process down through the exit path instead of
	// being logged away while the process keeps "running" without serving.
	serverErr := make(chan error, 1)
	go func() {
		if err := svr.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
	}()

	// Wait for interrupt signal or listener exit
	return waitForShutdownFn(svr, shutdown, serverErr)
}

// notifyShutdownSignals registers process-level interrupt signals
// (SIGINT/SIGTERM) and returns their channel.
// A previous implementation only created the channel without registering
// the signal source, so Ctrl+C took the default handling and killed the
// process directly; graceful shutdown (including svr.Shutdown draining
// in-flight requests) would never trigger.
func notifyShutdownSignals() <-chan os.Signal {
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	return sigChan
}

func waitForShutdown(svr *http.Server, sig <-chan os.Signal, serverErr <-chan error) error {
	select {
	case err := <-serverErr:
		// DATA-045: the listener died (port occupied at startup, or a
		// mid-run failure) — surface it as the process exit error instead
		// of serving nothing while looking healthy.
		return fmt.Errorf("ingest http server exited: %w", err)
	case <-sig:
	}

	log.Println("[ingest] shutting down...")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	return svr.Shutdown(ctx)
}

func (s *server) healthzHandler(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	eventsPending := atomic.LoadInt64(&s.eventsPending)
	paymentsPending := atomic.LoadInt64(&s.paymentsPending)
	s.mu.RUnlock()

	latencySum := atomic.LoadInt64(&s.latencySum)
	latencyCount := atomic.LoadInt64(&s.latencyCount)
	avgLatencyMs := float64(0)
	if latencyCount > 0 {
		avgLatencyMs = float64(latencySum) / float64(latencyCount) / 1000
	}

	// DATA-047: pending/backlog readings render as null until a valid probe
	// lands — an absent or unreadable queue must not look healthy.
	eventsPendingAny := any(eventsPending)
	if atomic.LoadInt64(&s.eventsPendingValid) == 0 {
		eventsPendingAny = nil
	}
	paymentsPendingAny := any(paymentsPending)
	if atomic.LoadInt64(&s.paymentsPendingValid) == 0 {
		paymentsPendingAny = nil
	}

	var m runtime.MemStats
	runtime.ReadMemStats(&m)

	respondJSON(w, http.StatusOK, map[string]any{
		"status":    "ok",
		"version":   Version,
		"timestamp": time.Now().Unix(),
		"metrics": map[string]interface{}{
			"requests_total":     atomic.LoadInt64(&s.requestsTotal),
			"requests_success":   atomic.LoadInt64(&s.requestsSuccess),
			"requests_error":     atomic.LoadInt64(&s.requestsError),
			"requests_dropped":   atomic.LoadInt64(&s.requestsDropped),
			"events_processed":   atomic.LoadInt64(&s.eventsProcessed),
			"payments_processed": atomic.LoadInt64(&s.paymentsProcessed),
			"validation_errors":  atomic.LoadInt64(&s.validationErrors),
			"queue_errors":       atomic.LoadInt64(&s.queueErrors),
			"auth_errors":        atomic.LoadInt64(&s.authErrors),
			"avg_latency_ms":     avgLatencyMs,
			"events_pending":     eventsPendingAny,
			"payments_pending":   paymentsPendingAny,
			"backlog": map[string]interface{}{
				"events":   s.streamBacklogJSON(&s.eventsRetained, &s.eventsRetainedValid, &s.eventsUndelivered, &s.eventsUndeliveredKnown, &s.eventsPendingAck, &s.eventsPendingAckKnown),
				"payments": s.streamBacklogJSON(&s.paymentsRetained, &s.paymentsRetainedValid, &s.paymentsUndelivered, &s.paymentsUndeliveredKnown, &s.paymentsPendingAck, &s.paymentsPendingAckKnown),
			},
		},
		"system": map[string]interface{}{
			"goroutines":   runtime.NumGoroutine(),
			"mem_alloc_mb": m.Alloc / 1024 / 1024,
			"mem_total_mb": m.TotalAlloc / 1024 / 1024,
			"mem_sys_mb":   m.Sys / 1024 / 1024,
			"gc_cycles":    m.NumGC,
		},
		"config": map[string]interface{}{
			"rate_limit_rps":   rateLimitRPS,
			"rate_burst":       rateBurst,
			"max_body_size_mb": maxBodySizeMB,
			"read_timeout_s":   readTimeoutSec,
			"write_timeout_s":  writeTimeoutSec,
			"idle_timeout_s":   idleTimeoutSec,
		},
	})
}

func parseListenAddr(addr string, defaultPort int) (string, int, error) {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return "0.0.0.0", defaultPort, nil
	}

	if _, _, err := net.SplitHostPort(addr); err != nil {
		// Accept bare port like "8088".
		if n, convErr := strconv.Atoi(addr); convErr == nil && n > 0 {
			return "0.0.0.0", n, nil
		}
	}

	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return "", 0, err
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 {
		return "", 0, fmt.Errorf("invalid port: %q", portStr)
	}
	if strings.TrimSpace(host) == "" {
		host = "0.0.0.0"
	}
	return host, port, nil
}

// authMiddleware validates the timestamp/nonce/signature to prevent
// replay. Signature: base64(HMAC_SHA256(secret, ts + "\n" + nonce + "\n" + sha256(body))).
func (s *server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.secret == "" && len(s.perSecret) == 0 {
			respondJSON(w, http.StatusForbidden, map[string]string{"error": "ingest_disabled"})
			return
		}
		gameID := strings.TrimSpace(r.Header.Get("X-Game-Id"))
		secret := s.secretForGame(gameID)
		if secret == "" {
			respondJSON(w, http.StatusForbidden, map[string]string{"error": "unknown_game"})
			return
		}
		tsStr := strings.TrimSpace(r.Header.Get("X-Timestamp"))
		nonce := strings.TrimSpace(r.Header.Get("X-Nonce"))
		sig := strings.TrimSpace(r.Header.Get("X-Signature"))
		if tsStr == "" || nonce == "" || sig == "" {
			respondJSON(w, http.StatusUnauthorized, map[string]string{"error": "missing_auth_headers"})
			return
		}
		ts, err := strconv.ParseInt(tsStr, 10, 64)
		if err != nil {
			respondJSON(w, http.StatusUnauthorized, map[string]string{"error": "bad_timestamp"})
			return
		}
		now := time.Now().Unix()
		if delta := time.Duration(abs64(now-ts)) * time.Second; delta > s.allowSkew {
			respondJSON(w, http.StatusUnauthorized, map[string]string{"error": "timestamp_skew"})
			return
		}
		// DATA-046: the shared body cap applies before any read. A declared
		// oversize is rejected without touching the body; a chunked upload
		// without Content-Length stops at the cap via MaxBytesReader. The
		// auth digest and the business decoding therefore consume bytes
		// bounded by the same s.maxBodySize — an oversized request can never
		// be fully buffered here just to verify its signature.
		if r.ContentLength > 0 && r.ContentLength > s.maxBodySize {
			s.respondBodyTooLarge(w)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, s.maxBodySize))
		if err != nil {
			if isBodyTooLarge(err) {
				s.respondBodyTooLarge(w)
				return
			}
			respondJSON(w, http.StatusBadRequest, map[string]string{"error": "read_body_failed"})
			return
		}
		sum := sha256.Sum256(body)
		sumHex := hex.EncodeToString(sum[:])
		msg := tsStr + "\n" + nonce + "\n" + sumHex
		mac := hmac.New(sha256.New, []byte(secret))
		_, _ = mac.Write([]byte(msg))
		expected := base64.StdEncoding.EncodeToString(mac.Sum(nil))
		if !hmac.Equal([]byte(expected), []byte(sig)) {
			respondJSON(w, http.StatusUnauthorized, map[string]string{"error": "bad_signature"})
			return
		}
		if s.dedupe != nil {
			if exists, err := s.dedupe.Exists(r.Context(), s.nonceKey(gameID, nonce)).Result(); err == nil && exists > 0 {
				respondJSON(w, http.StatusTooManyRequests, map[string]string{"error": "duplicate_nonce"})
				return
			}
			if err := s.dedupe.SetEx(r.Context(), s.nonceKey(gameID, nonce), 1, s.dedupTTL).Err(); err != nil {
				log.Printf("[ingest] warn: dedupe set failed: %v", err)
			}
		}
		// Put back body for next handler
		r.Body = io.NopCloser(bytes.NewReader(body))
		r.Header.Set("X-Game-Id", gameID)
		next.ServeHTTP(w, r)
	})
}

// isBodyTooLarge reports whether err came from an http.MaxBytesReader cap.
func isBodyTooLarge(err error) bool {
	var maxErr *http.MaxBytesError
	return errors.As(err, &maxErr)
}

// respondBodyTooLarge writes the stable 413 shared by every body-cap site
// (auth gate, business decoders, metrics middleware).
func (s *server) respondBodyTooLarge(w http.ResponseWriter) {
	respondJSON(w, http.StatusRequestEntityTooLarge, map[string]string{
		"error":       "body_too_large",
		"max_size_mb": fmt.Sprintf("%d", maxBodySizeMB),
	})
}

// rateLimitMiddleware implements rate limiting
func (s *server) rateLimitMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.limiter.Allow() {
			atomic.AddInt64(&s.requestsDropped, 1)
			respondJSON(w, http.StatusTooManyRequests, map[string]string{
				"error":       "rate_limit_exceeded",
				"limit":       fmt.Sprintf("%d_rps", s.rateLimit),
				"retry_after": "1s",
			})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// metricsMiddleware tracks request metrics
func (s *server) metricsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		atomic.AddInt64(&s.requestsTotal, 1)

		// Create a response writer to capture status code
		rw := &responseWriter{ResponseWriter: w}

		// Limit body size before reading
		// Note: We limit after auth to ensure we can track metrics
		// In production, you might want to use http.MaxBytesReader
		if r.ContentLength > 0 && r.ContentLength > s.maxBodySize {
			atomic.AddInt64(&s.requestsError, 1)
			respondJSON(rw, http.StatusRequestEntityTooLarge, map[string]string{
				"error":       "body_too_large",
				"max_size_mb": fmt.Sprintf("%d", maxBodySizeMB),
				"actual_size": fmt.Sprintf("%d", r.ContentLength/1024/1024),
			})
			return
		}

		// Serve the request
		// Note: In a real implementation, you might want to replace r.Body with a limited reader
		// For now, we'll read the body and check size in the handlers
		next.ServeHTTP(rw, r)

		// Record latency in microseconds
		duration := time.Since(start)
		durationMicros := duration.Microseconds()
		atomic.AddInt64(&s.latencySum, durationMicros)
		atomic.AddInt64(&s.latencyCount, 1)

		// Record metrics based on status code
		if rw.status >= 200 && rw.status < 400 {
			atomic.AddInt64(&s.requestsSuccess, 1)
		} else {
			atomic.AddInt64(&s.requestsError, 1)
			// Track specific error types
			if rw.status == 400 {
				atomic.AddInt64(&s.validationErrors, 1)
			} else if rw.status == 401 || rw.status == 403 {
				atomic.AddInt64(&s.authErrors, 1)
			} else if rw.status >= 500 {
				atomic.AddInt64(&s.queueErrors, 1)
			}
		}

		// Log slow requests
		if duration > time.Second {
			log.Printf("[ingest] slow request: %s %s took %v (status: %d)", r.Method, r.URL.Path, duration, rw.status)
		}
	})
}

// responseWriter wraps http.ResponseWriter to capture status code
type responseWriter struct {
	http.ResponseWriter
	status int
}

func (rw *responseWriter) WriteHeader(code int) {
	rw.status = code
	rw.ResponseWriter.WriteHeader(code)
}

// ingestEvents accepts an array of generic events and writes to MQ:
// analytics:events
func (s *server) ingestEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Read body with size limit
	limitedReader := http.MaxBytesReader(w, r.Body, int64(s.maxBodySize))
	var arr []map[string]any
	// UseNumber: JSON numbers keep their json.Number original literal, not
	// float64 (DATA-018: values such as amounts round-trip losslessly,
	// digit-for-digit).
	dec := json.NewDecoder(limitedReader)
	dec.UseNumber()
	if err := dec.Decode(&arr); err != nil {
		// DATA-046: detect the size cap by error type, not by message text.
		if isBodyTooLarge(err) {
			s.respondBodyTooLarge(w)
			return
		}
		respondJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_payload"})
		return
	}
	gameID := strings.TrimSpace(r.Header.Get("X-Game-Id"))
	// Validate the entire batch before publishing: when item N is invalid,
	// return its position and enqueue nothing from the batch — no partial
	// success where "earlier items were enqueued but the response was 400".
	for i, e := range arr {
		if err := validateEventPayload(e, gameID); err != nil {
			respondJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "invalid_payload",
				"message": fmt.Sprintf("batch item %d invalid: %v", i, err),
				"details": map[string]any{"index": i, "reason": err.Error()},
			})
			return
		}
	}
	for i, e := range arr {
		if err := s.q.PublishEvent(e); err != nil {
			// Partial success must be explicitly disclosed: items 0..i-1
			// were enqueued. The client can reconcile by retrying the whole
			// batch with the same content — duplicates converge on the
			// ClickHouse side by the natural event_id key.
			respondJSON(w, http.StatusInternalServerError, map[string]any{
				"error":   "queue_write_failed",
				"message": fmt.Sprintf("batch partially enqueued: items 0..%d accepted, item %d failed", i, i),
				"details": map[string]any{"enqueued": i, "failed_index": i, "total": len(arr)},
			})
			return
		}
		atomic.AddInt64(&s.eventsProcessed, 1)
	}
	w.WriteHeader(http.StatusAccepted)
}

// ingestPayments accepts an array of payment events and writes to MQ:
// analytics:payments
func (s *server) ingestPayments(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Read body with size limit
	limitedReader := http.MaxBytesReader(w, r.Body, int64(s.maxBodySize))
	var arr []map[string]any
	// UseNumber as in ingestEvents: amount precision requires the original
	// numeric literal (DATA-018).
	dec := json.NewDecoder(limitedReader)
	dec.UseNumber()
	if err := dec.Decode(&arr); err != nil {
		// DATA-046: detect the size cap by error type, not by message text.
		if isBodyTooLarge(err) {
			s.respondBodyTooLarge(w)
			return
		}
		respondJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_payload"})
		return
	}
	gameID := strings.TrimSpace(r.Header.Get("X-Game-Id"))
	// Same as ingestEvents: validate the whole batch before publishing; an
	// invalid batch enqueues nothing and returns the item position.
	for i, e := range arr {
		if err := validatePaymentPayload(e, gameID); err != nil {
			respondJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "invalid_payload",
				"message": fmt.Sprintf("batch item %d invalid: %v", i, err),
				"details": map[string]any{"index": i, "reason": err.Error()},
			})
			return
		}
	}
	for i, e := range arr {
		if err := s.q.PublishPayment(e); err != nil {
			// Same as ingestEvents: partial success explicitly discloses the
			// enqueued prefix and the failing position.
			respondJSON(w, http.StatusInternalServerError, map[string]any{
				"error":   "queue_write_failed",
				"message": fmt.Sprintf("batch partially enqueued: items 0..%d accepted, item %d failed", i, i),
				"details": map[string]any{"enqueued": i, "failed_index": i, "total": len(arr)},
			})
			return
		}
		atomic.AddInt64(&s.paymentsProcessed, 1)
	}
	w.WriteHeader(http.StatusAccepted)
}

func abs64(x int64) int64 {
	if x < 0 {
		return -x
	}
	return x
}

func respondJSON(w http.ResponseWriter, code int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(data)
}

func (s *server) secretForGame(gameID string) string {
	if gameID != "" {
		if sec := s.perSecret[gameID]; sec != "" {
			return sec
		}
	}
	return s.secret
}

func (s *server) nonceKey(gameID, nonce string) string {
	if gameID == "" {
		gameID = "default"
	}
	return fmt.Sprintf("ingest:nonce:%s:%s", gameID, nonce)
}

func validateEventPayload(evt map[string]any, headerGame string) error {
	required := []string{"game_id", "env", "ts", "event"}
	for _, k := range required {
		if mapString(evt, k) == "" {
			return fmt.Errorf("missing %s", k)
		}
	}
	if headerGame != "" && mapString(evt, "game_id") != headerGame {
		return fmt.Errorf("game_id mismatch")
	}
	// DATA-002 (D2): canonicalize OTel aliases at the ingest boundary so raw
	// rows and worker aggregation share one event vocabulary.
	canonical := contract.NormalizeEvent(mapString(evt, "event"))
	if canonical == "" {
		return fmt.Errorf("missing event")
	}
	evt["event"] = canonical
	return nil
}

func validatePaymentPayload(pay map[string]any, headerGame string) error {
	required := []string{"game_id", "env", "ts", "order_id", "status"}
	for _, k := range required {
		if mapString(pay, k) == "" {
			return fmt.Errorf("missing %s", k)
		}
	}
	if headerGame != "" && mapString(pay, "game_id") != headerGame {
		return fmt.Errorf("game_id mismatch")
	}
	// DATA-002 (D7): payment status closed set (paid/refunded/failed; the
	// legacy "success" spelling normalizes to "paid"). Unknown states are
	// refused at the boundary instead of silently dropped downstream.
	canonicalStatus, ok := contract.NormalizePaymentStatus(mapString(pay, "status"))
	if !ok {
		return fmt.Errorf("invalid status %q", mapString(pay, "status"))
	}
	pay["status"] = canonicalStatus
	// DATA-018: amounts accept only positive integers within the uint64
	// range (json.Number parsed digit-for-digit under UseNumber decoding);
	// fractional values, negatives and out-of-range values are rejected.
	amount, err := paymentAmountCents(pay)
	if err != nil {
		return err
	}
	if amount == 0 {
		return fmt.Errorf("amount_cents required")
	}
	return nil
}

// paymentAmountCents precisely parses amount_cents: json.Number goes
// through ParseUint (no float64 round-trip); all other forms are rejected.
func paymentAmountCents(pay map[string]any) (uint64, error) {
	v, ok := pay["amount_cents"]
	if !ok {
		return 0, nil
	}
	switch t := v.(type) {
	case json.Number:
		n, err := strconv.ParseUint(t.String(), 10, 64)
		if err != nil {
			return 0, fmt.Errorf("amount_cents must be a positive integer")
		}
		return n, nil
	default:
		return 0, fmt.Errorf("amount_cents must be a positive integer")
	}
}

func loadPerGameSecrets() map[string]string {
	out := map[string]string{}
	raw := strings.TrimSpace(os.Getenv("ANALYTICS_INGEST_SECRETS"))
	if raw == "" {
		return out
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		log.Printf("[ingest] WARN: failed to parse ANALYTICS_INGEST_SECRETS: %v", err)
		return map[string]string{}
	}
	return out
}

func newDedupeClient() redis.Cmdable {
	url := strings.TrimSpace(os.Getenv("INGEST_REDIS_URL"))
	if url == "" {
		url = strings.TrimSpace(os.Getenv("REDIS_URL"))
	}
	if url == "" {
		return nil
	}
	opt, err := redis.ParseURL(url)
	if err != nil {
		log.Printf("[ingest] WARN: failed to parse INGEST_REDIS_URL: %v", err)
		return nil
	}
	return redis.NewClient(opt)
}

func envDuration(key string, def time.Duration) time.Duration {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return def
}

func mapString(m map[string]any, key string) string {
	if v, ok := m[key]; ok {
		switch t := v.(type) {
		case string:
			return t
		case []byte:
			return string(t)
		}
	}
	return ""
}

func shortVersion() string {
	switch {
	case GitCommit == "unknown" && BuildTime == "":
		return Version
	case BuildTime == "":
		return fmt.Sprintf("%s (%s)", Version, GitCommit)
	default:
		return fmt.Sprintf("%s (%s, built %s)", Version, GitCommit, BuildTime)
	}
}

func envOrDefault(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func envOrDefaultInt(key string, def int) int {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return def
}

// monitorQueueBacklog periodically checks queue backlog
func (s *server) monitorQueueBacklog(ctx context.Context) {
	interval := s.queueCheckInterval
	if interval <= 0 {
		interval = 10 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.sampleQueueBacklog()
		}
	}
}

// sampleQueueBacklog one round of backlog sampling: reads consumer-group
// progress split (DATA-047: retained length, undelivered lag, and
// delivered-but-unacked are reported separately); on error the previous
// readings are kept and queueLastCheck is still advanced. XLEN no longer
// stands in for backlog — after consumption + ACK, backlog should fall
// even if the physical length is unchanged; queues without a
// BacklogReporter (such as Kafka) stay unknown rather than faking zero.
func (s *server) sampleQueueBacklog() {
	if br, ok := s.q.(mq.BacklogReporter); ok {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		if bl, err := br.Backlog(ctx); err == nil {
			s.storeStreamBacklog(&s.eventsRetained, &s.eventsRetainedValid, &s.eventsUndelivered, &s.eventsUndeliveredKnown, &s.eventsPendingAck, &s.eventsPendingAckKnown, bl.Events)
			s.storeStreamBacklog(&s.paymentsRetained, &s.paymentsRetainedValid, &s.paymentsUndelivered, &s.paymentsUndeliveredKnown, &s.paymentsPendingAck, &s.paymentsPendingAckKnown, bl.Payments)
			s.storePendingSummary(&s.eventsPending, &s.eventsPendingValid, bl.Events)
			s.storePendingSummary(&s.paymentsPending, &s.paymentsPendingValid, bl.Payments)
		}
		cancel()
	}
	s.queueLastCheck = time.Now()
}

// storeStreamBacklog stores one stream's split readings; nil components
// reset to unknown.
func (s *server) storeStreamBacklog(retained, retainedValid, undelivered, undeliveredKnown, pendingAck, pendingAckKnown *int64, b mq.StreamBacklog) {
	atomic.StoreInt64(retained, b.Retained)
	atomic.StoreInt64(retainedValid, 1)
	if b.Undelivered != nil {
		atomic.StoreInt64(undelivered, *b.Undelivered)
		atomic.StoreInt64(undeliveredKnown, 1)
	} else {
		atomic.StoreInt64(undeliveredKnown, 0)
	}
	if b.PendingAck != nil {
		atomic.StoreInt64(pendingAck, *b.PendingAck)
		atomic.StoreInt64(pendingAckKnown, 1)
	} else {
		atomic.StoreInt64(pendingAckKnown, 0)
	}
}

// storePendingSummary derives the legacy events_pending/payments_pending
// fields: when both undelivered and pending-ack are known it is their sum;
// otherwise it is marked unknown (rendered as null).
func (s *server) storePendingSummary(pending, valid *int64, b mq.StreamBacklog) {
	if b.Undelivered != nil && b.PendingAck != nil {
		atomic.StoreInt64(pending, *b.Undelivered+*b.PendingAck)
		atomic.StoreInt64(valid, 1)
	} else {
		atomic.StoreInt64(valid, 0)
	}
}

// streamBacklogJSON renders the DATA-047 split for one stream; nil
// components mean unknown (JSON null).
func (s *server) streamBacklogJSON(retained, retainedValid, undelivered, undeliveredKnown, pendingAck, pendingAckKnown *int64) map[string]interface{} {
	m := map[string]interface{}{"retained": nil, "undelivered": nil, "pendingAck": nil}
	if atomic.LoadInt64(retainedValid) == 1 {
		m["retained"] = atomic.LoadInt64(retained)
	}
	if atomic.LoadInt64(undeliveredKnown) == 1 {
		m["undelivered"] = atomic.LoadInt64(undelivered)
	}
	if atomic.LoadInt64(pendingAckKnown) == 1 {
		m["pendingAck"] = atomic.LoadInt64(pendingAck)
	}
	return m
}

// reportMetrics periodically reports detailed metrics
func (s *server) reportMetrics(ctx context.Context) {
	interval := s.metricsInterval
	if interval <= 0 {
		interval = 30 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.reportMetricsOnce()
		}
	}
}

// reportMetricsOnce single-round metric output: throughput/backlog/latency
// logs, error-rate and backlog alerts, plus periodic reset of the latency
// counters.
func (s *server) reportMetricsOnce() {
	total := atomic.LoadInt64(&s.requestsTotal)
	success := atomic.LoadInt64(&s.requestsSuccess)
	error := atomic.LoadInt64(&s.requestsError)
	dropped := atomic.LoadInt64(&s.requestsDropped)

	events := atomic.LoadInt64(&s.eventsProcessed)
	payments := atomic.LoadInt64(&s.paymentsProcessed)
	validationErrs := atomic.LoadInt64(&s.validationErrors)
	queueErrs := atomic.LoadInt64(&s.queueErrors)
	authErrs := atomic.LoadInt64(&s.authErrors)

	// Calculate QPS
	qps := float64(total) / 30.0

	// Calculate average latency
	latencySum := atomic.LoadInt64(&s.latencySum)
	latencyCount := atomic.LoadInt64(&s.latencyCount)
	avgLatencyMs := float64(0)
	if latencyCount > 0 {
		avgLatencyMs = float64(latencySum) / float64(latencyCount) / 1000
	}

	// Get queue backlog
	s.mu.RLock()
	eventsPending := atomic.LoadInt64(&s.eventsPending)
	paymentsPending := atomic.LoadInt64(&s.paymentsPending)
	s.mu.RUnlock()

	// Log detailed metrics
	log.Printf("[ingest] metrics - qps: %.2f, total: %d, success: %d, error: %d, dropped: %d",
		qps, total, success, error, dropped)
	log.Printf("[ingest] events - processed: %d, pending: %d", events, eventsPending)
	log.Printf("[ingest] payments - processed: %d, pending: %d", payments, paymentsPending)
	log.Printf("[ingest] errors - validation: %d, queue: %d, auth: %d", validationErrs, queueErrs, authErrs)
	log.Printf("[ingest] latency - avg: %.2fms, samples: %d", avgLatencyMs, latencyCount)

	// Alert on high error rate
	if total > 0 {
		errorRate := float64(error) / float64(total) * 100
		if errorRate > 10 { // Alert if error rate > 10%
			log.Printf("[ingest] ALERT: High error rate: %.2f%%", errorRate)
		}
	}

	// Alert on queue backlog
	if eventsPending > 10000 {
		log.Printf("[ingest] ALERT: High events backlog: %d", eventsPending)
	}
	if paymentsPending > 10000 {
		log.Printf("[ingest] ALERT: High payments backlog: %d", paymentsPending)
	}

	// Alert on high latency
	if avgLatencyMs > 1000 { // Alert if avg latency > 1 second
		log.Printf("[ingest] ALERT: High latency: %.2fms", avgLatencyMs)
	}

	// Reset counters periodically to avoid overflow
	if latencyCount > 1000000 {
		atomic.StoreInt64(&s.latencySum, 0)
		atomic.StoreInt64(&s.latencyCount, 0)
	}
}
