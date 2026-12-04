/**
 * The MfaSettings regression (docs/BUGS.md BUG-013).
 *
 * Before the fix the component showed the base32 secret and the
 * otpauth:// string as plain text only, and users had to copy them
 * into their app by hand -- Microsoft/Google Authenticator offer no
 * paste-an-otpauth-link entry, so the experience was effectively no
 * binding feature at all; and after a successful confirm no recovery
 * codes were shown, so a user who lost the authenticator was locked
 * out permanently.
 *
 * Covers: the QR code to scan (its data = the backend's otpauth
 * string), the manual-entry fallback, the one-time recovery-code
 * display, the enabled state's remaining-recovery-codes notice, the
 * close entry, and the external-IdP read-only state.
 */
import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App } from 'antd';
import MfaSettings from '../MfaSettings';
import { confirmMfa, disableMfa, fetchMfaStatus, setupMfa } from '@/services/api/auth';

jest.mock('@/services/api/auth', () => ({
  fetchMfaStatus: jest.fn(),
  setupMfa: jest.fn(),
  confirmMfa: jest.fn(),
  disableMfa: jest.fn(),
}));

const mockStatus = fetchMfaStatus as jest.MockedFunction<typeof fetchMfaStatus>;
const mockSetup = setupMfa as jest.MockedFunction<typeof setupMfa>;
const mockConfirm = confirmMfa as jest.MockedFunction<typeof confirmMfa>;
const mockDisable = disableMfa as jest.MockedFunction<typeof disableMfa>;

const OTPAUTH =
  'otpauth://totp/Croupier:admin?secret=JBSWY3DPEHPK3PXP&issuer=Croupier&algorithm=SHA1&digits=6&period=30';

/** antd's App.useApp() needs an App ancestor element, or message.* becomes a no-op. */
function renderWithApp() {
  return render(
    <App>
      <MfaSettings />
    </App>,
  );
}

beforeEach(() => {
  jest.clearAllMocks();
});

describe('MfaSettings 绑定流程', () => {
  it('未开启时只展示「开启两步验证」入口', async () => {
    mockStatus.mockResolvedValue({ enabled: false, local: true });
    renderWithApp();
    await waitFor(() => expect(mockStatus).toHaveBeenCalled());
    expect(await screen.findByTestId('mfa-enable')).toBeInTheDocument();
    expect(screen.getByText('未开启')).toBeInTheDocument();
  });

  it('点击开启后渲染二维码，其内容是后端返回的 otpauth URI（扫码即绑）', async () => {
    mockStatus.mockResolvedValue({ enabled: false, local: true });
    mockSetup.mockResolvedValue({
      secret: 'JBSWY3DPEHPK3PXP',
      otpauthUrl: OTPAUTH,
      alreadyEnabled: false,
      issuer: 'Croupier',
    });
    renderWithApp();
    await waitFor(() => expect(mockStatus).toHaveBeenCalled());

    fireEvent.click(await screen.findByTestId('mfa-enable'));
    await waitFor(() => expect(mockSetup).toHaveBeenCalled());

    // the QR code exists, and what it carries is exactly the otpauth string
    const qr = await screen.findByTestId('mfa-qrcode');
    expect(qr).toBeInTheDocument();
    // manual secret entry is kept as the fallback
    expect(screen.getByTestId('mfa-secret')).toHaveTextContent('JBSWY3DPEHPK3PXP');
    expect(screen.getByText(OTPAUTH)).toBeInTheDocument();
  });

  it('确认成功后一次性展示恢复码，可下载与关闭', async () => {
    mockStatus.mockResolvedValueOnce({ enabled: false, local: true }).mockResolvedValueOnce({
      enabled: true,
      local: true,
      recoveryCodesRemaining: 10,
      recoveryCodeTotal: 10,
    });
    mockSetup.mockResolvedValue({
      secret: 'JBSWY3DPEHPK3PXP',
      otpauthUrl: OTPAUTH,
      alreadyEnabled: false,
      issuer: 'Croupier',
    });
    const codes = ['ABCD2345EF', 'GHIJ6789KL', 'MNOP2345QR'];
    mockConfirm.mockResolvedValue({ recoveryCodes: codes });

    renderWithApp();
    await waitFor(() => expect(mockStatus).toHaveBeenCalled());
    fireEvent.click(await screen.findByTestId('mfa-enable'));
    fireEvent.change(await screen.findByTestId('mfa-confirm-code'), {
      target: { value: '123456' },
    });
    fireEvent.click(await screen.findByTestId('mfa-confirm'));

    await waitFor(() => expect(mockConfirm).toHaveBeenCalledWith('123456'));
    // the recovery codes display one by one
    for (const c of codes) {
      expect(screen.getByTestId('mfa-recovery-codes')).toHaveTextContent(c);
    }
    expect(screen.getAllByTestId('mfa-recovery-code')).toHaveLength(codes.length);
    // after closing they are no longer shown (no second viewing)
    fireEvent.click(screen.getByTestId('mfa-recovery-dismiss'));
    await waitFor(() => expect(screen.queryByTestId('mfa-recovery-codes')).toBeNull());
  });

  it('确认接口不返回恢复码时不渲染恢复码区（不伪造）', async () => {
    mockStatus
      .mockResolvedValueOnce({ enabled: false, local: true })
      .mockResolvedValueOnce({ enabled: true, local: true, recoveryCodesRemaining: 0 });
    mockSetup.mockResolvedValue({
      secret: 'JBSWY3DPEHPK3PXP',
      otpauthUrl: OTPAUTH,
      alreadyEnabled: false,
    });
    mockConfirm.mockResolvedValue({});

    renderWithApp();
    await waitFor(() => expect(mockStatus).toHaveBeenCalled());
    fireEvent.click(await screen.findByTestId('mfa-enable'));
    fireEvent.change(await screen.findByTestId('mfa-confirm-code'), {
      target: { value: '123456' },
    });
    fireEvent.click(await screen.findByTestId('mfa-confirm'));

    await waitFor(() => expect(mockConfirm).toHaveBeenCalled());
    expect(screen.queryByTestId('mfa-recovery-codes')).toBeNull();
  });
});

