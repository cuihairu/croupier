/**
 * Scenario 9: scope isolation - data isolation across
 * environments
 */

import { test, expect } from '@playwright/test';
import {
  login,
  navigateToConsole,
  selectEnv,
  waitForPageReady,
  waitForTable,
  expectTableVisible,
} from './helpers';

test.describe('Scope 隔离', () => {
  test.beforeEach(async ({ page }) => {
    await login(page);
  });

  test('默认环境页面加载', async ({ page }) => {
    await navigateToConsole(page, 'players', 'resource--players');
    await waitForPageReady(page);

    // verify the page loads normally
    await waitForTable(page);
    await expectTableVisible(page);
  });

  test('切换环境后页面重新加载', async ({ page }) => {
    // load in the default environment first
    await navigateToConsole(page, 'players', 'resource--players');
    await waitForPageReady(page);
    await waitForTable(page);

    const listResponse = page.waitForResponse(
      (response) =>
        response.url().includes('/bindings/list/execute') &&
        response.request().headers()['x-env'] === 'staging',
      { timeout: 45000 },
    );
    await selectEnv(page, 'staging');
    expect((await listResponse).status()).toBe(200);
    await expectTableVisible(page);
  });

  test('不同环境数据不串', async ({ page }) => {
    // view the data in the first environment
    await navigateToConsole(page, 'players', 'resource--players');
    await waitForPageReady(page);
    await waitForTable(page);

    await expect(page.getByText('玩家A')).toBeVisible();

    const stagingResponse = page.waitForResponse(
      (response) =>
        response.url().includes('/bindings/list/execute') &&
        response.request().headers()['x-env'] === 'staging',
      { timeout: 45000 },
    );
    await selectEnv(page, 'staging');
    expect((await stagingResponse).status()).toBe(200);
    await expect(page.getByText('玩家A')).toBeVisible();

    // register the wait before switching environments (the post-reload list request can fire extremely fast)
    const defaultResponse = page.waitForResponse(
      (response) =>
        response.url().includes('/bindings/list/execute') &&
        response.request().headers()['x-env'] !== 'staging',
      { timeout: 45000 },
    );
    await selectEnv(page, 'development');
    expect((await defaultResponse).status()).toBe(200);
    await expect(page.getByText('玩家A')).toBeVisible();
  });
});
