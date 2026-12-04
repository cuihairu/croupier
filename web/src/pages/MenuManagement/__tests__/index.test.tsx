import { configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App, ConfigProvider } from 'antd';
import { useAccess } from '@umijs/max';
import MenuManagementPage from '../index';
import { listPageDrafts } from '@/services/api/pages';
import type { PageSpecDraftSummary } from '@/types/dashboard';
import { createMenu, deleteMenu, listMenus, updateMenu, updateMenuSort } from '@/services/api/menu';

jest.mock('@/services/api/menu', () => ({
  createMenu: jest.fn(),
  deleteMenu: jest.fn(),
  listMenus: jest.fn(),
  updateMenu: jest.fn(),
  updateMenuSort: jest.fn(),
}));

jest.mock('@/services/api/pages', () => ({
  listPageDrafts: jest.fn(),
}));

jest.mock('@umijs/max', () => ({
  useAccess: jest.fn(),
  // same semantics as tests/setupTests.jsx: returns defaultMessage + {placeholder} interpolation;
  // extra provides locale (needed by localizedText rendering, a real intl always carries it)
  useIntl: () => ({
    locale: 'zh-CN',
    formatMessage: ({ defaultMessage }, values) =>
      Object.entries(values || {}).reduce(
        (msg: string, [key, val]) => msg.split(`{${key}}`).join(String(val)),
        defaultMessage,
      ),
  }),
  // used for the edit-page jump (created inline in the factory, to avoid TDZ)
  history: { push: jest.fn() },
}));

const umiMock = jest.requireMock('@umijs/max') as { history: { push: jest.Mock } };

const mockedAccess = useAccess as jest.MockedFunction<typeof useAccess>;
const mockedListMenus = listMenus as jest.MockedFunction<typeof listMenus>;
const mockedCreateMenu = createMenu as jest.MockedFunction<typeof createMenu>;
const mockedUpdateMenu = updateMenu as jest.MockedFunction<typeof updateMenu>;
const mockedDeleteMenu = deleteMenu as jest.MockedFunction<typeof deleteMenu>;
const mockedUpdateMenuSort = updateMenuSort as jest.MockedFunction<typeof updateMenuSort>;
const mockedListPageDrafts = listPageDrafts as jest.MockedFunction<typeof listPageDrafts>;

const treeItems = [
  {
    id: 1,
    parentId: null,
    menuKey: 'resource',
    labels: { 'zh-CN': '资源管理' },
    icon: 'DatabaseOutlined',
    sortOrder: 1,
    permission: 'resource:read',
    isVisible: true,
    children: [
      {
        id: 2,
        parentId: 1,
        menuKey: 'player',
        labels: { 'zh-CN': '玩家管理' },
        sortOrder: 1,
        isVisible: true,
        children: [],
      },
    ],
  },
  {
    id: 3,
    parentId: null,
    menuKey: 'secret',
    labels: { 'zh-CN': '机密' },
    sortOrder: 2,
    isVisible: false,
    children: [],
  },
];

const renderPage = () =>
  render(
    <App>
      <ConfigProvider button={{ autoInsertSpace: false }}>
        <MenuManagementPage />
      </ConfigProvider>
    </App>,
  );

// the full-suite parallel/serial combination runs the machine hot; 20s timed out twice consecutively when run alone (2.5s/case),
// same kind of slow machine as CI, relaxed to 30s, matching the other heavy page suites
jest.setTimeout(30000);

// MenuForm.tsx L149 labels validator branch registry (the two v8 coverage wings zeroed):
// per-case evidence — (1) the undefined side of `value ?? {}` is executed by the empty-submit-required case
// (the error message comes only from that validator, the probe verified it); the object side is executed by the fill/backfill cases;
// (2) the string side of `(v ?? '')` is executed by every submit path, the nullish side is UI-unreachable
// (the LocalizedTextEditor typing always produces a string, see its L80 `[locale]: text`).
// both wings are really reached by real cases yet zeroed — a v8 block-level attribution artifact of `??` (the nullish check
// produces no separate coverage block), not a real gap.
//
// index.tsx L104 `values.parentId ?? 0` right wing registered as constructively unreachable: the create chain
// MenuForm initialValues `presetParentId ?? 0` (L103) always has a value, the edit chain
// `editing.parentId ?? 0` (L94) is already normalized, TreeSelect allowClear={false} cannot be cleared —
// so by the time the submit payload is constructed values.parentId is always a number, the right wing is just depth defense.