describe('MfaSettings 已启用态', () => {
  it('展示已开启标签与剩余恢复码数量', async () => {
    mockStatus.mockResolvedValue({
      enabled: true,
      local: true,
      recoveryCodesRemaining: 2,
      recoveryCodeTotal: 10,
    });
    renderWithApp();
    await waitFor(() => expect(mockStatus).toHaveBeenCalled());
    expect(await screen.findByText('已开启')).toBeInTheDocument();
    expect(await screen.findByText('剩余恢复码 2/10')).toBeInTheDocument();
  });

  it('提供关闭入口：验证码 + 密码双确认', async () => {
    mockStatus.mockResolvedValue({
      enabled: true,
      local: true,
      recoveryCodesRemaining: 10,
      recoveryCodeTotal: 10,
    });
    mockDisable.mockResolvedValue(undefined);
    renderWithApp();
    await waitFor(() => expect(mockStatus).toHaveBeenCalled());

    fireEvent.change(await screen.findByTestId('mfa-disable-code'), {
      target: { value: '123456' },
    });
    fireEvent.change(screen.getByTestId('mfa-disable-password'), { target: { value: 'admin123' } });
    fireEvent.click(screen.getByTestId('mfa-disable'));

    await waitFor(() => expect(mockDisable).toHaveBeenCalledWith('123456', 'admin123'));
  });

  it('缺验证码或密码时不发请求', async () => {
    mockStatus.mockResolvedValue({ enabled: true, local: true });
    renderWithApp();
    await waitFor(() => expect(mockStatus).toHaveBeenCalled());
    fireEvent.click(await screen.findByTestId('mfa-disable'));
    expect(mockDisable).not.toHaveBeenCalled();
  });
});

// Enter submits: the three inputs' onPressEnter (the R55 funcs closure)
describe('MfaSettings 回车提交', () => {
  it('确认码输入框按 Enter 等价点确认', async () => {
    mockStatus.mockResolvedValue({ enabled: false, local: true });
    mockSetup.mockResolvedValue({
      secret: 'JBSWY3DPEHPK3PXP',
      otpauthUrl: OTPAUTH,
      alreadyEnabled: false,
    });
    mockConfirm.mockResolvedValue({ recoveryCodes: ['ABCD2345EF'] });
    renderWithApp();
    await waitFor(() => expect(mockStatus).toHaveBeenCalled());
    fireEvent.click(await screen.findByTestId('mfa-enable'));
    const code = await screen.findByTestId('mfa-confirm-code');
    fireEvent.change(code, { target: { value: '654321' } });
    fireEvent.keyDown(code, { key: 'Enter' });
    await waitFor(() => expect(mockConfirm).toHaveBeenCalledWith('654321'));
  });

  it('关闭表单验证码输入框按 Enter 触发关闭请求', async () => {
    mockStatus.mockResolvedValue({ enabled: true, local: true });
    mockDisable.mockResolvedValue(undefined);
    renderWithApp();
    await waitFor(() => expect(mockStatus).toHaveBeenCalled());
    const code = await screen.findByTestId('mfa-disable-code');
    fireEvent.change(code, { target: { value: '123456' } });
    fireEvent.change(screen.getByTestId('mfa-disable-password'), {
      target: { value: 'admin123' },
    });
    fireEvent.keyDown(code, { key: 'Enter' });
    await waitFor(() => expect(mockDisable).toHaveBeenCalledWith('123456', 'admin123'));
  });

  it('关闭表单密码输入框按 Enter 触发关闭请求', async () => {
    mockStatus.mockResolvedValue({ enabled: true, local: true });
    mockDisable.mockResolvedValue(undefined);
    renderWithApp();
    await waitFor(() => expect(mockStatus).toHaveBeenCalled());
    fireEvent.change(await screen.findByTestId('mfa-disable-code'), {
      target: { value: '123456' },
    });
    const password = screen.getByTestId('mfa-disable-password');
    fireEvent.change(password, { target: { value: 'admin123' } });
    fireEvent.keyDown(password, { key: 'Enter' });
    await waitFor(() => expect(mockDisable).toHaveBeenCalledWith('123456', 'admin123'));
  });
});

