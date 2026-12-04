/**
 * The Assignments execution-gate semantics explainer
 * regression (OPEN-ISSUES #36 / BUG-032).
 *
 * After the backend's EnsureFunctionAssigned landed the
 * "open by default / assignment records form the whitelist"
 * semantics, the assignments page must explain it clearly
 * (user feedback #36 item 3); otherwise both the old
 * impression that "unassigned can still invoke" and the
 * new "403 after assignment" behavior would read like
 * bugs.
 */
import React from 'react';
import { render, screen } from '@testing-library/react';
import { App, ConfigProvider } from 'antd';
import AssignmentsPage from '../index';
import zhAssignments from '@/locales/zh-CN/assignments';
import enAssignments from '@/locales/en-US/assignments';
import { setScope } from '@/stores/scope';

jest.mock('@/services/api', () => ({
  listDescriptors: jest.fn().mockResolvedValue({ functions: [] }),
  fetchAssignments: jest.fn().mockResolvedValue({ assignments: {} }),
  fetchAssignmentsHistory: jest.fn().mockResolvedValue({ items: [], total: 0 }),
  setAssignments: jest.fn().mockResolvedValue({ ok: true }),
}));

// the catalog master-switch state source (the hook degrades via .catch; here an empty set directly)
jest.mock('@/services/api/functions-enhanced', () => ({
  getFunctionSummary: jest.fn().mockResolvedValue([]),
}));

jest.mock('@umijs/max', () => ({
  FormattedMessage: ({ defaultMessage }: { defaultMessage?: string }) => (
    <>{defaultMessage ?? ''}</>
  ),
  useIntl: () => ({
    formatMessage: (opts: { defaultMessage?: string }, values?: Record<string, string>) => {
      let text = opts.defaultMessage ?? '';
      if (values) {
        for (const [k, v] of Object.entries(values)) text = text.replace(`{${k}}`, v);
      }
      return text;
    },
  }),
  getIntl: () => ({
    formatMessage: (opts: { defaultMessage?: string }) => opts.defaultMessage ?? '',
  }),
  useModel: () => ({ initialState: { currentUser: { access: '*' } } }),
  history: { push: jest.fn(), replace: jest.fn() },
}));

describe('Assignments 执行闸门语义说明（#36 ③）', () => {
  it('页面渲染执行闸门 Alert：默认开放 / 白名单 / 403 / 清空恢复', () => {
    render(
      <App>
        <ConfigProvider>
          <AssignmentsPage />
        </ConfigProvider>
      </App>,
    );

    expect(screen.getByText('执行闸门')).toBeInTheDocument();
    const description = screen.getByText(/默认开放所有函数/);
    expect(description).toHaveTextContent('白名单');
    expect(description).toHaveTextContent('函数未开放执行权限');
    expect(description).toHaveTextContent('清空列表保存即恢复默认开放');
  });

  it('zh/en locale 均定义闸门语义键（en 不得回落中文 defaultMessage）', () => {
    for (const dict of [zhAssignments, enAssignments]) {
      const record = dict as Record<string, string>;
      expect(record['pages.assignments.gate.title']).toBeTruthy();
      expect(record['pages.assignments.gate.description']).toBeTruthy();
    }
    expect(enAssignments['pages.assignments.gate.title']).toBe('Execution gate');
    expect(zhAssignments['pages.assignments.gate.title']).toBe('执行闸门');
  });
});

// the scope store needs initializing (the page's useScope reads it); mounting up front avoids empty-scope noise
beforeAll(() => {
  setScope({ gameId: 'default', env: 'dev' });
});
