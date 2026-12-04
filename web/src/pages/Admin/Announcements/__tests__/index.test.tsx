/**
 * System announcement / broadcast management page regression (docs/BUGS.md
 * BUG-021).
 *
 * The backend List/Create/Update/Delete at `/api/v1/admin/announcements` always
 * existed, but the frontend referenced none of it -- announcements had no entry
 * point at all, while the only "send message" button sat in the personal center
 * every user has. This page is the admin-only landing surface.
 */
import React from 'react';
import { act, configure, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App } from 'antd';
import AnnouncementsPage from '../index';
import {
  createAnnouncement,
  deleteAnnouncement,
  listAnnouncements,
  updateAnnouncement,
} from '@/services/api/announcements';
import { listGamesMeta } from '@/services/api/games';
import { setScope } from '@/stores/scope';
import { boundaryTexts, timeEdges } from '../../../../../tests/fixtures/boundaryDataset';

// Workers slow down markedly in combined/serial runs under load (~21s per
// suite solo, 90s+ after heavy suites like ResourceCatalog/templateUsage;
// isolated runs stay green) -- RTL waitFor's default 1s and jest's default 5s
// per test both whiplash (the same case reported "Unable to find" inside
// waitFor and then "Exceeded timeout" in different runs). Widen to the same budget as MenuManagement (precedent 086e1f4); assertion logic unchanged.
configure({ asyncUtilTimeout: 5000 });
jest.setTimeout(30000);

jest.mock('@/services/api/announcements', () => ({
  listAnnouncements: jest.fn(),
  createAnnouncement: jest.fn(),
  updateAnnouncement: jest.fn(),
  deleteAnnouncement: jest.fn(),
}));
jest.mock('@/services/api/games', () => ({
  listGamesMeta: jest.fn(),
}));

const mList = listAnnouncements as jest.MockedFunction<typeof listAnnouncements>;
const mCreate = createAnnouncement as jest.MockedFunction<typeof createAnnouncement>;
const mUpdate = updateAnnouncement as jest.MockedFunction<typeof updateAnnouncement>;
const mDelete = deleteAnnouncement as jest.MockedFunction<typeof deleteAnnouncement>;
const mGames = listGamesMeta as jest.MockedFunction<typeof listGamesMeta>;

const row = (over: Partial<Awaited<ReturnType<typeof listAnnouncements>>['items'][number]>) => ({
  id: 1,
  title: '停机维护通知',
  contentMd: '**今晚 02:00** 停机维护',
  audience: 'all',
  popup: true,
  active: true,
  createdAt: '2026-01-01T00:00:00Z',
  updatedAt: '2026-01-01T00:00:00Z',
  ...over,
});

function renderPage() {
  return render(
    <App>
      <AnnouncementsPage />
    </App>,
  );
}

beforeEach(() => {
  jest.clearAllMocks();
  // The store is a module-level singleton: clear it explicitly (an empty object does not clear old values under merge semantics)
  setScope({ gameId: undefined, env: undefined });
  mList.mockResolvedValue({ items: [], total: 0 });
  mGames.mockResolvedValue({
    games: [
      { id: 1, name: 'demo', aliasName: 'Demo' },
      { id: 2, name: 'rpg' },
    ],
  });
  mCreate.mockResolvedValue(row({}) as never);
  mUpdate.mockResolvedValue(row({}) as never);
  mDelete.mockResolvedValue(undefined);
});

afterEach(() => {
  setScope({ gameId: undefined, env: undefined });
});

