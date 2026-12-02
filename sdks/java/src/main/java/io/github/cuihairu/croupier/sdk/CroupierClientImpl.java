package io.github.cuihairu.croupier.sdk;

import io.github.cuihairu.croupier.sdk.transport.Protocol;
import io.github.cuihairu.croupier.sdk.transport.TCPTransport;
import io.github.cuihairu.croupier.sdk.transport.TransportAddresses;
import io.github.cuihairu.croupier.sdk.transport.TransportClient;
import io.github.cuihairu.croupier.sdk.invoker.InvokeOptions;
import io.github.cuihairu.croupier.sdk.invoker.Invoker;
import io.github.cuihairu.croupier.sdk.invoker.InvokerConfig;
import io.github.cuihairu.croupier.sdk.invoker.InvokerException;
import io.github.cuihairu.croupier.sdk.invoker.TaskEventInfo;
import io.github.cuihairu.croupier.sdk.invoker.InvokerImpl;
import io.github.cuihairu.croupier.sdk.wire.SdkWireMessages;
import org.reactivestreams.Publisher;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Objects;
import java.util.UUID;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.CompletionException;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.CopyOnWriteArrayList;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicLong;
import java.util.concurrent.atomic.AtomicReference;
import java.util.concurrent.locks.ReentrantLock;
import java.util.function.BiFunction;
import java.util.stream.Collectors;
import java.util.zip.GZIPOutputStream;

/**
 * Default implementation of CroupierClient.
 *
 * Note: This is a refactored version without gRPC dependencies.
 * Transport layer should be implemented separately.
 */
public class CroupierClientImpl implements CroupierClient {
    private static final Logger logger = LoggerFactory.getLogger(CroupierClientImpl.class);

    private final ClientConfig config;
    private final Map<String, FunctionHandler> handlers = new ConcurrentHashMap<>();
    private final Map<String, FunctionDescriptor> descriptors = new ConcurrentHashMap<>();
    private final Map<String, LocalTaskState> localTasks = new ConcurrentHashMap<>();
    private final BiFunction<String, Integer, TransportClient> transportFactory;

    private final AtomicBoolean connected = new AtomicBoolean(false);
    private final AtomicBoolean serving = new AtomicBoolean(false);
    private final AtomicBoolean reconnecting = new AtomicBoolean(false);
    // Drain state: set when a ProviderDrainRequest is received -- rejects new Invoke
    // calls and reuses recoverConnection to restore the session once in-flight calls
    // reach zero (aligned with the C# reference implementation).
    private final AtomicBoolean draining = new AtomicBoolean(false);
    private final java.util.concurrent.atomic.AtomicLong inflightCalls =
        new java.util.concurrent.atomic.AtomicLong(0);

    private volatile TransportClient transport;
    private volatile String sessionId = "";
    private volatile boolean stopHeartbeat;
    private Thread heartbeatThread;
    private final Invoker invoker;

    // AUD-071 lifecycle mutual exclusion: transport publishing during connect and cleanup
    // during stop/close are serialized within the same lock -- previously stop only cleaned
    // up "already published" connections, so stopping while a handshake was in flight allowed
    // a late connect result to revive a stopped client (transport re-attached, connected set
    // true, heartbeat/manifest background actions started as normal).
    private final ReentrantLock lifecycleLock = new ReentrantLock();
    // Shutdown generation: incremented by stop()/close(). Handshakes capture the
    // generation before starting; the publish point rejects late results and releases
    // the transport if the generation has changed.
    private final AtomicLong lifecycleEpoch = new AtomicLong();
    // Single-flight handshake: concurrent connects share one effective handshake; no duplicate dials.
    private final AtomicReference<CompletableFuture<Void>> inFlightConnect = new AtomicReference<>();

    public CroupierClientImpl(ClientConfig config) {
        this(config, createTransportFactory(config));
    }

    private static BiFunction<String, Integer, TransportClient> createTransportFactory(ClientConfig config) {
        // TCP transport: parse host:port
        return (address, timeout) -> {
            String[] parts = address.replace("tcp://", "").split(":");
            String host = parts[0];
            int port = parts.length > 1 ? Integer.parseInt(parts[1]) : 19091;
            // AUD-107: explicit secure mode (insecure=false) uses the PEM TLS factory +
            // endpoint name validation; the first connect and reconnects share the same
            // factory branch, re-reading certificates on every dial. Dev mode
            // (insecure=true, default) keeps plaintext construction unchanged.
            if (config.isInsecure()) {
                return new TCPTransport(host, port, timeout);
            }
            javax.net.ssl.SSLSocketFactory tlsFactory;
            try {
                char[] keyPassword = config.getKeyStorePassword() == null
                    ? null : config.getKeyStorePassword().toCharArray();
                tlsFactory = io.github.cuihairu.croupier.sdk.transport.TlsSocketFactory.create(
                    config.getCaFile(), config.getCertFile(), config.getKeyFile(), keyPassword);
            } catch (IOException | java.security.GeneralSecurityException e) {
                throw new IllegalStateException("failed to build TLS transport factory: " + e.getMessage(), e);
            }
            return new TCPTransport(host, port, timeout, tlsFactory, config.getServerName());
        };
    }

    CroupierClientImpl(
        ClientConfig config,
        BiFunction<String, Integer, TransportClient> transportFactory
    ) {
        this.config = Objects.requireNonNull(config, "config");
        this.transportFactory = transportFactory;
        validateConfig();
        logger.info("Initialized CroupierClient for game '{}' in '{}' environment",
                   config.getGameId(), config.getEnv());

        // Provider-side helper for Agent TCP task protocol. Public L3 callers
        // must use CroupierSDK.createInvoker(), which returns ServerHttpInvoker.
        InvokerConfig invokerConfig = InvokerConfig.builder()
            .address(config.getAgentAddr())
            .build();
        this.invoker = new InvokerImpl(invokerConfig, transportFactory);
    }

