/**
 * Unit tests for the notification settings sub-tab (coverage sweep:
 * 0% -> 100% line coverage -> branch arms closed out).
 *
 * Contracts locked: notification config read (backfill + secrets never echoed) /
 * write (trim, empty = clear, non-string undefined passes through without trim) /
 * toggles (on/off arm copy) / the three failure paths (load/save/action) plus
 * render branches (secret badge two states, placeholderMsg/help). The SMTP/mail
 * toggle moved to the ops SMTP card (#55) and is no longer covered here; see
 * __tests__/SmtpCard.test.tsx for that behavior.
 *
 * Mock setup follows __tests__/index.test.tsx: the three services/api/sites
 * methods via jest.mock, local @umijs/max mock. message toasts render through
 * the real antd App into a portal and are asserted via DOM text; the toggles
 * have no accessible name and are located by DOM order index (in-app first).
 *
 * Known boundaries (honest):
 * 1. The secretState ternary chain lacks a feishuSecret case: the feishu
 *    secret badge shows webhookSecretSet/Masked (current behavior; the test
 *    asserts the status quo and notes the flip condition).
 * 2. NotificationSettings.feishuSecretSet exists but the badge does not
 *    consume it (same as 1).
 */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App, ConfigProvider } from 'antd';
import NotificationTab from '../NotificationTab';
import type { NotificationSettings } from '@/services/api/sites';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/sites', () => ({
  fetchNotificationSettings: jest.fn(),
  setSiteSetting: jest.fn(),
  clearSiteSetting: jest.fn(),
}));

jest.mock('@umijs/max', () => ({
  FormattedMessage: ({
    defaultMessage,
    values,
  }: {
    defaultMessage?: string;
    values?: Record<string, string>;
  }) => {
    let text = defaultMessage ?? '';
    if (values) {
      for (const [k, v] of Object.entries(values)) text = text.replace(`{${k}}`, String(v));
    }
    return <>{text}</>;
  },
  useIntl: () => ({
    formatMessage: (opts: { defaultMessage?: string }, values?: Record<string, string>) => {
      let text = opts.defaultMessage ?? '';
      if (values) {
        for (const [k, v] of Object.entries(values)) text = text.replace(`{${k}}`, String(v));
      }
      return text;
    },
  }),
}));

import { clearSiteSetting, fetchNotificationSettings, setSiteSetting } from '@/services/api/sites';

const mFetch = fetchNotificationSettings as jest.MockedFunction<typeof fetchNotificationSettings>;
const mSet = setSiteSetting as jest.MockedFunction<typeof setSiteSetting>;
const mClear = clearSiteSetting as jest.MockedFunction<typeof clearSiteSetting>;

const baseSettings: NotificationSettings = {
  emailEnabled: false,
  smtpHost: '',
  smtpPort: 0,
  smtpUser: '',
  smtpFrom: '',
  smtpPasswordSet: false,
  smtpEncryption: '',
  smtpAuthType: '',
  smtpInsecureSkipVerify: false,
  dingtalkUrl: '',
  dingtalkSecretSet: false,
  webhookUrl: '',
  webhookSecretSet: false,
  wecomUrl: '',
  feishuUrl: '',
  feishuSecretSet: false,
  inAppEnabled: true,
};

function renderTab() {
  return render(
    <App>
      <ConfigProvider>
        <NotificationTab />
      </ConfigProvider>
    </App>,
  );
}

/** Locate the Save button inside the Form.Item hosting the control (the page has multiple same-titled buttons; never grab a global [0]) */
function saveButtonOf(control: HTMLElement): HTMLElement {
  const item = control.closest('.ant-form-item');
  expect(item).not.toBeNull();
  return within(item as HTMLElement).getByRole('button', { name: '保存' });
}

beforeEach(() => {
  jest.clearAllMocks();
  mFetch.mockResolvedValue({ ...baseSettings });
  mSet.mockResolvedValue(undefined);
  mClear.mockResolvedValue(undefined);
});

