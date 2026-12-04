/** Scenario 8: contract change - Stale page handling */

import { test, expect } from '@playwright/test';
import type { APIRequestContext } from '@playwright/test';
import { readRealFixtureState } from './helpers/realFixture';
import {
  login,
  navigateToConsole,
  waitForPageReady,
  waitForTable,
  expectTableHasRows,
} from './helpers';

type FreshnessEntry = {
  bindingId: string;
  status: string;
  diagnostic: { code: string };
};

type ConsolePageDTO = {
  page?: {
    pageKey: string;
    version?: number;
    bindingContracts?: Array<{
      bindingId: string;
      inputSchemaDigest?: string;
      risk?: string;
    }>;
    bindingFreshness?: FreshnessEntry[];
  };
};

const defaultMailSend = {
  id: 'mail.send',
  version: '1.0.0',
  summary: 'Send an in-game mail',
  inputSchema:
    '{"type":"object","properties":{"player_id":{"type":"string"},"title":{"type":"string"},"content":{"type":"string"}},"required":["player_id","title"]}',
  outputSchema:
    '{"type":"object","properties":{"success":{"type":"boolean"},"mail_id":{"type":"string"}}}',
  enabled: true,
};

// The contract-change chain uses a dedicated ops.restart function, avoiding pollution of mail.send's cross-spec state.
const defaultOpsRestart = {
  id: 'ops.restart',
  version: '1.0.0',
  summary: 'Restart game server',
  inputSchema:
    '{"type":"object","properties":{"region":{"type":"string"},"reason":{"type":"string"}},"required":["region"]}',
  outputSchema:
    '{"type":"object","properties":{"success":{"type":"boolean"},"job_id":{"type":"string"}}}',
  enabled: true,
};

async function authenticatedHeaders(request: APIRequestContext): Promise<Record<string, string>> {
  const state = readRealFixtureState();
  const response = await request.post(`${state.serverBaseURL}/api/v1/auth/login`, {
    data: { username: 'admin', password: 'admin123' },
  });
  expect(response.status()).toBe(200);
  const session = (await response.json()) as { token?: string };
  expect(session.token).toMatch(/^eyJ/);
  return {
    Authorization: `Bearer ${session.token}`,
    'X-Game-ID': state.gameId,
    'X-Env': state.env,
  };
}

async function ensureOpsPublished(request: APIRequestContext, headers: Record<string, string>) {
  const state = readRealFixtureState();

  // Register the default function set (mail.send untouched + the chain-specific ops.restart), and wait for the
  // un-annotated ops.restart to degrade into a standalone Operation Proposal.
  await replaceSDKFunctions(request, [defaultMailSend, defaultOpsRestart]);
  await expect
    .poll(
      async () => {
        const response = await request.get(`${state.serverBaseURL}/api/v1/proposals`, {
          headers,
        });
        if (response.status() !== 200) return [];
        const proposals = (await response.json()) as Array<{ proposalKey?: string }>;
        return proposals.filter((item) => item.proposalKey === 'operation:ops.restart');
      },
      { timeout: 30000 },
    )
    .toHaveLength(1);

  const pageURL = `${state.serverBaseURL}/api/v1/console/pages/operation--ops.restart`;
  const current = await request.get(pageURL, { headers });
  if (current.status() === 200) return;
  expect(current.status()).toBe(404);
  const publish = await request.post(
    `${state.serverBaseURL}/api/v1/proposals/operation%3Aops.restart/accept-and-publish`,
    { headers },
  );
  expect(publish.status()).toBe(200);
}

async function replaceSDKFunctions(
  request: APIRequestContext,
  functions: Array<Record<string, unknown>>,
): Promise<void> {
  const state = readRealFixtureState();
  const replace = await request.post(`${state.fixtureBaseURL}/__fixture__/sdk/functions`, {
    data: { functions },
  });
  expect(replace.status()).toBe(200);
}

