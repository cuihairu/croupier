package transport

import (
	"context"
	"net"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cuihairu/croupier/sdks/go/pkg/croupier/protocol"
)

// startDrainServer starts an absorbing TCP server: raw bytes read are sent to
// ch and nothing is written back. Worker-pool tests only care whether the
// client writes out / blocks, not frame protocol parsing.
func startDrainServer(t *testing.T) (net.Listener, chan []byte) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ch := make(chan []byte, 64)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				buf := make([]byte, 4096)
				for {
					n, err := c.Read(buf)
					if n > 0 {
						b := make([]byte, n)
						copy(b, buf[:n])
						select {
						case ch <- b:
						default:
						}
					}
					if err != nil {
						return
					}
				}
			}(conn)
		}
	}()
	return ln, ch
}

// TestWorkerPoolDefaults checks inbound worker pool default parameters:
// queue capacity = workers×4 (workers = NumCPU with a floor of 2).
func TestWorkerPoolDefaults(t *testing.T) {
	ln, _ := startDrainServer(t)
	defer ln.Close()

	client, err := NewTCPClient(&Config{
		Address:     ln.Addr().String(),
		Insecure:    true,
		DialTimeout: 2 * time.Second,
		InboundHandler: func(ctx context.Context, msgID, reqID uint32, body []byte) ([]byte, error) {
			return body, nil
		},
	})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer client.Close()

	expectWorkers := runtime.NumCPU()
	if expectWorkers < 2 {
		expectWorkers = 2
	}
	if cap(client.inbox) != expectWorkers*4 {
		t.Fatalf("默认队列容量 = %d，期望 workers×4 = %d", cap(client.inbox), expectWorkers*4)
	}
}

// TestWorkerPoolNonBlockingDispatch checks that a slow handler does not block
// the dispatcher (read loop): with a single worker and a blocking handler,
// consecutive dispatches return immediately.
func TestWorkerPoolNonBlockingDispatch(t *testing.T) {
	ln, _ := startDrainServer(t)
	defer ln.Close()

	block := make(chan struct{})
	client, err := NewTCPClient(&Config{
		Address:        ln.Addr().String(),
		Insecure:       true,
		DialTimeout:    2 * time.Second,
		InboundWorkers: 1,
		InboundQLen:    8,
		InboundHandler: func(ctx context.Context, msgID, reqID uint32, body []byte) ([]byte, error) {
			<-block
			return body, nil
		},
	})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer client.Close()
	defer close(block)

	done := make(chan struct{})
	go func() {
		defer close(done)
		client.handleInboundRequest(protocol.MsgInvokeRequest, 1, []byte(`{}`))
	}()
	select {
	case <-done:
		// Expectation: dispatch is non-blocking (the read loop is not wedged by the slow handler)
	case <-time.After(500 * time.Millisecond):
		t.Fatal("投递阻塞：慢 handler 会卡死读循环（回归到同步处理）")
	}
}

// TestWorkerPoolQueueFullBusy checks that a full queue quickly returns a busy
// error frame (no queueing that piles up memory).
func TestWorkerPoolQueueFullBusy(t *testing.T) {
	ln, received := startDrainServer(t)
	defer ln.Close()

	block := make(chan struct{})
	client, err := NewTCPClient(&Config{
		Address:        ln.Addr().String(),
		Insecure:       true,
		DialTimeout:    2 * time.Second,
		InboundWorkers: 1,
		InboundQLen:    1, // 1 in processing + 1 queued
		InboundHandler: func(ctx context.Context, msgID, reqID uint32, body []byte) ([]byte, error) {
			<-block
			return body, nil
		},
	})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer client.Close()
	defer close(block)

	// Occupy the worker + fill the queue
	client.handleInboundRequest(protocol.MsgInvokeRequest, 1, []byte(`{}`))
	client.handleInboundRequest(protocol.MsgInvokeRequest, 2, []byte(`{}`))

	// The 3rd one: should immediately take the busy branch and write out an error frame
	wrote := make(chan struct{})
	go func() {
		defer close(wrote)
		client.handleInboundRequest(protocol.MsgInvokeRequest, 3, []byte(`{}`))
	}()
	select {
	case <-wrote:
		// Expectation: queue full → non-blocking fast return
	case <-time.After(500 * time.Millisecond):
		t.Fatal("队列满时投递阻塞：busy 快速失败路径失效（内存会积压）")
	}

	// The busy error frame is actually written out (the server receives non-empty bytes)
	select {
	case b := <-received:
		if len(b) == 0 {
			t.Fatal("busy 路径写出空帧")
		}
	case <-time.After(1 * time.Second):
		t.Fatal("busy 错误帧未写出（Agent 会等到超时且无诊断）")
	}
}

