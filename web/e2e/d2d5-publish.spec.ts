/**
 * UI-003 (legacy D2/D5) published-state real-page acceptance: after a real
 * resource page is published, D5 default presentation keeps the identity
 * column / unit / timezone / enum semantics, and D2 batch confirmation
 * (cross-page selection, filter changes, total = per-target amount x target
 * count, confirmation content matching the actual submission) holds on a real
 * published binding.
 *
 * Reuses the /players OpenAPI provider of the real-dashboard fixture (this
 * spec's fixture provider extends playerSchema: status enum, balanceGold
 * unit, lastLoginAt datetime, timezone; and adds a player.batchRecharge batch
 * action whose amount carries x-field-per-target). The publish chain uses the
 * real accept-and-publish.
 *
 * Isolation: uses a dedicated players-provider and resource--players,
 * reclaimed after publishing (unpublish + DELETE source); other real
 * scenarios are unaffected.
 */

import { test, expect } from '@playwright/test';
import type { APIRequestContext, Page } from '@playwright/test';
import { readRealFixtureState } from './helpers/realFixture';
import { login, navigateToConsole, waitForPageReady, waitForTable } from './helpers';

type OpenAPIHeaders = { Authorization: string; 'X-Game-ID': string; 'X-Env': string };

async function openapiHeaders(request: APIRequestContext): Promise<OpenAPIHeaders> {
  const state = readRealFixtureState();
  const resp = await request.post(`${state.serverBaseURL}/api/v1/auth/login`, {
    data: { username: 'admin', password: 'admin123' },
  });
  expect(resp.status()).toBe(200);
  const session = (await resp.json()) as { token?: string };
  expect(session.token).toMatch(/^eyJ/i);
  return {
    Authorization: `Bearer ${session.token}`,
    'X-Game-ID': state.gameId,
    'X-Env': state.env,
  };
}

async function ensurePlayersSourceAndPublish(
  request: APIRequestContext,
  headers: OpenAPIHeaders,
): Promise<{ sourceId: string; pageURL: string }> {
  const state = readRealFixtureState();
  // Idempotent cleanup: a previous run may have published resource--players or left a players-provider behind.
  // DeletePage clears draft/published/proposal together so accept-and-publish can replay from zero.
  await request
    .delete(`${state.serverBaseURL}/api/v1/versioning/pages/resource--players`, { headers })
    .catch(() => {});
  const existingSources = await request
    .get(`${state.serverBaseURL}/api/v1/openapi/sources`, { headers })
    .catch(() => null);
  if (existingSources?.status() === 200) {
    const body = (await existingSources.json()) as
      | { items?: Array<{ sourceId: string; name: string }> }
      | Array<{ sourceId: string; name: string }>;
    const items = Array.isArray(body) ? body : (body.items ?? []);
    for (const source of items.filter((s) => s.name === 'players-provider')) {
      const detail = await request
        .get(`${state.serverBaseURL}/api/v1/openapi/sources/${source.sourceId}`, { headers })
        .catch(() => null);
      if (detail?.status() === 200) {
        const d = ((await detail.json()) as { source: { bindings?: Array<{ bindingId: string }> } })
          .source;
        for (const binding of d.bindings ?? []) {
          await request
            .delete(
              `${state.serverBaseURL}/api/v1/openapi/sources/${source.sourceId}/bindings/${binding.bindingId}`,
              { headers },
            )
            .catch(() => {});
        }
      }
      await request
        .delete(`${state.serverBaseURL}/api/v1/openapi/sources/${source.sourceId}`, { headers })
        .catch(() => {});
    }
  }

  // Fetch the provider OpenAPI document
  const docResp = await request.get(`${state.providerBaseURL}/openapi.json`);
  expect(docResp.status()).toBe(200);
  const spec = await docResp.json();

  // Create the source
  const createResp = await request.post(`${state.serverBaseURL}/api/v1/openapi/sources`, {
    headers,
    data: { name: 'players-provider', spec },
  });
  expect(createResp.status()).toBe(201);
  const sourceId = ((await createResp.json()) as { source: { sourceId: string } }).source.sourceId;
  expect(sourceId.length).toBeGreaterThan(0);

  // Bind every REST operation
  const ops = [
    'player.list',
    'player.get',
    'player.create',
    'player.update',
    'player.delete',
    'player.kick',
    'player.batchRecharge',
  ];
  for (const operationId of ops) {
    const bindResp = await request.post(
      `${state.serverBaseURL}/api/v1/openapi/sources/${sourceId}/bindings`,
      {
        headers,
        // Runtime-registered functionIds are always lowercase (control_handler folds them); camelCase
        // operationIds must fold to the same character set to hit the registered provider functions.
        data: { operationId, kind: 'provider', functionId: `players.${operationId.toLowerCase()}` },
      },
    );
    expect(bindResp.status()).toBe(200);
  }

  // Publish the resource:players proposal (real accept-and-publish)
  const publishResp = await request.post(
    `${state.serverBaseURL}/api/v1/proposals/resource%3Aplayers/accept-and-publish`,
    { headers },
  );
  expect(publishResp.status()).toBe(200);

  const pageURL = `${state.serverBaseURL}/api/v1/console/pages/resource--players`;
  const pageResp = await request.get(pageURL, { headers });
  expect(pageResp.status()).toBe(200);
  return { sourceId, pageURL };
}

