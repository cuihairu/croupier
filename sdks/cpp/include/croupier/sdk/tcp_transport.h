/**
 * @file tcp_transport.h
 * @brief TCP Transport Layer for Croupier C++ SDK.
 *
 * Implements TCP-based transport for communication with Croupier Agent
 * using the Croupier wire protocol with multiplexed request/response.
 */

#ifndef CROUPIER_SDK_TCP_TRANSPORT_H
#define CROUPIER_SDK_TCP_TRANSPORT_H

#include <atomic>
#include <condition_variable>
#include <functional>
#include <memory>
#include <mutex>
#include <queue>
#include <string>
#include <thread>
#include <unordered_map>
#include <vector>

#ifdef _WIN32
#ifndef NOMINMAX
#define NOMINMAX
#endif
#include <winsock2.h>
#include <ws2tcpip.h>
typedef SOCKET socket_t;
#define INVALID_SOCKET_VALUE INVALID_SOCKET
#define SOCKET_ERROR_VALUE SOCKET_ERROR
#else
#include <arpa/inet.h>
#include <fcntl.h>
#include <netdb.h>
#include <netinet/in.h>
#include <sys/socket.h>
#include <unistd.h>
typedef int socket_t;
#define INVALID_SOCKET_VALUE -1
#define SOCKET_ERROR_VALUE -1
#define closesocket close
#endif

#include "protocol.h"

namespace croupier {
namespace sdk {

// Forward declaration
class TCPServer;

/**
 * Handler function type for processing incoming requests.
 * @param msg_type Protocol message type
 * @param req_id Request ID from protocol header
 * @param body Request body (serialized protobuf)
 * @return Response body (serialized protobuf)
 */
using MessageHandler = std::function<std::vector<uint8_t>(uint32_t msg_type, uint32_t req_id, const std::vector<uint8_t>& body)>;

/**
 * TCP-based transport client using Croupier wire protocol.
 * Supports multiplexed request/response over a single connection.
 */
class TCPTransport {
public:
    /**
     * Initialize TCP transport.
     *
     * @param host Agent host
     * @param port Agent port
     * @param timeout_ms Request timeout in milliseconds
     */
    TCPTransport(const std::string& host = "127.0.0.1",
                 int port = 19091,
                 int timeout_ms = 30000);

    ~TCPTransport();

    // Non-copyable
    TCPTransport(const TCPTransport&) = delete;
    TCPTransport& operator=(const TCPTransport&) = delete;

    // Movable
    TCPTransport(TCPTransport&& other) noexcept;
    TCPTransport& operator=(TCPTransport&& other) noexcept;

    /**
     * Connect to the TCP server (Agent).
     * @throws std::runtime_error if connection fails or times out
     */
    void Connect();

    /**
     * Set the connection timeout (separate from request timeout).
     * @param timeout_ms Connection timeout in milliseconds (default: uses request timeout)
     */
    void SetConnectTimeout(int timeout_ms);

    /**
     * AUD-072: register a callback invoked when the read loop exits on its
     * own (peer clean EOF or network error) — i.e. the connection died
     * WITHOUT a local Close(). The callback runs on the read thread, right
     * after pending requests have been failed and the connection state has
     * been cleared; it must stay non-blocking (no dial, no join, no handler
     * work) so the read thread is never held. Not invoked for an explicit
     * Close()/destructor, and not re-invoked for stale tails of an
     * already-replaced connection.
     */
    void SetDisconnectCallback(std::function<void()> callback);

    /**
     * Close the connection.
     */
    void Close();

    /**
     * Check if connected.
     */
    bool IsConnected() const;

    // ---- Inbound (Agent -> Provider calls) ----
    // Read loop only dispatches; handlers run on a bounded worker pool
    // (default = hardware concurrency, queue = workers * 4, overflow
    // fast-fails with an empty response so Agent failover takes over).
    using InboundHandler = std::function<std::vector<uint8_t>(uint32_t msg_id, uint32_t req_id, const std::vector<uint8_t>& body)>;

    void SetInboundHandler(InboundHandler handler);
    void DispatchInbound(uint32_t msg_id, uint32_t req_id, std::vector<uint8_t> body);
    static void WriteResponseOnSocket(socket_t sock, uint32_t resp_msg_id, uint32_t req_id,
                                       const std::vector<uint8_t>& body);
    // AUD-013: variant with a connection-level write lock -- write-all writes the
    // complete frame and serializes all writes on the same socket under the lock
    // (the 4-arg delegating variant is lock-free, for single-writer/test paths only).
    // Call request frames go through WriteAll(write_mu_) and share one lock with
    // response frames, avoiding interleaving under concurrent writes.
    static void WriteResponseOnSocket(socket_t sock, uint32_t resp_msg_id, uint32_t req_id,
                                       const std::vector<uint8_t>& body,
                                       const std::shared_ptr<std::mutex>& write_mu);
    // AUD-013: write-all frame writer -- loops on send until the whole buffer
    // is written (checking only for a negative single send silently drops the
    // tail of a short write); retries EINTR immediately, and sleeps briefly
    // before retrying EAGAIN/EWOULDBLOCK (not triggered on blocking sockets;
    // guards against spinning in the nonblocking corner case); logs real
    // errors and returns false. When write_mu is non-null, the full frame is
    // written under the lock (connection-level serialization).
    static bool WriteAll(socket_t sock, const char* data, size_t len,
                         const std::shared_ptr<std::mutex>& write_mu,
                         const char* what);
    static int InboundWorkerCount();
    // Override the default inbound worker count (set 1 for a single-threaded
    // game server = serial mode: handlers run sequentially without concurrency).
    // <=0 restores the default (hardware concurrency, minimum 2).
    static void SetInboundWorkerCount(int workers);

