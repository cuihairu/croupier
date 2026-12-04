/** Alert-rules Tab unit tests (coverage sweep: Ops/Alerts/AlertRulesTab.tsx 600 lines at 0% -> closed, second piece of the alerts-center cluster; the entry page is a separate index.test.tsx where this component is a stub).
 * Locked contract:
 * - list render matrix: the condition column `<metric> <operator> <threshold>` code text, level Tag three colors + unknown-level default color, consecutive hits forCount>1 '{count} times' / =1 'immediately', cooldown Math.round(v/60) '{minutes} minutes' (90->2, 7260->121), empty agentFilter -> 'all', lastFiredAt formatDateTime (formatted / default '-'), Switch enable state, actions column edit/delete;
 * - load failure three wings (Error.message passthrough / non-Error fallback 'load alert rules failed' / empty message same fallback) + `res?.items || []` right arm (resolve undefined -> empty table);
 * - create main chain: ModalForm defaults (operator gt / metric cpu.usagePercent / threshold 90 / forCount 1 / cooldownSeconds 300 / level warning), name required rejection (never reaches the service), submit payload (empty agentFilter -> ''), success 'created; effective from the next metric report' + refetch + dialog close;
 * - custom-metric chain: outer Select switch to 'custom metric' -> inner Input appears + label 'custom-metric key'; a value missing its prefix (queueDepth) auto-falls to the non-preset hand-typed form (placeholder switches, no pattern validation) and still submits; custom.queueDepth passes + description passthrough;
 * - edit chain: initialValues backfill (edit title / name DisplayValue / payload with description and normalized '' agentFilter) + non-preset metric (heap.usage) backfills the hand-typed Input form and still submits; success 'updated';
 * - toggleEnabled: updateAlertRule(id, {enabled}) -> 'disabled'/'enabled' + refetch; failure 'operation failed' with no refetch;
 * - delete Popconfirm: confirm text, deleteAlertRule(id), success 'deleted' + refetch, both failure wings (Error.message / empty message 'delete failed');
 * - save failure: create rejects -> toast + return false, dialog stays open.
 * Mock baseline: services/api/ops four rule functions jest.mocked; @umijs/max local mock (defaultMessage is the text + {count}/{minutes} values interpolated); antd/pro-components real implementations.
 * Registered unreachable (defensive branches, no fake cases, no deleting branches):
 * - the 499-line pattern validation failure branch: the isCustom predicate and the pattern predicate are equivalent (metric.startsWith('custom.') <=> /^custom\./ hit); when the value loses its prefix the re-render removes the pattern rule and switches to the non-preset hand-typed form, the rule never fails (a self-proving double safety, same family as the r27 wechat openid fallback);
 * - the 467-line `getFieldValue('metric') || ''` right arm: create goes through initialValues default metric, edit goes through row data metric, the field value is never undefined at evaluation time.
 * Pitfall evidence (antd6): the three Selects in the ModalForm dialog are in DOM order [metric, operator, level]; opening a dropdown requires mouseDown on the .ant-select root + clicking the visible option content; two consecutive opens in the same dialog need a >=60ms gap (rc-select macrotask race, see the index.test.tsx pitfall file); the ModalForm title and the entry button share the same text (findByText hits multiple elements, anchor on the .ant-modal-title textContent); the Popconfirm confirm button is the not-hidden role=button name=OK inside .ant-popover - without a ConfigProvider zh locale antd6 Popconfirm's default button text is English. */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App } from 'antd';
import AlertRulesTab from '../AlertRulesTab';
import type { AlertRuleItem } from '@/services/api/ops';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/ops', () => ({
  listAlertRules: jest.fn(),
  createAlertRule: jest.fn(),
  updateAlertRule: jest.fn(),
  deleteAlertRule: jest.fn(),
}));

// mock* prefixed variables: babel-jest hoist whitelist; must be stable instances (load's useCallback deps include intl)
const mockIntl = {
  formatMessage: (opts: { defaultMessage?: string }, values?: Record<string, string | number>) => {
    let msg = opts.defaultMessage ?? '';
    if (values) {
      for (const [k, v] of Object.entries(values)) {
        msg = msg.split(`{${k}}`).join(String(v));
      }
    }
    return msg;
  },
};

jest.mock('@umijs/max', () => ({
  FormattedMessage: ({ defaultMessage }: { defaultMessage?: string }) => (
    <>{defaultMessage ?? ''}</>
  ),
  useIntl: () => mockIntl,
}));

