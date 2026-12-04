/**
 * Scenario 3: read-only resource - collection + identity, no write
 * capability
 */

import { test, expect } from '@playwright/test';
import {
  login,
  navigateToConsole,
  waitForPageReady,
  waitForTable,
  expectTableVisible,
} from './helpers';

test.describe('只读资源', () => {
  test.beforeEach(async ({ page }) => {
    await login(page);
  });

  test('只读资源列表加载', async ({ page }) => {
    await navigateToConsole(page, 'orders', 'resource--orders');
    await waitForPageReady(page);
    await waitForTable(page);

    // verify ProTable renders
    await expectTableVisible(page);
  });

  test('只读资源无写操作按钮', async ({ page }) => {
    await navigateToConsole(page, 'orders', 'resource--orders');
    await waitForPageReady(page);
    await waitForTable(page);

    // a read-only resource must not render write-action entries.
    await expect(page.getByRole('button', { name: /新建|创建/ })).toHaveCount(0);

    // verify the table displays normally
    await expectTableVisible(page);
  });

  test('只读资源详情查看', async ({ page }) => {
    await navigateToConsole(page, 'orders', 'resource--orders');
    await waitForPageReady(page);
    await waitForTable(page);

    // click view detail
    const detailBtn = page
      .locator('a:has-text("查看"), button:has-text("查看"), a:has-text("详情")')
      .first();
    await expect(detailBtn).toBeVisible();
    await detailBtn.click();

    // wait for the Drawer to appear
    await page.locator('.ant-drawer').waitFor({ state: 'visible', timeout: 10000 });

    // verify the detail content
    await expect(page.locator('.ant-drawer').first()).toBeVisible();

    // close the Drawer
    await page.locator('.ant-drawer-close').first().click();
  });

  test('只读资源筛选功能', async ({ page }) => {
    await navigateToConsole(page, 'orders', 'resource--orders');
    await waitForPageReady(page);
    await waitForTable(page);

    // verify the table displays normally
    await expectTableVisible(page);

    // filtering is the core interaction of a read-only resource; it must actually render.
    const filterForm = page.locator('.ant-pro-table .ant-form, .ant-table-filter').first();
    await expect(filterForm).toBeVisible();
  });
});
