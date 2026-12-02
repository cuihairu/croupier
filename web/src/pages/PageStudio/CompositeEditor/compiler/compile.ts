import { getIntl } from '@umijs/max';
import type { PageNode } from '../model';
import { parseAction } from '../actions';
import {
  isSingleExpression,
  parseExpression,
  pathToPointer,
  ROW_VARIABLE,
} from '@/components/PageRenderer/expression';
import type { CompiledSection, CompileResult } from './types';
import { SECTION_KEY_RE, VIEW_MAP } from './types';
import type { CompiledAction, CompiledCondition } from './types';
import {
  normalizePaginationProp,
  normalizeRowActionParams,
  normalizeSelectionProp,
} from './normalize';

// Pure function modules cannot use useIntl: diagnostic text is evaluated via
// getIntl (re-evaluated after SelectLang switches languages with a full page
// refresh; precedent services/api/bugs.ts); section/action title and label
// fallbacks are compiled payload data, not UI text, and stay as literals
const intl = getIntl();
/**
 * Edit tree -> flat list of CompositeSections.
 * Compilation rules (V1):
 * - fnTable/fnFields/fnForm -> section (with display=dialog no grid semantics; modal only)
 * - modal container -> its single fnForm compiles into a section with display=dialog
 * - root-level button.onClick=openModal -> attached to the previous fnTable's
 *   toolbarActions; when the page has no table, warn and ignore (V1 standalone
 *   buttons depend on a table top)
 * - fnForm.onSuccessRefresh action target -> target node's functionId
 * - text/container produce no section (container children flatten; text is
 *   ignored with a warning)
 * V2 additions:
 * - tabs container -> sections inside pages (container) flatten into
 *   display='tab' + group (same group renders into the same Tabs; prefer
 *   tabs.props.sectionKey, otherwise tabs-<last 6 of id> deduped)
 *   + tab (page title = tab label); in-page buttons still compile to the
 *   nearest table toolbar
 */

