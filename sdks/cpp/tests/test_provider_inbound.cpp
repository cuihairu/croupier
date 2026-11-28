// Tests for the Agent → Provider inbound dispatch path (covers
// handleAgentRequest / TCPTransport::DispatchInbound worker pool /
// WriteResponseSilently / ParseTCPAddress edge cases / ParseMessage failure
// paths).
//
// RawFakeAgent uses raw sockets instead of the SDK TCPServer — TCPServer can
// only answer passively and cannot proactively push requests
// (invoke/heartbeat) to the Provider.
#include <gtest/gtest.h>
#include "croupier/sdk/croupier_client.h"
#include "croupier/sdk/protocol.h"
#include "croupier/agent/v1/register.pb.h"
#include "croupier/sdk/v1/provider.pb.h"
#include "croupier/sdk/v1/invocation.pb.h"

#include <atomic>
#include <chrono>
#include <cstring>
#include <memory>
#include <string>
#include <thread>
#include <vector>
#include <zlib.h>

#ifdef _WIN32
#include <winsock2.h>
#include <ws2tcpip.h>
#pragma comment(lib, "ws2_32.lib")
using socket_t = SOCKET;
#define INVALID_SOCK INVALID_SOCKET
#else
#include <arpa/inet.h>
#include <netinet/in.h>
#include <sys/socket.h>
#include <unistd.h>
using socket_t = int;
#define INVALID_SOCK (-1)
#define closesocket ::close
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

// Raw fake agent: answers the ProviderConnect handshake, then can
// proactively push arbitrary request frames.
class RawFakeAgent {
public:
    RawFakeAgent() {
        auto fatal = [](bool ok, const char* what) {
            if (!ok) throw std::runtime_error(what);
        };
        listen_fd_ = ::socket(AF_INET, SOCK_STREAM, 0);
        fatal(listen_fd_ != INVALID_SOCK, "socket() failed");
        sockaddr_in addr{};
        addr.sin_family = AF_INET;
        addr.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
        addr.sin_port = 0;
        fatal(::bind(listen_fd_, reinterpret_cast<sockaddr*>(&addr), sizeof(addr)) == 0, "bind() failed");
        fatal(::listen(listen_fd_, 1) == 0, "listen() failed");
        sockaddr_in bound{};
        socklen_t blen = sizeof(bound);
        fatal(::getsockname(listen_fd_, reinterpret_cast<sockaddr*>(&bound), &blen) == 0, "getsockname() failed");
        port_ = ntohs(bound.sin_port);
    }

    ~RawFakeAgent() {
        if (conn_ != INVALID_SOCK) closesocket(conn_);
        if (listen_fd_ != INVALID_SOCK) closesocket(listen_fd_);
    }

    std::string address() const { return "127.0.0.1:" + std::to_string(port_); }

    void AcceptAndHandshake() {
        conn_ = ::accept(listen_fd_, nullptr, nullptr);
        ASSERT_NE(conn_, INVALID_SOCK);
        // Read ProviderConnectRequest and answer with a session_id.
        auto first = ReadFrame();
        ASSERT_EQ(first.msg_id, protocol::MSG_PROVIDER_CONNECT_REQUEST);
        v1::ProviderConnectResponse resp;
        resp.set_session_id("raw-session-1");
        std::string out;
        resp.SerializeToString(&out);
        WriteFrame(protocol::MSG_PROVIDER_CONNECT_RESPONSE, first.req_id,
                   std::vector<uint8_t>(out.begin(), out.end()));
    }

    void PushRequest(uint32_t msg_id, uint32_t req_id, const std::vector<uint8_t>& body) {
        WriteFrame(msg_id, req_id, body);
    }

    // Accept a reconnect from the client (both drain recovery and
    // disconnect-reconnect initiate a second handshake).
    void AcceptAndHandshakeAgain() {
        if (conn_ != INVALID_SOCK) closesocket(conn_);
        conn_ = INVALID_SOCK;
        AcceptAndHandshake();
    }

