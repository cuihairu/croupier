package console

import (
	"errors"
	"testing"

	"github.com/cuihairu/croupier/internal/api/menu"
	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// This file collects the residual branches of generateMenuFromMenuItems /
// consoleMenuItemFromMenu / getLocalizedText. Error injection follows the package's
// established technique (a gorm callback injects errors by table name; the main
// callback short-circuits when db.Error != nil, so no SQL is actually dispatched).

// coverageFTable returns the target table name of the current statement (falls back
// to the resolved schema's table name when Statement.Table is empty).
func coverageFTable(tx *gorm.DB) string {
	if tx.Statement == nil {
		return ""
	}
	if tx.Statement.Table != "" {
		return tx.Statement.Table
	}
	if tx.Statement.Schema != nil {
		return tx.Statement.Schema.Table
	}
	return ""
}

// Menu-tree read error branch of generateMenuFromMenuItems: inject a failure into the
// menu_items query → AccessibleTree errors → the whole operation fails (unlike closing
// the whole database, the preceding identity/role queries are unaffected, so the error
// lands precisely on the menu-tree read).
func TestCoverageFGenerateMenuItemsQueryFailure(t *testing.T) {
	service, ctx := newConsoleTestService(t, "console:read")
	_, err := seedConsoleMenu(service.svcCtx, ctx, "player", spec.LocalizedText{"zh-CN": "玩家"}, 1, "")
	require.NoError(t, err)

	require.NoError(t, service.svcCtx.DB.Callback().Query().Before("gorm:Query").Register("coverage_f_fail_menu_items", func(tx *gorm.DB) {
		if coverageFTable(tx) == "menu_items" {
			tx.AddError(errors.New("coverageF injected query failure on menu_items"))
		}
	}))

	_, err = service.Menu(ctx, &ConsoleMenuRequest{Language: "zh-CN"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "menu_items")
}

// The menuID nil branch of the mount-mapping loop: a draft page_specs row is attached
// to no menu (menu_id NULL) → continue skips it, the menu tree is unaffected.
func TestCoverageFSkipUnattachedDraftPage(t *testing.T) {
	service, ctx := newConsoleTestService(t, "console:read")
	_, err := seedConsoleMenu(service.svcCtx, ctx, "player", spec.LocalizedText{"zh-CN": "玩家"}, 1, "")
	require.NoError(t, err)
	// Pass nil menuID: the draft row exists but has no mount target.
	require.NoError(t, seedConsolePageSpecMount(service.svcCtx, ctx, "floating", nil))

	resp, err := service.Menu(ctx, &ConsoleMenuRequest{Language: "zh-CN"})
	require.NoError(t, err)
	require.Len(t, resp.Items, 1)
	assert.Empty(t, resp.Items[0].Children, "未挂载的 draft 页面不进树")
}

// Child ordering tie-break chain of consoleMenuItemFromMenu: when Order is equal, the
// localized titles are compared first, then the key. All five children have Order=5 —
// menu children ka/kv/kt plus mounted pages page.t/page.z. The zh-CN titles are
// U+4E59 (page.z), U+540C (the identical-title group), and U+7532 (kt); in code point
// order U+4E59 < U+540C < U+7532, so:
//   - page.z hits the title tie-break against the identical-title group (left != right);
//   - ka/kv/page.t share identical titles and hit the key tie-break (left == right).
func TestCoverageFConsoleMenuItemChildrenTieBreak(t *testing.T) {
	node := &menu.MenuDTO{
		ID:        7,
		MenuKey:   "group",
		Labels:    spec.LocalizedText{"zh-CN": "分组"},
		SortOrder: 1,
		IsVisible: true,
		Children: []*menu.MenuDTO{
			{ID: 1, MenuKey: "kv", Labels: spec.LocalizedText{"zh-CN": "同题"}, SortOrder: 5, IsVisible: true},
			{ID: 2, MenuKey: "ka", Labels: spec.LocalizedText{"zh-CN": "同题"}, SortOrder: 5, IsVisible: true},
			{ID: 3, MenuKey: "kt", Labels: spec.LocalizedText{"zh-CN": "甲"}, SortOrder: 5, IsVisible: true},
		},
	}
	pages := map[uint][]pageEntry{
		7: {
			{key: "page.t", title: spec.LocalizedText{"zh-CN": "同题"}, order: 5},
			{key: "page.z", title: spec.LocalizedText{"zh-CN": "乙"}, order: 5},
		},
	}

	item := consoleMenuItemFromMenu(node, pages, "zh-CN")
	keys := make([]string, 0, len(item.Children))
	for _, child := range item.Children {
		keys = append(keys, child.Key)
	}
	assert.Equal(t, []string{"page.z", "ka", "kv", "page.t", "kt"}, keys)
}

// en-US fallback branch of getLocalizedText: use en-US when neither the requested
// language nor zh-CN matches.
func TestCoverageFGetLocalizedTextEnglishFallback(t *testing.T) {
	assert.Equal(t, "Only", getLocalizedText(spec.LocalizedText{"en-US": "Only"}, "zh-CN", "fb"))
}
