/**
 * The announcements-page locale-entry coverage guard
 * (docs/BUGS.md BUG-023).
 *
 * Background: when 2c236aa added the /admin/announcements
 * page, only 26 of the 40 pages.announcements.* entries
 * were registered into the locale catalogs -- the
 * remaining 14 (form labels, validation messages, row
 * actions, the update success toast) were missing from
 * both zh-CN and en-US, and at runtime the
 * defaultMessage fallback covered it up: the English UI
 * fell back to Chinese across the whole page and the
 * console printed a "[React Intl] Missing message" error
 * on every render; the menu key
 * menu.AccessControl.Announcements was missing in both
 * languages too, and the sidebar printed it once per
 * render.
 *
 * This case scans all pages.announcements.* ids
 * referenced in the page source and asserts they exist
 * in both the zh-CN and en-US catalogs; it also asserts
 * the menu key separately. New entries are picked up
 * automatically; a "code references an unregistered id"
 * recurrence fails the case.
 */
import fs from 'node:fs';
import path from 'node:path';

const WEB_ROOT = path.resolve(__dirname, '..');
const PAGE_TSX = path.join(WEB_ROOT, 'src', 'pages', 'Admin', 'Announcements', 'index.tsx');

const zh = fs.readFileSync(path.join(WEB_ROOT, 'src', 'locales', 'zh-CN', 'pages.ts'), 'utf8');
const en = fs.readFileSync(path.join(WEB_ROOT, 'src', 'locales', 'en-US', 'pages.ts'), 'utf8');
const zhMenu = fs.readFileSync(path.join(WEB_ROOT, 'src', 'locales', 'zh-CN', 'menu.ts'), 'utf8');
const enMenu = fs.readFileSync(path.join(WEB_ROOT, 'src', 'locales', 'en-US', 'menu.ts'), 'utf8');

const source = fs.readFileSync(PAGE_TSX, 'utf8');

// every id reference in the page shaped t('pages.announcements.xxx', 'default copy')
const idMatches = source.match(/['"]pages\.announcements\.[A-Za-z0-9.]+['"]/g) ?? [];
const ids = Array.from(new Set(idMatches.map((m) => m.slice(1, -1))));

describe('公告页 locale 词条覆盖（BUG-023）', () => {
  it('页面引用了 announcements 词条（守卫自身有效性前置）', () => {
    expect(ids.length).toBeGreaterThanOrEqual(40);
  });

  it.each(['zh-CN', 'en-US'])('%s 目录包含页面引用的全部词条', (locale) => {
    const catalog = locale === 'zh-CN' ? zh : en;
    const missing = ids.filter((id) => !catalog.includes(`'${id}'`));
    expect(missing).toEqual([]);
  });

  it.each(['zh-CN', 'en-US'])('%s 菜单包含 menu.AccessControl.Announcements', (locale) => {
    const catalog = locale === 'zh-CN' ? zhMenu : enMenu;
    expect(catalog).toContain(`'menu.AccessControl.Announcements'`);
  });
});