    @Override
    public void registerFunction(FunctionDescriptor descriptor, FunctionHandler handler) throws CroupierException {
        if (connected.get() || serving.get()) {
            throw new CroupierException("Cannot register functions after client has connected");
        }

        validateFunctionDescriptor(descriptor);

        handlers.put(descriptor.getId(), handler);
        descriptors.put(descriptor.getId(), descriptor);

        logger.info("Registered function: {} (version: {})", descriptor.getId(), descriptor.getVersion());
    }

    @Override
    public CompletableFuture<Void> connect() {
        if (connected.get()) {
            return CompletableFuture.completedFuture(null);
        }

        // AUD-071 single-flight: concurrent connects share one effective handshake;
        // stop/close while a handshake is in flight completes that future exceptionally,
        // and late results are rejected at publishConnection's generation check, so the
        // client is no longer revived.
        while (true) {
            CompletableFuture<Void> existing = inFlightConnect.get();
            if (existing == null) {
                CompletableFuture<Void> attempt = new CompletableFuture<>();
                if (inFlightConnect.compareAndSet(null, attempt)) {
                    startConnectAttempt(attempt);
                    return attempt;
                }
                continue; // failed to claim the slot: re-read and join the winner's handshake
            }
            if (!existing.isDone()) {
                return existing;
            }
            // A completed (failed/rejected) placeholder future must not be handed to new callers
            inFlightConnect.compareAndSet(existing, null);
        }
    }

    /** Runs one connect handshake, writing the result into attempt; yields the single-flight slot on success or failure. */
    private void startConnectAttempt(CompletableFuture<Void> attempt) {
        final long capturedEpoch = lifecycleEpoch.get();
        CompletableFuture.runAsync(() -> {
            TransportClient nextTransport = null;
            try {
                if (lifecycleEpoch.get() != capturedEpoch) {
                    throw new CroupierException("Client stopped during connect");
                }
                logger.info("Connecting to Croupier Agent: {}", config.getAgentAddr());

                if (handlers.isEmpty()) {
                    throw new CroupierException("Register at least one function before connecting");
                }

                nextTransport = transportFactory.apply(
                    config.getAgentAddr(),
                    config.getTimeoutSeconds() * 1000
                );
                nextTransport.connect();
                SdkWireMessages.ProviderConnectResponse response = providerConnect(nextTransport);
                if (response.sessionId.isEmpty()) {
                    throw new CroupierException("ProviderConnect returned empty session_id");
                }

                if (!publishConnection(nextTransport, response.sessionId, capturedEpoch)) {
                    // stop/close raced with the handshake: the candidate transport was closed
                    // at the publish point -- do not publish, do not set connected, do not
                    // start heartbeat/manifest background actions.
                    nextTransport = null;
                    throw new CroupierException("Client stopped during connect");
                }
                nextTransport = null; // ownership transferred to this client
                logger.info("Successfully connected");

                // F/review finding #2: control-plane manifest upload is fire-and-forget --
                // a slow/unreachable control plane must not block the registration main
                // path (the method is fail-open internally)
                Thread capabilitiesThread = new Thread(this::maybeRegisterCapabilities);
                capabilitiesThread.setDaemon(true);
                capabilitiesThread.start();
                attempt.complete(null);
            } catch (Exception e) {
                if (nextTransport != null) {
                    nextTransport.close();
                }
                logger.error("Connection failed", e);
                attempt.completeExceptionally(wrapAsyncFailure("Connection failed", e));
            } finally {
                // The placeholder future now reflects this attempt's outcome; yield the single-flight slot for subsequent connects
                inFlightConnect.compareAndSet(attempt, null);
            }
        });
    }

    /**
     * AUD-071: the single publish point for transport/connected/heartbeat. Validates the
     * generation and publishes while holding the lock; stop/close increments the generation
     * under the same lock and cleans up -- the "response arrived but transport not yet
     * published" window no longer exists.
     *
     * @return true means the connection now belongs to the client; false means the
     *         generation has been invalidated, the candidate transport was closed, and
     *         lifecycle state was left untouched
     */
    private boolean publishConnection(TransportClient candidate, String newSessionId, long capturedEpoch) {
        lifecycleLock.lock();
        try {
            if (lifecycleEpoch.get() != capturedEpoch) {
                candidate.close();
                return false;
            }
            TransportClient old = transport;
            transport = candidate;
            sessionId = newSessionId;
            // The first connect must also attach the inbound listener (Agent->Provider
            // calls) -- previously only the reconnect path attached it, so a first-connect
            // client never responded to any agent-initiated call.
            attachInboundListener(candidate);
            connected.set(true);
            if (old != null) {
                old.close();
            }
            startHeartbeatLoop();
            return true;
        } catch (Exception e) {
            logger.error("Failed to publish connection", e);
            candidate.close();
            connected.set(false);
            sessionId = "";
            return false;
        } finally {
            lifecycleLock.unlock();
        }
    }

    @Override
    public void serve() throws CroupierException {
        serveAsync().join();
    }

    @Override
    public CompletableFuture<Void> serveAsync() {
        if (!connected.get()) {
            return connect().thenCompose(v -> doServe());
        } else {
            return doServe();
        }
    }

    private CompletableFuture<Void> doServe() {
        return CompletableFuture.runAsync(() -> {
            try {
                serving.set(true);
                logger.info("Croupier client service started");
                logger.info("Registered functions: {}", handlers.size());

                // Keep serving until stopped
                while (serving.get()) {
                    try {
                        Thread.sleep(100);
                    } catch (InterruptedException e) {
                        Thread.currentThread().interrupt();
                        break;
                    }
                }

                serving.set(false);
                logger.info("Service has stopped");
            } catch (Exception e) {
                serving.set(false);
                throw wrapAsyncFailure("Serving failed", e);
            }
        });
    }

    @Override
    public void stop() {
        // AUD-071: generation increment + state cleanup + in-flight handshake cancellation
        // all happen under the lock. When a handshake response arrives after stop,
        // publishConnection sees the changed generation and releases the candidate transport.
        lifecycleLock.lock();
        try {
            lifecycleEpoch.incrementAndGet();
            serving.set(false);
            connected.set(false);
            sessionId = "";
            CompletableFuture<Void> pending = inFlightConnect.getAndSet(null);
            if (pending != null) {
                // Abort the in-flight handshake: waiters fail immediately; when the dial thread's
                // response arrives later, publishConnection's generation check rejects and releases
                // the late transport.
                pending.completeExceptionally(new CompletionException(
                    new CroupierException("Client stopped during connect")));
            }
            stopHeartbeatLoop();
            closeTransport();
        } finally {
            lifecycleLock.unlock();
        }

        logger.info("Stopping Croupier client...");
        logger.info("Client stopped successfully");
    }

