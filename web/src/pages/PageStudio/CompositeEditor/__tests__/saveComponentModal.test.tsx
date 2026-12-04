/** The save-as-component modal's "update an existing template" channel (V3):
 * 1. the default save-as mode submits POST (key auto-generated with the
 *    custom-- prefix);
 * 2. update mode fetches the list and the dropdown lists only custom
 *    templates (builtin excluded); after picking one the form prefills and
 *    the submit goes PUT /:key with the tree overridden by the current canvas
 *    selection;
 * 3. in update mode, saving with no template picked is intercepted (no PUT,
 *    a warning message shows). */
import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import { App } from 'antd';
import { request } from '@umijs/max';
import SaveComponentModal from '../SaveComponentModal';
import type { PageNode } from '../model';
import type { ComponentTemplateDTO } from '../ComponentLibrary';

const mockedRequest = request as unknown as jest.Mock;

// antd Modal + Select + remote options chains run slow in jsdom; widen the budget (same as componentLibraryPanel)
jest.setTimeout(20000);
const FIND = { timeout: 5000 } as const;

// Name display shares the source with ComponentLibrary (localizedText prefers zh-CN)
const CUSTOM_NAME = '玩家 CRUD';
const BUILTIN_NAME = '内置资源列表';

const customTpl: ComponentTemplateDTO = {
  key: 'crud--player',
  name: { 'zh-CN': '玩家 CRUD', 'en-US': 'Player CRUD' },
  requiredFunctions: ['player.list'],
  tree: [{ id: 'old', type: 'fnTable', props: {} }] as PageNode[],
  builtin: false,
};
const builtinTpl: ComponentTemplateDTO = {
  key: 'resource-manage',
  name: { 'zh-CN': '内置资源列表', 'en-US': 'Builtin resource list' },
  requiredFunctions: [],
  tree: [],
  builtin: true,
};

const modalState = {
  fnIds: ['player.list'],
  selectedNodes: [
    { id: 'n1', type: 'fnTable', props: { functionId: 'player.list', title: '列表' } },
    { id: 'n2', type: 'button', props: { title: '发邮件' } },
  ] as PageNode[],
  paramCandidates: [],
};

function renderModal(onClose = () => undefined, state = modalState) {
  return render(
    <App>
      <SaveComponentModal state={state} onClose={onClose} />
    </App>,
  );
}

function fillName(value: string) {
  fireEvent.change(screen.getByLabelText('组件名称'), { target: { value } });
}

/** The Modal footer confirm button (a two-CJK-char antd button renders space-padded; the regex tolerates the space). */
function clickOk() {
  fireEvent.click(screen.getByRole('button', { name: /保\s*存/ }));
}

beforeEach(() => {
  // Clear call logs accumulated across cases (case 3 asserts "no PUT" and must not see case 2's calls)
  mockedRequest.mockClear();
  mockedRequest.mockImplementation(async (url: string) => {
    if (typeof url === 'string' && url.includes('/api/v1/component-templates')) {
      return { items: [customTpl, builtinTpl] };
    }
    return {};
  });
});