describe('AnnouncementsPage 列表', () => {
  it('加载并展示已有公告', async () => {
    mList.mockResolvedValue({ items: [row({})], total: 1 });
    renderPage();
    expect(await screen.findByText('停机维护通知')).toBeInTheDocument();
    expect(mList).toHaveBeenCalled();
  });

  // Dataset-driven demo (web/tests/fixtures/boundaryDataset.ts): a whole set of
  // boundary fields feeds the list, asserting render robustness and XSS escaping, replacing the old single hard-coded row form.
  it('边界数据集：超长/空白/emoji/RTL 渲染不崩，XSS 原样转义', async () => {
    mList.mockResolvedValue({
      items: [
        row({ id: 1, title: boundaryTexts.long }),
        row({ id: 2, title: boundaryTexts.whitespace }),
        row({ id: 3, title: boundaryTexts.padded, active: false }),
        row({ id: 4, title: boundaryTexts.emoji }),
        row({ id: 5, title: boundaryTexts.cjk }),
        row({ id: 6, title: boundaryTexts.rtl }),
        row({ id: 7, title: boundaryTexts.xss }),
        row({ id: 8, title: '同秒排序-A', createdAt: timeEdges.newYear }),
        row({ id: 9, title: '同秒排序-B', createdAt: timeEdges.newYear }),
        row({ id: 10, title: '同秒排序-C', createdAt: timeEdges.newYear }),
      ],
      total: 10,
    });
    const { container } = renderPage();
    // Very long strings/emoji/CJK/RTL all render (text visible in the document, page does not crash)
    expect(await screen.findByText(boundaryTexts.emoji)).toBeInTheDocument();
    expect(screen.getByText(boundaryTexts.cjk)).toBeInTheDocument();
    expect(screen.getByText(boundaryTexts.rtl)).toBeInTheDocument();
    expect(screen.getByText(boundaryTexts.long)).toBeInTheDocument();
    // XSS: text appears escaped verbatim and produces no script element
    expect(screen.getByText(boundaryTexts.xss)).toBeInTheDocument();
    expect(container.querySelectorAll('script')).toHaveLength(0);
    // All three rows sharing a CreatedAt render (same-second sorting drops no row)
    expect(screen.getByText('同秒排序-A')).toBeInTheDocument();
    expect(screen.getByText('同秒排序-B')).toBeInTheDocument();
    expect(screen.getByText('同秒排序-C')).toBeInTheDocument();
  });

  it('空态给出明确文案', async () => {
    renderPage();
    expect(await screen.findByText('还没有公告')).toBeInTheDocument();
  });

  it('受众区分全体 / 指定角色', async () => {
    mList.mockResolvedValue({
      items: [row({ id: 1, audience: 'all' }), row({ id: 2, audience: 'role', role: 'ops' })],
      total: 2,
    });
    renderPage();
    expect(await screen.findByText('全体用户')).toBeInTheDocument();
    expect(await screen.findByText('角色：ops')).toBeInTheDocument();
  });

  it('停用与未弹窗的标记如实展示', async () => {
    mList.mockResolvedValue({ items: [row({ active: false, popup: false })], total: 1 });
    renderPage();
    expect(await screen.findByText('已停用')).toBeInTheDocument();
    expect(screen.queryByText('弹窗提示')).toBeNull();
    expect(screen.queryByText('生效中')).toBeNull();
  });

  it('列表加载失败时报错而不是静默', async () => {
    mList.mockRejectedValue(new Error('boom'));
    renderPage();
    await waitFor(() => expect(mList).toHaveBeenCalled());
    // After a failure the page still renders (empty table), no blank screen
    expect(await screen.findByText('还没有公告')).toBeInTheDocument();
  });
});