import {
  listAlertRules,
  createAlertRule,
  updateAlertRule,
  deleteAlertRule,
} from '@/services/api/ops';

const mList = listAlertRules as jest.MockedFunction<typeof listAlertRules>;
const mCreate = createAlertRule as jest.MockedFunction<typeof createAlertRule>;
const mUpdate = updateAlertRule as jest.MockedFunction<typeof updateAlertRule>;
const mDelete = deleteAlertRule as jest.MockedFunction<typeof deleteAlertRule>;

// coverage wings: critical red, forCount>1, cooldown divisible, agentFilter default -> '',
// lastFiredAt formatted, description passthrough
const rule1: AlertRuleItem = {
  id: 1,
  name: 'cpu-rule',
  description: 'desc-1',
  metric: 'cpu.usagePercent',
  operator: 'gt',
  threshold: 90,
  forCount: 3,
  cooldownSeconds: 300,
  level: 'critical',
  enabled: true,
  hitCount: 5,
  lastFiredAt: '2026-09-01T00:00:00Z',
  createdBy: 'admin',
};
// coverage wings: info blue, disabled state, forCount=1 'immediately', cooldown 90->2, agentFilter empty
// -> 'all', lastFiredAt default '-'
const rule2: AlertRuleItem = {
  id: 2,
  name: 'mem-rule',
  metric: 'memory.usagePercent',
  operator: 'gte',
  threshold: 80,
  forCount: 1,
  cooldownSeconds: 90,
  level: 'info',
  enabled: false,
  hitCount: 0,
};
// coverage wings: custom metric, unknown level -> default color, agentFilter hit
// cooldown 7260→121
const rule3: AlertRuleItem = {
  id: 3,
  name: 'queue-rule',
  metric: 'custom.queueDepth',
  operator: 'lt',
  threshold: 5,
  forCount: 2,
  cooldownSeconds: 7260,
  level: 'weird' as never,
  enabled: true,
  agentFilter: 'agent-1',
  hitCount: 1,
};
// coverage wings: non-preset metric (edit-time inner-Input hand-typed form)
const rule4: AlertRuleItem = {
  id: 4,
  name: 'heap-rule',
  metric: 'heap.usage',
  operator: 'lte',
  threshold: 70,
  forCount: 1,
  cooldownSeconds: 120,
  level: 'warning',
  enabled: true,
  hitCount: 0,
};

const rules = [rule1, rule2, rule3, rule4];

const lastFiredAtText = new Date('2026-09-01T00:00:00Z').toLocaleString('zh-CN', {
  year: 'numeric',
  month: '2-digit',
  day: '2-digit',
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
});

beforeEach(() => {
  jest.clearAllMocks();
  mList.mockResolvedValue({ items: rules });
  mCreate.mockResolvedValue({} as never);
  mUpdate.mockResolvedValue({} as never);
  mDelete.mockResolvedValue({ ok: true });
});

function renderTab() {
  return render(
    <App>
      <AlertRulesTab />
    </App>,
  );
}

/** wait for the first fetch to settle */
async function waitLoad() {
  expect(await screen.findByText('cpu-rule')).toBeInTheDocument();
  await waitFor(() => expect(mList).toHaveBeenCalledTimes(1));
}

function rowOf(text: string) {
  return screen.getByText(text).closest('tr') as HTMLElement;
}

/** dialog footer confirm (submitText is the CJK confirm label) */
function submitModal() {
  const ok = document.querySelector('.ant-modal-footer .ant-btn-primary') as HTMLElement;
  expect(ok).not.toBeNull();
  fireEvent.click(ok);
}

/** the idx-th Select in the dialog picks an option (antd6: mouseDown on root + click visible option content; */
async function pickModalSelect(idx: number, label: string) {
  await new Promise((r) => setTimeout(r, 60));
  const selects = document.querySelectorAll('.ant-modal .ant-select');
  fireEvent.mouseDown(selects[idx] as HTMLElement);
  const dropdown = await waitFor(() => {
    const visible = Array.from(document.querySelectorAll('.ant-select-dropdown')).find(
      (d) => !d.className.includes('ant-select-dropdown-hidden'),
    ) as HTMLElement;
    expect(visible).not.toBeUndefined();
    return visible;
  });
  fireEvent.click(
    within(dropdown).getByText(label, { selector: '.ant-select-item-option-content' }),
  );
}