    // Accept reconnect handshakes in a loop until StopListener() closes the
    // listener. Drain recovery and heartbeat-failure retry may trigger
    // multiple reconnects; answering each one avoids a stuck accept that
    // leaves the client's registration waiting until timeout (root cause of
    // a historical 40s hang).
    void AcceptAndHandshakeLoop() {
        while (true) {
            int fd = ::accept(listen_fd_, nullptr, nullptr);
            if (fd == INVALID_SOCK) return; // listener closed
            if (conn_ != INVALID_SOCK) closesocket(conn_);
            conn_ = fd;
            EnsureRecvTimeout();
            protocol::ParsedMessage first{};
            if (!TryReadFrame(first)) continue;
            if (first.msg_id != protocol::MSG_PROVIDER_CONNECT_REQUEST) continue;
            v1::ProviderConnectResponse resp;
            resp.set_session_id("raw-session-2");
            std::string out;
            resp.SerializeToString(&out);
            WriteFrame(protocol::MSG_PROVIDER_CONNECT_RESPONSE, first.req_id,
                       std::vector<uint8_t>(out.begin(), out.end()));
        }
    }

    void StopListener() {
        if (listen_fd_ != INVALID_SOCK) {
            // close() does not wake a blocked accept: shutdown() must come
            // first so accept() returns immediately, otherwise the handshake
            // loop thread can never exit.
            ::shutdown(listen_fd_, SHUT_RDWR);
            closesocket(listen_fd_);
            listen_fd_ = INVALID_SOCK;
        }
    }

    protocol::ParsedMessage ReadFrame() {
        uint8_t hdr[4] = {0};
        if (!ReadAll(conn_, hdr, 4)) ADD_FAILURE() << "read frame header failed";
        uint32_t len = (uint32_t(hdr[0]) << 24) | (uint32_t(hdr[1]) << 16) |
                       (uint32_t(hdr[2]) << 8) | uint32_t(hdr[3]);
        std::vector<uint8_t> payload(len);
        if (len > 0 && !ReadAll(conn_, payload.data(), len)) {
            ADD_FAILURE() << "read frame body failed";
        }
        return protocol::ParseMessage(payload);
    }

    // Read frames until the req_id matches (responses may arrive out of
    // order; other frames are skipped and left for the caller — this test
    // file only sees small sequential traffic, so reading directly and
    // asserting on it is sufficient).
    protocol::ParsedMessage ReadResponseFor(uint32_t req_id) {
        for (int i = 0; i < 16; ++i) {
            auto m = ReadFrame();
            if (m.req_id == req_id) return m;
        }
        ADD_FAILURE() << "expected response for req_id " << req_id << " not seen";
        return protocol::ParseMessage({});
    }

    // Soft-read one frame: connection close or read timeout returns false
    // instead of counting as failure. Used for best-effort frames such as the
    // drain rejection response — the client closes the old connection as soon
    // as drain recovery completes, so whether the rejection frame gets
    // written races legally with the recovery action.
    bool TryReadFrame(protocol::ParsedMessage& out) {
        EnsureRecvTimeout();
        uint8_t hdr[4] = {0};
        if (!ReadAll(conn_, hdr, 4)) return false;
        uint32_t len = (uint32_t(hdr[0]) << 24) | (uint32_t(hdr[1]) << 16) |
                       (uint32_t(hdr[2]) << 8) | uint32_t(hdr[3]);
        std::vector<uint8_t> payload(len);
        if (len > 0 && !ReadAll(conn_, payload.data(), len)) return false;
        out = protocol::ParseMessage(payload);
        return true;
    }

    // Soft response wait with a deadline: returns true when req_id matches;
    // returns false if the connection closes first (peer recovered and
    // reconnected); the caller decides the semantics.
    bool TryReadResponseFor(uint32_t req_id, protocol::ParsedMessage& out, int timeout_ms) {
        const auto deadline = std::chrono::steady_clock::now() + std::chrono::milliseconds(timeout_ms);
        while (std::chrono::steady_clock::now() < deadline) {
            protocol::ParsedMessage m{};
            if (!TryReadFrame(m)) return false;
            if (m.req_id == req_id) {
                out = m;
                return true;
            }
        }
        return false;
    }

private:
    // Set a 200ms receive timeout on the current connection so soft reads do
    // not block when no data arrives.
    void EnsureRecvTimeout() {
        if (conn_ == INVALID_SOCK) return;
        struct timeval tv {};
        tv.tv_sec = 0;
        tv.tv_usec = 200 * 1000;
        ::setsockopt(conn_, SOL_SOCKET, SO_RCVTIMEO, &tv, sizeof(tv));
    }

