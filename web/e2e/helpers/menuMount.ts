/**
 * The menu-mounting helper.
 *
 * The run-console navigation is driven solely by the menu
 * system (menu_items): a published page must be explicitly
 * mounted into a menu (PUT /pages/:pageKey/menu) to appear
 * in the /console navigation -- publishing itself no longer
 * adds menu entries automatically. The specs' "menu visible
 * after publish" assertions call this helper up front.
 */

import { expect } from '@playwright/test';
import type { APIRequestContext } from '@playwright/test';
import { readRealFixtureState } from './realFixture';

type MenuItemDTO = { id: number; menuKey: string; children?: MenuItemDTO[] };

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

/**
 * Makes sure the menuKey menu exists (created when missing,
 * with labelZh as the labels) and pageKey is mounted under
 * it, returning the menu id. Idempotent: an existing menu is
 * reused; the mount is set explicitly every time (repeated
 * PUTs of the same value are harmless, and changing the
 * mount takes effect immediately without re-sending the
 * page).
 */
export async function ensurePageMountedToMenu(
  request: APIRequestContext,
  headers: Record<string, string>,
  menuKey: string,
  pageKey: string,
  labelZh: string,
): Promise<number> {
  const { serverBaseURL } = readRealFixtureState();

  const listResponse = await request.get(`${serverBaseURL}/api/v1/menus`, { headers });
  expect(listResponse.status()).toBe(200);
  const body = (await listResponse.json()) as { items?: MenuItemDTO[] };
  let menu = flattenMenus(body.items ?? []).find((item) => item.menuKey === menuKey);

  if (!menu) {
    const createResponse = await request.post(`${serverBaseURL}/api/v1/menus`, {
      headers,
      data: {
        menuKey,
        parentId: 0,
        labels: { 'zh-CN': labelZh },
        permission: '',
        isVisible: true,
      },
    });
    // 409: leftover from a previous interrupted run -- look it up and reuse
    expect([200, 201, 409]).toContain(createResponse.status());
    if (createResponse.status() !== 409) {
      menu = (await createResponse.json()) as MenuItemDTO;
    } else {
      menu = flattenMenus(
        (
          (await (await request.get(`${serverBaseURL}/api/v1/menus`, { headers })).json()) as {
            items?: MenuItemDTO[];
          }
        ).items ?? [],
      ).find((item) => item.menuKey === menuKey);
      expect(menu).toBeDefined();
      menu = menu as MenuItemDTO;
    }
  }

  const mountResponse = await request.put(
    `${serverBaseURL}/api/v1/pages/${encodeURIComponent(pageKey)}/menu`,
    { headers, data: { menuId: menu.id } },
  );
  expect(mountResponse.status()).toBe(200);

  return menu.id;
}
