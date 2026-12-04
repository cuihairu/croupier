/** the map facet clicks 'load': {} -> (r?.maps || []) right arm -> empty grid (no small cards) */

import { test, expect } from '@playwright/test';
import type { APIRequestContext } from '@playwright/test';
import { readRealFixtureState } from './helpers/realFixture';
import { login, navigateToConsole, waitForPageReady } from './helpers';

type PipelineSummaryDTO = {
  operations: number;
  contractsCreated: number;
  templatesUpdated: number;
  proposalsCreated: number;
  diagnostics?: Array<{ code: string; severity: string }>;
};

type UploadSourceResponseDTO = {
  source: { sourceId: string; operationCount: number };
  summary?: PipelineSummaryDTO;
};

type FunctionDescriptorDTO = {
  id: string;
  executionState?: string;
  version?: string;
  inputSchema?: unknown;
  outputSchema?: unknown;
};

type ProposalDTO = {
  proposalKey: string;
  pageKey: string;
  pageType: string;
  status: string;
};

type CompositeSaveResponseDTO = {
  proposalKey: string;
  pageKey: string;
  pageType: string;
  quality: string;
  published: boolean;
  publishError?: string;
};

type ConsolePageDTO = {
  page?: {
    pageKey: string;
    version?: number;
    bindings?: Array<{ id: string; functionId: string }>;
    bindingFreshness?: Array<{ status: string; bindingId?: string }>;
  };
};

type FixtureSDKFunctionDTO = {
  id: string;
  version?: string;
  summary?: string;
  inputSchema?: string;
  outputSchema?: string;
  enabled: boolean;
};

type OpenAPIDoc = Record<string, unknown>;

// upload-as-page (contract and binding orthogonalized) real-dashboard scenario (todo.md T11 E2E,
// design doc docs/architecture/ui-generation-upload-pipeline.md).
// Coverage: 1. @upload-pipeline-summary no agent uploads OpenAPI -> unbound contract + component template + page proposal generated in one pass, the response summary counts match the actual output. 2. @upload-single-section-page a single-function-section composite page saves/publishes/executes (the >=2-section limit is removed). 3. @upload-unbound-empty-state an unbound contract execute 409 executor_unbound; the published page renders the 'unbound executor' empty state (no mock fallback). 4. @upload-auto-bind runtime registration of a same-named function auto-flips bound, the page becomes executable again. 5. @upload-auto-publish publishReview=auto (the fixture injects CROUPIER_E2E_PUBLISH_REVIEW=auto) makes the composite save land directly into published_page_specs, no manual proposal acceptance needed.
// Isolation: all use uploadalpha/uploadbeta/uploadgamma independent functionId prefixes and independent source names, never touching the players/mail shared material; generated pages are reclaimed in-test via DELETE /api/v1/versioning/pages/:pageKey (sources have no delete route, the independent names guarantee no side effect on the shared scope). The SDK function set is restored to the fixture default after use (mail.send + mail.wait).
const fixtureDefaultFunctions: FixtureSDKFunctionDTO[] = [
  {
    id: 'mail.send',
    version: '1.0.0',
    summary: 'Send an in-game mail',
    inputSchema:
      '{"type":"object","properties":{"player_id":{"type":"string"},"title":{"type":"string"},"content":{"type":"string"}},"required":["player_id","title"]}',
    outputSchema:
      '{"type":"object","properties":{"success":{"type":"boolean"},"mail_id":{"type":"string"}}}',
    enabled: true,
  },
  {
    id: 'mail.wait',
    version: '1.0.0',
    summary: 'Wait until completion or cancellation',
    inputSchema:
      '{"type":"object","properties":{"wait_ms":{"type":"integer","minimum":1}},"required":["wait_ms"]}',
    outputSchema:
      '{"type":"object","properties":{"success":{"type":"boolean"},"waited_ms":{"type":"integer"}}}',
    enabled: true,
  },
];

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

async function listDescriptors(
  request: APIRequestContext,
  headers: Record<string, string>,
): Promise<FunctionDescriptorDTO[]> {
  const state = readRealFixtureState();
  const response = await request.get(`${state.serverBaseURL}/api/v1/functions/descriptors`, {
    headers,
  });
  expect(response.status()).toBe(200);
  return ((await response.json()) as { functions?: FunctionDescriptorDTO[] }).functions ?? [];
}

