// AUD-072: when the read loop exits on its own (peer clean EOF / network error), it must immediately:
//   (a) wake and fail every pending request on this connection (rather than letting them time out);
//   (b) clear connection state (IsConnected() becomes false immediately, new Calls are rejected outright);
//   (c) trigger the Owner reconnection mechanism — and cleanup must never self-join (a read thread joining itself deadlocks),
//       later reconnects use a fresh thread and a fresh pending queue (no old leftovers may contaminate the new connection).
//
// Regression background (todo AUD-072, old ReadLoop trailing comment in tcp_transport.cpp:
// "do NOT recursively call Close()"): after the read loop exited it published nothing —
// pending Calls hung until timeout_ms_, IsConnected() kept reporting true, and CroupierClient
// could only discover the disconnect indirectly at the next heartbeat (60s by default).
#include <gtest/gtest.h>

#include "croupier/sdk/croupier_client.h"
#include "croupier/sdk/logger.h"
#include "croupier/sdk/protocol.h"
#include "croupier/sdk/tcp_transport.h"
#include "croupier/sdk/v1/provider.pb.h"

#include <atomic>
#include <chrono>
#include <cstring>
#include <future>
#include <stdexcept>
#include <thread>
#include <vector>

#ifdef _WIN32
#include <winsock2.h>
#include <ws2tcpip.h>
#pragma comment(lib, "ws2_32.lib")
using raw_socket_t = SOCKET;
#define RAW_INVALID INVALID_SOCKET
#define RAW_CLOSE closesocket
#else
#include <arpa/inet.h>
#include <netinet/in.h>
#include <sys/socket.h>
#include <unistd.h>
using raw_socket_t = int;
#define RAW_INVALID (-1)
#define RAW_CLOSE ::close
#endif

namespace croupier::sdk::test {
namespace {

bool SendAllRaw(raw_socket_t sock, const void* buf, size_t len) {
    const char* p = static_cast<const char*>(buf);
    size_t off = 0;
    while (off < len) {
        auto n = ::send(sock, p + off, len - off, 0);
        if (n <= 0) return false;
        off += static_cast<size_t>(n);
    }
    return true;
}

std::vector<uint8_t> WrapFrame(const std::vector<uint8_t>& payload) {
    std::vector<uint8_t> wrapped(4 + payload.size());
    wrapped[0] = static_cast<uint8_t>((payload.size() >> 24) & 0xFF);
    wrapped[1] = static_cast<uint8_t>((payload.size() >> 16) & 0xFF);
    wrapped[2] = static_cast<uint8_t>((payload.size() >> 8) & 0xFF);
    wrapped[3] = static_cast<uint8_t>(payload.size() & 0xFF);
    std::memcpy(wrapped.data() + 4, payload.data(), payload.size());
    return wrapped;
}

// Minimal fake Agent: listens on a raw socket, reads request frames / writes response frames after accept, and supports
// two disconnect modes (clean FIN and RST) plus a second accept on the same listener
// (reconnect scenario). It does not perform the ProviderConnect handshake — the subject under test is the raw TCPTransport.
class EofFakeAgent {
public:
    EofFakeAgent() {
        auto fatal = [](bool ok, const char* what) {
            if (!ok) throw std::runtime_error(what);
        };
        listen_fd_ = ::socket(AF_INET, SOCK_STREAM, 0);
        fatal(listen_fd_ != RAW_INVALID, "socket() failed");
        sockaddr_in addr {};
        addr.sin_family = AF_INET;
        addr.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
        addr.sin_port = 0;
        fatal(::bind(listen_fd_, reinterpret_cast<sockaddr*>(&addr), sizeof(addr)) == 0, "bind() failed");
        fatal(::listen(listen_fd_, 4) == 0, "listen() failed");
        sockaddr_in bound {};
        socklen_t blen = sizeof(bound);
        fatal(::getsockname(listen_fd_, reinterpret_cast<sockaddr*>(&bound), &blen) == 0, "getsockname() failed");
        port_ = ntohs(bound.sin_port);
    }

    ~EofFakeAgent() {
        if (conn_ != RAW_INVALID) RAW_CLOSE(conn_);
        if (listen_fd_ != RAW_INVALID) RAW_CLOSE(listen_fd_);
    }

    int port() const { return port_; }

