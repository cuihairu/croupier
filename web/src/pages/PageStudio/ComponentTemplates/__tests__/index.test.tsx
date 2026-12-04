/** ComponentTemplates page (T7): a template whose requiredFunctions hits an unbound contract is marked with an 'unbound' Tag on the card (not grayed out, relying on the function tooltip explanation); bound-dependency and no-dependency templates are unmarked.
 * Extra coverage (v8 branch/function gaps):
 * - list load shapes (legacy bare-array shape / missing items degrade / failure-catch message) + refresh button
 * - manual rebuild response missing the regenerated field echoes 0
 * - category sort fallback (localeCompare between uncategorized categories, canonical categories overall first)
 * - stale template 'expired' Tag
 * - preview dialog (title/structure summary treeSummary/interface preview/JSON switch/close and reopen/null tree legacy data)
 * - in-page import-constants dialog linkage (onSaved message+refresh / onCancel close and clear) */
import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App } from 'antd';
import { request } from '@umijs/max';
import ComponentTemplatesPage from '../index';
import { listDescriptors, type FunctionDescriptor } from '@/services/api/functions';

jest.mock('@/services/api/functions', () => ({
  ...jest.requireActual('@/services/api/functions'),
  listDescriptors: jest.fn(),
}));

const mockedList = listDescriptors as jest.Mock;
const mockedRequest = request as unknown as jest.Mock;

// full-page render (PageContainer + component-library fetch), widen the budget
jest.setTimeout(20000);
const FIND = { timeout: 5000 } as const;

const tpl = (key: string, requiredFunctions?: string[]) => ({
  key,
  name: `模板-${key}`,
  tree: [],
  builtin: true,
  requiredFunctions,
});

beforeEach(() => {
  mockedList.mockReset().mockResolvedValue([
    { id: 'player.get', executionState: 'unbound' },
    { id: 'player.list', executionState: 'bound' },
  ] as FunctionDescriptor[]);
  mockedRequest.mockReset().mockImplementation(async (url: string) => {
    if (typeof url === 'string' && url.includes('/api/v1/component-templates')) {
      return {
        items: [tpl('t-unbound', ['player.get']), tpl('t-bound', ['player.list']), tpl('t-plain')],
      };
    }
    return {};
  });
});

describe('ComponentTemplates unbound 标注（T7）', () => {
  it('依赖命中 unbound 契约 → 卡片「未绑定」；bound/无依赖不标注', async () => {
    render(
      <App>
        <ComponentTemplatesPage />
      </App>,
    );
    // the fnById async load completing makes the annotation appear (only templates depending on player.get)
    await waitFor(() => expect(screen.getAllByText('未绑定')).toHaveLength(1), FIND);
    // both dependency cards render (the FormattedMessage mock does not interpolate, {fns} is a literal)
    expect(screen.getAllByText('依赖：{fns}')).toHaveLength(2);
    // bound-dependency and no-dependency cards render normally, unmarked
    expect(screen.getByText('模板-t-plain')).toBeInTheDocument();
    expect(screen.getByText('模板-t-bound')).toBeInTheDocument();
  });

  it('descriptors 拉取失败（空集降级）：卡片正常渲染、无 unbound 标注', async () => {
    mockedList.mockRejectedValue(new Error('boom'));
    render(
      <App>
        <ComponentTemplatesPage />
      </App>,
    );
    expect(await screen.findByText('模板-t-unbound', undefined, FIND)).toBeInTheDocument();
    expect(screen.queryByText('未绑定')).not.toBeInTheDocument();
  });
});