    void WriteFrame(uint32_t msg_id, uint32_t req_id, const std::vector<uint8_t>& body) {
        auto frame = protocol::NewMessage(msg_id, req_id, body);
        std::vector<uint8_t> wrapped(4 + frame.size());
        wrapped[0] = static_cast<uint8_t>((frame.size() >> 24) & 0xFF);
        wrapped[1] = static_cast<uint8_t>((frame.size() >> 16) & 0xFF);
        wrapped[2] = static_cast<uint8_t>((frame.size() >> 8) & 0xFF);
        wrapped[3] = static_cast<uint8_t>(frame.size() & 0xFF);
        std::memcpy(wrapped.data() + 4, frame.data(), frame.size());
        ASSERT_TRUE(SendAll(conn_, wrapped.data(), wrapped.size()));
    }

    socket_t listen_fd_{INVALID_SOCK};
    socket_t conn_{INVALID_SOCK};
    int port_{0};
};

ClientConfig ProviderConfig(const std::string& addr) {
    ClientConfig config;
    config.game_id = "game-test";
    config.env = "development";
    config.service_id = "cpp-inbound-tests";
    config.agent_addr = addr;
    config.timeout_seconds = 5;
    config.connect_timeout_seconds = 2;
    config.heartbeat_interval = 30; // stretch the heartbeat interval to avoid interleaving with assertions
    config.disable_logging = true;
    return config;
}

std::vector<uint8_t> InvokeBody(const std::string& function_id, const std::string& payload) {
    v1::InvokeRequest req;
    req.set_function_id(function_id);
    req.set_payload(payload);
    std::string out;
    req.SerializeToString(&out);
    return std::vector<uint8_t>(out.begin(), out.end());
}

TEST(ProviderInboundTest, AgentInvokeReachesHandlerAndReturnsPayload) {
    RawFakeAgent agent;
    std::thread agent_thread([&] { agent.AcceptAndHandshake(); });

    CroupierClient client(ProviderConfig(agent.address()));
    FunctionDescriptor desc;
    desc.id = "test.echo";
    desc.version = "1.0.0";
    desc.operation = "echo";
    desc.capability = "action";
    desc.risk = "safe";
    std::atomic<int> calls{0};
    ASSERT_TRUE(client.RegisterFunction(
        desc, [&](const std::string&, const std::string& payload) {
            calls.fetch_add(1);
            return "echo:" + payload;
        }));
    ASSERT_TRUE(client.Connect());
    agent_thread.join();

    agent.PushRequest(protocol::MSG_INVOKE_REQUEST, 9001, InvokeBody("test.echo", "hi"));
    auto resp = agent.ReadResponseFor(9001);
    v1::InvokeResponse parsed;
    ASSERT_TRUE(parsed.ParseFromArray(resp.body.data(), static_cast<int>(resp.body.size())));
    EXPECT_EQ(parsed.payload(), "echo:hi");
    EXPECT_GE(calls.load(), 1);

    client.Close();
}

TEST(ProviderInboundTest, AgentInvokeUnknownFunctionReturnsEmpty) {
    RawFakeAgent agent;
    std::thread agent_thread([&] { agent.AcceptAndHandshake(); });

    CroupierClient client(ProviderConfig(agent.address()));
    FunctionDescriptor desc;
    desc.id = "known.fn";
    desc.version = "1.0.0";
    desc.operation = "noop";
    desc.capability = "action";
    desc.risk = "safe";
    ASSERT_TRUE(client.RegisterFunction(
        desc, [](const std::string&, const std::string&) { return std::string("{}"); }));
    ASSERT_TRUE(client.Connect());
    agent_thread.join();

    agent.PushRequest(protocol::MSG_INVOKE_REQUEST, 9002, InvokeBody("missing.fn", ""));
    auto resp = agent.ReadResponseFor(9002);
    EXPECT_TRUE(resp.body.empty()); // unregistered function → empty response body
    client.Close();
}

