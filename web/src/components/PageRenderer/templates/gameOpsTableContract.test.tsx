/** D1 part two: the player/order list and detail reuse ProComponents'
 * native capability contract.
 *
 * Rendering real ProTable / Drawer / ProDescriptions (pro-components not
 * mocked), this drives ResourcePageRenderer directly with the player-
 * manage / order-review PageSpec constants of the gameOpsTemplates
 * registry, locking three reuse contracts:
 * - column definitions and filter semantics: filterable columns enter the
 *   ProTable query form; non-filterable columns do not;
 * - pagination semantics: ProTable's native request chain unifies into
 *   page/pageSize/offset once inside the data adapter;
 * - detail reuse: a real Drawer + ProDescriptions rendering by
 *   detailView.fields.
 */
import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App } from 'antd';
import ResourcePageRenderer from '@/components/PageRenderer/ResourcePageRenderer';
import { playerManagePageSpec, createPlayerManageDemoExecute } from './playerManage';
import { orderReviewPageSpec, createOrderReviewDemoExecute } from './orderReview';
import { createGameOpsDemoStore } from './gameOpsDemoData';
import type { PageExecuteFn } from '@/types/dashboard';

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

const renderTemplateSpec = (
  pageSpec: typeof playerManagePageSpec | typeof orderReviewPageSpec,
  execute: PageExecuteFn,
) => {
  const onExecute = jest.fn(execute);
  render(
    <App>
      <ResourcePageRenderer
        spec={pageSpec.resource!}
        bindings={pageSpec.bindings}
        onExecute={onExecute as unknown as PageExecuteFn}
      />
    </App>,
  );
  return onExecute;
};

describe('D1 ProComponents 列表与详情复用契约', () => {
  it('玩家列表：filterable 语义由 ProTable 原生 search 承载，分页走原生请求链', async () => {
    const onExecute = renderTemplateSpec(
      playerManagePageSpec,
      createPlayerManageDemoExecute(createGameOpsDemoStore()),
    );

    // a real ProTable renders rows; 26 records yield only the first page's 10 rows
    await waitFor(() => expect(screen.getByText('玩家1号')).toBeInTheDocument());
    expect(screen.getByText('玩家10号')).toBeInTheDocument();
    expect(screen.queryByText('玩家11号')).not.toBeInTheDocument();

    // column definitions -> the native query form: filterable columns enter the query, non-filterable ones do not
    // GUX-017 measured revision: identity columns no longer enter the query bar (the player.list contract does not support ID filtering),
    // the query conditions keep only the nickname/status the function contract really supports.
    expect(screen.queryByLabelText('玩家 ID')).not.toBeInTheDocument();
    expect(screen.getByLabelText('昵称')).toBeInTheDocument();
    expect(screen.getByLabelText('状态')).toBeInTheDocument();
    // non-filterable columns stay out of the query form (id/level/vip/balanceGold are table columns only)
    expect(screen.queryByLabelText('等级')).not.toBeInTheDocument();
    expect(screen.queryByLabelText('金币余额（金）')).not.toBeInTheDocument();

    // the data adapter carries the pagination semantics: current is only the UI page number; the binding receives page/offset
    const listCalls = onExecute.mock.calls.filter(([bindingId]) => bindingId === 'list');
    expect(listCalls.length).toBeGreaterThanOrEqual(1);
    expect(listCalls[0][1]).toMatchObject({ form: { page: 1, pageSize: 10, offset: 0 } });

    // the native pagination total and paging semantics: the real Table requests page 2
    expect(screen.getByText('共 26 条')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('listitem', { name: '2' }));
    await waitFor(() => expect(screen.getByText('玩家11号')).toBeInTheDocument());
    const pagedCall = onExecute.mock.calls.find(
      ([, context]) => context.form?.page === 2 && context.form?.pageSize === 10,
    );
    expect(pagedCall).toBeTruthy();
    expect(pagedCall?.[1]).toMatchObject({ form: { offset: 10 } });
  }, 90000);

  it('订单列表：channel/reconciliation 枚举筛选走原生 valueEnum 与 request 语义', async () => {
    const onExecute = renderTemplateSpec(
      orderReviewPageSpec,
      createOrderReviewDemoExecute(createGameOpsDemoStore()),
    );

    await waitFor(() => expect(screen.getByText('2026102301')).toBeInTheDocument());
    // GUX-017 measured revision: the order-number/player-ID identity columns and the payment-status column no longer enter the query bar
    // (the order.list contract only supports nickname/channel/reconciliation filtering).
    expect(screen.queryByLabelText('订单号')).not.toBeInTheDocument();
    expect(screen.getByLabelText('昵称')).toBeInTheDocument();
    expect(screen.getByLabelText('支付渠道')).toBeInTheDocument();
    expect(screen.getByLabelText('对账结论')).toBeInTheDocument();
    // non-filterable columns (currency/payment status/game delivery) stay out of the query form
    expect(screen.queryByLabelText('币种')).not.toBeInTheDocument();
    expect(screen.queryByLabelText('支付状态')).not.toBeInTheDocument();
    expect(screen.queryByLabelText('游戏发货')).not.toBeInTheDocument();

    // the native in-table filter semantics for enum columns: the ProTable query form has the matching field controls
    expect(screen.getByLabelText('支付渠道')).toHaveAttribute('id', 'channel');
    expect(screen.getByLabelText('对账结论')).toHaveAttribute('id', 'reconciliation');

    // the pagination defaultSize and offset semantics pass in through the native request chain
    const listCalls = onExecute.mock.calls.filter(([bindingId]) => bindingId === 'list');
    expect(listCalls[0][1]).toMatchObject({ form: { page: 1, pageSize: 10, offset: 0 } });
    expect(screen.getByText('共 30 条')).toBeInTheDocument();
  }, 90000);

  it('玩家详情：真实 Drawer + ProDescriptions 按 detailView.fields 渲染', async () => {
    renderTemplateSpec(
      playerManagePageSpec,
      createPlayerManageDemoExecute(createGameOpsDemoStore()),
    );

    await waitFor(() => expect(screen.getByText('玩家1号')).toBeInTheDocument());
    fireEvent.click(screen.getAllByRole('button', { name: /查\s*看/ })[0]);
    await waitFor(() => expect(screen.getAllByText('详情').length).toBeGreaterThan(0));
    await waitFor(() => expect(screen.getAllByText('玩家1号').length).toBeGreaterThanOrEqual(2));

    // the Drawer exists and ProDescriptions renders the detailView field labels
    expect(document.querySelector('.ant-drawer')).toBeInTheDocument();
    expect(screen.getAllByText('玩家 ID').length).toBeGreaterThan(0);
    expect(screen.getAllByText('昵称').length).toBeGreaterThan(0);
    expect(screen.getAllByText('注册时间').length).toBeGreaterThan(0);
    expect(document.querySelector('.ant-descriptions')).toBeInTheDocument();
  }, 90000);
});