    @Override
    public void close() {
        stop();
        handlers.clear();
        descriptors.clear();
        localTasks.clear();

        // Close invoker
        try {
            invoker.close();
        } catch (InvokerException e) {
            logger.warn("Failed to close invoker", e);
        }
    }

    @Override
    public boolean isConnected() {
        return connected.get();
    }

    @Override
    public boolean isServing() {
        return serving.get();
    }

    @Override
    public String getSessionId() {
        return sessionId;
    }

    // ========== Task Management Methods ==========

    @Override
    public String startTask(String functionId, String payload) throws CroupierException {
        return startTask(functionId, payload, Map.of());
    }

    @Override
    public String startTask(String functionId, String payload, Map<String, String> metadata) throws CroupierException {
        try {
            InvokeOptions options = InvokeOptions.builder()
                .headers(metadata != null ? metadata : Map.of())
                .build();
            return invoker.startTask(functionId, payload, options);
        } catch (InvokerException e) {
            throw new CroupierException("Failed to start task: " + e.getMessage(), e);
        }
    }

    @Override
    public Publisher<TaskEventInfo> streamTask(String taskId) {
        return invoker.streamTask(taskId);
    }

    @Override
    public boolean cancelTask(String taskId) throws CroupierException {
        try {
            invoker.cancelTask(taskId);
            return true;
        } catch (InvokerException e) {
            throw new CroupierException("Failed to cancel task: " + e.getMessage(), e);
        }
    }

    /**
     * Invoke a registered function handler directly.
     */
    public String invoke(String functionId, String payload, Map<String, String> metadata) throws CroupierException {
        FunctionHandler handler = handlers.get(functionId);
        if (handler == null) {
            throw new CroupierException("Function not found: " + functionId);
        }

        String context = toJson(metadata != null ? metadata : Map.of());
        try {
            return handler.handle(context, payload);
        } catch (Exception e) {
            if (e instanceof CroupierException) {
                throw (CroupierException) e;
            }
            throw new CroupierException("Function execution failed: " + e.getMessage(), e);
        }
    }

    private void closeTransport() {
        if (transport != null) {
            transport.close();
            transport = null;
        }
    }

    /**
     * F: upload the capability manifest to the control plane (control_addr).
     * Independent short-lived connection + best-effort: any failure only logs a warning
     * and does not affect the already-established registration connection.
     */
    private void maybeRegisterCapabilities() {
        String controlAddr = config.getControlAddr();
        if (controlAddr == null || controlAddr.isBlank()) {
            return;
        }
        TransportClient controlTransport = null;
        try {
            controlTransport = transportFactory.apply(controlAddr, config.getTimeoutSeconds() * 1000);
            controlTransport.connect();
            SdkWireMessages.RegisterCapabilitiesRequest request =
                new SdkWireMessages.RegisterCapabilitiesRequest(
                    new SdkWireMessages.ProviderMeta(
                        config.getServiceId(),
                        config.getServiceVersion(),
                        config.getProviderLang(),
                        config.getProviderSdk()),
                    getManifestGzipped());
            controlTransport.request(
                Protocol.MSG_REGISTER_CAPABILITIES_REQ,
                SdkWireMessages.encodeRegisterCapabilitiesRequest(request));
            logger.info("Capabilities registered to control plane: {}", controlAddr);
        } catch (Exception e) {
            logger.warn("Failed to register capabilities: {}", e.getMessage());
        } finally {
            if (controlTransport != null) {
                controlTransport.close();
            }
        }
    }

    private SdkWireMessages.ProviderConnectResponse providerConnect(TransportClient nextTransport) throws InvokerException {
        return SdkWireMessages.decodeProviderConnectResponse(
            nextTransport.request(
                Protocol.MSG_PROVIDER_CONNECT_REQUEST,
                SdkWireMessages.encodeProviderConnectRequest(buildProviderConnectRequest())
            )
        );
    }

    private SdkWireMessages.ProviderConnectRequest buildProviderConnectRequest() {
        List<SdkWireMessages.ProviderFunctionDescriptor> functions = descriptors.values().stream()
            .map(this::toWireDescriptor)
            .collect(Collectors.toList());
        // Handshake authentication (CR-FIX-11): authToken is a platform-reserved key; the
        // agent validates and drops it, and it never enters session metadata. When no token
        // is configured, the key is omitted.
        Map<String, String> metadata = Map.of();
        String authToken = config.getAuthToken();
        if (authToken != null && !authToken.isBlank()) {
            metadata = Map.of("authToken", authToken.strip());
        }
        return new SdkWireMessages.ProviderConnectRequest(
            config.getServiceId(),
            config.getServiceVersion(),
            "",
            functions,
            "java",
            SdkInfo.VERSION,
            "croupier-java-sdk",
            "1.0.0",
            metadata
        );
    }

    private SdkWireMessages.ProviderFunctionDescriptor toWireDescriptor(FunctionDescriptor descriptor) {
        return new SdkWireMessages.ProviderFunctionDescriptor(
            descriptor.getId(),
            descriptor.getVersion(),
            descriptor.getTags(),
            descriptor.getSummary(),
            descriptor.getDescription(),
            descriptor.getOperationId(),
            descriptor.isDeprecated(),
            descriptor.getInputSchema(),
            descriptor.getOutputSchema(),
            descriptor.getResource(),
            descriptor.getOperation(),
            descriptor.getCapability(),
            descriptor.getExecution(),
            descriptor.isApprovalRequired(),
            descriptor.getApprovalPolicyKey(),
            descriptor.getRisk(),
            descriptor.isEnabled(),
            descriptor.getPermission()
        );
    }

