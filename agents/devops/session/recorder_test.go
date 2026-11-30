package session

import (
	"path/filepath"
	"strings"
	"testing"
)

// Close no longer races with leftover goroutines from the session cleanup chain (2026-11-17 CI
// race gate evidence: rec.Close in t.Cleanup setting f=nil raced with EndStats reading f in a
// session being cleaned up, which made TestHubConsumerEvictionOnTimeout randomly red). All access
// to f is now confined to r.mu; this test hammers it concurrently under -race and locks the
// post-close behavior contract.
func TestRecorderConcurrentCloseNoRace(t *testing.T) {
	rec, err := OpenRecorder(filepath.Join(t.TempDir(), "sessions"))
	if err != nil {
		t.Fatalf("open recorder: %v", err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 200; i++ {
			_ = rec.EndStats("s-1", "eof", CastStats{
				File:   filepath.Join("casts", "s-1.cast"),
				Events: i,
				Bytes:  int64(i),
			})
			_ = rec.End("s-1", "eof")
		}
	}()
	for i := 0; i < 10; i++ {
		_ = rec.Close()
	}
	<-done

	// Writes after close uniformly return recorder is closed; Close is idempotent.
	if err := rec.EndStats("s-1", "eof", CastStats{}); err == nil ||
		!strings.Contains(err.Error(), "recorder is closed") {
		t.Fatalf("want recorder is closed, got %v", err)
	}
	if err := rec.End("s-1", "eof"); err == nil ||
		!strings.Contains(err.Error(), "recorder is closed") {
		t.Fatalf("want recorder is closed, got %v", err)
	}
	if err := rec.Close(); err != nil {
		t.Fatalf("idempotent close: %v", err)
	}
}
