/** Composite page editor V5 T5.1: component variable name model — semantic naming, automatic de-duplication, rename reference sync.
 *
 * The variable name is the block key of the published spec (design D1), stored in `props.sectionKey`
 * (the compiler already natively supports persisting and reading back declared keys).
 * See docs/dashboard/composite-editor-v5-design.md §3.
 */
import type { ComponentType, PageNode } from './model';

/** Variable name format: camelCase, ASCII, leading letter (enters expression syntax; CJK text, dots, spaces are forbidden). */
export const VAR_NAME_RE = /^[a-z][a-zA-Z0-9]*$/;

export function isValidVarName(name: string): boolean {
  return VAR_NAME_RE.test(name);
}

/** Splits on non-alphanumeric segments → camelCase; returns '' when the leading char is a non-ASCII letter (e.g. a CJK title). */
export function camelize(input: string): string {
  const parts = input.split(/[^a-zA-Z0-9]+/).filter(Boolean);
  if (!parts.length) return '';
  const first = parts[0];
  if (!/^[a-zA-Z]/.test(first)) return '';
  const head = first.charAt(0).toLowerCase() + first.slice(1);
  const tail = parts
    .slice(1)
    .map((p) => (/^[a-zA-Z]/.test(p) ? p.charAt(0).toUpperCase() + p.slice(1) : p))
    .join('');
  const out = head + tail;
  return VAR_NAME_RE.test(out) ? out : '';
}

/** Naming source: component type + optional function contract id / title. */
export type VarNameSource = {
  type: ComponentType;
  functionId?: string;
  title?: string;
};

/** Function component type suffix (player.list table → playerListTable). */
const FN_TYPE_SUFFIX: Partial<Record<ComponentType, string>> = {
  fnTable: 'Table',
  fnForm: 'Form',
  fnFields: 'Fields',
};

/** Semantic base name (§3.1, without the de-duplication suffix). */
export function baseVarName(src: VarNameSource): string {
  const suffix = FN_TYPE_SUFFIX[src.type];
  if (suffix) {
    const fid = String(src.functionId ?? '').trim();
    if (fid) {
      const [resource, ...opParts] = fid.split('.');
      const opCamel = camelize(opParts.join(' '));
      const op = opCamel ? opCamel.charAt(0).toUpperCase() + opCamel.slice(1) : '';
      const base = `${camelize(resource)}${op}${suffix}`;
      if (VAR_NAME_RE.test(base)) return base;
    }
    // Fallback name when no function is bound
    return suffix.charAt(0).toLowerCase() + suffix.slice(1);
  }
  switch (src.type) {
    case 'staticForm': {
      const t = camelize(String(src.title ?? ''));
      return t ? `${t}Form` : 'filterForm';
    }
    case 'modal': {
      const t = camelize(String(src.title ?? ''));
      return t ? `${t}Modal` : 'modal';
    }
    case 'button': {
      const t = camelize(String(src.title ?? ''));
      return t ? `${t}Button` : 'button';
    }
    case 'container':
      return 'container';
    case 'text':
      return 'text';
    default:
      return 'node';
  }
}

/** Collects the variable names already taken in the page tree (props.sectionKey). */
export function collectVarNames(nodes: PageNode[]): Set<string> {
  const out = new Set<string>();
  const walk = (list: PageNode[]) => {
    for (const n of list) {
      const declared = typeof n.props.sectionKey === 'string' ? n.props.sectionKey.trim() : '';
      if (declared) out.add(declared);
      if (n.children) walk(n.children);
    }
  };
  walk(nodes);
  return out;
}

/** Generates a unique variable name: on a base collision it appends the smallest available numeric suffix (base2, base3, ...). */
export function generateVarName(src: VarNameSource, existing: Set<string>): string {
  const base = baseVarName(src);
  if (!existing.has(base)) return base;
  for (let i = 2; ; i += 1) {
    const candidate = `${base}${i}`;
    if (!existing.has(candidate)) return candidate;
  }
}

