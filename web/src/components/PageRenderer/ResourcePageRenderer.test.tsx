import { fireEvent, render, screen } from '@testing-library/react';
import ResourcePageRenderer from './ResourcePageRenderer';
import type { PageFunctionBinding, ResourcePageSpec } from '@/types/dashboard';

// under full-suite parallel high load the default 5s timeout was hit (isolated runs stay green) -- relax the per-case budget
jest.setTimeout(20000);

const resource: ResourcePageSpec = {
  listView: {
    identityKey: 'id',
    columns: [{ key: 'id', title: { 'zh-CN': 'ID' }, dataType: 'string' }],
    pagination: { enabled: true, defaultSize: 20 },
  },
};

const resourceWithDetail: ResourcePageSpec = {
  ...resource,
  detailView: {
    layout: 'vertical',
    fields: [{ key: 'id', title: { 'zh-CN': 'ID' }, dataType: 'string' }],
  },
};

function listBinding(output: PageFunctionBinding['selectors']['output']): PageFunctionBinding {
  return {
    id: 'list',
    functionId: 'player.list',
    usage: 'query',
    execution: { mode: 'sync' },
    selectors: { input: { assignments: [] }, output },
  };
}

describe('ResourcePageRenderer', () => {
  test('列表结果缺少 items selector 时显示可定位错误', async () => {
    render(
      <ResourcePageRenderer
        spec={resource}
        bindings={[listBinding([])]}
        onExecute={async () => ({ kind: 'sync', requestId: 'request-1', data: { items: [] } })}
      />,
    );

    await screen.findByText('列表绑定缺少 pageState.items 输出 selector，无法渲染查询结果');
  });

  test('列表结果按 items 与 total selector 渲染真实数据', async () => {
    render(
      <ResourcePageRenderer
        spec={resource}
        bindings={[
          listBinding([
            { stateKey: 'items', source: '/payload/records', shape: 'collection' },
            { stateKey: 'total', source: '/payload/total', shape: 'scalar' },
          ]),
        ]}
        onExecute={async () => ({
          kind: 'sync',
          requestId: 'request-1',
          data: { payload: { records: [{ id: 'p-1' }], total: 1 } },
        })}
      />,
    );

    await screen.findByText('p-1');
    expect(screen.getByText('p-1')).toBeInTheDocument();
  });

  // regression: for rows missing the identity field (data/contract column key mismatches and the like) the rowKey falls back
  // to the data string -- the old behavior was all-empty-string keys; React duplicate keys produced phantom leftover rows under diff
  // (row count grew on rapid refresh clicks).
  test('identity 缺失的行不产生重复 rowKey', async () => {
    const errorSpy = jest.spyOn(console, 'error').mockImplementation(() => {});
    render(
      <ResourcePageRenderer
        spec={{
          ...resource,
          listView: {
            ...resource.listView,
            columns: [
              { key: 'id', title: { 'zh-CN': 'ID' }, dataType: 'string' },
              { key: 'name', title: { 'zh-CN': 'Name' }, dataType: 'string' },
            ],
          },
        }}
        bindings={[
          listBinding([{ stateKey: 'items', source: '/payload/items', shape: 'collection' }]),
        ]}
        onExecute={async () => ({
          kind: 'sync',
          requestId: 'request-1',
          data: { payload: { items: [{ name: 'row-a' }, { name: 'row-b' }] } },
        })}
      />,
    );

    await screen.findByText('row-a');
    expect(screen.getByText('row-b')).toBeInTheDocument();
    const duplicateKeyWarnings = errorSpy.mock.calls.filter((call) =>
      String(call[0]).includes('same key'),
    );
    expect(duplicateKeyWarnings).toHaveLength(0);
    errorSpy.mockRestore();
  });

  test('详情结果缺少 detail selector 时显示可定位错误', async () => {
    render(
      <ResourcePageRenderer
        spec={resourceWithDetail}
        bindings={[
          listBinding([{ stateKey: 'items', source: '/payload/records', shape: 'collection' }]),
          {
            id: 'detail',
            functionId: 'player.detail',
            usage: 'detail',
            execution: { mode: 'sync' },
            selectors: { input: { assignments: [] }, output: [] },
          },
        ]}
        onExecute={async (bindingID) =>
          bindingID === 'list'
            ? {
                kind: 'sync',
                requestId: 'request-list',
                data: { payload: { records: [{ id: 'p-1' }] } },
              }
            : { kind: 'sync', requestId: 'request-detail', data: { payload: { id: 'p-1' } } }
        }
      />,
    );

    await screen.findByText('p-1');
    fireEvent.click(screen.getByRole('button', { name: /查看/ }));

    await screen.findByText('详情绑定缺少 pageState.detail 输出 selector，无法渲染详情结果');
  });

  test('详情结果按 detail selector 渲染真实字段', async () => {
    render(
      <ResourcePageRenderer
        spec={resourceWithDetail}
        bindings={[
          listBinding([{ stateKey: 'items', source: '/payload/records', shape: 'collection' }]),
          {
            id: 'detail',
            functionId: 'player.detail',
            usage: 'detail',
            execution: { mode: 'sync' },
            selectors: {
              input: { assignments: [] },
              output: [{ stateKey: 'detail', source: '/payload/player', shape: 'object' }],
            },
          },
        ]}
        onExecute={async (bindingID) =>
          bindingID === 'list'
            ? {
                kind: 'sync',
                requestId: 'request-list',
                data: { payload: { records: [{ id: 'p-1' }] } },
              }
            : {
                kind: 'sync',
                requestId: 'request-detail',
                data: { payload: { player: { id: 'p-2' } } },
              }
        }
      />,
    );

    await screen.findByText('p-1');
    fireEvent.click(screen.getByRole('button', { name: /查看/ }));

    // GUX-010 the detail identity anchor: the drawer top re-renders the row identity by identityKey, the description items render the same values
    const p2Nodes = await screen.findAllByText('p-2');
    expect(p2Nodes).toHaveLength(2);
  });
});

