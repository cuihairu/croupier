// Package backupexec implements a real database backup executor.
//
// Supported engines and tools (must be available in the Server container/host):
//   - mysql:    mysqldump
//   - postgres: pg_dump
//   - sqlite:   VACUUM INTO consistent snapshot (AUD-009: committed transactions
//     may still be in <db>-wal under WAL; copying the main file directly loses rows)
//
// Flow: create Backup(pending) → child process dumps to a temp file → sha256
// check → upload to object storage (driven by storage.* config; the file driver
// is a local directory) → update Backup(succeeded, location/size/checksum) →
// audit event. Failures set failed and retain the error message; no pending row
// is ever left dangling.
//
// Security: command arguments are passed directly to exec.Command with no shell
// concatenation; passwords go through environment variables (MYSQL_PWD/PGPASSWORD)
// and never appear on the command line.
package backupexec

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/objstore"
	_ "github.com/glebarez/go-sqlite" // registers database/sql driver "sqlite" (CGO-free; same source as glebarez/sqlite — do not mix with modernc.org/sqlite or registration will double-register)
)

// Executor performs one database backup.
type Executor struct {
	driver  string // mysql | postgres | sqlite
	dsn     string
	backups *model.BackupModel
	store   objstore.Store
	prefix  string // object storage key prefix, e.g. backups/
	// execCommand is injectable (test double). When nil, the real exec.Command is used.
	execCommand func(ctx context.Context, name string, args ...string) ([]byte, error)
	// openFile is injectable (test double). When nil, os.Open is used; it only
	// covers RunBackup's opening of the dump artifact (CreateTemp/Stat inside
	// dump do not go through this hook).
	openFile func(name string) (*os.File, error)
}

// New creates an executor.
func New(driver, dsn string, backups *model.BackupModel, store objstore.Store, prefix string) *Executor {
	return &Executor{driver: driver, dsn: dsn, backups: backups, store: store, prefix: prefix}
}

// SupportedDriver reports whether a real dump can be produced for the given
// database driver (AUD-082). Callers that would otherwise create a pending
// record before inspecting the executor use this to reject up-front with a
// concrete reason instead of leaving a forever-pending row behind.
func SupportedDriver(driver string) bool {
	switch strings.ToLower(strings.TrimSpace(driver)) {
	case "mysql", "postgres", "pg", "sqlite":
		return true
	default:
		return false
	}
}

// VerifyChecksum rereads the backup object (via the objstore.Get read path),
// recomputes sha256, and compares it with the recorded Checksum, reporting
// whether they match. It is the read-side primitive for backup verification
// (OPS-008 verification): a read failure returns an error; a mismatch returns
// (false, nil).
func VerifyChecksum(ctx context.Context, store objstore.Store, backup *model.Backup) (bool, error) {
	if store == nil {
		return false, fmt.Errorf("object store required for verification")
	}
	if backup == nil {
		return false, fmt.Errorf("backup record required for verification")
	}
	if strings.TrimSpace(backup.Location) == "" {
		return false, fmt.Errorf("backup %s has no stored object location", backup.BackupID)
	}
	if strings.TrimSpace(backup.Checksum) == "" {
		return false, fmt.Errorf("backup %s has no recorded checksum", backup.BackupID)
	}
	r, err := store.Get(ctx, backup.Location)
	if err != nil {
		return false, fmt.Errorf("read backup object: %w", err)
	}
	defer r.Close()
	h := sha256.New()
	if _, err := io.Copy(h, r); err != nil {
		return false, fmt.Errorf("hash backup object: %w", err)
	}
	return hex.EncodeToString(h.Sum(nil)) == backup.Checksum, nil
}

