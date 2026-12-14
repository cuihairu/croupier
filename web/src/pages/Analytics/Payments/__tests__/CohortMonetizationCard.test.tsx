/**
 * CohortMonetizationCard unit test (DATA-035 / DATA-036).
 *
 * Locked contracts:
 * - Mount queries both endpoints with days=60 & windows=1,7,30 (+ the page's
 *   date range when set) and renders first-purchase conversion and per-
 *   currency realized LTV side by side;
 * - Immature / unavailable windows render their state label and '-' for
 *   the rate / LTV, never "0.00%" or "0.00";
 * - A 503 from the warehouse renders the disabled guidance instead of an
 *   empty table;
 * - CSV export writes both sheets with the exact reconciled numbers.
 */
import React from 'react';
import dayjs from 'dayjs';
import { configure, fireEvent, render, screen, waitFor } from '@testing-library/react';
import CohortMonetizationCard from '../CohortMonetizationCard';
import { fetchFirstPurchaseCohorts, fetchLTVCohorts } from '@/services/api/analytics';
import { exportToXLSX } from '@/utils/export';

jest.setTimeout(20000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/analytics', () => ({
  fetchFirstPurchaseCohorts: jest.fn(),
  fetchLTVCohorts: jest.fn(),
}));

jest.mock('@/utils/export', () => ({
  exportToXLSX: jest.fn().mockResolvedValue(undefined),
}));

jest.mock('@umijs/max', () => ({
  useIntl: () => ({
    formatMessage: (
      opts: { defaultMessage?: string; id?: string },
      values?: Record<string, unknown>,
    ) =>
      Object.entries(values || {}).reduce(
        (msg: string, [k, v]) => msg.split(`{${k}}`).join(String(v)),
        opts.defaultMessage ?? opts.id ?? '',
      ),
  }),
  FormattedMessage: ({ defaultMessage }: { defaultMessage?: string }) => (
    <>{defaultMessage ?? ''}</>
  ),
}));

const mFP = fetchFirstPurchaseCohorts as jest.MockedFunction<typeof fetchFirstPurchaseCohorts>;
const mLTV = fetchLTVCohorts as jest.MockedFunction<typeof fetchLTVCohorts>;
const mExport = exportToXLSX as jest.MockedFunction<typeof exportToXLSX>;

const FP_RESP = {
  cohorts: [
    {
      cohortDay: '2026-09-01',
      windowDays: 1,
      state: 'computed',
      users: 5,
      convertedUsers: 2,
      rate: 0.4,
      refundedAfterFirstPurchase: 1,
      observationFrom: '2026-08-31T16:00:00Z',
      observationTo: '2026-09-01',
    },
    {
      cohortDay: '2026-10-08',
      windowDays: 1,
      state: 'immature',
      users: 1,
      convertedUsers: 1,
      rate: null,
      refundedAfterFirstPurchase: 0,
      observationFrom: '2026-10-07T16:00:00Z',
      observationTo: '2026-10-08',
    },
  ],
  meta: { timezone: 'Asia/Shanghai', coveredThrough: '2026-10-08', note: 'realized only' },
};

const LTV_RESP = {
  currencies: ['USD'],
  cohorts: [
    {
      cohortDay: '2026-09-01',
      windowDays: 1,
      currency: 'USD',
      state: 'computed',
      users: 5,
      payers: 1,
      grossCents: 100,
      refundsCents: 0,
      netCents: 100,
      netLtvCents: 20,
    },
    {
      cohortDay: '2026-09-01',
      windowDays: 7,
      currency: 'USD',
      state: 'computed',
      users: 5,
      payers: 2,
      grossCents: 400,
      refundsCents: 100,
      netCents: 300,
      netLtvCents: 60,
    },
    {
      cohortDay: '2026-10-08',
      windowDays: 1,
      currency: 'USD',
      state: 'immature',
      users: 1,
      payers: 0,
      grossCents: 0,
      refundsCents: 0,
      netCents: 0,
      netLtvCents: null,
    },
  ],
  meta: { timezone: 'Asia/Shanghai', coveredThrough: '2026-10-08' },
};

