/** Business-template capability classification and function binding (UI generation chain C1) coverage.
 * The assertion depends on both sides of the 'registry functions <-> pageSpec.bindings.functionId' agreement, so the template module is not mocked (split of duty with gameOpsTemplates.test.tsx's shell-level coverage).
 * Coverage: the four organizational-capability categories are all present with legal template placement; function bindings correspond one-to-one with pageSpec bindings, no duplicate bindings; CRUD capability gaps are explicitly queryable; capability descriptions are non-empty in both locales. */
import type { PageFunctionBinding } from '@/types/dashboard';
import {
  gameOpsTemplateCategories,
  gameOpsTemplateCrudRoles,
  gameOpsTemplates,
  gameOpsTemplatesByCategory,
  missingTemplateCrudRoles,
  templateFunctionRoles,
} from './gameOpsTemplates';

function bindingFunctionIds(pageSpec: { bindings: PageFunctionBinding[] }): string[] {
  return pageSpec.bindings.map((binding) => binding.functionId);
}

describe('业务模板四类能力分类', () => {
  it('四类分类齐备：玩家查询 / 资源管理 / 补偿操作 / 任务监控', () => {
    expect(gameOpsTemplateCategories.map((c) => c.key)).toEqual([
      'player-query',
      'resource-management',
      'compensation',
      'task-monitoring',
    ]);
    for (const c of gameOpsTemplateCategories) {
      expect(c.label['zh-CN']).toBeTruthy();
      expect(c.label['en-US']).toBeTruthy();
    }
  });

  it('每个模板声明合法能力分类，四类各有一个模板承接', () => {
    const categoryKeys = gameOpsTemplateCategories.map((c) => c.key);
    for (const entry of gameOpsTemplates) {
      expect(entry.categories.length).toBeGreaterThan(0);
      for (const category of entry.categories) {
        expect(categoryKeys).toContain(category);
      }
      // Declaration order is the classification-table order; grouped display does not re-sort
      expect(
        [...entry.categories].sort((a, b) => categoryKeys.indexOf(a) - categoryKeys.indexOf(b)),
      ).toEqual(entry.categories);
    }

    const grouped = gameOpsTemplatesByCategory();
    expect(grouped.map((g) => g.category)).toEqual(categoryKeys);
    for (const group of grouped) {
      expect(group.entries.length).toBeGreaterThan(0);
    }
    // No template dropped in a group: group entries are counted as 'template x number of categories it belongs to'
    expect(grouped.reduce((sum, group) => sum + group.entries.length, 0)).toBe(
      gameOpsTemplates.reduce((sum, entry) => sum + entry.categories.length, 0),
    );
  });
});

describe('业务模板函数绑定', () => {
  it('注册表 functions 与 pageSpec.bindings.functionId 一一对应', () => {
    for (const entry of gameOpsTemplates) {
      const declared = entry.functions.map((fn) => fn.id);
      const bound = bindingFunctionIds(entry.pageSpec);
      expect(new Set(declared).size).toBe(declared.length);
      expect(new Set(declared).size).toBe(bound.length);
      expect([...declared].sort()).toEqual([...bound].sort());
    }
  });

  it('绑定角色合法，每个模板恰好一个列表绑定与一个详情绑定', () => {
    const validRoles = new Set<string>(['list', 'get', 'create', 'update', 'delete', 'action']);
    for (const entry of gameOpsTemplates) {
      for (const fn of entry.functions) {
        expect(validRoles.has(fn.role)).toBe(true);
      }
      const count = (role: string) => entry.functions.filter((fn) => fn.role === role).length;
      expect(count('list')).toBe(1);
      expect(count('get')).toBe(1);
    }
  });

  it('全模板绑定函数 id 全局唯一（避免两个模板绑定同一游戏函数）', () => {
    const all = gameOpsTemplates.flatMap((entry) => entry.functions.map((fn) => fn.id));
    expect(new Set(all).size).toBe(all.length);
  });

  it('CRUD 能力缺口显式可查，与模板真实能力边界一致', () => {
    expect(gameOpsTemplateCrudRoles).toEqual(['create', 'update', 'delete']);
    expect(missingTemplateCrudRoles(gameOpsTemplates[0])).toEqual([]);
    expect(missingTemplateCrudRoles(gameOpsTemplates[1])).toEqual(['delete']);
    expect(missingTemplateCrudRoles(gameOpsTemplates[2])).toEqual(['update', 'delete']);
    expect(missingTemplateCrudRoles(gameOpsTemplates[3])).toEqual(['create', 'update', 'delete']);
    expect(missingTemplateCrudRoles(gameOpsTemplates[4])).toEqual(['update', 'delete']);
  });

  it('每个模板给出能力说明（双语非空），解释不提供的能力', () => {
    for (const entry of gameOpsTemplates) {
      expect(entry.capabilitiesNote['zh-CN'].length).toBeGreaterThan(0);
      expect(entry.capabilitiesNote['en-US'].length).toBeGreaterThan(0);
    }
  });

  it('绑定函数 id 均为小写稳定键（与注册链归一一致）', () => {
    const stableKey = (id: string) => /^[a-z0-9][a-z0-9._-]*$/.test(id);
    for (const entry of gameOpsTemplates) {
      for (const fn of entry.functions) {
        expect(stableKey(fn.id)).toBe(true);
      }
      for (const binding of entry.pageSpec.bindings) {
        expect(stableKey(binding.functionId)).toBe(true);
      }
    }
  });
});