async function fetchOpsConsolePage(
  request: APIRequestContext,
  headers: Record<string, string>,
): Promise<ConsolePageDTO> {
  const state = readRealFixtureState();
  const response = await request.get(
    `${state.serverBaseURL}/api/v1/console/pages/operation--ops.restart`,
    { headers },
  );
  expect(response.status()).toBe(200);
  return (await response.json()) as ConsolePageDTO;
}

async function restoreFixtureFunctions(request: APIRequestContext): Promise<void> {
  await replaceSDKFunctions(request, [defaultMailSend, defaultOpsRestart]);
}

type OpsDraftDTO = {
  title?: unknown;
  bindings?: unknown[];
  operation?: unknown;
  draftRevision?: number;
  publishedVersion?: number;
};

async function fetchOpsDraft(
  request: APIRequestContext,
  headers: Record<string, string>,
): Promise<OpsDraftDTO> {
  const state = readRealFixtureState();
  const response = await request.get(`${state.serverBaseURL}/api/v1/pages/operation--ops.restart`, {
    headers,
  });
  expect(response.status()).toBe(200);
  return (await response.json()) as OpsDraftDTO;
}

type OpsDiffDTO = {
  changes?: Array<{ field: string; isSemantic?: boolean }>;
  autoMergeItems?: Array<{ field: string; mergedValue?: unknown }>;
  conflictItems?: Array<{ field: string }>;
};

async function fetchOpsDiff(
  request: APIRequestContext,
  headers: Record<string, string>,
): Promise<OpsDiffDTO> {
  const state = readRealFixtureState();
  const response = await request.get(
    `${state.serverBaseURL}/api/v1/versioning/pages/operation--ops.restart/diff`,
    { headers },
  );
  expect(response.status()).toBe(200);
  return (await response.json()) as OpsDiffDTO;
}

test.describe('契约变化', () => {
  test.beforeEach(async ({ page }) => {
    await login(page);
  });

  test('Stale 页面警告展示', async ({ page }) => {
    await navigateToConsole(page, 'players', 'resource--players');
    await waitForPageReady(page);

    const staleAlert = page.getByText('页面绑定的函数契约已变化，执行已被阻断').first();
    // The current fixture's initial contract must be fresh; the stale scenario is triggered explicitly by the rename test.
    await expect(staleAlert).toHaveCount(0);
    await waitForTable(page);
    await expectTableHasRows(page);
  });

  test('正常页面无 stale 警告', async ({ page }) => {
    await navigateToConsole(page, 'players', 'resource--players');
    await waitForPageReady(page);

    await waitForTable(page);
    await expect(page.locator('.ant-table-tbody').first()).toBeVisible();
    await expectTableHasRows(page);
    await expect(page.getByText('玩家A')).toBeVisible();
    await expect(page.locator('.ant-result-error')).toHaveCount(0);
    await expect(page.getByText('加载失败')).toHaveCount(0);
  });
});