describe('NotificationTab 加载', () => {
  it('成功：回填非密文字段、密文不回显、密文徽标两态、站内信开关与迁移提示', async () => {
    mFetch.mockResolvedValue({
      ...baseSettings,
      emailEnabled: true,
      inAppEnabled: false,
      smtpHost: 'smtp.example.com',
      smtpUser: 'noreply@example.com',
      smtpPasswordSet: true,
      smtpPasswordMasked: '•••ab12',
      dingtalkUrl: 'https://oapi.dingtalk.com/robot?access_token=x',
      dingtalkSecretSet: false,
      webhookUrl: 'https://receiver.example.com/hook',
      webhookSecretSet: true,
      // webhookSecretMasked absent: takes the masked ?? '' right arm (the configured label with a trailing space, no suffix digits)
      feishuSecretSet: false,
    });
    renderTab();

    // Non-URL fields echo back normally (doubles as the load-complete wait gate)
    expect(
      await screen.findByDisplayValue('https://oapi.dingtalk.com/robot?access_token=x'),
    ).toBeInTheDocument();
    // SMTP moved to ops (#55): this tab no longer renders SMTP fields
    expect(screen.queryByDisplayValue('smtp.example.com')).not.toBeInTheDocument();
    expect(screen.queryByText('SMTP 服务器')).not.toBeInTheDocument();
    // Secret fields are never echoed (the form explicitly setFieldsValue undefined;
    // this tab no longer has password boxes with a '••••••••' placeholder; password box behavior lives in the SmtpCard tests)
    expect(screen.queryByPlaceholderText('••••••••')).not.toBeInTheDocument();

    // Migration notice + only the in-app toggle remains, at false
    expect(await screen.findByText(/已迁移至「运维」Tab/)).toBeInTheDocument();
    const [inApp] = screen.getAllByRole('switch');
    expect(inApp).not.toBeChecked();

    // Secret badges (current behavior): the SMTP password badge moved to SmtpCard
    // with #55; the feishuSecret badge has no dedicated branch in the component
    // ternary chain and lands on webhookSecretSet/Masked -- the fixture's
    // feishuSecretSet:false does not affect the display, so the not-configured label appears once (dingtalk only) and the configured label without suffix digits appears twice (webhook + feishu). If the component is fixed to read feishuSecretSet,
    // these assertions must flip.
    expect(screen.queryByText('已配置 •••ab12')).not.toBeInTheDocument();
    expect(screen.getAllByText('未配置')).toHaveLength(1);
    expect(screen.getAllByText('已配置')).toHaveLength(2);
  });

  it('加载失败：错误提示走 extractErrorMessage 兜底文案，页面以 null settings 渲染', async () => {
    mFetch.mockRejectedValue(undefined); // Non-Error rejection: locks the fallback branch
    renderTab();

    expect(await screen.findByText('加载通知配置失败')).toBeInTheDocument();
    // settings=null: no secret badges (right side of f.secret && settings)
    expect(screen.queryByText('未配置')).not.toBeInTheDocument();
    // Toggle falls to the default: inAppEnabled ?? true (SMTP moved to ops; no mail toggle)
    const [inApp] = screen.getAllByRole('switch');
    expect(inApp).toBeChecked();
  });
});

describe('NotificationTab 保存（saveKey）', () => {
  it('文本字段 trim 后提交 setSiteSetting，成功提示并重拉', async () => {
    mFetch.mockResolvedValue({ ...baseSettings, dingtalkUrl: 'https://old' });
    renderTab();
    const input = await screen.findByDisplayValue('https://old');
    fireEvent.change(input, { target: { value: '  https://new  ' } });
    fireEvent.click(saveButtonOf(input));

    await waitFor(() =>
      expect(mSet).toHaveBeenCalledWith('notification.dingtalkUrl', 'https://new'),
    );
    expect(await screen.findByText('已保存')).toBeInTheDocument();
    // Re-fetch after success (1 initial + 1 after save)
    await waitFor(() => expect(mFetch).toHaveBeenCalledTimes(2));
    expect(mClear).not.toHaveBeenCalled();
  });

  it('空值提交 = 清除覆盖：走 clearSiteSetting 且不带 trim 产物', async () => {
    mFetch.mockResolvedValue({ ...baseSettings, dingtalkUrl: 'https://old' });
    renderTab();
    const input = await screen.findByDisplayValue('https://old');
    fireEvent.change(input, { target: { value: '   ' } });
    fireEvent.click(saveButtonOf(input));

    await waitFor(() => expect(mClear).toHaveBeenCalledWith('notification.dingtalkUrl'));
    expect(await screen.findByText('已保存')).toBeInTheDocument();
    expect(mSet).not.toHaveBeenCalled();
  });

  it('非字符串空值（undefined，未触碰的密钥字段）：不经 trim 直落 clearSiteSetting', async () => {
    renderTab();
    // load explicitly setFieldsValue(secret: undefined): while the field is
    // untouched getFieldValue stays undefined -> the typeof arm takes the non-string side (L176), trim does not apply
    const input = await screen.findByPlaceholderText('SEC…');
    fireEvent.click(saveButtonOf(input));

    await waitFor(() => expect(mClear).toHaveBeenCalledWith('notification.dingtalkSecret'));
    expect(await screen.findByText('已保存')).toBeInTheDocument();
    expect(mSet).not.toHaveBeenCalled();
    // Clearing via an empty value also triggers the re-fetch
    await waitFor(() => expect(mFetch).toHaveBeenCalledTimes(2));
  });

  it('保存失败：错误提示透出后端 message、不重拉、按钮退出 loading', async () => {
    mSet.mockRejectedValue(new Error('smtp quota exceeded'));
    mFetch.mockResolvedValue({ ...baseSettings, dingtalkUrl: 'https://old' });
    renderTab();
    const input = await screen.findByDisplayValue('https://old');
    fireEvent.change(input, { target: { value: 'https://new' } });
    fireEvent.click(saveButtonOf(input));

    expect(await screen.findByText('smtp quota exceeded')).toBeInTheDocument();
    // finally branch: savingKey resets, the button leaves its loading state
    await waitFor(() => expect(saveButtonOf(input)).not.toHaveClass('ant-btn-loading'));
    expect(mFetch).toHaveBeenCalledTimes(1);
  });
});