    /**
     * Send a request and wait for response.
     *
     * @param msg_type Protocol message type (e.g., MSG_INVOKE_REQUEST)
     * @param data Protobuf serialized request body
     * @return Pair of (response_msg_type, response_data)
     * @throws std::runtime_error if not connected or request fails
     */
    std::pair<uint32_t, std::vector<uint8_t>> Call(uint32_t msg_type,
                                                    const std::vector<uint8_t>& data);

private:
    struct ResponseLatch {
        std::mutex mutex;
        std::condition_variable cv;
        std::vector<uint8_t> body;
        uint32_t msg_id = 0;
        bool ready = false;
        // AUD-072: set when the read loop died (peer EOF / network error)
        // before a response arrived. Distinguishes "connection lost" from a
        // legitimate empty response, so Call() can fail fast instead of
        // returning a fake empty success or burning the full timeout.
        bool failed = false;

        bool Wait(int timeout_ms) {
            std::unique_lock<std::mutex> lock(mutex);
            return cv.wait_for(lock, std::chrono::milliseconds(timeout_ms),
                              [this] { return ready; });
        }

        void Signal(std::vector<uint8_t> b, uint32_t mid) {
            std::lock_guard<std::mutex> lock(mutex);
            body = std::move(b);
            msg_id = mid;
            ready = true;
            cv.notify_one();
        }

        // AUD-072: wake the waiter with the failure marker (immediate, no
        // polling). Monotone: a later Signal() cannot un-fail the latch.
        void Fail() {
            std::lock_guard<std::mutex> lock(mutex);
            failed = true;
            ready = true;
            cv.notify_all();
        }

        bool IsFailed() {
            std::lock_guard<std::mutex> lock(mutex);
            return failed;
        }
    };

    // AUD-072: read loop owns one connection instance; epoch identifies the
    // connection incarnation (bumped by every Connect()). A late-exiting
    // tail of an old connection must never publish against the new one.
    void ReadLoop(uint64_t epoch);
    // AUD-072: publish a self-detected disconnect (peer EOF / network error):
    // fail every pending request on THIS connection, clear the connection
    // state, detach the (self-owned) read thread instead of joining it —
    // a thread must not join itself — then fire the disconnect callback.
    // Must be called with the connection epoch the loop was started for.
    void PublishDisconnect(uint64_t epoch);
    int ReadFully(void* buf, size_t count);
    static void PutMsgId(uint8_t* buf, uint32_t msg_id);
    static uint32_t GetMsgId(const uint8_t* buf);
    bool ConnectWithTimeout(int timeout_ms);
    void SetSocketNonBlocking(bool non_blocking);

    // Shared state of the inbound worker pool: workers hold a shared_ptr rather
    // than this, so workers can still exit safely after Close/destruction (the
    // socket fd is a value copy; send after close just returns EBADF). Fixes a
    // hang/use-after-free where "a worker looped in for(;;) forever and members
    // under destruction were used by a waiting thread".
    struct InboundPool {
        std::mutex mu;
        std::condition_variable cv;
        std::queue<std::tuple<uint32_t, uint32_t, std::vector<uint8_t>>> queue;
        std::atomic<int> queued{0};
        bool started = false;
        bool stopping = false;
        std::vector<std::thread> threads;
        InboundHandler handler;
        socket_t sock = INVALID_SOCKET_VALUE;
        // AUD-013: connection-level write lock (the same object as
        // TCPTransport::write_mu_). Workers hold only InboundPool (shared_ptr,
        // no captured this) and reach the lock through it, serializing with
        // Call's frame writes -- concurrent unlocked writes to one socket would
        // interleave the byte stream.
        std::shared_ptr<std::mutex> write_mu;
    };