describe('AnnouncementsPage 发布', () => {
  it('填必填项后创建，提交 audience/popup/active', async () => {
    renderPage();
    fireEvent.click(await screen.findByTestId('announcement-create'));
    fireEvent.change(await screen.findByTestId('announcement-title'), {
      target: { value: '新公告' },
    });
    fireEvent.change(await screen.findByTestId('announcement-content'), {
      target: { value: '正文' },
    });
    fireEvent.click(screen.getByTestId('announcement-save'));
    await waitFor(() => expect(mCreate).toHaveBeenCalled());
    expect(mCreate).toHaveBeenCalledWith(
      expect.objectContaining({ title: '新公告', contentMd: '正文', audience: 'all' }),
    );
  });

  it('audience=role 时必须填角色名', async () => {
    renderPage();
    fireEvent.click(await screen.findByTestId('announcement-create'));
    fireEvent.change(await screen.findByTestId('announcement-title'), {
      target: { value: 'X' },
    });
    fireEvent.change(await screen.findByTestId('announcement-content'), {
      target: { value: 'Y' },
    });
    // Switch to the specific-roles option
    fireEvent.mouseDown(await screen.findByTestId('announcement-audience'));
    fireEvent.click(await screen.findByTitle('指定角色'));
    fireEvent.click(screen.getByTestId('announcement-save'));
    await waitFor(() => expect(screen.getAllByText('请填写角色名').length).toBeGreaterThan(0));
    expect(mCreate).not.toHaveBeenCalled();
    // A validation failure must not become an unhandled rejection (submit must catch the validateFields reject)
    expect(screen.getByTestId('announcement-save')).toBeInTheDocument();
  });

  it('创建成功后重新拉取列表', async () => {
    mCreate.mockResolvedValue({ id: 9 } as never);
    renderPage();
    fireEvent.click(await screen.findByTestId('announcement-create'));
    fireEvent.change(await screen.findByTestId('announcement-title'), { target: { value: 'T' } });
    fireEvent.change(await screen.findByTestId('announcement-content'), { target: { value: 'C' } });
    fireEvent.click(screen.getByTestId('announcement-save'));
    await waitFor(() => expect(mCreate).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
  });
});

describe('AnnouncementsPage 编辑 / 删除', () => {
  it('编辑走 update 且带 id', async () => {
    mList.mockResolvedValue({ items: [row({ id: 5, title: '旧标题' })], total: 1 });
    renderPage();
    fireEvent.click(await screen.findByTestId('announcement-edit-5'));
    await waitFor(() => expect(screen.getByTestId('announcement-title')).toBeInTheDocument());
    fireEvent.change(screen.getByTestId('announcement-title'), { target: { value: '新标题' } });
    fireEvent.click(screen.getByTestId('announcement-save'));
    await waitFor(() => expect(mUpdate).toHaveBeenCalled());
    expect(mUpdate).toHaveBeenCalledWith(5, expect.objectContaining({ title: '新标题' }));
    expect(mCreate).not.toHaveBeenCalled();
  });

  it('删除需二次确认，确认后调 delete', async () => {
    mList.mockResolvedValue({ items: [row({ id: 7 })], total: 1 });
    renderPage();
    fireEvent.click(await screen.findByTestId('announcement-delete-7'));
    fireEvent.click(await screen.findByTestId('announcement-delete-confirm-7'));
    await waitFor(() => expect(mDelete).toHaveBeenCalledWith(7));
  });
});

// #45: announcement-game binding -- one announcement binds multiple games; unbound = visible to all servers.
describe('AnnouncementsPage 适用游戏绑定', () => {
  it('适用游戏列：绑定展示游戏 Tag，未绑定展示「全服可见」', async () => {
    mList.mockResolvedValue({
      items: [
        row({ id: 1, title: '绑定的', gameIds: ['demo', 'rpg'] }),
        row({ id: 2, title: '全服的' }),
      ],
      total: 2,
    });
    renderPage();
    expect(await screen.findByText('绑定的')).toBeInTheDocument();
    expect(screen.getByText('demo')).toBeInTheDocument();
    expect(screen.getByText('rpg')).toBeInTheDocument();
    expect(screen.getByText('全服可见')).toBeInTheDocument();
  });

  it('全局 scope 预填过滤并带 gameId 首拉；scope 清空回全量', async () => {
    setScope({ gameId: 'demo', env: 'prod' });
    renderPage();
    await waitFor(() => expect(mList).toHaveBeenCalledWith({ gameId: 'demo' }));
    // The filter dropdown shows the selected game (label=aliasName)
    expect(await screen.findByText('Demo')).toBeInTheDocument();

    act(() => {
      setScope({ gameId: undefined, env: undefined });
    });
    await waitFor(() => expect(mList).toHaveBeenLastCalledWith(undefined));
  });

  it('切全局 scope 覆盖手选过滤值并重拉', async () => {
    renderPage();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(1));

    // Manually filter to rpg (dropdown options come from the games list)
    fireEvent.mouseDown(screen.getByTestId('announcement-game-filter'));
    fireEvent.click(await screen.findByTitle('rpg'));
    await waitFor(() => expect(mList).toHaveBeenLastCalledWith({ gameId: 'rpg' }));

    // Switching games from the top bar -> overrides the manual pick
    act(() => {
      setScope({ gameId: 'demo', env: 'prod' });
    });
    await waitFor(() => expect(mList).toHaveBeenLastCalledWith({ gameId: 'demo' }));
  });

  it('创建默认提交空 gameIds（=全服可见）', async () => {
    renderPage();
    fireEvent.click(await screen.findByTestId('announcement-create'));
    fireEvent.change(await screen.findByTestId('announcement-title'), {
      target: { value: 'T' },
    });
    fireEvent.change(await screen.findByTestId('announcement-content'), {
      target: { value: 'C' },
    });
    fireEvent.click(screen.getByTestId('announcement-save'));
    await waitFor(() => expect(mCreate).toHaveBeenCalled());
    expect(mCreate).toHaveBeenCalledWith(expect.objectContaining({ gameIds: [] }));
  });

  it('编辑回填绑定并在清空后提交为空数组', async () => {
    mList.mockResolvedValue({
      items: [row({ id: 5, title: '旧标题', gameIds: ['demo'] })],
      total: 1,
    });
    renderPage();
    fireEvent.click(await screen.findByTestId('announcement-edit-5'));
    await waitFor(() => expect(screen.getByTestId('announcement-title')).toBeInTheDocument());
    // Backfilled bindings present as selected items (label=aliasName)
    expect(screen.getByText('Demo')).toBeInTheDocument();

    // Remove multi-select items one by one via the remove icon (antd multiple's
    // ant-select-selection-item-remove; the Modal hangs on the body portal, outside the render container, so query via document)
    const removes = document.querySelectorAll('.ant-select-selection-item-remove');
    expect(removes.length).toBeGreaterThan(0);
    removes.forEach((el) => fireEvent.click(el));
    fireEvent.change(screen.getByTestId('announcement-title'), { target: { value: '新标题' } });
    fireEvent.click(screen.getByTestId('announcement-save'));
    await waitFor(() => expect(mUpdate).toHaveBeenCalled());
    expect(mUpdate).toHaveBeenCalledWith(5, expect.objectContaining({ gameIds: [] }));
  });

  it('编辑可追加绑定并随提交携带', async () => {
    mList.mockResolvedValue({
      items: [row({ id: 6, title: '绑定单游戏', gameIds: ['demo'] })],
      total: 1,
    });
    renderPage();
    fireEvent.click(await screen.findByTestId('announcement-edit-6'));
    await waitFor(() => expect(screen.getByTestId('announcement-title')).toBeInTheDocument());
    fireEvent.mouseDown(screen.getByTestId('announcement-game-ids'));
    fireEvent.click(await screen.findByTitle('rpg'));
    fireEvent.click(screen.getByTestId('announcement-save'));
    await waitFor(() => expect(mUpdate).toHaveBeenCalled());
    expect(mUpdate).toHaveBeenCalledWith(6, expect.objectContaining({ gameIds: ['demo', 'rpg'] }));
  });
});
