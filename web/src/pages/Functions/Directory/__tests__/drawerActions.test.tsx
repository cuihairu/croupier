/**
 * The function-directory row detail drawer actions (hook
 * level, avoiding the whole-page heavy components):
 * the "version history" action goes straight to that
 * function's detail page ?tab=versions (the contract
 * version history), while the "detail page" action keeps
 * jumping to the detail home. The drawer previously offered
 * only "detail page / invoke function", so the user could
 * not reach the version history from the directory page in
 * one step.
 */
import React from 'react';
import { App as AntdApp } from 'antd';
import { configure, fireEvent, render, screen, waitFor } from '@testing-library/react';
import useDirectoryPage from '../useDirectoryPage';
import { history } from '@umijs/max';
import { listFunctionInstances } from '@/services/api';

configure({ asyncUtilTimeout: 5000 });
jest.setTimeout(20000);

jest.mock('@umijs/max', () => {
  const formatMessage = jest.fn(
    ({ defaultMessage }: { defaultMessage: string }, values?: Record<string, unknown>) =>
      Object.entries(values || {}).reduce(
        (msg: string, [key, val]) => msg.split(`{${key}}`).join(String(val)),
        defaultMessage,
      ),
  );
  // a stable reference must be returned: useDirectoryPage's fetch effect depends on intl,
  // and a fresh object per render would rebuild it endlessly (Maximum update depth).
  const intl = { formatMessage };
  return {
    __esModule: true,
    useIntl: () => intl,
    getIntl: () => intl,
    FormattedMessage: ({ defaultMessage }: { defaultMessage: string }) => defaultMessage,
    history: { push: jest.fn() },
  };
});

jest.mock('@/services/api', () => ({
  listDescriptors: jest.fn().mockResolvedValue({ functions: [] }),
  listFunctionInstances: jest.fn(),
}));

jest.mock('@/services/api/functions-enhanced', () => ({
  getFunctionSummary: jest.fn().mockResolvedValue([]),
}));

// PageSchemaRenderer's dependency graph is too heavy (the whole-page schema render chain); the test target is
// drawerActions' key-routing branch rather than the renderer itself -- replicated minimally by behavior.
jest.mock('@/components/page-schema/PageSchemaRenderer', () => ({
  renderSchemaActions: (
    props: { onAction: (key: string) => void; flags: Record<string, boolean> },
    actions: Array<{ key: string; label: string; disabledWhen?: string[] }>,
  ) =>
    actions.map((action) => (
      <button
        key={action.key}
        type="button"
        disabled={action.disabledWhen?.some((flag) => props.flags[flag])}
        onClick={() => props.onAction(action.key)}
      >
        {action.label}
      </button>
    )),
}));

jest.mock('@/components/page-schema/icons', () => ({
  resolveSchemaIcon: () => null,
}));

const mockInstances = jest.mocked(listFunctionInstances);
const mockPush = jest.mocked(history.push);

function Harness() {
  const page = useDirectoryPage();
  return (
    <div>
      <button
        type="button"
        data-testid="open-detail"
        onClick={() =>
          page.handleViewDetail({ id: 'player.list', enabled: true, tags: [] } as never)
        }
      >
        open
      </button>
      <div data-testid="drawer-extra">{page.drawerActions}</div>
    </div>
  );
}

describe('函数目录详情抽屉动作', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    mockInstances.mockResolvedValue({ instances: [] } as never);
  });

  const openDrawer = async () => {
    render(
      <AntdApp>
        <Harness />
      </AntdApp>,
    );
    fireEvent.click(screen.getByTestId('open-detail'));
    await waitFor(() => {
      expect(screen.getByTestId('drawer-extra').querySelectorAll('button').length).toBeGreaterThan(
        0,
      );
    });
  };

  it('「变更历史」直达详情页 ?tab=versions', async () => {
    await openDrawer();
    const button = await screen.findByRole('button', { name: /变更历史/ });
    fireEvent.click(button);
    await waitFor(() => {
      expect(mockPush).toHaveBeenCalledWith('/functions/player.list?tab=versions');
    });
  });

  it('「详情页」跳转详情首页（回归）', async () => {
    await openDrawer();
    const button = await screen.findByRole('button', { name: /详情页/ });
    fireEvent.click(button);
    await waitFor(() => {
      expect(mockPush).toHaveBeenCalledWith('/functions/player.list');
    });
  });
});
