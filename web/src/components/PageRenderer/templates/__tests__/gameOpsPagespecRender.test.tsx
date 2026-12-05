/** DGR-007: the four gameOps template specs through the publish-chain render
 * face. For each template an in-memory accept-and-publish snapshot is built
 * (same mechanics as gameOpsPublishFixture) and ResourcePageRenderer renders
 * from the PublishedPageSpec with the template's demo executor — proving the
 * published spec drives the list face, not the hand-written template
 * component. The player-manage chain keeps its dedicated fixture file.
 *
 * @module components/PageRenderer/templates/__tests__/gameOpsPagespecRender
 */

import React from 'react';
import { render, screen, waitFor } from '@testing-library/react';
import { App } from 'antd';
import ResourcePageRenderer from '@/components/PageRenderer/ResourcePageRenderer';
import { activityConfigPageSpec, createActivityConfigDemoExecute } from '../activityConfig';
import { banManagementPageSpec, createBanManagementDemoExecute } from '../banManagement';
import { mailCompensationPageSpec, createMailCompensationDemoExecute } from '../mailCompensation';
import { orderReviewPageSpec, createOrderReviewDemoExecute } from '../orderReview';
import { createGameOpsDemoStore } from '../gameOpsDemoData';
import type {
  BindingContractSnapshot,
  PageExecuteFn,
  PageSpec,
  PublishedPageSpec,
} from '@/types/dashboard';

jest.mock('@/components/PageRenderer', () => ({
  __esModule: true,
  default: () => null,
}));

jest.mock('@/components/SchemaFormRenderer', () => {
  const Stub = React.forwardRef<unknown, Record<string, unknown>>((_props, ref) => {
    React.useImperativeHandle(ref, () => ({
      validate: () => true,
      getValues: () => ({}),
      getSubmitValues: () => ({}),
    }));
    return <div data-testid="schema-form-stub" />;
  });
  Stub.displayName = 'SchemaFormRendererStub';
  return { __esModule: true, default: Stub };
});

jest.mock('@ant-design/pro-components', () => {
  const ProTableStub = ({
    request,
    columns,
    rowKey,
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
    return (
      <div>
        <div data-testid="protable-title">{headerTitle}</div>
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
  const ProFormShellStub: React.FC<{ open?: boolean; children?: React.ReactNode }> = ({
    open,
    children,
  }) => (open ? <div data-testid="proform-shell">{children}</div> : null);
  return {
    ProTable: jest.fn(ProTableStub),
    ProDescriptions: ProDescriptionsStub,
    PageContainer: PageContainerStub,
    ModalForm: ProFormShellStub,
    DrawerForm: ProFormShellStub,
  };
});

function cloneSpec(spec: PageSpec): PageSpec {
  return JSON.parse(JSON.stringify(spec)) as PageSpec;
}

/** The in-memory accept-and-publish snapshot for one template spec. */
function publishSnapshot(spec: PageSpec, version: number): PublishedPageSpec {
  const bindingContracts: BindingContractSnapshot[] = spec.bindings.map((binding) => ({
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
  return {
    ...cloneSpec(spec),
    gameId: 'fixture-game',
    env: 'fixture',
    version,
    publishedAt: '2026-12-05T08:00:00.000Z',
    publishedBy: 'fixture-operator',
    rendererSchemaVersion: 'page-spec:1',
    baseProposalKey: `resource:${spec.resourceKey}`,
    baseProposalVersion: version,
    functionDigest: 'fixture-fn-digest-v1',
    semanticsDigest: 'fixture-sem-digest-v1',
    bindingContracts,
  };
}

async function renderPublishedList(
  spec: PageSpec,
  version: number,
  execute: PageExecuteFn,
  expectedRowText: string | RegExp,
): Promise<void> {
  const snapshot = publishSnapshot(spec, version);
  expect(snapshot.bindingContracts).toHaveLength(snapshot.bindings.length);
  expect(snapshot.bindingContracts[0]).toMatchObject({
    bindingId: 'list',
    executionMode: 'sync',
  });
  const resourceSpec = snapshot.type === 'resource' ? snapshot.resource : undefined;
  expect(resourceSpec).toBeDefined();
  render(
    <App>
      <ResourcePageRenderer spec={resourceSpec!} bindings={snapshot.bindings} onExecute={execute} />
    </App>,
  );
  await waitFor(() => expect(screen.getByText(expectedRowText)).toBeInTheDocument());
  expect(screen.getByTestId('rows-loaded')).toHaveAttribute('data-count');
}

test('mail-compensation published spec renders the demo task list', async () => {
  await renderPublishedList(
    mailCompensationPageSpec,
    1,
    createMailCompensationDemoExecute(createGameOpsDemoStore()),
    'S3 赛季结算奖励',
  );
});

test('ban-management published spec renders the demo ban list', async () => {
  await renderPublishedList(
    banManagementPageSpec,
    1,
    createBanManagementDemoExecute(createGameOpsDemoStore()),
    // A specific ban id: the list rows carry repeated player nicknames, so a
    // nickname pattern would match several elements and fail the exact query.
    'ban-30001',
  );
});

test('order-review published spec renders the demo order list', async () => {
  await renderPublishedList(
    orderReviewPageSpec,
    1,
    createOrderReviewDemoExecute(createGameOpsDemoStore()),
    '2026102301',
  );
});

test('activity-config published spec renders the demo activity list', async () => {
  await renderPublishedList(
    activityConfigPageSpec,
    1,
    createActivityConfigDemoExecute(createGameOpsDemoStore()),
    /·第1期/,
  );
});
