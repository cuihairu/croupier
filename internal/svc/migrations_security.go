package svc

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/pressly/goose/v3"
)

// adminLoginSecurityMigration adds the admins login-security columns to existing databases (0017):
// failed_attempts/locked_until (T1 login-failure lockout) and token_version
// (T2 token revocation) are added in one pass, avoiding two migrations touching the same table. New databases
// get them via the baseline AutoMigrate; idempotent: skipped when the column already exists. admins is a meta-DB table;
// when replayed to game DBs where the table does not exist, it is skipped outright (same reasoning as 0015).
func adminLoginSecurityMigration() *goose.Migration {
	return goose.NewGoMigration(17,
		&goose.GoFunc{RunDB: func(ctx context.Context, sqlDB *sql.DB) error {
			db, err := wrapGorm(sqlDB)
			if err != nil {
				return err
			}
			migrator := db.Migrator()
			if !migrator.HasTable(&model.Admin{}) {
				return nil
			}
			for _, col := range []string{"FailedAttempts", "LockedUntil", "TokenVersion"} {
				if migrator.HasColumn(&model.Admin{}, col) {
					continue
				}
				if err := migrator.AddColumn(&model.Admin{}, col); err != nil {
					return fmt.Errorf("migrate: 0017 add admins.%s: %w", col, err)
				}
			}
			return nil
		}},
		nil,
	)
}

// adminMfaMigration adds the admins.otp_enabled column to existing databases (0018); new databases
// get it via the baseline AutoMigrate; idempotent; skipped outright when a game DB has no admins table.
func adminMfaMigration() *goose.Migration {
	return goose.NewGoMigration(18,
		&goose.GoFunc{RunDB: func(ctx context.Context, sqlDB *sql.DB) error {
			db, err := wrapGorm(sqlDB)
			if err != nil {
				return err
			}
			migrator := db.Migrator()
			if !migrator.HasTable(&model.Admin{}) {
				return nil
			}
			if migrator.HasColumn(&model.Admin{}, "OTPEnabled") {
				return nil
			}
			if err := migrator.AddColumn(&model.Admin{}, "OTPEnabled"); err != nil {
				return fmt.Errorf("migrate: 0018 add admins.otp_enabled: %w", err)
			}
			return nil
		}},
		nil,
	)
}

// roleAdminSoftDeleteCleanupMigration is 0026: after the roles/admins delete paths switched to hard deletes
// (Unscoped), physically purge the legacy soft-deleted rows missed by the 0024 family. roles.name and
// admins.username are physical unique indexes; soft-deleted rows occupying index slots make recreating the same name fail
// outright with a duplicate-key 500 (proven by the T-M9 menu E2E: recreating a role after deletion reported UNIQUE
// constraint failed: roles.name). Pure DELETE, no table structure changes, idempotent; skipped on missing tables/columns.
// Dangling admin_roles associations pointing at purged rows are removed too (they existed since the soft-delete era; this migration closes them out).
func roleAdminSoftDeleteCleanupMigration() *goose.Migration {
	return goose.NewGoMigration(26,
		&goose.GoFunc{RunDB: migrateRoleAdminSoftDelete},
		nil,
	)
}

// migrateRoleAdminSoftDelete is the body of migration 0026 (extracted for direct testing).
func migrateRoleAdminSoftDelete(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	targets := []struct {
		table string
		model interface{}
	}{
		{"roles", &model.Role{}},
		{"admins", &model.Admin{}},
	}
	for _, target := range targets {
		if !db.Migrator().HasTable(target.model) {
			continue
		}
		if !db.Migrator().HasColumn(target.model, "DeletedAt") {
			continue
		}
		if err := db.Exec(fmt.Sprintf("DELETE FROM %s WHERE deleted_at IS NOT NULL", target.table)).Error; err != nil {
			return fmt.Errorf("migrate: 0026 purge soft-deleted rows from %s: %w", target.table, err)
		}
	}
	if db.Migrator().HasTable(&model.AdminRole{}) {
		if err := db.Exec(`DELETE FROM admin_roles WHERE role_id NOT IN (SELECT id FROM roles)`).Error; err != nil {
			return fmt.Errorf("migrate: 0026 purge dangling admin_roles: %w", err)
		}
	}
	return nil
}

