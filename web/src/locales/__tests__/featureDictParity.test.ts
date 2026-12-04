/**
 * The feature-entries dictionary regression of this
 * worktree (the zh/en contract pair):
 * - #7/#8/#9 menu flattening / personal-center merge
 *   (8a858e0, menu.ts);
 * - #19/#20 user management and password policy (a43365f:
 *   permissionsUsers.ts's form.mustChangePassword /
 *   form.passwordExpires.*; pages.ts's
 *   pages.login.mustChange.* forced-password-change dialog
 *   entries).
 *
 * All three dictionaries are flat Record<string, string>
 * maps eventually spread into the zh-CN.ts / en-US.ts
 * aggregate registries. Missing entries, empty values,
 * and namespace drift are all invisible to tsc
 * (formatMessage only requires a string id); in production
 * the key name or blank renders -- the same existence
 * regression shape as directoryHints.test.ts, and the
 * anchor cases also guard the feature entries against
 * accidental deletion fallback.
 *
 * Coverage note: these 6 files previously had zero test
 * imports (0%); importing them in this suite is full
 * coverage.
 *
 * Scope (assumption stated): zh-CN/en-US are the only
 * enforced pair of the LocalizedText contract (the
 * CLAUDE.md localized text contract). The other 6 locales
 * keep subsets per the repo's existing convention (menu 55
 * keys / pages 65 keys, set by each language's maintenance
 * cadence); they are not in the contract pair and do not
 * join these assertions.
 */
import zhMenu from '../zh-CN/menu';
import enMenu from '../en-US/menu';
import zhPages from '../zh-CN/pages';
import enPages from '../en-US/pages';
import zhUsers from '../zh-CN/permissionsUsers';
import enUsers from '../en-US/permissionsUsers';

type Dict = Record<string, string>;

const PAIRS: Array<{ name: string; zh: Dict; en: Dict; prefixes: string[] }> = [
  {
    name: '菜单词典 menu（#7/#8/#9）',
    zh: zhMenu as unknown as Dict,
    en: enMenu as unknown as Dict,
    prefixes: ['menu.'],
  },
  {
    name: '页面词典 pages（含 #20 强改密）',
    zh: zhPages as unknown as Dict,
    en: enPages as unknown as Dict,
    // pages.ts historically also carried profile.* entries (predating this worktree), same flat registry
    prefixes: ['pages.', 'profile.'],
  },
  {
    name: '用户管理词典 permissionsUsers（#19/#20）',
    zh: zhUsers as unknown as Dict,
    en: enUsers as unknown as Dict,
    prefixes: ['pages.permissionsUsers.'],
  },
];

const sortedKeys = (dict: Dict): string[] => Object.keys(dict).sort();

describe.each(PAIRS)('$name', ({ zh, en, prefixes }) => {
  it('zh-CN 与 en-US 键集一致（无单侧漏配/多余键）', () => {
    expect(sortedKeys(en)).toEqual(sortedKeys(zh));
  });

  it('全部词条为非空字符串（空值线上渲染空白）', () => {
    for (const [key, value] of [...Object.entries(zh), ...Object.entries(en)]) {
      expect(typeof value).toBe('string');
      expect(value.trim().length).toBeGreaterThan(0);
    }
  });

  it('键带命名空间前缀（聚合注册表内防跨词典撞键/自造短 key）', () => {
    for (const key of [...Object.keys(zh), ...Object.keys(en)]) {
      expect(prefixes.some((prefix) => key.startsWith(prefix))).toBe(true);
    }
  });
});

describe('本 worktree 特性词条锚点（防误删回退）', () => {
  // [entry, originating issue] -- all introduced by 8a858e0 / a43365f (traceable via git pickaxe)
  const ANCHORS: Array<{ key: string; zh: Dict; en: Dict }> = [
    {
      key: 'menu.AccessControl.UserAccount',
      zh: zhMenu as unknown as Dict,
      en: enMenu as unknown as Dict,
    },
    {
      key: 'pages.login.mustChange.title',
      zh: zhPages as unknown as Dict,
      en: enPages as unknown as Dict,
    },
    {
      key: 'pages.login.mustChange.submit',
      zh: zhPages as unknown as Dict,
      en: enPages as unknown as Dict,
    },
    {
      key: 'pages.permissionsUsers.form.mustChangePassword',
      zh: zhUsers as unknown as Dict,
      en: enUsers as unknown as Dict,
    },
    {
      key: 'pages.permissionsUsers.form.passwordExpires.never',
      zh: zhUsers as unknown as Dict,
      en: enUsers as unknown as Dict,
    },
  ];

  it.each(ANCHORS)('$key 在 zh-CN 与 en-US 均存在且非空', ({ key, zh, en }) => {
    expect(typeof zh[key]).toBe('string');
    expect(zh[key].trim().length).toBeGreaterThan(0);
    expect(typeof en[key]).toBe('string');
    expect(en[key].trim().length).toBeGreaterThan(0);
  });
});

describe('跨词典唯一性', () => {
  it('三本词典键两两不相交（spread 聚合时不互相覆盖）', () => {
    const menuKeys = Object.keys(zhMenu as unknown as Dict);
    const pagesKeys = Object.keys(zhPages as unknown as Dict);
    const userKeys = Object.keys(zhUsers as unknown as Dict);

    expect(menuKeys.filter((key) => pagesKeys.includes(key))).toEqual([]);
    expect(menuKeys.filter((key) => userKeys.includes(key))).toEqual([]);
    expect(pagesKeys.filter((key) => userKeys.includes(key))).toEqual([]);
  });
});