// TestWorkerPoolHandlerErrorAnswers checks that a failing handler still writes
// out a response frame (errors not swallowed, the Agent does not wait for nothing).
func TestWorkerPoolHandlerErrorAnswers(t *testing.T) {
	ln, received := startDrainServer(t)
	defer ln.Close()

	client, err := NewTCPClient(&Config{
		Address:        ln.Addr().String(),
		Insecure:       true,
		DialTimeout:    2 * time.Second,
		InboundWorkers: 1,
		InboundQLen:    4,
		InboundHandler: func(ctx context.Context, msgID, reqID uint32, body []byte) ([]byte, error) {
			return nil, context.DeadlineExceeded
		},
	})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer client.Close()

	client.handleInboundRequest(protocol.MsgInvokeRequest, 7, []byte(`{}`))
	select {
	case b := <-received:
		if len(b) == 0 {
			t.Fatal("错误响应写出空帧")
		}
	case <-time.After(1 * time.Second):
		t.Fatal("handler 错误未回错误帧（Agent 会阻塞到超时）")
	}
}

// TestInboundWorkersExplicit checks that an explicit queue capacity is adopted
// (the default does not override it).
func TestInboundWorkersExplicit(t *testing.T) {
	ln, _ := startDrainServer(t)
	defer ln.Close()

	client, err := NewTCPClient(&Config{
		Address:        ln.Addr().String(),
		Insecure:       true,
		DialTimeout:    2 * time.Second,
		InboundWorkers: 3,
		InboundQLen:    10,
		InboundHandler: func(ctx context.Context, msgID, reqID uint32, body []byte) ([]byte, error) {
			return body, nil
		},
	})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer client.Close()

	if cap(client.inbox) != 10 {
		t.Fatalf("显式队列容量被忽略：cap=%d 期望 10", cap(client.inbox))
	}
}

// InboundWorkers=1: single-worker serial mode (compatible with single-threaded
// game servers) — the two tasks run in order and no second worker enters
// concurrently while one is processing; queue capacity scales by 1.
func TestWorkerPool_SingleWorkerSerial(t *testing.T) {
	var inside, maxInside, completed int32
	release := make(chan struct{})
	srv, _ := startDrainServer(t)
	cfg := &Config{
		Address:        srv.Addr().String(),
		Insecure:       true,
		InboundWorkers: 1,
		InboundHandler: func(ctx context.Context, msgID uint32, reqID uint32, body []byte) ([]byte, error) {
			cur := atomic.AddInt32(&inside, 1)
			for {
				old := atomic.LoadInt32(&maxInside)
				if cur <= old || atomic.CompareAndSwapInt32(&maxInside, old, cur) {
					break
				}
			}
			<-release
			atomic.AddInt32(&inside, -1)
			atomic.AddInt32(&completed, 1)
			return []byte(`{}`), nil
		},
	}
	client, err := NewTCPClient(cfg)
	if err != nil {
		t.Fatalf("NewTCPClient: %v", err)
	}
	defer client.Close()

	if cap(client.inbox) != 4 { // qlen = workers * 4 = 4
		t.Fatalf("inbox cap = %d, want 4", cap(client.inbox))
	}

	// Dispatch two tasks: the first occupies the only worker, the second can only queue (no concurrent execution)
	client.inbox <- inboundTask{msgID: protocol.MsgInvokeRequest, reqID: 1}
	client.inbox <- inboundTask{msgID: protocol.MsgInvokeRequest, reqID: 2}
	close(release)

	// Wait for both tasks to finish processing (the worker blocks on the channel while idle; cannot Wait)
	deadline := time.Now().Add(2 * time.Second)
	for atomic.LoadInt32(&completed) < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	client.Close()
	if got := atomic.LoadInt32(&maxInside); got != 1 {
		t.Fatalf("max concurrent handlers = %d, want 1 (serial)", got)
	}
	if n := atomic.LoadInt32(&completed); n != 2 {
		t.Fatalf("completed = %d, want 2", n)
	}
}