describe('ComponentTemplates 创建入口与分类体系', () => {
  it('「新建组合组件」主按钮 → 跳编辑器并带 createComponent 引导标记', async () => {
    const { history } = await import('@umijs/max');
    (history.push as jest.Mock).mockClear();
    render(
      <App>
        <ComponentTemplatesPage />
      </App>,
    );
    const btn = await screen.findByText('新建组合组件', undefined, FIND);
    btn.click();
    expect(history.push).toHaveBeenCalledWith(
      '/functions/pages/composite-editor?createComponent=1',
    );
    // 'create composite page' is still kept (creates a page, not the main entry)
    expect(screen.getByText('创建组合页')).toBeInTheDocument();
  });

  it('分组按规范分类顺序展示（内置函数/查询/资源 → 组合组件 → 常量），未收录分类排尾', async () => {
    const catTpl = (key: string, category?: string) => ({
      key,
      name: `模板-${key}`,
      tree: [],
      builtin: !category,
      ...(category ? { category } : {}),
    });
    mockedRequest.mockReset().mockImplementation(async (url: string) => {
      if (typeof url === 'string' && url.includes('/api/v1/component-templates')) {
        return {
          items: [
            // feed out-of-order: constants/composite component/uncategorized/built-in kinds, assert the render group order is stable
            catTpl('c-const', '常量'),
            catTpl('c-composite', '组合组件'),
            catTpl('c-other', '自由分类'),
            { ...catTpl('b-fn'), category: '函数组件' },
            { ...catTpl('b-crud'), category: '资源管理' },
            { ...catTpl('b-query'), category: '查询组合' },
          ],
        };
      }
      return {};
    });
    const { container } = render(
      <App>
        <ComponentTemplatesPage />
      </App>,
    );
    await waitFor(() => expect(screen.getByText('模板-c-other')).toBeInTheDocument(), FIND);
    const titles = Array.from(container.querySelectorAll('h5')).map((h) => h.textContent ?? '');
    // the count suffix (0) comes from the groupCount interpolation mock; only compare group-name order
    const order = titles.map((t) => t.replace(/（\d+）$/, ''));
    expect(order).toEqual(['函数组件', '查询组合', '资源管理', '组合组件', '常量', '自由分类']);
  });
});

// ==================== coverage-gap supplement (v8 branch/function) ====================

/** the template fixture for the new cases (overridable fields) */
const pageTpl = (key: string, overrides: Record<string, unknown> = {}) => ({
  key,
  name: `模板-${key}`,
  tree: [],
  builtin: true,
  ...overrides,
});

/** request stub: GET returns fixed items, write requests with a method return an empty object */
function stubTemplates(items: Array<Record<string, unknown>>) {
  mockedRequest
    .mockReset()
    .mockImplementation(async (url: string, init: { method?: string } = {}) => {
      if (init.method) return {};
      if (typeof url === 'string' && url.includes('/api/v1/component-templates')) {
        return { items };
      }
      return {};
    });
}

/** the statistics-list GET request count (component-templates calls without a method) */
const pageGets = () =>
  mockedRequest.mock.calls.filter(
    ([url, init]) =>
      typeof url === 'string' &&
      url.includes('/api/v1/component-templates') &&
      !(init as { method?: string } | undefined)?.method,
  );

describe('列表加载形态与失败（load 兜底分支）', () => {
  it('响应为裸数组（遗留形态）按数组直接渲染', async () => {
    mockedRequest.mockReset().mockResolvedValue([pageTpl('t-arr-a'), pageTpl('t-arr-b')]);
    render(
      <App>
        <ComponentTemplatesPage />
      </App>,
    );
    expect(await screen.findByText('模板-t-arr-a', undefined, FIND)).toBeInTheDocument();
    expect(screen.getByText('模板-t-arr-b')).toBeInTheDocument();
  });

  it('响应缺 items 字段降级为空列表（Empty 兜底）', async () => {
    mockedRequest.mockReset().mockResolvedValue({ total: 0 });
    render(
      <App>
        <ComponentTemplatesPage />
      </App>,
    );
    expect(await screen.findByText(/暂无组件模板/, undefined, FIND)).toBeInTheDocument();
  });

  it('响应体为空（204 形态，resp nullish）按空列表降级', async () => {
    mockedRequest.mockReset().mockResolvedValue(undefined);
    render(
      <App>
        <ComponentTemplatesPage />
      </App>,
    );
    expect(await screen.findByText(/暂无组件模板/, undefined, FIND)).toBeInTheDocument();
  });

  it('加载失败 catch 提示「加载组件模板失败」', async () => {
    mockedRequest.mockReset().mockRejectedValue(new Error('boom'));
    render(
      <App>
        <ComponentTemplatesPage />
      </App>,
    );
    await waitFor(() => expect(screen.getByText('加载组件模板失败')).toBeInTheDocument(), FIND);
  });

  it('顶部刷新按钮（图标按钮）重新拉取列表', async () => {
    stubTemplates([pageTpl('t-reload')]);
    const { container } = render(
      <App>
        <ComponentTemplatesPage />
      </App>,
    );
    await waitFor(() => expect(screen.getByText('模板-t-reload')).toBeInTheDocument(), FIND);
    expect(pageGets()).toHaveLength(1);

    // pure-icon buttons have no accessible name, locate by the icon class
    const reloadBtn = container.querySelector('.anticon-reload')?.closest('button');
    expect(reloadBtn).not.toBeNull();
    fireEvent.click(reloadBtn as HTMLButtonElement);
    await waitFor(() => expect(pageGets()).toHaveLength(2), FIND);
  });
});

