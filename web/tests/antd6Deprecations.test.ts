/** the antd 6 deprecated-attribute guard (docs/BUGS.md BUG-005).
 * Background: the repo migrated from antd 5 to antd 6 (web/package.json `antd@^6.4.3`, a real install of 6.6.0). antd 6 only prints `Warning: [antd: X] \`p\` is deprecated` for a batch of old attributes without breaking behavior,
 * so TypeScript reports no error, the page looks fine, and the deprecated usage can stay dormant for a long time. On a real local stack every page entry (scripts/console-audit.mjs, dev mode) floods the console with warnings — among them `Drawer.height` from the global layout's GameSelector, so every page flip re-fires it.
 * This case freezes the antd 6 runtime deprecation list into one regression constraint: if anyone writes back `Alert message=` / `Drawer width=` attributes in JSX, the case fails immediately and names the file and line.
 * The list source is not a hand-copied document but the runtime warning table itself: scanning `node_modules/antd/es` components' `.js` files for `devUseWarning('<Component>')` and the immediately-following `['old', 'new']` deprecation table. As antd is upgraded the list follows automatically, keeping this table from rotting. */
import fs from 'node:fs';
import path from 'node:path';

const WEB_ROOT = path.resolve(__dirname, '..');
const ANTD_ES = path.join(WEB_ROOT, 'node_modules', 'antd', 'es');
const SRC_ROOT = path.join(WEB_ROOT, 'src');

/** collect the directories skipped during the scan (kept consistent with the codemod / audit scripts). `.umi` (dev-generated) and `.umi-production` (`max build`-generated, which a MOCK e2e static validation leaves) are both Umi generated artifacts, not src source — omitting `.umi-production` would mis-report the Umi artifact's own `overlayClassName` as a source violation. */
const SKIP_DIRS = new Set([
  'node_modules',
  'dist',
  '.umi',
  '.umi-production',
  '__tests__',
  '__mocks__',
]);

interface Deprecation {
  component: string;
  deprecated: string;
  replacement: string;
}

/** extract the runtime deprecation table from antd's source. antd has three spellings, all three must be recognized:
 * 1) table + forEach (most components): const warning = devUseWarning('Alert'); [['closeText', 'closable.closeIcon'], ['message', 'title']].forEach(...)
 * 2) direct call (Spin etc.): const warning = devUseWarning('Spin'); warning.deprecated(!tip, 'tip', 'description');
 * 3) object-literal mapping (Select etc.): const warning = devUseWarning('Select'); const deprecatedProps = { dropdownRender: 'popupRender', bordered: 'variant' };
 * only collect "property name" level deprecations: if deprecatedName looks like `size="default"` (a value-level suggestion, normal rendering), it is not a JSX attribute and is not included in the guard. */
function collectRuntimeDeprecations(): Deprecation[] {
  const found: Deprecation[] = [];
  const add = (component: string, deprecated: string, replacement: string) => {
    // filter out value-level suggestions (forms like size="default" / classNames.tip and styles.tip)
    if (!/^[A-Za-z][A-Za-z0-9]*$/.test(deprecated)) return;
    found.push({ component, deprecated, replacement });
  };

  const walk = (dir: string): void => {
    for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
      const full = path.join(dir, entry.name);
      if (entry.isDirectory()) {
        walk(full);
        continue;
      }
      if (!entry.name.endsWith('.js')) continue;
      const src = fs.readFileSync(full, 'utf8');
      const re = /devUseWarning\('([A-Za-z]+)'\)/g;
      let m: RegExpExecArray | null;
      while ((m = re.exec(src)) !== null) {
        const component = m[1];
        // the deprecation declaration follows in the same code segment right after the devUseWarning call
        const tail = src.slice(m.index, m.index + 900);
        // form 1: the ['old', 'new'] table
        const pairRe = /\[\s*'([A-Za-z][A-Za-z0-9]*)'\s*,\s*'([^']+)'\s*\]/g;
        let p: RegExpExecArray | null;
        while ((p = pairRe.exec(tail)) !== null) {
          add(component, p[1], p[2]);
        }
        // form 2: warning.deprecated(<cond>, 'old', 'new')
        const callRe = /\.deprecated\(\s*[^,()]+,\s*'([^']+)'\s*,\s*'([^']+)'\s*\)/g;
        let c: RegExpExecArray | null;
        while ((c = callRe.exec(tail)) !== null) {
          add(component, c[1], c[2]);
        }
        // form 3: the { old: 'new', ... } mapping.
        // cut out the whole object literal first, then parse entries within it — a single regex would jump past the remaining entries after
        // dedup (the same component's table may be declared in multiple files)
        const objRe = /\{([^{}]*)\}/g;
        let ob: RegExpExecArray | null;
        while ((ob = objRe.exec(tail)) !== null) {
          const entryRe = /([A-Za-z][A-Za-z0-9]*)\s*:\s*'([^']+)'/g;
          let e: RegExpExecArray | null;
          while ((e = entryRe.exec(ob[1])) !== null) {
            add(component, e[1], e[2]);
          }
        }
      }
    }
  };
  walk(ANTD_ES);

  // list all .tsx source files under src (skipping tests and artifact directories).
  const seen = new Set<string>();
  return found.filter((d) => {
    const key = `${d.component}.${d.deprecated}`;
    if (seen.has(key)) return false;
    seen.add(key);
    return true;
  });
}