TEST(ProviderInboundTest, AgentInvokeGarbageBodyIsContained) {
    // Invalid protobuf body: the ParseMessage throw is caught by
    // handleAgentRequest, which replies with an empty response (no connection
    // crash, no session drop).
    RawFakeAgent agent;
    std::thread agent_thread([&] { agent.AcceptAndHandshake(); });

    CroupierClient client(ProviderConfig(agent.address()));
    FunctionDescriptor desc;
    desc.id = "test.echo";
    desc.version = "1.0.0";
    desc.operation = "echo";
    desc.capability = "action";
    desc.risk = "safe";
    ASSERT_TRUE(client.RegisterFunction(
        desc, [](const std::string&, const std::string& p) { return p; }));
    ASSERT_TRUE(client.Connect());
    agent_thread.join();

    std::vector<uint8_t> garbage{0xFF, 0xFF, 0xFF, 0xFF, 0x00, 0x01};
    agent.PushRequest(protocol::MSG_INVOKE_REQUEST, 9003, garbage);
    auto resp = agent.ReadResponseFor(9003);
    EXPECT_TRUE(resp.body.empty());

    // The connection stays usable: later valid requests are answered normally.
    agent.PushRequest(protocol::MSG_INVOKE_REQUEST, 9004, InvokeBody("test.echo", "still-alive"));
    auto resp2 = agent.ReadResponseFor(9004);
    v1::InvokeResponse parsed;
    ASSERT_TRUE(parsed.ParseFromArray(resp2.body.data(), static_cast<int>(resp2.body.size())));
    EXPECT_EQ(parsed.payload(), "still-alive");
    client.Close();
}

TEST(ProviderInboundTest, AgentHeartbeatPongKeepsSessionAlive) {
    RawFakeAgent agent;
    std::thread agent_thread([&] { agent.AcceptAndHandshake(); });

    CroupierClient client(ProviderConfig(agent.address()));
    FunctionDescriptor desc;
    desc.id = "test.echo";
    desc.version = "1.0.0";
    desc.operation = "echo";
    desc.capability = "action";
    desc.risk = "safe";
    ASSERT_TRUE(client.RegisterFunction(
        desc, [](const std::string&, const std::string& p) { return p; }));
    ASSERT_TRUE(client.Connect());
    agent_thread.join();

    agent.PushRequest(protocol::MSG_PROVIDER_HEARTBEAT_REQUEST, 9005, {});
    auto resp = agent.ReadResponseFor(9005);
    // An empty ProviderHeartbeatResponse serializes to an empty body, but the
    // frame arriving at all proves the pong path.
    EXPECT_EQ(resp.msg_id, protocol::MSG_PROVIDER_HEARTBEAT_RESPONSE);
    client.Close();
}

TEST(ProviderInboundTest, ConcurrentInvocationsAllAnswered) {
    // Bounded worker-pool concurrent dispatch: N concurrent invokes are all
    // answered with correct payloads.
    RawFakeAgent agent;
    std::thread agent_thread([&] { agent.AcceptAndHandshake(); });

    CroupierClient client(ProviderConfig(agent.address()));
    FunctionDescriptor desc;
    desc.id = "test.slow";
    desc.version = "1.0.0";
    desc.operation = "slow";
    desc.capability = "action";
    desc.risk = "safe";
    ASSERT_TRUE(client.RegisterFunction(
        desc, [](const std::string&, const std::string& payload) {
            std::this_thread::sleep_for(std::chrono::milliseconds(30));
            return "done:" + payload;
        }));
    ASSERT_TRUE(client.Connect());
    agent_thread.join();

    constexpr uint32_t kTotal = 16;
    for (uint32_t i = 0; i < kTotal; ++i) {
        agent.PushRequest(protocol::MSG_INVOKE_REQUEST, 10000 + i,
                          InvokeBody("test.slow", std::to_string(i)));
    }
    int ok = 0;
    for (uint32_t i = 0; i < kTotal; ++i) {
        auto resp = agent.ReadFrame();
        if (resp.body.empty()) continue; // fast failure on queue saturation is also legal
        v1::InvokeResponse parsed;
        if (parsed.ParseFromArray(resp.body.data(), static_cast<int>(resp.body.size())) &&
            parsed.payload().rfind("done:", 0) == 0) {
            ++ok;
        }
    }
    // Slow handler 30ms × 16 / worker count — ample headroom, all answered.
    EXPECT_EQ(ok, kTotal);
    client.Close();
}

TEST(ClientAddressTest, InvalidTCPAddressesRejected) {
    // Connect() catches the ParseTCPAddress exception internally and returns
    // false (does not rethrow).
    const std::string bad_addresses[] = {"127.0.0.1", "no-port", "[::1]", "[::1]noport",
                                         "127.0.0.1:notaport", "127.0.0.1:0", "127.0.0.1:70000"};
    for (const std::string& bad : bad_addresses) {
        CroupierClient client(ProviderConfig(bad));
        EXPECT_FALSE(client.Connect()) << "address: " << bad;
    }
}

