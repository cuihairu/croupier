/**
 * The i18n language-switch regression
 *
 * After the 2026-09 i18n migration the page copy comes from the
 * locales dictionaries: the default (zh-CN) renders Chinese,
 * en-US renders English. This case locks the umi locale selection
 * chain (localStorage umi_locale > navigator.language) and the
 * dictionary load not regressing into failure -- preventing later
 * migration batches from losing an already-migrated page's en
 * translations or zh default rendering.
 *
 * The other specs assert Chinese under the two playwright.config
 * projects explicitly pinning zh-CN (devices['Desktop Chrome']
 * ships en-US which would override the default through
 * baseNavigator).
 */

import { test, expect } from '@playwright/test';
import { login, waitForPageReady, expectModalVisible } from './helpers';

test.describe('locale 切换', () => {
  test.beforeEach(async ({ page }) => {
    await login(page);
  });

  test('en-US 下资源详情弹窗渲染英文词典文案', async ({ page }) => {
    // umi locale priority: localStorage umi_locale > navigator.language;
    // the init script writes before the app scripts bootstrap; the page starts with en-US selected
    await page.addInitScript(() => localStorage.setItem('umi_locale', 'en-US'));

    await page.goto('/functions/resource-catalog');
    await waitForPageReady(page);

    // the title attribute comes from the not-yet-migrated list page (Chinese); the icon fallback locator is language-independent
    const detailBtn = page
      .locator('button[title="查看详情"], .ant-table-tbody button:has(.anticon-eye)')
      .first();
    await expect(detailBtn).toBeVisible();
    await detailBtn.click();

    await expectModalVisible(page);
    // pages.resourceCatalog.detail.title's en-US dictionary value
    await expect(
      page.getByRole('dialog').getByText('Resource Details', { exact: true }),
    ).toBeVisible();
  });

  test('默认 zh-CN 渲染中文词典文案', async ({ page }) => {
    await page.goto('/functions/resource-catalog');
    await waitForPageReady(page);

    const detailBtn = page
      .locator('button[title="查看详情"], .ant-table-tbody button:has(.anticon-eye)')
      .first();
    await expect(detailBtn).toBeVisible();
    await detailBtn.click();

    await expectModalVisible(page);
    // pages.resourceCatalog.detail.title's zh-CN dictionary value (not the defaultMessage fallback)
    await expect(page.getByRole('dialog').getByText('资源详情', { exact: true })).toBeVisible();
  });
});
