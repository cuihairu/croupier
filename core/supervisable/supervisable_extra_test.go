package supervisable

// Additional tests for supervisable.go: Main's Option assembly and heartbeat beat branch,
// watchSignals' repeated-signal forced exit and graceful-timeout forced exit (exit captured
// by an injected stub, no real process exit), beatLoop's beat-failure arms (first and periodic
// beats) and the interval<=0 default tier.
//
// No honest skips: exit itself is an injectable seam, so all forced-exit arms are reachable.

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// stubExit replaces the package-level exit with a recording stub (no process exit); returns a channel of recorded codes.
func stubExit(t *testing.T) chan int {
	t.Helper()
	codes := make(chan int, 4)
	orig := exit
	exit = func(code int) { codes <- code }
	t.Cleanup(func() { exit = orig })
	return codes
}

func TestMainAppliesOptionsAndHeartbeat(t *testing.T) {
	hb := filepath.Join(t.TempDir(), "hb")
	ran := make(chan struct{})
	release := make(chan struct{})
	go func() {
		code := Main("test-agent", func(ctx context.Context) error {
			close(ran)
			<-release // stay for two heartbeat periods, then return cleanly
			return nil
		}, WithGracefulTimeout(3*time.Second), WithHeartbeat(hb, 20*time.Millisecond))
		require.Equal(t, 0, code)
	}()

	<-ran
	// The heartbeat beat runs in a separate goroutine; wait for the beat file to land (no scheduling-timing assumptions)
	require.Eventually(t, func() bool {
		info, err := os.Stat(hb)
		return err == nil && time.Since(info.ModTime()) < 2*time.Second
	}, 2*time.Second, 10*time.Millisecond, "heartbeat file must be created while running")
	close(release)
	time.Sleep(30 * time.Millisecond) // let beatLoop exit with ctx before clearing TempDir
}

func TestWatchSignalsRepeatedSignalForcesExit(t *testing.T) {
	codes := stubExit(t)
	sigCh := make(chan os.Signal, 2)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go watchSignals("test-agent", sigCh, cancel, done, time.Second)

	sigCh <- syscall.SIGTERM
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("ctx not cancelled after first signal")
	}
	sigCh <- syscall.SIGTERM // second signal -> forced exit
	select {
	case code := <-codes:
		require.Equal(t, 1, code)
	case <-time.After(time.Second):
		t.Fatal("repeated signal must force exit(1)")
	}
}

func TestWatchSignalsGracefulTimeoutForcesExit(t *testing.T) {
	codes := stubExit(t)
	sigCh := make(chan os.Signal, 2)
	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{}) // run never returns -> goes through graceful timeout
	go watchSignals("test-agent", sigCh, cancel, done, 20*time.Millisecond)

	sigCh <- syscall.SIGTERM
	select {
	case code := <-codes:
		require.Equal(t, 1, code)
	case <-time.After(2 * time.Second):
		t.Fatal("graceful timeout must force exit(1)")
	}
}

func TestBeatLoopFailureArmsAndDefaultInterval(t *testing.T) {
	// The parent path is occupied by a file -> first beat fails (Warn, no panic);
	// interval<=0 uses the default tier (only covers the branch, no 10s wait)
	occupied := filepath.Join(t.TempDir(), "occupied")
	require.NoError(t, os.WriteFile(occupied, []byte("x"), 0o600))
	badPath := filepath.Join(occupied, "hb")

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		beatLoop(ctx, badPath, 0) // interval<=0 -> default 10s tier
	}()
	time.Sleep(30 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("beatLoop must stop on ctx cancel")
	}

	// Short interval -> both the first and periodic beats fail (periodic-beat error arm)
	ctx2, cancel2 := context.WithCancel(context.Background())
	done2 := make(chan struct{})
	go func() {
		defer close(done2)
		beatLoop(ctx2, badPath, 5*time.Millisecond)
	}()
	time.Sleep(30 * time.Millisecond)
	cancel2()
	select {
	case <-done2:
	case <-time.After(time.Second):
		t.Fatal("beatLoop must stop on ctx cancel")
	}
}
