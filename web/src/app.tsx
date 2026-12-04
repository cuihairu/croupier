import {
  Footer,
  Question,
  SelectLang,
  AvatarDropdown,
  AvatarName,
  ThemeSync,
  ThemeToggle,
} from '@/components';
import MessagesBell from '@/components/MessagesBell';
import AnnouncementPopup from '@/components/AnnouncementPopup';
import { LinkOutlined } from '@ant-design/icons';
import type { Settings as LayoutSettings } from '@ant-design/pro-components';
import { SettingDrawer } from '@ant-design/pro-components';
import type { RunTimeLayoutConfig } from '@umijs/max';
import { FormattedMessage, getLocale, history, Link } from '@umijs/max';
import GameSelector from '@/components/GameSelector';
import defaultSettings, { layoutTokenFor } from '../config/defaultSettings';
import { errorConfig } from './requestErrorConfig';
import { fetchCurrentUser, getMyPermissions } from '@/services/api';
import React, { useEffect } from 'react';
import { App as AntdApp, Grid, type ThemeConfig } from 'antd';
import { clearAppApi, setAppApi } from './utils/antdApp';
import { getConsoleMenu } from './services/console';
import type { ProfilePermission } from '@/services/api/me';
import { loadAuthedInitialState, type InitialCurrentUser } from './services/initialState';
import type { ServerFeatures } from './services/api/features';
import { fetchSiteConfig, type SiteConfig } from './services/api/sites';
import { getScope, subscribeScope, type Scope } from './stores/scope';
import {
  buildMenuFromConsoleSpec,
  CONSOLE_MENU_REFRESH_EVENT,
  type RuntimeMenuItem,
} from './utils/consoleMenu';
import { resetAccessibleMenus } from './store/modules/menu';
import { AvatarFallback, avatarInitials } from '@/components/UserAvatar';
import { normalizeAvatarSrc } from '@/pages/Profile/shared';
import { getAntdThemeConfig } from '@/utils/antdThemeConfig';
import { initThemeAttr, readThemePreset } from '@/utils/themeMode';

const isDev = process.env.NODE_ENV === 'development';
const loginPath = '/user/login';

/**
 * Register <AntdApp>'s message/notification/modal instances with non-React
 * modules (utils/antdApp). It must be mounted on a layer wrapping **all
 * routes**: the login page is `layout: false` and skips the layout's
 * childrenRender — the registrar previously lived only inside the authed
 * layout, so the login page's "login success/failure/MFA prompt" messages
 * were all silently dropped and antd also reported a "notice in render"
 * warning (docs/BUGS.md BUG-022).
 * Clean up symmetrically on unmount so no dead instance keeps pointing at
 * an unmounted holder.
 */
const AppApiRegistrar: React.FC = () => {
  const inst = AntdApp.useApp();
  useEffect(() => {
    setAppApi(inst);
    return () => clearAppApi(inst);
  }, [inst]);
  return null;
};

/**
 * umi runtime innerProvider: wraps the whole application (including the
 * layout:false login page).
 *
 * Mount-layer choice (OPEN-ISSUES #41): it must be innerProvider, not
 * rootContainer. umi's render chain, outside in, is rootContainer
 * (plugin-antd's theme ConfigProvider, this file's wrapper) -> i18nProvider
 * (plugin-locale's _LocaleContainer, where antd locale=zh_CN is injected)
 * -> innerProvider -> routes. AntdApp's modal/message holder renders in the
 * React layer AntdApp sits in: mounted on rootContainer, the holder lands
 * outside _LocaleContainer, so confirm dialog buttons never see zh_CN and
 * antd falls back to default English (the cancel key renders as "Cancel",
 * and page-studio e2e's cancel-key locator therefore timed out after 20s,
 * introduced by f56bfa8); innerProvider sits just inside _LocaleContainer,
 * and locale switches update reactively with it.
 */
// <ThemeSync />: the theme switch applicator (antd algorithm/token follows
// data-theme, see the component header comment). It must live in
// innerProvider (inside ConfigProvider, outside routes) and be placed after
// {container} — the regex contract in web/tests/appAntdRoot.test.ts cuts the
// function body at "the first }", so an earlier JSX comment/component brace
// would truncate {container}.
export const innerProvider = (container: React.ReactNode) => (
  <AntdApp>
    <AppApiRegistrar />
    {container}
    <ThemeSync />
  </AntdApp>
);

type PermissionResponse = {
  permissions?: ProfilePermission[];
  permissionIDs?: string[];
};

