/** HTTPS certificate-monitor page unit tests (coverage sweep: Ops/Certificates/index.tsx 460 lines at 0% -> closed, fifth on the zero-test-page ranking).
 * Locked contract:
 * - first-fetch payload {page:1, size:10, status:''}; render matrix: domain `domain:port` two arms (port default 443), issuer/subject raw text, validFrom/validTo/lastChecked via formatDateTime (zh-CN toLocaleString) and default '' two arms;
 * - days-left Tag three states (expired/negative red, expiring/<=30 gold, else green; numeric default '- days') and status Tag four colors (expired red / expiring gold / valid green / else default);
 * - getStatus derivation chain: status as-is (lowercased defensive arm) / default derived from daysLeft (<0 expired, <=alertDays expiring, else valid) / no daysLeft -> pending;
 * - status filter dropdown: pick a value -> refetch {page:1, status:picked}; clear -> '' reset;
 * - pagination: total>size flip to page 2 -> {page:2} payload and stays stable (regression lock: the original effect's load identity included the page, so paging pulled it back to page 1 - fixed this round);
 * - the refresh button refetches at the current page;
 * - re-check: checkCertificate(id) -> 're-check triggered' + refetch; failure 'operation failed';
 * - check all: checkAllCertificates() -> 'full check triggered' + refetch; failure 'operation failed';
 * - remove listener: confirm cancel -> no reach; confirm -> deleteCertificate(id) -> removed + refetch; failure 'remove failed';
 * - add-domain dialog: ModalForm defaults port 443 / alertDays 30, domain required rejection -> addCertificate payload -> added + refetch at page 1 + close; failure 'add failed' keeps the dialog open;
 * - load failure: listCertificates rejects -> 'load failed'.
 * Mock baseline: services/api/ops five functions jest.mocked; @umijs/max local mock (defaultMessage is the text + {days} interpolation); window.confirm spy; antd/pro-components/real formatDateTime.
 * Registered unreachable (defensive branches, no fake cases, no deleting branches):
 * - formatDateTime's try/catch catch arm: new Date on an illegal string does not throw (returns Invalid Date), jsdom toLocaleString does not throw;
 * - the pagination onChange `s || size` right arm: antd Table onChange always passes a numeric pageSize, never falsy.
 * Pitfall evidence (antd6): the ModalForm submit anchor .ant-modal-footer .ant-btn-primary (OK); the toolbar Select is in .ant-card-extra, mouseDown on root + click the visible option content, clear goes via mouseEnter + .ant-select-clear; the remove button's two-CJK-char text auto-inserts a space ('remove listener' - four chars, no insertion, no harm); the Table paging anchor .ant-pagination-item-2. */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App } from 'antd';
import OpsCertificatesPage from '../index';
import { formatDateTime } from '@/utils/format';
import type { Certificate } from '@/services/api/ops';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/ops', () => ({
  listCertificates: jest.fn(),
  addCertificate: jest.fn(),
  checkCertificate: jest.fn(),
  checkAllCertificates: jest.fn(),
  deleteCertificate: jest.fn(),
}));

// defaultMessage is the text + {days} interpolation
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
  listCertificates,
  addCertificate,
  checkCertificate,
  checkAllCertificates,
  deleteCertificate,
} from '@/services/api/ops';

const mList = listCertificates as jest.MockedFunction<typeof listCertificates>;
const mAdd = addCertificate as jest.MockedFunction<typeof addCertificate>;
const mCheck = checkCertificate as jest.MockedFunction<typeof checkCertificate>;
const mCheckAll = checkAllCertificates as jest.MockedFunction<typeof checkAllCertificates>;
const mDelete = deleteCertificate as jest.MockedFunction<typeof deleteCertificate>;

const mk = (over: Partial<Certificate> & Pick<Certificate, 'id' | 'domain'>): Certificate => ({
  port: 443,
  ...over,
});

const T1 = '2026-08-01T08:00:00Z';
const T2 = '2026-09-10T08:00:00Z';
const T3 = '2026-09-20T09:30:00Z';