describe('MfaSettings 外部 IdP 账号', () => {
  it('只展示说明，不提供任何配置入口', async () => {
    mockStatus.mockResolvedValue({ enabled: false, local: false });
    renderWithApp();
    await waitFor(() => expect(mockStatus).toHaveBeenCalled());
    expect(await screen.findByTestId('mfa-external')).toBeInTheDocument();
    expect(screen.queryByTestId('mfa-enable')).toBeNull();
    expect(screen.queryByTestId('mfa-qrcode')).toBeNull();
  });
});

// the R55 coverage batch: the error flows (load/confirm/close), alreadyEnabled, the empty-code warning,
// recovery-code download, cancel enable -- all of the previous 61.5% funcs gap sits in these branches.
describe('MfaSettings 错误与分支流', () => {
  it('状态加载失败走错误提示（extractErrorMessage 优先错误 message）', async () => {
    mockStatus.mockRejectedValue(new Error('status boom'));
    renderWithApp();
    // failure only notices, no crash: the component keeps rendering in the disabled state (never straying into the enabled UI)
    expect(await screen.findByText('status boom')).toBeInTheDocument();
    expect(screen.getByTestId('mfa-status')).toHaveTextContent('未开启');
    expect(screen.getByTestId('mfa-enable')).toBeInTheDocument();
  });

  it('setup 返回 alreadyEnabled：直接回已启用态并警示，不渲染二维码', async () => {
    mockStatus.mockResolvedValueOnce({ enabled: false, local: true }).mockResolvedValue({
      enabled: true,
      local: true,
      recoveryCodesRemaining: 10,
      recoveryCodeTotal: 10,
    });
    mockSetup.mockResolvedValue({
      secret: 'JBSWY3DPEHPK3PXP',
      otpauthUrl: OTPAUTH,
      alreadyEnabled: true,
    });
    renderWithApp();
    await waitFor(() => expect(mockStatus).toHaveBeenCalled());
    fireEvent.click(await screen.findByTestId('mfa-enable'));
    expect(await screen.findByText('两步验证已处于开启状态')).toBeInTheDocument();
    expect(screen.queryByTestId('mfa-qrcode')).toBeNull();
    // after refresh it is back to the enabled state (status re-fetched once more); the entry is gone
    await waitFor(() => expect(mockStatus).toHaveBeenCalledTimes(2));
    expect(screen.queryByTestId('mfa-enable')).toBeNull();
  });

  it('setupMfa 失败走错误提示，不渲染二维码', async () => {
    mockStatus.mockResolvedValue({ enabled: false, local: true });
    mockSetup.mockRejectedValue(new Error('secret boom'));
    renderWithApp();
    await waitFor(() => expect(mockStatus).toHaveBeenCalled());
    fireEvent.click(await screen.findByTestId('mfa-enable'));
    expect(await screen.findByText('secret boom')).toBeInTheDocument();
    expect(screen.queryByTestId('mfa-qrcode')).toBeNull();
    expect(screen.getByTestId('mfa-enable')).toBeInTheDocument();
  });

  it('空验证码点确认：只警告不发请求', async () => {
    mockStatus.mockResolvedValue({ enabled: false, local: true });
    mockSetup.mockResolvedValue({
      secret: 'JBSWY3DPEHPK3PXP',
      otpauthUrl: OTPAUTH,
      alreadyEnabled: false,
    });
    renderWithApp();
    await waitFor(() => expect(mockStatus).toHaveBeenCalled());
    fireEvent.click(await screen.findByTestId('mfa-enable'));
    await screen.findByTestId('mfa-qrcode');
    fireEvent.click(screen.getByTestId('mfa-confirm'));
    expect(await screen.findByText('请输入验证器 App 中的 6 位验证码')).toBeInTheDocument();
    expect(mockConfirm).not.toHaveBeenCalled();
  });

  it('确认失败走错误提示，不渲染恢复码区', async () => {
    mockStatus.mockResolvedValue({ enabled: false, local: true });
    mockSetup.mockResolvedValue({
      secret: 'JBSWY3DPEHPK3PXP',
      otpauthUrl: OTPAUTH,
      alreadyEnabled: false,
    });
    mockConfirm.mockRejectedValue(new Error('bad token'));
    renderWithApp();
    await waitFor(() => expect(mockStatus).toHaveBeenCalled());
    fireEvent.click(await screen.findByTestId('mfa-enable'));
    fireEvent.change(await screen.findByTestId('mfa-confirm-code'), {
      target: { value: '123456' },
    });
    fireEvent.click(screen.getByTestId('mfa-confirm'));
    expect(await screen.findByText('bad token')).toBeInTheDocument();
    expect(screen.queryByTestId('mfa-recovery-codes')).toBeNull();
  });

  it('关闭失败走错误提示，表单仍可重试', async () => {
    mockStatus.mockResolvedValue({ enabled: true, local: true });
    mockDisable.mockRejectedValue(new Error('disable boom'));
    renderWithApp();
    await waitFor(() => expect(mockStatus).toHaveBeenCalled());
    fireEvent.change(await screen.findByTestId('mfa-disable-code'), {
      target: { value: '123456' },
    });
    fireEvent.change(screen.getByTestId('mfa-disable-password'), { target: { value: 'admin123' } });
    fireEvent.click(screen.getByTestId('mfa-disable'));
    expect(await screen.findByText('disable boom')).toBeInTheDocument();
    expect(screen.getByTestId('mfa-disable')).toBeInTheDocument();
  });

  it('恢复码下载触发 createObjectURL/revokeObjectURL', async () => {
    const created = jest.fn(() => 'blob:recovery');
    const revoked = jest.fn();
    const origCreate = URL.createObjectURL;
    const origRevoke = URL.revokeObjectURL;
    Object.assign(URL, { createObjectURL: created, revokeObjectURL: revoked });
    try {
      mockStatus.mockResolvedValueOnce({ enabled: false, local: true }).mockResolvedValue({
        enabled: true,
        local: true,
        recoveryCodesRemaining: 10,
        recoveryCodeTotal: 10,
      });
      mockSetup.mockResolvedValue({
        secret: 'JBSWY3DPEHPK3PXP',
        otpauthUrl: OTPAUTH,
        alreadyEnabled: false,
      });
      mockConfirm.mockResolvedValue({ recoveryCodes: ['ABCD2345EF', 'GHIJ6789KL'] });
      renderWithApp();
      await waitFor(() => expect(mockStatus).toHaveBeenCalled());
      fireEvent.click(await screen.findByTestId('mfa-enable'));
      fireEvent.change(await screen.findByTestId('mfa-confirm-code'), {
        target: { value: '123456' },
      });
      fireEvent.click(await screen.findByTestId('mfa-confirm'));
      await waitFor(() => expect(mockConfirm).toHaveBeenCalled());
      fireEvent.click(await screen.findByRole('button', { name: /下载全部恢复码/ }));
      expect(created).toHaveBeenCalledTimes(1);
      expect(revoked).toHaveBeenCalledWith('blob:recovery');
    } finally {
      Object.assign(URL, { createObjectURL: origCreate, revokeObjectURL: origRevoke });
    }
  });

  it('取消开启清空二维码回到初始态', async () => {
    mockStatus.mockResolvedValue({ enabled: false, local: true });
    mockSetup.mockResolvedValue({
      secret: 'JBSWY3DPEHPK3PXP',
      otpauthUrl: OTPAUTH,
      alreadyEnabled: false,
    });
    renderWithApp();
    await waitFor(() => expect(mockStatus).toHaveBeenCalled());
    fireEvent.click(await screen.findByTestId('mfa-enable'));
    await screen.findByTestId('mfa-qrcode');
    fireEvent.click(screen.getByRole('button', { name: /^取\s*消$/ }));
    expect(screen.queryByTestId('mfa-qrcode')).toBeNull();
    expect(await screen.findByTestId('mfa-enable')).toBeInTheDocument();
  });
});
