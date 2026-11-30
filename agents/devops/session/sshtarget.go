package session

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/skeema/knownhosts"
	"golang.org/x/crypto/ssh"
)

// ioPipe is an alias for io.Pipe with two-sided Close semantics (closing the
// read side yields ErrClosedPipe for the write side, closing the write side
// yields EOF for the read side) — tearing down the pump chain on disconnect
// relies on it to converge every pump.
func ioPipe() (r io.ReadCloser, w io.WriteCloser) {
	pr, pw := io.Pipe()
	return pr, pw
}

// onceErr is an idempotent sync.Once that carries a return value, used to
// converge the Wait/Close race.
type onceErr struct {
	once sync.Once
	err  error
}

func (o *onceErr) Do(f func() error) error {
	o.once.Do(func() { o.err = f() })
	return o.err
}

// SSHConfig carries SSH channel credentials and the host key fingerprint
// policy (assembled from config.Devops.SSH).
type SSHConfig struct {
	// User is the SSH login user.
	User string
	// PrivateKeyFile is the path to the private key PEM file (at least one of
	// PrivateKeyFile/PasswordFile is required).
	PrivateKeyFile string
	// PasswordFile is the path to the password file (first line is the
	// password; keeping it in a file avoids putting the password into
	// YAML/logs).
	PasswordFile string
	// KnownHostsFile is the OpenSSH known_hosts trust anchor (choose one of
	// KnownHostsFile/InsecureHostKey).
	KnownHostsFile string
	// InsecureHostKey skips host key validation (a test escape hatch, warned
	// about explicitly at startup).
	InsecureHostKey bool
	// ConnectTimeout bounds the TCP connect + handshake (0 = 10s).
	ConnectTimeout time.Duration
}

// sshChannelName is the channel name (the value used in the channel field of
// audit and archive records).
const sshChannelName = "ssh"

// sshTerm is the pty terminal type.
const sshTerm = "xterm-2560"

// sshTarget is the SSH protocol channel (the real implementation of the
// business-plugin Target slot, replacing the skeleton noop): whitelisting and
// auditing are fronted uniformly by the Broker, so this implementation only
// handles the SSH protocol itself — TCP + handshake (bounded timeout) → host
// key validation → public-key/password auth → pty + shell.
type sshTarget struct {
	cfg      SSHConfig
	signer   ssh.Signer
	password string // empty string = password auth disabled
	hkCB     ssh.HostKeyCallback
}

// NewSSHChannelTarget assembles the SSH channel. Credentials and the
// fingerprint policy are loaded at construction time (fail-fast: an unreadable
// private key, an empty password file, or a missing fingerprint policy fails
// assembly so the session surface never comes up, rather than blowing up only
// at the first Open).
func NewSSHChannelTarget(cfg SSHConfig) (Target, error) {
	if strings.TrimSpace(cfg.User) == "" {
		return nil, errors.New("session: ssh user is required")
	}
	if cfg.ConnectTimeout <= 0 {
		cfg.ConnectTimeout = 10 * time.Second
	}
	t := &sshTarget{cfg: cfg}

	if cfg.PrivateKeyFile != "" {
		pem, err := os.ReadFile(cfg.PrivateKeyFile)
		if err != nil {
			return nil, fmt.Errorf("session: read ssh private key: %w", err)
		}
		signer, err := ssh.ParsePrivateKey(pem)
		if err != nil {
			return nil, fmt.Errorf("session: parse ssh private key: %w", err)
		}
		t.signer = signer
	}
	if cfg.PasswordFile != "" {
		raw, err := os.ReadFile(cfg.PasswordFile)
		if err != nil {
			return nil, fmt.Errorf("session: read ssh password file: %w", err)
		}
		// The first line is the password; an empty file is rejected as a
		// missing credential (a wrong path must not degrade into a
		// passwordless attempt).
		line := strings.SplitN(string(raw), "\n", 2)[0]
		t.password = strings.TrimRight(line, "\r")
		if t.password == "" {
			return nil, errors.New("session: ssh password file is empty")
		}
	}
	if t.signer == nil && t.password == "" {
		return nil, errors.New("session: ssh requires private key or password")
	}

	switch {
	case cfg.InsecureHostKey:
		// Test escape hatch: only entered when explicitly chosen; the
		// production config validation layer requires knownHostsFile.
		t.hkCB = ssh.InsecureIgnoreHostKey()
	case cfg.KnownHostsFile != "":
		cb, err := knownhosts.New(cfg.KnownHostsFile)
		if err != nil {
			return nil, fmt.Errorf("session: load known_hosts: %w", err)
		}
		t.hkCB = ssh.HostKeyCallback(cb)
	default:
		return nil, errors.New("session: ssh host key policy required (knownHostsFile or insecureHostKey)")
	}
	return t, nil
}

// Name is the channel name.
func (t *sshTarget) Name() string { return sshChannelName }