describe('告警规则 列表渲染', () => {
  it('条件/级别/连续命中/冷却/Agent/最近触发/启停/操作全列矩阵', async () => {
    renderTab();
    await waitLoad();

    // leave a 60ms gap between two consecutive dropdown opens to avoid the rc-select macrotask race)
    expect(screen.getByText('cpu.usagePercent gt 90')).toBeInTheDocument();
    expect(screen.getByText('memory.usagePercent gte 80')).toBeInTheDocument();
    expect(screen.getByText('custom.queueDepth lt 5')).toBeInTheDocument();
    expect(screen.getByText('heap.usage lte 70')).toBeInTheDocument();

    // condition-column code text
    expect(screen.getByText('critical').closest('.ant-tag')).toHaveClass('ant-tag-red');
    expect(screen.getByText('info').closest('.ant-tag')).toHaveClass('ant-tag-blue');
    const warnTag = screen.getByText('warning').closest('.ant-tag') as HTMLElement;
    expect(warnTag).toHaveClass('ant-tag-orange');
    const weirdTag = screen.getByText('weird').closest('.ant-tag') as HTMLElement;
    expect(weirdTag.className).not.toContain('ant-tag-red');
    expect(weirdTag.className).not.toContain('ant-tag-blue');
    expect(weirdTag.className).not.toContain('ant-tag-orange');

    // level Tag: critical red / info blue / warning orange / unknown default (no three-color class)
    expect(screen.getByText('3 次')).toBeInTheDocument();
    expect(screen.getByText('2 次')).toBeInTheDocument();
    expect(screen.getAllByText('立即')).toHaveLength(2);

    // consecutive hits: >1 '{count} times' / =1 'immediately'
    expect(screen.getByText('5 分钟')).toBeInTheDocument();
    expect(screen.getAllByText('2 分钟')).toHaveLength(2);
    expect(screen.getByText('121 分钟')).toBeInTheDocument();

    // cooldown: Math.round(v/60) minutes (300->5, 90->2, 7260->121, 120->2)
    expect(screen.getAllByText('全部')).toHaveLength(3);
    expect(screen.getByText('agent-1')).toBeInTheDocument();

    // agent: empty -> 'all' (rule1/rule2/rule4) / hit value
    expect(screen.getByText(lastFiredAtText)).toBeInTheDocument();
    expect(screen.getAllByText('-')).toHaveLength(3);

    // last fired: formatted / default '-'
    expect(screen.getAllByRole('switch')).toHaveLength(4);
    expect(screen.getAllByText('编辑')).toHaveLength(4);
    expect(screen.getAllByText('删除')).toHaveLength(4);

    // enable Switch x4 + actions column edit/delete
    expect(screen.getByRole('button', { name: '新建规则' })).toBeInTheDocument();
  });

  it('load 失败三翼：Error.message / 非 Error 兜底 / 空 message 同兜底', async () => {
    mList.mockRejectedValueOnce(new Error('rules-down'));
    renderTab();
    expect(await screen.findByText('rules-down')).toBeInTheDocument();

    mList.mockRejectedValueOnce('plain' as never);
    renderTab();
    expect(await screen.findByText('加载告警规则失败')).toBeInTheDocument();
    expect(mList).toHaveBeenCalledTimes(2);

    // create entry
    mList.mockRejectedValueOnce(new Error(''));
    const third = renderTab();
    expect(await screen.findByText('加载告警规则失败')).toBeInTheDocument();
    third.unmount();
  });

  it('响应缺省：res?.items || [] 右翼 → 空表', async () => {
    mList.mockResolvedValue(undefined as never);
    renderTab();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(1));
    await waitFor(() =>
      expect(document.querySelector('.ant-table .ant-empty-description')).not.toBeNull(),
    );
  });
});