// coverage wing: valid + full fields (dates/issuer/subject)
const c1 = mk({
  id: 1,
  domain: 'a.com',
  status: 'valid',
  daysLeft: 90,
  issuer: 'Leto CA',
  subject: 'a.com',
  validFrom: T1,
  validTo: T2,
  lastChecked: T3,
});
// coverage wing: expiring gold tier (st hit)
const c2 = mk({ id: 2, domain: 'b.com', port: 8443, status: 'expiring', daysLeft: 15 });
// coverage wing: expired red (st hit) + negative days '-5 days'
const c3 = mk({ id: 3, domain: 'c.com', status: 'expired', daysLeft: -5 });
// coverage wing: status default + daysLeft <= alertDays -> derived expiring + gold tier (v hit)
const c4 = mk({ id: 4, domain: 'd.com', daysLeft: 10, alertDays: 30 });
// coverage wing: status default + negative -> derived expired + red tier (v hit)
const c5 = mk({ id: 5, domain: 'e.com', daysLeft: -1 });
// coverage wing: status default + large days -> derived valid + green tier
const c6 = mk({ id: 6, domain: 'f.com', daysLeft: 200 });
// coverage wing: status/daysLeft both default -> pending + '- days' green tier
const c7 = mk({ id: 7, domain: 'g.com' });
// coverage wing: uppercase status -> toLowerCase defensive arm (status column lowercased; the days column takes the raw text and does not hit the gold tier)
const c8 = mk({ id: 8, domain: 'h.com', status: 'EXPIRING' as never, daysLeft: 100 });
// coverage wing: port default -> ':443'; errorMessage -> error-red Tag + Tooltip; dates default ''
const c9 = mk({
  id: 9,
  domain: 'i.com',
  port: undefined as never,
  errorMessage: 'handshake failed',
});
// coverage wing: expiring state + daysLeft default -> gold tier `${v ?? ''} days` null arm
const c10 = mk({ id: 10, domain: 'j.com', status: 'expiring' });
// coverage wing: expired state + daysLeft default -> red tier `${v != null ? v : '-'}` null arm
const c11 = mk({ id: 11, domain: 'k.com', status: 'expired' });

const certs = [c1, c2, c3, c4, c5, c6, c7, c8, c9, c10];

beforeEach(() => {
  jest.clearAllMocks();
  mList.mockResolvedValue({ certificates: certs, total: certs.length, page: 1, size: 10 });
  mAdd.mockResolvedValue(undefined);
  mCheck.mockResolvedValue(undefined);
  mCheckAll.mockResolvedValue(undefined);
  mDelete.mockResolvedValue(undefined);
});

function renderPage() {
  return render(
    <App>
      <OpsCertificatesPage />
    </App>,
  );
}

/** wait for the first fetch to settle */
async function waitLoad() {
  expect(await screen.findByText('a.com:443')).toBeInTheDocument();
  await waitFor(() => expect(mList).toHaveBeenCalledWith({ page: 1, size: 10, status: '' }));
}

/** table row (anchor the domain:port text) */
function rowOf(cell: string) {
  return within(document.querySelector('.ant-table') as HTMLElement)
    .getByText(cell)
    .closest('tr') as HTMLElement;
}

