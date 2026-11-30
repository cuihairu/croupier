package spec

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// SUI-032: named presentation variants (SUI-031 protocol) round-trip with FormPresentationSpec
// on the wire and stay compatible with legacy data. Draft/publish snapshot storage goes
// through one typed serialization chain (SaveDraft request -> spec.PageSpec -> SpecJSON blob;
// publish pageSpecFromModel -> pageJSONMarshal -> published_page_specs.SpecJSON); this
// file's marshal/unmarshal roundtrip is the contract core of the storage roundtrip; for
// service-level end-to-end (SaveDraft -> GetDraft -> Publish -> snapshot re-read -> re-query
// after restart) see internal/api/page/form_variants_storage_test.go.

func testFormVariants() []FormVariantSpec {
	return []FormVariantSpec{
		{
			Key:   "standard",
			Title: LocalizedText{"zh-CN": "标准", "en-US": "Standard"},
			Fields: []FormVariantFieldSpec{
				{Key: "keyword", Width: 12},
			},
		},
		{
			Key:    "compact",
			Title:  LocalizedText{"zh-CN": "紧凑", "en-US": "Compact"},
			Layout: FormLayoutGrid,
			Fields: []FormVariantFieldSpec{
				{
					Key:         "keyword",
					Widget:      FormWidgetInput,
					Width:       6,
					Order:       1,
					Label:       LocalizedText{"zh-CN": "关键词"},
					Description: LocalizedText{"zh-CN": "按昵称或 ID 搜索"},
					Placeholder: LocalizedText{"zh-CN": "输入关键词"},
					Role:        "identity",
					Unit:        LocalizedText{"zh-CN": "个"},
					PerTarget:   true,
					EnumOptions: []EnumOption{
						{Value: "a", Label: LocalizedText{"zh-CN": "甲"}, Color: "blue"},
					},
					RemoteOptions: &RemoteOptionsSpec{FunctionID: "player.list", LabelPath: "/items/*/name"},
					WidgetProps:   map[string]json.RawMessage{"allowClear": json.RawMessage(`true`)},
				},
				{Key: "/address/city", Width: 6},
			},
			Groups:       []FormGroupSpec{{Key: "basic", Fields: []string{"keyword"}}},
			SubmitButton: &FormButtonSpec{Text: LocalizedText{"zh-CN": "执行"}, Type: "primary"},
			CancelButton: &FormButtonSpec{Text: LocalizedText{"zh-CN": "取消"}},
		},
	}
}

func TestFormPresentationVariantsRoundtrip(t *testing.T) {
	in := &FormPresentationSpec{
		JSONSchema:     JSONSchema(`{"type":"object","properties":{"keyword":{"type":"string"}}}`),
		Layout:         FormLayoutVertical,
		Variants:       testFormVariants(),
		DefaultVariant: "standard",
	}

	raw, err := json.Marshal(in)
	require.NoError(t, err)

	var out FormPresentationSpec
	require.NoError(t, json.Unmarshal(raw, &out))
	assert.Equal(t, in, &out, "typed roundtrip must preserve variants and defaultVariant verbatim")
}

func TestFormPresentationVariantsLegacyShapeUnchanged(t *testing.T) {
	// Legacy snapshot/draft (pre-SUI-031): no variants/defaultVariant. Deserialization keeps
	// zero values; re-serialization must not introduce new keys (legacy reads stay verbatim stable).
	legacy := `{"jsonSchema":{"type":"object"},"layout":"vertical","fields":[{"key":"a","width":6}]}`

	var out FormPresentationSpec
	require.NoError(t, json.Unmarshal([]byte(legacy), &out))
	assert.Empty(t, out.Variants)
	assert.Empty(t, out.DefaultVariant)

	raw, err := json.Marshal(&out)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), `"variants"`)
	assert.NotContains(t, string(raw), `"defaultVariant"`)
}

func TestFormVariantFieldSpecUnknownKeyAudit(t *testing.T) {
	// Call-affecting keys (required/visible) appear on variant field wire JSON: the type has
	// no such fields and encoding/json would silently drop them by default — UnmarshalJSON
	// must record them into UnknownKeys so form_variant_illegal_override can locate them.
	wire := `{"key":"reason","widget":"TextArea","required":true,"visible":false,"validationRules":[{"type":"max"}]}`

	var out FormVariantFieldSpec
	require.NoError(t, json.Unmarshal([]byte(wire), &out))
	assert.Equal(t, "reason", out.Key)
	assert.Equal(t, FormWidgetTextArea, out.Widget)
	assert.Equal(t, []string{"required", "validationRules", "visible"}, out.UnknownKeys,
		"call-affecting keys must be audited in deterministic (sorted) order")

	// whitelisted keys do not enter UnknownKeys
	clean := FormVariantFieldSpec{Key: "reason", Widget: FormWidgetTextArea, Width: 6}
	assert.Empty(t, clean.UnknownKeys)
	var parsed FormVariantFieldSpec
	require.NoError(t, json.Unmarshal([]byte(`{"key":"reason","widget":"TextArea","width":6}`), &parsed))
	assert.Empty(t, parsed.UnknownKeys)
}

func TestFormVariantFieldSpecUnknownKeysNotSerialized(t *testing.T) {
	field := FormVariantFieldSpec{
		Key:         "reason",
		Widget:      FormWidgetTextArea,
		UnknownKeys: []string{"required", "visible"},
	}
	raw, err := json.Marshal(&field)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "required")
	assert.NotContains(t, string(raw), "visible")
	assert.Contains(t, string(raw), `"key":"reason"`)

	// a full form with unknown keys keeps diagnostics usable and serialization stable after typed encode/decode
	form := &FormPresentationSpec{
		JSONSchema: JSONSchema(`{"type":"object","properties":{"reason":{"type":"string"}}}`),
		Variants: []FormVariantSpec{
			{Key: "compact", Fields: []FormVariantFieldSpec{
				{Key: "reason", Widget: FormWidgetTextArea, UnknownKeys: []string{"required"}},
			}},
		},
	}
	assert.Contains(t, variantCodes(t, form), "form_variant_illegal_override")
}

func TestFormVariantFieldSpecUnknownKeysViaFormDecode(t *testing.T) {
	// Decoding from full FormPresentationSpec wire JSON (the real service-layer path),
	// unknown keys on nested variant fields are audited the same way.
	wire := `{
		"jsonSchema": {"type":"object","properties":{"reason":{"type":"string"}}},
		"variants": [
			{"key": "compact", "fields": [{"key": "reason", "widget": "textArea", "defaultValue": "x"}]}
		]
	}`
	var out FormPresentationSpec
	require.NoError(t, json.Unmarshal([]byte(wire), &out))
	require.Len(t, out.Variants, 1)
	require.Len(t, out.Variants[0].Fields, 1)
	assert.Equal(t, []string{"defaultValue"}, out.Variants[0].Fields[0].UnknownKeys)
}
