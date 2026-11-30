// Coverage targets (coverage final):
//  1. Service.List: src.List returns an error (path containing ".." rejected by cleanPath)
//     → the error propagates upward (service.go:112).
//  2. Service.Write: writable source ws.Write fails (gorm create callback injects an
//     error for config_versions, version write fails) → the error propagates upward
//     (service.go:168).
package configexplorer

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func TestList_SourceListError_RejectsTraversalDir(t *testing.T) {
	svcCtx := newTestEnvServiceContext(t)
	id := seedBinding(t, svcCtx.DB, "demo", "prod", "croupier-src", model.ConfigSourceTypeCroupier, `{}`)

	s := NewService(svcCtx)
	_, err := s.List(context.Background(), id, "../etc")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid path segment")
}

// explorerCovSchemaCache is the cache reused for statement table-name resolution.
var explorerCovSchemaCache = &sync.Map{}

// explorerCovTable resolves the physical table the current statement operates on
// (explicit Table first, then the schema of Model/Dest).
func explorerCovTable(tx *gorm.DB) string {
	if tx.Statement == nil {
		return ""
	}
	if tx.Statement.Table != "" {
		return tx.Statement.Table
	}
	for _, v := range []interface{}{tx.Statement.Model, tx.Statement.Dest} {
		if v == nil {
			continue
		}
		if s, err := schema.Parse(v, explorerCovSchemaCache, schema.NamingStrategy{}); err == nil {
			return s.Table
		}
	}
	return ""
}

func TestWrite_SourceWriteFails(t *testing.T) {
	svcCtx := newTestEnvServiceContext(t)
	db := svcCtx.DB
	id := seedBinding(t, db, "demo", "prod", "croupier-src", model.ConfigSourceTypeCroupier, `{}`)

	// Emergency edits on a croupier source register a new ConfigVersion: inject an
	// error into creates on config_versions to simulate a version write failure.
	require.NoError(t, db.Callback().Create().Before("gorm:create").
		Register("explorer_cov:write_fail", func(tx *gorm.DB) {
			if explorerCovTable(tx) == "config_versions" {
				_ = tx.AddError(errors.New("injected config version write failure"))
			}
		}))
	t.Cleanup(func() { _ = db.Callback().Create().Remove("explorer_cov:write_fail") })

	s := NewService(svcCtx)
	err := s.Write(context.Background(), &WriteRequest{
		SourceID: id,
		Path:     "gameplay/k.json",
		Content:  `{"v":1}`,
		Reason:   "应急修正",
	}, "tester")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "injected config version write failure")
}
