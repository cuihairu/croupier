/**
 * The <AntdApp> global-mount wiring guard (docs/BUGS.md
 * BUG-022 / OPEN-ISSUES #41).
 *
 * Background: antd's message/notification/modal must sit
 * inside an <AntdApp> context to render. Previously
 * AppApiRegistrar hung only in the logged-in layout's
 * childrenRender, while the login page is `layout: false`
 * with no App context at all -- the login success/failure/
 * MFA message toasts were all silently dropped by antd
 * (zero feedback on the page when login fails), and dev
 * mode added the "You are calling notice in render"
 * warning.
 *
 * The fix (BUG-022): innerProvider wraps globally +
 * AppApiRegistrar's unmount cleanup (clearAppApi). This
 * test freezes that wiring into static constraints, so
 * nobody can move <AntdApp> back into childrenRender (the
 * login page would lose its context again) or drop the
 * unmount cleanup (leaving instances pointing at dead
 * holders once more).
 *
 * The layering constraint (OPEN-ISSUES #41): the mount
 * layer must be innerProvider, not rootContainer. umi's
 * render chain, outside-in, is rootContainer ->
 * i18nProvider (plugin-locale's zh_CN antd locale injects
 * here) -> innerProvider -> routes; AntdApp's modal/message
 * holders render at the React layer where AntdApp itself
 * sits, and under rootContainer that layer falls outside
 * the zh_CN ConfigProvider -- the confirm dialog's buttons
 * fall back to antd's default English (the cancel button
 * rendered "Cancel"), and page-studio e2e's cancel-button
 * locator timed out at 20s. This test locks the regression
 * with "rootContainer must not contain <AntdApp>": every
 * change that moves <AntdApp> back into rootContainer
 * fails here.
 */
import fs from 'node:fs';
import path from 'node:path';

const APP_TSX = path.resolve(__dirname, '..', 'src', 'app.tsx');
const source = fs.readFileSync(APP_TSX, 'utf8');

describe('app.tsx 的 <AntdApp> 全局布线（BUG-022 / OPEN-ISSUES #41）', () => {
  it('innerProvider 导出存在，且在 container 外层包裹 <AntdApp> + AppApiRegistrar', () => {
    const m = source.match(/export\s+const\s+innerProvider[^=]*=\s*(\([\s\S]*?\})\s*;?\s*\n/);
    expect(m).not.toBeNull();
    const body = m?.[1] ?? '';
    expect(body).toContain('<AntdApp>');
    expect(body).toContain('<AppApiRegistrar />');
    // the container must render inside App
    const openIdx = body.indexOf('<AntdApp>');
    const registrarIdx = body.indexOf('<AppApiRegistrar />');
    const containerIdx = body.indexOf('{container}');
    expect(openIdx).toBeGreaterThanOrEqual(0);
    expect(registrarIdx).toBeGreaterThan(openIdx);
    expect(containerIdx).toBeGreaterThan(registrarIdx);
  });

  it('rootContainer 不得再挂 <AntdApp>（#41：holder 会落在 zh_CN locale 之外）', () => {
    // rootContainer may be absent; but when present, its function body must not render <AntdApp>/the registrar
    // -- keeping it the thinnest shell with no extra context, so antd's built-in copy inherits i18nProvider.
    const m = source.match(/export\s+const\s+rootContainer[^=]*=\s*(\([\s\S]*?\})\s*;?\s*\n/);
    if (!m) return;
    expect(m?.[1] ?? '').not.toContain('<AntdApp>');
    expect(m?.[1] ?? '').not.toContain('<AppApiRegistrar />');
  });

  it('AppApiRegistrar 卸载时调用 clearAppApi（不留死 holder 实例）', () => {
    const registrar = source.match(
      /const\s+AppApiRegistrar[\s\S]{0,600}?useEffect\(\(\)\s*=>\s*\{[\s\S]{0,300}?\}\s*,\s*\[inst\]\)/,
    );
    expect(registrar).not.toBeNull();
    expect(registrar?.[0]).toContain('setAppApi(inst)');
    expect(registrar?.[0]).toContain('clearAppApi(inst)');
  });

  it('childrenRender 不再渲染 <AntdApp>（登录页 layout:false 不经过布局）', () => {
    const m = source.match(/childrenRender:\s*\(children\)\s*=>\s*\{[\s\S]*?\n\s{4}\},/);
    expect(m).not.toBeNull();
    expect(m?.[0]).not.toContain('<AntdApp>');
    expect(m?.[0]).not.toContain('<AppApiRegistrar />');
    // ScopeMenuRefresher stays inside the layout (it depends on the layout runtime closure and is out of this fix's scope)
    expect(m?.[0]).toContain('<ScopeMenuRefresher />');
  });

  it('antdApp 模块导出 clearAppApi', () => {
    const util = fs.readFileSync(
      path.resolve(__dirname, '..', 'src', 'utils', 'antdApp.ts'),
      'utf8',
    );
    expect(util).toMatch(/export\s+function\s+clearAppApi/);
  });
});
