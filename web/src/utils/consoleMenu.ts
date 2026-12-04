import type { MenuDataItem } from '@ant-design/pro-components';
import type { ConsoleMenuItem, ConsoleMenuSpec, LocalizedText } from '@/types/dashboard';
import { localizedText } from '@/utils/localizedText';
import { resolveMenuIcon } from '@/utils/menuIcon';

export const CONSOLE_MENU_REFRESH_EVENT = 'console-menu:refresh';

export type RuntimeMenuItem = MenuDataItem & {
  children?: RuntimeMenuItem[];
};

export function requestConsoleMenuRefresh(): void {
  if (typeof window === 'undefined') return;
  window.dispatchEvent(new Event(CONSOLE_MENU_REFRESH_EVENT));
}

export function resolveLocalizedText(
  text: LocalizedText | undefined,
  locale: string,
  fallback: string,
): string {
  if (!text) return fallback;
  const normalizedLocale = locale.replace('_', '-');
  const exact = text[normalizedLocale] || text[normalizedLocale.toLowerCase()];
  if (exact) return exact;
  return localizedText(text, locale, fallback);
}

export function buildConsolePagePath(categoryKey: string, pageKey: string): string {
  return `/console/${encodeURIComponent(categoryKey)}/${encodeURIComponent(pageKey)}`;
}

/**
 * Recursively finds the canonical path of pageKey in the ConsoleMenuSpec tree.
 * The URL's categoryKey segment is the mount-menu key (menu_items driven): whichever menu a page
 * is mounted under, the canonical path is /console/{menuKey}/{pageKey}. Returns the empty string when
 * the tree has no match (a direct URL with no menu) -- the page still renders by pageKey, with no redirect.
 */
export function resolveConsolePageCanonicalPath(
  menu: ConsoleMenuSpec | null | undefined,
  pageKey: string,
): string {
  if (!pageKey) return '';
  const visit = (items: ConsoleMenuItem[]): string => {
    for (const item of items) {
      for (const child of item.children || []) {
        if (child.key === pageKey) {
          return child.path || buildConsolePagePath(item.key, pageKey);
        }
      }
      const nested = visit((item.children || []) as ConsoleMenuItem[]);
      if (nested) return nested;
    }
    return '';
  };
  return visit(((menu?.items || []) as unknown as ConsoleMenuItem[]) || []);
}

/**
 * Deep-searches the menu tree by key and returns the item's localized title; falls back on a miss.
 * Used by the publish-page breadcrumb: the URL segment is the mount-menu key, and the category title follows the
 * LocalizedText delivered by menu management (humanize is only the fallback while the menu tree is not ready /
 * the key is unmounted, keeping the breadcrumb from exposing the raw key directly).
 */
export function resolveMenuItemTitle(
  menu: ConsoleMenuSpec | null | undefined,
  key: string,
  locale: string,
  fallback: string,
): string {
  if (!key) return fallback;
  const visit = (items: ConsoleMenuItem[]): string => {
    for (const item of items) {
      if (item.key === key) return resolveLocalizedText(item.title, locale, fallback);
      const nested = visit((item.children || []) as ConsoleMenuItem[]);
      if (nested) return nested;
    }
    return '';
  };
  return visit(((menu?.items || []) as unknown as ConsoleMenuItem[]) || []) || fallback;
}

/** ConsoleMenuSpec child nodes -> sidebar menu items.
 * A child may be a mounted page (leaf) or a submenu (nested at an arbitrary menu-tree depth) --
 * once menu_items drives the tree its depth is unbounded, so expansion is recursive. */
const toConsoleChild = (node: ConsoleMenuItem, locale: string): RuntimeMenuItem => ({
  key: node.path,
  path: node.path,
  name: resolveLocalizedText(node.title, locale, node.key),
  locale: false,
  icon: resolveMenuIcon(node.icon),
  ...(node.children?.length
    ? { children: node.children.map((child) => toConsoleChild(child, locale)) }
    : {}),
});

/**
 * The runtime console's dynamic menu comes only from ConsoleMenuSpec.
 * It merges into the static console root menu only; no locale keys or legacy workspace sources are introduced.
 */
export function buildMenuFromConsoleSpec(
  defaultMenuData: RuntimeMenuItem[],
  consoleMenu: ConsoleMenuSpec,
  locale: string,
): MenuDataItem[] {
  return defaultMenuData.map((item): RuntimeMenuItem => {
    if (item.path === '/console' || item.key === '/console') {
      const homeChild = (item.children || []).find((child) => child.path === '/console/home');
      const dynamicChildren: RuntimeMenuItem[] = (consoleMenu?.items || []).map((category) => ({
        key: category.path,
        path: category.path,
        name: resolveLocalizedText(category.title, locale, category.key),
        locale: false,
        // Category items never carried an icon before -- the backend now fills in the group's first non-empty icon, and child items pass through their own icon.
        icon: resolveMenuIcon(category.icon),
        children: (category.children || []).map((child) => toConsoleChild(child, locale)),
      }));

      return {
        ...item,
        children: [...(homeChild ? [homeChild] : []), ...dynamicChildren],
      };
    }

    if (item.children && item.children.length > 0) {
      return {
        ...item,
        children: buildMenuFromConsoleSpec(item.children, consoleMenu, locale) as RuntimeMenuItem[],
      };
    }

    return item;
  });
}