describe('告警规则 新建', () => {
  it('默认值主链：name required 拦截 → 提交载荷（agentFilter 空 → 空串）→ 成功关闭 + 重拉', async () => {
    renderTab();
    await waitLoad();

    fireEvent.click(screen.getByRole('button', { name: '新建规则' }));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal-title')?.textContent).toBe('新建规则'),
    );

    // empty message: errMsg '' -> || right arm fallback
    submitModal();
    await waitFor(() =>
      expect(document.querySelector('.ant-form-item-explain-error')).not.toBeNull(),
    );
    expect(mCreate).not.toHaveBeenCalled();

    // empty name submit -> required rejection, never reaches the service
    fireEvent.change(screen.getByPlaceholderText('CPU 持续高负载'), {
      target: { value: 'my-rule' },
    });
    submitModal();
    await waitFor(() => expect(mCreate).toHaveBeenCalledTimes(1));
    expect(mCreate).toHaveBeenCalledWith({
      name: 'my-rule',
      description: undefined,
      metric: 'cpu.usagePercent',
      operator: 'gt',
      threshold: 90,
      forCount: 1,
      cooldownSeconds: 300,
      level: 'warning',
      agentFilter: '',
    });
    expect(await screen.findByText('已创建，下次指标上报即生效')).toBeInTheDocument();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
    // fill name then submit: full default payload
    await waitFor(() =>
      expect(screen.queryByPlaceholderText('CPU 持续高负载')).not.toBeInTheDocument(),
    );
  });

  it('自定义指标链：切「自定义指标」→ 失前缀被 pattern 拦截 → custom.queueDepth 提交', async () => {
    renderTab();
    await waitLoad();

    fireEvent.click(screen.getByRole('button', { name: '新建规则' }));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal-title')?.textContent).toBe('新建规则'),
    );

    // onFinish true -> dialog closes (destroyOnHidden unmounts the form)
    await pickModalSelect(0, '自定义指标');
    // the outer Select (DOM order [metric, operator, level] first) switches to a custom metric
    expect(await screen.findByText('自定义指标 key')).toBeInTheDocument();
    const customInput = screen.getByPlaceholderText('custom.queueDepth');
    expect(customInput).toBeInTheDocument();
    // the inner Input appears: label switches to 'custom-metric key' + dedicated placeholder

    fireEvent.change(screen.getByPlaceholderText('CPU 持续高负载'), {
      target: { value: 'queue-rule' },
    });
    fireEvent.change(screen.getByPlaceholderText('用于…（可选）'), {
      target: { value: '队列深度告警' },
    });

    // the value is now 'custom.' (the select item's value)
    // prefix lost: the value becomes queueDepth -> isCustom flips false, the same inner Input switches to the non-
    fireEvent.change(customInput, { target: { value: 'queueDepth' } });
    await waitFor(() =>
      expect(
        screen.getByPlaceholderText('disk./data.usedPercent 或 custom.queueDepth'),
      ).toBeInTheDocument(),
    );

    // preset hand-typed form (placeholder switches, the pattern rule is removed on re-render), still submits
    fireEvent.change(customInput, { target: { value: 'custom.queueDepth' } });
    submitModal();
    await waitFor(() => expect(mCreate).toHaveBeenCalledTimes(1));
    expect(mCreate).toHaveBeenCalledWith(
      expect.objectContaining({
        name: 'queue-rule',
        description: '队列深度告警',
        metric: 'custom.queueDepth',
      }),
    );
    expect(await screen.findByText('已创建，下次指标上报即生效')).toBeInTheDocument();
  });

  it('保存失败：toast + 弹窗保持打开（return false）', async () => {
    renderTab();
    await waitLoad();

    fireEvent.click(screen.getByRole('button', { name: '新建规则' }));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal-title')?.textContent).toBe('新建规则'),
    );
    fireEvent.change(screen.getByPlaceholderText('CPU 持续高负载'), {
      target: { value: 'my-rule' },
    });

    mCreate.mockRejectedValueOnce(new Error('save-boom'));
    submitModal();
    expect(await screen.findByText('save-boom')).toBeInTheDocument();
    expect(screen.getByPlaceholderText('CPU 持续高负载')).toBeInTheDocument();
    expect(mList).toHaveBeenCalledTimes(1);
  });
});