/** toolbar status Select picks an option */
async function pickStatusFilter(label: string) {
  await new Promise((r) => setTimeout(r, 60));
  const select = document.querySelector('.ant-card-extra .ant-select') as HTMLElement;
  fireEvent.mouseDown(select);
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

/** dialog footer OK button */
function submitForm() {
  const ok = document.querySelector('.ant-modal-footer .ant-btn-primary') as HTMLElement;
  expect(ok).not.toBeNull();
  fireEvent.click(ok);
}

describe('证书监控 初始渲染', () => {
  it('矩阵：域名 port 回退 / 日期三列 / 剩余天数三态 / 状态四色 / 派生链 / 错误 Tag', async () => {
    renderPage();
    await waitLoad();

    // domain two arms + issuer/subject + dates (same caliber as formatDateTime)
    expect(within(rowOf('b.com:8443')).getByText('b.com:8443')).toBeInTheDocument();
    expect(within(rowOf('i.com:443')).getByText('i.com:443')).toBeInTheDocument();
    expect(within(rowOf('a.com:443')).getByText('Leto CA')).toBeInTheDocument();
    expect(within(rowOf('a.com:443')).getByText('a.com')).toBeInTheDocument();
    const fmtT1 = formatDateTime(T1);
    expect(within(rowOf('a.com:443')).getByText(fmtT1)).toBeInTheDocument();

    // days-left three states: red (st/negative), gold (st/<=30), green (else), '- days' default
    expect(within(rowOf('c.com:443')).getByText('-5 天').closest('.ant-tag')).toHaveClass(
      'ant-tag-red',
    );
    expect(within(rowOf('e.com:443')).getByText('-1 天').closest('.ant-tag')).toHaveClass(
      'ant-tag-red',
    );
    expect(within(rowOf('b.com:8443')).getByText('15 天').closest('.ant-tag')).toHaveClass(
      'ant-tag-gold',
    );
    expect(within(rowOf('d.com:443')).getByText('10 天').closest('.ant-tag')).toHaveClass(
      'ant-tag-gold',
    );
    expect(within(rowOf('a.com:443')).getByText('90 天').closest('.ant-tag')).toHaveClass(
      'ant-tag-green',
    );
    expect(within(rowOf('f.com:443')).getByText('200 天').closest('.ant-tag')).toHaveClass(
      'ant-tag-green',
    );
    expect(within(rowOf('g.com:443')).getByText('- 天').closest('.ant-tag')).toHaveClass(
      'ant-tag-green',
    );

    // status four colors + derivation chain + uppercase defensive arm
    expect(within(rowOf('a.com:443')).getByText('valid').closest('.ant-tag')).toHaveClass(
      'ant-tag-green',
    );
    expect(within(rowOf('b.com:8443')).getByText('expiring').closest('.ant-tag')).toHaveClass(
      'ant-tag-gold',
    );
    expect(within(rowOf('c.com:443')).getByText('expired').closest('.ant-tag')).toHaveClass(
      'ant-tag-red',
    );
    expect(within(rowOf('g.com:443')).getByText('pending').closest('.ant-tag')).not.toHaveClass(
      'ant-tag-gold',
    );
    // uppercase EXPIRING -> status column lowercased gold; the days column takes the raw text and does not hit the gold tier (100 -> green)
    expect(within(rowOf('h.com:443')).getByText('expiring').closest('.ant-tag')).toHaveClass(
      'ant-tag-gold',
    );
    expect(within(rowOf('h.com:443')).getByText('100 天').closest('.ant-tag')).toHaveClass(
      'ant-tag-green',
    );

    // errorMessage -> red error Tag + Tooltip title
    const errTag = within(rowOf('i.com:443')).getByText('错误').closest('.ant-tag');
    expect(errTag).toHaveClass('ant-tag-red');

    // expiring + daysLeft default -> gold-tier empty-string days
    expect(within(rowOf('j.com:443')).getByText('天').closest('.ant-tag')).toHaveClass(
      'ant-tag-gold',
    );
  });

  it('天数缺省双臂：expired → 红「- 天」（分页内放不下，独立渲染）', async () => {
    mList.mockResolvedValueOnce({ certificates: [c11], total: 1, page: 1, size: 10 });
    renderPage();
    expect(await screen.findByText('k.com:443')).toBeInTheDocument();
    expect(within(rowOf('k.com:443')).getByText('- 天').closest('.ant-tag')).toHaveClass(
      'ant-tag-red',
    );
    expect(within(rowOf('k.com:443')).getByText('expired').closest('.ant-tag')).toHaveClass(
      'ant-tag-red',
    );
  });

  it('load 失败：reject → 加载失败；响应缺省四右臂 → 空表', async () => {
    mList.mockRejectedValueOnce(new Error('cert-down'));
    renderPage();
    expect(await screen.findByText('加载失败')).toBeInTheDocument();

    // response default (certificates/total/page/size four || right arms) -> empty table, no crash
    mList.mockResolvedValueOnce({} as never);
    fireEvent.click(screen.getByRole('button', { name: /刷新/ }));
    await waitFor(() =>
      expect(document.querySelector('.ant-table .ant-empty-description')).not.toBeNull(),
    );
  });
});

describe('证书监控 筛选与分页', () => {
  it('状态筛选选值重拉第 1 页；clear 复位', async () => {
    renderPage();
    await waitLoad();

    await pickStatusFilter('expired');
    await waitFor(() =>
      expect(mList).toHaveBeenLastCalledWith({ page: 1, size: 10, status: 'expired' }),
    );

    // clear -> onChange(undefined) -> '' reset
    const select = document.querySelector('.ant-card-extra .ant-select') as HTMLElement;
    fireEvent.mouseEnter(select);
    fireEvent.click(select.querySelector('.ant-select-clear') as HTMLElement);
    await waitFor(() => expect(mList).toHaveBeenLastCalledWith({ page: 1, size: 10, status: '' }));
  });

  it('分页翻第 2 页：{page:2} 载荷且稳定不回弹', async () => {
    // the response echoes the requested page (the server contract), otherwise the mount jumps to page 2 and clicks land nowhere
    mList.mockImplementation(async (p?: { page?: number; size?: number; status?: string }) => ({
      certificates: certs,
      total: 25,
      page: p?.page || 1,
      size: p?.size || 10,
    }));
    renderPage();
    await waitLoad();

    fireEvent.click(document.querySelector('.ant-pagination-item-2') as HTMLElement);
    await waitFor(() => expect(mList).toHaveBeenLastCalledWith({ page: 2, size: 10, status: '' }));
    // regression lock: wait one beat and confirm no effect pulls the page number back to 1
    await new Promise((r) => setTimeout(r, 150));
    expect(mList).toHaveBeenLastCalledWith({ page: 2, size: 10, status: '' });
  });

  it('刷新按当前页重拉', async () => {
    renderPage();
    await waitLoad();
    fireEvent.click(screen.getByRole('button', { name: /刷新/ }));
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
    expect(mList).toHaveBeenLastCalledWith({ page: 1, size: 10, status: '' });
  });
});

describe('证书监控 操作', () => {
  it('重新检查：checkCertificate(id) → 已触发重新检查 + 重拉；失败「操作失败」', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(within(rowOf('a.com:443')).getByRole('button', { name: /重新检查/ }));
    await waitFor(() => expect(mCheck).toHaveBeenCalledWith(1));
    expect(await screen.findByText('已触发重新检查')).toBeInTheDocument();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));

    mCheck.mockRejectedValueOnce(new Error('chk-x'));
    fireEvent.click(within(rowOf('a.com:443')).getByRole('button', { name: /重新检查/ }));
    expect(await screen.findByText('操作失败')).toBeInTheDocument();
    expect(mList).toHaveBeenCalledTimes(2);
  });

  it('检查全部：checkAllCertificates → 已触发全量检查 + 重拉；失败「操作失败」', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(screen.getByRole('button', { name: /检查全部/ }));
    await waitFor(() => expect(mCheckAll).toHaveBeenCalledTimes(1));
    expect(await screen.findByText('已触发全量检查')).toBeInTheDocument();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));

    mCheckAll.mockRejectedValueOnce(new Error('all-x'));
    fireEvent.click(screen.getByRole('button', { name: /检查全部/ }));
    expect(await screen.findByText('操作失败')).toBeInTheDocument();
    expect(mList).toHaveBeenCalledTimes(2);
  });

  it('移除监听：confirm 取消不触达；确认 → deleteCertificate → 已移除 + 重拉；失败「移除失败」', async () => {
    const confirmSpy = jest.spyOn(window, 'confirm').mockReturnValue(false);
    renderPage();
    await waitLoad();

    fireEvent.click(within(rowOf('b.com:8443')).getByRole('button', { name: /移除监听/ }));
    await waitFor(() => expect(confirmSpy).toHaveBeenCalledTimes(1));
    expect(mDelete).not.toHaveBeenCalled();

    confirmSpy.mockReturnValue(true);
    fireEvent.click(within(rowOf('b.com:8443')).getByRole('button', { name: /移除监听/ }));
    await waitFor(() => expect(mDelete).toHaveBeenCalledWith(2));
    expect(await screen.findByText('已移除')).toBeInTheDocument();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));

    mDelete.mockRejectedValueOnce(new Error('del-x'));
    fireEvent.click(within(rowOf('b.com:8443')).getByRole('button', { name: /移除监听/ }));
    expect(await screen.findByText('移除失败')).toBeInTheDocument();
    expect(mList).toHaveBeenCalledTimes(2);
  });
});

