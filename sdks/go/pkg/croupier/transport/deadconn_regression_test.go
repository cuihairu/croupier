package transport

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

// TestCallFailsFastWhenConnectionDies regression: once the connection dies
// and receiveLoop exits,
// an in-flight Call must receive an error immediately instead of blocking
// until the ctx deadline (a caller using
// context.Background() from a background goroutine would hang forever).
func TestCallFailsFastWhenConnectionDies(t *testing.T) {
	server, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = server.Close() })
	// Close every accepted connection right away (so the test can be run
	// repeatedly with -count)
	go func() {
		for {
			conn, err := server.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()

	client, err := NewTCPClient(&Config{Address: server.Addr().String(), Insecure: true})
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	defer client.Close()

	done := make(chan error, 1)
	go func() {
		_, _, err := client.Call(context.Background(), 0x0101, []byte("req"))
		done <- err
	}()

	// EOF detection is delayed in slow CI environments; the budget is relaxed
	// but still far below the indefinite hang seen before the fix.
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected error after connection death")
		}
		if !errors.Is(err, errConnectionClosed) && err.Error() != "client is closing" {
			t.Fatalf("unexpected error: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("Call blocked after connection died; pending requests must fail fast")
	}
}