TEST(ClientAddressTest, HTTPSchemeRejectedForTCPClient) {
    // http:// is a Server address for the Invoker; the Provider TCP client
    // must reject it.
    CroupierClient client(ProviderConfig("http://127.0.0.1:18780"));
    EXPECT_FALSE(client.Connect());
}

} // namespace
} // namespace croupier::sdk::test

namespace croupier::sdk::test {
namespace {

// Agent issues drain: the client immediately replies with an empty ack and
// sets IsDraining; new Invokes during drain are rejected (error payload);
// the state clears after recovery.
TEST(ProviderInboundTest, AgentDrainAcksRejectsInvokeAndRecovers) {
    RawFakeAgent agent;
    std::thread agent_thread([&] { agent.AcceptAndHandshake(); });

    CroupierClient client(ProviderConfig(agent.address()));
    FunctionDescriptor desc;
    desc.id = "test.echo";
    desc.version = "1.0.0";
    desc.operation = "echo";
    desc.capability = "action";
    desc.risk = "safe";
    std::atomic<int> calls{0};
    ASSERT_TRUE(client.RegisterFunction(
        desc, [&](const std::string&, const std::string& payload) {
            calls.fetch_add(1);
            std::this_thread::sleep_for(std::chrono::milliseconds(120));
            return "echo:" + payload;
        }));
    ASSERT_TRUE(client.Connect());
    agent_thread.join();

    EXPECT_FALSE(client.IsDraining());

    // In-flight call goes first: the handler sleeps 120ms, drain must wait
    // for it to finish. A fixed 30ms does not guarantee the handler has been
    // entered (on slow machines drain can arrive before the in-flight
    // registration, letting recovery finish first and invalidating the
    // rejection assertion) — so we poll to confirm the in-flight call truly
    // executed.
    agent.PushRequest(protocol::MSG_INVOKE_REQUEST, 9101, InvokeBody("test.echo", "inflight"));
    for (int i = 0; i < 200 && calls.load() == 0; ++i) {
        std::this_thread::sleep_for(std::chrono::milliseconds(10));
    }
    ASSERT_EQ(calls.load(), 1);

    // Push the drain request (req_id 9102)
    agent.PushRequest(protocol::MSG_PROVIDER_DRAIN_REQUEST, 9102, {});

    // A new Invoke during drain is rejected (the handler must not run).
    // The rejection response is best-effort: the client closes the old
    // connection once drain recovery completes, so whether the rejection
    // frame gets written races legally with the recovery action (on slow
    // machines recovery may beat dispatch).
    // If the response is read, assert its content strictly; if the
    // connection closes first, rely only on the calls invariant.
    agent.PushRequest(protocol::MSG_INVOKE_REQUEST, 9103, InvokeBody("test.echo", "rejected"));
    protocol::ParsedMessage rejected{};
    bool seen_reject = agent.TryReadResponseFor(9103, rejected, 2000);
    if (seen_reject) {
        v1::InvokeResponse rejected_resp;
        ASSERT_TRUE(rejected_resp.ParseFromArray(rejected.body.data(), static_cast<int>(rejected.body.size())));
        EXPECT_NE(rejected_resp.payload().find("provider is draining"), std::string::npos);
    }
    EXPECT_EQ(calls.load(), 1); // only the in-flight call executed

    // Drain ack frame (empty ProviderDrainResponse). If waiting on 9103
    // already drained the connection (EOF), the ack may likewise never be
    // written — soft-read and assert best-effort.
    protocol::ParsedMessage ack{};
    if (agent.TryReadResponseFor(9102, ack, 1000)) {
        EXPECT_EQ(ack.msg_id, protocol::MSG_PROVIDER_DRAIN_RESPONSE);
        EXPECT_TRUE(ack.body.empty());
    }

    // Wait for the in-flight call to finish + recovery (auto_reconnect
    // defaults to true → reconnect and re-register). Answer any number of
    // reconnects in a loop: both drain recovery and heartbeat failure can
    // trigger another reconnect; answering only once leaves later
    // registrations waiting until timeout (historical 40s hang).
    std::thread reconnect_thread([&] { agent.AcceptAndHandshakeLoop(); });
    for (int i = 0; i < 100 && client.IsDraining(); ++i) {
        std::this_thread::sleep_for(std::chrono::milliseconds(20));
    }
    EXPECT_FALSE(client.IsDraining());

    client.Close();
    agent.StopListener();
    reconnect_thread.join();
}

// Drain idempotency: repeated requests only get an ack, recovery is not
// triggered again.
TEST(ProviderInboundTest, AgentDrainIsIdempotent) {
    RawFakeAgent agent;
    std::thread agent_thread([&] { agent.AcceptAndHandshake(); });

    CroupierClient client(ProviderConfig(agent.address()));
    FunctionDescriptor desc;
    desc.id = "test.echo";
    desc.version = "1.0.0";
    desc.operation = "echo";
    desc.capability = "action";
    desc.risk = "safe";
    ASSERT_TRUE(client.RegisterFunction(
        desc, [](const std::string&, const std::string& payload) { return payload; }));
    ASSERT_TRUE(client.Connect());
    agent_thread.join();

    agent.PushRequest(protocol::MSG_PROVIDER_DRAIN_REQUEST, 9201, {});
    auto ack1 = agent.ReadResponseFor(9201);
    EXPECT_EQ(ack1.msg_id, protocol::MSG_PROVIDER_DRAIN_RESPONSE);
    agent.PushRequest(protocol::MSG_PROVIDER_DRAIN_REQUEST, 9202, {});
    auto ack2 = agent.ReadResponseFor(9202);
    EXPECT_EQ(ack2.msg_id, protocol::MSG_PROVIDER_DRAIN_RESPONSE);
    EXPECT_TRUE(client.IsDraining());

    client.Close();
}

}  // namespace

// ===== F: control-plane manifest upload — end-to-end frame loop =====

namespace {

socket_t listen_tcp(unsigned short* out_port) {
    socket_t fd = ::socket(AF_INET, SOCK_STREAM, 0);
    if (fd == INVALID_SOCK) return INVALID_SOCK;
    sockaddr_in addr{};
    addr.sin_family = AF_INET;
    addr.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
    addr.sin_port = 0;
    if (::bind(fd, reinterpret_cast<sockaddr*>(&addr), sizeof(addr)) != 0 ||
        ::listen(fd, 1) != 0) {
        closesocket(fd);
        return INVALID_SOCK;
    }
    sockaddr_in bound{};
    socklen_t blen = sizeof(bound);
    ::getsockname(fd, reinterpret_cast<sockaddr*>(&bound), &blen);
    *out_port = ntohs(bound.sin_port);
    return fd;
}

std::vector<uint8_t> recv_exact(socket_t conn, size_t len) {
    std::vector<uint8_t> out(len);
    size_t got = 0;
    while (got < len) {
        int n = static_cast<int>(::recv(conn, reinterpret_cast<char*>(out.data()) + got,
                                        static_cast<int>(len - got), 0));
        if (n <= 0) return {};
        got += static_cast<size_t>(n);
    }
    return out;
}

std::string gzip_decompress(const std::string& compressed) {
    std::string out;
    z_stream stream{};
    if (inflateInit2(&stream, 15 + 16) != Z_OK) return out;
    stream.next_in = reinterpret_cast<Bytef*>(const_cast<char*>(compressed.data()));
    stream.avail_in = static_cast<uInt>(compressed.size());
    char buffer[4096];
    int status = Z_OK;
    do {
        stream.next_out = reinterpret_cast<Bytef*>(buffer);
        stream.avail_out = sizeof(buffer);
        status = inflate(&stream, Z_NO_FLUSH);
        if (status != Z_OK && status != Z_STREAM_END && status != Z_BUF_ERROR) break;
        out.append(buffer, sizeof(buffer) - stream.avail_out);
    } while (status != Z_STREAM_END);
    inflateEnd(&stream);
    return out;
}

}  // namespace

TEST(ManifestUploadTest, UploadsGzippedManifestToControlPlane) {
    // Agent (reusing RawFakeAgent for the full handshake) + control plane
    // (separate listener)
    RawFakeAgent agent;
    std::thread agent_thread([&] { agent.AcceptAndHandshake(); });

    unsigned short control_port = 0;
    socket_t control_fd = listen_tcp(&control_port);
    ASSERT_NE(control_fd, INVALID_SOCK);

    std::atomic<bool> got_manifest{false};
    std::thread control_thread([&] {
        socket_t conn = ::accept(control_fd, nullptr, nullptr);
        if (conn == INVALID_SOCK) return;
        auto header = recv_exact(conn, 4);
        if (header.empty()) return;
        uint32_t len = (uint32_t(header[0]) << 24) | (uint32_t(header[1]) << 16) |
                       (uint32_t(header[2]) << 8) | uint32_t(header[3]);
        auto frame_body = recv_exact(conn, len);
        constexpr size_t kHeaderSize = 8;  // version(1) + msg_id(3) + req_id(4)
        if (frame_body.size() < kHeaderSize) return;
        uint32_t msg_id = protocol::GetMsgID(frame_body.data() + 1);
        ASSERT_EQ(msg_id, static_cast<unsigned>(protocol::MSG_REGISTER_CAPABILITIES_REQ));
        uint32_t req_id = (uint32_t(frame_body[4]) << 24) | (uint32_t(frame_body[5]) << 16) |
                          (uint32_t(frame_body[6]) << 8) | uint32_t(frame_body[7]);

        ::croupier::agent::v1::RegisterCapabilitiesRequest req;
        ASSERT_TRUE(req.ParseFromArray(frame_body.data() + kHeaderSize,
                                       static_cast<int>(frame_body.size() - kHeaderSize)));
        std::string decompressed =
            gzip_decompress(std::string(req.manifest_json_gz().begin(),
                                        req.manifest_json_gz().end()));
        EXPECT_NE(decompressed.find("\"provider\""), std::string::npos);
        EXPECT_NE(decompressed.find("player.ban"), std::string::npos);
        got_manifest.store(true);

        // Reply with the ack frame
        ::croupier::agent::v1::RegisterCapabilitiesResponse ack;
        std::string ack_out;
        ack.SerializeToString(&ack_out);
        auto resp_frame = protocol::NewMessage(
            protocol::GetResponseMsgID(msg_id), req_id,
            std::vector<uint8_t>(ack_out.begin(), ack_out.end()));
        std::vector<uint8_t> wrapped(4 + resp_frame.size());
        wrapped[0] = static_cast<uint8_t>((resp_frame.size() >> 24) & 0xFF);
        wrapped[1] = static_cast<uint8_t>((resp_frame.size() >> 16) & 0xFF);
        wrapped[2] = static_cast<uint8_t>((resp_frame.size() >> 8) & 0xFF);
        wrapped[3] = static_cast<uint8_t>(resp_frame.size() & 0xFF);
        std::memcpy(wrapped.data() + 4, resp_frame.data(), resp_frame.size());
        ::send(conn, reinterpret_cast<const char*>(wrapped.data()),
               static_cast<int>(wrapped.size()), 0);
        closesocket(conn);
    });

    ClientConfig config;
    config.agent_addr = agent.address();
    config.control_addr = "127.0.0.1:" + std::to_string(control_port);
    config.service_id = "cpp-manifest-test";
    config.game_id = "game-test";
    config.env = "development";
    config.timeout_seconds = 5;
    config.disable_logging = true;

    CroupierClient client(config);
    FunctionDescriptor desc;
    desc.id = "player.ban";
    desc.version = "1.0.0";
    desc.input_schema = R"({"type":"object","properties":{"id":{"type":"string"}}})";
    ASSERT_TRUE(client.RegisterFunction(desc, [](const std::string&, const std::string&) {
        return std::string("ok");
    }));

    // Inside Connect: after the agent handshake succeeds, the manifest is
    // uploaded to the control plane (best-effort)
    ASSERT_TRUE(client.Connect());
    control_thread.join();
    agent_thread.join();
    client.Close();
    closesocket(control_fd);
    ASSERT_TRUE(got_manifest.load());
}

}  // namespace croupier::sdk::test

