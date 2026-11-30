// Coverage target: the expired branch of CheckCertificate (certificates.go:126-128).
//
// History: v9 built a physical timing race — "80 RSA-8192 decoy intermediate
// certificates to slow down chain verification + phase-aligned firing 15ms
// before the second boundary" — to create a window where the certificate was
// still valid at TLS verification time but already expired when the check
// wrote its result. That window drifts with CPU speed and scheduling and
// breaks on different machines (retired after three consecutive failures on
// 2026-09-14). The test now injects fetchCert instead: real TLS verification
// rejects expired certificates up front (bad certificate takes the error
// branch), and the expired branch's semantics are precisely "found the
// certificate already expired after fetching its info", so injecting a
// certificate whose NotAfter lies in the past covers it deterministically
// with zero timing dependency.
package certificates

import (
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"math/big"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeCert builds a certificate carrying only the time fields
// (CheckCertificate consumes only time/subject/algorithm fields).
func fakeCert(notAfter time.Time) *x509.Certificate {
	return &x509.Certificate{
		Subject:      pkix.Name{CommonName: "expired.example.com"},
		Issuer:       pkix.Name{CommonName: "croupier-test-ca"},
		SerialNumber: big.NewInt(1),
		NotBefore:    notAfter.Add(-90 * 24 * time.Hour),
		NotAfter:     notAfter,
	}
}

// CheckCertificate: NotAfter in the past → status=expired (certificates.go:127-129).
func TestStore_CheckCertificate_ExpiredBranch(t *testing.T) {
	db := setupTestDB(t)
	store := NewStore(db)
	require.NoError(t, store.AutoMigrate())

	expiredAt := time.Now().Add(-48 * time.Hour)
	store.fetchCert = func(domain string, port int) (*x509.Certificate, error) {
		assert.Equal(t, "expired.example.com", domain)
		return fakeCert(expiredAt), nil
	}

	cert := &Certificate{
		Domain:    "expired.example.com",
		Port:      443,
		Enabled:   true,
		Status:    "pending",
		AlertDays: 30,
	}
	require.NoError(t, db.Create(cert).Error)

	require.NoError(t, store.CheckCertificate(cert.ID))

	var updated Certificate
	require.NoError(t, db.First(&updated, cert.ID).Error)
	assert.Equal(t, "expired", updated.Status)
	assert.Empty(t, updated.ErrorMsg)
	assert.Equal(t, "expired.example.com", updated.Subject)
	assert.Equal(t, "croupier-test-ca", updated.Issuer)
	assert.WithinDuration(t, expiredAt, updated.ValidTo, time.Second)
	// Exactly 2 days expired → -2 after int truncation.
	assert.Equal(t, -2, updated.DaysLeft)
	assert.False(t, updated.LastChecked.IsZero())
}

// CheckCertificate: fetchCert returns an error → status=error with the error
// message surfaced. (Before v9 this branch was only covered by the DNS
// failure of nonexistent.invalid; it is now covered deterministically at the
// injection point, exercising the same logical path.)
func TestStore_CheckCertificate_FetchErrorBranch(t *testing.T) {
	db := setupTestDB(t)
	store := NewStore(db)
	require.NoError(t, store.AutoMigrate())

	store.fetchCert = func(domain string, port int) (*x509.Certificate, error) {
		return nil, errors.New("boom: injected fetch failure")
	}

	cert := &Certificate{Domain: "down.example.com", Port: 443, Enabled: true, Status: "pending", AlertDays: 30}
	require.NoError(t, db.Create(cert).Error)

	require.NoError(t, store.CheckCertificate(cert.ID))

	var updated Certificate
	require.NoError(t, db.First(&updated, cert.ID).Error)
	assert.Equal(t, "error", updated.Status)
	assert.Contains(t, updated.ErrorMsg, "boom")
	assert.False(t, updated.LastChecked.IsZero())
}
