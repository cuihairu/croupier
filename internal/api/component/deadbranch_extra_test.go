package component

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The tests below document unreachable defensive branches in this package
// (following internal/analytics/mq/deadbranch_doc_test.go conventions):
//
//  1. demo_constants.go buildDemoConstantTemplate (:69/:81): both
//     json.Marshal calls receive literal structures made of
//     string/[]string/map[string]interface{}, serialization always
//     succeeds, and the error branch cannot trigger.
//  2. demo_constants.go buildDemoConstantTemplates (:107) /
//     SeedDemoConstants (:119): the error propagation chain depends on the
//     marshal errors above that never happen, so they cannot trigger either.
//  3. generator.go GenerateSingleFunctionTemplates (:28):
//     buildSingleFunctionTemplate has a single exit that constructs a
//     literal and returns it (:65); it never returns nil, so the
//     tpl==nil branch cannot trigger.
//  4. generator.go RegenerateFromContracts (:221):
//     GenerateSingleFunctionTemplates' only return statement is `return nil`,
//     so the error propagation branch cannot trigger; consequently the
//     service error branch of handler.go Regenerate (:422) cannot trigger
//     either.
//  5. handler.go validateTemplateParams (:131): params come from
//     json.Unmarshal, so the RawMessage fields in []TemplateParam are
//     necessarily valid JSON sub-documents and re-Marshaling always
//     succeeds; the error branch cannot trigger.

func TestBuildDemoConstantTemplatesNeverFailsV11(t *testing.T) {
	templates, err := buildDemoConstantTemplates()
	require.NoError(t, err)
	require.Len(t, templates, len(demoConstants))
	for _, tpl := range templates {
		require.NotNil(t, tpl)
		assert.True(t, json.Valid(tpl.Name), "template %s name must be valid JSON", tpl.Key)
		assert.True(t, json.Valid(tpl.Tree), "template %s tree must be valid JSON", tpl.Key)
	}
}

func TestBuildSingleFunctionTemplateNeverNilV11(t *testing.T) {
	for _, contract := range []*model.FunctionContract{
		{FunctionID: "res.list", Capability: 1},
		{FunctionID: "res.get", Capability: 2},
		{FunctionID: "res.save", Capability: 3},
		{},
	} {
		tpl := buildSingleFunctionTemplate(contract)
		require.NotNil(t, tpl, "buildSingleFunctionTemplate has a single literal-return exit; nil is impossible")
	}
}

func TestRegenerateFromContractsNeverErrorsV11(t *testing.T) {
	db := setupV4DB(t)
	h := NewHandler(model.NewComponentTemplateModel(db), model.NewFunctionContractModel(db))

	require.NoError(t, h.GenerateSingleFunctionTemplates(context.Background(), []*model.FunctionContract{
		{FunctionID: "demo.one", ResourceKey: "demo", Capability: 1},
		nil,
	}))
	require.NoError(t, h.RegenerateFromContracts(context.Background(), []*model.FunctionContract{
		{FunctionID: "demo.two", ResourceKey: "demo", Capability: 2},
	}))
}

func TestValidateTemplateParamsMarshalNeverFailsV11(t *testing.T) {
	tree := json.RawMessage(`[{"id":"node1","type":"fnForm","props":{"title":"t"}}]`)
	out, err := validateTemplateParams(json.RawMessage(`[{"key":"k","label":"标题","nodeId":"node1","prop":"title","default":"v"}]`), tree)
	require.NoError(t, err)
	require.True(t, json.Valid(out))
}
