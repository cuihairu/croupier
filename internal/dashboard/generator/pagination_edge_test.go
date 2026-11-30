package generator

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/dbenum"
	"github.com/cuihairu/croupier/internal/model"
)

// Pagination edge: a collection_query contract declaring only page (no page_size or variant) must
// still yield a publishable page - previously paginationFromContract returned nil for missing
// page_size, listQuerySchema did not inject current while the selector already mapped page to
// /current, so publish validation reported "source path not in form schema": never publishable.
func TestPaginationEdge_PageOnlyCollectionQuery(t *testing.T) {
	contract := &model.FunctionContract{
		Capability:   dbenum.CapabilityCollectionQuery,
		InputSchema:  model.JSON(`{"type":"object","required":["page"],"properties":{"page":{"type":"integer"}}}`),
		OutputSchema: model.JSON(`{"type":"object","properties":{"items":{"type":"array","items":{"type":"object","properties":{"player_id":{"type":"string"}}}},"total":{"type":"integer"}}}`),
	}
	semantics := &model.CapabilitySemantics{
		IdentityField: "player_id",
		PageFieldName: "page",
	}

	// A page hit alone should enable pagination (page_size is an optional UI-side parameter)
	pagination := paginationFromContract(contract, semantics)
	require.NotNil(t, pagination, "只有 page 字段也应启用分页")
	assert.True(t, pagination.Enabled)

	// Selector: page -> /current; when page_size semantics are missing no mapping is produced
	selector := applyCollectionQuerySelector(
		spec.DefaultSelector(spec.JSONSchema(contract.InputSchema)), semantics)
	pageAssigned := false
	for _, a := range selector.Assignments {
		if a.Target == "/page" {
			pageAssigned = true
			assert.Equal(t, spec.SourceForm, a.Source.Kind)
			assert.Equal(t, "/current", a.Source.Path)
		}
		assert.NotEqual(t, "/pageSize", a.Source.Path, "无 page_size 字段时不应产生 pageSize 映射")
	}
	assert.True(t, pageAssigned)

	// End to end: after listQuerySchema injects current the selector validation passes (reproduces the original error chain)
	list := buildListViewFromContract(contract, semantics)
	require.NotNil(t, list.Pagination)
	page := spec.PageSpec{
		Type: spec.PageTypeResource,
		Resource: &spec.ResourcePageSpec{
			ListView: list,
		},
		Bindings: []spec.PageFunctionBinding{{
			ID:         "list.main",
			FunctionID: "player.list",
			Usage:      spec.BindingUsageQuery,
			Selectors:  &spec.BindingSelectors{Input: selector},
		}},
	}
	ctx := spec.SelectorContextForBinding(page, page.Bindings[0])
	result := spec.ValidateSelector(selector, spec.JSONSchema(contract.InputSchema), ctx)
	assert.Empty(t, result.Errors, "page-only 契约的 collection selector 不应有错误级诊断")
}

// Existing behavior is preserved when both exist; when page/page_size hit a variant (camelCase, etc.) align the write-back.
func TestPaginationEdge_VariantAlignmentStillWorks(t *testing.T) {
	contract := &model.FunctionContract{
		InputSchema: model.JSON(`{"type":"object","required":["pageNo","limit"],"properties":{"pageNo":{"type":"integer"},"limit":{"type":"integer"}}}`),
	}
	semantics := &model.CapabilitySemantics{PageFieldName: "page", PageSizeFieldName: "page_size"}

	props := map[string]json.RawMessage{
		"pageNo": json.RawMessage(`{"type":"integer"}`),
		"limit":  json.RawMessage(`{"type":"integer"}`),
	}
	// Variant alignment is a prerequisite step of paginationFromContract (in the real
	// chain resource_generator resolves the write-back semantics first, then paginates)
	assert.True(t, resolvePaginationFields(props, semantics))
	require.NotNil(t, paginationFromContract(contract, semantics))
	assert.Equal(t, "pageNo", semantics.PageFieldName)
	assert.Equal(t, "limit", semantics.PageSizeFieldName)
}