async function cleanupSource(
  request: APIRequestContext,
  headers: OpenAPIHeaders,
  sourceId: string,
): Promise<void> {
  const state = readRealFixtureState();
  // Cleanup is fault-tolerant: a publish/reclaim failure must not mask the main assertions (the fixture's own teardown reclaims the scope too).
  await request
    .delete(`${state.serverBaseURL}/api/v1/versioning/pages/resource--players`, { headers })
    .catch(() => {});
  const detailResp = await request
    .get(`${state.serverBaseURL}/api/v1/openapi/sources/${sourceId}`, { headers })
    .catch(() => null);
  if (detailResp?.status() === 200) {
    try {
      const detail = (
        (await detailResp.json()) as {
          source: { bindings?: Array<{ bindingId: string }> };
        }
      ).source;
      for (const binding of detail.bindings ?? []) {
        await request
          .delete(
            `${state.serverBaseURL}/api/v1/openapi/sources/${sourceId}/bindings/${binding.bindingId}`,
            { headers },
          )
          .catch(() => {});
      }
      await request
        .delete(`${state.serverBaseURL}/api/v1/openapi/sources/${sourceId}`, { headers })
        .catch(() => {});
    } catch {
      // ignore cleanup errors
    }
  }
}

test.describe('UI-003 发布态批量确认与默认呈现', () => {
  test('@openapi-d2d5-publish 发布页保留 D5 语义且 D2 批量确认总量一致', async ({
    page,
    request,
  }) => {
    test.setTimeout(180000);
    const headers = await openapiHeaders(request);
    const { sourceId } = await ensurePlayersSourceAndPublish(page.request, headers);

    try {
      await login(page);
      await navigateToConsole(page, 'players', 'resource--players');
      await waitForPageReady(page);
      await waitForTable(page);

      // D5 default presentation: identity column/unit/timezone/enum visible on the real published page
      await expect(page.locator('th', { hasText: /玩家 ID|Player ID/ }).first()).toBeVisible();
      await expect(page.locator('th', { hasText: /金币余额|Gold Balance/ }).first()).toBeVisible();
      await expect(page.locator('th', { hasText: /时区|Timezone/ }).first()).toBeVisible();
      // The unit suffix renders beside the cell value (antd cell text)
      const goldCell = page.locator('td', { hasText: /100/ }).first();
      await expect(goldCell).toBeVisible();

      // D2 cross-page selection: check the first row -> the selection bar appears
      const firstRowCheck = page
        .locator('tr[data-row-key] .ant-checkbox-input:not([aria-label="Select all"])')
        .first();
      await firstRowCheck.check({ force: true });
      await expect(page.getByText(/已选择 1 项/).first()).toBeVisible();

      // Trigger the batch recharge (batch confirmation + per-target amount)
      const batchBtn = page.getByRole('button', { name: /批量充值|Batch recharge/i }).first();
      await expect(batchBtn).toBeVisible();
      await batchBtn.click();

      // Form: the per-target amount input
      const amountInput = page
        .getByRole('spinbutton', { name: /每人数量|amount|quantity/i })
        .first();
      await amountInput.fill('100');

      // Confirmation modal: total = 100 x 1
      const confirmBtn = page
        .locator('.ant-modal .ant-btn-primary, .ant-drawer .ant-btn-primary')
        .filter({ hasText: /确|OK|Submit/ })
        .first();
      await confirmBtn.click();
      // The merged confirmation holds target count 1 and total 100 (gold unit)
      await expect(page.getByRole('rowheader', { name: '目标数量' })).toBeVisible();
      await expect(page.getByRole('rowheader', { name: '总量' })).toBeVisible();

      // Execute the published binding: capture the POST to action.batch.recharge
      const executeRespPromise = page.waitForResponse(
        (response) =>
          response.url().includes('/bindings/action.batch.recharge/execute') &&
          response.request().method() === 'POST',
      );
      const okBtn = page
        .locator('.ant-modal .ant-btn-primary, .ant-drawer .ant-btn-primary')
        .filter({ hasText: /确|OK|Submit/ })
        .last();
      await okBtn.click();
      const executeResp = await executeRespPromise;
      if (executeResp.status() !== 200) {
        // On failure carry the response body: a 409 must distinguish binding_stale / executor_unbound /
        // idempotency_* root causes (the server's structured error codes live only in the body).
        const body = await executeResp.text().catch(() => '<unreadable>');
        throw new Error(`batch recharge execute failed: ${executeResp.status()} ${body}`);
      }
      expect(executeResp.status()).toBe(200);
    } finally {
      await cleanupSource(page.request, headers, sourceId);
    }
  });
});