describe('证书监控 新增域名', () => {
  it('required 拦截 → 默认值载荷（port 443/alertDays 30）→ 已添加 + 回第 1 页 + 关闭', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(screen.getByRole('button', { name: /新增域名/ }));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal-title')?.textContent).toBe('新增域名'),
    );

    // empty submit: domain required
    submitForm();
    await waitFor(() =>
      expect(document.querySelector('.ant-form-item-explain-error')).not.toBeNull(),
    );
    expect(mAdd).not.toHaveBeenCalled();

    // fill only the domain: port/alertDays go through defaults
    fireEvent.change(screen.getByPlaceholderText('example.com'), {
      target: { value: 'new.example.com' },
    });
    submitForm();
    await waitFor(() => expect(mAdd).toHaveBeenCalledTimes(1));
    expect(mAdd).toHaveBeenCalledWith({
      domain: 'new.example.com',
      port: 443,
      alertDays: 30,
    });
    expect(await screen.findByText('已添加')).toBeInTheDocument();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
    expect(mList).toHaveBeenLastCalledWith({ page: 1, size: 10, status: '' });
    await waitFor(() =>
      expect(screen.queryByPlaceholderText('example.com')).not.toBeInTheDocument(),
    );
  });

  it('添加失败：弹窗保持 +「添加失败」', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(screen.getByRole('button', { name: /新增域名/ }));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal-title')?.textContent).toBe('新增域名'),
    );
    fireEvent.change(screen.getByPlaceholderText('example.com'), {
      target: { value: 'dup.example.com' },
    });

    mAdd.mockRejectedValueOnce(new Error('dup'));
    submitForm();
    expect(await screen.findByText('添加失败')).toBeInTheDocument();
    expect(screen.getByPlaceholderText('example.com')).toBeInTheDocument();
    expect(mList).toHaveBeenCalledTimes(1);
  });
});
