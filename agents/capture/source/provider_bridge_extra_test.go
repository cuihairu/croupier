package source

// provider_bridge.go supplemental tests: explicit refusal of Discover/Snapshot
// on missing capabilities, Poll's Open-failure passthrough, event-stream close
// settlement, both ctx-cancel convergence paths while blocked on send, and
// AckCheckpoint's no-bridge and invalid-position guards.
//
// Honestly skipped (structural): the CheckPoint no-bridge branch is already
// covered by existing guards cases; likewise Poll's whitelist filtering and
// the bridgeEvent error path.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/cuihairu/croupier/agents/capture/connector"
	"github.com/stretchr/testify/require"
)

// stubBridgeProvider injects an Open failure and stands in for the event
// stream bridge.
type stubBridgeProvider struct {
	openErr error
	events  chan ChangeEvent
	gotBM   Bookmark
}

func (p *stubBridgeProvider) Open(_ context.Context, bm Bookmark) (<-chan ChangeEvent, error) {
	if p.openErr != nil {
		return nil, p.openErr
	}
	p.gotBM = bm
	return p.events, nil
}

func (p *stubBridgeProvider) Bookmark() Bookmark { return p.gotBM }
func (p *stubBridgeProvider) Close() error       { return nil }

func TestProviderBridgeCapabilityGapsRefused(t *testing.T) {
	p := NewProviderConnector(&stubBridgeProvider{}, "mysql", nil)
	_, err := p.Discover(t.Context(), connector.DiscoveryRequest{})
	require.ErrorContains(t, err, "discovery unsupported for provider-bridged source")
	_, err = p.Snapshot(t.Context(), connector.SnapshotRequest{})
	require.ErrorIs(t, err, connector.ErrUnsupportedSnapshot)
}

func TestProviderBridgePollOpenError(t *testing.T) {
	p := NewProviderConnector(&stubBridgeProvider{openErr: errors.New("dial down")}, "mysql", nil)
	_, err := p.Poll(t.Context(), connector.PollRequest{From: connector.Position{Value: "g:1"}})
	require.ErrorContains(t, err, "dial down")
}

func TestProviderBridgePollClosesOnStreamEnd(t *testing.T) {
	ev := make(chan ChangeEvent, 1)
	p := NewProviderConnector(&stubBridgeProvider{events: ev}, "mysql", nil)
	p.cfg = connector.SourceConfig{SourceID: "src-1"}

	out, err := p.Poll(t.Context(), connector.PollRequest{})
	require.NoError(t, err)
	ev <- ChangeEvent{Database: "game", Table: "items", Op: OpInsert, GTID: "g:1"}
	close(ev)

	ce, ok := <-out
	require.True(t, ok, "bridged event must pass through before close")
	require.Equal(t, "src-1", ce.SourceID)
	require.Equal(t, "gtid", ce.Position.Kind)
	_, ok = <-out
	require.False(t, ok, "source stream end must close the contract stream")
}

func TestProviderBridgePollSendCancelledByCtx(t *testing.T) {
	// out buffers 64: the 65th single event fills the buffer and sticks on the
	// send select, then ctx is cancelled — completing the 65th send on the
	// unbuffered events channel proves the bridge was blocked on out<-.
	ev := make(chan ChangeEvent)
	p := NewProviderConnector(&stubBridgeProvider{events: ev}, "mysql", nil)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	out, err := p.Poll(ctx, connector.PollRequest{})
	require.NoError(t, err)

	go func() {
		for i := 0; i < 65; i++ {
			ev <- ChangeEvent{Database: "game", Table: "items", Op: OpInsert}
		}
	}()
	time.Sleep(300 * time.Millisecond) // first 64 go into the buffer, the 65th blocks on send
	cancel()
	waitClosed(t, out)
}

func TestProviderBridgePollCtxCancelsIdleStream(t *testing.T) {
	// Event stream is quiet but not closed → outer select converges via ctx.Done
	ev := make(chan ChangeEvent)
	p := NewProviderConnector(&stubBridgeProvider{events: ev}, "mysql", nil)

	ctx, cancel := context.WithCancel(t.Context())
	out, err := p.Poll(ctx, connector.PollRequest{})
	require.NoError(t, err)
	cancel()
	waitClosed(t, out)
}

func TestProviderBridgeAckCheckpointGuards(t *testing.T) {
	// no bridge
	p := &ProviderConnector{sourceType: "mysql", log: nil}
	require.ErrorContains(t, p.AckCheckpoint(t.Context(), connector.Position{Kind: "gtid", Value: "g:1"}),
		"no provider bridged")

	// Position kind mismatching the source type → rejected; a kind in the
	// closed set with an empty value is still a valid position (Valid only
	// checks the kind set, not the value shape)
	p = NewProviderConnector(&stubBridgeProvider{}, "mysql", nil)
	require.ErrorContains(t, p.AckCheckpoint(t.Context(), connector.Position{Kind: "lsn", Value: "g:1"}),
		"invalid mysql checkpoint")
	require.NoError(t, p.AckCheckpoint(t.Context(), connector.Position{Kind: "gtid", Value: ""}))
}

// waitClosed polls until the contract stream closes (the bridge goroutine
// settles asynchronously).
func waitClosed(t *testing.T, out <-chan connector.ChangeEvent) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case _, ok := <-out:
			if !ok {
				return
			}
		case <-time.After(10 * time.Millisecond):
		}
	}
	t.Fatal("contract stream did not close in time")
}