    private void startHeartbeatLoop() {
        stopHeartbeatLoop();
        stopHeartbeat = false;
        heartbeatThread = new Thread(() -> {
            long intervalMillis = Math.max(config.getHeartbeatInterval(), 1) * 1000L;
            int consecutiveFailures = 0;
            final int maxFailures = 2;
            while (!stopHeartbeat) {
                try {
                    Thread.sleep(intervalMillis);
                    if (!stopHeartbeat && connected.get() && transport != null && !sessionId.isEmpty()) {
                        sendHeartbeat();
                        consecutiveFailures = 0;
                    }
                } catch (InterruptedException e) {
                    Thread.currentThread().interrupt();
                    break;
                } catch (Exception e) {
                    consecutiveFailures++;
                    logger.warn("Heartbeat failed ({}/{}): {}", consecutiveFailures, maxFailures, e.getMessage());
                    if (consecutiveFailures >= maxFailures && serving.get()) {
                        logger.error("Heartbeat failed {} times, triggering reconnect", maxFailures);
                        connected.set(false);
                        recoverConnection();
                        consecutiveFailures = 0;
                    }
                }
            }
        }, "croupier-java-client-heartbeat");
        heartbeatThread.setDaemon(true);
        heartbeatThread.start();
    }

    private void stopHeartbeatLoop() {
        stopHeartbeat = true;
        if (heartbeatThread != null) {
            heartbeatThread.interrupt();
            try {
                heartbeatThread.join(1000L);
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();
            } finally {
                heartbeatThread = null;
            }
        }
    }

    private void sendHeartbeat() throws InvokerException {
        transport.request(
            Protocol.MSG_PROVIDER_HEARTBEAT_REQUEST,
            SdkWireMessages.encodeHeartbeatRequest(new SdkWireMessages.HeartbeatRequest(
                config.getServiceId(),
                sessionId
            ))
        );
    }

    /**
     * Attempts to reconnect to the agent with exponential backoff.
     * Called when heartbeat fails or the connection is lost.
     * Uses the ReconnectConfig from ClientConfig for backoff parameters.
     */
    private void recoverConnection() {
        // Ensure only one recovery attempt runs at a time
        if (!reconnecting.compareAndSet(false, true)) {
            return;
        }

        Thread recoveryThread = new Thread(() -> {
            try {
                final long recoveryEpoch = lifecycleEpoch.get();
                stopHeartbeatLoop();
                closeTransport();
                sessionId = "";

                ReconnectConfig rc = config.getReconnect();
                if (rc == null || !rc.isEnabled()) {
                    logger.warn("Reconnection is disabled; service will remain disconnected");
                    return;
                }

                long delayMs = rc.getInitialDelayMs();
                long maxDelayMs = rc.getMaxDelayMs();
                int attempt = 0;

                while (serving.get() && !Thread.currentThread().isInterrupted()) {
                    attempt++;
                    if (rc.getMaxAttempts() > 0 && attempt > rc.getMaxAttempts()) {
                        logger.error("Max reconnection attempts ({}) exceeded", rc.getMaxAttempts());
                        return;
                    }

                    logger.info("Reconnection attempt {}...", attempt);
                    try {
                        reconnectOnce();
                        // AUD-071: the reconnected transport was already published under the lock in
                        // reconnectOnce, but stop/close may immediately follow -- re-verify the
                        // generation under the lock to avoid "a stopped client being set connected /
                        // having its heartbeat restarted by the recovery thread".
                        lifecycleLock.lock();
                        try {
                            if (lifecycleEpoch.get() != recoveryEpoch) {
                                logger.warn("Client stopped during reconnection; discarding recovered session");
                                return;
                            }
                            connected.set(true);
                            startHeartbeatLoop();
                        } finally {
                            lifecycleLock.unlock();
                        }
                        logger.info("Reconnected successfully after {} attempts", attempt);
                        return;
                    } catch (Exception e) {
                        logger.warn("Reconnection attempt {} failed: {}", attempt, e.getMessage());
                    }

                    // Backoff with jitter
                    long jitter = (long) (delayMs * rc.getJitterFactor());
                    long actualDelay = delayMs + (long) (Math.random() * (2 * jitter + 1)) - jitter;
                    try {
                        Thread.sleep(Math.max(actualDelay, 1));
                    } catch (InterruptedException e) {
                        Thread.currentThread().interrupt();
                        return;
                    }

                    delayMs = (long) (delayMs * rc.getBackoffMultiplier());
                    if (delayMs > maxDelayMs) {
                        delayMs = maxDelayMs;
                    }
                }
            } finally {
                reconnecting.set(false);
            }
        }, "croupier-java-client-reconnect");
        recoveryThread.setDaemon(true);
        recoveryThread.start();
    }

    /**
     * Performs a single reconnection attempt: dial + provider connect.
     * Throws on any failure so the caller can backoff and retry.
     */
    private void reconnectOnce() throws Exception {
        if (handlers.isEmpty()) {
            throw new CroupierException("No functions registered");
        }

        // AUD-071: the same generation guard as connect -- when stop/close races with a
        // reconnect handshake, a late reconnect result must not revive the client.
        final long capturedEpoch = lifecycleEpoch.get();
        TransportClient nextTransport = transportFactory.apply(
            config.getAgentAddr(),
            config.getTimeoutSeconds() * 1000
        );
        try {
            nextTransport.connect();
            SdkWireMessages.ProviderConnectResponse response = providerConnect(nextTransport);
            if (response.sessionId.isEmpty()) {
                nextTransport.close();
                throw new CroupierException("ProviderConnect returned empty session_id");
            }

            TransportClient old;
            lifecycleLock.lock();
            try {
                if (lifecycleEpoch.get() != capturedEpoch) {
                    throw new CroupierException("Client stopped during reconnect");
                }
                old = transport;
                transport = nextTransport;
                sessionId = response.sessionId;
                attachInboundListener(nextTransport);
            } finally {
                lifecycleLock.unlock();
            }
            if (old != null) {
                old.close();
            }

            logger.info("Reconnected and re-registered service {}", config.getServiceId());
        } catch (Exception e) {
            nextTransport.close();
            throw e;
        }
    }

