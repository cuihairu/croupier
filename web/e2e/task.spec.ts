/**
 * Scenario 6: async task - the TaskPage's full functionality
 */

import { test, expect } from '@playwright/test';
import { login, navigateToConsole, waitForPageReady, expectFormVisible } from './helpers';

test.describe('异步任务', () => {
  test.beforeEach(async ({ page }) => {
    await login(page);
  });

  test('TaskPage 表单加载', async ({ page }) => {
    await navigateToConsole(page, 'reward', 'task--reward.batchGrant');
    await waitForPageReady(page);

    // verify the form rendering
    await expectFormVisible(page);
  });

  test('提交任务', async ({ page }) => {
    await navigateToConsole(page, 'reward', 'task--reward.batchGrant');
    await waitForPageReady(page);

    // the task params come from the published PageSpec's schema; a missing field must fail the test.
    const playerIdsInput = page.getByLabel(/玩家ID|playerIds/i).first();
    await expect(playerIdsInput).toBeVisible();
    await playerIdsInput.fill('1001,1002,1003');

    const rewardIdInput = page.getByLabel(/奖励ID|rewardId/i).first();
    await expect(rewardIdInput).toBeVisible();
    await rewardIdInput.fill('100');

    // submit the task
    const submitBtn = page.getByRole('button', { name: /提\s*交|开始|执\s*行/ }).first();
    await expect(submitBtn).toBeVisible();
    const executeResponse = page.waitForResponse(
      (response) =>
        response.url().includes('/bindings/start/execute') &&
        response.request().method() === 'POST',
    );
    await submitBtn.click();
    const execute = await executeResponse;
    expect(execute.status()).toBe(200);
    await expect(page.getByText('任务已提交', { exact: true }).first()).toBeVisible();
    // taskId only goes into pageState (consumed by status polling / downstream bindings), never on screen: the contract is
    // asserted on the execute response payload (the subtitle no longer renders the raw pageKey)
    const executeBody = (await execute.json()) as {
      result?: { kind?: string; taskId?: string };
    };
    expect(executeBody.result?.kind).toBe('task');
    expect(executeBody.result?.taskId).toMatch(/^task-/);
  });

  test('任务进度展示', async ({ page }) => {
    await navigateToConsole(page, 'reward', 'task--reward.batchGrant');
    await waitForPageReady(page);

    await expect(page.getByText('批量发奖').first()).toBeVisible();
    await expectFormVisible(page);
    await expect(page.getByRole('button', { name: /提\s*交/ })).toBeVisible();
  });
});
