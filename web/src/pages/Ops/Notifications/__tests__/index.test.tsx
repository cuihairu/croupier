/**
 * Ops/Notifications event-notification page regression tests
 *
 * Key regressions:
 * 1. the channel/rule delete buttons must go through a Popconfirm second
 *    confirmation before removal from state (this round's fix);
 * 2. ModalForm create/edit (destroyOnHidden remounts on reopen and prefills
 *    the edited values), save success/failure, load success/failure -- the
 *    main interaction paths.
 */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App, ConfigProvider } from 'antd';
import OpsNotificationsPage from '../index';

// ModalForm/Table render heavy in jsdom; widen the async waits and the per-test timeout
jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/ops', () => ({
  fetchOpsNotifications: jest.fn(),
  saveOpsNotifications: jest.fn(),
}));

const { fetchOpsNotifications, saveOpsNotifications } = jest.requireMock('@/services/api/ops') as {
  fetchOpsNotifications: jest.Mock;
  saveOpsNotifications: jest.Mock;
};

const INITIAL_CHANNELS = [
  { id: 'ding_main', type: 'dingtalk', url: 'https://oapi.example.com/ding/hook' },
  { id: 'feishu_main', type: 'feishu', url: 'https://open.example.com/feishu/hook' },
];
const INITIAL_RULES = [
  { event: 'certificate_expired', channels: ['ding_main'], thresholdDays: 7 },
  { event: 'audit_backlog', channels: ['feishu_main'], thresholdDays: 14 },
];

const renderPage = () =>
  render(
    <App>
      <ConfigProvider button={{ autoInsertSpace: false }}>
        <OpsNotificationsPage />
      </ConfigProvider>
    </App>,
  );

/** A channel id appears in both the channel table and a rule's channels tags; assert presence/absence with AllBy queries */
const awaitTextPresent = (text: string) =>
  waitFor(() => expect(screen.getAllByText(text).length).toBeGreaterThan(0));
const expectTextGone = (text: string) =>
  waitFor(() => expect(screen.queryAllByText(text)).toHaveLength(0));

/** The Popconfirm popover container (antd's default English locale: OK / Cancel) */
const popconfirmRoot = async (title: string) => {
  await screen.findByText(title);
  const root = Array.from(document.querySelectorAll('.ant-popover')).find((node) =>
    node.textContent?.includes(title),
  );
  if (!root) throw new Error(`popconfirm ${title} not mounted`);
  return root as HTMLElement;
};

const clickPopconfirmOk = async (title: string) => {
  const root = await popconfirmRoot(title);
  const ok = within(root).getByRole('button', { name: 'OK' });
  fireEvent.click(ok);
  await expectTextGone(title);
};

/** Find the table row containing the given text */
const findRow = (text: string) => {
  const row = Array.from(document.querySelectorAll('.ant-table-row')).find((r) =>
    r.textContent?.includes(text),
  );
  if (!row) throw new Error(`row containing ${text} not found`);
  return row as HTMLElement;
};

/** The rules table is the page's last ant Table */
const ruleTable = () => {
  const tables = document.querySelectorAll('.ant-table');
  return tables[tables.length - 1] as HTMLElement;
};

/** The channels table is the page's first ant Table */
const channelTable = () => document.querySelector('.ant-table') as HTMLElement;

beforeEach(() => {
  fetchOpsNotifications.mockReset();
  saveOpsNotifications.mockReset();
  fetchOpsNotifications.mockResolvedValue({
    channels: INITIAL_CHANNELS.map((c) => ({ ...c })),
    rules: INITIAL_RULES.map((r) => ({ ...r })),
  });
  saveOpsNotifications.mockResolvedValue(undefined);
});

