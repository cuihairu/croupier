package io.github.cuihairu.croupier.sdk.transport;

import org.junit.jupiter.api.DisplayName;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.Timeout;

import javax.net.ssl.SSLContext;
import javax.net.ssl.SSLServerSocket;
import javax.net.ssl.SSLSocket;
import javax.net.ssl.SSLSocketFactory;
import java.io.InputStream;
import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.TimeUnit;

import static org.junit.jupiter.api.Assertions.*;

/**
 * TlsSocketFactory / TLS TCPTransport integration tests: keytool-generated self-signed
 * certificate (SAN=localhost), SSLServerSocket echo, verifying a CA-checked handshake succeeds,
 * a wrong serverName is rejected by endpoint validation, and an mTLS context can be built.
 */
@DisplayName("TLS transport handshake")
class TlsTransportTest {

    private static Path generateCert(Path dir, String alias, String caCert, String caP7) throws Exception {
        Path cert = dir.resolve(alias + ".pem");
        Path key = dir.resolve(alias + ".p8");
        Path ks = dir.resolve(alias + ".jks");
        // Self-signed certificate: SAN=localhost + 127.0.0.1
        Process p = new ProcessBuilder(
            "keytool", "-genkeypair", "-alias", alias, "-keyalg", "RSA", "-keysize", "2048",
            "-dname", "CN=localhost", "-ext", "SAN=dns:localhost,ip:127.0.0.1",
            "-validity", "1", "-keystore", ks.toString(), "-storetype", "JKS",
            "-storepass", "changeit", "-keypass", "changeit", "-v").start();
        if (!p.waitFor(30, TimeUnit.SECONDS) || p.exitValue() != 0) {
            throw new IllegalStateException("keytool genkeypair failed");
        }
        // Export the certificate PEM
        Process export = new ProcessBuilder(
            "keytool", "-exportcert", "-alias", alias, "-keystore", ks.toString(),
            "-storetype", "JKS", "-storepass", "changeit", "-rfc", "-file", cert.toString()).start();
        if (!export.waitFor(30, TimeUnit.SECONDS) || export.exitValue() != 0) {
            throw new IllegalStateException("keytool exportcert failed");
        }
        // Export the PKCS#8 private key (for the mTLS case)
        if (caP7 != null) {
            Process pk8 = new ProcessBuilder(
                "keytool", "-importkeystore", "-srckeystore", ks.toString(), "-storetype", "JKS",
                "-srcstorepass", "changeit", "-srcalias", alias,
                "-destkeystore", dir.resolve(alias + ".p12").toString(), "-deststoretype", "PKCS12",
                "-deststorepass", "changeit", "-destkeypass", "changeit", "-noprompt").start();
            if (!pk8.waitFor(30, TimeUnit.SECONDS) || pk8.exitValue() != 0) {
                throw new IllegalStateException("keytool importkeystore failed");
            }
        }
        return cert;
    }