type InitialState = {
  settings?: Partial<LayoutSettings>;
  currentUser?: InitialCurrentUser;
  loading?: boolean;
  fetchUserInfo?: () => Promise<InitialCurrentUser | undefined>;
  scope?: Scope;
  consoleMenuRevision?: number;
  features?: ServerFeatures;
  siteConfig?: SiteConfig;
};

function normalizePermissionIDs(perms: PermissionResponse | undefined): string[] {
  const ids = perms?.permissionIDs || [];
  return Array.isArray(ids) ? ids : [];
}

/**
 * @see  https://umijs.org/zh-CN/plugins/plugin-initial-state
 * */
export async function getInitialState(): Promise<InitialState> {
  // Keep <html lang> in sync with the effective locale (axe html-has-lang):
  // locale switches go through a full umi_locale page reload, so resetting it
  // here during bootstrap covers every switch path.
  if (typeof getLocale === 'function') {
    document.documentElement.lang = getLocale();
  }
  const fetchUserInfo = async () => {
    try {
      const token = localStorage.getItem('token');
      if (!token) return undefined;
      const currentUser = await fetchCurrentUser();
      const roleNames = (currentUser.roles || []).map((role) =>
        typeof role === 'string' ? role.toLowerCase() : role,
      );
      let permissionIDs: string[] = [];
      try {
        const perms = (await getMyPermissions()) as PermissionResponse;
        permissionIDs = normalizePermissionIDs(perms);
      } catch {
        permissionIDs = [];
      }
      const accessTokens = Array.from(new Set([...(permissionIDs || []), ...(roleNames || [])]))
        .map((t) =>
          String(t || '')
            .trim()
            .toLowerCase(),
        )
        .filter(Boolean);
      return {
        name: currentUser.username,
        userid: currentUser.username,
        access: accessTokens.join(','),
        roles: roleNames,
        // Previously omitted: the top-bar avatar always fell back to the
        // placeholder icon (docs/BUGS.md BUG-012).
        avatar: normalizeAvatarSrc(currentUser.avatar),
        nickname: currentUser.nickname || currentUser.username,
      };
    } catch (error: unknown) {
      const status = (error as { response?: { status?: number } })?.response?.status;
      if (status === 401 || status === 400) {
        localStorage.removeItem('token');
      }
      // Identity is gone: invalidate the accessible-menu cache too, so the
      // next login never reuses the previous identity's menus
      resetAccessibleMenus();
      history.push(loginPath);
      return undefined;
    }
  };

  const { location } = history;
  if (location.pathname !== loginPath) {
    const authedState = await loadAuthedInitialState(fetchUserInfo);
    // Site config (public endpoint, fail-open to build-time defaults)
    let siteConfig: SiteConfig | undefined;
    try {
      siteConfig = await fetchSiteConfig();
    } catch {
      siteConfig = undefined;
    }

    // Shell tokens follow the boot-time theme: defaultSettings is statically
    // light, so dark-preference users must get dark sider/header tokens in
    // the first frame (layoutTokenFor, see defaultSettings)
    const bootTheme = initThemeAttr();
    return {
      fetchUserInfo,
      ...authedState,
      scope: getScope(),
      settings: {
        ...(defaultSettings as Partial<LayoutSettings>),
        ...layoutTokenFor(readThemePreset(), bootTheme),
        ...(siteConfig?.siteName ? { title: siteConfig.siteName } : {}),
      },
      siteConfig,
    };
  }
  return {
    fetchUserInfo,
    scope: getScope(),
    settings: defaultSettings as Partial<LayoutSettings>,
  };
}