describe('手动重建计数字段缺省', () => {
  it('regenerate 响应缺 regenerated 字段 → 回显 0 个契约', async () => {
    stubTemplates([pageTpl('t-regen')]);
    render(
      <App>
        <ComponentTemplatesPage />
      </App>,
    );
    await waitFor(() => expect(screen.getByText('模板-t-regen')).toBeInTheDocument(), FIND);

    fireEvent.click(screen.getByRole('button', { name: /手动重建（兜底）/ }));
    // stubTemplates returns {} for method-carrying requests (POST regenerate) -> count fallback 0
    await waitFor(
      () => expect(screen.getByText('已从 0 个契约重新生成内置组件')).toBeInTheDocument(),
      FIND,
    );
  });
});

describe('分类排序兜底分支', () => {
  it('未收录分类之间按 localeCompare，整体排在全部规范分类之后', async () => {
    const cat = (key: string, category: string) => ({
      key,
      name: `模板-${key}`,
      tree: [],
      builtin: false,
      category,
    });
    // feed out-of-order two uncategorized categories + two canonical categories, forcing the comparator to compare both ways (canonical vs uncategorized)
    stubTemplates([
      cat('c-zeta', 'Zeta类'),
      cat('b-fn', '函数组件'),
      cat('c-alpha', 'Alpha类'),
      cat('b-const', '常量'),
    ]);
    const { container } = render(
      <App>
        <ComponentTemplatesPage />
      </App>,
    );
    await waitFor(() => expect(screen.getByText('模板-c-alpha')).toBeInTheDocument(), FIND);
    const titles = Array.from(container.querySelectorAll('h5')).map((h) => h.textContent ?? '');
    const order = titles.map((t) => t.replace(/（\d+）$/, ''));
    // canonical categories order by CATEGORY_ORDER (function component < constant), uncategorized categories pad after in alpha order
    expect(order).toEqual(['函数组件', '常量', 'Alpha类', 'Zeta类']);
  });
});

describe('模板卡片标注（stale）', () => {
  it('stale 模板渲染「已过期」Tag', async () => {
    stubTemplates([pageTpl('t-stale', { stale: true })]);
    render(
      <App>
        <ComponentTemplatesPage />
      </App>,
    );
    expect(await screen.findByText('已过期', undefined, FIND)).toBeInTheDocument();
  });
});

describe('预览弹窗', () => {
  /** cover all treeSummary branches: functionId / title fallback / no type and no fn nodes */
  const schemaJson = JSON.stringify({
    type: 'object',
    properties: { 阵营: { type: 'string', title: '阵营', enum: ['联盟', '部落'] } },
  });
  const previewTreeNodes = [
    { id: 'n-fn', type: 'fnTable', props: { functionId: 'player.list' } },
    { id: 'n-sf', type: 'staticForm', props: { title: '阵营', staticSchema: schemaJson } },
    // legacy dirty data: missing type -> treeSummary outputs '?'
    { id: 'n-bare', props: {} },
  ];

  it('标题/结构摘要/界面预览，切 JSON 页签展示模板树原文，关闭后可重开', async () => {
    stubTemplates([pageTpl('t-preview', { tree: previewTreeNodes })]);
    render(
      <App>
        <ComponentTemplatesPage />
      </App>,
    );
    await waitFor(() => expect(screen.getByText('模板-t-preview')).toBeInTheDocument(), FIND);

    fireEvent.click(screen.getByRole('button', { name: /预\s*览/ }));
    // the dialog title takes the template name (distinguishing same-text card copy: scope to .ant-modal-title)
    await screen.findByText('模板-t-preview', { selector: '.ant-modal-title' }, FIND);
    // the FormattedMessage mock does not interpolate, the structure-summary text is a literal (treeSummary already evaluated the call)
    expect(screen.getByText('结构：{structure}')).toBeInTheDocument();
    expect(screen.getByText('界面预览')).toBeInTheDocument();
    // the interface-preview tab: after staticForm instantiation a real dropdown renders
    expect(screen.getByRole('combobox')).toBeInTheDocument();

    // switch the JSON tab (Segmented onChange) -> show the raw template-tree JSON
    fireEvent.click(screen.getByText('JSON'));
    await waitFor(() => {
      const pre = document.querySelector('.ant-modal pre');
      expect(pre?.textContent).toContain('"functionId": "player.list"');
      expect(pre?.textContent).toContain('"title": "阵营"');
    }, FIND);

    // the top-right X closes (Modal onCancel -> setPreviewKey(null)) -> can open again
    // the Modal renders in the body portal, must be found from document (repo existing precedent, same form)
    const closeIcon = document.querySelector('.ant-modal-close') as HTMLElement | null;
    expect(closeIcon).not.toBeNull();
    fireEvent.click(closeIcon as HTMLElement);
    fireEvent.click(screen.getByRole('button', { name: /预\s*览/ }));
    await screen.findByText('模板-t-preview', { selector: '.ant-modal-title' }, FIND);
  });

  it('tree 为 null 的遗留模板可预览（非数组守卫 + JSON 页为 null，不崩溃）', async () => {
    stubTemplates([pageTpl('t-null-tree', { tree: null })]);
    render(
      <App>
        <ComponentTemplatesPage />
      </App>,
    );
    await waitFor(() => expect(screen.getByText('模板-t-null-tree')).toBeInTheDocument(), FIND);

    fireEvent.click(screen.getByRole('button', { name: /预\s*览/ }));
    await screen.findByText('模板-t-null-tree', { selector: '.ant-modal-title' }, FIND);
    expect(screen.getByText('结构：{structure}')).toBeInTheDocument();

    fireEvent.click(screen.getByText('JSON'));
    await waitFor(
      () => expect(document.querySelector('.ant-modal pre')?.textContent).toContain('null'),
      FIND,
    );
  });
});