describe('SaveComponentModal 保存方式两模式（V3 更新通道）', () => {
  it('默认另存新模板：POST /component-templates 且 key 自动生成', async () => {
    const onClose = jest.fn();
    renderModal(onClose);
    fillName('新模板');
    clickOk();
    await screen.findByText(/已保存/, undefined, FIND);
    const post = mockedRequest.mock.calls.find(
      (c) => typeof c[1] === 'object' && c[1]?.method === 'POST',
    );
    expect(post?.[0]).toBe('/api/v1/component-templates');
    expect(String(post?.[1]?.data?.key)).toMatch(/^custom--/);
    expect(post?.[1]?.data?.tree).toEqual(modalState.selectedNodes);
    // The default category is the composite-component entry of the canonical taxonomy (aligned with the library's group order)
    expect(post?.[1]?.data?.category).toBe('组合组件');
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('改选分类：提交沿用用户选择（category || 默认 的左侧真值）', async () => {
    renderModal();
    fillName('新模板');
    // category is a Select (initialValue = the composite-component entry, the first Select in the form): re-pick the query-composite entry
    fireEvent.mouseDown(document.querySelector('.ant-select') as HTMLElement);
    const option = await screen.findAllByText('查询组合');
    fireEvent.click(option[option.length - 1]);
    clickOk();
    await screen.findByText(/已保存/, undefined, FIND);
    const post = mockedRequest.mock.calls.find(
      (c) => typeof c[1] === 'object' && c[1]?.method === 'POST',
    );
    expect(post?.[1]?.data?.category).toBe('查询组合');
  });

  it('更新模式：下拉只列自定义模板，选中预填后 PUT /:key 覆盖 tree', async () => {
    renderModal();
    // Let findByRole wait for the initial render to settle (antd Form writes initialValues in an effect;
    // clicking the radio synchronously after render happens before the form store mounts and the mode switch is lost)
    fireEvent.click(await screen.findByRole('radio', { name: '更新已有模板' }, FIND));
    // The target-template dropdown (distinct from the category dropdown: located by the antd Form field id);
    // the Radio switch -> Form.useWatch re-render is async, so wait for the Select to appear first
    const combo = await waitFor(
      () => {
        const el = document.querySelector('#targetKey');
        expect(el).toBeInTheDocument();
        return el as HTMLElement;
      },
      { timeout: 5000 },
    );
    fireEvent.mouseDown(combo);
    const option = await screen.findByText(CUSTOM_NAME, undefined, FIND);
    // builtin templates never appear in the update dropdown
    expect(screen.queryByText(BUILTIN_NAME)).not.toBeInTheDocument();
    fireEvent.click(option);
    // Prefill happens after selection (an async effect); wait for the input to reflect the template's current name
    await waitFor(
      () =>
        expect((screen.getByLabelText('组件名称') as HTMLInputElement).value).toMatch(CUSTOM_NAME),
      { timeout: 5000 },
    );
    clickOk();
    await screen.findByText(/已更新/, undefined, FIND);
    const put = mockedRequest.mock.calls.find(
      (c) => typeof c[1] === 'object' && c[1]?.method === 'PUT',
    );
    expect(put?.[0]).toBe('/api/v1/component-templates/crud--player');
    // The body carries key (the backend Update reuses the CreateRequest binding; key is required)
    expect(put?.[1]?.data?.key).toBe('crud--player');
    // tree/requiredFunctions are overridden by the current canvas selection (not the template's stale tree)
    expect(put?.[1]?.data?.tree).toEqual(modalState.selectedNodes);
    expect(put?.[1]?.data?.requiredFunctions).toEqual(['player.list']);
  });

  it('更新模式未选模板：点保存被拦（无 PUT，出警告）', async () => {
    renderModal();
    fireEvent.click(await screen.findByRole('radio', { name: '更新已有模板' }, FIND));
    fillName('改个名');
    clickOk();
    await screen.findByText('请选择要更新的模板', undefined, FIND);
    expect(mockedRequest.mock.calls.some((c) => c[1]?.method === 'PUT')).toBe(false);
  });

  it('名称为空：点保存被拦（无 POST，出警告）', async () => {
    renderModal();
    clickOk();
    await screen.findByText('请填写组件名称', undefined, FIND);
    expect(mockedRequest.mock.calls.some((c) => c[1]?.method === 'POST')).toBe(false);
  });

  it('参数化候选：渲染勾选组，勾选后 body 携带 params 定义', async () => {
    const withParams = {
      ...modalState,
      paramCandidates: [
        {
          key: 'tb1.title',
          nodeId: 'tb1',
          prop: 'title',
          propLabel: '标题',
          nodeTitle: '玩家列表',
          current: '旧标题',
        },
      ],
    };
    renderModal(undefined, withParams);
    expect(screen.getByText('参数化（勾选后拖入组件时可在弹窗中快速配置）')).toBeInTheDocument();
    const box = screen.getByRole('checkbox', { name: /玩家列表·标题/ });
    fireEvent.click(box);
    fillName('带参模板');
    clickOk();
    await screen.findByText(/已保存/, undefined, FIND);
    const post = mockedRequest.mock.calls.find(
      (c) => typeof c[1] === 'object' && c[1]?.method === 'POST',
    );
    expect(post?.[1]?.data?.params).toEqual([
      {
        key: 'tb1.title',
        label: { 'zh-CN': '玩家列表·标题' },
        nodeId: 'tb1',
        prop: 'title',
        default: '旧标题',
      },
    ]);
  });

  it('保存请求失败：出错误提示且不关闭弹窗', async () => {
    mockedRequest.mockImplementation(async (url: string) => {
      if (typeof url === 'string' && url.includes('/api/v1/component-templates')) {
        return { items: [] };
      }
      return {};
    });
    mockedRequest.mockRejectedValueOnce(new Error('boom')).mockRejectedValueOnce(new Error('boom'));
    const onClose = jest.fn();
    renderModal(onClose);
    fillName('会失败');
    clickOk();
    await screen.findByText('保存失败', undefined, FIND);
    expect(onClose).not.toHaveBeenCalled();
  });

  it('更新模式拉取列表失败：警告 + 下拉空（不阻断表单）', async () => {
    mockedRequest.mockImplementation(async (url: string) => {
      if (typeof url === 'string' && url.includes('/api/v1/component-templates')) {
        throw new Error('boom');
      }
      return {};
    });
    renderModal();
    fireEvent.click(await screen.findByRole('radio', { name: '更新已有模板' }, FIND));
    await screen.findByText('拉取自定义模板失败', undefined, FIND);
    // Fetch failure falls back to an empty list: the dropdown still opens (no crash) and saving stays intercepted by the no-template-picked guard
    expect(screen.queryByRole('option')).toBeNull();
  });

  it('列表响应兼容裸数组与无 items 信封（归一空表）', async () => {
    // The bare-array shape
    mockedRequest.mockImplementation(async () => [customTpl]);
    const { unmount } = renderModal();
    fireEvent.click(await screen.findByRole('radio', { name: '更新已有模板' }, FIND));
    const combo = await waitFor(() => {
      const el = document.querySelector('#targetKey');
      expect(el).toBeInTheDocument();
      return el as HTMLElement;
    }, FIND);
    fireEvent.mouseDown(combo);
    expect(await screen.findByText(CUSTOM_NAME, undefined, FIND)).toBeInTheDocument();
    unmount();

    // Envelope without an items key -> an empty table
    mockedRequest.mockImplementation(async () => ({ foo: 1 }));
    renderModal();
    fireEvent.click(await screen.findByRole('radio', { name: '更新已有模板' }, FIND));
    await waitFor(() => expect(document.querySelector('#targetKey')).toBeInTheDocument(), FIND);
    expect(screen.queryByText(CUSTOM_NAME)).not.toBeInTheDocument();
  });

  it('state 置 null（弹窗关闭）：重置拉取态，重开时重新拉取', async () => {
    const listCalls = () =>
      mockedRequest.mock.calls.filter(
        (c) => typeof c[0] === 'string' && c[0] === '/api/v1/component-templates' && !c[1]?.method,
      ).length;
    const first = renderModal();
    fireEvent.click(await screen.findByRole('radio', { name: '更新已有模板' }, FIND));
    await waitFor(() => expect(document.querySelector('#targetKey')).toBeInTheDocument(), FIND);
    const afterOpen = listCalls();

    // Close: state null (the effect resets customTemplates); reopening re-fetches
    first.rerender(
      <App>
        <SaveComponentModal state={null} onClose={() => undefined} />
      </App>,
    );
    first.rerender(
      <App>
        <SaveComponentModal state={modalState} onClose={() => undefined} />
      </App>,
    );
    fireEvent.click(await screen.findByRole('radio', { name: '更新已有模板' }, FIND));
    await waitFor(() => expect(document.querySelector('#targetKey')).toBeInTheDocument(), FIND);
    await waitFor(() => expect(listCalls()).toBeGreaterThan(afterOpen), FIND);
  });

  it('无依赖函数：摘要文案省略函数段（fns 空侧）', () => {
    renderModal(undefined, { ...modalState, fnIds: [] });
    expect(
      screen.getByText(/包含 2 个节点。保存后在组件库 Tab 拖入任意组合页复用。/),
    ).toBeInTheDocument();
  });
});
