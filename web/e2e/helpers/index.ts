/**
 * E2E test helper functions
 */

import { expect } from '@playwright/test';
import type { Page } from '@playwright/test';

/**
 * Page navigation with retry: when the umi dev server recompiles or a client
 * redirect races, page.goto throws net::ERR_ABORTED (it flaked twice on CI
 * for @openapi-list-pagination for this reason). Wait for the page to settle after the abort, then retry.
 */
async function gotoWithRetry(page: Page, url: string, attempts = 3): Promise<void> {
  for (let i = 0; i < attempts; i++) {
    try {
      await page.goto(url, { timeout: 90000 });
      return;
    } catch (e) {
      const aborted = String(e).includes('ERR_ABORTED');
      if (!aborted || i === attempts - 1) throw e;
      await page.waitForLoadState('domcontentloaded').catch(() => {});
      await page.waitForTimeout(2000);
    }
  }
}

/**
 * Log in and persist the auth state.
 * When storageState (pre-login from globalSetup) exists, reuse it directly and
 * skip the UI login; otherwise run the full UI login flow (real env / fallback path).
 */
export async function login(page: Page, username = 'admin', password = 'admin123'): Promise<void> {
  // With a pre-login storageState the token is already in localStorage: go to the
  // app page first, then probe it, to avoid a SecurityError from touching localStorage on about:blank.
  await gotoWithRetry(page, '/');
  await page.waitForLoadState('domcontentloaded');
  const hasToken = await page.evaluate(() => Boolean(window.localStorage.getItem('token')));
  if (hasToken && !page.url().includes('/user/login')) {
    // Already authenticated. Wait until the scope resolves (env selector visible
    // means the games validation passed), otherwise the Console page keeps loading with an unset scope.
    await page
      .getByTestId('env-selector')
      .waitFor({ state: 'visible', timeout: 60000 })
      .catch(() => {});
    return;
  }

  await gotoWithRetry(page, '/user/login');
  await page.waitForLoadState('domcontentloaded');

  // The MFSU cold-start first hop can sit on the Bundling overlay for a long time.
  // Wait for it to disappear before looking for the login form, so the first real-dashboard case does not falsely report a login failure within 60s.
  await page.locator('text=Bundling...').waitFor({ state: 'hidden', timeout: 120000 });

  // The umi dev overlay iframe occasionally intercepts clicks: remove all overlay iframes
  await page.evaluate(() => {
    document.querySelectorAll('iframe').forEach((el) => {
      const style = window.getComputedStyle(el);
      if (style.position === 'fixed' || el.getAttribute('id')?.includes('overlay')) {
        el.remove();
      }
    });
  });

  // Wait for the login form (client-side rendering, replaces a fixed sleep)
  const usernameInput = page
    .locator('input[id="username"], input[placeholder*="admin"], input[placeholder*="用户名"]')
    .first();
  await usernameInput.waitFor({ state: 'visible', timeout: 60000 });

  await usernameInput.fill(username);
  await page.locator('input[type="password"]').fill(password);

  // Click the login button
  // Under antd zh locale two-character buttons get an automatic inter-character space (space-padded login label); the hasText regex tolerates the space (precedent: locale-switch.spec)
  const loginBtn = page
    .locator('button[type="submit"], button:has-text("Login")')
    .or(page.locator('button', { hasText: /登\s*录/ }))
    .first();
  await loginBtn.click();

  // Wait for login success
  await page.waitForURL(
    (url) => /\/(console|dashboard)/.test(url.pathname) || url.pathname === '/',
    { timeout: 60000 },
  );
  await page.waitForLoadState('domcontentloaded');
}

/**
 * Navigate to the Console page
 */
export async function navigateToConsole(
  page: Page,
  categoryKey: string,
  pageKey: string,
): Promise<void> {
  await page.goto(`/console/${categoryKey}/${pageKey}`);
  await page.waitForLoadState('domcontentloaded');
}

/**
 * Navigate to the system functions page
 */
export async function navigateToSystem(page: Page, path: string): Promise<void> {
  await page.goto(`/functions/${path}`);
  await page.waitForLoadState('domcontentloaded');
}

/**
 * Wait until the page finishes loading
 */
export async function waitForPageReady(page: Page): Promise<void> {
  // Wait for the ProLayout body to render (sidebar or main content), replaces networkidle + a fixed sleep
  await page
    .locator('aside, main, .ant-pro-layout-content, .ant-layout')
    .first()
    .waitFor({ state: 'visible', timeout: 30000 });
}

