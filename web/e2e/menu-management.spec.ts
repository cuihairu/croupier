/** T-M9 end-to-end verification of the menu system (real-dashboard)
 * Acceptance path (todo.md T-M9):
 * - the full menu CRUD flow (management-page UI: create / add a child menu / edit / delete)
 * - mounting a page onto a menu: a published page is explicitly attached to a menu (PUT /pages/:pageKey/menu), after which it is visible in the console navigation and the login sidebar (menu_items driven; publishing does not automatically enter the menu)
 * - permission filtering and inheritance: a menu carrying a permission is hidden from a user lacking it, and the restriction cascades down the subtree
 * Prerequisites (beforeAll, API): a low-privilege role/user (console:read only - keeps the /console sidebar visible, but without the secret menu's custom permission) + the game authorization, the idempotent publication of operation:mail.send, the mail menu + page attachment, and the secret parent/child menus (the parent carries a custom permission, the child carries none - verifying cascading inheritance). */

import { test, expect } from '@playwright/test';
import type { APIRequestContext, Page } from '@playwright/test';
import { readRealFixtureState } from './helpers/realFixture';
import { ensurePageMountedToMenu } from './helpers/menuMount';
import { login, waitForPageReady } from './helpers';

type MenuItemDTO = {
  id: number;
  menuKey: string;
  children?: MenuItemDTO[];
};

type MenuListDTO = { items?: MenuItemDTO[] };

type RolesResponse = { items?: Array<{ id: number; name: string }> };
type AdminsResponse = { items?: Array<{ id: number; username: string }> };

const VIEWER_USERNAME = 'e2e_menu_viewer';
const VIEWER_PASSWORD = 'Croupier#E2E1';
const VIEWER_ROLE = 'e2e-menu-viewer';
const SECRET_PERMISSION = 'e2e:menu:secret';
// The attachment verification uses mail.send (shipped with the fixture's default SDK function set, so the proposal must already exist;
// operation.spec's @sdk-operation-menu has verified its category key=mail)
const MOUNT_MENU_KEY = 'mail';
const MOUNT_MENU_TITLE = 'E2E邮件管理';
const SECRET_MENU_KEY = 'e2e-menu-secret';
const SECRET_MENU_TITLE = 'E2E机密菜单';
const SECRET_CHILD_KEY = 'e2e-menu-secret-child';
const SECRET_CHILD_TITLE = 'E2E机密子菜单';
const MAIL_PROPOSAL_KEY = 'operation:mail.send';
const MAIL_PAGE_KEY = 'operation--mail.send';
const MAIL_PAGE_PATH = `/console/${MOUNT_MENU_KEY}/${MAIL_PAGE_KEY}`;

type ApiContext = { baseURL: string; headers: Record<string, string> };

async function adminAuth(request: APIRequestContext): Promise<ApiContext> {
  const state = readRealFixtureState();
  const response = await request.post(`${state.serverBaseURL}/api/v1/auth/login`, {
    data: { username: 'admin', password: 'admin123' },
  });
  expect(response.status()).toBe(200);
  const session = (await response.json()) as { token?: string };
  expect(session.token).toMatch(/^eyJ/);
  return {
    baseURL: state.serverBaseURL,
    headers: {
      Authorization: `Bearer ${session.token}`,
      'X-Game-ID': state.gameId,
      'X-Env': state.env,
    },
  };
}

async function listMenus(request: APIRequestContext, api: ApiContext): Promise<MenuItemDTO[]> {
  const response = await request.get(`${api.baseURL}/api/v1/menus`, { headers: api.headers });
  expect(response.status()).toBe(200);
  const body = (await response.json()) as MenuListDTO;
  return body.items ?? [];
}

function flattenMenus(items: MenuItemDTO[]): MenuItemDTO[] {
  const out: MenuItemDTO[] = [];
  const walk = (nodes: MenuItemDTO[]) => {
    for (const node of nodes) {
      out.push(node);
      walk(node.children ?? []);
    }
  };
  walk(items);
  return out;
}

