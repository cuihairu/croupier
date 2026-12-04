/**
 * The PageStudio #13 resource filter dropdown: the options come
 * from the server-side aggregation endpoint (GET
 * /pages/resources), not derived from the current list; picking
 * one pushes resourceKey down to the list endpoint for a
 * re-fetch. Since #30 the list request carries the server-side
 * pagination window (page/pageSize) and all filters are pushed
 * down.
 */
import React from 'react';
import { App as AntdApp } from 'antd';
import { configure, fireEvent, render, screen, waitFor } from '@testing-library/react';
import PageStudio from '../index';
import { listPageDrafts, listPageResources } from '@/services/api/pages';
import type { PageDraftListParams, PageDraftListResult } from '@/services/api/pages';
import type { PageSpecDraftSummary } from '@/types/dashboard';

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
  return {
    __esModule: true,
    useIntl: () => ({ formatMessage, locale: 'zh-CN' }),
    getIntl: () => ({ formatMessage }),
    FormattedMessage: ({ defaultMessage }: { defaultMessage: string }) => defaultMessage,
    history: { push: jest.fn() },
  };
});

jest.mock('@/services/api/pages', () => ({
  __esModule: true,
  listPageDrafts: jest.fn(),
  listPageResources: jest.fn(),
  getPageDraft: jest.fn(),
  listPageVersions: jest.fn(),
  publishPageDraft: jest.fn(),
  regeneratePageDraft: jest.fn(),
  savePageDraft: jest.fn(),
  unpublishPage: jest.fn(),
  updatePageMenu: jest.fn(),
  bulkPublishPages: jest.fn(),
  bulkUnpublishPages: jest.fn(),
}));
jest.mock('@/services/api/menu', () => ({ __esModule: true, listMenus: jest.fn() }));
jest.mock('@/services/api/versioning', () => ({
  __esModule: true,
  getChangeChain: jest.fn(),
  getDiff: jest.fn(),
  mergeChanges: jest.fn(),
  rollbackDraft: jest.fn(),
  rollbackPublish: jest.fn(),
}));

// the heavy child-component stand-in: this case only cares about the filter dropdown and the list params
jest.mock('@/components/ProposalInbox', () => ({ __esModule: true, default: () => null }));
jest.mock('@/components/PageWorkflowGuide', () => ({ __esModule: true, default: () => null }));
jest.mock('@/components/MergeConflictModal', () => ({ __esModule: true, default: () => null }));
jest.mock('@/components/SelectorSync/SelectorSyncReportModal', () => ({
  __esModule: true,
  default: () => null,
}));

const mockedListDrafts = listPageDrafts as jest.MockedFunction<typeof listPageDrafts>;
const mockedListResources = listPageResources as jest.MockedFunction<typeof listPageResources>;

const draft = (pageKey: string, resourceKey?: string): PageSpecDraftSummary => ({
  pageKey,
  type: 'operation',
  resourceKey,
  title: { 'zh-CN': pageKey, 'en-US': pageKey },
  category: { key: resourceKey || 'misc', order: 0 },
  status: 'draft',
  draftRevision: 1,
  updatedAt: '2026-09-27T00:00:00Z',
});

const pageResult = (items: PageSpecDraftSummary[]): PageDraftListResult => ({
  items,
  total: items.length,
  page: 1,
  pageSize: 20,
});

/** The full list params the current UI emits (#30: filter + pagination window sent in the same request) */
const fullParams = (overrides: Partial<PageDraftListParams> = {}): PageDraftListParams => ({
  resourceKey: undefined,
  status: undefined,
  keyword: undefined,
  page: 1,
  pageSize: 20,
  ...overrides,
});

/** The resource filter dropdown is the toolbar's second combobox (the first is the status filter, #30). */
const resourceCombobox = (): HTMLElement => screen.getAllByRole('combobox')[1] as HTMLElement;

const openDropdownLabels = async (): Promise<(string | null)[]> => {
  fireEvent.mouseDown(resourceCombobox());
  await waitFor(() =>
    expect(document.querySelectorAll('.ant-select-dropdown .ant-select-item-option').length),
  );
  return Array.from(document.querySelectorAll('.ant-select-dropdown .ant-select-item-option')).map(
    (el) => el.textContent,
  );
};

/** Click a dropdown option by its display text (antd option content may be split across nodes; match with textContent). */
const clickOptionByText = async (text: string) => {
  fireEvent.mouseDown(resourceCombobox());
  await waitFor(() => {
    const contents = Array.from(
      document.querySelectorAll('.ant-select-dropdown .ant-select-item-option'),
    );
    expect(contents.some((el) => el.textContent === text)).toBe(true);
  });
  const target = Array.from(
    document.querySelectorAll('.ant-select-dropdown .ant-select-item-option'),
  ).find((el) => el.textContent === text);
  fireEvent.click(target as Element);
};

describe('PageStudio 资源过滤（#13）', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    mockedListResources.mockResolvedValue([
      { resourceKey: 'guild', pageCount: 1 },
      { resourceKey: 'player', pageCount: 2 },
    ]);
  });

  it('选项来自服务端聚合（带页面数），不从当前列表推导', async () => {
    mockedListDrafts.mockResolvedValue(pageResult([draft('player.manage', 'player')]));
    render(
      <AntdApp>
        <PageStudio />
      </AntdApp>,
    );
    await waitFor(() => expect(mockedListResources).toHaveBeenCalled());
    expect(await openDropdownLabels()).toEqual(['guild (1)', 'player (2)']);
  });

  it('选中资源后列表请求带 resourceKey 条件（下推服务端，含分页窗口）', async () => {
    mockedListDrafts.mockResolvedValue(
      pageResult([draft('player.manage', 'player'), draft('guild.manage', 'guild')]),
    );
    render(
      <AntdApp>
        <PageStudio />
      </AntdApp>,
    );
    await waitFor(() => expect(mockedListDrafts).toHaveBeenCalled());
    expect(mockedListDrafts.mock.calls[0][0]).toEqual(fullParams());

    fireEvent.mouseDown(resourceCombobox());
    await clickOptionByText('player (2)');

    await waitFor(() =>
      expect(mockedListDrafts).toHaveBeenLastCalledWith(fullParams({ resourceKey: 'player' })),
    );
  });

  it('清除资源过滤后恢复全量列表请求', async () => {
    mockedListDrafts.mockResolvedValue(pageResult([draft('player.manage', 'player')]));
    render(
      <AntdApp>
        <PageStudio />
      </AntdApp>,
    );
    await waitFor(() => expect(mockedListDrafts).toHaveBeenCalled());

    await clickOptionByText('player (2)');
    await waitFor(() =>
      expect(mockedListDrafts).toHaveBeenLastCalledWith(fullParams({ resourceKey: 'player' })),
    );

    // antd's clear handle is span.ant-select-clear (containing a close-circle icon), not a button
    fireEvent.mouseEnter(resourceCombobox());
    const clearBtn = await waitFor(() => {
      const el = document.querySelector('.ant-select-clear');
      expect(el).toBeTruthy();
      return el as Element;
    });
    fireEvent.click(clearBtn);

    await waitFor(() => expect(mockedListDrafts).toHaveBeenLastCalledWith(fullParams()));
  });
});
