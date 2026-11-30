package generator

import "testing"

// localizedTitleFallback: when humanize has nothing to work with (key is
// empty after trim), the label falls back to the raw key itself — any input
// must produce a non-empty LocalizedText, third locale appended as usual.
func TestCoverageC_LocalizedTitleFallback_EmptyLabelFallsBackToKey(t *testing.T) {
	// " .-_" is empty after trim: HumanizeKey returns "", label = key
	key := " .-_"
	text := localizedTitleFallback(key, "ja-JP")
	if text["zh-CN"] != key || text["en-US"] != key {
		t.Fatalf("空标签应回落原始 key: %+v", text)
	}
	if text["ja-JP"] != key {
		t.Fatalf("第三 locale 应追加回落值: %+v", text)
	}
	if len(text) != 3 {
		t.Fatalf("应有三个 locale key: %+v", text)
	}
}
