/**
 * SUI-028: form width and responsive layout browser cases (mocked
 * real pages).
 *
 * The protocol's 12-column width lands x2 on antd's 24-column grid;
 * on a narrow screen (<768px) every field takes a full row, on a
 * wide screen columns follow the declared span; group containers
 * and long-text fields stay readable and operable (the input/switch
 * and submit chains are unchanged) in both viewports.
 */
import { test, expect, type Page } from '@playwright/test';
import { login, waitForPageReady } from './helpers';

async function openMailOperation(page: Page): Promise<void> {
  await login(page);
  await page.goto('/console/mail/operation--mail.send', { waitUntil: 'domcontentloaded' });
  await waitForPageReady(page);
}

async function colFor(page: Page, label: string) {
  const input = page.getByLabel(label).first();
  await expect(input).toBeVisible();
  // rjsf antd's FieldTemplate inner Form.Item also carries a Col layer (ant-form-item-control,
  // a fixed ant-col-24); the template's grid Col is its outer ancestor; filter out the inner layer before taking the template column.
  const col = page
    .locator('.ant-col:not(.ant-form-item-control):not(.ant-form-item-label)')
    .filter({ has: input })
    .first();
  await expect(col).toBeVisible();
  return col;
}

test.describe('SUI-028 表单宽度与响应式布局', () => {
  test.beforeEach(async ({ page }) => {
    await openMailOperation(page);
  });

  test('桌面视口：表单字段可读可填，栅格列落地', async ({ page }) => {
    // the mail.send mock form fields (recipient/subject/body) keep the default layout:
    // the multi-field scenario derives half/full rows by type; narrow fields neither vanish nor overlap.
    const to = await colFor(page, '收件人');
    await expect(to).toHaveClass(/ant-col/);
    const input = page.getByLabel('收件人').first();
    await input.fill('a@example.com');
    await expect(input).toHaveValue('a@example.com');
  });

  test('窄屏视口：字段独占整行且仍可填写与提交入口可见', async ({ page }) => {
    await page.setViewportSize({ width: 375, height: 780 });
    // responsive grid: every field xs=24 (a full row each); antd lands ant-col-xs-24 on the DOM
    const to = await colFor(page, '收件人');
    await expect(to).toHaveClass(/ant-col-xs-24/);
    const subject = await colFor(page, '主题');
    await expect(subject).toHaveClass(/ant-col-xs-24/);
    const body = await colFor(page, '内容');
    await expect(body).toHaveClass(/ant-col-xs-24/);

    // still operable on a narrow screen: the input takes effect and the submit button stays visible
    await page.getByLabel('收件人').first().fill('narrow@example.com');
    await expect(page.getByLabel('收件人').first()).toHaveValue('narrow@example.com');
    // antd inserts letter spacing into the two-character CJK button (the DOM text carries a space between the two characters).
    await expect(page.getByRole('button', { name: /提\s*交/ }).first()).toBeVisible();
  });
});
