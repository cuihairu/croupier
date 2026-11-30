package versioning

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cuihairu/croupier/internal/model"
)

// previewBodyV9 is the minimal valid composite page request body shared by preview and save:
// a detail section plus a table section, where the table depends on the detail via page_state linkage (same shape as the production proposal test cases).
func previewBodyV9(pageKey string) string {
	return `{"pageKey":"` + pageKey + `","sections":[` +
		`{"functionId":"player.get","view":"fields","title":"玩家信息"},` +
		`{"functionId":"order.list","view":"table","title":"订单","refreshOn":["player.get"]}` +
		`]}`
}

// TestV9Handler_PreviewCompositePage_Success: the preview endpoint returns a complete GeneratedPageSpec
// — section structure, binding allocation and generation quality are all decided by the server-side generation chain; the client no longer assembles them itself.
func TestV9Handler_PreviewCompositePage_Success(t *testing.T) {
	db := setupTestDB(t)
	router := newVersioningHandlerRouterV9(t, db)
	seedCompositeContractsV9(t, db)

	rec := doVersioningRequestV9(router, http.MethodPost, "/api/versioning/pages/composite/preview",
		previewBodyV9("composite--preview"))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var payload struct {
		PageKey  string          `json:"pageKey"`
		PageSpec json.RawMessage `json:"pageSpec"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
	assert.Equal(t, "composite--preview", payload.PageKey)
	require.NotEmpty(t, payload.PageSpec)

	var specView struct {
		Type      string            `json:"type"`
		Quality   string            `json:"quality"`
		Bindings  []json.RawMessage `json:"bindings"`
		Composite struct {
			Sections []map[string]json.RawMessage `json:"sections"`
		} `json:"composite"`
	}
	require.NoError(t, json.Unmarshal(payload.PageSpec, &specView))
	assert.Equal(t, "composite", specView.Type)
	assert.NotEmpty(t, specView.Quality, "预览响应带生成质量，供预览栏就地展示")
	require.Len(t, specView.Composite.Sections, 2)
	require.NotEmpty(t, specView.Bindings, "预览产物必须带绑定分配")
}

// TestV9Handler_PreviewCompositePage_NoWrite: preview is a purely read-only path — it must not produce proposal rows.
func TestV9Handler_PreviewCompositePage_NoWrite(t *testing.T) {
	db := setupTestDB(t)
	router := newVersioningHandlerRouterV9(t, db)
	seedCompositeContractsV9(t, db)

	rec := doVersioningRequestV9(router, http.MethodPost, "/api/versioning/pages/composite/preview",
		previewBodyV9("composite--preview-nowrite"))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var n int64
	require.NoError(t, db.Model(&model.PageProposal{}).Count(&n).Error)
	assert.Zero(t, n, "预览不得写入提案")
}

// TestV9Handler_PreviewCompositePage_ContractMissing: preview inherits the generation chain's contract
// validation; when a contract is missing it returns 400 + validation_failed + details, so the frontend
// can locate the one section matching sections[1].functionId instead of seeing only a generic error.
func TestV9Handler_PreviewCompositePage_ContractMissing(t *testing.T) {
	db := setupTestDB(t)
	router := newVersioningHandlerRouterV9(t, db)
	seedCompositeContractsV9(t, db)

	rec := doVersioningRequestV9(router, http.MethodPost, "/api/versioning/pages/composite/preview",
		`{"pageKey":"composite--missing-fn","sections":[`+
			`{"functionId":"player.get","view":"fields"},`+
			`{"functionId":"no.such.fn","view":"table"}]}`)
	details := requireValidationErrorBody(t, rec)
	assert.Contains(t, details["sections[1].functionId"], "no.such.fn contract not found")
}

// TestV9Handler_PreviewCompositePage_PageKeyRequired: missing pageKey -> 400 + details.pageKey,
// so the reason can point at the specific input item.
func TestV9Handler_PreviewCompositePage_PageKeyRequired(t *testing.T) {
	db := setupTestDB(t)
	router := newVersioningHandlerRouterV9(t, db)
	seedCompositeContractsV9(t, db)

	details := requireValidationErrorBody(t, doVersioningRequestV9(router, http.MethodPost,
		"/api/versioning/pages/composite/preview",
		`{"sections":[{"functionId":"player.get","view":"fields"}]}`))
	assert.Contains(t, details["pageKey"], "pageKey is required")
}

// TestV9Handler_PreviewCompositePage_DuplicateSectionKey: on section key conflict, the details key
// carries the index of the conflicting section so the editor can locate the specific section.
func TestV9Handler_PreviewCompositePage_DuplicateSectionKey(t *testing.T) {
	db := setupTestDB(t)
	router := newVersioningHandlerRouterV9(t, db)
	seedCompositeContractsV9(t, db)

	details := requireValidationErrorBody(t, doVersioningRequestV9(router, http.MethodPost,
		"/api/versioning/pages/composite/preview",
		`{"pageKey":"composite--dup-key","sections":[`+
			`{"key":"k1","functionId":"player.get","view":"fields"},`+
			`{"key":"k1","functionId":"order.list","view":"table"}]}`))
	assert.Contains(t, details["sections[1].key"], `duplicate section key "k1"`)
}

// TestV9Handler_PreviewCompositePage_StaticSectionValidation: a static section's missing key and
// missing form.jsonSchema land on the corresponding field paths respectively.
func TestV9Handler_PreviewCompositePage_StaticSectionValidation(t *testing.T) {
	db := setupTestDB(t)
	router := newVersioningHandlerRouterV9(t, db)

	t.Run("MissingKey", func(t *testing.T) {
		details := requireValidationErrorBody(t, doVersioningRequestV9(router, http.MethodPost,
			"/api/versioning/pages/composite/preview",
			`{"pageKey":"composite--static-no-key","sections":[`+
				`{"static":true,"form":{"jsonSchema":{"type":"object","properties":{"text":{"type":"string"}}}}}]}`))
		assert.Contains(t, details["sections[0].key"], "static section requires key")
	})

	t.Run("MissingForm", func(t *testing.T) {
		details := requireValidationErrorBody(t, doVersioningRequestV9(router, http.MethodPost,
			"/api/versioning/pages/composite/preview",
			`{"pageKey":"composite--static-no-form","sections":[`+
				`{"static":true,"key":"note","title":"说明"}]}`))
		assert.Contains(t, details["sections[0].form.jsonSchema"], "form.jsonSchema")
	})
}

// TestV9Handler_PreviewCompositePage_NoFunctionalSection: all-static sections give the generator no
// contract to generate from (the generator rejects an empty input stream); the fallback reason lands on sections rather than a fabricated field path.
func TestV9Handler_PreviewCompositePage_NoFunctionalSection(t *testing.T) {
	db := setupTestDB(t)
	router := newVersioningHandlerRouterV9(t, db)

	details := requireValidationErrorBody(t, doVersioningRequestV9(router, http.MethodPost,
		"/api/versioning/pages/composite/preview",
		`{"pageKey":"composite--static-only","sections":[`+
			`{"static":true,"key":"note","title":"说明",`+
			`"form":{"jsonSchema":{"type":"object","properties":{"text":{"type":"string"}}}}}]}`))
	assert.Contains(t, details["sections"], "no functional section")
}

// TestV9Handler_PreviewCompositePage_InvalidBody: malformed JSON returns 400.
func TestV9Handler_PreviewCompositePage_InvalidBody(t *testing.T) {
	db := setupTestDB(t)
	router := newVersioningHandlerRouterV9(t, db)

	rec := doVersioningRequestV9(router, http.MethodPost, "/api/versioning/pages/composite/preview", `{bad`)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

// requireValidationErrorBody asserts the unified validation error shape (400 + error=validation_failed
// + non-empty structured details) and returns details for reuse by field-path-level assertions.
func requireValidationErrorBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	var body struct {
		Error   string         `json:"error"`
		Message string         `json:"message"`
		Details map[string]any `json:"details"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Equal(t, "validation_failed", body.Error)
	assert.NotEmpty(t, body.Message)
	require.NotEmpty(t, body.Details, "校验失败须返回可内联展示的字段级 details")
	return body.Details
}

// TestV9Handler_PreviewCompositePage_SameSpecAsSaved: with the same request body, the PageSpec in the
// preview response matches field by field the PageSpec persisted by the save endpoint — the spec the
// editor preview consumes and the published page come from the same generation chain, with no "preview one structure, publish another" drift.
func TestV9Handler_PreviewCompositePage_SameSpecAsSaved(t *testing.T) {
	db := setupTestDB(t)
	router := newVersioningHandlerRouterV9(t, db)
	seedCompositeContractsV9(t, db)

	body := previewBodyV9("composite--preview-eq")

	rec := doVersioningRequestV9(router, http.MethodPost, "/api/versioning/pages/composite/preview", body)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var preview struct {
		PageSpec json.RawMessage `json:"pageSpec"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &preview))
	require.NotEmpty(t, preview.PageSpec)

	rec2 := doVersioningRequestV9(router, http.MethodPost, "/api/versioning/pages/composite", body)
	require.Equal(t, http.StatusOK, rec2.Code, rec2.Body.String())
	var created struct {
		ProposalKey string `json:"proposalKey"`
	}
	require.NoError(t, json.Unmarshal(rec2.Body.Bytes(), &created))
	require.NotEmpty(t, created.ProposalKey)

	var proposal model.PageProposal
	require.NoError(t, db.Where("proposal_key = ?", created.ProposalKey).First(&proposal).Error)

	// The pageSpec in the preview response is a GeneratedPageSpec (PageSpec + quality/diagnostics),
	// while the proposal persists the PageSpec itself: strip the generation metadata before comparing field by field.
	var previewMap map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(preview.PageSpec, &previewMap))
	delete(previewMap, "quality")
	delete(previewMap, "diagnostics")
	previewSpec, err := json.Marshal(previewMap)
	require.NoError(t, err)

	require.JSONEq(t, string(proposal.PageSpec), string(previewSpec))
}