async function listProposalKeys(
  request: APIRequestContext,
  headers: Record<string, string>,
): Promise<string[]> {
  const state = readRealFixtureState();
  const response = await request.get(`${state.serverBaseURL}/api/v1/proposals`, { headers });
  expect(response.status()).toBe(200);
  return ((await response.json()) as ProposalDTO[]).map((item) => item.proposalKey);
}

async function uploadSource(
  request: APIRequestContext,
  headers: Record<string, string>,
  name: string,
  spec: OpenAPIDoc,
): Promise<UploadSourceResponseDTO> {
  const state = readRealFixtureState();
  const response = await request.post(`${state.serverBaseURL}/api/v1/openapi/sources`, {
    headers,
    data: { name, spec },
  });
  if (response.status() !== 201) {
    console.log('upload source error body:', await response.text());
  }
  expect(response.status()).toBe(201);
  return (await response.json()) as UploadSourceResponseDTO;
}

async function acceptAndPublish(
  request: APIRequestContext,
  headers: Record<string, string>,
  proposalKey: string,
): Promise<void> {
  const state = readRealFixtureState();
  const response = await request.post(
    `${state.serverBaseURL}/api/v1/proposals/${encodeURIComponent(proposalKey)}/accept-and-publish`,
    { headers },
  );
  if (response.status() !== 200) {
    console.log('accept-and-publish error body:', await response.text());
  }
  expect(response.status()).toBe(200);
}

async function fetchConsolePage(
  request: APIRequestContext,
  headers: Record<string, string>,
  pageKey: string,
): Promise<ConsolePageDTO> {
  const state = readRealFixtureState();
  const response = await request.get(
    `${state.serverBaseURL}/api/v1/console/pages/${encodeURIComponent(pageKey)}`,
    { headers },
  );
  expect(response.status()).toBe(200);
  return (await response.json()) as ConsolePageDTO;
}

async function deletePage(
  request: APIRequestContext,
  headers: Record<string, string>,
  pageKey: string,
): Promise<void> {
  const state = readRealFixtureState();
  const response = await request.delete(
    `${state.serverBaseURL}/api/v1/versioning/pages/${encodeURIComponent(pageKey)}`,
    { headers },
  );
  expect([200, 404]).toContain(response.status());
}

function jsonContent(schema: Record<string, unknown>): Record<string, unknown> {
  return { 'application/json': { schema } };
}

const alphaEntitySchema: Record<string, unknown> = {
  type: 'object',
  properties: { id: { type: 'string' }, name: { type: 'string' } },
};

/** aligned with cmd/server DefaultFixtureSDKFunctions: the SDK function-set replacement is full-semantic, */
function alphaDoc(): OpenAPIDoc {
  return {
    openapi: '3.0.3',
    info: { title: 'Upload Alpha API', version: '1.0.0' },
    paths: {
      '/uploadalphas': {
        get: {
          operationId: 'uploadalpha.list',
          summary: 'List upload alphas',
          responses: {
            '200': {
              description: 'OK',
              content: jsonContent({
                type: 'object',
                properties: {
                  items: { type: 'array', items: alphaEntitySchema },
                  total: { type: 'integer' },
                },
              }),
            },
          },
        },
        post: {
          operationId: 'uploadalpha.create',
          summary: 'Create upload alpha',
          requestBody: {
            required: true,
            content: jsonContent({
              type: 'object',
              properties: { name: { type: 'string' } },
              required: ['name'],
            }),
          },
          responses: {
            '201': { description: 'Created', content: jsonContent(alphaEntitySchema) },
          },
        },
      },
      '/uploadalphas/{id}': {
        get: {
          operationId: 'uploadalpha.get',
          summary: 'Get upload alpha',
          parameters: [{ name: 'id', in: 'path', required: true, schema: { type: 'string' } }],
          responses: {
            '200': { description: 'OK', content: jsonContent(alphaEntitySchema) },
          },
        },
      },
    },
  };
}

