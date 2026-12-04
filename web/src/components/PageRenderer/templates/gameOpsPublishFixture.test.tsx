/** C2: the PageRenderer fixture chain extended -- proposal acceptance /
 * publish-snapshot generation / console execution read-back /
 * unpublished draft protection.
 *
 * Reusing gameOpsCrudFixture's player-workbench base Spec and the
 * gameOpsDemo in-memory data, with no real Dashboard API attached, this
 * proves mechanics only:
 *  (1) accept-and-publish moves a pending proposal to accepted and
 *      produces an immutable snapshot;
 *  (2) the snapshot freezes
 *      version/rendererSchemaVersion/bindingContracts;
 *  (3) the console enters ResourcePageRenderer from a PublishedPageSpec,
 *      executes, and reads the list back;
 *  (4) a page that only landed a draft without publishing stays out of
 *      the console's published face, and execute is protected-refused.
 *
 * Real game pages and real-browser E2E live in a separate environment;
 * this fixture passing does not claim C2 delivery.
 *
 * @module components/PageRenderer/templates/gameOpsPublishFixture
 */

import React from 'react';
import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import { App } from 'antd';
import ResourcePageRenderer from '@/components/PageRenderer/ResourcePageRenderer';
import { playerManagePageSpec } from './playerManage';
import { createPlayerManageDemoExecute } from './playerManage';
import { createGameOpsDemoStore } from './gameOpsDemoData';
import type {
  BindingContractSnapshot,
  BindingExecutionContext,
  PageExecuteFn,
  PageExecutionResult,
  PageProposal,
  PageSpec,
  PageSpecDraft,
  PublishedPageSpec,
} from '@/types/dashboard';

jest.mock('@/components/PageRenderer', () => ({
  __esModule: true,
  default: () => null,
}));

jest.mock('@/components/SchemaFormRenderer', () => {
  const formMockState = { validate: true, values: {} as Record<string, unknown> };
  const Stub = React.forwardRef<unknown, Record<string, unknown>>((_props, ref) => {
    React.useImperativeHandle(ref, () => ({
      validate: () => formMockState.validate,
      getValues: () => formMockState.values,
      getSubmitValues: () => formMockState.values,
    }));
    return <div data-testid="schema-form-stub" />;
  });
  Stub.displayName = 'SchemaFormRendererStub';
  return { __esModule: true, default: Stub, formMockState };
});