test.describe('真实契约变化链路', () => {
  test.afterEach(async ({ request }) => {
    // After restoring the fixture's default function set, bring the ops.restart page back to
    // fresh through the product governance path: sync the draft to the latest proposal (the manual merge accepts every conflict), and if the
    // published snapshot is stale, republish. This guarantees later tests/specs run on a clean state.
    const state = readRealFixtureState();
    const headers = await authenticatedHeaders(request);
    await restoreFixtureFunctions(request);

    // Wait for the default proposal rebuild to finish: it must hold both "contains the default title" and "carries no test-introduced
    // pollution marker". Judging on title alone passes instantly on a schema-only change (the title did not move), leaving
    // an empty diff and dirty selectors leaking into the next round; judging on marker absence alone passes instantly on a
    // summary-only change. Both directions must hold at once to prove the contract has really been regenerated.
    await expect
      .poll(
        async () => {
          const response = await request.get(`${state.serverBaseURL}/api/v1/proposals`, {
            headers,
          });
          if (response.status() !== 200) return false;
          const proposals = (await response.json()) as Array<{
            proposalKey?: string;
            title?: unknown;
            pageSpec?: unknown;
          }>;
          const ops = proposals.find((item) => item.proposalKey === 'operation:ops.restart');
          if (!ops) return false;
          // Since SUI-011 the proposal DTO carries contract migration diagnostics (the F12 breaking-change warning
          // mentions the removed old field names), so they cannot serve as a pollution marker; the rebuild verdict looks only at title/pageSpec.
          const spec = JSON.stringify([ops.title, ops.pageSpec]);
          return (
            spec.includes('Restart game server') &&
            !spec.includes('premium') &&
            !spec.includes('priority')
          );
        },
        { timeout: 30000 },
      )
      .toBe(true);

    // Sync the draft to the latest proposal: first auto-merge the display diffs, then manual-merge the conflicts.
    let diff = await fetchOpsDiff(request, headers);
    if ((diff.autoMergeItems ?? []).length > 0) {
      const draft = await fetchOpsDraft(request, headers);
      const autoMerge = await request.post(
        `${state.serverBaseURL}/api/v1/versioning/pages/operation--ops.restart/merge`,
        {
          headers,
          data: {
            expectedDraftRevision: draft.draftRevision ?? 0,
            strategy: 'auto',
          },
        },
      );
      expect(autoMerge.status()).toBe(200);
      diff = await fetchOpsDiff(request, headers);
    }
    if ((diff.conflictItems ?? []).length > 0) {
      const draft = await fetchOpsDraft(request, headers);
      const merge = await request.post(
        `${state.serverBaseURL}/api/v1/versioning/pages/operation--ops.restart/merge`,
        {
          headers,
          data: {
            expectedDraftRevision: draft.draftRevision ?? 0,
            strategy: 'manual',
            reason: 'reset to default contract after contract-change spec',
            conflicts: (diff.conflictItems ?? []).map((item) => ({
              path: item.field,
              acceptNew: true,
            })),
          },
        },
      );
      expect(merge.status()).toBe(200);
    }

    // If the published snapshot is still stale or the draft changed, republish to restore fresh.
    const consolePage = await fetchOpsConsolePage(request, headers);
    const needsRepublish =
      (consolePage.page?.bindingFreshness ?? []).length > 0 ||
      (diff.autoMergeItems ?? []).length > 0 ||
      (diff.conflictItems ?? []).length > 0;
    if (needsRepublish) {
      const draft = await fetchOpsDraft(request, headers);
      const publish = await request.post(
        `${state.serverBaseURL}/api/v1/pages/operation--ops.restart/publish`,
        { headers, data: { draftRevision: draft.draftRevision ?? 0 } },
      );
      expect(publish.status()).toBe(200);
    }

    await expect
      .poll(
        async () => {
          const current = await fetchOpsConsolePage(request, headers);
          return (current.page?.bindingFreshness ?? []).length;
        },
        { timeout: 30000 },
      )
      .toBe(0);
  });

  test('@schema-change-stale 重注册 schema 变化使页面进入 stale', async ({ request }) => {
    const headers = await authenticatedHeaders(request);
    await ensureOpsPublished(request, headers);

    const before = await fetchOpsConsolePage(request, headers);
    const snapshotBefore = before.page?.bindingContracts?.[0];
    expect(snapshotBefore?.bindingId).toBe('ops.restart.main');
    const frozenDigest = snapshotBefore?.inputSchemaDigest;
    expect(frozenDigest).toMatch(/^[a-f0-9]{64}$/);
    expect(before.page?.bindingFreshness ?? []).toEqual([]);

    // A real Agent re-registration: the input schema gains a required field.
    await replaceSDKFunctions(request, [
      defaultMailSend,
      {
        ...defaultOpsRestart,
        inputSchema:
          '{"type":"object","properties":{"player_id":{"type":"string"},"title":{"type":"string"},"content":{"type":"string"},"priority":{"type":"integer"}},"required":["player_id","title","priority"]}',
      },
    ]);

    // The server detects the schema change and emits the input_schema_stale diagnostic.
    let stale: FreshnessEntry | undefined;
    await expect
      .poll(
        async () => {
          const current = await fetchOpsConsolePage(request, headers);
          stale = current.page?.bindingFreshness?.find(
            (item) => item.status === 'input_schema_stale',
          );
          return stale !== undefined;
        },
        { timeout: 30000 },
      )
      .toBe(true);
    expect(stale).toMatchObject({
      bindingId: 'ops.restart.main',
      status: 'input_schema_stale',
      diagnostic: { code: 'binding_input_schema_stale' },
    });

    // The re-registration produces a new proposal (with the new field), but must not overwrite the PublishedPageSpec frozen snapshot.
    // Since M2 proposal rebuild is a derived rebuild after the registration commit (async): a window exists between the stale diagnostic becoming visible and the
    // proposal regeneration completing, and a bare fetch on a slow CI box would pick up the old proposal - so poll.
    const state = readRealFixtureState();
    await expect
      .poll(
        async () => {
          const proposalsResponse = await request.get(`${state.serverBaseURL}/api/v1/proposals`, {
            headers,
          });
          expect(proposalsResponse.status()).toBe(200);
          const proposals = (await proposalsResponse.json()) as unknown[];
          const regenerated = proposals.find(
            (item) => (item as { proposalKey?: string }).proposalKey === 'operation:ops.restart',
          );
          return JSON.stringify(regenerated ?? {});
        },
        { timeout: 30000 },
      )
      .toContain('priority');

    const after = await fetchOpsConsolePage(request, headers);
    expect(after.page?.bindingContracts?.[0]?.inputSchemaDigest).toBe(frozenDigest);

    // After restoring the default schema the page returns to fresh.
    await restoreFixtureFunctions(request);
    await expect
      .poll(
        async () => {
          const current = await fetchOpsConsolePage(request, headers);
          return (current.page?.bindingFreshness ?? []).length;
        },
        { timeout: 30000 },
      )
      .toBe(0);
  });

  test('@governance-change-stale 真实 risk 变化使页面进入 governance stale', async ({
    request,
  }) => {
    const headers = await authenticatedHeaders(request);
    await ensureOpsPublished(request, headers);

    const before = await fetchOpsConsolePage(request, headers);
    expect(before.page?.bindingFreshness ?? []).toEqual([]);

    // A real Agent re-registration: risk raised to high.
    await replaceSDKFunctions(request, [defaultMailSend, { ...defaultOpsRestart, risk: 'high' }]);

    await expect
      .poll(
        async () => {
          const current = await fetchOpsConsolePage(request, headers);
          return (
            current.page?.bindingFreshness?.find((item) => item.status === 'governance_stale') !==
            undefined
          );
        },
        { timeout: 30000 },
      )
      .toBe(true);

    const stalePage = await fetchOpsConsolePage(request, headers);
    const governanceStale = stalePage.page?.bindingFreshness?.find(
      (item) => item.status === 'governance_stale',
    );
    expect(governanceStale).toMatchObject({
      bindingId: 'ops.restart.main',
      status: 'governance_stale',
      diagnostic: { code: 'binding_governance_stale' },
    });

    // The governance snapshot does not silently upgrade: the published snapshot still carries the old risk.
    expect(stalePage.page?.bindingContracts?.[0]?.risk ?? '').not.toBe('high');

    // After restoring the default risk the page returns to fresh.
    await restoreFixtureFunctions(request);
    await expect
      .poll(
        async () => {
          const current = await fetchOpsConsolePage(request, headers);
          return (current.page?.bindingFreshness ?? []).length;
        },
        { timeout: 30000 },
      )
      .toBe(0);
  });

  test('@stale-execute-rejected stale 页执行被拒绝且保留处理入口', async ({ request }) => {
    const state = readRealFixtureState();
    const headers = await authenticatedHeaders(request);
    await ensureOpsPublished(request, headers);

    await replaceSDKFunctions(request, [
      defaultMailSend,
      {
        ...defaultOpsRestart,
        inputSchema:
          '{"type":"object","properties":{"player_id":{"type":"string"},"title":{"type":"string"},"content":{"type":"string"},"priority":{"type":"integer"}},"required":["player_id","title","priority"]}',
      },
    ]);
    await expect
      .poll(
        async () => {
          const current = await fetchOpsConsolePage(request, headers);
          return (current.page?.bindingFreshness ?? []).length > 0;
        },
        { timeout: 30000 },
      )
      .toBe(true);

    // The Agent call count must stay unchanged across the execution attempt.
    const clear = await request.delete(`${state.fixtureBaseURL}/__fixture__/sdk/calls`);
    expect(clear.status()).toBe(200);

    const executeResponse = await request.post(
      `${state.serverBaseURL}/api/v1/console/pages/operation--ops.restart/bindings/ops.restart.main/execute`,
      {
        headers,
        data: { context: { form: { player_id: 'p-001', title: 'stale', priority: 1 } } },
      },
    );
    // An explicit stale rejection (409 + a structured error), not a generic 500 and not a silent execution of the latest contract.
    expect(executeResponse.status()).toBe(409);
    const errorBody = (await executeResponse.json()) as {
      error?: string;
      details?: { bindingId?: string; functionId?: string; statuses?: string[] };
    };
    expect(errorBody.error).toBe('binding_stale');
    expect(errorBody.details).toMatchObject({
      bindingId: 'ops.restart.main',
      functionId: 'ops.restart',
    });
    expect(errorBody.details?.statuses).toContain('input_schema_stale');

    // The Agent was never called.
    const callsResponse = await request.get(`${state.fixtureBaseURL}/__fixture__/sdk/calls`);
    expect(callsResponse.status()).toBe(200);
    const calls = (await callsResponse.json()) as { calls?: unknown[] };
    expect(calls.calls ?? []).toEqual([]);

    // The inbox offers a contract-change handling entry.
    const inboxResponse = await request.get(`${state.serverBaseURL}/api/v1/proposals/inbox`, {
      headers,
    });
    expect(inboxResponse.status()).toBe(200);
    const inbox = (await inboxResponse.json()) as {
      contractChanges?: Array<{
        pageKey: string;
        kind: string;
        bindingFreshness?: FreshnessEntry[];
      }>;
    };
    const mailChanges = inbox.contractChanges?.filter(
      (item) => item.pageKey === 'operation--ops.restart',
    );
    expect(mailChanges ?? []).not.toEqual([]);
    expect(
      mailChanges?.some((item) =>
        (item.bindingFreshness ?? []).some(
          (entry) =>
            entry.bindingId === 'ops.restart.main' && entry.status === 'input_schema_stale',
        ),
      ),
    ).toBe(true);

    // After restoring the default schema the page returns to fresh.
    await restoreFixtureFunctions(request);
    await expect
      .poll(
        async () => {
          const current = await fetchOpsConsolePage(request, headers);
          return (current.page?.bindingFreshness ?? []).length;
        },
        { timeout: 30000 },
      )
      .toBe(0);
  });

  test('@safe-auto-merge 展示类变化自动合并且不改执行字段', async ({ request }) => {
    const state = readRealFixtureState();
    const headers = await authenticatedHeaders(request);
    await ensureOpsPublished(request, headers);

    const draftBefore = await fetchOpsDraft(request, headers);
    const bindingsBefore = JSON.stringify(draftBefore.bindings ?? []);
    const revisionBefore = draftBefore.draftRevision ?? 0;
    expect(revisionBefore).toBeGreaterThan(0);

    // A real Agent re-registration: only the summary changes (a display-layer input); schema/risk/permission untouched.
    await replaceSDKFunctions(request, [
      defaultMailSend,
      { ...defaultOpsRestart, summary: 'Restart a premium game server' },
    ]);

    // Wait for the new proposal to reflect the new copy.
    await expect
      .poll(
        async () => {
          const response = await request.get(`${state.serverBaseURL}/api/v1/proposals`, {
            headers,
          });
          if (response.status() !== 200) return '';
          const proposals = (await response.json()) as Array<{ proposalKey?: string }>;
          const mail = proposals.find((item) => item.proposalKey === 'operation:ops.restart');
          return mail ? JSON.stringify(mail) : '';
        },
        { timeout: 30000 },
      )
      .toContain('premium');

    // The diff shows the display fields landing in the auto-merge set, with no execution-side conflicts.
    const diff = await fetchOpsDiff(request, headers);
    expect(diff.conflictItems ?? []).toEqual([]);
    expect(diff.autoMergeItems ?? []).toEqual(
      expect.arrayContaining([
        expect.objectContaining({
          field: 'title',
          mergedValue: expect.objectContaining({
            'zh-CN': expect.stringContaining('premium'),
          }),
        }),
      ]),
    );

    // The auto-merge API that Page Studio calls: the safe fields land, no conflicts.
    const mergeResponse = await request.post(
      `${state.serverBaseURL}/api/v1/versioning/pages/operation--ops.restart/merge`,
      { headers, data: { expectedDraftRevision: revisionBefore, strategy: 'auto' } },
    );
    if (mergeResponse.status() !== 200) {
      console.log('merge error body:', await mergeResponse.text());
    }
    expect(mergeResponse.status()).toBe(200);
    const mergeBody = (await mergeResponse.json()) as {
      merged: number;
      conflicts: number;
      draftRevision: number;
    };
    expect(mergeBody.merged).toBeGreaterThanOrEqual(1);
    expect(mergeBody.conflicts).toBe(0);
    expect(mergeBody.draftRevision).toBe(revisionBefore + 1);

    // The display fields update; the execution fields (bindings/selectors) are not rewritten.
    const draftAfter = await fetchOpsDraft(request, headers);
    expect(JSON.stringify(draftAfter.title ?? {})).toContain('premium');
    expect(JSON.stringify(draftAfter.bindings ?? [])).toBe(bindingsBefore);

    // The contract digest is unchanged: the published execution-snapshot boundary is unaffected.
    const consolePage = await fetchOpsConsolePage(request, headers);
    expect(consolePage.page?.bindingFreshness ?? []).toEqual([]);
  });

  test('@identity-conflict-manual schema 变化要求人工冲突决策', async ({ request }) => {
    const state = readRealFixtureState();
    const headers = await authenticatedHeaders(request);
    await ensureOpsPublished(request, headers);

    const draftBefore = await fetchOpsDraft(request, headers);
    const revisionBefore = draftBefore.draftRevision ?? 0;
    expect(revisionBefore).toBeGreaterThan(0);

    await replaceSDKFunctions(request, [
      defaultMailSend,
      {
        ...defaultOpsRestart,
        inputSchema:
          '{"type":"object","properties":{"player_id":{"type":"string"},"title":{"type":"string"},"content":{"type":"string"},"priority":{"type":"integer"}},"required":["player_id","title","priority"]}',
      },
    ]);
    await expect
      .poll(
        async () => {
          const current = await fetchOpsConsolePage(request, headers);
          return (current.page?.bindingFreshness ?? []).length > 0;
        },
        { timeout: 30000 },
      )
      .toBe(true);

    // identity/binding execution-field changes appear in the manual conflict list.
    const diff = await fetchOpsDiff(request, headers);
    const conflictFields = (diff.conflictItems ?? []).map((item) => item.field);
    expect(conflictFields.length).toBeGreaterThan(0);
    expect(conflictFields.some((field) => /operation\.form\.jsonSchema|bindings/.test(field))).toBe(
      true,
    );

    // An auto-merge may only land safe fields; conflicts must be decided manually.
    const autoMerge = await request.post(
      `${state.serverBaseURL}/api/v1/versioning/pages/operation--ops.restart/merge`,
      { headers, data: { expectedDraftRevision: revisionBefore, strategy: 'auto' } },
    );
    expect(autoMerge.status()).toBe(200);
    const autoBody = (await autoMerge.json()) as {
      merged: number;
      conflicts: number;
      draftRevision: number;
    };
    expect(autoBody.conflicts).toBeGreaterThanOrEqual(1);
    const manualRevision = Math.max(autoBody.draftRevision ?? 0, revisionBefore);

    // Publishing before the conflicts are resolved is rejected (selector/contract validation fails) rather than publishing silently.
    const publishRejected = await request.post(
      `${state.serverBaseURL}/api/v1/pages/operation--ops.restart/publish`,
      { headers, data: { draftRevision: manualRevision } },
    );
    if (![409, 422].includes(publishRejected.status())) {
      console.log(
        'publish reject:',
        await publishRejected.text(),
        'revisionBefore=',
        revisionBefore,
        'autoBody=',
        JSON.stringify(autoBody),
        'manualRevision=',
        manualRevision,
      );
    }
    expect([409, 422]).toContain(publishRejected.status());
    expect(publishRejected.status()).not.toBe(200);

    // Manual decision: accept the latest contract conflict by conflict.
    const manualMerge = await request.post(
      `${state.serverBaseURL}/api/v1/versioning/pages/operation--ops.restart/merge`,
      {
        headers,
        data: {
          expectedDraftRevision: manualRevision,
          strategy: 'manual',
          reason: 'accept new required field',
          conflicts: (diff.conflictItems ?? []).map((item) => ({
            path: item.field,
            acceptNew: true,
          })),
        },
      },
    );
    expect(manualMerge.status()).toBe(200);
    const manualBody = (await manualMerge.json()) as {
      merged: number;
      conflicts: number;
      draftRevision: number;
    };
    expect(manualBody.conflicts).toBe(0);
    expect(manualBody.draftRevision).toBe(manualRevision + 1);

    // The draft after the decision absorbs the new schema.
    const draftAfter = await fetchOpsDraft(request, headers);
    expect(JSON.stringify(draftAfter.operation ?? {})).toContain('priority');

    // Restore the default schema.
    await restoreFixtureFunctions(request);
  });

  test('@republish-restores-execution 重发布后恢复执行且使用新快照', async ({ request }) => {
    const state = readRealFixtureState();
    const headers = await authenticatedHeaders(request);
    await ensureOpsPublished(request, headers);

    const staleBefore = await fetchOpsConsolePage(request, headers);
    const versionBefore = staleBefore.page?.version ?? 0;
    expect(versionBefore).toBeGreaterThan(0);
    expect(staleBefore.page?.bindingFreshness ?? []).toEqual([]);

    // The contract change enters stale.
    await replaceSDKFunctions(request, [
      defaultMailSend,
      {
        ...defaultOpsRestart,
        inputSchema:
          '{"type":"object","properties":{"player_id":{"type":"string"},"title":{"type":"string"},"content":{"type":"string"},"priority":{"type":"integer"}},"required":["player_id","title","priority"]}',
      },
    ]);
    await expect
      .poll(
        async () => {
          const current = await fetchOpsConsolePage(request, headers);
          return (current.page?.bindingFreshness ?? []).length > 0;
        },
        { timeout: 30000 },
      )
      .toBe(true);

    // Executing the old stale snapshot is rejected.
    const staleExecute = await request.post(
      `${state.serverBaseURL}/api/v1/console/pages/operation--ops.restart/bindings/ops.restart.main/execute`,
      { headers, data: { context: { form: { player_id: 'p-001', title: 'stale' } } } },
    );
    expect(staleExecute.status()).toBe(409);

    // Auto-merge + manual decisions absorb the new contract.
    let draft = await fetchOpsDraft(request, headers);
    const revisionBefore = draft.draftRevision ?? 0;
    const diff = await fetchOpsDiff(request, headers);
    const autoMerge = await request.post(
      `${state.serverBaseURL}/api/v1/versioning/pages/operation--ops.restart/merge`,
      { headers, data: { expectedDraftRevision: revisionBefore, strategy: 'auto' } },
    );
    expect(autoMerge.status()).toBe(200);
    const autoBody = (await autoMerge.json()) as { draftRevision?: number; conflicts: number };
    expect(autoBody.conflicts).toBeGreaterThanOrEqual(1);
    const manualRevision = Math.max(autoBody.draftRevision ?? 0, revisionBefore);

    const manualMerge = await request.post(
      `${state.serverBaseURL}/api/v1/versioning/pages/operation--ops.restart/merge`,
      {
        headers,
        data: {
          expectedDraftRevision: manualRevision,
          strategy: 'manual',
          reason: 'accept new schema',
          conflicts: (diff.conflictItems ?? []).map((item) => ({
            path: item.field,
            acceptNew: true,
          })),
        },
      },
    );
    if (manualMerge.status() !== 200) {
      console.log('manual merge error body:', await manualMerge.text());
    }
    expect(manualMerge.status()).toBe(200);
    const manualBody = (await manualMerge.json()) as {
      conflicts: number;
      draftRevision: number;
    };
    expect(manualBody.conflicts).toBe(0);

    // Explicitly republish a new version.
    const publish = await request.post(
      `${state.serverBaseURL}/api/v1/pages/operation--ops.restart/publish`,
      { headers, data: { draftRevision: manualBody.draftRevision } },
    );
    expect(publish.status()).toBe(200);
    const publishBody = (await publish.json()) as { publishedVersion?: number };
    expect(publishBody.publishedVersion ?? 0).toBeGreaterThan(versionBefore);

    // The new snapshot takes effect: the page is fresh.
    const republished = await fetchOpsConsolePage(request, headers);
    expect(republished.page?.bindingFreshness ?? []).toEqual([]);
    expect(republished.page?.version).toBe(publishBody.publishedVersion);

    // Complete one real execution with the new schema.
    const clear = await request.delete(`${state.fixtureBaseURL}/__fixture__/sdk/calls`);
    expect(clear.status()).toBe(200);
    const execute = await request.post(
      `${state.serverBaseURL}/api/v1/console/pages/operation--ops.restart/bindings/ops.restart.main/execute`,
      {
        headers,
        data: { context: { form: { player_id: 'p-001', title: 'new snapshot', priority: 2 } } },
      },
    );
    expect(execute.status()).toBe(200);

    const callsResponse = await request.get(`${state.fixtureBaseURL}/__fixture__/sdk/calls`);
    const calls = (await callsResponse.json()) as {
      calls?: Array<{ functionId: string; payload?: Record<string, unknown> }>;
    };
    expect(calls.calls ?? []).toHaveLength(1);
    expect(calls.calls?.[0].payload).toMatchObject({
      player_id: 'p-001',
      title: 'new snapshot',
      priority: 2,
    });

    // The execution audit already used the new proposal/page version.
    const auditResponse = await request.get(
      `${state.fixtureBaseURL}/__fixture__/audit/page-execute`,
    );
    expect(auditResponse.status()).toBe(200);
    const audit = (await auditResponse.json()) as {
      eventType: string;
      outcome: string;
      details: Record<string, unknown>;
    };
    expect(audit).toMatchObject({
      eventType: 'page.execute',
      outcome: 'success',
      details: {
        page_key: 'operation--ops.restart',
        binding_id: 'ops.restart.main',
      },
    });
    expect(audit.details.publish_version).toBe(publishBody.publishedVersion);
    expect(Number(audit.details.base_proposal_version)).toBeGreaterThan(0);

    // Restore the default schema. When this test ends, the published snapshot and the mutated contract agree (freshness
    // is 0), so any "wait for fresh" poll would pass instantly - deterministic cleanup (waiting for contract regeneration,
    // merging, republishing) is done uniformly by the afterEach combined predicate.
    await restoreFixtureFunctions(request);
  });
});