    std::string host_;
    int port_;
    int timeout_ms_;
    int connect_timeout_ms_;  // Separate timeout for connection attempts
    socket_t socket_;
    // AUD-013: connection-level write lock -- Call request frames and inbound
    // response frames (pool workers) share one lock, serializing all writes to
    // the same socket. It is a shared_ptr: workers hold only InboundPool (no
    // captured this) and reach the same lock via pool->write_mu. Created at
    // construction and transferred along with the pool on move.
    std::shared_ptr<std::mutex> write_mu_;
    std::atomic<bool> connected_;
    std::atomic<bool> closing_;
    bool close_called_ = false;  // Close() is idempotent: guard against explicit Close + destructor Close both running
    std::atomic<uint32_t> next_req_id_;
    // AUD-072: connection epoch. Connect() increments it before every new
    // connection; the read loop exits carrying its own epoch and
    // PublishDisconnect only publishes when the epoch still matches -- a stale
    // tail (late read-loop exit) of an old connection must never pollute a new
    // connection's pending queue and state.
    std::atomic<uint64_t> conn_epoch_{0};
    // AUD-072: mutex for publishing a disconnect -- epoch check + state flip
    // + draining pending + self-detach of the thread must be atomic;
    // Connect()'s state reset also takes this lock, so the two sides exclude
    // each other.
    std::mutex disconnect_mu_;
    // AUD-072: disconnect callback (fired when the read thread exits; see SetDisconnectCallback).
    std::function<void()> disconnect_cb_;
    // shared_ptr rather than unique_ptr: Call() holds a latch reference while
    // waiting outside the lock. If Close() moves out the whole map and destroys
    // the local copy right after signalling, the waiter's reference keeps the
    // latch alive -- otherwise the waiter would Wait() on an already destroyed
    // mutex/cv (use-after-free: manifests as an endless futex wait or heap
    // metadata corruption).
    std::unordered_map<uint32_t, std::shared_ptr<ResponseLatch>> pending_responses_;
    std::mutex pending_mutex_;
    std::thread read_thread_;
    InboundHandler inbound_handler_;
    std::shared_ptr<InboundPool> inbound_pool_;
    // Control lane (heartbeat/registration/drain): single-worker independent
    // queue, never fail-fast. Control frames are still processed when the
    // business queue is full -- otherwise the agent misjudges the session as
    // dead and overload escalates into a connection avalanche (two lanes,
    // same rules as Go/JS/Java/Python).
    std::shared_ptr<InboundPool> control_pool_;

    // Shared helpers for both lanes: worker startup and enqueue (business and control lanes use the same pool structure).
    static void StartPoolWorkers(const std::shared_ptr<InboundPool>& pool, int workers);
    static void EnqueueOnPool(const std::shared_ptr<InboundPool>& pool, uint32_t msg_id,
                              uint32_t req_id, std::vector<uint8_t>&& body);
    // Shutdown: set stopping + clear handler/sock + detach all workers (same
    // semantics as Go MuxConn: does not wait for business traffic to drain).
    // Shared by the business and control lanes.
    static void DetachPool(std::shared_ptr<InboundPool>& pool);

    static constexpr size_t FRAME_HEADER_BYTES = 4;
    static constexpr size_t PROTOCOL_HEADER_SIZE = 8;
    static constexpr size_t MAX_FRAME_BYTES = 32 * 1024 * 1024; // 32 MB
    static constexpr uint8_t VERSION_1 = 0x01;

#ifdef _WIN32
    static bool ws_initialized_;
    static std::mutex ws_init_mutex_;
#endif
};

/**
 * TCP server for handling incoming Croupier protocol connections.
 * Used for local function registration and RPC handling.
 */
class TCPServer {
public:
    /**
     * Initialize TCP server.
     *
     * @param listen_address Listen address (e.g., "127.0.0.1:0" or "tcp://127.0.0.1:0" for auto-port)
     * @param timeout_ms Request timeout in milliseconds
     */
    explicit TCPServer(const std::string& listen_address, int timeout_ms = 30000);

    ~TCPServer();

    // Non-copyable
    TCPServer(const TCPServer&) = delete;
    TCPServer& operator=(const TCPServer&) = delete;

    /**
     * Set the message handler for processing incoming requests.
     */
    void SetHandler(MessageHandler handler);

    /**
     * Start the server (begins listening and accepting connections).
     */
    void Start();

    /**
     * Stop the server and close all connections.
     */
    void Stop();

    /**
     * Check if the server is running.
     */
    bool IsRunning() const;

    /**
     * Get the actual listen address (after binding).
     */
    std::string GetListenAddress() const;


private:
    struct ClientConnection {
        socket_t socket;
        std::thread read_thread;
        std::atomic<bool> active;
    };

    void ServerLoop();
    void HandleClient(socket_t client_socket);
    int ReadFully(socket_t sock, void* buf, size_t count);
    bool SendMessage(socket_t sock, uint32_t msg_type, uint32_t req_id, const std::vector<uint8_t>& body);

    std::string listen_address_;
    socket_t server_socket_;
    std::atomic<bool> running_;
    std::atomic<bool> accept_thread_running_;
    std::thread accept_thread_;
    MessageHandler handler_;
    std::mutex handler_mutex_;
    std::vector<std::unique_ptr<ClientConnection>> clients_;
    std::mutex clients_mutex_;
    std::string actual_listen_address_;

    static constexpr size_t MAX_FRAME_BYTES = 32 * 1024 * 1024; // 32 MB
    static constexpr uint8_t VERSION_1 = 0x01;

#ifdef _WIN32
    static bool ws_initialized_;
    static std::mutex ws_init_mutex_;
#endif
};

} // namespace sdk
} // namespace croupier

#endif // CROUPIER_SDK_TCP_TRANSPORT_H
