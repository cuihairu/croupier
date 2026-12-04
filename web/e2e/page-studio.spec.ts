/**
 * Page Studio tests
 */

import { test, expect } from '@playwright/test';
import { login, waitForPageReady } from './helpers';

test.describe('Page Studio', () => {
  test.beforeEach(async ({ page }) => {
    await login(page);
  });

  test('页面列表加载', async ({ page }) => {
    await page.goto('/functions/pages');
    await waitForPageReady(page);

    await expect(page.getByText('页面工作台').first()).toBeVisible();
    await expect(page.getByText('默认页面先生成 Proposal')).toBeVisible();
    await expect(page.getByRole('tab', { name: /可直接发布/ })).toBeVisible();
    await expect(page.getByRole('tab', { name: /需要处理/ })).toBeVisible();
    await expect(page.getByRole('tab', { name: /契约变更/ })).toBeVisible();
  });

  test('Proposal Inbox 展示', async ({ page }) => {
    await page.goto('/functions/pages');
    await waitForPageReady(page);

    await expect(page.getByPlaceholder('搜索提案、页面或资源')).toBeVisible();
    await expect(page.getByRole('button', { name: '刷新' }).first()).toBeVisible();
    await expect(page.locator('.ant-result-error')).toHaveCount(0);
    await expect(page.getByText('加载失败')).toHaveCount(0);
  });

  test('预览功能', async ({ page }) => {
    await page.goto('/functions/pages');
    await waitForPageReady(page);

    const previewBtn = page
      .locator('button:has-text("预览"), a:has-text("预览"), button:has-text("Preview")')
      .first();
    await expect(previewBtn).toBeVisible();
    await previewBtn.click();

    await expect(page.getByRole('dialog')).toBeVisible();
    await expect(page.getByRole('dialog').getByText('默认页面预览')).toBeVisible();
    await page.getByRole('dialog').getByRole('button', { name: 'Close' }).click();
    await expect(page.getByRole('dialog')).toBeHidden();
  });

  test('发布功能', async ({ page }) => {
    await page.goto('/functions/pages');
    await waitForPageReady(page);

    // exclude the main view's publish-all button (the modal.confirm flow); hit the proposal row's inline publish
    // (the publish confirm dialog: with mount menu selection; publishing without choosing a menu publishes only)
    const publishBtn = page
      .locator(
        'button:has-text("发布"):not(:has-text("一键")), a:has-text("发布"), button:has-text("Publish")',
      )
      .first();
    await expect(publishBtn).toBeVisible();
    await publishBtn.click();

    const confirmBtn = page.locator('.ant-modal .ant-btn-primary').first();
    await expect(confirmBtn).toBeVisible();
    const publishResponse = page.waitForResponse(
      (response) =>
        response.url().includes('/accept-and-publish') && response.request().method() === 'POST',
    );
    await confirmBtn.click();
    expect((await publishResponse).status()).toBe(200);
    await expect(page.getByText('已直接发布').first()).toBeAttached();
  });

  test('一键发布/下架按钮在主视图直接可见', async ({ page }) => {
    await page.goto('/functions/pages');
    await waitForPageReady(page);

    // do not expand the advanced page management collapse panel; the main view (above the proposal inbox) is directly visible
    await expect(page.getByRole('button', { name: /一键发布全部/ })).toBeVisible();
    await expect(page.getByRole('button', { name: /一键下架全部/ })).toBeVisible();

    // clicking publish-all raises a confirm dialog (modal.confirm); cancelling sends no request
    await page.getByRole('button', { name: /一键发布全部/ }).click();
    await expect(page.getByText('将重算提案并把所有 ready/basic 提案按真实链路发布')).toBeVisible();
    await page.getByRole('button', { name: /取 消/ }).click();
    await expect(page.getByText('将重算提案并把所有 ready/basic 提案按真实链路发布')).toBeHidden();
  });

  test('编辑器内挂载菜单并保存发布', async ({ page }) => {
    await page.goto('/functions/pages');
    await waitForPageReady(page);

    // the advanced page management panel (expanded by default): a draft row's edit (icon-only + Tooltip) opens the EditorModal.
    // the main view's proposal row (same-named resource--players) has no edit icon in its action column; icon filtering separates them naturally
    const row = page
      .getByRole('row', { name: /resource--players/ })
      .filter({ has: page.locator('button:has(.anticon-edit)') });
    await expect(row).toHaveCount(1);
    await row.locator('button:has(.anticon-edit)').click();

    const dialog = page.getByRole('dialog');
    await expect(dialog).toBeVisible();
    await expect(dialog.getByText('页面编辑')).toBeVisible();
    await expect(dialog.getByText('resource--players').first()).toBeVisible();

    // locate the mount selection by its form-item label: for an unmounted page, after the first menu is selected by default
    // (a746f6e52), the select's text is the menu name, not the mount-to-menu placeholder,
    // so filtering by placeholder text fails to locate. Narrow to the mount form-item first, then take the
    // select, avoiding the language-picker combobox inside the dialog.
    const mountSelect = dialog
      .locator('.ant-form-item')
      .filter({ hasText: '挂载菜单' })
      .locator('.ant-select')
      .first();
    await expect(mountSelect).toBeVisible();
    await mountSelect.click();
    const option = page.getByRole('treeitem', { name: /邮件/ }).first();
    await expect(option).toBeVisible();
    const menuResponse = page.waitForResponse(
      (response) =>
        response.url().includes('/pages/resource--players/menu') &&
        response.request().method() === 'PUT',
    );
    await option.click();

    // save and publish: save -> publish -> mount (a mount failure does not roll back the publish)
    const publishResponse = page.waitForResponse(
      (response) =>
        response.url().includes('/pages/resource--players/publish') &&
        response.request().method() === 'POST',
    );
    await dialog.getByRole('button', { name: /保存并发布/ }).click();
    expect((await publishResponse).status()).toBe(200);
    const mounted = await menuResponse;
    expect(mounted.status()).toBe(200);
    expect(mounted.request().postDataJSON()).toEqual({ menuId: 1 });
    await expect(page.getByText('已保存并发布，已挂载到所选菜单').first()).toBeVisible();
  });
});