// Open establishes a real SSH pty session.
func (t *sshTarget) Open(ctx context.Context, req SessionRequest) (Session, error) {
	if req.Protocol != ProtocolSSH {
		return nil, fmt.Errorf("session: channel %s does not support protocol %s", sshChannelName, req.Protocol)
	}
	addr := net.JoinHostPort(req.Host, fmt.Sprint(req.Port))
	dialer := &net.Dialer{Timeout: t.cfg.ConnectTimeout}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("session: dial %s: %w", addr, err)
	}
	// The handshake is bounded too: pinned to whichever comes first, ctx or
	// ConnectTimeout (a peer that swallows the handshake must not hang us).
	deadline := time.Now().Add(t.cfg.ConnectTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)

	cfg := &ssh.ClientConfig{
		User:            t.cfg.User,
		Auth:            t.authMethods(),
		HostKeyCallback: t.hkCB,
		Timeout:         t.cfg.ConnectTimeout,
	}
	clientConn, chans, reqs, err := ssh.NewClientConn(conn, addr, cfg)
	_ = conn.SetDeadline(time.Time{})
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("session: ssh handshake %s: %w", addr, err)
	}
	client := ssh.NewClient(clientConn, chans, reqs)

	sess, err := client.NewSession()
	if err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("session: open ssh session: %w", err)
	}

	cols, rows := req.Cols, req.Rows
	if cols <= 0 {
		cols = DefaultCols
	}
	if rows <= 0 {
		rows = DefaultRows
	}
	if err := sess.RequestPty(sshTerm, rows, cols, ssh.TerminalModes{}); err != nil {
		_ = sess.Close()
		_ = client.Close()
		return nil, fmt.Errorf("session: request pty: %w", err)
	}
	// Pipelined three-way data flow: read and write each hold independent
	// pipes, and the Hub pumps consume/produce from a single point.
	stdinR, stdinW := ioPipe()
	stdoutR, stdoutW := ioPipe()
	stderrR, stderrW := ioPipe()
	sess.Stdin = stdinR
	sess.Stdout = stdoutW
	sess.Stderr = stderrW
	if err := sess.Shell(); err != nil {
		_ = sess.Close()
		_ = client.Close()
		return nil, fmt.Errorf("session: start shell: %w", err)
	}

	return &sshTerminal{
		id:      req.SessionID,
		client:  client,
		sess:    sess,
		stdinW:  stdinW,
		stdoutR: stdoutR,
		stderrR: stderrR,
		stdoutW: stdoutW,
		stderrW: stderrW,
		stdinR:  stdinR,
		cols:    cols,
		rows:    rows,
	}, nil
}

// authMethods assembles the auth methods (key first, password as fallback;
// having neither is already rejected at construction time).
func (t *sshTarget) authMethods() []ssh.AuthMethod {
	var methods []ssh.AuthMethod
	if t.signer != nil {
		methods = append(methods, ssh.PublicKeys(t.signer))
	}
	if t.password != "" {
		methods = append(methods, ssh.Password(t.password))
	}
	return methods
}

// sshTerminal is the SSH implementation of Session + Terminal.
type sshTerminal struct {
	id     string
	client *ssh.Client
	sess   *ssh.Session

	stdinW  io.WriteCloser
	stdoutR io.ReadCloser
	stderrR io.ReadCloser
	// Keep references to the write ends: Close tears down the whole chain,
	// and the read ends finish with EOF.
	stdoutW io.WriteCloser
	stderrW io.WriteCloser
	stdinR  io.ReadCloser

	cols, rows int

	closeOnce onceErr
	waitOnce  onceErr
}

func (t *sshTerminal) ID() string { return t.id }

// Stdin returns the write end of terminal input.
func (t *sshTerminal) Stdin() io.Writer { return t.stdinW }

// Stdout returns the read end of terminal output.
func (t *sshTerminal) Stdout() io.Reader { return t.stdoutR }

// Stderr returns the read end of terminal error output.
func (t *sshTerminal) Stderr() io.Reader { return t.stderrR }

// Resize adjusts the remote pty window.
func (t *sshTerminal) Resize(cols, rows int) error {
	if err := ValidateWindow(cols, rows); err != nil {
		return err
	}
	if err := t.sess.WindowChange(rows, cols); err != nil {
		return fmt.Errorf("session: window change: %w", err)
	}
	t.cols, t.rows = cols, rows
	return nil
}

// Wait waits for the remote session to end (after EOF the pipe read ends are
// torn down, so the pumps finish with EOF).
func (t *sshTerminal) Wait() (TerminalExit, error) {
	exit := TerminalExit{ExitCode: -1}
	err := t.waitOnce.Do(func() error {
		werr := t.sess.Wait()
		// Tear down the chain as soon as the session ends: this stays
		// idempotent when Close and Wait race.
		t.closeAll()
		if werr == nil {
			exit.ExitCode = 0
			return nil
		}
		var ee *ssh.ExitError
		if errors.As(werr, &ee) {
			exit.ExitCode = ee.ExitStatus()
			return nil
		}
		return werr
	})
	return exit, err
}

// Close disconnects locally (idempotent): the session + connection + pipes are
// all torn down.
func (t *sshTerminal) Close() error {
	return t.closeOnce.Do(func() error {
		_ = t.sess.Close()
		_ = t.client.Close()
		t.closeAll()
		return nil
	})
}

func (t *sshTerminal) closeAll() {
	_ = t.stdinW.Close()
	_ = t.stdoutW.Close()
	_ = t.stderrW.Close()
	_ = t.stdinR.Close()
	_ = t.stdoutR.Close()
	_ = t.stderrR.Close()
}