beforeEach(() => {
  jest.clearAllMocks();
  mFP.mockResolvedValue(FP_RESP as never);
  mLTV.mockResolvedValue(LTV_RESP as never);
});

describe('CohortMonetizationCard', () => {
  it('默认参数拉取并渲染首充转化与分币种实际 LTV；未成熟行不显示 0.00', async () => {
    render(<CohortMonetizationCard />);
    await waitFor(() => expect(mFP).toHaveBeenCalledWith({ days: 60, windows: '1,7,30' }));
    expect(mLTV).toHaveBeenCalledWith({ days: 60, windows: '1,7,30' });

    await screen.findAllByText('2026-09-01');
    expect(screen.getAllByText('2026-09-01')).toHaveLength(3); // 1 fp + 2 ltv
    expect(screen.getByText('40.00%')).toBeInTheDocument();
    expect(screen.getByText('20.00')).toBeInTheDocument();
    expect(screen.getByText('300 (400 - 100)')).toBeInTheDocument();
    expect(screen.getByText('60.00')).toBeInTheDocument();

    // Immature rows: label shown, no fabricated 0.00% or 0.00 number.
    expect(screen.getAllByText('未成熟')).toHaveLength(2);
    expect(screen.queryByText('0.00%')).toBeNull();
    expect(screen.queryByText('0.00')).toBeNull();
    expect(screen.getByText('业务时区: Asia/Shanghai')).toBeInTheDocument();
  });

  it('传入日期范围 → 透传 startDate/endDate', async () => {
    render(
      <CohortMonetizationCard
        range={[dayjs('2026-09-01T00:00:00Z'), dayjs('2026-09-30T00:00:00Z')]}
      />,
    );
    await waitFor(() =>
      expect(mFP).toHaveBeenCalledWith(
        expect.objectContaining({
          startDate: dayjs('2026-09-01T00:00:00Z').toISOString(),
          endDate: dayjs('2026-09-30T00:00:00Z').toISOString(),
        }),
      ),
    );
  });

  it('503 → 仓库未启用提示，不渲染空表冒充无数据', async () => {
    mFP.mockRejectedValue({ response: { status: 503 } } as never);
    mLTV.mockRejectedValue({ response: { status: 503 } } as never);
    render(<CohortMonetizationCard />);

    expect(await screen.findByText('分析仓库未启用')).toBeInTheDocument();
    expect(screen.queryByText('注册业务日')).toBeNull();
  });

  it('导出 CSV：两个 sheet 对账数值原样写出，未成熟留空', async () => {
    render(<CohortMonetizationCard />);
    await screen.findAllByText('2026-09-01');

    fireEvent.click(screen.getByRole('button', { name: /导出 Cohort CSV/ }));
    await waitFor(() => expect(mExport).toHaveBeenCalledTimes(1));
    const [filename, sheets] = mExport.mock.calls[0] as [
      string,
      Array<{ sheet: string; rows: Array<Array<string | number>> }>,
    ];
    expect(filename).toBe('cohort_monetization.csv');
    expect(sheets[0].rows).toEqual([
      [
        'cohort_day',
        'window_days',
        'state',
        'users',
        'converted_users',
        'rate',
        'refunded_after_first',
      ],
      ['2026-09-01', 1, 'computed', 5, 2, 0.4, 1],
      ['2026-10-08', 1, 'immature', 1, 1, '', 0],
    ]);
    expect(sheets[1].rows[2]).toEqual([
      '2026-09-01',
      7,
      'USD',
      'computed',
      5,
      2,
      400,
      100,
      300,
      60,
    ]);
    expect(sheets[1].rows[2][9]).toBe(60);
    expect(sheets[1].rows[3]).toEqual(['2026-10-08', 1, 'USD', 'immature', 1, 0, 0, 0, 0, '']);
  });
});