/** jsdom does not implement DragEvent: RTL falls back to Event, clientY/clientX are lost, and rc-tree's "top half of a top-level node" decision needs real coordinates — adding a minimal implementation. */
class TestDragEvent extends Event {
  dataTransfer: DataTransfer | null = null;
  clientX = 0;
  clientY = 0;
  constructor(type: string, init: DragEventInit = {}) {
    super(type, init);
    this.clientX = init.clientX ?? 0;
    this.clientY = init.clientY ?? 0;
    this.dataTransfer = init.dataTransfer ?? null;
  }
}

beforeAll(() => {
  if (typeof window.DragEvent !== 'function') {
    Object.defineProperty(window, 'DragEvent', {
      value: TestDragEvent,
      configurable: true,
      writable: true,
    });
  }
  configure({ asyncUtilTimeout: 8000 });
});

beforeEach(() => {
  jest.clearAllMocks();
  mockedAccess.mockReturnValue({ canMenuManage: true } as never);
  mockedListMenus.mockResolvedValue(treeItems as never);
  mockedListPageDrafts.mockResolvedValue({
    items: [],
    total: 0,
    page: 1,
    pageSize: 200,
  } as never);
});

describe('MenuManagement page', () => {
  it('加载并渲染菜单树（含层级、权限标记、隐藏标记）', async () => {
    renderPage();
    expect(mockedListMenus).toHaveBeenCalled();
    // AUD-032: the mounted-page mapping fetches by the named constant (aligned with the server cap), no bare magic numbers
    expect(mockedListPageDrafts).toHaveBeenCalledWith({ pageSize: 200 });
    expect(await screen.findByText('资源管理')).toBeInTheDocument();
    expect(screen.getByText('玩家管理')).toBeInTheDocument();
    expect(screen.getByText('resource:read')).toBeInTheDocument();
    expect(screen.getByText('隐藏')).toBeInTheDocument();
    // the menuKey Tag (exact match, to avoid hitting the permission Tag "resource:read")
    expect(screen.getByText('resource')).toBeInTheDocument();
  });

  it('无管理权限时不渲染操作按钮与新建入口', async () => {
    mockedAccess.mockReturnValue({} as never);
    renderPage();
    await screen.findByText('资源管理');
    expect(screen.queryByText('新建菜单')).not.toBeInTheDocument();
    expect(screen.queryByText('编辑')).not.toBeInTheDocument();
    expect(screen.queryByText('删除')).not.toBeInTheDocument();
  });

  it('空菜单渲染空态', async () => {
    mockedListMenus.mockResolvedValue([] as never);
    renderPage();
    expect(await screen.findByText('暂无菜单，点击「新建菜单」创建第一个菜单')).toBeInTheDocument();
  });

  it('新建菜单：打开弹窗、必填校验、提交调用 createMenu', async () => {
    mockedCreateMenu.mockResolvedValue(treeItems[0] as never);
    renderPage();
    await screen.findByText('资源管理');

    fireEvent.click(screen.getByRole('button', { name: /新建菜单/ }));
    const modal = await screen.findByRole('dialog');
    expect(within(modal).getByLabelText(/菜单标识/)).toBeInTheDocument();

    // trigger submit directly: menuKey/labels validation fails, the dialog does not close
    fireEvent.click(within(modal).getByRole('button', { name: /确\s*定/ }));
    await waitFor(() => {
      expect(mockedCreateMenu).not.toHaveBeenCalled();
    });

    // after filling menuKey + labels, submit succeeds
    const keyInput = within(modal).getByLabelText(/菜单标识/);
    fireEvent.change(keyInput, { target: { value: 'analytics' } });
    const nameInput = within(modal).getByPlaceholderText('请输入菜单名称');
    fireEvent.change(nameInput, { target: { value: '数据分析' } });
    fireEvent.click(within(modal).getByRole('button', { name: /确\s*定/ }));

    await waitFor(() => {
      expect(mockedCreateMenu).toHaveBeenCalledWith(
        expect.objectContaining({
          menuKey: 'analytics',
          labels: expect.objectContaining({ 'zh-CN': '数据分析' }),
          parentId: 0,
          isVisible: true,
        }),
      );
    });
    await waitFor(() => {
      expect(mockedListMenus).toHaveBeenCalledTimes(2);
    });
  });

  it('编辑菜单：预填当前值并调用 updateMenu', async () => {
    mockedUpdateMenu.mockResolvedValue(treeItems[0] as never);
    renderPage();
    await screen.findByText('资源管理');

    // the edit button on a tree node (the first one)
    const editButtons = await screen.findAllByRole('button', { name: /编\s*辑/ });
    fireEvent.click(editButtons[0]);

    const modal = await screen.findByRole('dialog');
    const keyInput = within(modal).getByLabelText(/菜单标识/) as HTMLInputElement;
    expect(keyInput.value).toBe('resource');

    fireEvent.change(keyInput, { target: { value: 'resource2' } });
    fireEvent.click(within(modal).getByRole('button', { name: /确\s*定/ }));

    await waitFor(() => {
      expect(mockedUpdateMenu).toHaveBeenCalledWith(
        1,
        expect.objectContaining({
          menuKey: 'resource2',
          // a top-level menu parentId=null: MenuForm initialValues `editing.parentId ?? 0`
          // is already normalized to 0, the payload must land 0, not null (guarding against a normalization-chain regression)
          parentId: 0,
          permission: 'resource:read',
        }),
      );
    });
  });

  it('删除菜单：Popconfirm 二次确认后调用 deleteMenu', async () => {
    mockedDeleteMenu.mockResolvedValue(undefined as never);
    renderPage();
    await screen.findByText('资源管理');

    const deleteButtons = await screen.findAllByRole('button', { name: /删\s*除/ });
    fireEvent.click(deleteButtons[0]);

    // Popconfirm confirm
    const popover = document.querySelector('.ant-popover');
    expect(popover).not.toBeNull();
    const okButton = within(popover as HTMLElement).getByRole('button', { name: /确\s*定|OK/ });
    fireEvent.click(okButton);

    await waitFor(() => {
      expect(mockedDeleteMenu).toHaveBeenCalledWith(1);
    });
    await waitFor(() => {
      expect(mockedListMenus).toHaveBeenCalledTimes(2);
    });
  });

  it('列表加载失败时渲染空态且不崩溃（错误提示由全局拦截器负责）', async () => {
    mockedListMenus.mockRejectedValue(new Error('boom') as never);
    renderPage();
    await waitFor(() => {
      expect(mockedListMenus).toHaveBeenCalled();
    });
    expect(await screen.findByText('暂无菜单，点击「新建菜单」创建第一个菜单')).toBeInTheDocument();
  });

  /** jsdom does not implement DragEvent/DataTransfer: build the minimal stub the rc-tree drag chain needs. */
  const makeDataTransfer = (): DataTransfer =>
    ({
      dropEffect: 'move',
      effectAllowed: 'move',
      files: [],
      items: [],
      types: [],
      setData: jest.fn(),
      getData: jest.fn(() => ''),
      clearData: jest.fn(),
      setDragImage: jest.fn(),
      // jsdom has no full DataTransferItemList/FileList implementation; only satisfying the members the tested chain uses
    }) as unknown as DataTransfer;

  /** locate the tree-node row (.ant-tree-treenode) that owns a visible title */
  const rowOf = (label: string): HTMLElement => {
    const row = screen.getByText(label).closest('.ant-tree-treenode');
    expect(row).not.toBeNull();
    return row as HTMLElement;
  };

  /** simulate the three antd Tree drag events: dragStart (the dragged row) → dragEnter/drop (the target row). Under jsdom rect/coords are all 0, so rc-tree normalizes the drop to "drop inside the target" (dropToGap=false → position='inside'), exactly matching a cross-parent move semantics. */
  const dragNodeOnto = (dragLabel: string, dropLabel: string) => {
    const dataTransfer = makeDataTransfer();
    fireEvent.dragStart(rowOf(dragLabel), { dataTransfer });
    fireEvent.dragEnter(rowOf(dropLabel), { dataTransfer });
    fireEvent.drop(rowOf(dropLabel), { dataTransfer });
  };

  it('拖拽跨父移动：先改父级再改排序并提示成功（handleMove 成功路径）', async () => {
    mockedUpdateMenu.mockResolvedValue(treeItems[0] as never);
    mockedUpdateMenuSort.mockResolvedValue(treeItems[0] as never);
    renderPage();
    await screen.findByText('资源管理');

    // secret(3) dragged into resource-management(1): a cross-parent move → updateMenu(parentId=1) + updateMenuSort (1-based order)
    dragNodeOnto('机密', '资源管理');

    await waitFor(() => {
      expect(mockedUpdateMenu).toHaveBeenCalledWith(3, { parentId: 1 });
    });
    await waitFor(() => {
      expect(mockedUpdateMenuSort).toHaveBeenCalledWith(3, 2);
    });
    expect(await screen.findByText('菜单排序已更新')).toBeInTheDocument();
    // the finally still refreshes the list
    await waitFor(() => {
      expect(mockedListMenus).toHaveBeenCalledTimes(2);
    });
  });

  it('拖拽移动失败：提示排序更新失败并仍刷新列表（handleMove catch 路径）', async () => {
    mockedUpdateMenu.mockResolvedValue(undefined as never);
    mockedUpdateMenuSort.mockRejectedValue(new Error('sort conflict') as never);
    renderPage();
    await screen.findByText('资源管理');

    dragNodeOnto('机密', '资源管理');

    expect(await screen.findByText('菜单排序更新失败')).toBeInTheDocument();
    await waitFor(() => {
      expect(mockedListMenus).toHaveBeenCalledTimes(2);
    });
  });

  it('新建子菜单：树节点入口打开弹窗、预填父级，提交 parentId 指向该节点', async () => {
    mockedCreateMenu.mockResolvedValue(treeItems[0] as never);
    renderPage();
    await screen.findByText('资源管理');

    // the first "add child menu" button belongs to the resource-management(id=1) node
    const addChildButtons = await screen.findAllByRole('button', { name: /加子菜单/ });
    fireEvent.click(addChildButtons[0]);

    const modal = await screen.findByRole('dialog');
    // the dialog is in create state (not edit), the parent-menu TreeSelect prefills "resource management (resource)"
    expect(within(modal).getByText('新建菜单')).toBeInTheDocument();
    expect(await within(modal).findByText('资源管理 (resource)')).toBeInTheDocument();

    fireEvent.change(within(modal).getByLabelText(/菜单标识/), { target: { value: 'analytics2' } });
    fireEvent.change(within(modal).getByPlaceholderText('请输入菜单名称'), {
      target: { value: '子菜单' },
    });
    // clear the sort input: the form value becomes undefined → the submit payload falls back via ?? 0
    fireEvent.change(within(modal).getByRole('spinbutton'), { target: { value: '' } });
    fireEvent.click(within(modal).getByRole('button', { name: /确\s*定/ }));

    await waitFor(() => {
      expect(mockedCreateMenu).toHaveBeenCalledWith(
        expect.objectContaining({ menuKey: 'analytics2', parentId: 1, sortOrder: 0 }),
      );
    });
  });

  it('提交失败：服务端报错时保持弹窗开启供修正、不刷新列表（handleSubmit catch）', async () => {
    mockedCreateMenu.mockRejectedValue(new Error('duplicate menu key') as never);
    renderPage();
    await screen.findByText('资源管理');

    fireEvent.click(screen.getByRole('button', { name: /新建菜单/ }));
    const modal = await screen.findByRole('dialog');
    fireEvent.change(within(modal).getByLabelText(/菜单标识/), { target: { value: 'dup' } });
    fireEvent.change(within(modal).getByPlaceholderText('请输入菜单名称'), {
      target: { value: '重名菜单' },
    });
    fireEvent.click(within(modal).getByRole('button', { name: /确\s*定/ }));

    await waitFor(() => {
      expect(mockedCreateMenu).toHaveBeenCalledTimes(1);
    });
    // onSubmit returns false: the dialog stays open (fields correctable), and load is not triggered
    expect(within(screen.getByRole('dialog')).getByLabelText(/菜单标识/)).toBeInTheDocument();
    expect(mockedListMenus).toHaveBeenCalledTimes(1);
  });

  it('名称仅空白时 labels 校验拦截：提示必填且不调用 createMenu（validator trim 兜底）', async () => {
    renderPage();
    await screen.findByText('资源管理');

    fireEvent.click(screen.getByRole('button', { name: /新建菜单/ }));
    const modal = await screen.findByRole('dialog');
    fireEvent.change(within(modal).getByLabelText(/菜单标识/), { target: { value: 'blank' } });
    // a name of only whitespace: LocalizedTextEditor stores { 'zh-CN': '   ' },
    // the validator rejects it by judging emptiness after trim
    fireEvent.change(within(modal).getByPlaceholderText('请输入菜单名称'), {
      target: { value: '   ' },
    });
    fireEvent.click(within(modal).getByRole('button', { name: /确\s*定/ }));

    expect(await screen.findByText('至少填写一个语言的名称')).toBeInTheDocument();
    expect(mockedCreateMenu).not.toHaveBeenCalled();
    expect(mockedListMenus).toHaveBeenCalledTimes(1);
  });

  it('useAccess 返回 undefined 时按无权限处理（access || {} 兜底）', async () => {
    mockedAccess.mockReturnValue(undefined as never);
    renderPage();
    await screen.findByText('资源管理');
    expect(screen.queryByRole('button', { name: /新建菜单/ })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /编\s*辑/ })).not.toBeInTheDocument();
  });

  /** the page draft summary (defaults to attaching to resource management, id=1) */
  const draftOf = (overrides: Partial<PageSpecDraftSummary> = {}): PageSpecDraftSummary => ({
    pageKey: 'players',
    type: 'resource',
    title: { 'zh-CN': '玩家页面' },
    category: { key: 'resource' },
    menuId: 1,
    status: 'draft',
    draftRevision: 1,
    updatedAt: '2026-09-20T00:00:00Z',
    ...overrides,
  });

  it('页面草稿挂载：menuId>0 渲染菜单页叶子，点击「编辑页面」跳编辑器', async () => {
    const noTitle = draftOf({ pageKey: 'no-title', menuId: 3 });
    Reflect.deleteProperty(noTitle, 'title');
    mockedListPageDrafts.mockResolvedValue({
      items: [
        draftOf(),
        draftOf({ pageKey: 'zero-menu', menuId: 0 }),
        draftOf({ pageKey: 'null-menu', menuId: null }),
        noTitle,
      ],
      total: 4,
      page: 1,
      pageSize: 200,
    } as never);

    renderPage();
    await screen.findByText('玩家页面');

    const editBtns = await screen.findAllByRole('button', { name: /编辑页面/ });
    expect(editBtns).toHaveLength(2);
    fireEvent.click(editBtns[0]);
    expect(umiMock.history.push).toHaveBeenCalledWith('/functions/pages?focus=players');
  });

  it('拖拽到顶级空隙：parentId=null 以 0 兜底提交 updateMenu', async () => {
    mockedUpdateMenu.mockResolvedValue(treeItems[0] as never);
    mockedUpdateMenuSort.mockResolvedValue(treeItems[0] as never);
    renderPage();
    await screen.findByText('资源管理');

    // clientY=-1 makes rc-tree hit the "top half of the first top-level node" → dropPosition=-1 (gap/top-level)
    const dataTransfer = makeDataTransfer();
    const evt = { dataTransfer, clientY: -1 };
    fireEvent.dragStart(rowOf('玩家管理'), evt);
    fireEvent.dragEnter(rowOf('资源管理'), evt);
    fireEvent.drop(rowOf('资源管理'), evt);

    await waitFor(() => {
      expect(mockedUpdateMenu).toHaveBeenCalledWith(2, { parentId: 0 });
    });
    expect(await screen.findByText('菜单排序已更新')).toBeInTheDocument();
  });
});