namespace croupier::sdk::test {

// ===== F: Provider-side inbound payload validation =====

TEST(ProviderInboundTest, InputValidationRejectsInvalidPayload) {
    RawFakeAgent agent;
    std::thread agent_thread([&] { agent.AcceptAndHandshake(); });

    ClientConfig config = ProviderConfig(agent.address());
    config.validate_input_payloads = true;
    CroupierClient client(config);
    FunctionDescriptor desc;
    desc.id = "player.ban";
    desc.version = "1.0.0";
    desc.capability = "action";
    desc.risk = "high";
    desc.input_schema =
        R"({"type":"object","properties":{"id":{"type":"string"}},"required":["id"]})";
    std::atomic<int> calls{0};
    ASSERT_TRUE(client.RegisterFunction(
        desc, [&](const std::string&, const std::string&) {
            calls.fetch_add(1);
            return std::string("ok");
        }));
    ASSERT_TRUE(client.Connect());
    agent_thread.join();

    // Missing required field: replies with an error payload, the handler is
    // not called
    agent.PushRequest(protocol::MSG_INVOKE_REQUEST, 9101, InvokeBody("player.ban", "{}"));
    auto resp = agent.ReadResponseFor(9101);
    v1::InvokeResponse parsed;
    ASSERT_TRUE(parsed.ParseFromArray(resp.body.data(), static_cast<int>(resp.body.size())));
    EXPECT_NE(parsed.payload().find("payload validation failed"), std::string::npos)
        << "payload=" << parsed.payload();
    EXPECT_EQ(calls.load(), 0);

    client.Close();
}

TEST(ProviderInboundTest, InputValidationPassesValidPayload) {
    RawFakeAgent agent;
    std::thread agent_thread([&] { agent.AcceptAndHandshake(); });

    ClientConfig config = ProviderConfig(agent.address());
    config.validate_input_payloads = true;
    CroupierClient client(config);
    FunctionDescriptor desc;
    desc.id = "player.ban";
    desc.version = "1.0.0";
    desc.input_schema =
        R"({"type":"object","properties":{"id":{"type":"string"}},"required":["id"]})";
    ASSERT_TRUE(client.RegisterFunction(
        desc, [&](const std::string&, const std::string& payload) {
            return "ban:" + payload;
        }));
    ASSERT_TRUE(client.Connect());
    agent_thread.join();

    agent.PushRequest(protocol::MSG_INVOKE_REQUEST, 9102,
                      InvokeBody("player.ban", R"({"id":"p1"})"));
    auto resp = agent.ReadResponseFor(9102);
    v1::InvokeResponse parsed;
    ASSERT_TRUE(parsed.ParseFromArray(resp.body.data(), static_cast<int>(resp.body.size())));
    EXPECT_EQ(parsed.payload(), "ban:{\"id\":\"p1\"}");

    client.Close();
}

TEST(ProviderInboundTest, InputValidationDisabledKeepsLegacyBehavior) {
    RawFakeAgent agent;
    std::thread agent_thread([&] { agent.AcceptAndHandshake(); });

    ClientConfig config = ProviderConfig(agent.address());
    // validate_input_payloads defaults to false
    CroupierClient client(config);
    FunctionDescriptor desc;
    desc.id = "player.ban";
    desc.version = "1.0.0";
    desc.input_schema =
        R"({"type":"object","properties":{"id":{"type":"string"}},"required":["id"]})";
    std::atomic<int> calls{0};
    ASSERT_TRUE(client.RegisterFunction(
        desc, [&](const std::string&, const std::string&) {
            calls.fetch_add(1);
            return std::string("ok");
        }));
    ASSERT_TRUE(client.Connect());
    agent_thread.join();

    agent.PushRequest(protocol::MSG_INVOKE_REQUEST, 9103, InvokeBody("player.ban", "{}"));
    auto resp = agent.ReadResponseFor(9103);
    v1::InvokeResponse parsed;
    ASSERT_TRUE(parsed.ParseFromArray(resp.body.data(), static_cast<int>(resp.body.size())));
    EXPECT_EQ(parsed.payload(), "ok");
    EXPECT_GE(calls.load(), 1);

    client.Close();
}

TEST(ProviderInboundTest, InputValidationSkipsWhenSchemaMissing) {
    RawFakeAgent agent;
    std::thread agent_thread([&] { agent.AcceptAndHandshake(); });

    ClientConfig config = ProviderConfig(agent.address());
    config.validate_input_payloads = true;
    CroupierClient client(config);
    FunctionDescriptor desc;
    desc.id = "player.free";  // no input_schema declared
    desc.version = "1.0.0";
    ASSERT_TRUE(client.RegisterFunction(
        desc, [](const std::string&, const std::string&) { return std::string("ok"); }));
    ASSERT_TRUE(client.Connect());
    agent_thread.join();

    agent.PushRequest(protocol::MSG_INVOKE_REQUEST, 9104, InvokeBody("player.free", "{}"));
    auto resp = agent.ReadResponseFor(9104);
    v1::InvokeResponse parsed;
    ASSERT_TRUE(parsed.ParseFromArray(resp.body.data(), static_cast<int>(resp.body.size())));
    EXPECT_EQ(parsed.payload(), "ok");

    client.Close();
}

}  // namespace croupier::sdk::test