jest.mock('@ant-design/pro-components', () => {
  const ProTableStub = ({
    request,
    columns,
    rowKey,
    actionRef,
    toolBarRender,
    headerTitle,
    pagination,
  }: {
    request?: (params: Record<string, unknown>) => Promise<{ data: unknown[]; total: number }>;
    columns?: Array<{
      key?: string;
      dataIndex?: string;
      render?: (dom: unknown, record: Record<string, unknown>) => React.ReactNode;
    }>;
    rowKey?: (record: Record<string, unknown>) => string;
    actionRef?: React.MutableRefObject<{ reload?: () => void } | null>;
    toolBarRender?: () => React.ReactNode[];
    headerTitle?: React.ReactNode;
    pagination?:
      false | { showTotal?: (total: number) => React.ReactNode; defaultPageSize?: number };
  }) => {
    const [rows, setRows] = React.useState<Record<string, unknown>[]>([]);
    const reload = React.useCallback(() => {
      void request?.({}).then((r) => setRows(r.data as Record<string, unknown>[]));
    }, [request]);
    React.useEffect(() => {
      void reload();
    }, [reload]);
    React.useEffect(() => {
      if (actionRef) actionRef.current = { reload };
    }, [actionRef, reload]);
    return (
      <div>
        <div data-testid="protable-title">{headerTitle}</div>
        <div>{toolBarRender?.()}</div>
        <div data-testid="rows-loaded" data-count={String(rows.length)} />
        {pagination ? (
          <div data-testid="pagination-bar">{pagination.showTotal?.(rows.length)}</div>
        ) : null}
        <table>
          <tbody>
            {rows.map((row) => (
              <tr key={rowKey?.(row) ?? 'row'}>
                {columns?.map((column) => (
                  <td key={column.key ?? ''}>
                    {column.render
                      ? column.render(null, row)
                      : String(row[column.dataIndex ?? ''] ?? '')}
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    );
  };
  const ProDescriptionsStub = ({ children }: { children?: React.ReactNode }) => (
    <div data-testid="prodescriptions">{children}</div>
  );
  (
    ProDescriptionsStub as unknown as {
      Item: React.FC<{ label?: React.ReactNode; children?: React.ReactNode }>;
    }
  ).Item = ({ label, children }) => (
    <div data-testid="prodescriptions-item">
      <span>{label}</span>
      <span>{children}</span>
    </div>
  );
  const PageContainerStub = ({ children }: { children?: React.ReactNode }) => <div>{children}</div>;
  const ProFormShellStub: React.FC<{
    open?: boolean;
    title?: React.ReactNode;
    children?: React.ReactNode;
    onOpenChange?: (open: boolean) => void;
    onFinish?: (values: Record<string, unknown>) => Promise<boolean>;
  }> = ({ open, title, children, onOpenChange, onFinish }) => {
    if (!open) return null;
    return (
      <div data-testid="proform-shell">
        {title}
        {children}
        <button type="button" onClick={() => onOpenChange?.(false)}>
          Cancel
        </button>
        <button type="button" onClick={() => void onFinish?.({})}>
          OK
        </button>
      </div>
    );
  };
  return {
    ProTable: jest.fn(ProTableStub),
    ProDescriptions: ProDescriptionsStub,
    PageContainer: PageContainerStub,
    ModalForm: ProFormShellStub,
    DrawerForm: ProFormShellStub,
  };
});

const { formMockState } = jest.requireMock('@/components/SchemaFormRenderer') as {
  formMockState: { validate: boolean; values: Record<string, unknown> };
};

const PLAYER_PAGE_KEY = 'template--player-manage';
const PLAYER_PROPOSAL_KEY = 'resource:players';
const PUBLISHED_AT = '2026-10-28T08:00:00.000Z';

function cloneSpec(spec: PageSpec): PageSpec {
  return JSON.parse(JSON.stringify(spec)) as PageSpec;
}

function buildPlayerProposal(): PageProposal {
  return {
    id: 1,
    gameId: 'fixture-game',
    env: 'development',
    proposalKey: PLAYER_PROPOSAL_KEY,
    pageKey: PLAYER_PAGE_KEY,
    pageType: 'resource',
    resourceKey: 'players',
    quality: 'ready',
    generatorVersion: 'page-generator:1',
    functionDigest: 'fixture-fn-digest-v1',
    semanticsDigest: 'fixture-sem-digest-v1',
    title: playerManagePageSpec.title,
    description: playerManagePageSpec.description,
    pageSpec: cloneSpec(playerManagePageSpec),
    diagnostics: [],
    status: 'pending',
    updatedAt: '2026-10-28T00:00:00.000Z',
  };
}

function buildBindingContracts(spec: PageSpec): BindingContractSnapshot[] {
  return spec.bindings.map((binding) => ({
    bindingId: binding.id,
    functionId: binding.functionId,
    functionVersion: 'fixture:v1',
    inputSchemaDigest: `fixture:${binding.id}:in`,
    outputSchemaDigest: `fixture:${binding.id}:out`,
    risk: 'warning',
    permission: `pages:execute:${binding.functionId}`,
    approval: { required: false },
    executionMode: binding.execution.mode,
    rendererSchemaVersion: 'page-spec:1',
  }));
}

/** The in-memory publish-chain fixture: proposal -> accept-and-publish snapshot -> the draft store -> the console execution face. */
function createConsolePublishFixture() {
  const published = new Map<string, PublishedPageSpec>();
  const drafts = new Map<string, PageSpecDraft>();
  let versionSeq = 0;
  return {
    publish(proposal: PageProposal): PublishedPageSpec {
      versionSeq += 1;
      const snapshot: PublishedPageSpec = {
        ...cloneSpec(proposal.pageSpec),
        gameId: proposal.gameId,
        env: proposal.env,
        version: versionSeq,
        publishedAt: PUBLISHED_AT,
        publishedBy: 'fixture-operator',
        rendererSchemaVersion: 'page-spec:1',
        baseProposalKey: proposal.proposalKey,
        baseProposalVersion: versionSeq,
        functionDigest: proposal.functionDigest,
        semanticsDigest: proposal.semanticsDigest,
        generatorVersion: proposal.generatorVersion,
        bindingContracts: buildBindingContracts(proposal.pageSpec),
      };
      published.set(snapshot.pageKey, snapshot);
      proposal.status = 'accepted';
      return snapshot;
    },
    saveManualDraft(draft: PageSpecDraft): void {
      drafts.set(draft.pageKey, draft);
    },
    getDraft(pageKey: string): PageSpecDraft | undefined {
      return drafts.get(pageKey);
    },
    getPublished(pageKey: string): PublishedPageSpec | undefined {
      return published.get(pageKey);
    },
    execute(
      pageKey: string,
      bindingId: string,
      context: BindingExecutionContext,
      executor: PageExecuteFn,
    ): Promise<PageExecutionResult> {
      if (!published.has(pageKey)) {
        return Promise.reject(new Error(`草稿未发布，控制台不可执行：${pageKey}`));
      }
      return executor(bindingId, context);
    },
  };
}

describe('C2 gameOps 发布链 fixture：提案→快照→控制台', () => {
  beforeEach(() => {
    formMockState.validate = true;
    formMockState.values = {};
  });

  it('提案接受 → 发布快照生成 → 控制台执行回读（草稿不回流快照）', async () => {
    const proposal = buildPlayerProposal();
    expect(proposal.status).toBe('pending');
    const fixture = createConsolePublishFixture();
    const store = createGameOpsDemoStore();
    const executor = jest.fn(createPlayerManageDemoExecute(store));
    const onExecute = ((bindingId: string, context: BindingExecutionContext) =>
      fixture.execute(
        PLAYER_PAGE_KEY,
        bindingId,
        context,
        executor as unknown as PageExecuteFn,
      )) as PageExecuteFn;

    // (1) proposal acceptance: accept-and-publish lands accepted equivalently, producing a publish-identity snapshot
    const snapshot = fixture.publish(proposal);
    expect(proposal.status).toBe('accepted');
    expect(snapshot.pageKey).toBe(PLAYER_PAGE_KEY);
    expect(snapshot.baseProposalKey).toBe(PLAYER_PROPOSAL_KEY);
    expect(snapshot.baseProposalVersion).toBe(1);

    // (2) publish-snapshot generation: freezing the version / renderer / binding contract snapshots
    expect(snapshot.version).toBe(1);
    expect(snapshot.publishedAt).toBe(PUBLISHED_AT);
    expect(snapshot.rendererSchemaVersion).toBe('page-spec:1');
    expect(snapshot.bindingContracts).toHaveLength(snapshot.bindings.length);
    expect(snapshot.bindingContracts[0]).toMatchObject({
      bindingId: 'list',
      functionId: 'player.list',
      executionMode: 'sync',
    });
    expect(snapshot.type).toBe('resource');

    // a manual unpublished draft with a leading revision: it does not flow back into the publish snapshot
    fixture.saveManualDraft({
      ...cloneSpec(snapshot),
      status: 'draft',
      draftRevision: 2,
      publishedVersion: 1,
      title: { 'zh-CN': '人工草稿改名', 'en-US': 'Manual Draft Rename' },
      updatedAt: '2026-10-28T09:00:00.000Z',
    } as PageSpecDraft);
    expect(fixture.getDraft(PLAYER_PAGE_KEY)?.draftRevision).toBe(2);
    expect(fixture.getPublished(PLAYER_PAGE_KEY)?.title).toEqual(playerManagePageSpec.title);
    expect(fixture.getPublished(PLAYER_PAGE_KEY)?.bindingContracts[0].functionId).toBe(
      'player.list',
    );

    // (3) console execution read-back: the Console consumes only PublishedPageSpec, really triggering list/create and refreshing
    const resourceSpec = snapshot.type === 'resource' ? snapshot.resource : undefined;
    expect(resourceSpec).toBeDefined();
    render(
      <App>
        <ResourcePageRenderer
          spec={resourceSpec!}
          bindings={snapshot.bindings}
          onExecute={onExecute}
        />
      </App>,
    );

    await waitFor(() => expect(screen.getByText('玩家1号')).toBeInTheDocument());
    expect(screen.getByTestId('rows-loaded')).toHaveAttribute('data-count', '10');
    expect(executor).toHaveBeenCalledWith('list', { form: {} });

    fireEvent.click(screen.getByRole('button', { name: /新\s*建/ }));
    await waitFor(() => expect(screen.getByTestId('schema-form-stub')).toBeInTheDocument());
    formMockState.values = { nickname: 'console-created', level: 21, vip: 5 };
    fireEvent.click(screen.getByRole('button', { name: 'OK' }));
    await waitFor(() => expect(screen.getByText('创建成功')).toBeInTheDocument());
    expect(executor).toHaveBeenCalledWith('create', {
      form: { nickname: 'console-created', level: 21, vip: 5 },
    });
    await waitFor(() => expect(screen.getByText('console-created')).toBeInTheDocument());
    // the initial query + a refresh after write success: the list is read back twice
    expect(executor.mock.calls.filter(([id]) => id === 'list')).toHaveLength(2);
  }, 90000);

  it('未发布草稿保护：草稿不进控制台发布面，未发布页面 execute 直接拒绝', async () => {
    const fixture = createConsolePublishFixture();
    const proposal = buildPlayerProposal();
    const snapshot = fixture.publish(proposal);

    // a published page's manual draft (a leading unpublished revision): the published face still returns the version 1 snapshot
    fixture.saveManualDraft({
      ...cloneSpec(snapshot),
      status: 'draft',
      draftRevision: 3,
      publishedVersion: 1,
      title: { 'zh-CN': '未发布草稿', 'en-US': 'Unpublished Draft' },
      updatedAt: '2026-10-28T09:30:00.000Z',
    } as PageSpecDraft);
    expect(fixture.getDraft(PLAYER_PAGE_KEY)?.draftRevision).toBe(3);
    expect(fixture.getPublished(PLAYER_PAGE_KEY)?.version).toBe(1);
    expect(fixture.getPublished(PLAYER_PAGE_KEY)?.title).toEqual(playerManagePageSpec.title);

    // only a draft, never published: not in the published face; execution is protected before entering the executor
    const unpublishedKey = 'template--player-manage-draft-only';
    fixture.saveManualDraft({
      ...cloneSpec(snapshot),
      pageKey: unpublishedKey,
      status: 'draft',
      draftRevision: 1,
      updatedAt: '2026-10-28T09:30:00.000Z',
    } as PageSpecDraft);
    expect(fixture.getPublished(unpublishedKey)).toBeUndefined();

    const executor = jest.fn(createPlayerManageDemoExecute(createGameOpsDemoStore()));
    await expect(
      fixture.execute(unpublishedKey, 'list', { form: {} }, executor as unknown as PageExecuteFn),
    ).rejects.toThrow(/未发布/);
    expect(executor).not.toHaveBeenCalled();
  });
});

describe('REVIEW-001：playerManage 批量充值 selection 归一化', () => {
  it('对象行 selection 不 map 成 [object Object]，按玩家 ID 命中并回读 count', async () => {
    const store = createGameOpsDemoStore();
    const executor = createPlayerManageDemoExecute(store);
    const before = new Map(store.players.map((p) => [p.id, p.balanceGold]));
    // the real render path's selection is a projected object array ({ id }), not bare ID strings
    const selection = [{ id: '20001' }, { id: '20002' }];
    const result = await executor('action.batchRecharge', {
      form: { amount: '100' },
      selection,
    } as never);
    expect(result.data).toMatchObject({ success: true, amount: 100, count: 2, total: 200 });
    // the read-back affects players: targets hit (p1/p2) rather than [object Object] empty matches
    const players = store.players;
    const after = new Map(players.map((p) => [p.id, p.balanceGold]));
    expect(after.get('20001')).toBe((before.get('20001') ?? 0) + 100);
    expect(after.get('20002')).toBe((before.get('20002') ?? 0) + 100);
    // unselected targets keep their balances (the old [object Object] implementation would miss all of them)
    expect(after.get('20003')).toBe(before.get('20003'));
    expect(players.filter((p) => p.balanceGold !== (before.get(p.id) ?? 0))).toHaveLength(2);
  });

  it('裸 ID 串 selection 兼容（直调形态）', async () => {
    const store = createGameOpsDemoStore();
    const executor = createPlayerManageDemoExecute(store);
    const result = await executor('action.batchRecharge', {
      form: { amount: '5' },
      selection: ['20003'],
    } as never);
    expect(result.data).toMatchObject({ count: 1, total: 5 });
  });
});
