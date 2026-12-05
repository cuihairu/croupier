import fs from 'node:fs';
import path from 'node:path';
import { defineConfig, devices } from '@playwright/test';

const mockWebBaseURL = process.env.MOCK_DASHBOARD_WEB_BASE_URL || 'http://localhost:8000';
const realWebBaseURL = process.env.REAL_DASHBOARD_WEB_BASE_URL || 'http://localhost:8001';
const realServerBaseURL = process.env.REAL_DASHBOARD_SERVER_BASE_URL || 'http://localhost:28780';

function mockAuthStateFile(): string | undefined {
  const statePath = path.resolve(__dirname, 'e2e', '.auth', 'mock.json');
  return fs.existsSync(statePath) ? statePath : undefined;
}

function selectedProjects(argv: string[]): Set<string> {
  const result = new Set<string>();
  argv.forEach((arg, index) => {
    if (arg.startsWith('--project=')) {
      result.add(arg.slice('--project='.length));
      return;
    }
    if ((arg === '--project' || arg === '-p') && argv[index + 1]) {
      result.add(argv[index + 1]);
    }
  });
  return result;
}

function devServerPort(baseURL: string, fallback: number): string {
  const url = new URL(baseURL);
  if (url.port) return url.port;
  return url.protocol === 'https:' ? '443' : String(fallback);
}

const requestedProjects = selectedProjects(process.argv);
const startMockWeb = requestedProjects.size === 0 || requestedProjects.has('mock-dashboard');
const startRealWeb = requestedProjects.size === 0 || requestedProjects.has('real-dashboard');
const realDashboardScenarios =
  /@(?:fixture-health|sdk-|openapi-|schema-change|governance-change|stale-|safe-|identity-|republish-|upload-|menu-|d2d5-|a11y-)/;

// The mock suite uses the production build in CI (no on-demand compile, no HMR overhead); local defaults to dev
// (faster iteration); MOCK_E2E_STATIC=1 forces static.
const mockStatic = process.env.CI || process.env.MOCK_E2E_STATIC === '1';
// Local static mode auto-builds when dist is missing; CI builds explicitly in the workflow (visible in logs)
const needLocalBuild = mockStatic && !fs.existsSync(path.resolve(__dirname, 'dist'));

const webServers = [
  ...(startMockWeb && mockStatic
    ? [
        {
          command: needLocalBuild
            ? `cross-env MOCK=all pnpm exec max build > /dev/null 2>&1 && cross-env PORT=${devServerPort(mockWebBaseURL, 8000)} node --import tsx scripts/e2e-static-server.mjs dist`
            : `cross-env PORT=${devServerPort(mockWebBaseURL, 8000)} node --import tsx scripts/e2e-static-server.mjs dist`,
          url: mockWebBaseURL,
          reuseExistingServer: false,
          timeout: 600000,
        },
      ]
    : []),
  ...(startMockWeb && !mockStatic
    ? [
        {
          command: `cross-env PORT=${devServerPort(mockWebBaseURL, 8000)} PLAYWRIGHT_BUNDLER=webpack REACT_APP_ENV=dev MOCK=all UMI_ENV=dev max dev`,
          // Probe the build artifact rather than the HTML shell: the dev server holds /umi.js requests
          // until the first compile finishes, keeping tests from starting before the bundle is ready.
          url: `${mockWebBaseURL}/umi.js`,
          reuseExistingServer: !process.env.CI,
          timeout: 180000,
        },
      ]
    : []),
  ...(startRealWeb
    ? [
        {
          command: `cross-env PORT=${devServerPort(realWebBaseURL, 8001)} PLAYWRIGHT_BUNDLER=webpack REACT_APP_ENV=dev MOCK=none UMI_ENV=dev CROUPIER_SERVER_BASE_URL=${realServerBaseURL} max dev`,
          // Same idea: wait for the first compile so cold starts do not sit on the loading screen.
          url: `${realWebBaseURL}/umi.js`,
          reuseExistingServer: !process.env.CI,
          timeout: 180000,
        },
      ]
    : []),
];

export default defineConfig({
  testDir: './e2e',
  globalSetup: './e2e/helpers/globalSetup.ts',
  globalTeardown: './e2e/helpers/globalTeardown.ts',
  fullyParallel: false, // Run serially to avoid login-state conflicts
  forbidOnly: !!process.env.CI,
  // Dashboard scenarios mutate a shared fixture and must expose deterministic
  // failures. Retrying would mask ordering and lifecycle defects.
  retries: 0,
  workers: 1, // Single worker avoids concurrency issues
  reporter: [['list'], ['html', { outputFolder: 'playwright-report', open: 'never' }]],
  timeout: process.env.CI ? 90000 : 60000, // CI raises the timeout to 90 seconds
  use: {
    baseURL: process.env.BASE_URL || 'http://localhost:8000',
    trace: 'on-first-retry',
    screenshot: 'only-on-failure',
    headless: true,
    actionTimeout: process.env.CI ? 20000 : 15000, // CI raises the action timeout
    navigationTimeout: process.env.CI ? 45000 : 30000, // CI raises the navigation timeout
  },
  projects: [
    {
      name: 'mock-dashboard',
      testIgnore: /fixture-health\.spec\.ts/,
      grepInvert: realDashboardScenarios,
      use: {
        ...devices['Desktop Chrome'],
        // devices['Desktop Chrome'] ships locale: 'en-US', and umi's baseNavigator lets
        // navigator.language override the default zh-CN; after the i18n migration pages rendered
        // the English dictionary and every zh-CN text locator went dead. Pin zh-CN explicitly (the
        // semantic source language the cases assert); the en-US path is covered by locale-switch.spec.ts.
        locale: 'zh-CN',
        baseURL: mockWebBaseURL,
        // globalSetup logs in once and persists the token, so cases start already authenticated
        storageState: mockAuthStateFile(),
      },
    },
    {
      // This project must always traverse the real Server API. Fixture setup
      // for this project is added separately and owns the Server/Agent data.
      name: 'real-dashboard',
      grep: realDashboardScenarios,
      use: {
        ...devices['Desktop Chrome'],
        // Same as mock-dashboard: pin zh-CN, reasoning above
        locale: 'zh-CN',
        baseURL: realWebBaseURL,
      },
    },
  ],
  webServer: webServers,
});
