package transport

import (
	"encoding/binary"
	"net"
	"testing"
	"time"

	"github.com/cuihairu/croupier/sdks/go/pkg/croupier/protocol"
)

// When receiveLoop reads a frame-length header exceeding maxFrameBytes it
// must exit immediately and trigger onClose,
// instead of trying to allocate an oversized buffer.
func TestReceiveLoopOversizedFrameClosesConnection(t *testing.T) {
	serverSide, clientSide := net.Pipe()
	defer func() { _ = serverSide.Close() }()

	c := &TCPClient{
		conn:        clientSide,
		config:      &Config{},
		pending:     make(map[uint32]chan responseTuple),
		nextReqID:   1,
		closing:     make(chan struct{}),
		negotiation: protocol.NewNegotiation(),
	}

	closed := make(chan struct{}, 1)
	c.SetOnClose(func(err error) {
		select {
		case closed <- struct{}{}:
		default:
		}
	})

	c.readLoopWg.Add(1)
	go c.receiveLoop()

	// Write a forged oversized frame header (maxFrameBytes + 1).
	header := make([]byte, 4)
	binary.BigEndian.PutUint32(header, maxFrameBytes+1)
	writeDone := make(chan error, 1)
	go func() {
		_, err := serverSide.Write(header)
		writeDone <- err
	}()

	select {
	case err := <-writeDone:
		if err != nil {
			t.Fatalf("write oversized header: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("write oversized header timed out")
	}

	select {
	case <-closed:
		// onClose fired: the read loop exited because of the oversized
		// frame.
	case <-time.After(2 * time.Second):
		t.Fatal("expected onClose to fire after oversized frame")
	}

	c.readLoopWg.Wait()
}