async function createMenu(
  request: APIRequestContext,
  api: ApiContext,
  payload: {
    menuKey: string;
    parentId?: number;
    labels: Record<string, string>;
    permission?: string;
  },
): Promise<MenuItemDTO> {
  const response = await request.post(`${api.baseURL}/api/v1/menus`, {
    headers: api.headers,
    data: {
      menuKey: payload.menuKey,
      parentId: payload.parentId ?? 0,
      labels: payload.labels,
      permission: payload.permission ?? '',
      isVisible: true,
    },
  });
  // Reuse one when it already exists (a leftover from an interrupted run): beforeAll's cleanup usually deletes it, so this is defensive
  expect([200, 201, 409]).toContain(response.status());
  if (response.status() !== 409) {
    return (await response.json()) as MenuItemDTO;
  }
  const found = flattenMenus(await listMenus(request, api)).find(
    (item) => item.menuKey === payload.menuKey,
  );
  expect(found).toBeDefined();
  return found as MenuItemDTO;
}

/** Delete every menu this spec created (a top-level delete cascades the subtree). */
async function cleanupMenus(request: APIRequestContext, api: ApiContext): Promise<void> {
  for (const top of await listMenus(request, api)) {
    if (top.menuKey.startsWith('e2e-menu-') || top.menuKey === MOUNT_MENU_KEY) {
      await request.delete(`${api.baseURL}/api/v1/menus/${top.id}`, { headers: api.headers });
    }
  }
}

async function cleanupViewer(request: APIRequestContext, api: ApiContext): Promise<void> {
  // Delete the user before the role: deleting a role still referenced by a user is refused
  const adminsResponse = await request.get(`${api.baseURL}/api/v1/admin`, { headers: api.headers });
  if (adminsResponse.status() === 200) {
    const admins = (await adminsResponse.json()) as AdminsResponse;
    for (const admin of admins.items ?? []) {
      if (admin.username === VIEWER_USERNAME) {
        await request.delete(`${api.baseURL}/api/v1/admin/${admin.id}`, { headers: api.headers });
      }
    }
  }
  const rolesResponse = await request.get(`${api.baseURL}/api/v1/roles`, { headers: api.headers });
  if (rolesResponse.status() === 200) {
    const roles = (await rolesResponse.json()) as RolesResponse;
    for (const role of roles.items ?? []) {
      if (role.name === VIEWER_ROLE) {
        await request.delete(`${api.baseURL}/api/v1/roles/${role.id}`, { headers: api.headers });
      }
    }
  }
}

/** Idempotently publish the mail.send operation page (the same pattern as operation.spec). */
async function ensureMailPagePublished(request: APIRequestContext, api: ApiContext): Promise<void> {
  const pageURL = `${api.baseURL}/api/v1/console/pages/${MAIL_PAGE_KEY}`;
  const current = await request.get(pageURL, { headers: api.headers });
  if (current.status() === 200) return;
  expect(current.status()).toBe(404);

  const publish = await request.post(
    `${api.baseURL}/api/v1/proposals/${encodeURIComponent(MAIL_PROPOSAL_KEY)}/accept-and-publish`,
    { headers: api.headers },
  );
  expect(publish.status()).toBe(200);

  const published = await request.get(pageURL, { headers: api.headers });
  expect(published.status()).toBe(200);
}

/** Expand the sidebar "operations console" subtree and confirm the attached menu is visible. */
async function expandConsoleSubtree(page: Page): Promise<void> {
  // Two pitfalls:
  // 1. When the route matches /console/*, antd expands "operations console" by default, so an unconditional click would
  // collapse it (after the inline-menu collapse animation the subtree is display:none) - guard with aria-expanded and click
  // only when it is collapsed;
  // 2. The inner element of a ProLayout submenu title (.ant-pro-base-menu-inline-item-title)
  // intercepts the outer div's pointer events, so clicking the title div directly often reports "intercepts" -
  // click the text body instead, consistently.
  const consoleTitle = page.locator('.ant-menu-submenu-title', { hasText: '运行控制台' }).first();
  if ((await consoleTitle.getAttribute('aria-expanded')) !== 'true') {
    await consoleTitle.getByText('运行控制台').click();
  }
  await expect(
    page.locator('.ant-menu-submenu-title', { hasText: MOUNT_MENU_TITLE }).first(),
  ).toBeVisible();
}