    /** Routes the transport's inbound requests to local handlers (Agent -> Provider calls). */
    private void attachInboundListener(TransportClient client) {
        if (client instanceof io.github.cuihairu.croupier.sdk.transport.TCPTransport tcp) {
            tcp.setInboundListener((msgId, requestId, body) -> handleLocalRequest(msgId, requestId, body));
        }
    }

    private byte[] handleLocalRequest(int msgType, int requestId, byte[] body) throws Exception {
        return switch (msgType) {
            case Protocol.MSG_PROVIDER_DRAIN_REQUEST -> handleDrainRequest(body);
            case Protocol.MSG_INVOKE_REQUEST -> handleInvokeRequest(body);
            case Protocol.MSG_START_TASK_REQUEST -> handleStartTaskRequest(body);
            case Protocol.MSG_STREAM_TASK_REQUEST -> handleStreamTaskRequest(body);
            case Protocol.MSG_CANCEL_TASK_REQUEST -> handleCancelTaskRequest(body);
            case Protocol.MSG_PROVIDER_FILE_PUSH_REQ -> handleFilePushRequest(body);
            // agent keepalive probe: reply with an empty ProviderHeartbeatResponse (pong),
            // aligned with the Go/C++ SDKs -- not responding would cause the agent to
            // declare the session dead and remove it.
            case Protocol.MSG_PROVIDER_HEARTBEAT_REQUEST -> new byte[0];
            default -> throw new CroupierException(
                "Unsupported local request type: " + Protocol.msgIdString(msgType) + " (0x"
                    + Integer.toHexString(msgType) + ")");
        };
    }

    /**
     * Handles the Agent's graceful shutdown request: sets the drain state (rejects new
     * Invokes), then asynchronously waits for in-flight calls to reach zero and reuses
     * recoverConnection to restore the session; the protocol requires an immediate reply
     * with an empty ProviderDrainResponse to acknowledge. Idempotent: repeated drains only
     * get an acknowledgement.
     */
    private byte[] handleDrainRequest(byte[] body) {
        if (draining.compareAndSet(false, true)) {
            SdkWireMessages.ProviderDrainRequest request;
            try {
                request = SdkWireMessages.decodeProviderDrainRequest(body);
                logger.info("Drain requested (session={}, reason={}, retryAfterMs={})",
                    request.sessionId, request.reason, request.retryAfterMs);
            } catch (Exception e) {
                logger.warn("Drain requested (unparsable body)");
                request = null;
            }
            Thread drainThread = new Thread(this::drainAndRecover, "croupier-java-client-drain");
            drainThread.setDaemon(true);
            drainThread.start();
        }
        return SdkWireMessages.encodeProviderDrainResponse();
    }

    private void drainAndRecover() {
        try {
            // Wait for in-flight calls to finish (up to 30 seconds; on timeout just log and continue).
            long deadline = System.currentTimeMillis() + 30_000L;
            while (inflightCalls.get() > 0 && System.currentTimeMillis() < deadline) {
                Thread.sleep(100);
            }
            if (inflightCalls.get() > 0) {
                logger.warn("Drain timeout with {} in-flight call(s) still running", inflightCalls.get());
            }
            if (config.getReconnect() == null || config.getReconnect().isEnabled()) {
                logger.info("Drain complete, reconnecting provider session");
                recoverConnection();
            } else {
                logger.info("Drain complete, auto-reconnect disabled — closing session");
                closeTransport();
            }
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
        } catch (Exception e) {
            logger.error("Drain recovery failed: " + e.getMessage());
        } finally {
            draining.set(false);
        }
    }

    private byte[] handleInvokeRequest(byte[] body) throws Exception {
        // During drain, reject new calls and wait for the Agent to stop delivering them.
        if (draining.get()) {
            return SdkWireMessages.encodeInvokeResponse(
                new SdkWireMessages.InvokeResponse(
                    "{\"error\":\"provider is draining\"}".getBytes(StandardCharsets.UTF_8)));
        }
        inflightCalls.incrementAndGet();
        try {
            return invokeInbound(body);
        } finally {
            inflightCalls.decrementAndGet();
        }
    }

    private byte[] invokeInbound(byte[] body) throws Exception {
        SdkWireMessages.InvokeRequest request = SdkWireMessages.decodeInvokeRequest(body);
        String payload = new String(request.payload, StandardCharsets.UTF_8);

        // Provider-side inbound validation (optional): validate the payload against the
        // function's declared input schema; on failure respond with an error and the handler
        // is not invoked (the server remains the authoritative validator).
        if (config.isValidateInputPayloads()) {
            String validationError = validateInboundPayload(request.functionId, payload);
            if (validationError != null) {
                return SdkWireMessages.encodeInvokeResponse(
                    new SdkWireMessages.InvokeResponse(
                        ("{\"error\":" + io.github.cuihairu.croupier.sdk.invoker.Json.stringify(validationError) + "}")
                            .getBytes(StandardCharsets.UTF_8)));
            }
        }

        String result = invoke(request.functionId, payload, request.metadata);
        return SdkWireMessages.encodeInvokeResponse(
            new SdkWireMessages.InvokeResponse(result.getBytes(StandardCharsets.UTF_8))
        );
    }

