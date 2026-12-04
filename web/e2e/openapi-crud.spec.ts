/** Scenario 1: OpenAPI CRUD - full functionality of a resource page  Acceptance criteria: - ProTable pagination, detail, create/update/delete - row ban action - dynamic menu - controlled execution */

import { test, expect } from '@playwright/test';
import type { APIRequestContext, Page } from '@playwright/test';
import { readRealFixtureState } from './helpers/realFixture';
import { ensurePageMountedToMenu } from './helpers/menuMount';
import {
  ensurePlayersSourceBound,
  ensurePlayersResourcePublished,
  openapiAuthenticatedHeaders,
  playersAllOperations,
  playersOperations,
  boundFunctionId,
} from './helpers/openapiPlayers';
import {
  login,
  navigateToConsole,
  waitForPageReady,
  waitForTable,
  expectTableVisible,
  expectModalVisible,
  expectDrawerVisible,
} from './helpers';

test.describe('OpenAPI CRUD', () => {
  test.beforeEach(async ({ page }) => {
    await login(page);
  });

  test('资源列表页加载', async ({ page }) => {
    await navigateToConsole(page, 'players', 'resource--players');
    await waitForPageReady(page);

    // verify the ProTable renders
    await waitForTable(page);
    await expectTableVisible(page);

    // verify the column headers
    await expect(page.locator('th:has-text("ID"), th:has-text("id")').first()).toBeVisible();
    await expect(page.locator('th:has-text("名称"), th:has-text("name")').first()).toBeVisible();
  });

  test('资源列表数据展示', async ({ page }) => {
    await navigateToConsole(page, 'players', 'resource--players');
    await waitForPageReady(page);
    await waitForTable(page);

    // verify the table has data rows
    const rows = await page.locator('tbody tr, .ant-table-row').count();
    expect(rows).toBeGreaterThan(0);
  });

  test('创建资源', async ({ page }) => {
    await navigateToConsole(page, 'players', 'resource--players');
    await waitForPageReady(page);
    await waitForTable(page);

    // click the create button
    const createBtn = page
      .locator('button:has-text("新建"), button:has-text("创建"), button:has-text("新增")')
      .first();
    await expect(createBtn).toBeVisible();
    await createBtn.click();

    // wait for the Modal to appear
    await expectModalVisible(page);

    // the generated form must contain the name field from the OpenAPI request schema.
    const nameInput = page
      .getByRole('dialog')
      .getByLabel(/名称|name/i)
      .first();
    await expect(nameInput).toBeVisible();
    await nameInput.fill('测试玩家');

    // submit
    const submitBtn = page
      .locator('.ant-modal button:has-text("确"), .ant-modal button:has-text("OK")')
      .first();
    await expect(submitBtn).toBeVisible();
    const executeResponse = page.waitForResponse(
      (response) =>
        response.url().includes('/bindings/create/execute') &&
        response.request().method() === 'POST',
    );
    await submitBtn.click();
    expect((await executeResponse).status()).toBe(200);
    await expect(page.getByText('创建成功')).toBeVisible();
  });

  test('查看详情', async ({ page }) => {
    await navigateToConsole(page, 'players', 'resource--players');
    await waitForPageReady(page);
    await waitForTable(page);

    // click the view/detail button
    const detailBtn = page
      .locator('a:has-text("查看"), button:has-text("查看"), a:has-text("详情")')
      .first();
    await expect(detailBtn).toBeVisible();
    await detailBtn.click();

    // wait for the Drawer to appear
    await expectDrawerVisible(page);

    // verify the detail content
    await expect(page.locator('.ant-drawer').first()).toBeVisible();

    // close the Drawer
    await page.locator('.ant-drawer-close').first().click();
  });

  test('编辑资源', async ({ page }) => {
    await navigateToConsole(page, 'players', 'resource--players');
    await waitForPageReady(page);
    await waitForTable(page);

    // click the edit button
    const editBtn = page.locator('a:has-text("编辑"), button:has-text("编辑")').first();
    await expect(editBtn).toBeVisible();
    await editBtn.click();

    // wait for the Modal to appear
    await expectModalVisible(page);

    // Modify the name
    const nameInput = page.getByRole('dialog').getByLabel(/名称|name/i);
    await nameInput.clear();
    await nameInput.fill('更新后的玩家');

    // submit
    const submitBtn = page
      .locator('.ant-modal button:has-text("确"), .ant-modal button:has-text("OK")')
      .first();
    await submitBtn.click();

    // wait for the Modal to close
    await page.locator('.ant-modal').waitFor({ state: 'hidden', timeout: 10000 });
  });

  test('删除资源', async ({ page }) => {
    await navigateToConsole(page, 'players', 'resource--players');
    await waitForPageReady(page);
    await waitForTable(page);

    // GUX-009 action folding: when a row's action entries exceed four, delete collapses into the "more" dropdown, menu-triggered
    // modal confirmation (the same set of deleteAction copy)
    const moreBtn = page.getByTestId('row-action-more').first();
    await expect(moreBtn).toBeVisible();
    await moreBtn.click();
    const deleteItem = page.locator('.ant-dropdown-menu-item:has-text("删除")').first();
    await expect(deleteItem).toBeVisible();
    await deleteItem.click();

    // confirm the delete
    const confirmBtn = page
      .locator('.ant-popconfirm .ant-btn-primary, .ant-modal-confirm .ant-btn-primary')
      .first();
    await expect(confirmBtn).toBeVisible();
    const executeResponse = page.waitForResponse(
      (response) =>
        response.url().includes('/bindings/delete/execute') &&
        response.request().method() === 'POST',
    );
    await confirmBtn.click();
    expect((await executeResponse).status()).toBe(200);
    await expect(page.locator('.ant-message')).toBeVisible();
  });

  test('行操作 - 封禁', async ({ page }) => {
    await navigateToConsole(page, 'players', 'resource--players');
    await waitForPageReady(page);
    await waitForTable(page);

    // click the row action button
    const banBtn = page.locator('button:has-text("封禁"), a:has-text("封禁")').first();
    await expect(banBtn).toBeVisible();
    await banBtn.click();

    // confirm the action
    const confirmBtn = page
      .locator('.ant-popconfirm .ant-btn-primary, .ant-modal-confirm .ant-btn-primary')
      .first();
    await expect(confirmBtn).toBeVisible();
    const executeResponse = page.waitForResponse(
      (response) => response.url().includes('/bindings/') && response.request().method() === 'POST',
    );
    await confirmBtn.click();
    expect((await executeResponse).status()).toBe(200);
    await expect(page.locator('.ant-message-success')).toBeVisible();
  });
});