// RunBackup runs one backup immediately and persists the result.
func (e *Executor) RunBackup(ctx context.Context, backupID, name, backupType string) error {
	if e == nil || e.backups == nil {
		return fmt.Errorf("backup executor not initialized")
	}
	backup, err := e.backups.FindByBackupID(ctx, backupID)
	if err != nil {
		return err
	}

	dumpPath, size, checksum, derr := e.dump(ctx, backupID)
	if derr != nil {
		// AUD-083: the record write is part of the observable result. If even the
		// failed-status write fails, the row would silently stay pending — return
		// both causes so the caller's event/audit path records the real failure.
		if uerr := e.finish(ctx, backup, "failed", "", 0, "", derr.Error()); uerr != nil {
			return fmt.Errorf("%w (record update also failed: %v)", derr, uerr)
		}
		return derr
	}
	defer func() { _ = os.Remove(dumpPath) }()

	// Upload to object storage.
	key := e.objectKey(backupID, backupType)
	// See the Executor field comments for the openFile injection point. On the
	// normal path dump has just Stat'ed the temp file, so os.Open on that same
	// file has no realistic failure mode; error paths are reachable only via injection.
	open := e.openFile
	if open == nil {
		open = os.Open
	}
	f, err := open(dumpPath)
	if err != nil {
		if uerr := e.finish(ctx, backup, "failed", "", 0, "", err.Error()); uerr != nil {
			return fmt.Errorf("%w (record update also failed: %v)", err, uerr)
		}
		return err
	}
	defer func() { _ = f.Close() }()
	if err := e.store.Put(ctx, key, f, size, "application/octet-stream"); err != nil {
		if uerr := e.finish(ctx, backup, "failed", "", 0, "", err.Error()); uerr != nil {
			return fmt.Errorf("%w (record update also failed: %v)", err, uerr)
		}
		return err
	}

	// AUD-083: a dump+upload that succeeded but whose record update failed must
	// not report success — the row would stay pending with no in-flight runner,
	// and the caller would record a backups_run_succeeded event for a backup the
	// record says never finished. The error surfaces to the caller (the create
	// path records backups_run_failed; the scheduler logs it).
	if ferr := e.finish(ctx, backup, "succeeded", key, size, checksum, ""); ferr != nil {
		return ferr
	}
	slog.Info("backupexec: backup succeeded", "backupID", backupID, "size", size, "key", key)
	return nil
}

// finish writes the terminal status of the run onto the database backup row —
// the single record source of truth (AUD-083). The write error is returned (and
// logged): before AUD-083 it was only logged, so a failed status write left the
// row pending forever while a failed succeeded-write still looked like success
// to the caller.
func (e *Executor) finish(ctx context.Context, b *model.Backup, status, location string, size int64, checksum, errMsg string) error {
	now := time.Now().UTC()
	updates := map[string]interface{}{
		"status":   status,
		"location": location,
		"size":     size,
		"checksum": checksum,
	}
	if errMsg != "" {
		updates["error_message"] = errMsg
	}
	if status == "succeeded" {
		updates["completed_at"] = now
	}
	if err := e.backups.UpdateByBackupID(ctx, b.BackupID, updates); err != nil {
		slog.Warn("backupexec: update backup record failed", "backupID", b.BackupID, "error", err)
		return fmt.Errorf("update backup record %s: %w", b.BackupID, err)
	}
	return nil
}

// dump exports the database to a temp file and returns (path, size, sha256, error).
func (e *Executor) dump(ctx context.Context, backupID string) (string, int64, string, error) {
	tmp, err := os.CreateTemp("", "croupier-backup-"+backupID+"-*.sql")
	if err != nil {
		return "", 0, "", err
	}
	path := tmp.Name()
	// The dump tools open the target themselves. SQLite must first remove
	// the placeholder, which Windows refuses while our handle is open.
	if err := tmp.Close(); err != nil {
		_ = os.Remove(path)
		return "", 0, "", err
	}

	var cmdErr error
	switch strings.ToLower(e.driver) {
	case "mysql":
		cmdErr = e.dumpMySQL(ctx, path)
	case "postgres", "pg":
		cmdErr = e.dumpPostgres(ctx, path)
	case "sqlite":
		cmdErr = e.dumpSQLite(ctx, path)
	default:
		cmdErr = fmt.Errorf("unsupported backup driver %q (supported: mysql/postgres/sqlite)", e.driver)
	}
	if cmdErr != nil {
		_ = os.Remove(path)
		return "", 0, "", fmt.Errorf("dump failed: %w", cmdErr)
	}

	st, err := os.Stat(path)
	if err != nil {
		return "", 0, "", err
	}
	sum, err := fileSHA256(path)
	if err != nil {
		_ = os.Remove(path)
		return "", 0, "", err
	}
	return path, st.Size(), sum, nil
}

func (e *Executor) dumpMySQL(ctx context.Context, out string) error {
	host, port, user, password, database, err := parseMySQLDSN(e.dsn)
	if err != nil {
		return err
	}
	args := []string{
		"--host=" + host, "--port=" + port, "--user=" + user,
		"--single-transaction", "--routines", "--triggers", "--events",
		"--result-file=" + out, database,
	}
	env := os.Environ()
	if password != "" {
		env = append(env, "MYSQL_PWD="+password)
	}
	return e.run(ctx, "mysqldump", env, args...)
}