describe('NotificationTab 开关（toggleBool）', () => {
  it('站内信开关关闭：setSiteSetting(key, false) + 「已关闭」', async () => {
    renderTab();
    const [inApp] = await screen.findAllByRole('switch');
    fireEvent.click(inApp);

    await waitFor(() => expect(mSet).toHaveBeenCalledWith('notification.inAppEnabled', false));
    expect(await screen.findByText('已关闭')).toBeInTheDocument();
    // After the re-fetch settings.inAppEnabled is still true: the toggle returns to checked
    expect(screen.getAllByRole('switch')[0]).toBeChecked();
  });

  it('站内信开关开启：起点 false → setSiteSetting(key, true) + 「已开启」双翼', async () => {
    mFetch.mockResolvedValue({ ...baseSettings, inAppEnabled: false });
    renderTab();
    const [inApp] = await screen.findAllByRole('switch');
    expect(inApp).not.toBeChecked();
    fireEvent.click(inApp);

    await waitFor(() => expect(mSet).toHaveBeenCalledWith('notification.inAppEnabled', true));
    expect(await screen.findByText('已开启')).toBeInTheDocument();
    // After the re-fetch settings.inAppEnabled is still false: the toggle returns to unchecked
    expect(screen.getAllByRole('switch')[0]).not.toBeChecked();
  });

  it('开关失败：提示「操作失败」兜底链路，不重拉', async () => {
    mSet.mockRejectedValue(undefined); // Nothing extractable: locks the action-failed fallback
    renderTab();
    const [inApp] = await screen.findAllByRole('switch');
    fireEvent.click(inApp);

    expect(await screen.findByText('操作失败')).toBeInTheDocument();
    expect(mFetch).toHaveBeenCalledTimes(1);
  });
});

describe('NotificationTab 渲染分支', () => {
  it('placeholderMsg 经 intl 解析（飞书加签/HMAC 密钥），help 文本按字段定义渲染', async () => {
    renderTab();
    expect(await screen.findByPlaceholderText('签名校验密钥')).toBeInTheDocument();
    expect(screen.getByPlaceholderText('HMAC-SHA256 密钥')).toBeInTheDocument();
    expect(screen.getByText('钉钉群 → 群设置 → 机器人 → 添加"自定义"机器人')).toBeInTheDocument();
  });

  it('Card loading 结束后才渲染表单（loading→false finally 分支）', async () => {
    let resolveFetch: (v: NotificationSettings) => void = () => {};
    mFetch.mockImplementation(
      () =>
        new Promise<NotificationSettings>((res) => {
          resolveFetch = res;
        }),
    );
    renderTab();
    // While loading: Card skeleton, form not mounted
    expect(screen.queryByRole('switch')).not.toBeInTheDocument();
    resolveFetch({ ...baseSettings });
    const [inApp] = await screen.findAllByRole('switch');
    expect(inApp).toBeChecked(); // inAppEnabled ?? true
  });
});
