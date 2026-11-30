package generator

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
)

// form_hints.go: x-ui-* hints derivation + type-based default widgets (aligned with the frontend schemaHints.ts)

func TestBuildFormFieldsHints(t *testing.T) {
	fields := deriveFormFieldsForTest(t, spec.JSONSchema(`{
		"type":"object",
		"properties":{
			"playerId":{"type":"string","x-widget":"Select","x-label":"玩家ID",
				"x-placeholder":"选择玩家","x-width":6,"x-order":2},
			"reason":{"type":"string","maxLength":200,"x-order":1,
				"x-visible-when":{"kind":"equals","path":"/channel","value":"mail"}},
			"channel":{"type":"string","x-widget":"Select","x-order":0,
				"x-enum-options":[{"value":"mail","label":"邮件"},{"value":"sms","label":{"en":"SMS"}}]},
			"deadline":{"type":"string","format":"date-time"},
			"tags":{"type":"array","items":{"type":"string","enum":["a","b"]}},
			"locked":{"type":"boolean","x-disabled":true},
			"payload":{"type":"string","x-widget":"NoSuchWidget"}
		}
	}`))

	byKey := map[string]spec.FormFieldSpec{}
	for _, f := range fields {
		byKey[f.Key] = f
	}

	channel := byKey["channel"]
	// SUI-025: derivation no longer emits a humanize label fallback (renderer F5 fallback handles display)
	assert.Nil(t, channel.Label)
	assert.Equal(t, spec.FormWidgetSelect, channel.Widget)
	require.Len(t, channel.EnumOptions, 2)
	assert.Equal(t, "邮件", channel.EnumOptions[0].Label["zh-CN"])
	assert.Equal(t, "SMS", channel.EnumOptions[1].Label["en-US"])

	reason := byKey["reason"]
	require.NotNil(t, reason.VisibleWhen)
	assert.Equal(t, "equals", reason.VisibleWhen.Kind)
	assert.Equal(t, "/channel", reason.VisibleWhen.Path)
	assert.Equal(t, spec.FormWidgetTextArea, reason.Widget)

	locked := byKey["locked"]
	require.NotNil(t, locked.Disabled)
	assert.True(t, *locked.Disabled)
	assert.Equal(t, spec.FormWidgetSwitch, locked.Widget)

	deadline := byKey["deadline"]
	assert.Equal(t, spec.FormWidgetDatePicker, deadline.Widget)

	tags := byKey["tags"]
	assert.Equal(t, spec.FormWidgetMultiSelect, tags.Widget)

	playerId := byKey["playerId"]
	assert.Equal(t, spec.FormWidgetSelect, playerId.Widget)
	assert.Equal(t, "玩家ID", playerId.Label["zh-CN"])
	assert.Equal(t, "选择玩家", playerId.Placeholder["zh-CN"])
	assert.Equal(t, 6, playerId.Width)
	assert.Equal(t, 2, playerId.Order)

	// Invalid x-widget is silently ignored: payload is a string -> falls back to the Input default (no widget)
	payload := byKey["payload"]
	assert.Empty(t, payload.Widget)
}

// TestBuildFormFieldsFieldSemantics: D5 x-field-role / x-field-unit derive FormFieldSpec.Role/Unit;
// invalid roles are silently ignored; both bare-string and object unit forms are normalized.
func TestBuildFormFieldsFieldSemantics(t *testing.T) {
	fields := deriveFormFieldsForTest(t, spec.JSONSchema(`{
		"type":"object",
		"properties":{
			"playerId":{"type":"string","x-field-role":"identity"},
			"coins":{"type":"number","x-field-role":"amount","x-field-unit":"金币","x-field-per-target":true},
			"rate":{"type":"number","x-field-unit":{"zh-CN":"倍","en-US":"x"}},
			"bad":{"type":"string","x-field-role":"not-a-role"},
			"perfalse":{"type":"number","x-field-per-target":false},
			"perbad":{"type":"number","x-field-per-target":"yes"}
		}
	}`))

	byKey := map[string]spec.FormFieldSpec{}
	for _, f := range fields {
		byKey[f.Key] = f
	}

	assert.Equal(t, "identity", byKey["playerId"].Role)

	coins := byKey["coins"]
	assert.Equal(t, "amount", coins.Role)
	assert.Equal(t, "金币", coins.Unit["zh-CN"])
	assert.Equal(t, "金币", coins.Unit["en-US"])
	assert.True(t, coins.PerTarget)

	rate := byKey["rate"]
	assert.Empty(t, rate.Role)
	assert.Equal(t, "倍", rate.Unit["zh-CN"])
	assert.Equal(t, "x", rate.Unit["en-US"])
	assert.False(t, rate.PerTarget)

	bad := byKey["bad"]
	assert.Empty(t, bad.Role)
	assert.Nil(t, bad.Unit)

	assert.False(t, byKey["perfalse"].PerTarget, "x-field-per-target=false 视为未声明")
	assert.False(t, byKey["perbad"].PerTarget, "非布尔值视为未声明")
}