// ProLayout supported api https://procomponents.ant.design/components/layout
export const layout: RunTimeLayoutConfig = ({ initialState, setInitialState }) => {
  const isAuthed = !!initialState?.currentUser;

  const HeaderActions: React.FC = () => {
    const screens = Grid.useBreakpoint();
    const isMobile = !screens.md;
    if (!isAuthed) {
      return (
        <>
          <Question key="doc" />
          <SelectLang key="SelectLang" />
        </>
      );
    }
    if (isMobile) {
      return (
        <>
          <GameSelector key="scope-mobile" variant="mobile" />
          <MessagesBell key="msgs-mobile" />
          <ThemeToggle key="theme-mobile" />
        </>
      );
    }
    return (
      <>
        <GameSelector key="scope" variant="header" />
        <MessagesBell key="msgs" />
        <Question key="doc" />
        <SelectLang key="SelectLang" />
        <ThemeToggle key="theme" />
      </>
    );
  };

  const ScopeMenuRefresher: React.FC = () => {
    useEffect(
      () =>
        subscribeScope((scope) => {
          setInitialState((previous) => ({
            ...previous,
            scope,
          }));
        }),
      [],
    );
    useEffect(() => {
      const refreshMenu = () => {
        setInitialState((previous) => ({
          ...previous,
          consoleMenuRevision: (previous?.consoleMenuRevision || 0) + 1,
        }));
      };
      window.addEventListener(CONSOLE_MENU_REFRESH_EVENT, refreshMenu);
      return () => window.removeEventListener(CONSOLE_MENU_REFRESH_EVENT, refreshMenu);
    }, []);
    return null;
  };

  return {
    // Site config overrides (logo/title); fall back to build-time defaults
    // when not configured
    ...(initialState?.siteConfig?.logoUrl ? { logo: initialState.siteConfig.logoUrl } : {}),
    actionsRender: () => [<HeaderActions key="header-actions" />],
    splitMenus: false,
    suppressSiderWhenMenuEmpty: true,
    menu: {
      locale: true,
      params: {
        authed: isAuthed,
        gameId: initialState?.scope?.gameId || '',
        env: initialState?.scope?.env || '',
        consoleMenuRevision: initialState?.consoleMenuRevision || 0,
        // Re-request on locale switch and resolve dynamic menu labels with
        // the new locale.
        locale: typeof getLocale === 'function' ? getLocale() : '',
      },
      request: async (params, defaultMenuData) => {
        if (!params.authed) return defaultMenuData;

        // Load menu from Console API
        try {
          const locale = getLocale();
          const consoleMenu = await getConsoleMenu(locale);
          // The /console subtree is driven solely by ConsoleMenuSpec: the
          // backend already assembles it from menu_items (permission-filtered
          // by menu.AccessibleTree) plus mounted pages; the frontend no
          // longer adds an accessible-menu merge layer.
          return buildMenuFromConsoleSpec(
            defaultMenuData as RuntimeMenuItem[],
            consoleMenu,
            locale,
          );
        } catch (error) {
          console.error('[console-menu] failed to load dynamic runtime menu', error);
          throw error;
        }
      },
    },
    avatarProps: {
      src: initialState?.currentUser?.avatar,
      // Without an avatar, fall back to the person's initials instead of the
      // generic icon everywhere (BUG-012).
      icon: initialState?.currentUser?.avatar ? undefined : (
        <AvatarFallback
          initials={avatarInitials(
            initialState?.currentUser?.nickname || initialState?.currentUser?.name,
            initialState?.currentUser?.userid,
          )}
        />
      ),
      title: <AvatarName />,
      render: (_, avatarChildren) => {
        return <AvatarDropdown menu>{avatarChildren}</AvatarDropdown>;
      },
    },
    footerRender: () => <Footer />,
    onPageChange: () => {
      const { location } = history;
      if (!initialState?.currentUser && location.pathname !== loginPath) {
        history.push(loginPath);
      }
    },
    links: isDev
      ? [
          <Link key="openapi" to="/umi/plugin/openapi" target="_blank">
            <LinkOutlined />
            <span>
              <FormattedMessage id="app.layout.openapiDocs" defaultMessage="OpenAPI 文档" />
            </span>
          </Link>,
        ]
      : [],
    menuHeaderRender: undefined,
    childrenRender: (children) => {
      // AntdApp context is already provided globally at the rootContainer
      // layer (login page included); do not wrap it again here.
      return (
        <>
          <ScopeMenuRefresher />
          {children}
          {/* #17: after login, popup announcements (shouldPopup) confirm one
              by one, with server-side dismiss persistence */}
          {isAuthed && <AnnouncementPopup />}
          {isDev && (
            <SettingDrawer
              disableUrlParams
              enableDarkTheme
              settings={initialState?.settings}
              onSettingChange={(settings) => {
                setInitialState((preInitialState) => ({
                  ...preInitialState,
                  settings,
                }));
              }}
            />
          )}
        </>
      );
    },
    ...initialState?.settings,
  };
};

/**
 * @name request configuration
 * @doc https://umijs.org/docs/max/request#configuration
 */
/**
 * antd runtime config (plugin-antd modify hook — note the key is `antd`;
 * the `theme` exported earlier was not in the plugin key list, so it never
 * actually took effect):
 * - at boot, derive algorithm/token from the current theme times the
 *   effective light/dark mode, so the first frame is already correct
 *   (non-default-preference users never flash the default screen);
 * - later switches are pushed live by <ThemeSync> in innerProvider.
 */
export const antd = (memo: { theme?: ThemeConfig } & Record<string, unknown>) => ({
  ...memo,
  theme: { ...memo.theme, ...getAntdThemeConfig(readThemePreset(), initThemeAttr()) },
});

export const request = {
  ...errorConfig,
};