// Shared helper: the template-list column (the D5/D1 capability assertions share it).
const resourceColumns = (entry: (typeof gameOpsTemplates)[number]) =>
  entry.pageSpec.resource?.listView?.columns ?? [];
// Template default presentation (D5) and the detail surface (D1) - all five templates uniformly go through ResourcePageSpec,
// identity column fixed + copyable, leading filter, dangerous-action anchoring, time/unit/enum semantics
// declared by the template config and consumed by the renderer with explicit semantics, not guessed from field names.
describe('业务模板默认呈现（D5）与详情面（D1）', () => {
  const resourceOf = (entry: (typeof gameOpsTemplates)[number]) => {
    if (entry.pageSpec.type !== 'resource') {
      throw new Error(`模板 ${entry.key} 不是 resource 规格`);
    }
    return entry.pageSpec.resource;
  };

  it('每个模板声明身份列（identityKey）且列表有固定可复制列', () => {
    for (const entry of gameOpsTemplates) {
      const res = resourceOf(entry);
      expect(res.listView?.identityKey).toBeTruthy();
      // identity column fixed + copyable: at least one column fixed-left with render='copy'
      const copy = res.listView?.columns.filter((c) => c.render === 'copy');
      expect(copy?.length).toBeGreaterThan(0);
      const fixedCopy = copy?.some((c) => c.fixed === 'left');
      expect(fixedCopy).toBe(true);
    }
  });

  it('每个模板提供可筛选前置查询条件（至少一列 filterable）', () => {
    for (const entry of gameOpsTemplates) {
      const res = resourceOf(entry);
      expect(res.listView?.columns.some((c) => c.filterable)).toBe(true);
    }
  });

  it('每个模板有显式详情面（detailView 字段非空）', () => {
    for (const entry of gameOpsTemplates) {
      const res = resourceOf(entry);
      expect(res.detailView?.fields.length).toBeGreaterThan(0);
    }
  });

  it('定位危险操作：声明的 danger 动作落在列表动作区，破坏性封禁面为 danger', () => {
    for (const entry of gameOpsTemplates) {
      const res = resourceOf(entry);
      // list action area = the visible-action zone (row/batch/toolbar).
      const listDanger = [
        ...(res.listView?.rowActions ?? []),
        ...(res.listView?.batchActions ?? []),
        ...(res.listView?.toolbarActions ?? []),
      ].filter((a) => a.type === 'danger');
      // outside the list area (detail-surface actions, page-level actions) are the 'hidden deep' candidate zone;
      // a delete action is a ConfirmActionSpec (no type field, so it cannot be danger).
      const hiddenDanger = [...(res.detailView?.actions ?? []), ...(res.actions ?? [])].filter(
        (a) => a.type === 'danger',
      );
      // a declared danger action must land in the list action area: no danger may be hidden deep.
      expect(hiddenDanger).toEqual([]);
      // each danger declared in the list is really danger (mutually corroborated with the destructive-ban assertion below).
      expect(listDanger.every((a) => a.type === 'danger')).toBe(true);
    }
    // the destructive-operation surface (ban) is positioned as danger: the ban row action on the player-management template
    const player = resourceOf(gameOpsTemplates.find((e) => e.key === 'player-manage')!);
    expect(player.listView?.rowActions?.some((a) => a.type === 'danger')).toBe(true);
  });

  it('每个模板时间列用 datetime（渲染器标浏览器时区，不靠字段名猜时区）', () => {
    for (const entry of gameOpsTemplates) {
      const res = resourceOf(entry);
      expect(res.listView?.columns.some((c) => c.dataType === 'datetime')).toBe(true);
    }
  });

  it('每个模板状态列用业务枚举标签（enum 列，渲染器着色）', () => {
    for (const entry of gameOpsTemplates) {
      const res = resourceOf(entry);
      expect(res.listView?.columns.some((c) => c.dataType === 'enum' && c.enum?.length)).toBe(true);
    }
  });

  it('数量/金额列单位显式声明（unit、标题单位或币种枚举列），版本/计数列豁免', () => {
    // amount/quantity semantic columns (matched by key or title) must be explicitly marked with a unit, not guessed from the field name;
    // version, count and other dimensionless columns are exempt. an amount unit may be carried by an adjacent currency enum column (the currency varies with the row,
    // a static unit would misrepresent).
    const amountLike = (c: { key: string; title: { 'zh-CN'?: string } }): boolean =>
      /amount|gold|price|qty|quantity|balance|coin|compensat|fee|cost/i.test(c.key) ||
      /[金额金币每人数量总量]/u.test(String(c.title['zh-CN'] ?? ''));
    const hasUnitWord = (title: string): boolean => /[金元个条天小时次份人]/u.test(title);
    for (const entry of gameOpsTemplates) {
      const res = resourceOf(entry);
      const numberCols = res.listView?.columns.filter((c) => c.dataType === 'number') ?? [];
      const currencyCol = res.listView?.columns.find((c) => c.key === 'currency' && c.enum?.length);
      for (const c of numberCols) {
        if (!amountLike(c)) continue;
        const declared =
          Boolean(c.unit) || hasUnitWord(String(c.title['zh-CN'] ?? '')) || Boolean(currencyCol);
        expect(declared).toBe(true);
      }
      // at least one quantity/amount semantic column exists (the templates all have a quantifiable data surface)
      expect(numberCols.length).toBeGreaterThan(0);
    }
  });
});