/** return the JSX start-tag text starting from `<Name`.
 * it must skip `{}` expressions and `>` inside string literals, otherwise `<Alert title={a > b} />` would be misread as a tag end mid-expression. */
function collectSourceFiles(): string[] {
  const out: string[] = [];
  const walk = (dir: string): void => {
    for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
      if (entry.isDirectory()) {
        if (SKIP_DIRS.has(entry.name)) continue;
        walk(path.join(dir, entry.name));
        continue;
      }
      if (entry.name.endsWith('.tsx')) out.push(path.join(dir, entry.name));
    }
  };
  walk(SRC_ROOT);
  return out;
}

/** look only at the antd component's own direct tags; `Foo.Bar` takes the last segment */
function readOpeningTag(src: string, start: number): string {
  let depth = 0;
  let i = start;
  while (i < src.length) {
    const c = src[i];
    if (c === '"' || c === "'" || c === '`') {
      const quote = c;
      i += 1;
      while (i < src.length && src[i] !== quote) {
        if (src[i] === '\\') i += 1;
        i += 1;
      }
      i += 1;
      continue;
    }
    if (c === '{') depth += 1;
    else if (c === '}') depth -= 1;
    else if (c === '>' && depth === 0) return src.slice(start, i);
    i += 1;
  }
  return src.slice(start);
}

interface Violation {
  file: string;
  line: number;
  component: string;
  deprecated: string;
  replacement: string;
}

function findViolations(deprecations: Deprecation[]): Violation[] {
  // component -> [deprecated prop]
  const byComponent = new Map<string, string[]>();
  for (const d of deprecations) {
    const list = byComponent.get(d.component) ?? [];
    list.push(d.deprecated);
    byComponent.set(d.component, list);
  }

  const violations: Violation[] = [];
  for (const file of collectSourceFiles()) {
    const src = fs.readFileSync(file, 'utf8');
    const tagRe = /<([A-Z][A-Za-z0-9_.]*)/g;
    let m: RegExpExecArray | null;
    while ((m = tagRe.exec(src)) !== null) {
      // a JSX attribute position: not preceded by an identifier character / `.`, followed immediately by `=`
      const base = m[1].split('.').pop() as string;
      const props = byComponent.get(base);
      if (!props) continue;
      const tag = readOpeningTag(src, m.index);
      for (const prop of props) {
        // a failed extraction makes the guard below a false "always passes", so it must be locked explicitly.
        const re = new RegExp(`(?<![A-Za-z0-9_$.])${prop}\\s*=`);
        if (re.test(tag)) {
          violations.push({
            file: path.relative(WEB_ROOT, file),
            line: src.slice(0, m.index).split('\n').length,
            component: base,
            deprecated: prop,
            replacement:
              deprecations.find((d) => d.component === base && d.deprecated === prop)
                ?.replacement ?? '?',
          });
        }
      }
    }
  }
  return violations;
}

