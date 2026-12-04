/**
 * The @fixture-health real-chain fixture health check.
 *
 * Verifies that all four real components of the
 * real-dashboard fixture are usable:
 *   1. the server's HTTP /healthz
 *   2. the fixture control API reports the Agent
 *      connected and the SDK functions registered
 *   3. the /players provider returns the two
 *      deterministic seed records
 *   4. the admin UI can log in with the bootstrap admin
 *      account
 */

import { expect, test } from '@playwright/test';
import { readRealFixtureState } from './helpers/realFixture';
import { login } from './helpers';

interface FixtureHealth {
  status: string;
  gameId: string;
  env: string;
  agentConnected: boolean;
  functions: string[];
}

interface PlayerListResponse {
  items: Array<{ id: string; name: string; level: number }>;
  total: number;
}

test.describe('real-dashboard fixture @fixture-health', () => {
  test('server health endpoint is reachable @fixture-health', async ({ request }) => {
    const state = readRealFixtureState();
    const resp = await request.get(`${state.serverBaseURL}/healthz`);
    expect(resp.status()).toBe(200);
  });

  test('agent connected and SDK function registered @fixture-health', async ({ request }) => {
    const state = readRealFixtureState();
    const resp = await request.get(`${state.fixtureBaseURL}/__fixture__/health`);
    expect(resp.status()).toBe(200);
    const health = (await resp.json()) as FixtureHealth;
    expect(health.status).toBe('ok');
    expect(health.agentConnected).toBe(true);
    expect(health.functions).toContain('mail.send');
  });

  test('players provider serves deterministic seed data @fixture-health', async ({ request }) => {
    const state = readRealFixtureState();
    const resp = await request.get(`${state.providerBaseURL}/players`);
    expect(resp.status()).toBe(200);
    const list = (await resp.json()) as PlayerListResponse;
    expect(list.total).toBe(2);
    expect(list.items.map((item) => item.id)).toEqual(['p-001', 'p-002']);

    const doc = await request.get(`${state.providerBaseURL}/openapi.json`);
    expect(doc.status()).toBe(200);
    const spec = (await doc.json()) as { paths?: Record<string, unknown> };
    expect(Object.keys(spec.paths ?? {})).toEqual(
      expect.arrayContaining(['/players', '/players/{id}', '/players/{id}/kick']),
    );
  });

  test('admin can log into the real server UI @fixture-health', async ({ page }) => {
    await login(page);
    await expect(page.locator('text=登录').first()).not.toBeVisible({ timeout: 10000 });
  });
});
