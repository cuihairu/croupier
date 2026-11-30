package devcert

// devcert.go coverage tests (interconnect surface): EnsureInterconnectCert's
// file-exists short-circuit arm, all loadCA error arms (CA cert missing /
// private key missing / non-PEM / cert DER corrupt / key DER invalid) and their
// propagation through the interconnect entry, the randomSerial entropy failure
// arm, the rsa.GenerateKey entropy failure arm (GODEBUG=cryptocustomrand=1 +
// counted entropy source), the CreateCertificate error arm caused by a CA cert
// / signing key mismatch, and the crt write-failure arm.
//
// No honest skips: the GenerateKey and CreateCertificate error arms reuse this
// package's existing GODEBUG entropy injection and CA mismatch injection
// (coverage_entropy_test.go / coverage_v9_test.go precedent).

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestEnsureInterconnectCertReuse(t *testing.T) {
	caDir := t.TempDir()
	caCrt, caKey, err := EnsureDevCA(caDir)
	require.NoError(t, err)

	dir := t.TempDir()
	c1, k1, err := EnsureInterconnectCert(dir, caCrt, caKey, "inst-1",
		[]string{"127.0.0.1", "node-1.local"})
	require.NoError(t, err)

	// Second call: file exists -> short-circuit return same path
	c2, k2, err := EnsureInterconnectCert(dir, caCrt, caKey, "inst-1", []string{"127.0.0.1"})
	require.NoError(t, err)
	require.Equal(t, c1, c2)
	require.Equal(t, k1, k2)
}

func TestEnsureInterconnectCertLoadCAErrors(t *testing.T) {
	caDir := t.TempDir()
	caCrt, caKey, err := EnsureDevCA(caDir)
	require.NoError(t, err)

	// CA cert missing / CA private key missing
	_, _, err = EnsureInterconnectCert(t.TempDir(), filepath.Join(caDir, "nope.crt"), caKey, "i", nil)
	require.Error(t, err)
	_, _, err = EnsureInterconnectCert(t.TempDir(), caCrt, filepath.Join(caDir, "nope.key"), "i", nil)
	require.Error(t, err)

	// non-PEM (same check on cert and key sides)
	badPem := filepath.Join(t.TempDir(), "ca.pem")
	require.NoError(t, os.WriteFile(badPem, []byte("not pem"), 0o600))
	_, _, err = EnsureInterconnectCert(t.TempDir(), badPem, badPem, "i", nil)
	require.ErrorContains(t, err, "invalid CA pem files")

	// PEM valid but DER corrupt (cert side / key side)
	tmp := t.TempDir()
	badCrt := filepath.Join(tmp, "bad.crt")
	badKey := filepath.Join(tmp, "bad.key")
	writeBadDERPEMV9(t, badCrt, "CERTIFICATE")
	writeBadDERPEMV9(t, badKey, "RSA PRIVATE KEY")
	_, _, err = EnsureInterconnectCert(t.TempDir(), badCrt, caKey, "i", nil)
	require.Error(t, err)
	_, _, err = EnsureInterconnectCert(t.TempDir(), caCrt, badKey, "i", nil)
	require.Error(t, err)
}

func TestEnsureInterconnectCertSerialEntropyFailure(t *testing.T) {
	caDir := t.TempDir()
	caCrt, caKey, err := EnsureDevCA(caDir)
	require.NoError(t, err)

	// No GODEBUG: GenerateKey succeeds with system entropy, but randomSerial
	// directly reads the failing reader -> the serial-number arm errors first
	swapRandReader(t, failingRandReader{})
	_, _, err = EnsureInterconnectCert(t.TempDir(), caCrt, caKey, "i", nil)
	require.Error(t, err, "randomSerial must fail when entropy reader fails")
}

// limitedRandReader: the first remain reads return all-zero data, afterwards
// it fails: zero data lets randomSerial get a valid zero serial number
// ([0, max) always accepts, returned in a single read), while the
// GODEBUG-passed rsa.GenerateKey gets all-zero prime candidates and keeps
// reading, exhausting and then erroring.
type limitedRandReader struct{ remain int }

func (r *limitedRandReader) Read(p []byte) (int, error) {
	if r.remain <= 0 {
		return 0, errors.New("entropy unavailable")
	}
	r.remain--
	for i := range p {
		p[i] = 0
	}
	return len(p), nil
}

func TestEnsureInterconnectCertKeygenEntropyFailure(t *testing.T) {
	caDir := t.TempDir()
	caCrt, caKey, err := EnsureDevCA(caDir)
	require.NoError(t, err)

	t.Setenv("GODEBUG", "cryptocustomrand=1")
	swapRandReader(t, &limitedRandReader{remain: 3})
	_, _, err = EnsureInterconnectCert(t.TempDir(), caCrt, caKey, "i", nil)
	require.Error(t, err, "keygen must fail once the limited entropy reader is exhausted")
}

func TestEnsureInterconnectCertCreateCertificateMismatch(t *testing.T) {
	// ca.crt self-signed by keyA, ca.key is keyB: parsing is valid on both
	// sides but issuance does not match
	caCrt, caKey := writeMismatchedCAV9(t, t.TempDir())
	_, _, err := EnsureInterconnectCert(t.TempDir(), caCrt, caKey, "i", nil)
	require.Error(t, err, "mismatched CA cert/key must fail certificate creation")
}

func TestEnsureInterconnectCertWriteFailure(t *testing.T) {
	caDir := t.TempDir()
	caCrt, caKey, err := EnsureDevCA(caDir)
	require.NoError(t, err)

	// directory slot occupied by a file -> MkdirAll/OpenFile fails (crt write-failure arm)
	occupied := filepath.Join(t.TempDir(), "occupied")
	require.NoError(t, os.WriteFile(occupied, []byte("x"), 0o600))
	_, _, err = EnsureInterconnectCert(occupied, caCrt, caKey, "i", nil)
	require.Error(t, err)
}

func TestEnsureInterconnectCertKeyWriteFailure(t *testing.T) {
	caDir := t.TempDir()
	caCrt, caKey, err := EnsureDevCA(caDir)
	require.NoError(t, err)

	// key path occupied by a directory: crt write succeeds then key write fails
	// (OpenFile on directory -> EISDIR)
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "interconnect.key"), 0o755))
	_, _, err = EnsureInterconnectCert(dir, caCrt, caKey, "i", nil)
	require.Error(t, err)
}
