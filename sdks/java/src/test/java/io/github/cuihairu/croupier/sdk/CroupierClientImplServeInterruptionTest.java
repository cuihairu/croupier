package io.github.cuihairu.croupier.sdk;

import io.github.cuihairu.croupier.sdk.testing.FakeTransportClient;
import io.github.cuihairu.croupier.sdk.transport.Protocol;
import io.github.cuihairu.croupier.sdk.wire.SdkWireMessages;
import org.junit.jupiter.api.Test;

import java.lang.reflect.Field;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.ExecutionException;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicInteger;

import static org.junit.jupiter.api.Assertions.assertDoesNotThrow;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * Two uncovered branches of the doServe loop:
 * 1) serving thread interrupted -> InterruptedException -> break and wrap up normally (not a serving failure);
 * 2) exception outside the loop (NPE from null handlers) -> outer catch wraps it as Serving failed.
 */
class CroupierClientImplServeInterruptionTest {

    private static final class Harness {
        final AtomicInteger heartbeats = new AtomicInteger();
        final CountDownLatch capabilitiesLatch = new CountDownLatch(1);

        FakeTransportClient newTransport() {
            return new FakeTransportClient((msgType, data) -> {
                if (msgType == Protocol.MSG_PROVIDER_CONNECT_REQUEST) {
                    return SdkWireMessages.encodeProviderConnectResponse(
                        new SdkWireMessages.ProviderConnectResponse("session-serve-int"));
                }
                if (msgType == Protocol.MSG_PROVIDER_HEARTBEAT_REQUEST) {
                    heartbeats.incrementAndGet();
                    return new byte[0];
                }
                if (msgType == Protocol.MSG_REGISTER_CAPABILITIES_REQ) {
                    capabilitiesLatch.countDown();
                    return new byte[0];
                }
                return new byte[0];
            });
        }
    }

    private static CroupierClientImpl connectedClient(Harness harness, ClientConfig config) {
        CroupierClientImpl client = new CroupierClientImpl(config,
            (address, timeout) -> harness.newTransport());
        FunctionDescriptor descriptor = new FunctionDescriptor("fn.serve", "1.0.0");
        assertDoesNotThrow(() -> client.registerFunction(descriptor, (ctx, payload) -> "{\"ok\":true}"));
        assertDoesNotThrow(() -> client.connect().join());
        return client;
    }

    /** Finds the commonPool worker thread currently running the doServe lambda. */
    private static Thread findServeThread() {
        for (java.util.Map.Entry<Thread, StackTraceElement[]> entry : Thread.getAllStackTraces().entrySet()) {
            Thread thread = entry.getKey();
            if (thread == Thread.currentThread()) {
                continue;
            }
            for (StackTraceElement frame : entry.getValue()) {
                if (frame.getClassName().equals(CroupierClientImpl.class.getName())
                    && frame.getMethodName().contains("doServe")) {
                    return thread;
                }
            }
        }
        return null;
    }

    @Test
    void interruptedServeLoopCompletesNormally() throws Exception {
        Harness harness = new Harness();
        CroupierClientImpl client = connectedClient(harness, new ClientConfig("game", "svc"));
        try {
            CompletableFuture<Void> serving = client.serveAsync();

            // Poll until the async task actually enters the serving loop (serving flag set).
            boolean servingReported = false;
            for (int i = 0; i < 100 && !servingReported; i++) {
                servingReported = client.isServing();
                if (!servingReported) {
                    Thread.sleep(20);
                }
            }
            assertTrue(servingReported, "client should report serving");

            Thread serveThread = null;
            for (int i = 0; i < 50 && serveThread == null; i++) {
                serveThread = findServeThread();
                if (serveThread == null) {
                    Thread.sleep(20);
                }
            }
            assertNotNull(serveThread, "serve loop thread should be discoverable");
            serveThread.interrupt();

            // The interrupt only ends the loop: the future completes normally, not a serving failure.
            assertDoesNotThrow(() -> serving.get(5, TimeUnit.SECONDS));
            assertFalse(client.isServing(), "serving flag should be cleared after interrupt");

            // Absorb the leftover interrupt flag: submit several self-cleaning tasks to commonPool;
            // a sleep landing on the interrupted worker throws immediately and clears the flag.
            for (int i = 0; i < 2 * Runtime.getRuntime().availableProcessors(); i++) {
                CompletableFuture.runAsync(() -> {
                    try {
                        Thread.sleep(2);
                    } catch (InterruptedException ignored) {
                        // Self-cleaning: throwing clears the current thread's interrupt flag
                    }
                });
            }
        } finally {
            assertDoesNotThrow(client::close);
        }
    }

    @Test
    void serveLoopOuterExceptionFailsFuture() throws Exception {
        Harness harness = new Harness();
        CroupierClientImpl client = connectedClient(harness, new ClientConfig("game", "svc"));
        try {
            // With null handlers, handlers.size() throws NPE -> outer catch -> Serving failed
            Field handlersField = CroupierClientImpl.class.getDeclaredField("handlers");
            handlersField.setAccessible(true);
            handlersField.set(client, null);

            CompletableFuture<Void> serving = client.serveAsync();
            ExecutionException ex = assertThrows(ExecutionException.class,
                () -> serving.get(5, TimeUnit.SECONDS));
            // wrapAsyncFailure may wrap in layers: walk the cause chain for the Serving failed semantics.
            boolean foundServingFailure = false;
            for (Throwable t = ex; t != null; t = t.getCause()) {
                if (t.getMessage() != null && t.getMessage().contains("Serving failed")) {
                    foundServingFailure = true;
                    break;
                }
            }
            assertTrue(foundServingFailure, "unexpected cause: " + ex.getCause());

        } finally {
            // close() clears handlers: restore the empty map first, whatever the assertions do, then close.
            try {
                Field handlersField = CroupierClientImpl.class.getDeclaredField("handlers");
                handlersField.setAccessible(true);
                handlersField.set(client, new java.util.concurrent.ConcurrentHashMap<>());
            } catch (ReflectiveOperationException ignored) {
                // If restore fails, close may throw NPE; the test body's result is unaffected
            }
            assertDoesNotThrow(client::close);
        }
    }
}