test.describe('菜单系统端到端', () => {
  let api: ApiContext;

  test.beforeAll(async ({ request }) => {
    api = await adminAuth(request);

    // Idempotently clean up a leftover run (an interrupted run / a rerun), then rebuild all the prerequisite data
    await cleanupMenus(request, api);
    await cleanupViewer(request, api);

    // The low-privilege role + user + the game authorization of the fixture scope.
    // console:read makes the /console sidebar visible to that user (access.canConsoleRead),
    // but does not include SECRET_PERMISSION, so the secret menu's filtering semantics are unaffected.
    const roleResponse = await request.post(`${api.baseURL}/api/v1/roles`, {
      headers: api.headers,
      data: {
        name: VIEWER_ROLE,
        description: 'T-M9 e2e viewer',
        permissions: ['console:read'],
      },
    });
    expect(roleResponse.status()).toBe(200);

    const viewerResponse = await request.post(`${api.baseURL}/api/v1/admin`, {
      headers: api.headers,
      data: {
        username: VIEWER_USERNAME,
        password: VIEWER_PASSWORD,
        nickname: 'T-M9 Viewer',
        email: 'e2e-menu-viewer@example.com',
        phone: '',
        roles: [VIEWER_ROLE],
      },
    });
    expect(viewerResponse.status()).toBe(200);
    const viewer = (await viewerResponse.json()) as { id?: number | string };
    expect(viewer.id).toBeDefined();
    const state = readRealFixtureState();
    const gamesResponse = await request.put(`${api.baseURL}/api/v1/admin/${viewer.id}/games`, {
      headers: api.headers,
      data: {
        games: [{ gameId: state.gameId, gameName: state.gameId, envs: [state.env] }],
      },
    });
    expect(gamesResponse.status()).toBe(200);

    // Publish the page + the mail menu + the explicit attachment (menu_items drives navigation)
    await ensureMailPagePublished(request, api);
    await createMenu(request, api, {
      menuKey: MOUNT_MENU_KEY,
      labels: { 'zh-CN': MOUNT_MENU_TITLE },
    });
    await ensurePageMountedToMenu(
      request,
      api.headers,
      MOUNT_MENU_KEY,
      MAIL_PAGE_KEY,
      MOUNT_MENU_TITLE,
    );
    const secret = await createMenu(request, api, {
      menuKey: SECRET_MENU_KEY,
      labels: { 'zh-CN': SECRET_MENU_TITLE },
      permission: SECRET_PERMISSION,
    });
    await createMenu(request, api, {
      menuKey: SECRET_CHILD_KEY,
      parentId: secret.id,
      labels: { 'zh-CN': SECRET_CHILD_TITLE },
    });
  });

  test.afterAll(async ({ request }) => {
    if (!api) return;
    await cleanupMenus(request, api);
    await cleanupViewer(request, api);
  });

  test('@menu- 菜单管理页 CRUD 完整流程', async ({ page }) => {
    await login(page);
    await page.goto('/functions/menus');
    await waitForPageReady(page);

    // Create a top-level menu (locate menuKey by the field id: its placeholder "e.g. resource (...)"
    // shares its prefix with the permission field's "e.g. resource:read (...)", which would trip strict mode)
    await page.getByRole('button', { name: '新建菜单' }).click();
    const dialog = page.getByRole('dialog');
    await expect(dialog).toBeVisible();
    await dialog.locator('#menuKey').fill('e2e-menu-crud');
    await dialog.locator('input[placeholder="请输入菜单名称"]').fill('E2E菜单');
    // the ModalForm's default submit button is the space-padded CJK confirm label (same locator as the unit test __tests__/index.test.tsx:126)
    await dialog.getByRole('button', { name: /确\s*定/ }).click();
    await expect(dialog).toBeHidden();
    await expect(page.getByText('E2E菜单', { exact: true })).toBeVisible();
    await expect(page.getByText('e2e-menu-crud')).toBeVisible();

    // Add a child menu (the tree is fully expanded in controlled mode, so the child is directly visible).
    // Match a tree node exactly by its menuKey Tag: 'e2e-menu-crud' is a
    // prefix of 'e2e-menu-crud-child', so a fuzzy hasText match would hit both nodes and trigger a strict-mode violation.
    const nodeByKey = (key: string) =>
      page
        .locator('.ant-tree-node-content-wrapper')
        .filter({ has: page.locator('.ant-tag', { hasText: new RegExp(`^${key}$`) }) });
    await nodeByKey('e2e-menu-crud').getByRole('button', { name: '加子菜单' }).click();
    const childDialog = page.getByRole('dialog');
    await expect(childDialog).toBeVisible();
    await childDialog.locator('#menuKey').fill('e2e-menu-crud-child');
    await childDialog.locator('input[placeholder="请输入菜单名称"]').fill('E2E子菜单');
    await childDialog.getByRole('button', { name: /确\s*定/ }).click();
    await expect(childDialog).toBeHidden();
    await expect(page.getByText('E2E子菜单', { exact: true })).toBeVisible();
    await expect(page.getByText('e2e-menu-crud-child')).toBeVisible();

    // Edit: rename it
    await nodeByKey('e2e-menu-crud-child')
      .getByRole('button', { name: /编\s*辑/ })
      .click();
    const editDialog = page.getByRole('dialog');
    await expect(editDialog).toBeVisible();
    await editDialog.locator('input[placeholder="请输入菜单名称"]').fill('E2E子菜单改');
    await editDialog.getByRole('button', { name: /确\s*定/ }).click();
    await expect(editDialog).toBeHidden();
    await expect(page.getByText('E2E子菜单改', { exact: true })).toBeVisible();

    // Delete the child menu (Popconfirm renders inside an ant-popover container; antd5 has no ant-popconfirm
    // class; scope the query to it so it does not mis-click another "confirm" button on the page)
    await nodeByKey('e2e-menu-crud-child')
      .getByRole('button', { name: /删\s*除/ })
      .click();
    await page.locator('.ant-popover .ant-btn-primary').click();
    await expect(page.getByText('e2e-menu-crud-child')).toHaveCount(0);

    // Delete the top-level menu
    await nodeByKey('e2e-menu-crud')
      .getByRole('button', { name: /删\s*除/ })
      .click();
    await page.locator('.ant-popover .ant-btn-primary').click();
    await expect(page.getByText('e2e-menu-crud')).toHaveCount(0);
  });

  test('@menu- 页面挂载菜单后控制台导航与侧边栏可见', async ({ page, request }) => {
    await login(page);

    // API pre-check: the ConsoleMenuSpec is assembled by the menu tree + the attached pages (the mail menu group)
    const menuResponse = await request.get('/api/v1/console/menu', { headers: api.headers });
    expect(menuResponse.status()).toBe(200);
    const consoleMenu = (await menuResponse.json()) as {
      items?: Array<{ key: string; children?: Array<{ key: string; path: string }> }>;
    };
    const mailCategory = (consoleMenu.items || []).find(
      (category) => category.key === MOUNT_MENU_KEY,
    );
    expect(mailCategory).toBeDefined();
    expect((mailCategory?.children || []).some((item) => item.key === MAIL_PAGE_KEY)).toBe(true);

    // UI: the post-login sidebar is rendered by the ConsoleMenuSpec (menu_items driven), with the mail menu visible
    await page.goto('/console/home');
    await waitForPageReady(page);
    await expandConsoleSubtree(page);

    // Expand the menu: the explicitly attached published page (the beforeAll PUT /pages/:pageKey/menu) is the child item.
    // Same as expandConsoleSubtree: click the text body, avoiding the ProLayout inner interception.
    // An antd inline menu keeps its children in the DOM (hidden) when collapsed, so if the submenu was already expanded,
    // an unconditional click would collapse it - guard with aria-expanded and click only when collapsed.
    const mailTitle = page
      .locator('.ant-menu-submenu-title', { hasText: MOUNT_MENU_TITLE })
      .first();
    if ((await mailTitle.getAttribute('aria-expanded')) !== 'true') {
      await mailTitle.getByText(MOUNT_MENU_TITLE).click();
    }
    await expect(page.locator(`a[href="${MAIL_PAGE_PATH}"]`)).toBeVisible();
  });

  test('@menu- 页面工作台 UI 挂载菜单', async ({ page, request }) => {
    await login(page);
    // Page workbench: the mail page's in-row "attach to menu" button (ApartmentOutlined) ->
    // pick the mail menu in the TreeSelect -> confirm. The "advanced page management" panel is expanded by default (the draft table is directly visible).
    await page.goto('/functions/pages');
    await waitForPageReady(page);
    const mailRow = page.locator('tbody tr', { hasText: MAIL_PAGE_KEY }).first();
    await expect(mailRow).toBeVisible({ timeout: 10000 });
    await mailRow.locator('button .anticon-apartment').first().click();

    const dialog = page.getByRole('dialog');
    await expect(dialog).toBeVisible();
    // TreeSelect: open the dropdown and pick "E2E mail management" (the mail menu created in beforeAll)
    await dialog.locator('.ant-select').click();
    await page
      .locator('.ant-select-tree-node-content-wrapper', { hasText: MOUNT_MENU_TITLE })
      .click();
    // antd inserts a space into a two-CJK-character zh button label (the confirm label)
    await dialog.getByRole('button', { name: /确\s*定/ }).click();
    await expect(page.getByText('挂载已更新，控制台导航即时生效')).toBeVisible();

    // API re-check: the attached item appears in console/menu (menu_items driven)
    const menuResponse = await request.get('/api/v1/console/menu', { headers: api.headers });
    expect(menuResponse.status()).toBe(200);
    const consoleMenu = (await menuResponse.json()) as {
      items?: Array<{ key: string; children?: Array<{ key: string }> }>;
    };
    const mailCategory = (consoleMenu.items || []).find(
      (category) => category.key === MOUNT_MENU_KEY,
    );
    expect((mailCategory?.children || []).some((item) => item.key === MAIL_PAGE_KEY)).toBe(true);

    // UI re-check: the console sidebar shows the attached-page link (the mail menu group must be expanded too)
    await page.goto('/console/home');
    await waitForPageReady(page);
    await expandConsoleSubtree(page);
    const mountGroupTitle = page
      .locator('.ant-menu-submenu-title', { hasText: MOUNT_MENU_TITLE })
      .first();
    if ((await mountGroupTitle.getAttribute('aria-expanded')) !== 'true') {
      await mountGroupTitle.getByText(MOUNT_MENU_TITLE).click();
    }
    await expect(page.locator(`a[href="${MAIL_PAGE_PATH}"]`)).toBeVisible();
    // Do not detach the attachment here: afterAll's menu deletion cascades the detach; an explicit detach would leave the mail group empty,
    // breaking the later "permission filtering" case's expandConsoleSubtree prerequisite assertion
  });

  test('@menu- 菜单权限过滤与继承', async ({ page, request }) => {
    // API positive: admin (admin:all)'s accessible tree contains the secret parent/child (inheritance = the child is visible as long as the parent is)
    const accessibleResponse = await request.get(`${api.baseURL}/api/v1/menus/accessible`, {
      headers: api.headers,
    });
    expect(accessibleResponse.status()).toBe(200);
    const accessible = flattenMenus(((await accessibleResponse.json()) as MenuListDTO).items ?? []);
    expect(accessible.some((item) => item.menuKey === SECRET_MENU_KEY)).toBe(true);
    expect(accessible.some((item) => item.menuKey === SECRET_CHILD_KEY)).toBe(true);

    // UI negative: a low-privilege user sees only the menus without a permission; the secret parent/child are both hidden.
    // First expand "operations console" and confirm the profile menu is visible (proving the subtree has rendered),
    // so that the count=0 assertion against the secret menu actually has verifying power.
    await login(page, VIEWER_USERNAME, VIEWER_PASSWORD);
    await page.goto('/console/home');
    await waitForPageReady(page);
    await expandConsoleSubtree(page);
    await expect(page.getByText(SECRET_MENU_TITLE)).toHaveCount(0);
    await expect(page.getByText(SECRET_CHILD_TITLE)).toHaveCount(0);
  });
});
