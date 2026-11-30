package generator

import (
	"testing"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
)

// localizedTitleFallback: after humanize, dual-writes zh-CN/en-US; when a
// third locale is requested, appends that key; empty/default locale appends nothing.
func TestLocalizedTitleFallback(t *testing.T) {
	// the return value is the LocalizedText contract
	var text spec.LocalizedText = localizedTitleFallback("player_query", "")
	if text["zh-CN"] == "" || text["zh-CN"] != text["en-US"] {
		t.Fatalf("zh-CN/en-US 应双写同一 humanize 标签: %+v", text)
	}
	if len(text) != 2 {
		t.Fatalf("空 locale 只应有 zh-CN/en-US: %+v", text)
	}

	// default locale does not append a third key
	en := localizedTitleFallback("player_query", "en-US")
	if len(en) != 2 || en["en-US"] == "" {
		t.Fatalf("en-US 请求不应追加第三 key: %+v", en)
	}

	// third locale appends the same label
	ja := localizedTitleFallback("player.query", "ja-JP")
	if ja["ja-JP"] == "" || ja["ja-JP"] != ja["zh-CN"] {
		t.Fatalf("ja-JP 应追加同标签: %+v", ja)
	}
	if len(ja) != 3 {
		t.Fatalf("ja-JP 请求应有三个 key: %+v", ja)
	}

	// when humanize has nothing to work with, fall back to the raw key: any input produces a non-empty label
	raw := localizedTitleFallback("xyz", "zh-CN")
	if raw["zh-CN"] == "" {
		t.Fatalf("任意 key 都应产出非空标签: %+v", raw)
	}
}
