package session

// sshtarget.go extra tests: the closed set of NewSSHChannelTarget assembly
// guards (missing user / missing credentials / bad key / empty password
// file / missing host key policy / bad known_hosts), plus ID/Stderr/Wait
// teardown of a real SSH session and the invalid-window and
// disconnected-session branches of Resize.

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNewSSHChannelTarget_Guards(t *testing.T) {
	_, err := NewSSHChannelTarget(SSHConfig{User: "  "})
	require.ErrorContains(t, err, "user is required")

	// No credentials at all.
	_, err = NewSSHChannelTarget(SSHConfig{User: "ops"})
	require.ErrorContains(t, err, "requires private key or password")

	// Missing private key file / non-PEM content.
	_, err = NewSSHChannelTarget(SSHConfig{
		User: "ops", PrivateKeyFile: filepath.Join(t.TempDir(), "missing.pem")})
	require.ErrorContains(t, err, "read ssh private key")
	_, err = NewSSHChannelTarget(SSHConfig{
		User: "ops", PrivateKeyFile: writeTestFile(t, "bad.pem", []byte("not a key"))})
	require.ErrorContains(t, err, "parse ssh private key")

	// Missing password file / empty file.
	_, err = NewSSHChannelTarget(SSHConfig{
		User: "ops", PasswordFile: filepath.Join(t.TempDir(), "missing.txt")})
	require.ErrorContains(t, err, "read ssh password file")
	_, err = NewSSHChannelTarget(SSHConfig{
		User: "ops", PasswordFile: writeTestFile(t, "empty.txt", []byte(""))})
	require.ErrorContains(t, err, "password file is empty")

	// Credentials present but host key policy missing; known_hosts file unreadable.
	_, err = NewSSHChannelTarget(SSHConfig{
		User: "ops", PasswordFile: writeTestFile(t, "p.txt", []byte("pw\n"))})
	require.ErrorContains(t, err, "host key policy required")
	_, err = NewSSHChannelTarget(SSHConfig{
		User: "ops", PasswordFile: writeTestFile(t, "p2.txt", []byte("pw\n")),
		KnownHostsFile: filepath.Join(t.TempDir(), "no-known-hosts")})
	require.ErrorContains(t, err, "load known_hosts")
}

func TestSSHTerminalLifecycleStderrAndWait(t *testing.T) {
	srv := newEchoSSHServer(t, "ops", "secret")
	tgt := newTestTarget(t, "ops", "secret")
	require.Equal(t, "ssh", tgt.Name())

	host, port := srv.HostPort()
	sess, err := tgt.Open(context.Background(), SessionRequest{
		SessionID: "sess-x", Protocol: ProtocolSSH, Host: host, Port: port,
	})
	require.NoError(t, err)
	term, ok := sess.(Terminal)
	require.True(t, ok)
	require.Equal(t, "sess-x", sess.ID())
	require.NotNil(t, term.Stderr())

	// Invalid window size is gated locally.
	require.Error(t, term.Resize(0, 0))

	// Resize after close: the remote channel is gone → error.
	require.NoError(t, sess.Close())
	require.Error(t, term.Resize(120, 40))

	// Wait teardown (idempotent once): a closed session returns immediately.
	exit, err := term.Wait()
	_ = exit
	require.Error(t, err, "closed remote session must surface a wait error")
	_, err = term.Wait()
	require.Error(t, err, "second wait must reuse cached result")
}