describe('ResourcePageRenderer action-form row action', () => {
  it('opens a form modal for actions carrying form', async () => {
    const onExecute = jest.fn().mockImplementation((bindingId: string) =>
      bindingId === 'list'
        ? Promise.resolve({
            kind: 'sync' as const,
            requestId: 'r',
            data: { payload: { items: [{ id: 'p-1', name: 'Alice' }], total: 1 } },
          })
        : Promise.resolve({ kind: 'sync' as const, requestId: 'r', data: {} }),
    );
    const spec: ResourcePageSpec = {
      ...resource,
      listView: {
        ...resource.listView,
        columns: [
          { key: 'id', title: { 'zh-CN': 'ID' }, dataType: 'string' },
          { key: 'name', title: { 'zh-CN': 'Name' }, dataType: 'string' },
        ],
        rowActions: [
          {
            key: 'ban',
            title: { 'zh-CN': '封禁' },
            bindingId: 'action.ban',
            form: {
              jsonSchema: {
                type: 'object',
                properties: { reason: { type: 'string', title: 'Reason' } },
                required: ['reason'],
              },
              layout: 'vertical',
            },
          },
        ],
      },
    };
    const bindings: PageFunctionBinding[] = [
      listBinding([
        { stateKey: 'items', source: '/payload/items', shape: 'collection' },
        { stateKey: 'total', source: '/payload/total', shape: 'scalar' },
      ]),
      {
        id: 'action.ban',
        functionId: 'player.ban',
        usage: 'action',
        execution: { mode: 'sync' },
        selectors: {
          input: {
            assignments: [
              { target: '/id', source: { kind: 'row', path: '/id' } },
              { target: '/reason', source: { kind: 'form', path: '/reason' } },
            ],
          },
          output: [],
        },
      },
    ];

    render(<ResourcePageRenderer spec={spec} bindings={bindings} onExecute={onExecute} />);

    // the button appears only after the data rows render
    await screen.findByText('p-1');
    fireEvent.click(screen.getByRole('button', { name: /封禁/ }));
    // the form-action Modal pops up, containing the reason field with identity stripped
    expect(await screen.findByText('Reason')).toBeInTheDocument();
  });
});