    /**
     * F: file delivery receiver (hotpatch P1 transport layer).
     * The whole security chain is enforced: master switch -> size cap -> bare
     * basename only (rejects traversal) -> sha256 -> atomic write into the staging
     * directory. **Does not auto-apply** -- application is orchestrated separately by
     * a later hotpatch runner. Any failure returns an error response.
     */
    private byte[] handleFilePushRequest(byte[] body) throws java.security.NoSuchAlgorithmException {
        SdkWireMessages.FilePushRequest request = SdkWireMessages.decodeFilePushRequest(body);
        String transferId = request.transferId;
        String fileName = request.fileName.trim();
        String contentSha256 = request.contentSha256.trim();
        byte[] data = request.data;

        if (!config.isEnableFileTransfer()) {
            return SdkWireMessages.encodeFilePushResponse(
                new SdkWireMessages.FilePushResponse(transferId, false, "",
                    "file transfer is disabled on this provider"));
        }
        if (transferId.isBlank()) {
            return SdkWireMessages.encodeFilePushResponse(
                new SdkWireMessages.FilePushResponse("", false, "", "transferId is required"));
        }
        if (fileName.isBlank() || fileName.contains("/") || fileName.contains("\\")
                || fileName.contains("..")) {
            return SdkWireMessages.encodeFilePushResponse(
                new SdkWireMessages.FilePushResponse(transferId, false, "",
                    "file name must be a bare basename: \"" + fileName + "\""));
        }
        if (data.length == 0) {
            return SdkWireMessages.encodeFilePushResponse(
                new SdkWireMessages.FilePushResponse(transferId, false, "", "file payload is empty"));
        }
        int maxSize = config.getMaxFileSize() > 0 ? config.getMaxFileSize() : 10 * 1024 * 1024;
        if (data.length > maxSize) {
            return SdkWireMessages.encodeFilePushResponse(
                new SdkWireMessages.FilePushResponse(transferId, false, "",
                    "file size " + data.length + " exceeds max " + maxSize));
        }
        if (contentSha256.isBlank()) {
            return SdkWireMessages.encodeFilePushResponse(
                new SdkWireMessages.FilePushResponse(transferId, false, "", "contentSha256 is required"));
        }
        String actualHex = toHex(java.security.MessageDigest.getInstance("SHA-256").digest(data));
        if (!actualHex.equalsIgnoreCase(contentSha256)) {
            return SdkWireMessages.encodeFilePushResponse(
                new SdkWireMessages.FilePushResponse(transferId, false, "", "checksum mismatch"));
        }

        // Atomic write into the staging directory (tmp + rename)
        try {
            java.nio.file.Path staging = java.nio.file.Paths.get(
                config.getFileStagingDir() == null || config.getFileStagingDir().isBlank()
                    ? "./croupier-staging" : config.getFileStagingDir());
            java.nio.file.Files.createDirectories(staging);
            java.nio.file.Path target = staging.resolve(fileName).normalize();
            if (!target.startsWith(staging)) {
                return SdkWireMessages.encodeFilePushResponse(
                    new SdkWireMessages.FilePushResponse(transferId, false, "",
                        "file name must be a bare basename: \"" + fileName + "\""));
            }
            java.nio.file.Path tmp = staging.resolve(".push-" + transferId);
            java.nio.file.Files.write(tmp, data);
            java.nio.file.Files.move(tmp, target,
                java.nio.file.StandardCopyOption.REPLACE_EXISTING);
            return SdkWireMessages.encodeFilePushResponse(
                new SdkWireMessages.FilePushResponse(transferId, true, target.toString(), ""));
        } catch (Exception e) {
            return SdkWireMessages.encodeFilePushResponse(
                new SdkWireMessages.FilePushResponse(transferId, false, "",
                    "write staging file: " + e.getMessage()));
        }
    }

    private static String toHex(byte[] bytes) {
        StringBuilder sb = new StringBuilder(bytes.length * 2);
        for (byte b : bytes) {
            sb.append(java.lang.String.format("%02x", b));
        }
        return sb.toString();
    }

    /**
     * Provider-side inbound validation (F: semantics aligned with Go/Python/JS/C#):
     * validates the payload against the function's declared input schema. Skipped when
     * the switch is off / the function is not registered / the schema is missing (the
     * server remains the authoritative validator); returns an error message on failure
     * and null on success.
     */
    private String validateInboundPayload(String functionId, String payload) {
        if (!config.isValidateInputPayloads()) {
            return null;
        }
        FunctionDescriptor descriptor = descriptors.get(functionId);
        if (descriptor == null || descriptor.getInputSchema() == null
                || descriptor.getInputSchema().isBlank()) {
            return null;
        }
        List<String> errors = io.github.cuihairu.croupier.sdk.invoker.JsonSchemaValidator.validate(
            payload, descriptor.getInputSchema());
        return errors.isEmpty() ? null : "payload validation failed: " + String.join("; ", errors);
    }

    private byte[] handleStartTaskRequest(byte[] body) throws Exception {
        SdkWireMessages.InvokeRequest request = SdkWireMessages.decodeInvokeRequest(body);
        String functionId = request.functionId;
        FunctionHandler handler = handlers.get(functionId);
        if (handler == null) {
            throw new CroupierException("Function not found: " + functionId);
        }

        // F: inbound validation (same as invoke) -- on failure throw; the task is not started
        if (config.isValidateInputPayloads()) {
            String validationError = validateInboundPayload(
                functionId, new String(request.payload, StandardCharsets.UTF_8));
            if (validationError != null) {
                throw new CroupierException(validationError);
            }
        }

        String payload = new String(request.payload, StandardCharsets.UTF_8);
        String taskId = functionId + "-" + UUID.randomUUID().toString().substring(0, 12);
        LocalTaskState taskState = new LocalTaskState(taskId);
        localTasks.put(taskId, taskState);
        appendLocalTaskEvent(taskState, TaskEventInfo.builder()
            .type("started")
            .taskId(taskId)
            .message("Task started")
            .progress(0)
            .done(false)
            .build());

        String context = toJson(request.metadata);
        Thread worker = new Thread(() -> {
            try {
                String result = handler.handle(context, payload);
                if (taskState.cancelled.get()) {
                    return;
                }
                appendLocalTaskEvent(taskState, TaskEventInfo.builder()
                    .type("completed")
                    .taskId(taskId)
                    .message("Task completed")
                    .progress(100)
                    .payload(result)
                    .done(true)
                    .build());
            } catch (Exception e) {
                if (taskState.cancelled.get()) {
                    return;
                }
                appendLocalTaskEvent(taskState, TaskEventInfo.builder()
                    .type("error")
                    .taskId(taskId)
                    .message(e.getMessage())
                    .error(e.getMessage())
                    .done(true)
                    .build());
            }
        }, "croupier-java-local-task-" + taskId);
        worker.setDaemon(true);
        taskState.worker = worker;
        worker.start();

        return SdkWireMessages.encodeStartTaskResponse(new SdkWireMessages.StartTaskResponse(taskId));
    }