describe('Ops/Notifications 页面', () => {
  it('初始加载：渲染渠道与规则两张表', async () => {
    renderPage();
    await awaitTextPresent('ding_main');
    expect(screen.getAllByText('feishu_main').length).toBeGreaterThan(0);
    expect(screen.getByText('dingtalk')).toBeInTheDocument();
    expect(screen.getByText('certificate_expired')).toBeInTheDocument();
    expect(screen.getByText('audit_backlog')).toBeInTheDocument();
    expect(within(ruleTable()).getByText('7')).toBeInTheDocument();
    expect(fetchOpsNotifications).toHaveBeenCalledTimes(1);
  });

  it('加载失败：提示「加载失败」', async () => {
    fetchOpsNotifications.mockRejectedValue(new Error('network down'));
    renderPage();
    expect(await screen.findByText('加载失败')).toBeInTheDocument();
  });

  it('删除渠道：需 Popconfirm 确认，确认后渠道行移除', async () => {
    renderPage();
    await awaitTextPresent('ding_main');
    fireEvent.click(within(findRow('feishu_main')).getByRole('button', { name: '删除' }));

    // The confirm popover is up and the row remains before confirmation
    await popconfirmRoot('确认删除该渠道？');
    expect(within(channelTable()).getByText('feishu_main')).toBeInTheDocument();
    await clickPopconfirmOk('确认删除该渠道？');

    // The channels table loses a row; the rules table's channels tags are unaffected (the page only removes channel state)
    await waitFor(() => expect(within(channelTable()).queryByText('feishu_main')).toBeNull());
    expect(channelTable().querySelectorAll('.ant-table-row')).toHaveLength(1);
    expect(within(ruleTable()).getAllByText('feishu_main').length).toBeGreaterThan(0);
  });

  it('删除渠道：点 Cancel 不删除', async () => {
    renderPage();
    await awaitTextPresent('ding_main');
    fireEvent.click(within(findRow('feishu_main')).getByRole('button', { name: '删除' }));
    const root = await popconfirmRoot('确认删除该渠道？');
    fireEvent.click(within(root).getByRole('button', { name: 'Cancel' }));
    // Not confirmed: the channel row stays intact
    expect(within(channelTable()).getByText('feishu_main')).toBeInTheDocument();
    expect(channelTable().querySelectorAll('.ant-table-row')).toHaveLength(2);
  });

  it('删除规则：需 Popconfirm 确认，确认后规则行移除', async () => {
    renderPage();
    await awaitTextPresent('ding_main');
    fireEvent.click(within(findRow('audit_backlog')).getByRole('button', { name: '删除' }));

    await popconfirmRoot('确认删除该规则？');
    expect(screen.getByText('audit_backlog')).toBeInTheDocument();
    await clickPopconfirmOk('确认删除该规则？');

    await expectTextGone('audit_backlog');
    expect(screen.getByText('certificate_expired')).toBeInTheDocument();
  });

  it('新增渠道：ID 必填校验 + 提交后新增一行', async () => {
    renderPage();
    await awaitTextPresent('ding_main');
    fireEvent.click(screen.getByRole('button', { name: '新增渠道' }));

    await screen.findByText('通知渠道');
    fireEvent.click(screen.getByRole('button', { name: '确定' }));
    // An empty ID is intercepted by the form's required rule
    expect(await screen.findByText('请输入渠道ID（用于规则引用）')).toBeInTheDocument();
    expect(screen.queryAllByText('ding_new')).toHaveLength(0);

    fireEvent.change(screen.getByPlaceholderText('如 ding_main'), {
      target: { value: 'ding_new' },
    });
    fireEvent.change(screen.getByPlaceholderText('https://...'), {
      target: { value: 'https://oapi.example.com/new' },
    });
    fireEvent.click(screen.getByRole('button', { name: '确定' }));

    await awaitTextPresent('ding_new');
    await expectTextGone('通知渠道');
  });

  it('编辑渠道：弹窗预填原值，提交后更新对应行', async () => {
    renderPage();
    await awaitTextPresent('ding_main');
    fireEvent.click(within(findRow('ding_main')).getByRole('button', { name: '编辑' }));

    await screen.findByText('通知渠道');
    const idInput = screen.getByPlaceholderText('如 ding_main') as HTMLInputElement;
    expect(idInput.value).toBe('ding_main');
    fireEvent.change(screen.getByPlaceholderText('https://...'), {
      target: { value: 'https://oapi.example.com/updated' },
    });
    fireEvent.click(screen.getByRole('button', { name: '确定' }));

    await awaitTextPresent('https://oapi.example.com/updated');
    await expectTextGone('通知渠道');
    // Editing, not creating: the row count does not grow
    expect(document.querySelectorAll('.ant-table-row')).toHaveLength(4);
  });

  it('渠道弹窗：点取消关闭且不改动数据', async () => {
    renderPage();
    await awaitTextPresent('ding_main');
    fireEvent.click(screen.getByRole('button', { name: '新增渠道' }));
    await screen.findByText('通知渠道');
    // The ModalForm footer's cancel button (the one that is not the OK label)
    const footer = document.querySelector('.ant-modal-footer') as HTMLElement;
    const cancelBtn = Array.from(within(footer).getAllByRole('button')).find(
      (b) => b.textContent !== '确定',
    ) as HTMLElement;
    fireEvent.click(cancelBtn);
    await expectTextGone('通知渠道');
    expect(document.querySelectorAll('.ant-table-row')).toHaveLength(4);
  });

  it('新增规则：渠道必填 + 选择渠道后新增一行', async () => {
    renderPage();
    await awaitTextPresent('ding_main');
    fireEvent.click(screen.getByRole('button', { name: '新增规则' }));

    await screen.findByText('通知规则');
    // channels is required: an empty submit is intercepted
    fireEvent.click(screen.getByRole('button', { name: '确定' }));
    await waitFor(() => {
      const errors = Array.from(document.querySelectorAll('.ant-form-item-explain-error')).map(
        (n) => n.textContent,
      );
      expect(errors.some((t) => (t || '').includes('渠道'))).toBe(true);
    });
    // The initial rules lack certificate_expiring; after submit it should be the added row
    expect(screen.queryAllByText('certificate_expiring')).toHaveLength(0);

    // The multi-select channels dropdown (the only multiple Select inside the rule modal; antd6 has no .ant-select-selector)
    const selector = document.querySelector('.ant-select-multiple');
    if (!selector) throw new Error('channels multiple select not found');
    fireEvent.mouseDown(selector as HTMLElement);
    const option = await waitFor(() => {
      const dropdown = document.querySelector(
        '.ant-select-dropdown:not(.ant-select-dropdown-hidden)',
      );
      expect(dropdown).toBeTruthy();
      const hit = Array.from(dropdown?.querySelectorAll('.ant-select-item-option') || []).find(
        (o) => o.textContent === 'ding_main (dingtalk)',
      );
      expect(hit).toBeTruthy();
      return hit as HTMLElement;
    });
    fireEvent.click(option);
    fireEvent.click(screen.getByRole('button', { name: '确定' }));

    await waitFor(() => {
      expect(within(ruleTable()).getAllByText('certificate_expiring').length).toBeGreaterThan(0);
    });
    await expectTextGone('通知规则');
  });

  it('编辑规则：预填后提交，替换同事件行', async () => {
    renderPage();
    await awaitTextPresent('ding_main');
    fireEvent.click(within(findRow('certificate_expired')).getByRole('button', { name: '编辑' }));

    await screen.findByText('通知规则');
    fireEvent.click(screen.getByRole('button', { name: '确定' }));

    // Same event replaces rather than adds
    await expectTextGone('通知规则');
    expect(within(ruleTable()).getAllByText('certificate_expired').length).toBe(1);
    expect(document.querySelectorAll('.ant-table-row')).toHaveLength(4);
  });

  it('保存成功：saveOpsNotifications 携带当前 channels/rules 并提示已保存', async () => {
    renderPage();
    await awaitTextPresent('ding_main');
    fireEvent.click(screen.getByRole('button', { name: '保存' }));
    await screen.findByText('已保存');
    await waitFor(() =>
      expect(saveOpsNotifications).toHaveBeenCalledWith({
        channels: INITIAL_CHANNELS.map((c) => expect.objectContaining({ id: c.id })),
        rules: INITIAL_RULES.map((r) => expect.objectContaining({ event: r.event })),
      }),
    );
  });

  it('保存失败：提示「保存失败」', async () => {
    renderPage();
    await awaitTextPresent('ding_main');
    saveOpsNotifications.mockRejectedValue(new Error('server error'));
    fireEvent.click(screen.getByRole('button', { name: '保存' }));
    expect(await screen.findByText('保存失败')).toBeInTheDocument();
  });

  it('响应整体缺失（resolve undefined）：渠道/规则回退空表（r?.x || [] 兜底）不崩', async () => {
    fetchOpsNotifications.mockResolvedValueOnce(undefined);
    renderPage();
    // Both the channels and rules tables render empty states, with no load-failure message (not a reject)
    const empties = await screen.findAllByText(/No data|暂无数据/);
    expect(empties.length).toBeGreaterThanOrEqual(2);
    expect(screen.queryByText('加载失败')).toBeNull();
  });

  it('规则脏数据：channels 缺失 / thresholdDays 为空时行渲染不崩、无渠道标签', async () => {
    fetchOpsNotifications.mockResolvedValueOnce({
      channels: [{ id: 'ding_main', type: 'dingtalk', url: 'https://oapi.example.com/ding/hook' }],
      rules: [{ event: 'dirty_rule', channels: undefined, thresholdDays: null }],
    });
    renderPage();
    await awaitTextPresent('dirty_rule');
    // The channels column renders from an empty array: no channel tags in the row, and no crash
    const row = findRow('dirty_rule');
    expect(within(row).queryByText('ding_main')).toBeNull();
    expect(row.textContent).toContain('dirty_rule');
  });
});
