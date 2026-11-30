// Coverage targets: the VerifyChecksum read-side verification primitive —
// re-reads the object through a real file object store, recomputes sha256, and
// compares against the recorded checksum; covers the mismatch / missing-field /
// read-failure branches.
package backupexec

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/objstore"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newVerifyFileStore(t *testing.T) objstore.Store {
	t.Helper()
	st, err := objstore.OpenFile(context.Background(), objstore.Config{BaseDir: t.TempDir()})
	require.NoError(t, err)
	return st
}

func checksumOf(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// TestVerifyChecksum_Matched re-reads the object → recomputed sha256 matches the recorded checksum.
func TestVerifyChecksum_Matched(t *testing.T) {
	ctx := context.Background()
	st := newVerifyFileStore(t)
	payload := []byte("SELECT 1;\n-- verify matched\n")
	key := "backups/verify-demo.sql"

	require.NoError(t, st.Put(ctx, key, strings.NewReader(string(payload)), int64(len(payload)), "application/sql"))

	matched, err := VerifyChecksum(ctx, st, &model.Backup{
		BackupID: "verify-1",
		Location: key,
		Checksum: checksumOf(payload),
	})
	require.NoError(t, err)
	assert.True(t, matched)
}

// TestVerifyChecksum_Mismatch recomputed value after re-read ≠ recorded checksum → (false, nil).
func TestVerifyChecksum_Mismatch(t *testing.T) {
	ctx := context.Background()
	st := newVerifyFileStore(t)
	payload := []byte("SELECT 1;\n-- verify mismatch\n")
	key := "backups/verify-demo.sql"

	require.NoError(t, st.Put(ctx, key, strings.NewReader(string(payload)), int64(len(payload)), "application/sql"))

	matched, err := VerifyChecksum(ctx, st, &model.Backup{
		BackupID: "verify-2",
		Location: key,
		Checksum: "deadbeef", // does not match the real value
	})
	require.NoError(t, err)
	assert.False(t, matched)
}

// TestVerifyChecksum_FieldErrors missing Location / missing Checksum / missing store → error.
func TestVerifyChecksum_FieldErrors(t *testing.T) {
	ctx := context.Background()
	st := newVerifyFileStore(t)

	_, err := VerifyChecksum(ctx, nil, &model.Backup{BackupID: "v", Location: "k", Checksum: "c"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "object store required")

	_, err = VerifyChecksum(ctx, st, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "backup record required")

	_, err = VerifyChecksum(ctx, st, &model.Backup{BackupID: "v", Checksum: "c"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no stored object location")

	_, err = VerifyChecksum(ctx, st, &model.Backup{BackupID: "v", Location: "k"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no recorded checksum")
}

// TestVerifyChecksum_ReadError object store read failure → error (wrapped).
func TestVerifyChecksum_ReadError(t *testing.T) {
	ctx := context.Background()
	f := newFakeObjStore(nil)
	f.getErr = assert.AnError

	_, err := VerifyChecksum(ctx, f, &model.Backup{
		BackupID: "verify-3",
		Location: "backups/x.sql",
		Checksum: "abc",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "read backup object")
}

// TestVerifyChecksum_MissingObject object does not exist (file driver not-exist) → error.
func TestVerifyChecksum_MissingObject(t *testing.T) {
	ctx := context.Background()
	st := newVerifyFileStore(t)

	_, err := VerifyChecksum(ctx, st, &model.Backup{
		BackupID: "verify-4",
		Location: "backups/missing.sql",
		Checksum: "abc",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "read backup object")
}
