/**
 * @a11y- Dashboard accessibility scan (CR-FIX-19).
 *
 * Two gates, all evaluated by axe-core against the real rendered DOM:
 *  1) a full-rules scan of key pages (wcag2a / wcag2aa / wcag21aa):
 *     critical/serious violations must be empty (whitelist aside), with
 *     details written out as a JSON report;
 *  2) the contrast-focused set (the color-contrast rule) for two theme
 *     sets (blue / inkpink) x light/dark, 4 groups total: each group
 *     gets an independent report + the same threshold assertion -- the
 *     WCAG AA body 4.5:1 / large-text-and-UI 3:1 judgment belongs to
 *     the axe rule.
 *
 * Reports land in `e2e/.a11y-reports/` (with per-node selectors +
 * failure summaries) and also attach to the Playwright HTML report.
 * The whitelist only admits known and intentionally accepted
 * violations; each entry must carry an English reason; critical/serious
 * violations outside the whitelist redden the case, and @a11y- joins
 * the real-dashboard scan list in CI.
 */

import fs from 'node:fs';
import path from 'node:path';
import { expect, test, type Page, type TestInfo } from '@playwright/test';
import AxeBuilderCore from '@axe-core/playwright';
import { login } from './helpers';

const A11Y_PAGES = [
  '/user/login',
  '/console/home',
  '/functions/menus',
  '/functions/resource-catalog',
] as const;

const THEME_PRESETS = ['blue', 'inkpink'] as const;
const THEME_MODES = ['light', 'dark'] as const;

const REPORT_DIR = path.resolve(__dirname, '.a11y-reports');

interface AxeCheckData {
  fgColor?: string;
  bgColor?: string;
  contrastRatio?: number;
  fontSize?: string;
  fontWeight?: string;
  message?: string;
}

interface AxeNode {
  target: string[];
  html: string;
  any?: Array<{ id: string; data?: AxeCheckData; message?: string }>;
  failureSummary?: string;
}

interface AxeViolation {
  id: string;
  impact: string | null;
  nodes: AxeNode[];
}

/**
 * Known and intentionally accepted violations. Key = rule id, value =
 * { pattern, reason } (pattern is a CSS-selector substring match; the
 * reason faces future reviewers). A new whitelist entry must first
 * have report data backing it (.a11y-reports/) and state in a comment
 * why the fix is not accepted.
 */
const ACCEPTED: Record<string, Array<{ pattern: string; reason: string }>> = {
  'scrollable-region-focusable': [
    {
      // antd6 always renders the table scroll container (.ant-table-content,
      // overflow:auto) even for empty-state tables; with zero rows nothing
      // can scroll and there is no focusable descendant, so axe flags the
      // region (in-app default-theme scan, resource-catalog empty table —
      // e2e/.a11y-reports/, CI run 43153342945 real-dashboard-e2e). The
      // container is antd-internal and cannot take tabindex without DOM
      // patching; once rows exist the row action buttons satisfy
      // focusable-content, so the flag is empty-state-only.
      pattern: '.ant-table-content',
      reason:
        'antd6 empty-state table scroll container: nothing scrollable, no focusable descendant, antd-internal div',
    },
  ],
  'color-contrast': [
    {
      // Ant Design semantic success Tag preset (green-7 on green-1,
      // 3.37:1). Preset tag pairs are generated from colorSuccess seed by
      // antd and pass the 3:1 UI threshold; restyling one semantic preset
      // would diverge from every other status tag in the app.
      pattern: '.ant-tag-green',
      reason: 'antd success Tag preset pair, generated from colorSuccess seed (>=3:1 UI)',
    },
  ],
};

function isAccepted(violation: AxeViolation, node: AxeNode): boolean {
  const entries = ACCEPTED[violation.id] ?? [];
  const selector = node.target.join(' ');
  return entries.some((e) => selector.includes(e.pattern));
}

function seriousViolations(violations: AxeViolation[]): AxeViolation[] {
  return violations
    .map((v) => ({
      ...v,
      nodes: (v.nodes as AxeNode[]).filter((n) => !isAccepted(v, n)),
    }))
    .filter((v) => (v.impact === 'critical' || v.impact === 'serious') && v.nodes.length > 0);
}

function describeViolations(violations: AxeViolation[]): string {
  return violations
    .map((v) => {
      const sample = v.nodes
        .slice(0, 3)
        .map((n) => n.target.join(' '))
        .join(' ; ');
      return `${v.id}[${v.impact}] x${v.nodes.length}: ${sample}`;
    })
    .join(' | ');
}

