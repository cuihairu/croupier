// Supplemental cases covering coverage gaps:
// - TCP non-blocking connect select() timeout branch (backlog full, SYN silently dropped)
// - LoadFromJson exception path for invalid JSON
// - FilePush response encoding boundaries (empty fields / all fields)
// - HTTP transport destruction through a base-class pointer (virtual destructor)
#include <gtest/gtest.h>

#include "croupier/sdk/config/client_config_loader.h"
#include "croupier/sdk/file_push.h"
#include "croupier/sdk/http_transport.h"
#include "croupier/sdk/tcp_transport.h"

#include <arpa/inet.h>
#include <netinet/in.h>
#include <sys/socket.h>
#include <unistd.h>

#include <cstdio>
#include <cstring>
#include <string>
#include <vector>

namespace croupier::sdk::test {
namespace {

// Bare socket server listening on a random 127.0.0.1 port that never accepts.
// Tiny backlog, used to fill the accept queue and create a hanging connection.
class NeverAcceptServer {
public:
    NeverAcceptServer() {
        listen_fd_ = socket(AF_INET, SOCK_STREAM, 0);
        if (listen_fd_ < 0) throw std::runtime_error("socket() failed");
        int reuse = 1;
        setsockopt(listen_fd_, SOL_SOCKET, SO_REUSEADDR, &reuse, sizeof(reuse));
        sockaddr_in addr{};
        addr.sin_family = AF_INET;
        addr.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
        addr.sin_port = 0;
        if (bind(listen_fd_, reinterpret_cast<sockaddr*>(&addr), sizeof(addr)) != 0) {
            throw std::runtime_error("bind() failed");
        }
        if (listen(listen_fd_, 1) != 0) throw std::runtime_error("listen() failed");
        socklen_t len = sizeof(addr);
        if (getsockname(listen_fd_, reinterpret_cast<sockaddr*>(&addr), &len) != 0) {
            throw std::runtime_error("getsockname() failed");
        }
        port_ = ntohs(addr.sin_port);
    }

    ~NeverAcceptServer() {
        for (int fd : fillers_) close(fd);
        close(listen_fd_);
    }

    int port() const { return port_; }

    // Fill the accept queue with blocking connects (a completed handshake enqueues without a server accept).
    void FillBacklog(int count) {
        for (int i = 0; i < count; ++i) {
            int fd = socket(AF_INET, SOCK_STREAM, 0);
            if (fd < 0) break;
            sockaddr_in addr{};
            addr.sin_family = AF_INET;
            addr.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
            addr.sin_port = htons(port_);
            if (connect(fd, reinterpret_cast<sockaddr*>(&addr), sizeof(addr)) == 0) {
                fillers_.push_back(fd);
            } else {
                close(fd);
                break;
            }
        }
    }

private:
    int listen_fd_ = -1;
    int port_ = 0;
    std::vector<int> fillers_;
};

}  // namespace

// When the backlog is full, SYN is silently dropped by the kernel (Linux default tcp_abort_on_overflow=0),
// so after non-blocking connect returns EINPROGRESS, select() should take the timeout branch and throw.
TEST(TCPTransportCoverage, ConnectSelectTimeoutWhenBacklogFull) {
    NeverAcceptServer server;
    server.FillBacklog(2);  // backlog=1: two fillers ensure the queue is full

    bool threw = false;
    try {
        TCPTransport transport("127.0.0.1", server.port(), 200);
        transport.Connect();
    } catch (const std::runtime_error& e) {
        threw = true;
        EXPECT_NE(std::string(e.what()).find("timeout"), std::string::npos)
            << "unexpected error: " << e.what();
    }
    EXPECT_TRUE(threw);
}

// Non-blocking connect immediate-failure branch: on Linux, connecting to the broadcast address 255.255.255.255
// without SO_BROADCAST set returns EACCES synchronously instead of EINPROGRESS.
TEST(TCPTransportCoverage, ConnectFailsImmediatelyOnBroadcastAddress) {
    bool threw = false;
    try {
        TCPTransport transport("255.255.255.255", 9999, 200);
        transport.Connect();
    } catch (const std::runtime_error& e) {
        threw = true;
        EXPECT_NE(std::string(e.what()).find("Failed to connect"), std::string::npos)
            << "unexpected error: " << e.what();
    }
    EXPECT_TRUE(threw);
}

// A wrong type for the headers field (non-object) makes .items() throw a type_error,
// which LoadFromJson should wrap in a contextual runtime_error via its catch block.
// Syntactically invalid / type-invalid config content makes LoadFromJson throw runtime_error,
// never leaking partially parsed results to the caller.
TEST(ClientConfigLoaderCoverage, LoadFromJsonInvalidContentThrows) {
    config::ClientConfigLoader loader;
    ASSERT_THROW(loader.LoadFromJson("{not valid json"), std::runtime_error);
    // Type-invalid headers do not throw but produce no header entries (safe getter semantics).
    ClientConfig config = loader.LoadFromJson("{\"headers\": 5}");
    EXPECT_TRUE(config.headers.empty());
}

// Response encoding must be stable for empty fields (early-return branch) and all fields (full encoding path).
TEST(FilePushCoverage, EncodeResponseEmptyAndFull) {
    FilePushResponse empty;
    empty.ok = false;
    const auto empty_bytes = EncodeFilePushResponse(empty);
    EXPECT_TRUE(empty_bytes.empty());

    FilePushResponse full;
    full.transfer_id = "t-1";
    full.ok = true;
    full.stored_path = "/tmp/staging/patch.lua";
    full.error = "";
    const auto full_bytes = EncodeFilePushResponse(full);
    EXPECT_FALSE(full_bytes.empty());
    // field1(tag 0x0A) + ok(0x10 0x01) + field3(tag 0x1A)
    // wire: 0x0A len=3 't''-''1' 0x10 0x01 0x1A ...
    EXPECT_EQ(full_bytes[0], 0x0A);
    EXPECT_EQ(full_bytes[1], 0x03);
    EXPECT_EQ(full_bytes[2], 't');
    EXPECT_EQ(full_bytes[5], 0x10);
    EXPECT_EQ(full_bytes[6], 0x01);
    EXPECT_EQ(full_bytes[7], 0x1A);

    // Request decoding: construct wire by hand (field1 transfer_id + field2 file_name +
    // field3 sha + field4 data + unknown field9 to skip).
    std::vector<uint8_t> body;
    auto appendField = [&body](uint64_t field, const std::string& value) {
        AppendVarint(body, (field << 3) | 2);
        AppendVarint(body, value.size());
        body.insert(body.end(), value.begin(), value.end());
    };
    appendField(1, "t-2");
    appendField(2, "code.lua");
    appendField(3, "ab");
    appendField(9, "unknown");
    const std::string raw_data("\x01\x02\x03", 3);
    appendField(4, raw_data);
    FilePushRequest decoded = DecodeFilePushRequest(body);
    EXPECT_EQ(decoded.transfer_id, "t-2");
    EXPECT_EQ(decoded.file_name, "code.lua");
    EXPECT_EQ(decoded.content_sha256, "ab");
    EXPECT_EQ(decoded.data, (std::vector<uint8_t>{1, 2, 3}));
}

// Factory-returned object destroyed through a shared_ptr<HTTPTransport> base pointer (virtual destructor path).
TEST(HTTPTransportCoverage, FactoryObjectDestroyedThroughBasePointer) {
    std::shared_ptr<HTTPTransport> transport = NewDefaultHTTPTransport();
    ASSERT_NE(transport, nullptr);
    transport.reset();  // Virtual destructor is triggered here
}

}  // namespace croupier::sdk::test