/**
 * Wait for an API response
 */
export async function waitForApi(page: Page, urlPattern: string | RegExp): Promise<void> {
  await page.waitForResponse(urlPattern);
}

/**
 * Take a screenshot and save it
 */
export async function takeScreenshot(page: Page, name: string): Promise<void> {
  await page.screenshot({ path: `test-results/${name}.png`, fullPage: true });
}

/**
 * Wait for a Toast/Message notification
 */
export async function waitForMessage(page: Page, text: string, timeout = 10000): Promise<void> {
  await page.locator(`.ant-message:has-text("${text}")`).waitFor({ state: 'visible', timeout });
}

/**
 * Wait for a Modal to appear
 */
export async function waitForModal(page: Page, timeout = 10000): Promise<void> {
  await page.locator('.ant-modal').waitFor({ state: 'visible', timeout });
}

/**
 * Wait for a Drawer to appear
 */
export async function waitForDrawer(page: Page, timeout = 10000): Promise<void> {
  await page.locator('.ant-drawer').waitFor({ state: 'visible', timeout });
}

/**
 * Close the Drawer
 */
export async function closeDrawer(page: Page): Promise<void> {
  await page.locator('.ant-drawer-close').click();
  await page.locator('.ant-drawer').waitFor({ state: 'hidden', timeout: 5000 });
}

/**
 * Confirm a Popconfirm
 */
export async function confirmPopconfirm(page: Page): Promise<void> {
  await page.locator('.ant-popconfirm .ant-btn-primary').click();
}

/**
 * Wait until the table finishes loading
 */
export async function waitForTable(page: Page, timeout = 45000): Promise<void> {
  // The .ant-pro-table root container may hold collapsed/hidden instances
  // (first() hitting one of them breaks immediately). Wait for the real table body.
  await page.locator('.ant-table-tbody').first().waitFor({ state: 'visible', timeout });
}

/**
 * Select an environment
 */
export async function selectEnv(page: Page, env: string): Promise<void> {
  const envSelector = page.getByTestId('env-selector');
  // Switching the scope triggers a full page reload (the Console page subscribes to scope changes);
  // after the reload the env-selector must re-appear (games re-validation).
  await expect(envSelector).toBeVisible();
  await envSelector.click();

  const envOption = page.locator('.ant-select-item-option').filter({ hasText: env }).first();
  await expect(envOption).toBeVisible();
  await envOption.click();
  // The page fully reloads after selection; poll the scope store (localStorage) to
  // confirm the env persisted and the env-selector is visible again. Do not read the
  // ant-select inner text (the value lives in the input; innerText is empty in some render states).
  await expect
    .poll(async () => page.evaluate(() => window.localStorage.getItem('env') || ''), {
      timeout: 60000,
    })
    .toMatch(new RegExp(`^${env}$`, 'i'));
  await page.getByTestId('env-selector').waitFor({ state: 'visible', timeout: 60000 });
}

/**
 * Assert the table has data rows
 */
export async function expectTableHasRows(page: Page, minRows = 1): Promise<void> {
  const rows = await page.locator('tbody tr, .ant-table-row').count();
  expect(rows).toBeGreaterThanOrEqual(minRows);
}

/**
 * Assert the page has a visible table
 */
export async function expectTableVisible(page: Page): Promise<void> {
  await expect(page.locator('.ant-table-tbody').first()).toBeVisible();
}

/**
 * Assert the page has a form
 */
export async function expectFormVisible(page: Page): Promise<void> {
  await expect(page.locator('.ant-form, form').first()).toBeVisible({
    timeout: 45000,
  });
}

/**
 * Assert a Toast/Message notification appears
 */
export async function expectMessageVisible(
  page: Page,
  text: string,
  timeout = 10000,
): Promise<void> {
  await expect(page.locator(`.ant-message:has-text("${text}")`).first()).toBeVisible({ timeout });
}

/**
 * Assert a Modal appears
 */
export async function expectModalVisible(page: Page, timeout = 10000): Promise<void> {
  await expect(page.locator('.ant-modal').first()).toBeVisible({ timeout });
}

/**
 * Assert a Drawer appears
 */
export async function expectDrawerVisible(page: Page, timeout = 10000): Promise<void> {
  await expect(page.locator('.ant-drawer').first()).toBeVisible({ timeout });
}

/**
 * Assert there is no error page
 */
export async function expectNoErrorPage(page: Page): Promise<void> {
  await expect(page.locator('.ant-result-error, text=加载失败')).toHaveCount(0);
}
