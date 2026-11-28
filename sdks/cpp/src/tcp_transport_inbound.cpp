/**
 * @file tcp_transport_inbound.cpp
 * @brief TCPTransport inbound dispatch for Croupier C++ SDK.
 */


#include "croupier/sdk/tcp_transport.h"
#include "croupier/sdk/logger.h"
#include <algorithm>
#include <sstream>
#include <stdexcept>
#include <cstring>
#include <cstddef>
#include <iostream>

#ifdef _WIN32
#include <winsock2.h>
#include <ws2tcpip.h>
#include <BaseTsd.h>
#ifdef _MSC_VER
#pragma comment(lib, "ws2_32.lib")
#endif
// Windows doesn't have ssize_t, use intptr_t instead
typedef intptr_t ssize_t;
#else
#include <errno.h>
#include <arpa/inet.h>
#include <netinet/in.h>
#include <sys/socket.h>
#include <unistd.h>
#endif

namespace croupier {
namespace sdk {

// ---- Inbound dispatch ----

namespace {
std::atomic<int> g_inbound_worker_override{0};
}

void TCPTransport::SetInboundWorkerCount(int workers) {
    g_inbound_worker_override.store(workers);
}

int TCPTransport::InboundWorkerCount() {
    const int overrideWorkers = g_inbound_worker_override.load();
    if (overrideWorkers > 0) {
        return overrideWorkers;
    }
    unsigned int n = std::thread::hardware_concurrency();
    return n == 0 ? 2 : static_cast<int>(std::max(2u, n));
}

void TCPTransport::SetInboundHandler(InboundHandler handler) {
    inbound_handler_ = std::move(handler);
    // Synchronously update the handler on a running pool (reconnect reusing the same transport).
    if (inbound_pool_) {
        std::lock_guard<std::mutex> lock(inbound_pool_->mu);
        inbound_pool_->handler = inbound_handler_;
    }
    if (control_pool_) {
        std::lock_guard<std::mutex> lock(control_pool_->mu);
        control_pool_->handler = inbound_handler_;
    }
}

void TCPTransport::StartPoolWorkers(const std::shared_ptr<InboundPool>& pool, int workers) {
    // Workers capture a shared_ptr to the pool (not this): after Close/destructor set stopping,
    // workers exit themselves; the last reference releases pool state — fixes the
    // "worker for(;;) never exits, destructor destroys the waiting mutex/cv" hang.
    for (int i = 0; i < workers; ++i) {
        auto owned = pool;
        pool->threads.emplace_back([owned] {
            for (;;) {
                std::tuple<uint32_t, uint32_t, std::vector<uint8_t>> task;
                {
                    std::unique_lock<std::mutex> lock(owned->mu);
                    owned->cv.wait(lock, [&owned] { return !owned->queue.empty() || owned->stopping; });
                    if (owned->queue.empty()) {
                        return;  // stopping and no backlog: exit
                    }
                    task = std::move(owned->queue.front());
                    owned->queue.pop();
                }
                auto [mid, rid, tbody] = std::move(task);
                std::vector<uint8_t> resp;
                try {
                    if (owned->handler) {
                        resp = owned->handler(mid, rid, tbody);
                    }
                } catch (const std::exception& e) {
                    std::cerr << "[ERROR] inbound handler: " << e.what() << '\n';
                    resp.clear();
                }
                // AUD-013: the 5-arg version holds the connection-level write lock for write-all — without
                // it, multi-worker concurrent response writes interleave the byte stream and break frame boundaries.
                WriteResponseOnSocket(owned->sock, protocol::GetResponseMsgID(mid), rid, resp,
                                      owned->write_mu);
                owned->queued.fetch_sub(1);
            }
        });
    }
}

void TCPTransport::EnqueueOnPool(const std::shared_ptr<InboundPool>& pool, uint32_t msg_id,
                                 uint32_t req_id, std::vector<uint8_t>&& body) {
    pool->queued.fetch_add(1);
    {
        std::lock_guard<std::mutex> lock(pool->mu);
        pool->queue.emplace(msg_id, req_id, std::move(body));
    }
    pool->cv.notify_one();
}

void TCPTransport::DispatchInbound(uint32_t msg_id, uint32_t req_id, std::vector<uint8_t> body) {
    if (!inbound_handler_) {
        return;
    }
    // Dual lanes (CR-FIX-08): control messages (heartbeat/register/drain) go through a
    // dedicated single-worker lane that never fails fast — the business queue hitting
    // capacity (fast-fail) must not starve control frames; otherwise the Agent misjudges
    // the session as dead, and overload escalates into a connection avalanche. Same rule
    // as Go/JS/Java/Python (protocol::IsControlRequest is the same list).
    if (protocol::IsControlRequest(msg_id)) {
        if (!control_pool_) {
            control_pool_ = std::make_shared<InboundPool>();
            control_pool_->handler = inbound_handler_;
            control_pool_->sock = socket_;
            // AUD-013: response writes and Call share the connection-level write lock (same socket).
            control_pool_->write_mu = write_mu_;
            StartPoolWorkers(control_pool_, 1);
        }
        EnqueueOnPool(control_pool_, msg_id, req_id, std::move(body));
        return;
    }
    // Business lane: lazily start a fixed-size worker pool (default = hardware concurrency).
    if (!inbound_pool_) {
        inbound_pool_ = std::make_shared<InboundPool>();
        inbound_pool_->handler = inbound_handler_;
        inbound_pool_->sock = socket_;
        inbound_pool_->write_mu = write_mu_;  // AUD-013: same connection-level write lock
        StartPoolWorkers(inbound_pool_, InboundWorkerCount());
    }
    const int workers = InboundWorkerCount();
    if (inbound_pool_->queued.load() >= workers * 4) {
        // Queue full: immediately reply with an empty response; the Agent-side failover takes over.
        {
            std::ostringstream oss;
            oss << "inbound queue full, fast-failing req_id=" << req_id;
            Logger::GetInstance().Warn("TCPTransport", oss.str());
        }
        // AUD-013: the same connection-level write lock the worker response writes use.
        WriteResponseOnSocket(socket_, protocol::GetResponseMsgID(msg_id), req_id, {}, write_mu_);
        return;
    }
    EnqueueOnPool(inbound_pool_, msg_id, req_id, std::move(body));
}

// WriteResponseOnSocket best-effort writes one frame to the given fd (only returns EBADF
// when the fd is already closed, which does not affect the caller). Static function:
// workers hold a copy of pool->sock, safe after destruction.
// AUD-013: the 4-arg version is kept for compatibility (no connection lock, single-writer/
// test paths only); real response writes always go through the 5-arg version
// (connection-level write lock + write-all).
void TCPTransport::WriteResponseOnSocket(socket_t sock, uint32_t resp_msg_id, uint32_t req_id,
                                         const std::vector<uint8_t>& body) {
    WriteResponseOnSocket(sock, resp_msg_id, req_id, body, nullptr);
}

void TCPTransport::WriteResponseOnSocket(socket_t sock, uint32_t resp_msg_id, uint32_t req_id,
                                         const std::vector<uint8_t>& body,
                                         const std::shared_ptr<std::mutex>& write_mu) {
    if (sock == INVALID_SOCKET_VALUE) {
        return;
    }
    try {
        auto frame = protocol::NewMessage(resp_msg_id, req_id, body);
        std::vector<uint8_t> wrapped(4 + frame.size());
        wrapped[0] = static_cast<uint8_t>((frame.size() >> 24) & 0xFF);
        wrapped[1] = static_cast<uint8_t>((frame.size() >> 16) & 0xFF);
        wrapped[2] = static_cast<uint8_t>((frame.size() >> 8) & 0xFF);
        wrapped[3] = static_cast<uint8_t>(frame.size() & 0xFF);
        std::memcpy(wrapped.data() + 4, frame.data(), frame.size());
        // AUD-013: write-all loops until the whole frame is written — C-014 only makes failures
        // visible; a legitimate short write from send (blocking socket interrupted by a signal /
        // non-blocking send buffer too small) returns a partial byte count, and the old
        // implementation returned silently, misaligning the peer's frame parsing. When
        // write_mu is non-null, the whole frame is written under the connection-level lock.
        // WriteAll already logs failures (best-effort semantics retained: no throw, the peer
        // closes out via incomplete frame / timeout).
        WriteAll(sock, reinterpret_cast<const char*>(wrapped.data()), wrapped.size(),
                 write_mu, "response frame");
    } catch (const std::exception& e) {
        std::cerr << "[WARN] TCPTransport: write response frame exception req_id=" << req_id
                  << " what=" << e.what() << '\n';
    } catch (...) {
        std::cerr << "[WARN] TCPTransport: write response frame unknown exception req_id=" << req_id << '\n';
    }
}

} // namespace sdk
} // namespace croupier