describe('D5 模板默认呈现', () => {
  it('身份列固定可复制；查询条件与函数契约一致（GUX-017 实测修订）', () => {
    for (const entry of gameOpsTemplates) {
      if (entry.pageSpec.type !== 'resource') continue;
      const list = entry.pageSpec.resource?.listView;
      expect(list).toBeDefined();
      const columns = list?.columns ?? [];
      // the first identity column: fixed-left column + copyable.
      expect(columns[0]).toMatchObject({ fixed: 'left', render: 'copy' });
      // query conditions no longer default to including the identity column: the query-bar condition must be really filterable per the list-function contract,
      // filtered by the list (listView.filters declaration = listQuerySchema = the selectors validation source),
      // when the identity column is not queryable it must not keep a decorative filterable (input-able but ignored by the backend).
      expect(columns[0].filterable).not.toBe(true);
      const filterableKeys = columns.filter((c) => c.filterable).map((c) => c.key);
      expect(filterableKeys.length).toBeGreaterThan(0);
      const declared = (list?.filters ?? []).map((f) => f.key);
      for (const key of filterableKeys) {
        expect(declared).toContain(key);
      }
      // the list binding passes query conditions and pagination params to the list function, which is what makes the query bar really work.
      const binding = entry.pageSpec.bindings?.find((b) => b.id === 'list');
      const targets = binding?.selectors?.input?.assignments.map((a) => a.target) ?? [];
      expect(targets).toContain('/current');
      expect(targets).toContain('/pageSize');
      for (const key of filterableKeys) {
        expect(targets).toContain(`/${key}`);
      }
    }
  });

  it('危险操作位置明确：danger 行操作全部排在行操作末尾', () => {
    for (const entry of gameOpsTemplates) {
      if (entry.pageSpec.type !== 'resource') continue;
      const actions = entry.pageSpec.resource?.listView?.rowActions ?? [];
      const dangerKeys = actions.filter((a) => a.type === 'danger').map((a) => a.key);
      const nonDanger = actions.filter((a) => a.type !== 'danger');
      // danger actions sit last, normal actions first (not interleaved with danger).
      expect(nonDanger.length + dangerKeys.length).toBe(actions.length);
      if (dangerKeys.length > 0) {
        expect(actions.slice(-dangerKeys.length).map((a) => a.key)).toEqual(dangerKeys);
      }
    }
  });

  // D5 wrap-up: the dimensional-column semantics table for the template default presentation. every column explicitly declares a unit (x-field-unit
  // output side, column-level unit), not guessed from the field name; an amount column's unit is carried by an independent currency column explicitly
  // (orderReview.amount -> currency enum). a time column gets a browser-local-timezone label attached by the render side,
  // the title does not hardcode UTC. a status column goes through a business enum label (enum + render:tag).
  const quantityUnits: Record<string, Record<string, { 'zh-CN': string; 'en-US': string }>> = {
    'player-manage': { balanceGold: { 'zh-CN': '金', 'en-US': 'gold' } },
    'ban-management': { durationHours: { 'zh-CN': '小时', 'en-US': 'hours' } },
    'mail-compensation': {
      targetCount: { 'zh-CN': '人', 'en-US': 'people' },
      perAmount: { 'zh-CN': '金', 'en-US': 'gold' },
      totalAmount: { 'zh-CN': '金', 'en-US': 'gold' },
      sentCount: { 'zh-CN': '人', 'en-US': 'people' },
      failedCount: { 'zh-CN': '人', 'en-US': 'people' },
    },
    'activity-config': { currentVersion: { 'zh-CN': '版', 'en-US': 'versions' } },
  };

  it('量纲列显式声明单位、时间列标题不硬编码时区、状态列走枚举标签', () => {
    for (const entry of gameOpsTemplates) {
      if (entry.pageSpec.type !== 'resource') continue;
      const columns = resourceColumns(entry);
      for (const [key, unit] of Object.entries(quantityUnits[entry.key] ?? {})) {
        const col = columns.find((c) => c.key === key);
        expect(col).toBeDefined();
        expect(col?.dataType).toBe('number');
        expect(col?.unit).toEqual(unit);
      }
      for (const col of columns) {
        if (col.dataType === 'datetime') {
          expect(col.title['zh-CN']).not.toMatch(/UTC/);
        }
        if (col.dataType === 'enum' && col.render === 'tag') {
          expect(col.enum?.length ?? 0).toBeGreaterThan(0);
        }
      }
    }
  });

  it('金额列单位由显式币种列承载（orderReview.amount→currency 枚举）', () => {
    const order = gameOpsTemplates.find((e) => e.key === 'order-review');
    const columns = resourceColumns(order!);
    expect(columns.some((c) => c.key === 'amount')).toBe(true);
    const currency = columns.find((c) => c.key === 'currency');
    expect(currency?.dataType).toBe('enum');
    expect(currency?.enum?.map((o) => o.value)).toEqual(['CNY', 'USD']);
  });

  it('保存回读与发布态默认表现一致：JSON 回读不丢失量纲/枚举语义', () => {
    // the mock template PageSpec save->read round-trip (JSON serialize/deserialize); the list column semantics
    // (unit/enum/render) must survive verbatim; the published-state render consumes the same spec with consistent presentation.
    for (const entry of gameOpsTemplates) {
      if (entry.pageSpec.type !== 'resource') continue;
      const saved = JSON.parse(JSON.stringify(entry.pageSpec)) as typeof entry.pageSpec;
      expect(saved.resource?.listView?.columns).toEqual(resourceColumns(entry));
      for (const col of saved.resource?.listView?.columns ?? []) {
        if (col.dataType === 'enum' && col.render === 'tag') {
          expect(col.enum?.length ?? 0).toBeGreaterThan(0);
        }
      }
    }
  });
});
