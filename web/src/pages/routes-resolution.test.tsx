import { act, render, screen } from '@testing-library/react';
import LoginLogsPage from './Admin/LoginLogs';
import OperationLogsPage from './Admin/OperationLogs';
import TicketDetailPage from './Support/Tickets/Detail';
import RiskStrategiesPage from './Risk/Strategies';

jest.mock('@/services/api', () => ({
  listAudit: jest.fn().mockResolvedValue({ events: [] }),
}));

jest.mock('@/services/api/support', () => ({
  getTicket: jest.fn().mockResolvedValue({}),
  listTicketComments: jest.fn().mockResolvedValue({ comments: [] }),
  updateTicket: jest.fn(),
  deleteTicket: jest.fn(),
  addTicketComment: jest.fn(),
  transitionTicket: jest.fn(),
  // #25 the related defect: the detail page's newly introduced related read/write
  listTicketBugs: jest.fn().mockResolvedValue([]),
  linkTicketBug: jest.fn().mockResolvedValue(undefined),
  unlinkTicketBug: jest.fn().mockResolvedValue(undefined),
}));

jest.mock('@/services/api/storage', () => ({ uploadAsset: jest.fn() }));

// Risk/Strategies render directly: the service fully resolves (App.useApp's message is not
// reached); locks the real page rather than a placeholder.
jest.mock('@/services/api/opsCapture', () => ({
  getCaptureGates: jest.fn().mockResolvedValue({ key: 'capture.gates', version: 0, content: '' }),
  listCaptureGatesVersions: jest.fn().mockResolvedValue([]),
  rollbackCaptureGates: jest.fn().mockResolvedValue({ version: 2 }),
}));
jest.mock('@/services/api/ops', () => ({
  listOpsNodes: jest.fn().mockResolvedValue({ nodes: [] }),
}));

// the full-page render case hits the default 5s per-case budget under coverage instrumentation load
// (isolated runs stay green); relaxed the same way as the Ops/Jobs heavy suites
jest.setTimeout(20000);

jest.mock('@umijs/max', () => ({
  history: { push: jest.fn() },
  useParams: () => ({ id: 'ticket-1' }),
  useModel: () => ({ initialState: { currentUser: { name: 'tester' } } }),
  // same contract as tests/setupTests.jsx's global mock: returns defaultMessage,
  // and does {placeholder} interpolation (real intl behavior), for asserting ICU template strings like "ticket detail #{id}"
  useIntl: () => ({
    formatMessage: ({ defaultMessage }, values) =>
      Object.entries(values || {}).reduce(
        (msg: string, [key, val]) => msg.split(`{${key}}`).join(String(val)),
        defaultMessage,
      ),
  }),
  FormattedMessage: ({ defaultMessage }) => defaultMessage,
}));

describe('configured page route modules', () => {
  test.each([
    ['Admin/LoginLogs', LoginLogsPage, /登录日志/],
    ['Admin/OperationLogs', OperationLogsPage, /操作日志/],
    ['Support/Tickets/Detail', TicketDetailPage, /工单详情/],
    ['Risk/Strategies', RiskStrategiesPage, /风控策略/],
  ])('%s resolves to the real page instead of a placeholder', async (_route, Component, title) => {
    await act(async () => {
      render(<Component />);
    });

    expect(screen.getByText(title)).toBeInTheDocument();
    expect(screen.queryByText(/建设中|敬请期待/)).not.toBeInTheDocument();
  });
});
