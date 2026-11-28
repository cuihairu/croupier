// Dual-lane dispatch (CR-FIX-08, control priority): heartbeats stay reachable under business traffic spikes.
//
// Regression background: when business and control share a queue, a flood of business handlers fills it → heartbeats get
// fail-fast rejected → the Agent declares the session dead → overload escalates into a connection avalanche. With dual lanes,
// control messages (heartbeat/registration/drain) use a separate single-worker lane and are never rejected.
// Same golden scenario as Go/JS/Java/Python (upper bound on heartbeat latency under business saturation).
#include <gtest/gtest.h>

#include "croupier/sdk/protocol.h"
#include "croupier/sdk/tcp_transport.h"

#include <atomic>
#include <chrono>
#include <cstring>
#include <stdexcept>
#include <thread>

#ifdef _WIN32
#include <winsock2.h>
#include <ws2tcpip.h>
#pragma comment(lib, "ws2_32.lib")
using socket_t = SOCKET;
#define INVALID_SOCK INVALID_SOCKET
#define CLOSESOCK closesocket
#else
#include <arpa/inet.h>
#include <netinet/in.h>
#include <sys/socket.h>
#include <sys/time.h>
#include <unistd.h>
using socket_t = int;
#define INVALID_SOCK (-1)
#define CLOSESOCK ::close
#endif

namespace croupier::sdk::test {
namespace {

bool SendAll(socket_t sock, const void* buf, size_t len) {
    const char* p = static_cast<const char*>(buf);
    size_t off = 0;
    while (off < len) {
        auto n = ::send(sock, p + off, len - off, 0);
        if (n <= 0) return false;
        off += static_cast<size_t>(n);
    }
    return true;
}

bool ReadAll(socket_t sock, void* buf, size_t len) {
    char* p = static_cast<char*>(buf);
    size_t off = 0;
    while (off < len) {
        auto n = ::recv(sock, p + off, len - off, 0);
        if (n <= 0) return false;
        off += static_cast<size_t>(n);
    }
    return true;
}

// Minimal fake Agent: listens on a loopback port; after accept it can push request frames/read response frames.
// No ProviderConnect handshake — the subject under test is the bare TCPTransport (the handshake lives in
// the CroupierClient layer and is irrelevant to this scenario).
class FakeListener {
public:
    FakeListener() {
        // Do not use gtest assertions in the constructor (ASSERT_ in a constructor only returns without aborting the
        // test case; a half-constructed object causes cascading crashes) — use a throwing helper, same as
        // RawFakeAgent in test_provider_inbound.
        auto fatal = [](bool ok, const char* what) {
            if (!ok) throw std::runtime_error(what);
        };
        listen_fd_ = ::socket(AF_INET, SOCK_STREAM, 0);
        fatal(listen_fd_ != INVALID_SOCK, "socket() failed");
        sockaddr_in addr {};
        addr.sin_family = AF_INET;
        addr.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
        addr.sin_port = 0;
        fatal(::bind(listen_fd_, reinterpret_cast<sockaddr*>(&addr), sizeof(addr)) == 0, "bind() failed");
        fatal(::listen(listen_fd_, 1) == 0, "listen() failed");
        sockaddr_in bound {};
        socklen_t blen = sizeof(bound);
        fatal(::getsockname(listen_fd_, reinterpret_cast<sockaddr*>(&bound), &blen) == 0, "getsockname() failed");
        port_ = ntohs(bound.sin_port);
    }

    ~FakeListener() {
        if (conn_ != INVALID_SOCK) CLOSESOCK(conn_);
        if (listen_fd_ != INVALID_SOCK) CLOSESOCK(listen_fd_);
    }

    int port() const { return port_; }

    void Accept() {
        conn_ = ::accept(listen_fd_, nullptr, nullptr);
        ASSERT_NE(conn_, INVALID_SOCK);
        struct timeval tv {};
        tv.tv_sec = 0;
        tv.tv_usec = 200 * 1000; // 200ms soft read timeout
        ::setsockopt(conn_, SOL_SOCKET, SO_RCVTIMEO, &tv, sizeof(tv));
    }

    void PushRequest(uint32_t msg_id, uint32_t req_id, const std::vector<uint8_t>& body) {
        auto frame = protocol::NewMessage(msg_id, req_id, body);
        std::vector<uint8_t> wrapped(4 + frame.size());
        wrapped[0] = static_cast<uint8_t>((frame.size() >> 24) & 0xFF);
        wrapped[1] = static_cast<uint8_t>((frame.size() >> 16) & 0xFF);
        wrapped[2] = static_cast<uint8_t>((frame.size() >> 8) & 0xFF);
        wrapped[3] = static_cast<uint8_t>(frame.size() & 0xFF);
        std::memcpy(wrapped.data() + 4, frame.data(), frame.size());
        ASSERT_TRUE(SendAll(conn_, wrapped.data(), wrapped.size()));
    }