/** Navigate to the players resource page and wait for the list binding's first execution to complete.
 * On a slow runner the execute response can exceed the default polling window of a row assertion (measured 22s+ for the same suite in CI), and waitForTable only waits for the tbody to be visible - the empty state "no data" satisfies that too; it must first wait until the execute returns 200 before asserting data rows (the same ordering as @openapi-list-pagination). */
async function navigateToPlayersListLoaded(page: Page): Promise<void> {
  const listExecute = page.waitForResponse(
    (response) =>
      response.url().includes('/bindings/list/execute') && response.request().method() === 'POST',
  );
  await navigateToConsole(page, 'players', 'resource--players');
  await waitForPageReady(page);
  expect((await listExecute).status()).toBe(200);
  await waitForTable(page);
}

type ProposalDTO = {
  proposalKey: string;
  pageKey: string;
  pageType: string;
  resourceKey?: string;
  quality: string;
  status: string;
  pageSpec: {
    resource?: {
      listView?: {
        identityKey?: string;
        rowActions?: Array<{ bindingId?: string }>;
      };
    };
    bindings?: Array<{ id: string; functionId: string; selectors?: unknown }>;
  };
};

test.describe('真实 OpenAPI players Proposal 链路', () => {
  test('@openapi-ready-proposal /players 生成单一 ready Resource Proposal', async ({ request }) => {
    const headers = await openapiAuthenticatedHeaders(request);
    const sourceId = await ensurePlayersSourceBound(request, headers);
    expect(sourceId).toMatch(/\S/);

    const state = readRealFixtureState();
    const proposalsResponse = await request.get(`${state.serverBaseURL}/api/v1/proposals`, {
      headers,
    });
    expect(proposalsResponse.status()).toBe(200);
    const proposals = (await proposalsResponse.json()) as ProposalDTO[];

    const playersProposals = proposals.filter((item) => item.proposalKey === 'resource:players');
    expect(playersProposals).toHaveLength(1);
    const proposal = playersProposals[0];
    expect(proposal).toMatchObject({
      pageKey: 'resource--players',
      pageType: 'resource',
      resourceKey: 'players',
      quality: 'ready',
    });
    expect(proposal.pageSpec.resource?.listView).toMatchObject({ identityKey: 'id' });

    // list/detail/create/update/delete and the row action all land on the same resource page.
    expect(proposal.pageSpec.bindings).toEqual(
      expect.arrayContaining([
        expect.objectContaining({ id: 'list', functionId: 'players.player.list' }),
        expect.objectContaining({ id: 'detail', functionId: 'players.player.get' }),
        expect.objectContaining({ id: 'create', functionId: 'players.player.create' }),
        expect.objectContaining({ id: 'update', functionId: 'players.player.update' }),
        expect.objectContaining({ id: 'delete', functionId: 'players.player.delete' }),
        expect.objectContaining({ id: 'action.kick', functionId: 'players.player.kick' }),
      ]),
    );
    expect(proposal.pageSpec.resource?.listView?.rowActions ?? []).toEqual(
      expect.arrayContaining([expect.objectContaining({ bindingId: 'action.kick' })]),
    );

    // Every binding of a ready proposal must have a selector; one lacking a selector must not be marked ready.
    for (const binding of proposal.pageSpec.bindings ?? []) {
      expect(binding.selectors).toBeDefined();
    }

    // Each CRUD operation must not be generated as its own resource/operation page.
    const standaloneKeys = playersOperations.map((op) => `operation:players.${op.operationId}`);
    expect(proposals.filter((item) => standaloneKeys.includes(item.proposalKey))).toEqual([]);
    expect(proposals.filter((item) => item.pageKey === 'resource--players')).toHaveLength(1);
  });

  test('@openapi-resource-publish Inbox 发布后菜单只包含此 published page', async ({ request }) => {
    const headers = await openapiAuthenticatedHeaders(request);
    await ensurePlayersSourceBound(request, headers);
    const state = readRealFixtureState();

    // Idempotent publish: when unpublished, publish through the Inbox accept-and-publish route.
    const pageURL = `${state.serverBaseURL}/api/v1/console/pages/resource--players`;
    let current = await request.get(pageURL, { headers });
    if (current.status() !== 200) {
      expect(current.status()).toBe(404);
      const publish = await request.post(
        `${state.serverBaseURL}/api/v1/proposals/resource%3Aplayers/accept-and-publish`,
        { headers },
      );
      expect(publish.status()).toBe(200);
      current = await request.get(pageURL, { headers });
    }
    expect(current.status()).toBe(200);
    const published = (await current.json()) as {
      page?: {
        pageKey: string;
        bindingContracts?: Array<{
          bindingId: string;
          functionId: string;
          rendererSchemaVersion?: string;
          inputSchemaDigest?: string;
          outputSchemaDigest?: string;
        }>;
      };
    };
    expect(published.page?.pageKey).toBe('resource--players');
    const contracts = published.page?.bindingContracts ?? [];
    expect(contracts.map((item) => item.functionId).sort()).toEqual(
      playersAllOperations.map((op) => boundFunctionId(op)).sort(),
    );
    for (const contract of contracts) {
      expect(contract.rendererSchemaVersion).toBe('page-spec:1');
      expect(contract.inputSchemaDigest).toMatch(/^[a-f0-9]{64}$/);
      // An operation with no response body (such as a 204 delete) is allowed to have no output digest.
      if (contract.outputSchemaDigest !== undefined && contract.outputSchemaDigest !== '') {
        expect(contract.outputSchemaDigest).toMatch(/^[a-f0-9]{64}$/);
      }
    }

    // menu_items driven: publishing does not automatically enter the menu; it must be explicitly attached to the players menu.
    await ensurePageMountedToMenu(request, headers, 'players', 'resource--players', '玩家');

    // The menu comes from the published page carrying the attachment, not from the OpenAPI tag/source/a static locale.
    const menuResponse = await request.get(`${state.serverBaseURL}/api/v1/console/menu`, {
      headers,
    });
    expect(menuResponse.status()).toBe(200);
    const menu = (await menuResponse.json()) as {
      items?: Array<{ key: string; children?: Array<{ key: string; path: string }> }>;
    };
    const menuItems = menu.items?.flatMap((category) => category.children || []) || [];
    expect(menuItems.filter((item) => item.key === 'resource--players')).toHaveLength(1);
    const playersItem = menuItems.find((item) => item.key === 'resource--players');
    expect(playersItem?.path).toBe('/console/players/resource--players');

    // No extra players menu item generated directly from a source/contract/OpenAPI tag exists.
    const playerRelated = menuItems
      .filter((item) => item.key.toLowerCase().includes('player'))
      .map((item) => item.key)
      .sort();
    expect(playerRelated).toEqual(['resource--players']);
  });

  test('@openapi-list-pagination 列表渲染真实数据、total 与刷新', async ({ page, request }) => {
    const headers = await openapiAuthenticatedHeaders(request);
    await ensurePlayersSourceBound(request, headers);
    await ensurePlayersResourcePublished(request, headers);
    const state = readRealFixtureState();

    const reset = await request.post(`${state.fixtureBaseURL}/__fixture__/provider/reset`);
    expect(reset.status()).toBe(200);

    const providerListCalls = async (): Promise<number> => {
      const callsResponse = await request.get(`${state.fixtureBaseURL}/__fixture__/provider/calls`);
      expect(callsResponse.status()).toBe(200);
      const body = (await callsResponse.json()) as {
        calls?: Array<{ method: string; path: string }>;
      };
      return (body.calls ?? []).filter((call) => call.method === 'GET' && call.path === '/players')
        .length;
    };

    await login(page);
    const firstExecute = page.waitForResponse(
      (response) =>
        response.url().includes('/bindings/list/execute') && response.request().method() === 'POST',
    );
    await navigateToConsole(page, 'players', 'resource--players');
    await waitForPageReady(page);
    const initialExecute = await firstExecute;
    expect(initialExecute.status()).toBe(200);
    const executeBody = await initialExecute.json();
    const serialized = JSON.stringify(executeBody);
    expect(serialized).toContain('p-001');
    expect(serialized).toContain('Ada');
    expect(serialized).toContain('"total":2');

    // The Console table shows the fixture's two real player rows.
    await waitForTable(page);
    const row1 = page.locator('.ant-table-tbody tr.ant-table-row').filter({ hasText: 'p-001' });
    await expect(row1).toHaveCount(1);
    await expect(row1).toContainText('Ada');
    const row2 = page.locator('.ant-table-tbody tr.ant-table-row').filter({ hasText: 'p-002' });
    await expect(row2).toHaveCount(1);
    await expect(row2).toContainText('Ben');

    // Pagination renders: the single data page is in the active state.
    await expect(page.locator('.ant-pagination')).toBeVisible();
    await expect(page.locator('.ant-pagination-item-1')).toHaveClass(/ant-pagination-item-active/);

    // The refresh button triggers a new published list-binding execute and provider call.
    // The resource table's refresh is the options.reload icon button (span+Tooltip, a non-button with no
    // aria-label), located by the reload icon class.
    const callsBefore = await providerListCalls();
    expect(callsBefore).toBeGreaterThanOrEqual(1);
    const refreshExecute = page.waitForResponse(
      (response) =>
        response.url().includes('/bindings/list/execute') && response.request().method() === 'POST',
    );
    await page.locator('.ant-pro-table-list-toolbar .anticon-reload').click();
    expect((await refreshExecute).status()).toBe(200);
    await expect.poll(providerListCalls, { timeout: 10000 }).toBeGreaterThan(callsBefore);
  });

  test('@openapi-detail-identity 详情按 row identity 获取并渲染', async ({ page, request }) => {
    const headers = await openapiAuthenticatedHeaders(request);
    await ensurePlayersSourceBound(request, headers);
    await ensurePlayersResourcePublished(request, headers);
    const state = readRealFixtureState();

    const reset = await request.post(`${state.fixtureBaseURL}/__fixture__/provider/reset`);
    expect(reset.status()).toBe(200);

    await login(page);
    await navigateToPlayersListLoaded(page);

    const row2 = page.locator('.ant-table-tbody tr.ant-table-row').filter({ hasText: 'p-002' });
    await expect(row2).toHaveCount(1);

    const detailExecute = page.waitForResponse(
      (response) =>
        response.url().includes('/bindings/detail/execute') &&
        response.request().method() === 'POST',
    );
    await row2.getByRole('button', { name: '查看' }).click();
    const detailResponse = await detailExecute;
    expect(detailResponse.status()).toBe(200);
    const detailBody = await detailResponse.json();
    const detailSerialized = JSON.stringify(detailBody);
    expect(detailSerialized).toContain('p-002');
    expect(detailSerialized).toContain('Ben');

    // The detail drawer shows the detail fields returned by the provider.
    const drawer = page.locator('.ant-drawer').filter({ hasText: '详情' });
    await expect(drawer).toBeVisible();
    await expect(drawer).toContainText('Ben');
    await expect(drawer).toContainText('20');

    // The detail binding issues a provider request only for that row's identity, without passing the whole row or requesting another row.
    const callsResponse = await request.get(`${state.fixtureBaseURL}/__fixture__/provider/calls`);
    expect(callsResponse.status()).toBe(200);
    const callsBody = (await callsResponse.json()) as {
      calls?: Array<{ method: string; path: string }>;
    };
    const detailCalls = (callsBody.calls ?? []).filter(
      (call) => call.method === 'GET' && call.path.startsWith('/players/'),
    );
    expect(detailCalls).toEqual([{ method: 'GET', path: '/players/p-002' }]);
  });

  test('@openapi-create-refresh 生成表单创建 player 后列表刷新', async ({ page, request }) => {
    const headers = await openapiAuthenticatedHeaders(request);
    await ensurePlayersSourceBound(request, headers);
    await ensurePlayersResourcePublished(request, headers);
    const state = readRealFixtureState();

    const reset = await request.post(`${state.fixtureBaseURL}/__fixture__/provider/reset`);
    expect(reset.status()).toBe(200);

    await login(page);
    await navigateToPlayersListLoaded(page);

    // Creation uses the generated form (SchemaFormRenderer); a second form is not allowed.
    const createBtn = page
      .locator('button:has-text("新建"), button:has-text("创建"), button:has-text("新增")')
      .first();
    await expect(createBtn).toBeVisible();
    await createBtn.click();
    await expectModalVisible(page);

    const dialog = page.getByRole('dialog');
    const nameInput = dialog.getByRole('textbox', { name: /name/i }).first();
    await expect(nameInput).toBeVisible();
    await nameInput.fill('Cara');
    const levelInput = dialog.getByRole('spinbutton', { name: /level/i }).first();
    await levelInput.fill('30');

    const createExecute = page.waitForResponse(
      (response) =>
        response.url().includes('/bindings/create/execute') &&
        response.request().method() === 'POST',
    );
    await dialog.getByRole('button', { name: /确|OK/ }).first().click();
    const createResponse = await createExecute;
    expect(createResponse.status()).toBe(200);

    // The provider really persisted the create request.
    const callsResponse = await request.get(`${state.fixtureBaseURL}/__fixture__/provider/calls`);
    const callsBody = (await callsResponse.json()) as {
      calls?: Array<{ method: string; path: string; body?: unknown }>;
    };
    const createCalls = (callsBody.calls ?? []).filter(
      (call) => call.method === 'POST' && call.path === '/players',
    );
    expect(createCalls).toHaveLength(1);
    expect(JSON.stringify(createCalls[0].body)).toContain('Cara');

    // After creation the list refreshes, the new identity and name are visible (not a front-end optimistic insert).
    const newRow = page.locator('.ant-table-tbody tr.ant-table-row').filter({ hasText: 'p-003' });
    await expect(newRow).toHaveCount(1);
    await expect(newRow).toContainText('Cara');
    const row1 = page.locator('.ant-table-tbody tr.ant-table-row').filter({ hasText: 'p-001' });
    await expect(row1).toHaveCount(1);
  });

  test('@openapi-update-selector 更新只提交 selector identity 与可编辑字段', async ({
    page,
    request,
  }) => {
    const headers = await openapiAuthenticatedHeaders(request);
    await ensurePlayersSourceBound(request, headers);
    await ensurePlayersResourcePublished(request, headers);
    const state = readRealFixtureState();

    const reset = await request.post(`${state.fixtureBaseURL}/__fixture__/provider/reset`);
    expect(reset.status()).toBe(200);

    await login(page);
    await navigateToPlayersListLoaded(page);

    const row1 = page.locator('.ant-table-tbody tr.ant-table-row').filter({ hasText: 'p-001' });
    await expect(row1).toHaveCount(1);
    await row1.getByRole('button', { name: '编辑' }).click();

    const dialog = page.getByRole('dialog');
    await expect(dialog).toBeVisible();

    // The update form must not expose an identity input.
    await expect(dialog.getByRole('textbox', { name: /^id$/i })).toHaveCount(0);
    await expect(dialog.getByRole('spinbutton', { name: /^id$/i })).toHaveCount(0);

    const nameInput = dialog.getByRole('textbox', { name: /name/i }).first();
    await expect(nameInput).toBeVisible();
    await nameInput.fill('Ada Updated');

    const updateExecute = page.waitForResponse(
      (response) =>
        response.url().includes('/bindings/update/execute') &&
        response.request().method() === 'POST',
    );
    await dialog.getByRole('button', { name: /确|OK/ }).first().click();
    const updateResponse = await updateExecute;
    expect(updateResponse.status()).toBe(200);

    // The provider receives an update only for the selected identity, the payload containing only the editable fields.
    const callsResponse = await request.get(`${state.fixtureBaseURL}/__fixture__/provider/calls`);
    const callsBody = (await callsResponse.json()) as {
      calls?: Array<{ method: string; path: string; body?: unknown }>;
    };
    const updateCalls = (callsBody.calls ?? []).filter(
      (call) => call.method === 'PUT' && call.path === '/players/p-001',
    );
    expect(updateCalls).toHaveLength(1);
    const putBody = updateCalls[0].body as Record<string, unknown>;
    const putKeys = Object.keys(putBody).sort();
    expect(putKeys).toEqual(['level', 'name']);
    expect(putBody.name).toBe('Ada Updated');

    // After a refresh the page shows the provider's updated value.
    const updatedRow = page
      .locator('.ant-table-tbody tr.ant-table-row')
      .filter({ hasText: 'p-001' });
    await expect(updatedRow).toHaveCount(1);
    await expect(updatedRow).toContainText('Ada Updated');
  });

  test('@openapi-delete-confirm 删除经确认后移除记录', async ({ page, request }) => {
    const headers = await openapiAuthenticatedHeaders(request);
    await ensurePlayersSourceBound(request, headers);
    await ensurePlayersResourcePublished(request, headers);
    const state = readRealFixtureState();

    const reset = await request.post(`${state.fixtureBaseURL}/__fixture__/provider/reset`);
    expect(reset.status()).toBe(200);

    await login(page);
    await navigateToPlayersListLoaded(page);

    const row2 = page.locator('.ant-table-tbody tr.ant-table-row').filter({ hasText: 'p-002' });
    await expect(row2).toHaveCount(1);

    // Delete must first show the generated confirmation.
    await row2.getByRole('button', { name: '删除' }).click();
    const confirm = page.locator('.ant-popconfirm').first();
    await expect(confirm).toBeVisible();
    await expect(confirm).toContainText(/确认|删除/);

    const deleteExecute = page.waitForResponse(
      (response) =>
        response.url().includes('/bindings/delete/execute') &&
        response.request().method() === 'POST',
    );
    await confirm.getByRole('button', { name: /确|OK|是/ }).click();
    const deleteResponse = await deleteExecute;
    expect(deleteResponse.status()).toBe(200);

    // The provider deletes only the selected identity.
    const callsResponse = await request.get(`${state.fixtureBaseURL}/__fixture__/provider/calls`);
    const callsBody = (await callsResponse.json()) as {
      calls?: Array<{ method: string; path: string }>;
    };
    const deleteCalls = (callsBody.calls ?? []).filter((call) => call.method === 'DELETE');
    expect(deleteCalls).toEqual([{ method: 'DELETE', path: '/players/p-002' }]);

    // After the list refresh the record is gone while the others remain.
    await expect(
      page.locator('.ant-table-tbody tr.ant-table-row').filter({ hasText: 'p-002' }),
    ).toHaveCount(0);
    await expect(
      page.locator('.ant-table-tbody tr.ant-table-row').filter({ hasText: 'p-001' }),
    ).toHaveCount(1);
  });

  test('@openapi-row-action row action 只接收受控上下文', async ({ page, request }) => {
    const headers = await openapiAuthenticatedHeaders(request);
    await ensurePlayersSourceBound(request, headers);
    await ensurePlayersResourcePublished(request, headers);
    const state = readRealFixtureState();

    const reset = await request.post(`${state.fixtureBaseURL}/__fixture__/provider/reset`);
    expect(reset.status()).toBe(200);

    await login(page);
    await navigateToPlayersListLoaded(page);

    // kick is a row action: its button sits inside the row rather than the toolbar.
    const row1 = page.locator('.ant-table-tbody tr.ant-table-row').filter({ hasText: 'p-001' });
    await expect(row1).toHaveCount(1);
    const kickBtn = row1.getByRole('button', { name: /kick/i });
    await expect(kickBtn).toBeVisible();

    const kickExecute = page.waitForResponse(
      (response) =>
        response.url().includes('/bindings/action.kick/execute') &&
        response.request().method() === 'POST',
    );
    await kickBtn.click();
    const kickResponse = await kickExecute;

    // A browser request must not submit functionId/target/game/env.
    const requestBody = kickResponse.request().postData() ?? '';
    for (const forbidden of ['functionId', '"target"', 'gameId', '"game"', '"env"']) {
      expect(requestBody).not.toContain(forbidden);
    }
    expect(kickResponse.status()).toBe(200);

    // The audit records the published binding and the execution context (must be read before the subsequent list refresh covers it).
    const auditResponse = await request.get(
      `${state.fixtureBaseURL}/__fixture__/audit/page-execute`,
    );
    expect(auditResponse.status()).toBe(200);
    const audit = (await auditResponse.json()) as {
      eventType: string;
      outcome: string;
      gameId: string;
      env: string;
      details: Record<string, unknown>;
    };
    expect(audit).toMatchObject({
      eventType: 'page.execute',
      outcome: 'success',
      gameId: state.gameId,
      env: state.env,
      details: {
        page_key: 'resource--players',
        binding_id: 'action.kick',
        function_id: 'players.player.kick',
      },
    });

    // The provider receives the identity call derived from the published binding.
    const callsResponse = await request.get(`${state.fixtureBaseURL}/__fixture__/provider/calls`);
    const callsBody = (await callsResponse.json()) as {
      calls?: Array<{ method: string; path: string }>;
    };
    const kickCalls = (callsBody.calls ?? []).filter(
      (call) => call.method === 'POST' && call.path.endsWith('/kick'),
    );
    expect(kickCalls).toEqual([
      expect.objectContaining({ method: 'POST', path: '/players/p-001/kick' }),
    ]);

    // The result is reflected back onto the page.
    await expect(page.locator('.ant-message-success')).toBeVisible();
  });
});