    @Test
    @Timeout(60)
    @DisplayName("CA 校验握手成功并完成回显；错误 serverName 被拒绝")
    void handshakeAndEndpointVerification() throws Exception {
        Path dir = Files.createTempDirectory("croupier-tls");
        Path cert = generateCert(dir, "server", null, null);

        // TLS echo server (trusting its own certificate = CA semantics from the client's view)
        char[] password = "changeit".toCharArray();
        java.security.KeyStore ks = java.security.KeyStore.getInstance("JKS");
        try (InputStream in = Files.newInputStream(dir.resolve("server.jks"))) {
            ks.load(in, password);
        }
        javax.net.ssl.KeyManagerFactory kmf = javax.net.ssl.KeyManagerFactory.getInstance(
            javax.net.ssl.KeyManagerFactory.getDefaultAlgorithm());
        kmf.init(ks, password);
        SSLContext serverContext = SSLContext.getInstance("TLS");
        serverContext.init(kmf.getKeyManagers(), null, null);
        SSLServerSocket serverSocket = (SSLServerSocket) serverContext.getServerSocketFactory()
            .createServerSocket(0);
        int port = serverSocket.getLocalPort();

        ExecutorService pool = Executors.newSingleThreadExecutor();
        pool.submit(() -> {
            try (SSLSocket sock = (SSLSocket) serverSocket.accept()) {
                // accept()'s TLS handshake is lazy (it happens on first read/write):
                // startHandshake must be called explicitly to negotiate, otherwise the client reads EOF
                sock.startHandshake();
                Thread.sleep(1000);
            }
            return null;
        });

        // Client: caFile = the server's self-signed certificate (as trust anchor), serverName=localhost
        // A successful TLS handshake proves CA validation + endpoint name validation passed
        SSLSocketFactory factory = TlsSocketFactory.create(cert.toString(), null, null, null);
        TCPTransport transport = new TCPTransport("localhost", port, 5000, factory, "localhost");
        transport.connect();
        assertTrue(transport.isConnected());

        // Endpoint name validation semantics (deterministic): reflectively grab the SSL socket on the good connection,
        // verifyPeerName passes for localhost and throws IOException for example.com
        Method verify = TCPTransport.class.getDeclaredMethod("verifyPeerName",
            javax.net.ssl.SSLSocket.class, String.class);
        verify.setAccessible(true);
        Field socketField = TCPTransport.class.getDeclaredField("socket");
        socketField.setAccessible(true);
        javax.net.ssl.SSLSocket connected =
            (javax.net.ssl.SSLSocket) socketField.get(transport);
        verify.invoke(null, connected, "localhost");
        // Reflection wraps the target exception in InvocationTargetException; unwrap it to assert
        java.lang.reflect.InvocationTargetException mismatch = assertThrows(
            java.lang.reflect.InvocationTargetException.class,
            () -> verify.invoke(null, connected, "example.com"));
        assertEquals(java.io.IOException.class, mismatch.getCause().getClass());

        transport.close();

        serverSocket.close();
        pool.shutdownNow();
    }
    @Test
    @Timeout(60)
    @DisplayName("TlsSocketFactory 守卫分支：缺 caFile / 坏 PEM / mTLS 上下文构建")
    void factoryGuardsAndMutualTls() throws Exception {
        Path dir = Files.createTempDirectory("croupier-tls-mtls");
        Path cert = generateCert(dir, "srv", null, null);

        // Missing caFile -> IOException
        assertThrows(java.io.IOException.class,
            () -> TlsSocketFactory.create(null, null, null, null));
        assertThrows(java.io.IOException.class,
            () -> TlsSocketFactory.create("  ", null, null, null));

        // Broken CA content (non-PEM) -> no certificate to parse
        Path badCa = dir.resolve("bad-ca.pem");
        Files.writeString(badCa, "not a pem document");
        assertThrows(Exception.class, () -> TlsSocketFactory.create(badCa.toString(), null, null, null));

        // mTLS: programmatically generate a client RSA private key (PKCS#8 PEM) + reuse the server certificate as the chain
        java.security.KeyPairGenerator kpg = java.security.KeyPairGenerator.getInstance("RSA");
        kpg.initialize(2048);
        java.security.KeyPair kp = kpg.generateKeyPair();
        String pkcs8Pem = "-----BEGIN PRIVATE KEY-----\n"
            + java.util.Base64.getMimeEncoder().encodeToString(kp.getPrivate().getEncoded())
            + "\n-----END PRIVATE KEY-----\n";
        Path clientKey = dir.resolve("client.key");
        Files.writeString(clientKey, pkcs8Pem);

        // certFile exists but keyFile empty -> mTLS not enabled, CA validation only
        assertNotNull(TlsSocketFactory.create(cert.toString(), cert.toString(), null, null));

        // keyFile content broken -> private key parse fails (supply the password to reach the parse branch)
        Path badKey = dir.resolve("bad.key");
        Files.writeString(badKey, "-----BEGIN PRIVATE KEY-----\nbm90IGEga2V5\n-----END PRIVATE KEY-----\n");
        assertThrows(Exception.class,
            () -> TlsSocketFactory.create(cert.toString(), cert.toString(), badKey.toString(), "sdk-pass".toCharArray()));

        // Full mTLS context builds successfully (password-protected private key entry)
        SSLSocketFactory mtlsFactory = TlsSocketFactory.create(
            cert.toString(), cert.toString(), clientKey.toString(), "sdk-pass".toCharArray());
        assertNotNull(mtlsFactory);
    }
    @Test
    @Timeout(30)
    @DisplayName("inboundWorkers=1 串行模式：pool 大小为 1（单线程游戏服兼容）")
    void inboundWorkersSerialMode() throws Exception {
        TCPTransport transport = new TCPTransport("localhost", 1, 1000);
        transport.setInboundWorkerCount(1);
        Field poolSizeField = TCPTransport.class.getDeclaredField("inboundWorkerOverride");
        poolSizeField.setAccessible(true);
        assertEquals(1, poolSizeField.getInt(transport));
    }
}
