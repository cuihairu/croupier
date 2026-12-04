/**
 * The incident registration page unit test
 * (docs/design/incident-reports.md section 6):
 * - the stat-card row: the weekly summary's compare rendering + the
 *   open count;
 * - the ProTable request conventions: filters passed (category/
 *   status/severity/source) + pagination, rows render the status Tag
 *   and the attribution columns;
 * - the detail drawer: claim -> transitionIncident(id,'acknowledged'),
 *   refresh after closing;
 * - the registration dialog: title/category required, the submit
 *   payload carries refType/refId and the idempotency key.
 *
 * Mock conventions: the incident services all mocked; @umijs/max uses
 * defaultMessage.
 */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor } from '@testing-library/react';
import IncidentsPage from '../index';
import {
  createIncident,
  fetchIncidentCategories,
  fetchIncidents,
  fetchIncidentReportSummary,
  transitionIncident,
  type IncidentItem,
} from '@/services/api/incident';

configure({ asyncUtilTimeout: 5000 });
jest.setTimeout(30000);

jest.mock('@umijs/max', () => ({
  __esModule: true,
  useIntl: () => ({
    formatMessage: ({ defaultMessage }: { defaultMessage?: string }) => defaultMessage || '',
  }),
  FormattedMessage: ({ defaultMessage }: { defaultMessage?: string }) => defaultMessage || '',
}));

jest.mock('@/services/api/incident', () => ({
  createIncident: jest.fn(),
  fetchIncidentCategories: jest.fn(),
  fetchIncidents: jest.fn(),
  fetchIncidentReportSummary: jest.fn(),
  transitionIncident: jest.fn(),
}));

const mCreate = createIncident as jest.MockedFunction<typeof createIncident>;
const mTrans = transitionIncident as jest.MockedFunction<typeof transitionIncident>;
const mList = fetchIncidents as jest.MockedFunction<typeof fetchIncidents>;
const mSummary = fetchIncidentReportSummary as jest.MockedFunction<
  typeof fetchIncidentReportSummary
>;
const mCats = fetchIncidentCategories as jest.MockedFunction<typeof fetchIncidentCategories>;

const ROW: IncidentItem = {
  id: 7,
  title: '支付回调堆积',
  categoryId: 1,
  categoryName: '可用性',
  subcategory: '依赖',
  severity: 'critical',
  status: 'open',
  source: 'alert',
  responsibleType: 'unknown',
  detectedAt: '2026-10-09T10:00:00Z',
  refType: 'alert',
  refId: 'HighErrorRate:10.0.0.1',
  createdBy: 'alice',
  createdAt: '2026-10-09T10:00:00Z',
  updatedAt: '2026-10-09T10:00:00Z',
};

beforeEach(() => {
  jest.clearAllMocks();
  mList.mockResolvedValue({ items: [ROW], total: 1 });
  mSummary.mockResolvedValue({
    period: 'week',
    periodKey: '2026-W41',
    start: '',
    end: '',
    generatedAt: '',
    metrics: {
      total: { value: 12, prev: { delta: 2, pct: 20 }, yoy: {} },
      duration: {},
      mttr: { value: 3600000, prev: {}, yoy: {} },
      recurrence: {},
    },
    incidents: 3,
    bugs: 9,
    categoryBreakdown: [],
    resolvedSample: 2,
    recurrenceChains: 1,
  });
  mCats.mockResolvedValue({
    items: [
      {
        id: 1,
        name: '可用性',
        slug: 'availability',
        sort: 1,
        leader: '',
        subcategories: ['依赖'],
        enabled: true,
        builtin: true,
        createdAt: '',
        updatedAt: '',
      },
    ],
    total: 1,
  });
  mTrans.mockResolvedValue({ ...ROW, status: 'acknowledged' });
  mCreate.mockResolvedValue({ ...ROW, id: 8 });
});

describe('Incidents 页', () => {
  it('统计卡 + 表格行渲染 + request 筛选口径', async () => {
    render(<IncidentsPage />);
    await screen.findByText('本周事故（含缺陷）');
    await waitFor(() => expect(screen.getByText('12')).toBeInTheDocument());
    await screen.findByText('支付回调堆积');
    expect(screen.getByText('alert')).toBeInTheDocument();
    // the open row's unattributed notice
    await screen.findByText('未归因');
    // the open count comes from the pageSize:1 probe
    await waitFor(() =>
      expect(mList).toHaveBeenCalledWith(expect.objectContaining({ status: 'open', pageSize: 1 })),
    );
    // the ProTable request: the first screen has no filters
    expect(mList).toHaveBeenCalledWith(expect.objectContaining({ page: 1 }));
  });

  it('详情抽屉：认领调 transition，成功后关抽屉', async () => {
    render(<IncidentsPage />);
    fireEvent.click(await screen.findByText('支付回调堆积'));
    const ack = await screen.findByRole('button', { name: /认\s*领/ });
    fireEvent.click(ack);
    await waitFor(() => expect(mTrans).toHaveBeenCalledWith(7, 'acknowledged'));
    await waitFor(() => {
      // onChanged -> the drawer closes + the stats refresh
      expect(screen.queryByRole('button', { name: /认\s*领/ })).toBeNull();
    });
    expect(mSummary).toHaveBeenCalledTimes(2); // once on mount + once on onChanged
  });

  it('登记弹窗：提交载荷带 refType/refId/幂等键', async () => {
    render(<IncidentsPage />);
    fireEvent.click(await screen.findByRole('button', { name: /登记事故/ }));
    // the antd6 Modal title double-renders (the aria snapshot)
    expect((await screen.findAllByText('登记事故')).length).toBeGreaterThan(0);
    // fill the title
    const titleInput = document.querySelector<HTMLInputElement>('.ant-modal input#title');
    fireEvent.change(titleInput!, { target: { value: '手工登记' } });
    // pick the category (antd6 Select: open then click the option)
    const selects = document.querySelectorAll<HTMLDivElement>('.ant-modal .ant-select');
    fireEvent.mouseDown(selects[0]);
    const opt = await screen.findByText('可用性', { selector: '.ant-select-item-option-content' });
    fireEvent.click(opt);
    // refType is a Select (the 5th): pick bug
    fireEvent.mouseDown(selects[4]);
    const refOpt = await screen.findByText('bug', { selector: '.ant-select-item-option-content' });
    fireEvent.click(refOpt);
    fireEvent.change(document.querySelector<HTMLInputElement>('.ant-modal input#refId')!, {
      target: { value: 'bug-1' },
    });
    fireEvent.change(document.querySelector<HTMLInputElement>('.ant-modal input#incidentKey')!, {
      target: { value: 'k-1' },
    });
    const ok = screen.getByRole('button', { name: /OK|确\s*定/ });
    fireEvent.click(ok);
    await waitFor(() => expect(mCreate).toHaveBeenCalled());
    expect(mCreate).toHaveBeenCalledWith(
      expect.objectContaining({
        title: '手工登记',
        categoryId: 1,
        refType: 'bug',
        refId: 'bug-1',
        incidentKey: 'k-1',
      }),
    );
  });
});