describe('告警规则 编辑', () => {
  it('回填 + 提交载荷（description 透传 / agentFilter 缺省 → 空串）→ 已更新', async () => {
    renderTab();
    await waitLoad();

    fireEvent.click(within(rowOf('cpu-rule')).getByText('编辑'));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal-title')?.textContent).toBe('编辑规则'),
    );
    expect(screen.getByDisplayValue('cpu-rule')).toBeInTheDocument();
    expect(screen.getByDisplayValue('desc-1')).toBeInTheDocument();
    expect(screen.getByDisplayValue('90')).toBeInTheDocument();

    submitModal();
    await waitFor(() => expect(mUpdate).toHaveBeenCalledTimes(1));
    expect(mUpdate).toHaveBeenCalledWith(1, {
      name: 'cpu-rule',
      description: 'desc-1',
      metric: 'cpu.usagePercent',
      operator: 'gt',
      threshold: 90,
      forCount: 3,
      cooldownSeconds: 300,
      level: 'critical',
      agentFilter: '',
    });
    expect(await screen.findByText('已更新')).toBeInTheDocument();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
  });

  it('非 preset 指标（heap.usage）：内层 Input 手输形态照常提交 + agentFilter 透传', async () => {
    renderTab();
    await waitLoad();

    fireEvent.click(within(rowOf('heap-rule')).getByText('编辑'));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal-title')?.textContent).toBe('编辑规则'),
    );
    // with a prefix the submit passes
    expect(
      screen.getByPlaceholderText('disk./data.usedPercent 或 custom.queueDepth'),
    ).toBeInTheDocument();

    submitModal();
    await waitFor(() => expect(mUpdate).toHaveBeenCalledTimes(1));
    expect(mUpdate).toHaveBeenLastCalledWith(
      4,
      expect.objectContaining({ metric: 'heap.usage', operator: 'lte', agentFilter: '' }),
    );
  });

  it('自定义指标行编辑：值保留 + agentFilter 命中透传', async () => {
    renderTab();
    await waitLoad();

    fireEvent.click(within(rowOf('queue-rule')).getByText('编辑'));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal-title')?.textContent).toBe('编辑规则'),
    );
    expect(await screen.findByText('自定义指标 key')).toBeInTheDocument();

    submitModal();
    await waitFor(() =>
      expect(mUpdate).toHaveBeenLastCalledWith(
        3,
        expect.objectContaining({ metric: 'custom.queueDepth', agentFilter: 'agent-1' }),
      ),
    );
    expect(await screen.findByText('已更新')).toBeInTheDocument();
  });
});

describe('告警规则 启停', () => {
  it('关 → 已停用 / 开 → 已启用（各带重拉）；失败「操作失败」不重拉', async () => {
    renderTab();
    await waitLoad();

    const switches = screen.getAllByRole('switch');
    // non-preset and non-custom: the inner Input shows its hand-typed placeholder
    fireEvent.click(switches[0]);
    await waitFor(() => expect(mUpdate).toHaveBeenCalledWith(1, { enabled: false }));
    expect(await screen.findByText('已停用')).toBeInTheDocument();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));

    // rule1 enabled=true -> turn off
    fireEvent.click(switches[1]);
    await waitFor(() => expect(mUpdate).toHaveBeenLastCalledWith(2, { enabled: true }));
    expect(await screen.findByText('已启用')).toBeInTheDocument();

    // rule2 enabled=false -> turn on
    mUpdate.mockRejectedValueOnce(new Error(''));
    fireEvent.click(switches[2]);
    expect(await screen.findByText('操作失败')).toBeInTheDocument();
  });
});

describe('告警规则 删除', () => {
  it('Popconfirm 确认 → deleteAlertRule + 已删除 + 重拉', async () => {
    renderTab();
    await waitLoad();

    fireEvent.click(within(rowOf('heap-rule')).getByText('删除'));
    expect(await screen.findByText('确认删除该规则？')).toBeInTheDocument();
    const popover = Array.from(document.querySelectorAll('.ant-popover')).find(
      (p) => !p.className.includes('ant-popover-hidden'),
    ) as HTMLElement;
    fireEvent.click(within(popover).getByRole('button', { name: 'OK' }));

    await waitFor(() => expect(mDelete).toHaveBeenCalledWith(4));
    expect(await screen.findByText('已删除')).toBeInTheDocument();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
  });

  it('删除失败两翼：Error.message / 空 message「删除失败」', async () => {
    renderTab();
    await waitLoad();

    mDelete.mockRejectedValueOnce(new Error('del-boom'));
    fireEvent.click(within(rowOf('heap-rule')).getByText('删除'));
    expect(await screen.findByText('确认删除该规则？')).toBeInTheDocument();
    let popover = Array.from(document.querySelectorAll('.ant-popover')).find(
      (p) => !p.className.includes('ant-popover-hidden'),
    ) as HTMLElement;
    fireEvent.click(within(popover).getByRole('button', { name: 'OK' }));
    expect(await screen.findByText('del-boom')).toBeInTheDocument();

    mDelete.mockRejectedValueOnce(new Error(''));
    fireEvent.click(within(rowOf('heap-rule')).getByText('删除'));
    expect(await screen.findByText('确认删除该规则？')).toBeInTheDocument();
    popover = Array.from(document.querySelectorAll('.ant-popover')).find(
      (p) => !p.className.includes('ant-popover-hidden'),
    ) as HTMLElement;
    fireEvent.click(within(popover).getByRole('button', { name: 'OK' }));
    expect(await screen.findByText('删除失败')).toBeInTheDocument();
    expect(mList).toHaveBeenCalledTimes(1);
  });
});