    // Read the response for the given req_id within the deadline; skipped frames are not buffered (this scenario only needs
    // the target frame, out-of-order frames can be ignored). Returns false on timeout.
    bool TryReadResponseFor(uint32_t req_id, protocol::ParsedMessage& out, int timeout_ms) {
        const auto deadline = std::chrono::steady_clock::now() + std::chrono::milliseconds(timeout_ms);
        while (std::chrono::steady_clock::now() < deadline) {
            uint8_t hdr[4] = {0};
            if (!ReadAll(conn_, hdr, 4)) return false;
            uint32_t len = (uint32_t(hdr[0]) << 24) | (uint32_t(hdr[1]) << 16) |
                           (uint32_t(hdr[2]) << 8) | uint32_t(hdr[3]);
            std::vector<uint8_t> payload(len);
            if (len > 0 && !ReadAll(conn_, payload.data(), len)) return false;
            auto m = protocol::ParseMessage(payload);
            if (m.req_id == req_id) {
                out = m;
                return true;
            }
        }
        return false;
    }

private:
    socket_t listen_fd_{INVALID_SOCK};
    socket_t conn_{INVALID_SOCK};
    int port_{0};
};

// SetInboundWorkerCount is a process-wide static override: restore the default when the test ends,
// so other cases in the same binary are not affected.
class WorkerCountGuard {
public:
    explicit WorkerCountGuard(int workers) { TCPTransport::SetInboundWorkerCount(workers); }
    ~WorkerCountGuard() { TCPTransport::SetInboundWorkerCount(0); }
};

TEST(DualLaneTest, IsControlRequestClassification) {
    // The control-lane membership list matches Go/JS/Java/Python.
    EXPECT_TRUE(protocol::IsControlRequest(protocol::MSG_REGISTER_REQUEST));
    EXPECT_TRUE(protocol::IsControlRequest(protocol::MSG_HEARTBEAT_REQUEST));
    EXPECT_TRUE(protocol::IsControlRequest(protocol::MSG_REGISTER_CAPABILITIES_REQ));
    EXPECT_TRUE(protocol::IsControlRequest(protocol::MSG_REGISTER_CLIENT_REQUEST));
    EXPECT_TRUE(protocol::IsControlRequest(protocol::MSG_CLIENT_HEARTBEAT_REQUEST));
    EXPECT_TRUE(protocol::IsControlRequest(protocol::MSG_PROVIDER_CONNECT_REQUEST));
    EXPECT_TRUE(protocol::IsControlRequest(protocol::MSG_PROVIDER_HEARTBEAT_REQUEST));
    EXPECT_TRUE(protocol::IsControlRequest(protocol::MSG_PROVIDER_DRAIN_REQUEST));
    EXPECT_FALSE(protocol::IsControlRequest(protocol::MSG_INVOKE_REQUEST));
    EXPECT_FALSE(protocol::IsControlRequest(protocol::MSG_INVOKE_RESPONSE));
    EXPECT_FALSE(protocol::IsControlRequest(protocol::MSG_START_TASK_REQUEST));
    EXPECT_FALSE(protocol::IsControlRequest(protocol::MSG_CANCEL_TASK_REQUEST));
}

TEST(DualLaneTest, HeartbeatSurvivesBusinessSaturation) {
    WorkerCountGuard guard(1); // Single business worker → queue fills up easily
    FakeListener agent;
    std::thread accept_thread([&] { agent.Accept(); });

    TCPTransport transport("127.0.0.1", agent.port(), 5000);
    std::atomic<bool> business_entered{false};
    transport.SetInboundHandler([&](uint32_t msg_id, uint32_t, const std::vector<uint8_t>&) {
        if (protocol::IsControlRequest(msg_id)) {
            return std::vector<uint8_t>({'p', 'o', 'n', 'g'});
        }
        business_entered.store(true);
        std::this_thread::sleep_for(std::chrono::seconds(3)); // Occupy the only business worker
        return std::vector<uint8_t>{};
    });
    transport.Connect(); // Returns void; connectivity is verified implicitly by subsequent frame exchange
    accept_thread.join();

    // Saturate the business lane: 1 worker + queue limit 4 → send 6 business requests in a row.
    for (uint32_t req_id = 101; req_id <= 106; ++req_id) {
        agent.PushRequest(protocol::MSG_INVOKE_REQUEST, req_id, {});
    }
    const auto entered_deadline = std::chrono::steady_clock::now() + std::chrono::seconds(2);
    while (!business_entered.load() && std::chrono::steady_clock::now() < entered_deadline) {
        std::this_thread::sleep_for(std::chrono::milliseconds(5));
    }
    ASSERT_TRUE(business_entered.load()) << "business handler should have started";

    // Heartbeat during the spike: the control lane must answer promptly (latency upper bound 2s, business blocked for 3s).
    const auto start = std::chrono::steady_clock::now();
    agent.PushRequest(protocol::MSG_PROVIDER_HEARTBEAT_REQUEST, 900, {});
    protocol::ParsedMessage hb {};
    ASSERT_TRUE(agent.TryReadResponseFor(900, hb, 2000))
        << "heartbeat response must arrive during business saturation";
    const auto elapsed = std::chrono::duration_cast<std::chrono::milliseconds>(
                             std::chrono::steady_clock::now() - start)
                             .count();
    EXPECT_EQ(hb.msg_id, protocol::MSG_PROVIDER_HEARTBEAT_RESPONSE);
    std::string hb_body(hb.body.begin(), hb.body.end());
    EXPECT_EQ(hb_body, "pong");
    EXPECT_LT(elapsed, 2000) << "control lane too slow under load: " << elapsed << "ms";

    // Control case: business queue full → a new business request is fail-fast answered with an empty response.
    agent.PushRequest(protocol::MSG_INVOKE_REQUEST, 901, {});
    protocol::ParsedMessage ff {};
    ASSERT_TRUE(agent.TryReadResponseFor(901, ff, 2000))
        << "saturated business lane must fast-fail with a frame";
    EXPECT_EQ(ff.msg_id, protocol::MSG_INVOKE_RESPONSE);
    EXPECT_TRUE(ff.body.empty()) << "fast-fail must carry an empty body";

    transport.Close();
}

} // namespace test
} // namespace croupier::sdk