    // Blocking accept of one connection (invoked outside the constructor so ASSERT can be used).
    void Accept() {
        conn_ = ::accept(listen_fd_, nullptr, nullptr);
        ASSERT_NE(conn_, RAW_INVALID);
        struct timeval tv {};
        tv.tv_sec = 0;
        tv.tv_usec = 200 * 1000;  // 200ms soft read timeout: lets deadline polling take effect
        ::setsockopt(conn_, SOL_SOCKET, SO_RCVTIMEO, &tv, sizeof(tv));
    }

    // Read one complete frame before the deadline; return false on timeout / peer close.
    bool ReadFrame(protocol::ParsedMessage& out, int timeout_ms) {
        const auto deadline = std::chrono::steady_clock::now() + std::chrono::milliseconds(timeout_ms);
        uint8_t hdr[4] = {0};
        if (!RecvN(hdr, 4, deadline)) return false;
        uint32_t len = (static_cast<uint32_t>(hdr[0]) << 24) | (static_cast<uint32_t>(hdr[1]) << 16) |
                       (static_cast<uint32_t>(hdr[2]) << 8) | static_cast<uint32_t>(hdr[3]);
        std::vector<uint8_t> payload(len);
        if (len > 0 && !RecvN(payload.data(), len, deadline)) return false;
        out = protocol::ParseMessage(payload);
        return true;
    }

    // Reply with the given msg_id to the same req_id (payload is echoed verbatim into the response body).
    bool SendResponse(uint32_t msg_id, const protocol::ParsedMessage& req, const std::vector<uint8_t>& body) {
        auto frame = protocol::NewMessage(msg_id, req.req_id, body);
        auto wrapped = WrapFrame(frame);
        return SendAllRaw(conn_, wrapped.data(), wrapped.size());
    }

    // Normal peer close: FIN (clean EOF), recv on the read side returns 0.
    void CloseClean() {
        if (conn_ != RAW_INVALID) {
            ::shutdown(conn_, SHUT_WR);
            RAW_CLOSE(conn_);
            conn_ = RAW_INVALID;
        }
    }

    // Network error path: SO_LINGER 0 + close → RST, recv on the read side yields ECONNRESET.
    void CloseReset() {
        if (conn_ != RAW_INVALID) {
            linger lg {};
            lg.l_onoff = 1;
            lg.l_linger = 0;
            ::setsockopt(conn_, SOL_SOCKET, SO_LINGER, &lg, sizeof(lg));
            RAW_CLOSE(conn_);
            conn_ = RAW_INVALID;
        }
    }

private:
    bool RecvN(void* buf, size_t len, const std::chrono::steady_clock::time_point& deadline) {
        char* p = static_cast<char*>(buf);
        size_t off = 0;
        while (off < len) {
            if (std::chrono::steady_clock::now() >= deadline) return false;
            auto n = ::recv(conn_, p + off, len - off, 0);
            if (n == 0) return false;  // peer closed
            if (n < 0) {
#ifdef _WIN32
                int err = WSAGetLastError();
                if (err == WSAEINTR) continue;
                if (err == WSAEWOULDBLOCK) {
                    std::this_thread::sleep_for(std::chrono::milliseconds(5));
                    continue;
                }
#else
                if (errno == EINTR) continue;
                if (errno == EAGAIN || errno == EWOULDBLOCK) {
                    std::this_thread::sleep_for(std::chrono::milliseconds(5));
                    continue;
                }
#endif
                return false;
            }
            off += static_cast<size_t>(n);
        }
        return true;
    }

