/**
 * Menu structure regression (OPEN-ISSUES #8/#9 as landed in 8a858e0)
 *
 * #8 account center merge: one "personal center" level (in-page tabs); old message/settings paths only redirect;
 * #9 foundation config flattening: no "foundation config" group rolls up under "system admin";
 *    old /system/foundation/* paths keep hideInMenu redirects so bookmarks still work.
 *
 * The assertions target the route config data itself (menu items = nodes with a name and not hideInMenu);
 * no components render. 8a858e0 shipped without tests; these guard against structure regressions.
 */
import routes from './routes';

type RouteNode = {
  path?: string;
  name?: string;
  redirect?: string;
  hideInMenu?: boolean;
  component?: string;
  routes?: RouteNode[];
};

/** Collects every node, depth first */
const flatten = (nodes: RouteNode[] | undefined): RouteNode[] =>
  (nodes || []).flatMap((n) => [n, ...flatten(n.routes)]);

const ALL = flatten(routes as RouteNode[]);
const byPath = (path: string): RouteNode => {
  const hit = ALL.find((n) => n.path === path);
  if (!hit) throw new Error(`route ${path} not found`);
  return hit;
};

/** Visible menu children = direct child nodes with a name and not hideInMenu */
const visibleChildren = (node: RouteNode): RouteNode[] =>
  (node.routes || []).filter((n) => n.name && !n.hideInMenu);

describe('#9 系统管理扁平化（无「基础配置」上卷分组）', () => {
  const system = byPath('/system');

  it('可见子项直接挂页：游戏管理/环境/术语/站点/分析过滤', () => {
    expect(visibleChildren(system).map((n) => n.path)).toEqual([
      '/system/games',
      '/system/environments',
      '/system/terms',
      '/system/site',
      '/system/analytics-filters',
    ]);
  });

  it('不存在带 name 的 foundation 二级分组', () => {
    const grouped = (system.routes || []).filter(
      (n) => n.name && n.routes && n.path?.includes('foundation'),
    );
    expect(grouped).toEqual([]);
  });

  it('旧 /system/foundation/* 全部为 hideInMenu 重定向且不带 name（不出现在菜单）', () => {
    const legacy = ALL.filter((n) => n.path?.startsWith('/system/foundation'));
    expect(legacy.length).toBeGreaterThanOrEqual(4);
    for (const node of legacy) {
      expect(node.hideInMenu).toBe(true);
      expect(node.redirect).toBeTruthy();
      expect(node.name).toBeUndefined();
    }
  });
});

describe('#8 账号中心合并为单层「个人中心」', () => {
  it('个人中心是唯一可见账号菜单项（页内 tab 承载消息/安全）', () => {
    const center = byPath('/admin/account/center');
    expect(center.name).toBe('UserAccount');
    expect(center.hideInMenu).toBeUndefined();
    expect(center.component).toBe('./Profile');
  });

  it('旧消息/设置/账号路径均为无 name 的重定向（不产生菜单项）', () => {
    const legacyPaths = [
      '/admin/account',
      '/admin/account/settings',
      '/admin/account/messages',
      '/account',
      '/account/center',
      '/account/settings',
      '/account/messages',
    ];
    for (const p of legacyPaths) {
      const node = byPath(p);
      expect(node.redirect).toBeTruthy();
      expect(node.name).toBeUndefined();
    }
  });

  it('消息 tab 语义保留：messages 路由指向个人中心 notifications tab', () => {
    expect(byPath('/admin/account/messages').redirect).toBe(
      '/admin/account/center?tab=notifications',
    );
    expect(byPath('/account/settings').redirect).toBe('/admin/account/center?tab=security');
  });
});

describe('风控一级分类（CDC 平台化批阶段四）', () => {
  it('「风控」组只挂真实页面：风控策略页 + 告警中心（自 /ops 迁入），无占位路由', () => {
    const risk = byPath('/risk');
    expect(risk.name).toBe('Risk');
    expect(risk.access).toBe('canOpsRead');
    expect(visibleChildren(risk).map((n) => n.path)).toEqual(['/risk/strategies', '/risk/alerts']);
    expect(byPath('/risk/strategies').component).toBe('./Risk/Strategies');
    // The alert center moved into the risk-control category, reusing the page component in place (data face unchanged)
    expect(byPath('/risk/alerts').component).toBe('./Ops/Alerts');
    // Old paths keep hidden redirects for bookmarks; /ops/maintenance is one hop, no second jump
    expect(byPath('/ops/alerts').redirect).toBe('/risk/alerts');
    expect(byPath('/ops/alerts').hideInMenu).toBe(true);
    expect(byPath('/ops/maintenance').redirect).toBe('/risk/alerts');
    // The redirect sits in a nameless child node inside the group (same convention as the /ops group)
    expect((risk.routes || []).find((n) => !n.name)?.redirect).toBe('/risk/strategies');
  });
});