describe('antd 6 废弃属性守卫', () => {
  const deprecations = collectRuntimeDeprecations();

  it('能从安装的 antd 中解析出运行时废弃对照表（清单本身没失效）', () => {
    // sample-check a few of the tables actually migrated this round
    expect(deprecations.length).toBeGreaterThan(50);
    // Spin uses the direct-call form warning.deprecated(...); the extractor must recognize
    const keys = new Set(deprecations.map((d) => `${d.component}.${d.deprecated}`));
    expect(keys).toContain('Alert.message');
    expect(keys).toContain('Drawer.width');
    expect(keys).toContain('Drawer.height');
    expect(keys).toContain('Space.direction');
    expect(keys).toContain('Statistic.valueStyle');
    expect(keys).toContain('Card.bordered');
    expect(keys).toContain('Divider.type');
    // these too.
    expect(keys).toContain('Spin.tip');
    expect(keys).toContain('Select.dropdownRender');
  });

  it('src 下不存在 antd 6 已废弃的 JSX 属性', () => {
    const violations = findViolations(deprecations);
    if (violations.length > 0) {
      const detail = violations
        .map(
          (v) =>
            `  ${v.file}:${v.line}  <${v.component} ${v.deprecated}=…>  → 改用 ${v.replacement}`,
        )
        .join('\n');
      throw new Error(
        `发现 ${violations.length} 处 antd 6 废弃属性（运行时会在 console 刷 warning）：\n${detail}`,
      );
    }
    expect(violations).toHaveLength(0);
  });

  it('被替换掉的写法确实不在源码里（防守卫自身被注释/字符串绕过）', () => {
    // these are the items most likely to be "changed back" in this migration; confirm once more by literal.
    const files = collectSourceFiles();
    const offenders: string[] = [];
    for (const file of files) {
      const src = fs.readFileSync(file, 'utf8');
      const rel = path.relative(WEB_ROOT, file);
      for (const needle of ['addonBefore=', 'addonAfter=', 'valueStyle=']) {
        if (src.includes(needle)) offenders.push(`${rel}: ${needle}`);
      }
    }
    expect(offenders).toEqual([]);
  });

  /** BUG-009: the row-action editor and constant-field editor are batch-render hot paths and must not change back to `Space.Compact` carrying the label prefix.
   * antd's official migration advice for `addonBefore` is `Space.Compact`. But these two editors in this repo are instantiated in bulk inside tables/previews, and `Space.Compact` builds a new context object **for every child** (`CompactItem`'s useMemo dependency is a freshly-new `others` each render), the context value changes every render, dragging every downstream `Input` into re-render. After wrapping the two prefixes in `Space.Compact`, jest's full suite went from ~145s to ~207s, and `previewActions.test.tsx` broadly hit the 5s timeout (different cases failing in turn).
   * So these two places switch to the un-deprecated `Input.prefix` — it also carries the label without introducing an extra component. Here we lock it at the source level to prevent a later "revert per the official docs". */
  it('热路径编辑器的标签前缀用 Input.prefix，未被 Space.Compact 包裹', () => {
    /** cut out the source segment of the element that carries the label, then assert the segment does not contain `Space.Compact`. More precise than whole-file matching: the file's `Space.Compact` wrapping the Select is a pre-existing spelling unrelated to this item and must not be banned together. */
    const sliceBetween = (src: string, from: string, to: string): string | null => {
      const a = src.indexOf(from);
      if (a < 0) return null;
      const b = src.indexOf(to, a);
      if (b < 0) return null;
      return src.slice(a, b);
    };

    /** judge after removing comments — these two files happen to have a comment explaining "why not Space.Compact", and a raw substring match would hit the comment itself. */
    const stripComments = (s: string): string =>
      s.replace(/\/\*[\s\S]*?\*\//g, '').replace(/(^|[^:])\/\/[^\n]*/g, '$1');

    const action = stripComments(
      fs.readFileSync(
        path.join(WEB_ROOT, 'src/pages/PageStudio/CompositeEditor/ActionEditor.tsx'),
        'utf8',
      ),
    );
    const actionBlock = sliceBetween(action, '.map((pf) => (', '\n        ))}');
    expect(actionBlock).not.toBeNull();
    // the paramFields' input carries its label via prefix and is not a child of Space.Compact
    expect(actionBlock).toMatch(/<Input\b/);
    expect(actionBlock).toMatch(/prefix=\{<span/);
    expect(actionBlock).not.toContain('<Space.Compact');

    const constant = stripComments(
      fs.readFileSync(
        path.join(WEB_ROOT, 'src/pages/PageStudio/CompositeEditor/ConstantFieldsEditor.tsx'),
        'utf8',
      ),
    );
    // the two constant-field inputs use titleAddon / varNameAddon as prefix respectively
    for (const addon of ['titleAddon', 'varNameAddon']) {
      const idx = constant.indexOf(addon);
      expect(idx).toBeGreaterThan(0);
      // trace back to the opening of that <Input and confirm the prefix is in this element
      const head = constant.lastIndexOf('<Input', idx);
      const frag = constant.slice(head, idx);
      expect(frag).toMatch(/prefix=\{/);
      expect(frag).not.toContain('<Space.Compact');
    }
  });

  /** some deprecations are not JSX attributes but fields inside an `items={[...]}` object literal (such as `Steps`' items[].description). The JSX attribute scan above does not see them, */
  it('items 数组字面量里没有 antd 6 废弃的字段名', () => {
    // so this case covers them separately.
    // `description` is a legal attribute in antd on Alert/Descriptions/Timeline etc.;
    const stepsBlocks: { file: string; block: string }[] = [];
    for (const file of collectSourceFiles()) {
      const src = fs.readFileSync(file, 'utf8');
      let m: RegExpExecArray | null;
      const tagRe = /<Steps\b/g;
      while ((m = tagRe.exec(src)) !== null) {
        const tag = readOpeningTag(src, m.index);
        const open = tag.indexOf('items={[');
        if (open < 0) continue;
        // only Steps' items array was renamed; so assert only the items block of <Steps …>.
        const rest = src.slice(m.index + open + 'items={['.length);
        const close = rest.indexOf(']}');
        if (close < 0) continue;
        stepsBlocks.push({
          file: path.relative(WEB_ROOT, file),
          block: rest.slice(0, close),
        });
      }
    }
    const offenders = stepsBlocks
      .filter((b) => /(^|[{,\s])description\s*:/.test(b.block))
      .map((b) => `${b.file}: Steps items[].description`);
    expect(offenders).toEqual([]);
  });

  // BUG-015 (docs/BUGS.md): antd 6 deprecates the whole List component (removed in v7).
  // This is a **component-level** deprecation — the runtime warning is `warning(false, 'deprecated', ...)` and hangs on
  // no attribute at all, so the attribute-level extractor above naturally cannot see it and a separate guard is required.
  // all existing usages have already migrated to the internal stand-in `src/components/SimpleList` (visual contract aligned),
  // here banning any form of regression.
  it('src 下不存在被整体废弃的 antd List 组件（组件级废弃，属性级守卫扫不到）', () => {
    // prerequisite: confirm the installed antd is still in the "List deprecated" state. If some day antd is upgraded
    // and the deprecation is removed/cancelled, this prerequisite will fail and prompt re-examining this case.
    const listEntry = fs.readFileSync(path.join(ANTD_ES, 'list', 'index.js'), 'utf8');
    expect(listEntry).toMatch(/List` component is deprecated/);

    const offenders: string[] = [];
    for (const file of collectSourceFiles()) {
      const src = fs.readFileSync(file, 'utf8');
      const rel = path.relative(WEB_ROOT, file);
      // JSX tags: <List, <List.Item, <List.Item.Meta, <List<T> (generic).
      // the negative assertion guarantees same-prefix components <ListTab / <ListViewSpec are not mis-hit.
      if (/<List(?=[\s.<>])/.test(src)) offenders.push(`${rel}: <List JSX`);
      // destructure List itself from antd.
      if (/import\s*{[^}]*\bList\b[^}]*}\s*from\s*'antd'/.test(src)) {
        offenders.push(`${rel}: import { List } from 'antd'`);
      }
    }
    expect(offenders).toEqual([]);
  });
});