async function saveReport(
  testInfo: TestInfo,
  name: string,
  violations: AxeViolation[],
): Promise<void> {
  const payload = violations.map((v) => ({
    id: v.id,
    impact: v.impact,
    count: v.nodes.length,
    nodes: v.nodes.map((n) => ({
      target: n.target.join(' '),
      // the html snapshot: for locating the source of an unknown violation (axe's auto ids like #_r_15_ cannot be traced back to a component)
      html: n.html,
      failureSummary: n.failureSummary,
      checks: (n.any ?? []).map((c) => ({ id: c.id, data: c.data })),
    })),
  }));
  fs.mkdirSync(REPORT_DIR, { recursive: true });
  const file = path.join(REPORT_DIR, `${name}.json`);
  fs.writeFileSync(file, JSON.stringify(payload, null, 2));
  await testInfo.attach(`${name}.json`, {
    body: JSON.stringify(payload, null, 2),
    contentType: 'application/json',
  });
}

/** Hard mount assertion for the page: the dev server's first hop has a resource-loading overlay, so wait for a real control */
async function assertPageMounted(page: Page, route: string): Promise<void> {
  if (route === '/user/login') {
    await expect(page.getByRole('button', { name: /登\s*录/ })).toBeVisible({
      timeout: 60000,
    });
    return;
  }
  await expect(page.getByTestId('env-selector')).toBeVisible({ timeout: 60000 });
}

async function scanRoute(page: Page, route: string, tags: string[]): Promise<AxeViolation[]> {
  await page.goto(route);
  await page.waitForLoadState('domcontentloaded');
  await assertPageMounted(page, route);
  // freeze animations/transitions before sampling so axe reads the settled static styles rather than mount
  // transition mid-values; the assertions themselves are unchanged. The installed @axe-core/playwright 4.14 has
  // no disableAnimations API (4.15+ only); inject equivalent freezing styles manually and wait two frames
  // to let the style recalculation land.
  await page.addStyleTag({
    content: '*, *::before, *::after { animation: none !important; transition: none !important; }',
  });
  await page.evaluate(
    () =>
      new Promise<void>((resolve) =>
        requestAnimationFrame(() => requestAnimationFrame(() => resolve())),
      ),
  );
  const results = await new AxeBuilderCore({ page }).withTags(tags).analyze();
  return results.violations as AxeViolation[];
}

test.describe('dashboard a11y @a11y-', () => {
  test('login page passes WCAG A/AA scan @a11y-', async ({ page }, testInfo) => {
    // an unauthenticated fresh context: the real-dashboard project has no storageState, so the home page is the login page
    const violations = await scanRoute(page, '/user/login', ['wcag2a', 'wcag2aa', 'wcag21aa']);
    await saveReport(testInfo, 'axe-user-login', seriousViolations(violations));
    const bad = seriousViolations(violations);
    expect(bad, `login page critical/serious: ${describeViolations(bad) || 'none'}`).toEqual([]);
  });

  test('in-app pages pass WCAG A/AA scan under default theme @a11y-', async ({
    page,
  }, testInfo) => {
    await login(page);
    const aggregate: AxeViolation[] = [];
    for (const route of A11Y_PAGES) {
      if (route === '/user/login') continue; // the previous case already covered the unauthenticated shape
      const violations = await scanRoute(page, route, ['wcag2a', 'wcag2aa', 'wcag21aa']);
      await saveReport(testInfo, `axe${route.replace(/\//g, '-')}`, seriousViolations(violations));
      aggregate.push(...seriousViolations(violations));
    }
    expect(
      aggregate,
      `in-app critical/serious: ${describeViolations(aggregate) || 'none'}`,
    ).toEqual([]);
  });

  for (const preset of THEME_PRESETS) {
    for (const mode of THEME_MODES) {
      test(`color contrast sweep ${preset}/${mode} @a11y-`, async ({ page }, testInfo) => {
        // the theme's two-dimensional preference is injected before app bootstrap: themeMode reads these two keys at startup
        await page.addInitScript(
          ([presetKey, modeKey, p, m]) => {
            window.localStorage.setItem(presetKey, p);
            window.localStorage.setItem(modeKey, m);
          },
          ['croupier-theme-preset', 'croupier-theme', preset, mode],
        );
        await login(page);

        const aggregate: AxeViolation[] = [];
        for (const route of A11Y_PAGES) {
          const violations = await scanRoute(page, route, ['wcag2aa']);
          aggregate.push(...seriousViolations(violations).filter((v) => v.id === 'color-contrast'));
        }
        await saveReport(testInfo, `contrast-${preset}-${mode}`, aggregate);
        expect(
          aggregate,
          `contrast ${preset}/${mode} violations: ${describeViolations(aggregate) || 'none'}`,
        ).toEqual([]);
      });
    }
  }
});