// adminOtpRecoveryCodesMigration is 0032: creates the admin_otp_recovery_codes table.
//
// New table, no legacy-data constraints; idempotent (skipped when the table already exists). Same pattern as 0028/0030: no whole-
// model AutoMigrate — on existing databases it would panic against drifted legacy constraint names (0023 lesson).
func adminOtpRecoveryCodesMigration() *goose.Migration {
	return goose.NewGoMigration(32,
		&goose.GoFunc{RunDB: func(ctx context.Context, sqlDB *sql.DB) error {
			db, err := wrapGorm(sqlDB)
			if err != nil {
				return err
			}
			migrator := db.Migrator()
			if migrator.HasTable(&model.AdminOTPRecoveryCode{}) {
				return nil
			}
			if err := migrator.CreateTable(&model.AdminOTPRecoveryCode{}); err != nil {
				return fmt.Errorf("migrate: 0032 create admin_otp_recovery_codes: %w", err)
			}
			return nil
		}},
		nil,
	)
}

// adminPasswordPolicyMigration adds the admins password-policy columns to existing databases (0033):
// must_change_password (password must be changed after login) + password_expires_at (password
// expiry deadline, NULL = never expires). New databases get them via the baseline AutoMigrate; per-column
// HasColumn+AddColumn is idempotent (same pattern as the 0017/0018 column additions); skipped outright when a game DB
// has no admins table.
func adminPasswordPolicyMigration() *goose.Migration {
	return goose.NewGoMigration(33,
		&goose.GoFunc{RunDB: func(ctx context.Context, sqlDB *sql.DB) error {
			db, err := wrapGorm(sqlDB)
			if err != nil {
				return err
			}
			migrator := db.Migrator()
			if !migrator.HasTable(&model.Admin{}) {
				return nil
			}
			for _, col := range []string{"MustChangePassword", "PasswordExpiresAt"} {
				if migrator.HasColumn(&model.Admin{}, col) {
					continue
				}
				if err := migrator.AddColumn(&model.Admin{}, col); err != nil {
					return fmt.Errorf("migrate: 0033 add admins.%s: %w", col, err)
				}
			}
			return nil
		}},
		nil,
	)
}

// emailVerificationMigration is 0037: creates the email_verifications table (registration email
// verification tokens, #51c second batch) + adds email_verified to admins column by column. The new table has no legacy data
// (HasTable then CreateTable, same pattern as 0032/0035/0036); changes to existing tables go through
// HasColumn+AddColumn column by column (same pattern as the 0033 password-policy columns; no whole-model
// AutoMigrate — legacy constraint-name drift panics, 0023 lesson).
func emailVerificationMigration() *goose.Migration {
	return goose.NewGoMigration(37,
		&goose.GoFunc{RunDB: migrateEmailVerification},
		nil,
	)
}

// migrateEmailVerification is the body of migration 0037 (extracted for direct testing).
func migrateEmailVerification(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	migrator := db.Migrator()
	if !migrator.HasTable(&model.EmailVerification{}) {
		if err := migrator.CreateTable(&model.EmailVerification{}); err != nil {
			return fmt.Errorf("migrate: 0037 create email_verifications: %w", err)
		}
	}
	if !migrator.HasTable(&model.Admin{}) {
		return nil // game DB has no admins table: skipped on missing table, fanout does not error
	}
	if migrator.HasColumn(&model.Admin{}, "EmailVerified") {
		return nil
	}
	if err := migrator.AddColumn(&model.Admin{}, "EmailVerified"); err != nil {
		return fmt.Errorf("migrate: 0037 add admins.email_verified: %w", err)
	}
	return nil
}