    raw_socket_t listen_fd_{RAW_INVALID};
    raw_socket_t conn_{RAW_INVALID};
    int port_{0};
};

// Wait for the disconnected state to take effect before the deadline (publish happens asynchronously on the read thread).
bool WaitForDisconnected(const TCPTransport& transport, int timeout_ms) {
    for (int i = 0; i < timeout_ms / 10 && transport.IsConnected(); ++i) {
        std::this_thread::sleep_for(std::chrono::milliseconds(10));
    }
    return !transport.IsConnected();
}

// Wait for the disconnect callback to reach the target count before the deadline.
bool WaitForCallback(std::atomic<int>& count, int target, int timeout_ms) {
    for (int i = 0; i < timeout_ms / 10 && count.load() < target; ++i) {
        std::this_thread::sleep_for(std::chrono::milliseconds(10));
    }
    return count.load() >= target;
}

}  // namespace

// ---- (a)+(b): peer clean EOF → pending Call fails promptly + state cleared ----
TEST(ReadLoopDisconnectTest, PeerCleanEofFailsPendingCallPromptlyAndClearsState) {
    EofFakeAgent agent;
    std::thread accept_thread([&] { agent.Accept(); });

    // 8s request timeout: before the fix this test could only wait the full 8s (another signal of the red test).
    TCPTransport transport("127.0.0.1", agent.port(), /*timeout_ms=*/8000);
    transport.Connect();
    accept_thread.join();
    ASSERT_TRUE(transport.IsConnected());

    auto outcome = std::async(std::launch::async, [&]() -> std::string {
        try {
            auto resp = transport.Call(protocol::MSG_PROVIDER_HEARTBEAT_REQUEST, {0x01});
            return "returned: msg_id=" + std::to_string(resp.first) + " body=" + std::to_string(resp.second.size());
        } catch (const std::exception& e) {
            return std::string("threw: ") + e.what();
        }
    });

    // Deterministic ordering: Call registers the pending latch before writing the frame, so the agent reading the frame means
    // the request is in flight (the pending entry is guaranteed registered).
    protocol::ParsedMessage req;
    ASSERT_TRUE(agent.ReadFrame(req, 4000));
    EXPECT_EQ(req.msg_id, static_cast<uint32_t>(protocol::MSG_PROVIDER_HEARTBEAT_REQUEST));

    const auto close_time = std::chrono::steady_clock::now();
    agent.CloseClean();  // peer clean EOF

    ASSERT_TRUE(outcome.wait_for(std::chrono::seconds(4)) == std::future_status::ready)
        << "pending Call not woken after peer clean EOF";
    const auto elapsed_ms = std::chrono::duration_cast<std::chrono::milliseconds>(
                                std::chrono::steady_clock::now() - close_time)
                                .count();
    const std::string result = outcome.get();
    // A disconnect must not be disguised as a successful empty response; it must throw a connection-class error.
    EXPECT_TRUE(result.rfind("threw: ", 0) == 0) << result;
    EXPECT_NE(result.find("Connection"), std::string::npos) << result;
    EXPECT_LT(elapsed_ms, 3000) << "wake took " << elapsed_ms << "ms after EOF";

    // (b) Connection state is cleared immediately.
    EXPECT_TRUE(WaitForDisconnected(transport, 2000));
    // A new Call on a dead connection is rejected outright (no waiting for a timeout).
    EXPECT_THROW(transport.Call(protocol::MSG_PROVIDER_HEARTBEAT_REQUEST, {0x02}), std::runtime_error);

    // After the read thread self-detaches, Close() must not self-join or hang.
    const auto close_start = std::chrono::steady_clock::now();
    transport.Close();
    const auto close_ms = std::chrono::duration_cast<std::chrono::milliseconds>(
                              std::chrono::steady_clock::now() - close_start)
                              .count();
    EXPECT_LT(close_ms, 2000) << "Close() after self-exit took " << close_ms << "ms";
}

// ---- Same semantics for network errors (RST) ----
TEST(ReadLoopDisconnectTest, NetworkErrorRstFailsPendingCallPromptlyAndClearsState) {
    EofFakeAgent agent;
    std::thread accept_thread([&] { agent.Accept(); });

    TCPTransport transport("127.0.0.1", agent.port(), /*timeout_ms=*/8000);
    transport.Connect();
    accept_thread.join();
    ASSERT_TRUE(transport.IsConnected());

    auto outcome = std::async(std::launch::async, [&]() -> std::string {
        try {
            auto resp = transport.Call(protocol::MSG_PROVIDER_HEARTBEAT_REQUEST, {0x01});
            return "returned: msg_id=" + std::to_string(resp.first);
        } catch (const std::exception& e) {
            return std::string("threw: ") + e.what();
        }
    });

    protocol::ParsedMessage req;
    ASSERT_TRUE(agent.ReadFrame(req, 4000));

    const auto close_time = std::chrono::steady_clock::now();
    agent.CloseReset();  // network error path (RST / ECONNRESET)

    ASSERT_TRUE(outcome.wait_for(std::chrono::seconds(4)) == std::future_status::ready)
        << "pending Call not woken after connection reset";
    const auto elapsed_ms = std::chrono::duration_cast<std::chrono::milliseconds>(
                                std::chrono::steady_clock::now() - close_time)
                                .count();
    const std::string result = outcome.get();
    EXPECT_TRUE(result.rfind("threw: ", 0) == 0) << result;
    EXPECT_LT(elapsed_ms, 3000) << "wake took " << elapsed_ms << "ms after RST";
    EXPECT_TRUE(WaitForDisconnected(transport, 2000));
    transport.Close();
}

// ---- Disconnect callback: fires on self-exit, not on explicit Close, and only once ----
TEST(ReadLoopDisconnectTest, DisconnectCallbackFiresOnSelfExitOnly) {
    // Part A: explicit Close → no callback (Close handles its own semantics).
    {
        EofFakeAgent agent;
        std::thread accept_thread([&] { agent.Accept(); });
        TCPTransport transport("127.0.0.1", agent.port(), 5000);
        std::atomic<int> cb_count{0};
        transport.SetDisconnectCallback([&cb_count] { cb_count.fetch_add(1); });
        transport.Connect();
        accept_thread.join();
        ASSERT_TRUE(transport.IsConnected());
        transport.Close();
        std::this_thread::sleep_for(std::chrono::milliseconds(300));
        EXPECT_EQ(cb_count.load(), 0) << "explicit Close must not fire the disconnect callback";
    }

    // Part B: peer EOF → exactly one callback + state cleared.
    {
        EofFakeAgent agent;
        std::thread accept_thread([&] { agent.Accept(); });
        TCPTransport transport("127.0.0.1", agent.port(), 5000);
        std::atomic<int> cb_count{0};
        transport.SetDisconnectCallback([&cb_count] { cb_count.fetch_add(1); });
        transport.Connect();
        accept_thread.join();
        ASSERT_TRUE(transport.IsConnected());

        protocol::ParsedMessage req;
        std::atomic<bool> ok{false};
        std::thread responder([&] {
            ok.store(agent.ReadFrame(req, 4000) &&
                     agent.SendResponse(protocol::MSG_INVOKE_RESPONSE, req, {0x01}));
        });
        // A full round trip to ensure the connection is genuinely in use (also verifies the callback is not fired on a no-op).
        auto resp = transport.Call(protocol::MSG_INVOKE_REQUEST, {0x10});
        responder.join();
        ASSERT_TRUE(ok.load());
        EXPECT_EQ(resp.second, (std::vector<uint8_t>{0x01}));

        agent.CloseClean();
        EXPECT_TRUE(WaitForCallback(cb_count, 1, 2000)) << "self-exit must fire the disconnect callback";
        // Publication is one-shot: duplicate firing is not allowed.
        std::this_thread::sleep_for(std::chrono::milliseconds(200));
        EXPECT_EQ(cb_count.load(), 1);
        EXPECT_FALSE(transport.IsConnected());
        transport.Close();
    }
}

// ---- Later reconnects reuse neither the old thread nor the old queue (reconnect on the same object) ----
TEST(ReadLoopDisconnectTest, ReconnectAfterSelfExitUsesFreshThreadAndQueue) {
    EofFakeAgent agent;
    std::thread accept_thread([&] { agent.Accept(); });

    TCPTransport transport("127.0.0.1", agent.port(), /*timeout_ms=*/5000);
    transport.Connect();
    accept_thread.join();
    ASSERT_TRUE(transport.IsConnected());

    // A full round trip on the first connection.
    {
        protocol::ParsedMessage req;
        std::atomic<bool> ok{false};
        std::thread responder([&] {
            ok.store(agent.ReadFrame(req, 4000) &&
                     agent.SendResponse(protocol::MSG_INVOKE_RESPONSE, req, {0xAA}));
        });
        auto resp = transport.Call(protocol::MSG_INVOKE_REQUEST, {0x11});
        responder.join();
        ASSERT_TRUE(ok.load());
        EXPECT_EQ(resp.second, (std::vector<uint8_t>{0xAA}));
    }

    // The read loop exits on its own (peer EOF).
    agent.CloseClean();
    ASSERT_TRUE(WaitForDisconnected(transport, 2000));

    // Reconnect on the same object: if the old read thread had not self-detached (still joinable), directly assigning
    // a new thread to read_thread_ here would call std::terminate — the process surviving proves
    // that "the old thread has stepped aside". Any old leftovers are also kept out of the new queue by the epoch guard.
    std::thread accept2([&] { agent.Accept(); });
    transport.Connect();
    accept2.join();
    ASSERT_TRUE(transport.IsConnected());

    // New connection, new queue: the round trip works and stale req_id semantics no longer interfere.
    {
        protocol::ParsedMessage req;
        std::atomic<bool> ok{false};
        std::thread responder([&] {
            ok.store(agent.ReadFrame(req, 4000) &&
                     agent.SendResponse(protocol::MSG_INVOKE_RESPONSE, req, {0xBB}));
        });
        auto resp = transport.Call(protocol::MSG_INVOKE_REQUEST, {0x22});
        responder.join();
        ASSERT_TRUE(ok.load());
        EXPECT_EQ(resp.second, (std::vector<uint8_t>{0xBB}));
        EXPECT_NE(resp.second, (std::vector<uint8_t>{0xAA}));
    }

    transport.Close();
}

// ---- (c): the Owner (CroupierClient) reconnects immediately after a disconnect ----
// heartbeat_interval pinned to 1 hour: before the fix the client could only discover a dead connection at the next
// heartbeat (an hour later); after the fix the disconnect callback kicks the heartbeat thread and reconnection starts at once.
TEST(ReadLoopDisconnectTest, ClientReconnectsPromptlyAfterPeerEof) {
    using ::croupier::sdk::v1::ProviderConnectRequest;
    using ::croupier::sdk::v1::ProviderConnectResponse;
    using ::croupier::sdk::v1::ProviderHeartbeatRequest;

    // Reuse the SDK TCPServer as the fake Agent (ProviderConnect handshake + heartbeat replies).
    // Reserve and pin the port first: restart() must rebind the same port, otherwise the client redials
    // the old port (same approach as ReserveLoopbackPort in test_client_provider).
    class FakeProviderAgent {
    public:
        FakeProviderAgent()
            : server_(/*listen_address=*/"127.0.0.1:" + std::to_string(ReserveLoopbackPort()),
                      /*timeout_ms=*/5000) {
            server_.SetHandler([](uint32_t msg_type, uint32_t, const std::vector<uint8_t>& body)
                                   -> std::vector<uint8_t> {
                if (msg_type == protocol::MSG_PROVIDER_CONNECT_REQUEST) {
                    ProviderConnectRequest request;
                    (void)request.ParseFromArray(body.data(), static_cast<int>(body.size()));
                    ProviderConnectResponse response;
                    response.set_session_id("session-aud072");
                    std::string out;
                    response.SerializeToString(&out);
                    return std::vector<uint8_t>(out.begin(), out.end());
                }
                if (msg_type == protocol::MSG_PROVIDER_HEARTBEAT_REQUEST) {
                    (void)ProviderHeartbeatRequest();
                    return {};
                }
                return {};
            });
            server_.Start();
        }
        ~FakeProviderAgent() { server_.Stop(); }
        std::string address() const { return server_.GetListenAddress(); }
        void stop() { server_.Stop(); }
        void restart() { server_.Start(); }

    private:
        // Probe with a TCPServer to pick a free loopback port (start - read address - stop).
        static int ReserveLoopbackPort() {
            TCPServer probe("127.0.0.1:0");
            probe.Start();
            const std::string address = probe.GetListenAddress();
            probe.Stop();
            return std::stoi(address.substr(address.rfind(':') + 1));
        }

        TCPServer server_;
    };

    FakeProviderAgent agent;
    ClientConfig config;
    config.agent_addr = agent.address();
    config.service_id = "cpp-aud072";
    config.game_id = "game-test";
    config.timeout_seconds = 2;
    config.connect_timeout_seconds = 2;
    config.heartbeat_interval = 3600;  // 1 hour: without a kick, reconnection never happens
    config.disable_logging = true;

    CroupierClient client(config);
    FunctionDescriptor desc;
    desc.id = "test.echo.aud072";
    desc.version = "1.0.0";
    desc.resource = "test";
    desc.operation = "echo";
    desc.capability = "action";
    desc.risk = "safe";
    ASSERT_TRUE(client.RegisterFunction(
        desc, [](const std::string&, const std::string& payload) { return payload; }));
    ASSERT_TRUE(client.Connect());
    ASSERT_TRUE(client.IsConnected());

    // Kill the existing session (peer EOF: TCPServer::Stop shuts down and closesocket on all
    // established connections), then immediately bring the listener back up to await a reconnect.
    agent.stop();

    // The disconnect callback must flip the client state immediately (not after an hour-long heartbeat wait).
    bool disconnected = false;
    for (int i = 0; i < 200 && !disconnected; ++i) {
        std::this_thread::sleep_for(std::chrono::milliseconds(10));
        disconnected = !client.IsConnected();
    }
    ASSERT_TRUE(disconnected) << "client state not cleared within 2s of peer EOF";

    agent.restart();
    bool reconnected = false;
    for (int i = 0; i < 1200 && !reconnected; ++i) {  // bounded ~12s
        std::this_thread::sleep_for(std::chrono::milliseconds(10));
        reconnected = client.IsConnected();
    }
    EXPECT_TRUE(reconnected) << "no reconnect within 12s after peer EOF";
    client.Stop();
    std::this_thread::sleep_for(std::chrono::milliseconds(150));
}

// The per-frame transport hex dump must go through the SDK Logger and be level-gated (AUD-COV-004): at the default
// INFO level, a Call must print no per-frame debug lines to the console (previously it used unconditional
// std::cerr — formatting plus unbuffered stderr I/O on every frame, flooding game process logs);
// after explicitly switching to DEBUG the same log line must be visible. Capture Logger console output by
// redirecting std::cout (the simple Logger sink writes to std::cout; see logger.h).
TEST(ReadLoopDisconnectTest, SendPathDebugLogIsLevelGated) {
    // std::cout redirection (same idea as CoutRedirect in test_logger.cpp, copied locally to avoid
    // sharing a fixture across test files).
    class CoutCapture {
    public:
        CoutCapture() : old_(std::cout.rdbuf(buffer_.rdbuf())) {}
        ~CoutCapture() { std::cout.rdbuf(old_); }
        std::string str() const { return buffer_.str(); }

    private:
        std::ostringstream buffer_;
        std::streambuf* old_;
    };

    auto& logger = ::croupier::sdk::Logger::GetInstance();
    logger.SetLevel(::croupier::sdk::Logger::Level::INFO);

    EofFakeAgent agent;
    std::thread accept_thread([&] { agent.Accept(); });
    TCPTransport transport("127.0.0.1", agent.port(), /*timeout_ms=*/8000);
    transport.Connect();
    accept_thread.join();
    ASSERT_TRUE(transport.IsConnected());

    const auto heartbeat = static_cast<uint32_t>(protocol::MSG_PROVIDER_HEARTBEAT_REQUEST);
    const auto heartbeat_resp = heartbeat + 1;  // GetResponseMsgID contract: request + 1
    auto round_trip = [&](std::string& captured) {
        CoutCapture capture;
        auto outcome = std::async(std::launch::async, [&]() {
            auto resp = transport.Call(heartbeat, {0x01});
            return resp.second.size();
        });
        protocol::ParsedMessage req;
        ASSERT_TRUE(agent.ReadFrame(req, 4000));
        ASSERT_TRUE(agent.SendResponse(heartbeat_resp, req, {0x02}));
        ASSERT_TRUE(outcome.wait_for(std::chrono::seconds(4)) == std::future_status::ready);
        captured = capture.str();
    };

    std::string info_capture;
    round_trip(info_capture);
    EXPECT_EQ(info_capture.find("Sending msg_type="), std::string::npos)
        << "per-frame debug dump leaked at default INFO level: " << info_capture;

    logger.SetLevel(::croupier::sdk::Logger::Level::DEBUG);
    std::string debug_capture;
    round_trip(debug_capture);
    EXPECT_NE(debug_capture.find("Sending msg_type="), std::string::npos)
        << "debug dump must stay available when DEBUG is explicitly enabled";
    logger.SetLevel(::croupier::sdk::Logger::Level::INFO);  // Restore the default level

    transport.Close();
}

}  // namespace croupier::sdk::test