func TestBuildFormFieldsHintOrder(t *testing.T) {
	fields := deriveFormFieldsForTest(t, spec.JSONSchema(`{
		"type":"object",
		"properties":{
			"alpha":{"type":"string"},
			"beta":{"type":"string","x-order":1},
			"gamma":{"type":"string","x-order":5}
		}
	}`))
	require.Len(t, fields, 3)
	assert.Equal(t, "beta", fields[0].Key, "x-order=1 最先")
	assert.Equal(t, "gamma", fields[1].Key, "x-order=5 其次")
	assert.Equal(t, "alpha", fields[2].Key, "未声明 x-order 排最后")
}

func TestHintLocalizedShortKeys(t *testing.T) {
	require.Nil(t, hintLocalized(nil))
	// Legacy short keys normalized to canonical BCP47
	got := hintLocalized([]byte(`{"zh":"label","en":"label-en"}`))
	require.NotNil(t, got)
	assert.Equal(t, "label", got["zh-CN"])
	assert.Equal(t, "label-en", got["en-US"])
	// Empty string
	require.Nil(t, hintLocalized([]byte(`""`)))
}

func TestHintConditionDepthAndValidation(t *testing.T) {
	// path not starting with / -> ignored
	assert.Nil(t, hintCondition([]byte(`{"kind":"equals","path":"foo","value":1}`)))
	// all nesting
	got := hintCondition([]byte(`{"kind":"all","conditions":[
		{"kind":"exists","path":"/a"},
		{"kind":"notEquals","path":"/b","value":"x"}
	]}`))
	require.NotNil(t, got)
	assert.Equal(t, "all", got.Kind)
	require.Len(t, got.Conditions, 2)
}

// U4: server-side derivation of x-options-source (behavior aligned with the frontend asRemoteOptions).
func TestBuildFormFieldsRemoteOptions(t *testing.T) {
	fields := deriveFormFieldsForTest(t, spec.JSONSchema(`{
		"type":"object",
		"properties":{
			"playerId":{"type":"string","x-widget":"Select",
				"x-options-source":{
					"functionId":"player.list",
					"labelPath":"/items/*/name",
					"valuePath":"/items/*/id",
					"searchParam":"keyword"
				}},
			"serverId":{"type":"string","x-widget":"Select",
				"x-options-source":{"functionId":"  server.list  ","labelPath":""}},
			"broken":{"type":"string","x-options-source":{"labelPath":"/items/*/id"}},
			"notObject":{"type":"string","x-options-source":"oops"}
		}
	}`))

	byKey := map[string]spec.FormFieldSpec{}
	for _, f := range fields {
		byKey[f.Key] = f
	}

	// All four fields derived
	playerID := byKey["playerId"]
	require.NotNil(t, playerID.RemoteOptions)
	assert.Equal(t, "player.list", playerID.RemoteOptions.FunctionID)
	assert.Equal(t, "/items/*/name", playerID.RemoteOptions.LabelPath)
	assert.Equal(t, "/items/*/id", playerID.RemoteOptions.ValuePath)
	assert.Equal(t, "keyword", playerID.RemoteOptions.SearchParam)
	assert.Equal(t, spec.FormWidgetSelect, playerID.Widget, "widget 名仍由 x-widget 决定")

	// functionId trimmed; blank optional fields ignored (no empty omitempty key emitted)
	serverID := byKey["serverId"]
	require.NotNil(t, serverID.RemoteOptions)
	assert.Equal(t, "server.list", serverID.RemoteOptions.FunctionID)
	assert.Empty(t, serverID.RemoteOptions.LabelPath)

	// Missing functionId / non-object -> silently ignored (published page falls back to a plain widget)
	assert.Nil(t, byKey["broken"].RemoteOptions)
	assert.Nil(t, byKey["notObject"].RemoteOptions)
}

func TestHintRemoteOptionsBranches(t *testing.T) {
	require.Nil(t, hintRemoteOptions(nil))
	require.Nil(t, hintRemoteOptions([]byte(`"oops"`)))
	require.Nil(t, hintRemoteOptions([]byte(`{}`)))
	require.Nil(t, hintRemoteOptions([]byte(`{"functionId":"   "}`)))
}