func (e *Executor) dumpPostgres(ctx context.Context, out string) error {
	host, port, user, password, database, err := parsePostgresDSN(e.dsn)
	if err != nil {
		return err
	}
	f, err := os.Create(out) // #nosec G304 -- output path is a temp file generated inside this function
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	args := []string{
		"--host=" + host, "--port=" + port, "--username=" + user,
		"--format=plain", "--no-owner", "--no-privileges", database,
	}
	env := os.Environ()
	if password != "" {
		env = append(env, "PGPASSWORD="+password)
	}
	run := e.execCommand
	if run == nil {
		run = func(ctx context.Context, name string, a ...string) ([]byte, error) {
			c := exec.CommandContext(ctx, name, a...) // #nosec G204 -- fixed argument list, no shell
			c.Env = env
			c.Stdout = f
			c.Stderr = os.Stderr
			return nil, c.Run()
		}
	}
	_, err = run(ctx, "pg_dump", args...)
	return err
}

func (e *Executor) dumpSQLite(ctx context.Context, out string) error {
	// AUD-009: under WAL mode, committed transactions may still sit in <db>-wal
	// without being checkpointed into the main file; copying the main file directly
	// silently loses rows (audit evidence: 1 row in the source, 0 rows in a "successful"
	// backup). Use SQLite's built-in VACUUM INTO (3.27+) to produce a consistent compact
	// snapshot: it opens a read-only transaction on the source, replays all committed
	// WAL frames, and writes a self-contained single-file copy. It does not block
	// concurrent writers, and the artifact can be opened directly for restore (a
	// checksum cannot replace restore verification).
	//
	// VACUUM INTO requires the target path not to exist: the temp file pre-created
	// by dump() must be removed first. A missing/unreadable source must fail — we
	// must not "back up an empty database" and call it a success.
	src := sqliteFilePath(e.dsn)
	info, err := os.Stat(src)
	if err != nil {
		return fmt.Errorf("source sqlite file: %w", err)
	}
	if info.IsDir() {
		return fmt.Errorf("source sqlite file is a directory: %s", src)
	}
	if err := os.Remove(out); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove temp target for vacuum into: %w", err)
	}
	db, err := sql.Open("sqlite", e.dsn)
	if err != nil {
		return fmt.Errorf("open source sqlite: %w", err)
	}
	defer func() { _ = db.Close() }()
	// VACUUM INTO does not accept bound parameters, so the target path must be an
	// SQL literal (with single quotes escaped).
	if _, err := db.ExecContext(ctx, "VACUUM INTO "+sqliteStringLiteral(out)); err != nil {
		return fmt.Errorf("vacuum into: %w", err)
	}
	return nil
}

// sqliteFilePath extracts the filesystem path from a sqlite DSN. The DSN may be
// a file: URI, sqlite:/// form, or a bare path; query parameters/fragments are
// stripped (fileless forms such as :memory: are returned unchanged, so the
// caller's os.Stat sees no file and the backup fails instead of producing an
// empty database).
func sqliteFilePath(dsn string) string {
	p := strings.TrimSpace(dsn)
	if strings.HasPrefix(p, "sqlite:///") {
		p = strings.TrimPrefix(p, "sqlite:///")
	}
	if strings.HasPrefix(p, "file:") {
		p = strings.TrimPrefix(p, "file:")
	}
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	return p
}

// sqliteStringLiteral converts a string into a SQLite single-quoted literal (" escapes a single quote).
func sqliteStringLiteral(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func (e *Executor) run(ctx context.Context, name string, env []string, args ...string) error {
	run := e.execCommand
	if run == nil {
		run = func(ctx context.Context, name string, a ...string) ([]byte, error) {
			c := exec.CommandContext(ctx, name, a...) // #nosec G204 -- fixed argument list, no shell
			c.Env = env
			c.Stderr = os.Stderr
			return nil, c.Run()
		}
	}
	_, err := run(ctx, name, args...)
	return err
}

func (e *Executor) objectKey(backupID, backupType string) string {
	day := time.Now().UTC().Format("20060102")
	prefix := strings.Trim(e.prefix, "/")
	if prefix == "" {
		prefix = "backups"
	}
	ext := "sql"
	if strings.ToLower(e.driver) == "sqlite" {
		ext = "sqlite"
	}
	return fmt.Sprintf("%s/%s/%s-%s.%s", prefix, day, backupType, backupID, ext)
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path) // #nosec G304 -- temp file generated inside this function
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := f.WriteTo(h); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