/** scenario 4 must restore this default set after registering uploadgamma.ping to avoid polluting the shared fixture. */
function betaDoc(): OpenAPIDoc {
  return {
    openapi: '3.0.3',
    info: { title: 'Upload Beta API', version: '1.0.0' },
    paths: {
      '/uploadbetas': {
        get: {
          operationId: 'uploadbeta.list',
          summary: 'List upload betas',
          responses: {
            '200': {
              description: 'OK',
              content: jsonContent({
                type: 'object',
                properties: {
                  items: { type: 'array', items: alphaEntitySchema },
                  total: { type: 'integer' },
                },
              }),
            },
          },
        },
      },
      '/uploadbetas/{id}': {
        get: {
          operationId: 'uploadbeta.get',
          summary: 'Get upload beta',
          parameters: [{ name: 'id', in: 'path', required: true, schema: { type: 'string' } }],
          responses: {
            '200': { description: 'OK', content: jsonContent(alphaEntitySchema) },
          },
        },
      },
    },
  };
}

/** scenario 1 doc: resource=uploadalphas (list/create/item get), no runtime function. */
function gammaDoc(): OpenAPIDoc {
  return {
    openapi: '3.0.3',
    info: { title: 'Upload Gamma API', version: '1.0.0' },
    paths: {
      '/gamma/ping': {
        post: {
          operationId: 'uploadgamma.ping',
          summary: 'Upload gamma ping',
          'x-capability': 'action',
          requestBody: {
            required: true,
            content: jsonContent({
              type: 'object',
              properties: { message: { type: 'string' } },
              required: ['message'],
            }),
          },
          responses: {
            '200': {
              description: 'OK',
              content: jsonContent({
                type: 'object',
                properties: { ok: { type: 'boolean' } },
              }),
            },
          },
        },
      },
    },
  };
}

