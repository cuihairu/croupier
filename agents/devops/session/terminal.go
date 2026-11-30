package session

import (
	"errors"
	"io"
)

// Terminal is an interactive terminal session (SSH channel implementation;
// the minimal contract consumed by the Hub data plane). Relation to Session:
// Session is the connection-establishment artifact (ID/Close lifecycle), and
// Terminal exposes bidirectional data flow and window resizing on top of it.
// guacd channels such as RDP/VNC, when implemented in a later batch, land on
// this same interface — the Hub stays protocol-agnostic.
type Terminal interface {
	Session

	// Stdin is the terminal input write end (keyboard data; writes block
	// with natural SSH flow-control backpressure).
	Stdin() io.Writer
	// Stdout is the terminal output read end (includes echo; EOF = the remote
	// session ended).
	Stdout() io.Reader
	// Stderr is the terminal error output read end (EOF = the remote session
	// ended).
	Stderr() io.Reader
	// Resize adjusts the remote pty window (valid cols/rows range: see
	// ValidateWindow).
	Resize(cols, rows int) error
	// Wait blocks until the remote session ends (EOF/exit/channel error) and
	// returns the exit status. Wait must return after Close (a local close
	// also ends the wait).
	Wait() (TerminalExit, error)
}

// TerminalExit is the remote session exit status (-1 when the exit code is unavailable).
type TerminalExit struct {
	ExitCode int
}

// ErrSessionBusy means the input queue is full (backpressure surface: callers
// back off and retry; keyboard data is never dropped).
var ErrSessionBusy = errors.New("session: input queue full, retry later")

// ValidateWindow checks the valid pty window range (1..1000, guarding against
// 0/negative values and pathologically huge windows).
func ValidateWindow(cols, rows int) error {
	if cols < 1 || cols > 1000 || rows < 1 || rows > 1000 {
		return errors.New("session: window size out of range (1..1000)")
	}
	return nil
}

// DefaultWindow is the initial pty window (the default when the request
// carries no cols/rows).
const (
	DefaultCols = 80
	DefaultRows = 24
)
