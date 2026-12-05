/**
 * layoutTokenFor regression (ProLayout shell token by theme preset x light/dark):
 * - dark must swap the whole shell to dark (bgLayout/menu bg/menu text/selected state), killing the
 *   "static light token on a dark background" contrast violations (axe color-contrast family);
 * - toggling back to light leaves no stale dark fields (token replaced wholesale, no deep merge);
 * - colorPrimary shares one source with the antd side (antdThemeConfig).
 */
import { layoutTokenFor } from './defaultSettings';

type Token = Record<string, unknown>;

describe('layoutTokenFor', () => {
  it('亮色两套：中性亮壳，blue/inkpink 仅 colorPrimary 不同', () => {
    const blue = layoutTokenFor('blue', 'light');
    const ink = layoutTokenFor('inkpink', 'light');
    expect(blue.navTheme).toBe('light');
    expect(blue.token.bgLayout).toBe('#f3f5f7');
    const blueSider = blue.token.sider as Token;
    expect(blueSider.colorTextMenu).toBe('#4b5563');
    expect(blueSider.colorTextMenuSelected).toBe('#0f172a');
    expect(blue.colorPrimary).toBe('#1677ff');
    expect(ink.colorPrimary).toBe('#93394d');
    // The remaining light-shell fields match across both presets (accent color handled by global.less CSS vars)
    expect(ink.token.sider).toEqual(blueSider);
    expect(ink.token.bgLayout).toBe(blue.token.bgLayout);
  });

  it('暗色：整体换深色壳，文字 token 全部达标浅色', () => {
    for (const preset of ['blue', 'inkpink'] as const) {
      const t = layoutTokenFor(preset, 'dark');
      expect(t.navTheme).toBe('realDark');
      expect(t.token.bgLayout).toBe('#1a1a2e');
      const sider = t.token.sider as Token;
      expect(sider.colorMenuBackground).toBe('#1f1f33');
      expect(sider.colorTextMenu).toBe('rgba(255, 255, 255, 0.65)');
      expect(sider.colorTextMenuSelected).toBe('rgba(255, 255, 255, 0.92)');
      const header = t.token.header as Token;
      expect(header.colorBgHeader).toBe('rgba(26, 26, 46, 0.92)');
      expect(header.colorHeaderTitle).toBe('rgba(255, 255, 255, 0.88)');
    }
  });

  it('暗色 colorPrimary 与 antd 侧同源（blue #1668dc / inkpink #b8556b）', () => {
    expect(layoutTokenFor('blue', 'dark').colorPrimary).toBe('#1668dc');
    // inkpink dark took the same AA step-down as the antd side: #cf6a82 through ProLayout into the
    // content area composed 4.44:1 with white on solid buttons, switched to #b8556b on 2026-11-12
    expect(layoutTokenFor('inkpink', 'dark').colorPrimary).toBe('#b8556b');
  });

  it('暗色 token 不残留亮色档（整体替换语义）', () => {
    const t = layoutTokenFor('blue', 'dark');
    const sider = t.token.sider as Token;
    expect(sider.colorTextMenu).not.toBe('#4b5563');
    expect(sider.colorMenuBackground).not.toBe('#fbfbfa');
    expect(t.token.bgLayout).not.toBe('#f3f5f7');
  });
});