describe('导入常量弹窗（页内联动）', () => {
  /** open the in-page import-constants dialog and wait for the upload control to be ready */
  async function openImportModal() {
    fireEvent.click(screen.getByRole('button', { name: /导入常量/ }));
    await waitFor(() => expect(document.querySelector('input[type=file]')).not.toBeNull(), FIND);
    return document.querySelector('input[type=file]') as HTMLInputElement;
  }

  it('打开 → 上传 JSON → 全部保存：onSaved 提示并重新拉取列表', async () => {
    const posts: Array<Record<string, unknown>> = [];
    mockedRequest
      .mockReset()
      .mockImplementation(
        async (url: string, init: { method?: string; data?: Record<string, unknown> } = {}) => {
          if (init.method === 'POST' && url.includes('/api/v1/component-templates')) {
            posts.push(init.data ?? {});
            return {};
          }
          if (typeof url === 'string' && url.includes('/api/v1/component-templates')) {
            return { items: [pageTpl('t-import')] };
          }
          return {};
        },
      );
    render(
      <App>
        <ComponentTemplatesPage />
      </App>,
    );
    await waitFor(() => expect(screen.getByText('模板-t-import')).toBeInTheDocument(), FIND);
    expect(pageGets()).toHaveLength(1);

    const fileInput = await openImportModal();
    fireEvent.change(fileInput, {
      target: {
        files: [
          new File(['{"阵营":["联盟","部落"],"稀有度":["传说"]}'], 'consts.json', {
            type: 'application/json',
          }),
        ],
      },
    });
    const saveBtn = await screen.findByRole('button', { name: /全部保存（2 个组件）/ }, FIND);
    fireEvent.click(saveBtn);

    // the page onSaved callback: success hint + reload (GET count +1)
    await waitFor(
      () =>
        expect(
          screen.getByText('常量模板已保存——组合页编辑器组件库中可拖入使用'),
        ).toBeInTheDocument(),
      FIND,
    );
    await waitFor(() => expect(pageGets()).toHaveLength(2), FIND);
    // each constant posts independently, key prefix consts--
    expect(posts).toHaveLength(2);
    expect(String(posts[0]?.key)).toMatch(/^consts--/);
  });

  it('取消：onCancel 关闭弹窗，重开后弹窗内状态已清空', async () => {
    stubTemplates([pageTpl('t-cancel')]);
    render(
      <App>
        <ComponentTemplatesPage />
      </App>,
    );
    await waitFor(() => expect(screen.getByText('模板-t-cancel')).toBeInTheDocument(), FIND);

    const fileInput = await openImportModal();
    fireEvent.change(fileInput, {
      target: {
        files: [new File(['{"阵营":["联盟"]}'], 'consts.json', { type: 'application/json' })],
      },
    });
    expect(
      await screen.findByRole('button', { name: /全部保存（1 个组件）/ }, FIND),
    ).toBeInTheDocument();

    // the dialog footer cancel -> dialog-internal reset + the page onCancel (importOpen closes)
    fireEvent.click(screen.getByRole('button', { name: /取\s*消/ }));
    // reopen: the save count resetting to zero proves the cancel chain (reset + onCancel) fully ran
    fireEvent.click(screen.getByRole('button', { name: /导入常量/ }));
    expect(
      await screen.findByRole('button', { name: /全部保存（0 个组件）/ }, FIND),
    ).toBeInTheDocument();
  });
});