    private byte[] handleStreamTaskRequest(byte[] body) {
        SdkWireMessages.TaskStreamRequest request = SdkWireMessages.decodeTaskStreamRequest(body);
        LocalTaskState state = localTasks.get(request.taskId);
        TaskEventInfo event = state != null ? state.latest() : TaskEventInfo.builder()
            .type("error")
            .taskId(request.taskId)
            .message("Task not found")
            .error("Task not found")
            .done(true)
            .build();

        return SdkWireMessages.encodeTaskEvent(new SdkWireMessages.TaskEvent(
            event.getType(),
            event.getError() != null ? event.getError() : defaultValue(event.getMessage(), ""),
            event.getProgress() != null ? event.getProgress() : 0,
            event.getPayload() != null ? event.getPayload().getBytes(StandardCharsets.UTF_8) : new byte[0]
        ));
    }

    private byte[] handleCancelTaskRequest(byte[] body) {
        SdkWireMessages.CancelTaskRequest request = SdkWireMessages.decodeCancelTaskRequest(body);
        LocalTaskState state = localTasks.get(request.taskId);
        if (state != null && !state.done.get()) {
            state.cancelled.set(true);
            appendLocalTaskEvent(state, TaskEventInfo.builder()
                .type("cancelled")
                .taskId(request.taskId)
                .message("Task cancelled")
                .error("Task cancelled")
                .done(true)
                .build());
        }
        return new byte[0];
    }

    private void appendLocalTaskEvent(LocalTaskState state, TaskEventInfo event) {
        state.events.add(event);
        if (event.isDone()) {
            state.done.set(true);
        }
    }

    private void validateConfig() {
        if (config.getGameId() == null || config.getGameId().trim().isEmpty()) {
            logger.warn("Warning: gameId is required for proper backend separation");
        }

        String env = config.getEnv();
        if (!"development".equals(env) && !"staging".equals(env) && !"production".equals(env)) {
            logger.warn("Warning: Unknown environment '{}'. Valid values: development, staging, production", env);
        }
    }

    private void validateFunctionDescriptor(FunctionDescriptor descriptor) throws CroupierException {
        if (descriptor.getId() == null || descriptor.getId().trim().isEmpty()) {
            throw new CroupierException("Function ID cannot be empty");
        }
        if (descriptor.getVersion() == null || descriptor.getVersion().trim().isEmpty()) {
            throw new CroupierException("Function version cannot be empty");
        }
    }

    private CompletionException wrapAsyncFailure(String message, Exception error) {
        if (error instanceof CompletionException completionException) {
            return completionException;
        }
        if (error instanceof CroupierException croupierException) {
            return new CompletionException(croupierException);
        }
        return new CompletionException(new CroupierException(message, error));
    }

    /**
     * Get local function descriptors for registration.
     */
    public List<ProviderFunctionDescriptor> getLocalFunctions() {
        return descriptors.values().stream()
                .map(desc -> new ProviderFunctionDescriptor(
                    desc.getId(),
                    desc.getVersion(),
                    desc.getCapability(),
                    desc.getExecution()
                ))
                .collect(Collectors.toList());
    }

    /**
     * Build a registration request for the agent.
     */
    public Map<String, Object> getRegisterRequest() {
        List<Map<String, Object>> functions = descriptors.values().stream()
            .map(this::toRegisterFunctionMap)
            .collect(Collectors.toList());
        Map<String, Object> request = new LinkedHashMap<>();
        request.put("serviceId", config.getServiceId());
        request.put("version", config.getServiceVersion());
        request.put("rpcAddr", "");
        request.put("functions", functions);
        return request;
    }

    private Map<String, Object> toRegisterFunctionMap(FunctionDescriptor descriptor) {
        Map<String, Object> function = new LinkedHashMap<>();
        function.put("id", defaultValue(descriptor.getId(), ""));
        function.put("version", defaultVersion(descriptor.getVersion()));
        function.put("tags", descriptor.getTags() == null ? List.of() : List.copyOf(descriptor.getTags()));
        function.put("summary", defaultValue(descriptor.getSummary(), ""));
        function.put("description", defaultValue(descriptor.getDescription(), ""));
        function.put("operationId", defaultValue(descriptor.getOperationId(), descriptor.getId()));
        function.put("deprecated", descriptor.isDeprecated());
        function.put("inputSchema", defaultValue(descriptor.getInputSchema(), ""));
        function.put("outputSchema", defaultValue(descriptor.getOutputSchema(), ""));
        function.put("resource", defaultValue(descriptor.getResource(), ""));
        function.put("operation", defaultValue(descriptor.getOperation(), ""));
        function.put("capability", defaultValue(descriptor.getCapability(), ""));
        function.put("execution", defaultValue(descriptor.getExecution(), ""));
        function.put("risk", defaultValue(descriptor.getRisk(), ""));
        function.put("enabled", descriptor.isEnabled());
        function.put("permission", defaultValue(descriptor.getPermission(), ""));
        return function;
    }

