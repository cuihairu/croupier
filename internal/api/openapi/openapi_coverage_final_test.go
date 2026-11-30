// Covers the remaining reachable branches of the openapi package: UpdateSource
// model save failure, ListSources missing scope, DeleteBinding delete failure,
// and auditSourceEvent audit-write failure.
package openapi

import (
	"context"
	"errors"
	"testing"

	"github.com/cuihairu/croupier/internal/audit"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func coverageFinalSpec(t *testing.T) map[string]interface{} {
	t.Helper()
	return map[string]interface{}{
		"openapi": "3.0.3",
		"info": map[string]interface{}{
			"title":   "Coverage API",
			"version": "1.0.0",
		},
		"paths": map[string]interface{}{
			"/players": map[string]interface{}{
				"get": map[string]interface{}{
					"operationId": "player.list",
					"x-resource":  "player",
					"x-operation": "list",
					"responses":   map[string]interface{}{"200": map[string]interface{}{"description": "OK"}},
				},
			},
		},
	}
}

// UpdateSource: model Save fails (error injected via the gorm update callback) → error propagated.
func TestService_UpdateSource_ModelUpdateFails(t *testing.T) {
	t.Parallel()

	service, ctx := setupOpenAPITestServiceWithPermissions(t, "openapi_sources:read", "openapi_sources:write")
	created, err := service.CreateSource(ctx, &OpenAPISourceCreateRequest{Spec: rawSpec(t, coverageFinalSpec(t))})
	require.NoError(t, err)

	require.NoError(t, service.svcCtx.DB.Callback().Update().Before("gorm:update").Register("test/fail_openapi_source_update", func(tx *gorm.DB) {
		if _, ok := tx.Statement.Dest.(*model.OpenAPISource); ok {
			_ = tx.AddError(errors.New("forced update failure"))
		}
	}))
	t.Cleanup(func() { _ = service.svcCtx.DB.Callback().Update().Remove("test/fail_openapi_source_update") })

	_, err = service.UpdateSource(ctx, &OpenAPISourceUpdateRequest{
		SourceID: created.Source.SourceID,
		Spec:     rawSpec(t, coverageFinalSpec(t)),
	})
	require.Error(t, err)
}

// ListSources: context lacks a game scope → requireScope errors.
func TestService_ListSources_RequiresScope(t *testing.T) {
	t.Parallel()

	service, _ := setupOpenAPITestServiceWithPermissions(t, "openapi_sources:read")
	ctx := context.WithValue(context.Background(), "username", "openapi_tester")

	_, err := service.ListSources(ctx, &OpenAPISourceListRequest{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "X-Game-ID")
}

// DeleteBinding: binding delete fails (error injected via the gorm delete callback) → error propagated.
func TestService_DeleteBinding_ModelDeleteFails(t *testing.T) {
	t.Parallel()

	service, ctx := setupOpenAPITestServiceWithPermissions(t, "openapi_sources:read", "openapi_sources:write")
	created, err := service.CreateSource(ctx, &OpenAPISourceCreateRequest{Spec: rawSpec(t, coverageFinalSpec(t))})
	require.NoError(t, err)
	_, err = service.CreateBinding(ctx, &OpenAPISourceBindingCreateRequest{
		SourceID:    created.Source.SourceID,
		OperationID: "player.list",
		Kind:        "provider",
		FunctionID:  "player.list",
	})
	require.NoError(t, err)

	require.NoError(t, service.svcCtx.DB.Callback().Delete().Before("gorm:delete").Register("test/fail_openapi_binding_delete", func(tx *gorm.DB) {
		if _, ok := tx.Statement.Dest.(*model.OpenAPISourceBinding); ok {
			_ = tx.AddError(errors.New("forced delete failure"))
		}
	}))
	t.Cleanup(func() { _ = service.svcCtx.DB.Callback().Delete().Remove("test/fail_openapi_binding_delete") })

	_, err = service.DeleteBinding(ctx, &OpenAPISourceBindingDeleteRequest{
		SourceID:  created.Source.SourceID,
		BindingID: "player.list",
	})
	require.Error(t, err)
}

// failingCreateAuditStore overrides Create so audit writes fail; all other behavior
// is inherited from the in-memory implementation.
type failingCreateAuditStore struct {
	*audit.InMemoryAuditStore
}

func (f *failingCreateAuditStore) Create(record *audit.AuditRecord) error {
	return errors.New("audit store unavailable")
}

// auditSourceEvent: an audit-write failure is only logged and does not affect the business return.
func TestService_AuditSourceEvent_LogFails(t *testing.T) {
	t.Parallel()

	service, ctx := setupOpenAPITestServiceWithPermissions(t, "openapi_sources:read", "openapi_sources:write")
	service.svcCtx.AuditService = audit.NewAuditService(&failingCreateAuditStore{audit.NewInMemoryAuditStore()}, nil)

	resp, err := service.CreateSource(ctx, &OpenAPISourceCreateRequest{Spec: rawSpec(t, coverageFinalSpec(t))})
	require.NoError(t, err)
	assert.NotEmpty(t, resp.Source.SourceID)
	assert.Equal(t, 1, resp.Source.Revision)
}