/** Variable-name replacement that is safe at identifier word boundaries (does not rewrite longer identifiers like oldName2 / xoldName). */
function escapeRegExp(s: string): string {
  return s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

/**
 * Rewrites string leaves inside the tree:
 * - variable references inside `{{ }}` expression segments (word-boundary safe);
 * - whole-string bare references `oldName` or `oldName.path` (the legacy chain-param "key.field" shape).
 * All other text is kept verbatim.
 */
export function rewriteVarRefsInString(s: string, oldName: string, newName: string): string {
  const esc = escapeRegExp(oldName);
  const token = new RegExp(`(?<![A-Za-z0-9_$])${esc}(?![A-Za-z0-9_$])`, 'g');
  let out = s.replace(/\{\{[^}]*\}\}/g, (seg) => seg.replace(token, newName));
  // Bare reference: the whole string is exactly oldName, or starts with oldName.
  if (!/\{\{/.test(out)) {
    out = out.replace(new RegExp(`^${esc}(?=\\.|$)`), newName);
  }
  return out;
}

/** Recursively rewrites every string leaf inside props (nested arrays/objects included). */
function rewriteValue(value: unknown, oldName: string, newName: string): unknown {
  if (typeof value === 'string') return rewriteVarRefsInString(value, oldName, newName);
  if (Array.isArray(value)) return value.map((v) => rewriteValue(v, oldName, newName));
  if (value && typeof value === 'object') {
    const out: Record<string, unknown> = {};
    for (const [k, v] of Object.entries(value as Record<string, unknown>)) {
      out[k] = rewriteValue(v, oldName, newName);
    }
    return out;
  }
  return value;
}

/**
 * Rename sync (pure function): the node's own variable name plus the whole tree's expressions / bare references are rewritten together.
 * Returns the input unchanged when newName is invalid or collides with an existing variable (the caller is responsible for validating and prompting first).
 */
export function renameVariable(nodes: PageNode[], oldName: string, newName: string): PageNode[] {
  if (!isValidVarName(newName) || oldName === newName) return nodes;
  const existing = collectVarNames(nodes);
  existing.delete(oldName);
  if (existing.has(newName)) return nodes;
  const walk = (list: PageNode[]): PageNode[] =>
    list.map((n) => {
      const props = rewriteValue(n.props, oldName, newName) as PageNode['props'];
      const renamed =
        typeof props.sectionKey === 'string' && props.sectionKey === oldName
          ? { ...props, sectionKey: newName }
          : props;
      return {
        ...n,
        props: renamed,
        ...(n.children ? { children: walk(n.children) } : {}),
      };
    });
  return walk(nodes);
}

/**
 * Tree-landing naming (called on drop / template instantiation, given the **newly added subtree**):
 * - unnamed nodes get semantic variable names per §3.1 (basic components included — they can be action targets and enter the completion list);
 * - named nodes colliding with existing page variables are regenerated, and references to the old name
 *   inside the subtree are rewritten as well (template-internal references follow the whole-tree rewrite, §9);
 * - named nodes without collision are kept (the read-back-old-page scenario).
 * Implementation: colliding nodes first record (from→to) and keep their old key; at the end everything flips through
 * renameVariable — which rewrites both in-subtree references and the node's own key (changing the key first would make
 * renameVariable wrongly treat newName as taken and refuse to rewrite).
 * Note: call this only for added / colliding subtrees — do not pass the whole page tree. existing accumulates new names in place.
 */
export function assignVarNames(nodes: PageNode[], existing: Set<string>): PageNode[] {
  const renames: Array<{ from: string; to: string }> = [];
  const resolve = (list: PageNode[]): PageNode[] =>
    list.map((n) => {
      const declared = typeof n.props.sectionKey === 'string' ? n.props.sectionKey.trim() : '';
      let props = n.props;
      if (!declared || existing.has(declared)) {
        const title =
          typeof n.props.title === 'string'
            ? n.props.title
            : typeof n.props.content === 'string'
              ? n.props.content
              : undefined;
        const name = generateVarName(
          {
            type: n.type,
            functionId: typeof n.props.functionId === 'string' ? n.props.functionId : undefined,
            title,
          },
          existing,
        );
        existing.add(name);
        if (declared) {
          // Colliding node: keep the old key and record the rename (reference rewriting runs in the unified pass)
          renames.push({ from: declared, to: name });
        } else {
          // Brand-new node: land the new name directly (no old references to rewrite)
          props = { ...n.props, sectionKey: name };
        }
      } else {
        existing.add(declared);
      }
      const children = n.children ? resolve(n.children) : undefined;
      return children && children !== n.children ? { ...n, props, children } : { ...n, props };
    });
  let out = resolve(nodes);
  for (const { from, to } of renames) {
    out = renameVariable(out, from, to);
  }
  return out;
}