    /**
     * Build provider manifest JSON.
     */
    public byte[] buildManifest() {
        StringBuilder builder = new StringBuilder();
        builder.append("{\"provider\":{");
        builder.append("\"id\":\"").append(escapeJson(defaultValue(config.getServiceId(), "java-service"))).append("\",");
        builder.append("\"version\":\"").append(escapeJson(defaultVersion(config.getServiceVersion()))).append("\",");
        builder.append("\"lang\":\"").append(escapeJson(defaultValue(config.getProviderLang(), "java"))).append("\",");
        builder.append("\"sdk\":\"").append(escapeJson(defaultValue(config.getProviderSdk(), "croupier-java-sdk"))).append("\"}");

        List<FunctionDescriptor> snapshot = descriptors.values().stream().collect(Collectors.toList());
        StringBuilder functionsBuilder = new StringBuilder();
        boolean first = true;
        for (FunctionDescriptor descriptor : snapshot) {
            if (descriptor == null || isNullOrEmpty(descriptor.getId())) {
                continue;
            }
            if (first) {
                functionsBuilder.append("[");
                first = false;
            } else {
                functionsBuilder.append(",");
            }
            functionsBuilder.append("{");
            functionsBuilder.append("\"id\":\"").append(escapeJson(descriptor.getId())).append("\"");
            functionsBuilder.append(",\"version\":\"").append(escapeJson(defaultVersion(descriptor.getVersion()))).append("\"");
            if (descriptor.getTags() != null && !descriptor.getTags().isEmpty()) {
                functionsBuilder.append(",\"tags\":[");
                for (int i = 0; i < descriptor.getTags().size(); i++) {
                    if (i > 0) {
                        functionsBuilder.append(",");
                    }
                    functionsBuilder.append("\"").append(escapeJson(descriptor.getTags().get(i))).append("\"");
                }
                functionsBuilder.append("]");
            }
            if (!isNullOrEmpty(descriptor.getSummary())) {
                functionsBuilder.append(",\"summary\":\"").append(escapeJson(descriptor.getSummary())).append("\"");
            }
            if (!isNullOrEmpty(descriptor.getDescription())) {
                functionsBuilder.append(",\"description\":\"").append(escapeJson(descriptor.getDescription())).append("\"");
            }
            if (!isNullOrEmpty(descriptor.getOperationId())) {
                functionsBuilder.append(",\"operationId\":\"").append(escapeJson(descriptor.getOperationId())).append("\"");
            }
            if (descriptor.isDeprecated()) {
                functionsBuilder.append(",\"deprecated\":true");
            }
            if (!isNullOrEmpty(descriptor.getInputSchema())) {
                functionsBuilder.append(",\"inputSchema\":\"").append(escapeJson(descriptor.getInputSchema())).append("\"");
            }
            if (!isNullOrEmpty(descriptor.getOutputSchema())) {
                functionsBuilder.append(",\"outputSchema\":\"").append(escapeJson(descriptor.getOutputSchema())).append("\"");
            }
            if (!isNullOrEmpty(descriptor.getResource())) {
                functionsBuilder.append(",\"resource\":\"").append(escapeJson(descriptor.getResource())).append("\"");
            }
            if (!isNullOrEmpty(descriptor.getRisk())) {
                functionsBuilder.append(",\"risk\":\"").append(escapeJson(descriptor.getRisk())).append("\"");
            }
            if (!isNullOrEmpty(descriptor.getOperation())) {
                functionsBuilder.append(",\"operation\":\"").append(escapeJson(descriptor.getOperation())).append("\"");
            }
            if (!isNullOrEmpty(descriptor.getCapability())) {
                functionsBuilder.append(",\"capability\":\"").append(escapeJson(descriptor.getCapability())).append("\"");
            }
            if (!isNullOrEmpty(descriptor.getExecution())) {
                functionsBuilder.append(",\"execution\":\"").append(escapeJson(descriptor.getExecution())).append("\"");
            }
            if (!isNullOrEmpty(descriptor.getPermission())) {
                functionsBuilder.append(",\"permission\":\"").append(escapeJson(descriptor.getPermission())).append("\"");
            }
            if (descriptor.isEnabled()) {
                functionsBuilder.append(",\"enabled\":true");
            }
            functionsBuilder.append("}");
        }
        if (!first) {
            functionsBuilder.append("]");
            builder.append(",\"functions\":").append(functionsBuilder);
        }

        builder.append("}");
        return builder.toString().getBytes(StandardCharsets.UTF_8);
    }

    /**
     * Get gzipped manifest.
     */
    public byte[] getManifestGzipped() throws IOException {
        return gzip(buildManifest());
    }

    private String toJson(Map<String, String> map) {
        StringBuilder sb = new StringBuilder("{");
        boolean first = true;
        for (Map.Entry<String, String> entry : map.entrySet()) {
            if (!first) sb.append(",");
            sb.append("\"").append(escapeJson(entry.getKey())).append("\":");
            sb.append("\"").append(escapeJson(entry.getValue())).append("\"");
            first = false;
        }
        sb.append("}");
        return sb.toString();
    }

    private String escapeJson(String value) {
        if (value == null) {
            return "";
        }
        StringBuilder out = new StringBuilder(value.length() + 16);
        for (int i = 0; i < value.length(); i++) {
            char ch = value.charAt(i);
            switch (ch) {
                case '"': out.append("\\\""); break;
                case '\\': out.append("\\\\"); break;
                case '\b': out.append("\\b"); break;
                case '\f': out.append("\\f"); break;
                case '\n': out.append("\\n"); break;
                case '\r': out.append("\\r"); break;
                case '\t': out.append("\\t"); break;
                default:
                    if (ch < 0x20) {
                        out.append(String.format("\\u%04x", (int) ch));
                    } else {
                        out.append(ch);
                    }
            }
        }
        return out.toString();
    }

    private String defaultValue(String value, String fallback) {
        return isNullOrEmpty(value) ? fallback : value;
    }

    private String defaultVersion(String version) {
        return isNullOrEmpty(version) ? "1.0.0" : version;
    }

    private byte[] gzip(byte[] payload) throws IOException {
        ByteArrayOutputStream output = new ByteArrayOutputStream();
        try (GZIPOutputStream gzip = new GZIPOutputStream(output)) {
            gzip.write(payload);
        }
        return output.toByteArray();
    }

    private boolean isNullOrEmpty(String value) {
        return value == null || value.trim().isEmpty();
    }

    private static final class LocalTaskState {
        private final String taskId;
        private final CopyOnWriteArrayList<TaskEventInfo> events = new CopyOnWriteArrayList<>();
        private final AtomicBoolean done = new AtomicBoolean(false);
        private final AtomicBoolean cancelled = new AtomicBoolean(false);
        private volatile Thread worker;

        private LocalTaskState(String taskId) {
            this.taskId = taskId;
        }

        private TaskEventInfo latest() {
            if (events.isEmpty()) {
                return TaskEventInfo.builder()
                    .type("started")
                    .taskId(taskId)
                    .message("Task started")
                    .progress(0)
                    .done(false)
                    .build();
            }
            return events.get(events.size() - 1);
        }
    }
}
