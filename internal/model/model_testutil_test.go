package model

import (
	"fmt"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"sync/atomic"
	"testing"
	"time"
)

// Split from model_test.go; test bodies moved verbatim.

// modelTestDBSeq hands out a distinct in-memory database name per call. An
// anonymous file::memory:?cache=shared name is shared by one instance for the
// whole process: under -count=3 the previous round is destroyed once all its
// connections close, but a pool still open in another test of this package
// can hit the leftovers of the previous round (admins.username unique
// constraint conflict).
var modelTestDBSeq atomic.Int64

func modelTestDBName() string {
	return fmt.Sprintf("file:model_%d?mode=memory&cache=shared", modelTestDBSeq.Add(1))
}

// setupTestDB creates an in-memory SQLite database for testing

// setupTestDB creates an in-memory SQLite database for testing
func setupTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(modelTestDBName()), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)

	// Migrate all models
	err = db.AutoMigrate(
		&Admin{},
		&AdminRole{},
		&AdminGameScope{},
		&AdminGameEnvScope{},
		&Game{},
		&Role{},
		&RolePermission{},
		&Permission{},
		&Player{},
		&Function{},
		&FunctionDescriptor{},
		&FunctionInstance{},
		&FunctionPermission{},
		&PendingFunction{},
		&Alert{},
		&AlertSilence{},
		&AgentSessionDB{},
		&Message{},
		&Node{},
		&NodeCommand{},
		&Ticket{},
		&TicketComment{},
		&Feedback{},
		&FAQ{},
		&FAQCategory{},
		&Backup{},
		&Certificate{},
		&CertificateAlert{},
		&ConfigVersion{},
		&ProfilePermission{},
		&ProfileGame{},
		&RateLimit{},
		&TermDictionary{},
		&RetentionCohort{},
		&SupportTicket{},
		&SupportComment{},
		&SupportFAQ{},
		&SupportFeedback{},
		&FunctionPolicy{},
		&Descriptor{},
		&GameEnvBinding{},
		&DeployPackage{},
		&Deployment{},
	)
	require.NoError(t, err)

	return db
}

// ===== AdminModel Tests =====

func setupAlertTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(modelTestDBName()), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	err = db.AutoMigrate(&Alert{}, &AlertSilence{})
	require.NoError(t, err)
	return db
}

func setupMessageTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:msg_%d?mode=memory&cache=shared", time.Now().UnixNano())), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		sqlDB, _ := db.DB()
		if sqlDB != nil {
			_ = sqlDB.Close()
		}
	})
	err = db.AutoMigrate(&Message{})
	require.NoError(t, err)
	return db
}

func setupNodeTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(modelTestDBName()), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	err = db.AutoMigrate(&Node{}, &NodeCommand{})
	require.NoError(t, err)
	return db
}

func setupTicketTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(modelTestDBName()), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	err = db.AutoMigrate(&Ticket{}, &TicketComment{})
	require.NoError(t, err)
	return db
}

func setupFeedbackTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(modelTestDBName()), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	err = db.AutoMigrate(&Feedback{})
	require.NoError(t, err)
	return db
}

func setupFAQTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(modelTestDBName()), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	err = db.AutoMigrate(&FAQ{}, &FAQCategory{})
	require.NoError(t, err)
	return db
}

func setupProfileTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(modelTestDBName()), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	err = db.AutoMigrate(&ProfilePermission{}, &ProfileGame{})
	require.NoError(t, err)
	return db
}

func setupRateLimitTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(modelTestDBName()), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	err = db.AutoMigrate(&RateLimit{})
	require.NoError(t, err)
	return db
}

func setupBackupTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(modelTestDBName()), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	err = db.AutoMigrate(&Backup{})
	require.NoError(t, err)
	return db
}

func setupCertificateTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(modelTestDBName()), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	err = db.AutoMigrate(&Certificate{}, &CertificateAlert{})
	require.NoError(t, err)
	return db
}

func setupConfigVersionTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(modelTestDBName()), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	err = db.AutoMigrate(&ConfigVersion{})
	require.NoError(t, err)
	return db
}

func setupTermDictionaryTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(modelTestDBName()), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	err = db.AutoMigrate(&TermDictionary{})
	require.NoError(t, err)
	return db
}

func setupAgentSessionTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(modelTestDBName()), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	err = db.AutoMigrate(&AgentSessionDB{})
	require.NoError(t, err)
	return db
}