export function compileTree(tree: PageNode[]): CompileResult {
  const sections: CompiledSection[] = [];
  const warnings: string[] = [];
  const blockers: string[] = [];

  // Section key allocation (per-instance namespace, U5):
  // 1) A node's declared sectionKey (valid and unique) is frozen first — the
  //    key stays stable across load-back/rename/re-instantiation and does not
  //    drift with tree order;
  // 2) Undeclared instances of the same function get fid, fid-2, fid-3... in
  //    order (the editor allows dragging multiple components for the same
  //    function; the published side distinguishes them uniquely by key).
  const nodeSectionKey = new Map<string, string>();
  const usedKeys = new Set<string>();
  const allocKey = (fid: string): string => {
    let key = fid;
    let i = 2;
    while (usedKeys.has(key)) key = `${fid}-${i++}`;
    usedKeys.add(key);
    return key;
  };
  const isSectionNode = (n: PageNode): boolean =>
    (!!VIEW_MAP[n.type] && typeof n.props.functionId === 'string' && !!n.props.functionId) ||
    n.type === 'staticForm';
  // First pass: register declared keys (duplicate/invalid -> ignore with a
  // warning and fall back to automatic allocation)
  const collectDeclared = (nodes: PageNode[]) => {
    for (const n of nodes) {
      if (n.type === 'modal') {
        collectDeclared(n.children ?? []);
        continue;
      }
      if (isSectionNode(n)) {
        const declared = typeof n.props.sectionKey === 'string' ? n.props.sectionKey.trim() : '';
        if (declared) {
          if (!SECTION_KEY_RE.test(declared) || usedKeys.has(declared)) {
            warnings.push(
              intl.formatMessage(
                {
                  id: 'pages.pageStudio.compiler.warning.sectionKeyInvalid',
                  defaultMessage: '区块「{title}」的 key「{key}」非法或重复，已自动分配',
                },
                { title: String(n.props.title ?? declared), key: declared },
              ),
            );
          } else {
            usedKeys.add(declared);
            nodeSectionKey.set(n.id, declared);
          }
        }
      }
      if (n.children) collectDeclared(n.children);
    }
  };
  collectDeclared(tree);
  // Second pass: auto-allocate keys by function id for undeclared nodes
  const assignKeys = (nodes: PageNode[]) => {
    for (const n of nodes) {
      if (n.type === 'modal') {
        assignKeys(n.children ?? []);
        continue;
      }
      if (isSectionNode(n) && !nodeSectionKey.has(n.id)) {
        const fid =
          typeof n.props.functionId === 'string' && n.props.functionId
            ? String(n.props.functionId)
            : String(n.id);
        nodeSectionKey.set(n.id, allocKey(fid));
      }
      if (n.children) assignKeys(n.children);
    }
  };
  assignKeys(tree);

  const nodeLocation = (node: PageNode): string => {
    const labelOf = (item: PageNode): string => {
      const title = typeof item.props.title === 'string' ? item.props.title.trim() : '';
      const content = typeof item.props.content === 'string' ? item.props.content.trim() : '';
      return title || content || `${item.type}:${item.id}`;
    };
    const trail: string[] = [];
    const locate = (nodes: PageNode[]): boolean => {
      for (const item of nodes) {
        trail.push(labelOf(item));
        if (item.id === node.id) return true;
        if (item.children?.length && locate(item.children)) return true;
        trail.pop();
      }
      return false;
    };
    locate(tree);
    return trail.length ? trail.join(' / ') : `${node.type}:${node.id}`;
  };
  // V5 expression variable space: all section keys (variables of {{var.path}}
  // expressions must hit a section)
  const sectionKeySet = new Set(nodeSectionKey.values());

  // Modal grouping: modal container -> group name; action targets uniformly
  // point at the group.
  // Stability: prefer the modal's declared sectionKey (auto-named at drag-in
  // and persisted with the tree), so the group does not drift with the node id
  // on every load-back/recompile (published diff stability).
  const modalGroup = new Map<string, string>();
  const usedGroups = new Set<string>();
  for (const m of tree.filter((n) => n.type === 'modal')) {
    const declared = typeof m.props.sectionKey === 'string' ? m.props.sectionKey.trim() : '';
    const group =
      declared && SECTION_KEY_RE.test(declared) && !usedGroups.has(declared)
        ? declared
        : `modal-${m.id.slice(-6)}`;
    usedGroups.add(group);
    modalGroup.set(m.id, group);
  }

  // Tab grouping (V2): tabs container -> group name. Same mechanism as modal —
  // prefer the declared sectionKey (round-trip rewrite, stable), otherwise
  // fall back to deduped tabs-<last 6 of id>.
  const tabsGroup = new Map<string, string>();
  for (const t of tree.filter((n) => n.type === 'tabs')) {
    const declared = typeof t.props.sectionKey === 'string' ? t.props.sectionKey.trim() : '';
    const group =
      declared && SECTION_KEY_RE.test(declared) && !usedGroups.has(declared)
        ? declared
        : `tabs-${t.id.slice(-6)}`;
    usedGroups.add(group);
    tabsGroup.set(t.id, group);
  }

  // Card grouping (container card form, #94): a container with
  // publishAs='card' -> group name (shares the namespace with modal/tabs; the
  // card- prefix disambiguates as fallback). Collected recursively —
  // containers can nest (card containers inside groups/tab pages apply too).
  const cardGroup = new Map<string, string>();
  const collectCardGroups = (nodes: PageNode[]): void => {
    for (const c of nodes) {
      if (c.type === 'container' && c.props.publishAs === 'card') {
        const declared = typeof c.props.sectionKey === 'string' ? c.props.sectionKey.trim() : '';
        const group =
          declared && SECTION_KEY_RE.test(declared) && !usedGroups.has(declared)
            ? declared
            : `card-${c.id.slice(-6)}`;
        usedGroups.add(group);
        cardGroup.set(c.id, group);
      }
      collectCardGroups(c.children ?? []);
    }
  };
  collectCardGroups(tree);
  const structuralContainerIds = new Set<string>();
  for (const tabsNode of tree.filter((item) => item.type === 'tabs')) {
    for (const page of tabsNode.children ?? []) {
      if (page.type === 'container') structuralContainerIds.add(page.id);
    }
  }

  /** Node -> reference target (modal = group name; others = section key). */
  const sectionKeyOf = (n: PageNode): string | undefined => {
    if (n.type === 'modal') return modalGroup.get(n.id);
    return nodeSectionKey.get(n.id);
  };

  /** U10 section-level conditional display compilation: editor-state prop
   * visibleWhen {expr,op,value} -> wire leaf condition {kind,key,path,value}.
   * The expression is parsed into variable/path (same parsing as V5 §6);
   * unknown variables/row context -> warn and ignore (never emit a half-baked
   * condition). */
  const compileVisibleWhen = (node: PageNode): CompiledCondition | undefined => {
    const raw = node.props.visibleWhen as
      { expr?: unknown; op?: unknown; value?: unknown } | undefined;
    const expr = typeof raw?.expr === 'string' ? raw.expr.trim() : '';
    if (!raw || !expr) return undefined;
    const op = raw.op === 'notEquals' || raw.op === 'exists' ? raw.op : 'equals';
    const parsed = parseExpression(expr, sectionKeySet);
    if (!parsed.ok || parsed.ref.variable === ROW_VARIABLE) {
      warnings.push(
        intl.formatMessage(
          {
            id: 'pages.pageStudio.compiler.warning.visibleWhenInvalid',
            defaultMessage:
              '区块「{title}」的显示条件表达式「{expr}」引用未知变量或行上下文，已忽略',
          },
          { title: String(node.props.title ?? node.id), expr },
        ),
      );
      return undefined;
    }
    const cond: CompiledCondition = {
      kind: op,
      key: parsed.ref.variable,
      path: pathToPointer(parsed.ref.path),
      ...(op !== 'exists' ? { value: typeof raw.value === 'string' ? raw.value : '' } : {}),
    };
    return cond;
  };

  /** Action-chain compilation: node id references -> section key/group references; params pass through. */
  const compileChainRef = (
    raw: unknown,
  ):
    | Array<{
        kind: string;
        target: string;
        params?: Record<string, string>;
      }>
    | undefined => {
    if (!Array.isArray(raw) || raw.length === 0) return undefined;
    const out: Array<{ kind: string; target: string; params?: Record<string, string> }> = [];
    for (const step of raw as Array<Record<string, unknown>>) {
      const kind = String(step.kind ?? 'refreshNode');
      if (kind === 'runBinding' || kind === 'refreshNode') {
        const node = typeof step.target === 'string' ? findNode(tree, step.target) : undefined;
        const target = node ? sectionKeyOf(node) : String(step.target ?? '');
        if (target) {
          const params = step.params as Record<string, string> | undefined;
          out.push({ kind, target, ...(params && Object.keys(params).length ? { params } : {}) });
        }
      } else {
        // Target-less actions (navigate/showMessage/closeModal)
        out.push({
          kind,
          target: '',
          ...((step.params as Record<string, string>)
            ? { params: step.params as Record<string, string> }
            : {}),
        });
      }
    }
    return out.length ? out : undefined;
  };

  const walk = (nodes: PageNode[]) => {
    for (const node of nodes) {
      if (node.type === 'text') {
        warnings.push(
          intl.formatMessage(
            {
              id: 'pages.pageStudio.compiler.warning.textSkipped',
              defaultMessage: '文本「{content}」不参与发布（V1）',
            },
            { content: String(node.props.content ?? '') },
          ),
        );
        blockers.push(
          intl.formatMessage(
            {
              id: 'pages.pageStudio.compiler.blocker.text',
              defaultMessage: '文本「{content}」无法无损映射为 PageSpec，已阻断保存：{location}',
            },
            { content: String(node.props.content ?? ''), location: nodeLocation(node) },
          ),
        );
        continue;
      }
      if (node.type === 'container') {
        // Card container (#94): child sections flatten into display='card' +
        // group + cardTitle (same group renders into the same card; flat =
        // the current flattening behavior).
        const cg = cardGroup.get(node.id);
        if (cg) {
          for (const kid of node.children ?? []) {
            if (kid.type === 'text') continue; // Text does not enter the spec (same as modal/tabs)
            if (kid.type === 'staticForm')
              emitStaticSection(kid, 'card', cg, undefined, cardTitleOf(node));
            else if (kid.type === 'button') compileButton(kid);
            else emitFnSection(kid, 'card', cg, undefined, cardTitleOf(node));
          }
          continue;
        }
        if (!structuralContainerIds.has(node.id) && (node.children ?? []).length > 0) {
          blockers.push(
            intl.formatMessage(
              {
                id: 'pages.pageStudio.compiler.blocker.container',
                defaultMessage:
                  '容器「{title}」不是可发布的卡片/页签结构，无法无损映射，已阻断保存：{location}',
              },
              { title: String(node.props.title ?? node.id), location: nodeLocation(node) },
            ),
          );
        }
        walk(node.children ?? []);
        continue;
      }
      if (node.type === 'modal') {
        const group = modalGroup.get(node.id) ?? '';
        const kids = node.children ?? [];
        if (kids.length === 0) {
          warnings.push(
            intl.formatMessage(
              {
                id: 'pages.pageStudio.compiler.warning.emptyModal',
                defaultMessage: '弹窗「{title}」为空，已忽略',
              },
              { title: String(node.props.title ?? node.id) },
            ),
          );
          continue;
        }
        for (const kid of kids) {
          if (kid.type === 'text') continue; // Text does not enter the modal spec for now
          if (kid.type === 'button') {
            blockers.push(
              intl.formatMessage(
                {
                  id: 'pages.pageStudio.compiler.blocker.modalButton',
                  defaultMessage:
                    '按钮「{title}」位于弹窗内，组合页 PageSpec 无法无损表达，已阻断保存：{location}',
                },
                { title: String(kid.props.title ?? ''), location: nodeLocation(kid) },
              ),
            );
            continue;
          }
          emitFnSection(kid, 'dialog', group);
        }
        continue;
      }
      if (node.type === 'tabs') {
        // Tab container (V2): children = container (each page's title = tab
        // label); in-page sections flatten into display='tab' + group (same
        // group renders into the same Tabs) + tab (the tab).
        const group = tabsGroup.get(node.id) ?? '';
        const pages = (node.children ?? []).filter((p) => p.type === 'container');
        const emitted = pages.some((p) => (p.children ?? []).some((k) => k.type !== 'text'));
        if (!emitted) {
          warnings.push(
            intl.formatMessage(
              {
                id: 'pages.pageStudio.compiler.warning.emptyTabs',
                defaultMessage: '页签容器「{title}」为空，已忽略',
              },
              { title: String(node.props.sectionKey ?? node.id) },
            ),
          );
          continue;
        }
        pages.forEach((page, pi) => {
          const tabLabel =
            typeof page.props.title === 'string' && page.props.title.trim()
              ? page.props.title
              : `页签 ${pi + 1}`;
          for (const kid of page.children ?? []) {
            if (kid.type === 'text') continue; // Text does not enter the tab spec for now (same as modal)
            if (kid.type === 'staticForm') emitStaticSection(kid, 'tab', group, tabLabel);
            else if (kid.type === 'button') compileButton(kid);
            else emitFnSection(kid, 'tab', group, tabLabel);
          }
        });
        continue;
      }
      if (node.type === 'button') {
        compileButton(node);
        continue;
      }

      if (node.type === 'staticForm') {
        emitStaticSection(node);
        continue;
      }
      if (VIEW_MAP[node.type]) {
        emitFnSection(node, node.props.display === 'dialog' ? 'dialog' : 'inline');
        continue;
      }
      warnings.push(
        intl.formatMessage(
          {
            id: 'pages.pageStudio.compiler.warning.unknownNodeType',
            defaultMessage: '未知组件类型 {type}，已忽略',
          },
          { type: node.type },
        ),
      );
      blockers.push(
        intl.formatMessage(
          {
            id: 'pages.pageStudio.compiler.blocker.unknownNode',
            defaultMessage: '未知组件「{type}」无法无损映射为 PageSpec，已阻断保存：{location}',
          },
          { type: node.type, location: nodeLocation(node) },
        ),
      );
    }
  };

  /** Card container title (#94): props.title is the card title; a missing title falls back to the group name (renderer fallback). */
  const cardTitleOf = (node: PageNode): string | undefined => {
    const t = typeof node.props.title === 'string' ? node.props.title.trim() : '';
    return t || undefined;
  };

  /** Static form (staticForm): no contract/binding; the schema is defined by
   * the editor at design time.
   * V2: can land inside a tab page (display='tab' + group/tab marking the
   * aggregation position);
   * #94: can land inside a card container (display='card' + group/cardTitle). */
  const emitStaticSection = (
    node: PageNode,
    display: 'inline' | 'tab' | 'card' = 'inline',
    group?: string,
    tab?: string,
    cardTitle?: string,
  ) => {
    const raw = node.props.staticSchema;
    let jsonSchema: Record<string, unknown> = {};
    if (typeof raw === 'string') {
      try {
        jsonSchema = JSON.parse(raw) as Record<string, unknown>;
      } catch {
        warnings.push(
          intl.formatMessage(
            {
              id: 'pages.pageStudio.compiler.warning.invalidStaticSchema',
              defaultMessage: '常量表单「{title}」的 JSON 定义无效，已跳过',
            },
            { title: String(node.props.title ?? node.id) },
          ),
        );
        return;
      }
    } else if (raw && typeof raw === 'object') {
      jsonSchema = raw as Record<string, unknown>;
    }
    const section: CompiledSection = {
      key: nodeSectionKey.get(node.id) ?? String(node.id),
      functionId: '',
      view: 'form',
      title: String(node.props.title ?? '常量表单'),
      span: Number(node.props.span ?? 12) || 12,
      autoRun: false,
      static: true,
      form: { jsonSchema },
      ...(display === 'tab'
        ? { display, ...(group ? { group } : {}), ...(tab ? { tab } : {}) }
        : {}),
      ...(display === 'card'
        ? { display, ...(group ? { group } : {}), ...(cardTitle ? { cardTitle } : {}) }
        : {}),
    };
    // refreshOn pass-through (literal section keys; written into props.refreshOn on load-back)
    const staticRefreshOn = Array.isArray(node.props.refreshOn)
      ? (node.props.refreshOn as unknown[]).map(String).filter(Boolean)
      : [];
    if (staticRefreshOn.length) section.refreshOn = staticRefreshOn;
    // U10 conditional display (inline/tab; static is never dialog)
    const cond = compileVisibleWhen(node);
    if (cond) section.visibleWhen = cond;
    sections.push(section as unknown as (typeof sections)[number]);
  };

  const emitFnSection = (
    node: PageNode,
    display: 'inline' | 'dialog' | 'tab' | 'card',
    group?: string,
    tab?: string,
    cardTitle?: string,
  ) => {
    const fid = String(node.props.functionId ?? '');
    if (!fid) {
      warnings.push(
        intl.formatMessage(
          {
            id: 'pages.pageStudio.compiler.warning.missingFunctionBinding',
            defaultMessage: '组件「{title}」没有绑定函数，已忽略',
          },
          { title: String(node.props.title ?? node.id) },
        ),
      );
      return;
    }
    const section: CompiledSection = {
      key: nodeSectionKey.get(node.id) ?? fid,
      ...(group ? { group } : {}),
      functionId: fid,
      view: VIEW_MAP[node.type],
      title: String(node.props.title ?? fid),
      span: Number(node.props.span ?? 24) || 24,
      autoRun: node.props.autoRun === true,
      display,
      // Tab label (display=tab): the renderer aggregates into the matching Tabs page within the same group by this
      ...(display === 'tab' && tab ? { tab } : {}),
      // Card title (display=card): the renderer renders into the same Card within the same group
      ...(display === 'card' && cardTitle ? { cardTitle } : {}),
    };
    // Refresh on success: events.success is the single canonical path (the
    // renderer's runChain supports refreshNode/runBinding/navigate/showMessage/
    // closeModal; non-refresh actions compile into the event chain and are no
    // longer ignored). section.onSuccessRefresh only carries refresh targets
    // from the legacy prop not covered by the success event — double-writing
    // the same target would make the published side re-run twice per
    // submission, and load-back -> recompile would grow the array without
    // dedup.
    const refreshTargetsOf = (raw: unknown): string[] => {
      const a = parseAction(raw);
      if (!a) return [];
      const targets: string[] = [];
      const push = (target: unknown) => {
        const t = findNode(tree, target as string);
        const k = t && sectionKeyOf(t);
        if (k) targets.push(k);
      };
      if (a.kind === 'refreshNode') push(a.target);
      for (const step of (raw as { chain?: Array<{ kind: string; target: string }> })?.chain ??
        []) {
        if (step.kind === 'refreshNode') push(step.target);
      }
      return targets;
    };
    const successTargets = new Set(refreshTargetsOf(node.props.onSuccess));
    const legacyTargets = refreshTargetsOf(node.props.onSuccessRefresh).filter(
      (k) => !successTargets.has(k),
    );
    if (legacyTargets.length > 0) {
      section.onSuccessRefresh = [...new Set(legacyTargets)];
    }
    // refreshOn: refreshOnNode = template-internal node id reference
    // (remapped at instantiation), resolved to this section's section key;
    // refreshOn = literal section key (advanced).
    const refreshOnKeys: string[] = [];
    for (const nid of (Array.isArray(node.props.refreshOnNode)
      ? (node.props.refreshOnNode as unknown[])
      : []) as string[]) {
      const key = nodeSectionKey.get(nid);
      if (key) refreshOnKeys.push(key);
    }
    if (Array.isArray(node.props.refreshOn)) {
      for (const k of node.props.refreshOn as unknown[]) {
        const key = String(k);
        if (key && !refreshOnKeys.includes(key)) refreshOnKeys.push(key);
      }
    }
    if (refreshOnKeys.length > 0) section.refreshOn = refreshOnKeys;

    // Display column override: undefined = contract default; both [] and
    // non-empty arrays pass through explicitly, so the server does not
    // re-derive from the contract on save and overwrite the user's choice.
    if (node.type === 'fnTable') {
      if (node.props.columns === undefined) section.columns = null;
      else if (Array.isArray(node.props.columns)) {
        const columns = [...new Set((node.props.columns as unknown[]).map(String))];
        if (columns.every((key) => SECTION_KEY_RE.test(key))) section.columns = columns;
      }
      // Server-side pagination (D3): only passed through when explicitly
      // enabled; the composite page does not derive pagination. When disabled/
      // missing it is not sent, keeping client-side pagination in the
      // published state (existing behavior unchanged).
      const pagination = normalizePaginationProp(node.props.pagination);
      if (pagination) section.pagination = pagination;
      // Row selection (D2 batch target verification): only passed through when
      // multiple=true is explicit; the composite page does not derive row
      // selection. When disabled/missing it is not sent, keeping the existing
      // single-select radio in the published state.
      const selection = normalizeSelectionProp(node.props.selection);
      if (selection) section.selection = selection;
    }

    // U10 section-level conditional display: dialog sections do not participate (dialogs are triggered explicitly by actions)
    if (display !== 'dialog') {
      const cond = compileVisibleWhen(node);
      if (cond) section.visibleWhen = cond;
    }

    // U9 refreshOn cascade failure policy: the editor-state prop passes through directly (empty = default pause)
    if (
      node.props.cascadePolicy === 'clear' ||
      node.props.cascadePolicy === 'keep' ||
      node.props.cascadePolicy === 'pause'
    ) {
      section.cascadePolicy = node.props.cascadePolicy;
    }

    // Explicit param mapping: sourceNodeId -> section key (same mechanism as refreshOnNode)
    const rawMappings = Array.isArray(node.props.inputAssignments)
      ? (node.props.inputAssignments as Array<Record<string, unknown>>)
      : [];
    const inputAssignments = rawMappings
      .map(
        (
          m,
        ): {
          target: string;
          kind: 'page_state' | 'literal';
          key?: string;
          path?: string;
          value?: unknown;
          transform?: { type: 'default'; params?: { value?: unknown } };
        } | null => {
          if (m.kind !== 'literal' && m.kind !== 'page_state') {
            // Unknown mapping kind: silently coercing to page_state would fail
            // evaluation after publishing; warn explicitly and skip
            warnings.push(
              intl.formatMessage(
                {
                  id: 'pages.pageStudio.compiler.warning.unknownMappingKind',
                  defaultMessage: '区块「{title}」参数「{param}」的映射类型「{kind}」未知，已跳过',
                },
                {
                  title: String(section.title ?? node.id),
                  param: String(m.param),
                  kind: String(m.kind),
                },
              ),
            );
            return null;
          }
          const kind: 'page_state' | 'literal' = m.kind;
          const target = String(m.param ?? '').startsWith('/')
            ? String(m.param)
            : `/${String(m.param ?? '')}`;
          if (kind === 'page_state') {
            const key = nodeSectionKey.get(String(m.sourceNodeId ?? ''));
            if (!key) {
              // Source node deleted/invalid: silently returning null would
              // lose the mapping quietly; warn explicitly
              warnings.push(
                intl.formatMessage(
                  {
                    id: 'pages.pageStudio.compiler.warning.mappingSourceInvalid',
                    defaultMessage: '区块「{title}」参数「{param}」的来源节点已失效，已跳过',
                  },
                  { title: String(section.title ?? node.id), param: String(m.param) },
                ),
              );
              return null;
            }
            return {
              target,
              kind,
              key,
              path:
                typeof m.field === 'string' && m.field
                  ? `/${m.field.replace(/^\//, '')}`
                  : undefined,
              // U8 default fallback: the literal used when the upstream field
              // is missing/null.
              // The editor input is a string — numbers/booleans keep their JSON
              // types ("0" -> 0), the rest are kept as-is.
              ...(m.defaultValue !== undefined && m.defaultValue !== null
                ? {
                    transform: {
                      type: 'default' as const,
                      params: { value: parseDefaultValue(m.defaultValue) },
                    },
                  }
                : {}),
            };
          }
          // V5: literal value is a single expression {{var.path}} -> compiled as page_state (§6 compilation rules)
          if (typeof m.value === 'string' && isSingleExpression(m.value)) {
            const parsed = parseExpression(m.value, sectionKeySet);
            if (parsed.ok && parsed.ref.variable !== ROW_VARIABLE) {
              return {
                target,
                kind: 'page_state',
                key: parsed.ref.variable,
                path: pathToPointer(parsed.ref.path),
              };
            }
            if (!parsed.ok || parsed.ref.variable === ROW_VARIABLE) {
              warnings.push(
                intl.formatMessage(
                  {
                    id: 'pages.pageStudio.compiler.warning.expressionUnknownVariable',
                    defaultMessage:
                      '区块「{title}」参数「{param}」的表达式「{value}」引用未知变量或行上下文，已按字面量保存',
                  },
                  {
                    title: String(section.title ?? node.id),
                    param: String(m.param),
                    value: String(m.value),
                  },
                ),
              );
            }
          }
          return { target, kind, value: m.value };
        },
      )
      .filter((m): m is NonNullable<typeof m> => m !== null);
    if (inputAssignments.length > 0) section.inputAssignments = inputAssignments;

    // Generic event compilation: -> section.events (published trigger points)
    // Event name mapping: onRowClick->rowClick; onRowSelected->rowSelected; onClick->click; onSuccess/onError->success/error
    const eventNameMap: Record<string, string> = {
      onRowClick: 'rowClick',
      onRowSelected: 'rowSelected',
      onClick: 'click',
      onSuccess: 'success',
      onError: 'error',
    };
    for (const [propName, eventName] of Object.entries(eventNameMap)) {
      const raw = node.props[propName] as
        | { kind?: string; target?: string; params?: Record<string, string>; chain?: unknown }
        | undefined;
      if (!raw || typeof raw.kind !== 'string') continue;
      const stepNode = raw.target ? findNode(tree, raw.target) : undefined;
      const targetKey = (stepNode && sectionKeyOf(stepNode)) ?? '';
      const chain = compileChainRef(raw.chain);
      section.events = [
        ...(section.events ?? []),
        {
          event: eventName,
          action: {
            kind: raw.kind,
            target: targetKey,
            ...(raw.params && Object.keys(raw.params).length ? { params: raw.params } : {}),
          },
          ...(chain ? { chain } : {}),
        },
      ];
    }
    // Row actions (edited directly in the table props panel; target dialog -> function id)
    if (node.type === 'fnTable' && Array.isArray(node.props.rowActions)) {
      const ras: CompiledAction[] = [];
      for (const raw of node.props.rowActions as Array<Record<string, unknown>>) {
        const target = typeof raw.targetSection === 'string' ? raw.targetSection : '';
        const targetNode = findNode(tree, target);
        const sectionTarget = (targetNode && sectionKeyOf(targetNode)) ?? '';
        if (!sectionTarget) {
          warnings.push(
            intl.formatMessage(
              {
                id: 'pages.pageStudio.compiler.warning.rowActionMissingTarget',
                defaultMessage: '表格「{title}」有未配置目标的行操作，已忽略',
              },
              { title: section.title },
            ),
          );
          continue;
        }
        const ra: CompiledAction = {
          label: String(raw.label ?? ''),
          targetSection: sectionTarget,
          params: normalizeRowActionParams(
            raw.params as Record<string, string> | undefined,
            section.title,
            sectionKeySet,
            warnings,
          ),
        };
        if (raw.danger === true) ra.danger = true;
        const raChain = compileChainRef(raw.chain);
        if (raChain) ra.chain = raChain;
        ras.push(ra);
      }
      if (ras.length) section.rowActions = ras;
    }
    sections.push(section);
  };

  const compileButton = (node: PageNode) => {
    const act = parseAction(node.props.onClick);
    const extraChain = compileChainRef((node.props.onClick as { chain?: unknown })?.chain);
    if (!act && !extraChain) {
      warnings.push(
        intl.formatMessage(
          {
            id: 'pages.pageStudio.compiler.warning.buttonNoAction',
            defaultMessage: '按钮「{title}」没有配置动作，已忽略',
          },
          { title: String(node.props.title ?? '') },
        ),
      );
      blockers.push(
        intl.formatMessage(
          {
            id: 'pages.pageStudio.compiler.blocker.buttonNoAction',
            defaultMessage: '按钮「{title}」没有可发布动作，已阻断保存：{location}',
          },
          { title: String(node.props.title ?? ''), location: nodeLocation(node) },
        ),
      );
      return;
    }
    const targetNode = act?.target ? findNode(tree, act.target) : undefined;
    if (targetNode?.type === 'modal' && !(targetNode.children ?? []).length) {
      warnings.push(
        intl.formatMessage(
          {
            id: 'pages.pageStudio.compiler.warning.buttonEmptyModalTarget',
            defaultMessage: '按钮「{title}」的弹窗目标无效（空弹窗），已忽略',
          },
          { title: String(node.props.title ?? '') },
        ),
      );
      blockers.push(
        intl.formatMessage(
          {
            id: 'pages.pageStudio.compiler.blocker.buttonEmptyModalTarget',
            defaultMessage: '按钮「{title}」指向空弹窗，无法无损映射，已阻断保存：{location}',
          },
          { title: String(node.props.title ?? ''), location: nodeLocation(node) },
        ),
      );
      return;
    }
    // Attach to the nearest table section's toolbarActions
    const lastTable = [...sections].reverse().find((s) => s.view === 'table');
    if (!lastTable) {
      warnings.push(
        intl.formatMessage(
          {
            id: 'pages.pageStudio.compiler.warning.buttonAfterTable',
            defaultMessage: '按钮「{title}」需放置在表格之后（编译为表格顶部按钮），已忽略',
          },
          { title: String(node.props.title ?? '') },
        ),
      );
      blockers.push(
        intl.formatMessage(
          {
            id: 'pages.pageStudio.compiler.blocker.buttonAfterTable',
            defaultMessage:
              '独立按钮「{title}」没有可归属的表格，无法无损映射，已阻断保存：{location}',
          },
          { title: String(node.props.title ?? ''), location: nodeLocation(node) },
        ),
      );
      return;
    }
    const targetKey = (targetNode && sectionKeyOf(targetNode)) ?? '';
    const danger = node.props.btnStyle === 'danger' ? { danger: true } : {};
    const actParams =
      act?.params && Object.keys(act.params).length
        ? (act.params as Record<string, string>)
        : undefined;
    // Primary action classified publish: target-less actions (navigate/showMessage/closeModal) / execute-refresh chain / modal
    if (
      act &&
      (act.kind === 'navigate' || act.kind === 'showMessage' || act.kind === 'closeModal')
    ) {
      lastTable.toolbarActions = [
        ...(lastTable.toolbarActions ?? []),
        {
          label: String(node.props.title ?? '操作'),
          targetSection: '',
          chain: [
            { kind: act.kind, target: '', ...(actParams ? { params: actParams } : {}) },
            ...(extraChain ?? []),
          ],
          ...danger,
        },
      ];
      return;
    }
    if (act && act.kind !== 'openModal') {
      if (!targetKey) {
        warnings.push(
          intl.formatMessage(
            {
              id: 'pages.pageStudio.compiler.warning.buttonTargetInvalid',
              defaultMessage: '按钮「{title}」动作目标无效，已忽略',
            },
            { title: String(node.props.title ?? '') },
          ),
        );
        blockers.push(
          intl.formatMessage(
            {
              id: 'pages.pageStudio.compiler.blocker.buttonTargetInvalid',
              defaultMessage: '按钮「{title}」动作目标无法解析，已阻断保存：{location}',
            },
            { title: String(node.props.title ?? ''), location: nodeLocation(node) },
          ),
        );
        return;
      }
      const step = act.kind === 'runBinding' ? 'runBinding' : 'refreshNode';
      lastTable.toolbarActions = [
        ...(lastTable.toolbarActions ?? []),
        {
          label: String(node.props.title ?? '操作'),
          targetSection: '',
          chain: [{ kind: step, target: targetKey }, ...(extraChain ?? [])],
          ...danger,
        },
      ];
      return;
    }
    if (!targetKey) {
      warnings.push(
        intl.formatMessage(
          {
            id: 'pages.pageStudio.compiler.warning.buttonModalTargetInvalid',
            defaultMessage: '按钮「{title}」的弹窗目标无效，已忽略',
          },
          { title: String(node.props.title ?? '') },
        ),
      );
      blockers.push(
        intl.formatMessage(
          {
            id: 'pages.pageStudio.compiler.blocker.buttonModalTargetInvalid',
            defaultMessage: '按钮「{title}」的弹窗目标无法解析，已阻断保存：{location}',
          },
          { title: String(node.props.title ?? ''), location: nodeLocation(node) },
        ),
      );
      return;
    }
    const ta: CompiledAction = {
      label: String(node.props.title ?? '操作'),
      targetSection: targetKey,
    };
    // openModal primary-action params (dialog prefill initial values) — the wire supports this field; it was previously dropped
    if (actParams) ta.params = actParams;
    if (node.props.btnStyle === 'danger') ta.danger = true;
    if (extraChain) ta.chain = extraChain;
    lastTable.toolbarActions = [...(lastTable.toolbarActions ?? []), ta];
  };

  walk(tree);
  return { sections, warnings, blockers };
}

function findNode(nodes: PageNode[], id: string): PageNode | undefined {
  for (const n of nodes) {
    if (n.id === id) return n;
    if (n.children) {
      const hit = findNode(n.children, id);
      if (hit) return hit;
    }
  }
  return undefined;
}

/** U8 default value parsing: the editor input is a string — pure
 * numbers/booleans/null keep their JSON types; everything else (including
 * expression-like text) is saved as the original string. */
function parseDefaultValue(raw: unknown): unknown {
  if (typeof raw !== 'string') return raw;
  const t = raw.trim();
  if (t === 'true') return true;
  if (t === 'false') return false;
  if (t === 'null') return null;
  if (/^-?\d+(\.\d+)?$/.test(t)) return Number(t);
  return raw;
}
