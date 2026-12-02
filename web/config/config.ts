// https://umijs.org/config/
import { defineConfig } from '@umijs/max';
import { join } from 'path';
import defaultSettings from './defaultSettings';
import proxy from './proxy';
import routes from './routes';

const { REACT_APP_ENV = 'dev' } = process.env;

export default defineConfig({
  /**
   * @name Enable hash mode
   * @description Make the build output carry a hash suffix. Usually used for incremental releases and to avoid browser caching.
   * @doc https://umijs.org/docs/api/config#hash
   */
  hash: true,

  /**
   * @name Compatibility settings
   * @description IE11 support is not guaranteed to be perfect; check every dependency you use
   * @doc https://umijs.org/docs/api/config#targets
   */
  // targets: {
  //   ie: 11,
  // },
  /**
   * @name Route config; files not imported in the routes are not compiled
   * @description Only supports configuring path, component, routes, redirect, wrappers, title
   * @doc https://umijs.org/docs/guides/routes
   */
  // umi routes: https://umijs.org/docs/routing
  routes,
  /**
   * @name Theme configuration
   * @description It is called a theme, but it is really just less variable settings
   * @doc antd theme customization https://ant.design/docs/react/customize-theme-cn
   * @doc umi theme config https://umijs.org/docs/api/config#theme
   */
  theme: {
    // antd v6 enables cssVar by default; no extra configuration needed
    // To customize theme colors, use the token config in defaultSettings.ts
  },
  /**
   * @name moment internationalization config
   * @description If you have no i18n requirements, enabling this reduces the js bundle size
   * @doc https://umijs.org/docs/api/config#ignoremomentlocale
   */
  ignoreMomentLocale: true,
  /**
   * @name Proxy configuration
   * @description Lets your local server proxy to your remote server so you can access its data
   * @see Note that the proxy only works in local development and is unavailable after build.
   * @doc Proxy introduction https://umijs.org/docs/guides/proxy
   * @doc Proxy config https://umijs.org/docs/api/config#proxy
   */
  proxy: proxy[REACT_APP_ENV as keyof typeof proxy],
  /**
   * @name Fast refresh config
   * @description A nice hot-reload component that keeps state across updates
   */
  fastRefresh: true,
  //============== max plugin configuration below ===============
  /**
   * @name Data flow plugin
   * @@doc https://umijs.org/docs/max/data-flow
   */
  model: {},
  /**
   * A global initial data flow, usable to share data between plugins
   * @description Can hold global data such as user info or other global state; the global initial state is created at the very start of the whole Umi project.
   * @doc https://umijs.org/docs/max/data-flow#%E5%85%A8%E5%B1%80%E5%88%9D%E5%A7%8B%E7%8A%B6%E6%80%81
   */
  initialState: {},
  /**
   * @name layout plugin
   * @doc https://umijs.org/docs/max/layout-menu
   */
  title: 'Croupier',
  layout: {
    locale: true,
    ...defaultSettings,
  },
  // Use product logo as favicon
  favicons: ['/logo.png'],
  /**
   * @name moment2dayjs plugin
   * @description Replaces moment with dayjs in the project
   * @doc https://umijs.org/docs/max/moment2dayjs
   */
  moment2dayjs: {
    preset: 'antd',
    plugins: ['duration'],
  },
  /**
   * @name Internationalization plugin
   * @doc https://umijs.org/docs/max/i18n
   */
  locale: {
    // default zh-CN
    default: 'zh-CN',
    antd: true,
    // default true, when it is true, will use `navigator.language` overwrite default
    baseNavigator: true,
  },
  /**
   * @name antd plugin
   * @description Ships the babel import plugin built in
   * @doc https://umijs.org/docs/max/antd#antd
   */
  antd: {
    theme: {
      token: {
        // Global unified corner-radius baseline: controls 8px. Container level (cards/modals
        // etc.) uses borderRadiusLG=12 to avoid looking flat when equal to the control value;
        // global.less no longer overrides radii per component - styling flows only from here.
        borderRadius: 8,
        borderRadiusLG: 12,
        // Build-time fallback primary: Dawn Blue (default theme preset). The full
        // preset/light-dark tokens are taken over at runtime by the app.tsx antd export + <ThemeSync>;
        // the brand palette is no longer pinned here.
        colorPrimary: '#1677ff',
      },
    },
  },
  /**
   * @name Network request configuration
   * @description Built on axios and ahooks' useRequest, providing a unified network request and error handling solution.
   * @doc https://umijs.org/docs/max/request
   */
  request: {},
  /**
   * @name Access (permission) plugin
   * @description Permission plugin based on initialState; initialState must be enabled first
   * @doc https://umijs.org/docs/max/access
   */
  access: {},
  /**
   * @name Extra scripts in <head>
   * @description Configure extra scripts in <head>
   */
  headScripts: [
    // Fixes the white screen on first load
    { src: '/scripts/loading.js', async: true },
  ],
  //================ pro plugin configuration =================
  presets: ['umi-presets-pro'],
  /**
   * @name openAPI plugin configuration
   * @description Generates service and mock from the openapi spec, cutting a lot of boilerplate
   * @doc https://pro.ant.design/zh-cn/docs/openapi/
   */
  openAPI: [
    {
      requestLibPath: "import { request } from '@umijs/max'",
      // or use the online version
      // schemaPath: "https://gw.alipayobjects.com/os/antfincdn/M%24jrzTTYJN/oneapi.json"
      schemaPath: join(__dirname, 'oneapi.json'),
      mock: false,
    },
    {
      requestLibPath: "import { request } from '@umijs/max'",
      schemaPath: 'https://gw.alipayobjects.com/os/antfincdn/CA1dOm%2631B/openapi.json',
      projectName: 'swagger',
    },
  ],
  mfsu: {
    strategy: 'normal',
  },
  esbuildMinifyIIFE: true,
  requestRecord: {},
  // utoo pack bundler configuration (ant-design-pro v6 default)
  utoopack:
    process.env.PLAYWRIGHT_BUNDLER === 'webpack'
      ? false
      : {
          module: {
            rules: {},
          },
        },
  // Monaco editor: enable by default when dependency exists; fallback to shim if
  // not installed or explicitly disabled via DISABLE_MONACO=1.
  alias: (() => {
    const disable = process.env.DISABLE_MONACO === '1' || process.env.DISABLE_MONACO === 'true';
    if (disable) {
      return { '@monaco-editor/react': join(__dirname, '../src/shims/monacoReactShim') };
    }
    try {
      // If real package is installed, use it by default
      require.resolve('@monaco-editor/react');
      return {};
    } catch {
      // Auto-fallback without breaking build
      return { '@monaco-editor/react': join(__dirname, '../src/shims/monacoReactShim') };
    }
  })() as Record<string, string>,
});
