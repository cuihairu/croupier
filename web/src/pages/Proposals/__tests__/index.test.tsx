/**
 * The legacy-link redirect page unit test (the coverage
 * gap round: Proposals/index.tsx 13 lines 0% -> closed,
 * the last zero-test page directory site-wide -- from
 * now on web/src/pages has no zero-test page).
 *
 * Locked contract:
 * - on mount,
 *   history.replace(`/functions/pages${location.search}`)
 *   -- an old /proposals link's query is translated
 *   as-is to the page-workbench entry;
 * - the component renders null (no DOM output);
 * - a location.search change -> the effect deps trigger
 *   a second replace (the new query translated).
 *
 * Mock conventions: @umijs/max mocks history.replace +
 * useLocation (search mutable); the page has no UI
 * dependencies (no antd/pro-components/App
 * consumption). Proven pit: the jest.mock factory
 * executes along the import chain before the const
 * declarations (TDZ) -- the jest.fn must be defined
 * inside the factory, and the test side grabs the
 * handle via the mocked module's own exports (a
 * mock-prefixed variable cannot save a reference inside
 * the factory).
 *
 * Current-state lock / boundary: no registered
 * unreachable branches -- 13 lines of straight-line
 * logic; both effect dep states (initial/changed) are
 * really constructed.
 */
import React from 'react';
import { render, waitFor } from '@testing-library/react';
import ProposalsPage from '../index';
import { history, useLocation } from '@umijs/max';

jest.mock('@umijs/max', () => ({
  history: { replace: jest.fn() },
  useLocation: jest.fn(),
}));

const mReplace = history.replace as jest.MockedFunction<typeof history.replace>;
const mLocation = useLocation as jest.MockedFunction<typeof useLocation>;

describe('旧链接兼容跳转 /proposals → /functions/pages', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    mLocation.mockReturnValue({ search: '?a=1' });
  });

  it('挂载即 replace 转译（query 原样保留）+ 渲染 null', async () => {
    const { container } = render(<ProposalsPage />);

    await waitFor(() => expect(mReplace).toHaveBeenCalledWith('/functions/pages?a=1'));
    expect(mReplace).toHaveBeenCalledTimes(1);
    expect(container.firstChild).toBeNull(); // the component has no DOM output
  });

  it('search 变化 → effect 依赖触发二次 replace（新 query）', async () => {
    const { rerender } = render(<ProposalsPage />);
    await waitFor(() => expect(mReplace).toHaveBeenCalledWith('/functions/pages?a=1'));

    mLocation.mockReturnValue({ search: '?tab=v2&x=9' });
    rerender(<ProposalsPage />);
    await waitFor(() => expect(mReplace).toHaveBeenLastCalledWith('/functions/pages?tab=v2&x=9'));
    expect(mReplace).toHaveBeenCalledTimes(2);
  });
});
