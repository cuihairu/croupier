/** The PreviewDrawer onExecute contract (the round-7
 * coverage patrol, filling the L32-38 throw callback):
 * the preview state never executes a function --
 * PageRenderer's execute entry must receive the "go to
 * the run console" rejection error (same semantics as
 * the EditorModal preview, sharing the
 * editor.previewExecuteError copy key).
 * PageRenderer is replaced by a module stub: the stub
 * renders a button that triggers onExecute and captures
 * the rejection; the contract under test (throw + intl
 * copy) lives entirely in PreviewDrawer, the stub only
 * replacing the subtree render. */
import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { App } from 'antd';
import PreviewDrawer from '../PreviewDrawer';
import type { PageExecuteFn } from '@/types/dashboard';
import type { PageSpecDraft } from '@/types/dashboard';

jest.mock('@/components/PageRenderer', () => {
  // require('react') inside the factory body (a jest.mock factory may not reference outer-scope variables)
  // eslint-disable-next-line @typescript-eslint/no-var-requires
  const { useState } = require('react') as typeof import('react');
  return {
    __esModule: true,
    default: function MockPageRenderer(props: { onExecute?: PageExecuteFn }) {
      const [err, setErr] = useState('');
      return (
        <div>
          <button
            onClick={() => {
              props
                .onExecute?.('b1', {} as Parameters<PageExecuteFn>[1])
                .catch((e: unknown) => setErr(e instanceof Error ? e.message : String(e)));
            }}
          >
            mock-run
          </button>
          <span data-testid="exec-err">{err}</span>
        </div>
      );
    },
  };
});

const draft = (pageKey = 'op.a'): PageSpecDraft => ({
  pageKey,
  type: 'operation',
  title: { 'zh-CN': pageKey, 'en-US': pageKey },
  category: { key: 'misc', order: 0 },
  status: 'draft',
  draftRevision: 1,
  updatedAt: '2026-09-27T00:00:00Z',
});

describe('PreviewDrawer onExecute 契约', () => {
  it('draft 预览态：执行入口被拒绝并透出引导文案（预览不执行函数）', async () => {
    render(
      <App>
        <PreviewDrawer open draft={draft()} onClose={jest.fn()} />
      </App>,
    );
    expect(screen.getByText('页面预览')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'mock-run' }));
    // the thrown message comes from intl (editor.previewExecuteError); the stub captures the rejection and shows it
    expect(
      await screen.findByText(/Page Studio 预览不执行函数；发布后请在运行控制台执行/),
    ).toBeInTheDocument();
  });

  it('draft=null：空态占位（请选择页面）', () => {
    render(
      <App>
        <PreviewDrawer open draft={null} onClose={jest.fn()} />
      </App>,
    );
    expect(screen.getByText('请选择页面')).toBeInTheDocument();
  });
});
