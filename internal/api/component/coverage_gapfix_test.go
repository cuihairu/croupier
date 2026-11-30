// Coverage targets (dead branches of the seam-injection kind, following the
// function-variable seam convention in internal/policy/manager.go; default
// seams behave exactly like production):
//  1. demo_constants.go buildDemoConstantTemplate's two marshal failure branches
//     (inputs are literal string/[]string/map structures, so real serialization
//     always succeeds).
//  2. Error propagation chain of demo_constants.go buildDemoConstantTemplates /
//     SeedDemoConstants.
//  3. generator.go GenerateSingleFunctionTemplates' tpl==nil defensive branch
//     (buildSingleFunctionTemplate only returns constructed literals and never
//     returns nil).
//  4. GenerateSingleFunctionTemplates error propagation in generator.go
//     RegenerateFromContracts / handler.go Regenerate (that method always
//     returns nil).
//  5. handler.go validateTemplateParams' normalized marshal failure branch
//     (RawMessage fields in params are necessarily valid after the outer
//     Unmarshal validation).
package component

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func withDemoJSONMarshalError(t *testing.T, injected error) {
	t.Helper()
	orig := demoJSONMarshal
	demoJSONMarshal = func(v interface{}) ([]byte, error) { return nil, injected }
	t.Cleanup(func() { demoJSONMarshal = orig })
}

// buildDemoConstantTemplate: staticSchema marshal fails.
func TestGapfixBuildDemoConstantTemplate_StaticSchemaMarshalError(t *testing.T) {
	injected := errors.New("injected staticSchema marshal failure")
	withDemoJSONMarshalError(t, injected)

	tpl, err := buildDemoConstantTemplate(demoConstants[0])
	require.Error(t, err)
	assert.Nil(t, tpl)
	assert.Contains(t, err.Error(), "marshal staticSchema")
	assert.True(t, errors.Is(err, injected), "error should wrap injected failure, got %v", err)
}

// buildDemoConstantTemplate: staticSchema succeeds, tree marshal fails.
func TestGapfixBuildDemoConstantTemplate_TreeMarshalError(t *testing.T) {
	injected := errors.New("injected tree marshal failure")
	orig := demoJSONMarshal
	var calls int32
	demoJSONMarshal = func(v interface{}) ([]byte, error) {
		if atomic.AddInt32(&calls, 1) == 1 {
			return orig(v)
		}
		return nil, injected
	}
	t.Cleanup(func() { demoJSONMarshal = orig })

	tpl, err := buildDemoConstantTemplate(demoConstants[0])
	require.Error(t, err)
	assert.Nil(t, tpl)
	assert.Contains(t, err.Error(), "marshal tree")
	assert.True(t, errors.Is(err, injected), "error should wrap injected failure, got %v", err)
}

// buildDemoConstantTemplates: single-template construction failure propagates up.
func TestGapfixBuildDemoConstantTemplates_PropagateError(t *testing.T) {
	injected := errors.New("injected templates marshal failure")
	withDemoJSONMarshalError(t, injected)

	templates, err := buildDemoConstantTemplates()
	require.Error(t, err)
	assert.Nil(t, templates)
	assert.True(t, errors.Is(err, injected), "error should wrap injected failure, got %v", err)
}

// SeedDemoConstants: template construction failure yields an HTTP 500 error
// response and creates no templates.
func TestGapfixSeedDemoConstants_TemplateBuildError(t *testing.T) {
	db := setupV4DB(t)
	h := NewHandler(model.NewComponentTemplateModel(db), nil)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	h.Register(r.Group("/api/v1/component-templates"))

	withDemoJSONMarshalError(t, errors.New("injected seed marshal failure"))

	w := doReq(r, http.MethodPost, "/api/v1/component-templates/seed-demo-constants", "")
	require.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Contains(t, w.Body.String(), "internal_error") // AUD-047 opaque: raw text goes to logs only

	var total int64
	require.NoError(t, db.Model(&model.ComponentTemplate{}).Count(&total).Error)
	assert.Zero(t, total, "no demo template should be created when build fails")
}

// GenerateSingleFunctionTemplates: the seam returns a nil template, which is
// skipped without persistence or error.
func TestGapfixGenerateSingleFunctionTemplates_NilTemplateSkipped(t *testing.T) {
	db := setupV4DB(t)
	h := NewHandler(model.NewComponentTemplateModel(db), nil)

	orig := buildSingleFunctionTemplateFn
	buildSingleFunctionTemplateFn = func(*model.FunctionContract) *model.ComponentTemplate { return nil }
	t.Cleanup(func() { buildSingleFunctionTemplateFn = orig })

	contracts := []*model.FunctionContract{
		{FunctionID: "demo.one", ResourceKey: "demo", Capability: 1},
	}
	require.NoError(t, h.GenerateSingleFunctionTemplates(context.Background(), contracts))

	var total int64
	require.NoError(t, db.Model(&model.ComponentTemplate{}).Count(&total).Error)
	assert.Zero(t, total, "nil template must be skipped without upsert")
}

// RegenerateFromContracts: single-function template generation failure is
// returned as a wrapped error.
func TestGapfixRegenerateFromContracts_SingleFunctionError(t *testing.T) {
	db := setupV4DB(t)
	h := NewHandler(model.NewComponentTemplateModel(db), nil)

	injected := errors.New("injected single function failure")
	orig := generateSingleFunctionTemplates
	generateSingleFunctionTemplates = func(*Handler, context.Context, []*model.FunctionContract) error {
		return injected
	}
	t.Cleanup(func() { generateSingleFunctionTemplates = orig })

	err := h.RegenerateFromContracts(context.Background(), []*model.FunctionContract{
		{FunctionID: "demo.one", ResourceKey: "demo", Capability: 1},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "single function templates")
	assert.True(t, errors.Is(err, injected), "error should wrap injected failure, got %v", err)
}

// Regenerate handler: service error yields an HTTP 500 error response.
func TestGapfixRegenerateHandler_ServiceError(t *testing.T) {
	db := setupV4DB(t)
	h := NewHandler(model.NewComponentTemplateModel(db), nil)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	h.Register(r.Group("/api/v1/component-templates"))

	orig := generateSingleFunctionTemplates
	generateSingleFunctionTemplates = func(*Handler, context.Context, []*model.FunctionContract) error {
		return errors.New("injected regenerate failure")
	}
	t.Cleanup(func() { generateSingleFunctionTemplates = orig })

	w := doReq(r, http.MethodPost, "/api/v1/component-templates/regenerate", "")
	require.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Contains(t, w.Body.String(), "internal_error") // AUD-047 opaque: raw text goes to logs only
}

// validateTemplateParams: normalized marshal failure returns an error.
func TestGapfixValidateTemplateParams_MarshalError(t *testing.T) {
	injected := errors.New("injected params marshal failure")
	orig := paramsJSONMarshal
	paramsJSONMarshal = func(v interface{}) ([]byte, error) { return nil, injected }
	t.Cleanup(func() { paramsJSONMarshal = orig })

	tree := json.RawMessage(`[{"id":"node1","type":"fnForm","props":{"title":"t"}}]`)
	raw := json.RawMessage(`[{"key":"k","label":"标题","nodeId":"node1","prop":"title","default":"v"}]`)
	out, err := validateTemplateParams(raw, tree)
	require.Error(t, err)
	assert.Nil(t, out)
	assert.True(t, errors.Is(err, injected), "error should be injected failure, got %v", err)
}