test.describe('上传即成页管线', () => {
  test('@upload-pipeline-summary 无运行时函数上传即出 unbound 契约/组件模板/页面提案', async ({
    request,
  }) => {
    const headers = await authenticatedHeaders(request);
    const beforeKeys = await listProposalKeys(request, headers);

    const uploaded = await uploadSource(request, headers, 'upload-alpha-provider', alphaDoc());
    expect(uploaded.source.sourceId).toMatch(/\S/);
    expect(uploaded.source.operationCount).toBe(3);

    // scenario 3 doc: resource=uploadbetas (list + item get), all unbound.
    // scenario 4 doc: explicit x-capability=action (avoiding REST classification inferring resource), produces a standalone operation proposal operation:uploadgamma.ping.
    const summary = uploaded.summary;
    expect(summary).toBeDefined();
    expect(summary?.operations).toBe(3);
    expect(summary?.contractsCreated).toBe(3);
    const afterKeys = await listProposalKeys(request, headers);
    const newProposalKeys = afterKeys.filter((key) => !beforeKeys.includes(key));
    expect(newProposalKeys).toEqual(['resource:uploadalphas']);
    expect(summary?.proposalsCreated).toBe(newProposalKeys.length);
    expect(summary?.templatesUpdated ?? 0).toBeGreaterThanOrEqual(summary?.contractsCreated ?? 0);

    // summary counts match the actual operations: 3 operations -> 3 new unbound contracts,
    const descriptors = await listDescriptors(request, headers);
    for (const functionId of ['uploadalpha.list', 'uploadalpha.create', 'uploadalpha.get']) {
      const fn = descriptors.find((item) => item.id === functionId);
      expect(fn, `descriptor ${functionId} 应存在`).toBeDefined();
      expect(fn?.executionState).toBe('unbound');
    }

    // the proposal diff shows 1 new resource proposal, template count >= contract count (at least one template per contract).
    const state = readRealFixtureState();
    for (const functionId of ['uploadalpha.list', 'uploadalpha.create', 'uploadalpha.get']) {
      const template = await request.get(
        `${state.serverBaseURL}/api/v1/component-templates/fn--${functionId}`,
        { headers },
      );
      expect(template.status(), `template fn--${functionId} 应存在`).toBe(200);
    }
  });

  test('@upload-single-section-page 单区块组合页保存/发布/执行全链', async ({ page, request }) => {
    const headers = await authenticatedHeaders(request);
    const state = readRealFixtureState();
    const pageKey = 'composite--upload-single';

    // the contract lands in the DB with executionState=unbound (no matching runtime function).
    // component templates are generated per contract (fn--<functionId>).
    const save = await request.post(`${state.serverBaseURL}/api/v1/versioning/pages/composite`, {
      headers,
      data: {
        pageKey,
        sections: [{ functionId: 'mail.send', view: 'form', title: '单区块发送邮件' }],
      },
    });
    if (save.status() !== 200) {
      console.log('composite save error body:', await save.text());
    }
    expect(save.status()).toBe(200);
    const saved = (await save.json()) as CompositeSaveResponseDTO;
    expect(saved.pageType).toBe('composite');
    expect(saved.pageKey).toBe(pageKey);
    if (!saved.published) {
      // single-function section (>=2-section limit removed): saving generates a composite proposal;
      await acceptAndPublish(request, headers, saved.proposalKey);
    }

    // with publishReview=auto (fixture injected) the save also publishes directly.
    const consolePage = await fetchConsolePage(request, headers, pageKey);
    expect(consolePage.page?.pageKey).toBe(pageKey);
    expect(consolePage.page?.bindings).toHaveLength(1);
    expect(consolePage.page?.bindings?.[0]).toMatchObject({
      id: 'mail.send',
      functionId: 'mail.send',
    });

    // required-strategy fallback: goes through the manual accept-publish chain (behavior independent of the publishReview config).
    const clear = await request.delete(`${state.fixtureBaseURL}/__fixture__/sdk/calls`);
    expect(clear.status()).toBe(200);
    const form = { player_id: 'p-001', title: 'upload-single', content: 'hello' };
    const execute = await request.post(
      `${state.serverBaseURL}/api/v1/console/pages/${encodeURIComponent(pageKey)}/bindings/mail.send/execute`,
      { headers, data: { context: { form } } },
    );
    if (execute.status() !== 200) {
      console.log('composite execute error body:', await execute.text());
    }
    expect(execute.status()).toBe(200);
    const callsResponse = await request.get(`${state.fixtureBaseURL}/__fixture__/sdk/calls`);
    const calls = (await callsResponse.json()) as {
      calls?: Array<{ functionId: string; payload?: Record<string, unknown> }>;
    };
    expect(calls.calls ?? []).toHaveLength(1);
    expect(calls.calls?.[0].functionId).toBe('mail.send');
    expect(calls.calls?.[0].payload).toMatchObject({
      player_id: 'p-001',
      title: 'upload-single',
    });

    // the publish chain works: the console page is readable, and there is exactly 1 binding (single section).
    await login(page);
    await navigateToConsole(page, 'composite', pageKey);
    await waitForPageReady(page);
    await expect(page.getByText('单区块发送邮件').first()).toBeVisible();
    await expect(page.getByRole('textbox', { name: /player[ _-]?id/i })).toBeVisible();

    await deletePage(request, headers, pageKey);
  });

  test('@upload-unbound-empty-state unbound 契约执行 409 且发布页渲染「未绑定执行器」空态', async ({
    page,
    request,
  }) => {
    const headers = await authenticatedHeaders(request);
    const state = readRealFixtureState();

    await uploadSource(request, headers, 'upload-beta-provider', betaDoc());
    await acceptAndPublish(request, headers, 'resource:uploadbetas');

    const consolePage = await fetchConsolePage(request, headers, 'resource--uploadbetas');
    const listBinding = consolePage.page?.bindings?.find((binding) => binding.id === 'list');
    expect(listBinding).toMatchObject({ id: 'list', functionId: 'uploadbeta.list' });

    // the page is executable: the default selector is the form's same-named path (render-layer section execution only sends context.form).
    const execute = await request.post(
      `${state.serverBaseURL}/api/v1/console/pages/resource--uploadbetas/bindings/list/execute`,
      { headers, data: { context: { form: {} } } },
    );
    expect(execute.status()).toBe(409);
    const errorBody = (await execute.json()) as {
      error?: string;
      details?: { bindingId?: string; functionId?: string };
    };
    expect(errorBody.error).toBe('executor_unbound');
    expect(errorBody.details).toMatchObject({
      bindingId: 'list',
      functionId: 'uploadbeta.list',
    });

    // UI smoke: the published page renders the unique section form per the composite.
    await login(page);
    // server boundary: 409 + stable error code executor_unbound (not 500, not silent execution).
    page.on('request', (r) => {
      if (r.url().includes('/api/v1/console')) {
        console.log(`[DBG REQ] ${r.method()} ${r.url()}`);
      }
    });
    page.on('response', (r) => {
      if (r.url().includes('/api/v1/console')) {
        console.log(`[DBG RES] ${r.status()} ${r.url()}`);
      }
    });
    page.on('requestfailed', (r) => {
      if (r.url().includes('/api/v1/console')) {
        console.log(`[DBG FAIL] ${r.failure()?.errorText} ${r.url()}`);
      }
    });
    page.on('console', (msg) => {
      if (msg.type() === 'error' || msg.type() === 'warning' || msg.text().includes('DBG')) {
        console.log(`[DBG CONSOLE ${msg.type()}] ${msg.text().slice(0, 600)}`);
      }
    });
    page.on('pageerror', (err) => {
      console.log(`[DBG PAGEERROR] ${String(err).slice(0, 600)}`);
    });
    await page.addInitScript(() => {
      const origOpen = XMLHttpRequest.prototype.open;
      XMLHttpRequest.prototype.open = function patchedOpen(
        this: XMLHttpRequest,
        ...args: Parameters<typeof origOpen>
      ) {
        console.log(`[DBG XHR-OPEN] ${String(args[0])} ${String(args[1])}`);
        return origOpen.apply(this, args);
      };
      const origSend = XMLHttpRequest.prototype.send;
      XMLHttpRequest.prototype.send = function patchedSend(
        this: XMLHttpRequest,
        ...args: Parameters<typeof origSend>
      ) {
        console.log(`[DBG XHR-SEND] ${String(JSON.stringify(args[0])?.slice(0, 200))}`);
        return origSend.apply(this, args);
      };
      window.addEventListener('unhandledrejection', (event) => {
        const reason = event.reason as { stack?: string } | undefined;
        console.log(`[DBG UNHANDLED-REJECTION] ${String(reason?.stack ?? reason).slice(0, 800)}`);
      });
    });
    page.on('response', async (response) => {
      if (response.url().includes('/console/pages/resource--uploadbetas')) {
        try {
          console.log(`[DBG PAGE-SPEC] ${(await response.text()).slice(0, 4000)}`);
        } catch {
          /* body unavailable */
        }
      }
    });
    const listExecute = page.waitForResponse(
      (response) =>
        response.url().includes('/bindings/list/execute') && response.request().method() === 'POST',
    );
    await navigateToConsole(page, 'uploadbetas', 'resource--uploadbetas');
    await waitForPageReady(page);
    expect((await listExecute).status()).toBe(409);
    await expect(page.getByText('未绑定执行器')).toBeVisible();
    await expect(page.getByRole('button', { name: '去绑定' })).toBeVisible();
    // frontend: the published page's load triggers a list execute blocked by 409 -> renders a structured empty state (no mock fallback).
    await expect(page.locator('.ant-table-row')).toHaveCount(0);

    await deletePage(request, headers, 'resource--uploadbetas');
  });

  test.describe('自动绑定', () => {
    test.afterEach(async ({ request }) => {
      // DEBUG (temporary): full API network log, to locate whether the list execute is even sent.
      const state = readRealFixtureState();
      const restore = await request.post(`${state.fixtureBaseURL}/__fixture__/sdk/functions`, {
        data: { functions: fixtureDefaultFunctions },
      });
      expect(restore.status()).toBe(200);
    });

    test('@upload-auto-bind 运行时注册同名函数自动翻转 bound 并恢复可执行', async ({ request }) => {
      const headers = await authenticatedHeaders(request);
      const state = readRealFixtureState();
      const pageKey = 'operation--uploadgamma.ping';

      await uploadSource(request, headers, 'upload-gamma-provider', gammaDoc());
      const before = await listDescriptors(request, headers);
      const unbound = before.find((item) => item.id === 'uploadgamma.ping');
      expect(unbound?.executionState).toBe('unbound');

      // empty state means empty data: no fabricated data rows allowed.
      await acceptAndPublish(request, headers, 'operation:uploadgamma.ping');
      const published = await fetchConsolePage(request, headers, pageKey);
      const bindingId = published.page?.bindings?.[0]?.id ?? '';
      expect(bindingId).toMatch(/\S/);

      // restore the fixture default SDK function set to avoid uploadgamma.ping leaking into other specs.
      const blocked = await request.post(
        `${state.serverBaseURL}/api/v1/console/pages/${encodeURIComponent(pageKey)}/bindings/${encodeURIComponent(bindingId)}/execute`,
        { headers, data: { context: { form: { message: 'hello-gamma' } } } },
      );
      expect(blocked.status()).toBe(409);
      expect(((await blocked.json()) as { error?: string }).error).toBe('executor_unbound');

      // unbound material still goes proposal -> publish (contract and binding orthogonal, publishing is not blocked).
      // execute before registration is blocked by 409 executor_unbound.
      const gammaFunction: FixtureSDKFunctionDTO = {
        id: 'uploadgamma.ping',
        version: unbound?.version ?? '1.0.0',
        summary: 'Upload gamma ping',
        inputSchema: JSON.stringify(unbound?.inputSchema ?? {}),
        outputSchema: JSON.stringify(unbound?.outputSchema ?? {}),
        enabled: true,
      };
      const replace = await request.post(`${state.fixtureBaseURL}/__fixture__/sdk/functions`, {
        data: { functions: [...fixtureDefaultFunctions, gammaFunction] },
      });
      expect(replace.status()).toBe(200);

      // runtime-register the same-named function (schema taken from the contract descriptor round-trip, keeping the digest
      await expect
        .poll(
          async () => {
            const descriptors = await listDescriptors(request, headers);
            return descriptors.find((item) => item.id === 'uploadgamma.ping')?.executionState;
          },
          { timeout: 30000 },
        )
        .toBe('bound');

      // consistent to avoid a false stale; version aligned with the upload doc's info.version).
      const afterBind = await fetchConsolePage(request, headers, pageKey);
      expect(afterBind.page?.bindingFreshness ?? []).toEqual([]);

      const clear = await request.delete(`${state.fixtureBaseURL}/__fixture__/sdk/calls`);
      expect(clear.status()).toBe(200);
      const execute = await request.post(
        `${state.serverBaseURL}/api/v1/console/pages/${encodeURIComponent(pageKey)}/bindings/${encodeURIComponent(bindingId)}/execute`,
        { headers, data: { context: { form: { message: 'hello-gamma' } } } },
      );
      if (execute.status() !== 200) {
        console.log('auto-bind execute error body:', await execute.text());
      }
      expect(execute.status()).toBe(200);
      const callsResponse = await request.get(`${state.fixtureBaseURL}/__fixture__/sdk/calls`);
      const calls = (await callsResponse.json()) as {
        calls?: Array<{ functionId: string; payload?: Record<string, unknown> }>;
      };
      expect(calls.calls ?? []).toEqual([
        expect.objectContaining({ functionId: 'uploadgamma.ping' }),
      ]);

      await deletePage(request, headers, pageKey);
    });
  });

  test('@upload-auto-publish publishReview=auto 下 composite 保存即落 published_page_specs', async ({
    request,
  }) => {
    const headers = await authenticatedHeaders(request);
    const state = readRealFixtureState();
    const pageKey = 'composite--upload-autopub';

    const save = await request.post(`${state.serverBaseURL}/api/v1/versioning/pages/composite`, {
      headers,
      data: {
        pageKey,
        sections: [{ functionId: 'mail.send', view: 'form', title: '自动发布区块' }],
      },
    });
    if (save.status() !== 200) {
      console.log('composite save error body:', await save.text());
    }
    expect(save.status()).toBe(200);
    const saved = (await save.json()) as CompositeSaveResponseDTO;
    // D3/T6: registration hits a same-scope same-functionId unbound contract -> auto-flips bound.
    expect(saved.publishError ?? '').toBe('');
    expect(saved.published).toBe(true);

    // the published snapshot stays fresh (schema/governance not drifted), the page becomes executable again.
    const consolePage = await fetchConsolePage(request, headers, pageKey);
    expect(consolePage.page?.pageKey).toBe(pageKey);
    expect(consolePage.page?.version ?? 0).toBeGreaterThanOrEqual(1);
    expect(consolePage.page?.bindings).toHaveLength(1);

    // save-and-publish: no manual proposal acceptance needed; a publish failure degrades back to the manual chain via publishError.
    const proposalsResponse = await request.get(`${state.serverBaseURL}/api/v1/proposals`, {
      headers,
    });
    expect(proposalsResponse.status()).toBe(200);
    const proposals = (await proposalsResponse.json()) as ProposalDTO[];
    const proposal = proposals.find((item) => item.pageKey === pageKey);
    expect(proposal).toBeDefined();
    expect(proposal?.status).not.toBe('pending');

    await deletePage(request, headers, pageKey);
  });
});
