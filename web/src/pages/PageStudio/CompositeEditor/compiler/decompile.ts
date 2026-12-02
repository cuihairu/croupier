import { getIntl } from '@umijs/max';
import { nodeId, type PageNode } from '../model';
import { localizedText } from '@/utils/localizedText';
import { pointerToPath } from '@/components/PageRenderer/expression';
import type { SpecSectionLike } from './types';
import { SECTION_KEY_RE } from './types';
import { normalizePaginationProp, normalizeSelectionProp } from './normalize';

// Pure function modules cannot use useIntl: diagnostic text is evaluated via
// getIntl (precedent services/api/bugs.ts);
// load-back node title/label fallbacks (the static-form default title and the
// generic action label literals in code) are edit-tree data,
// not UI text
const intl = getIntl();
// ---------------------------------------------------------------------------
// Load-back editing: CompositeSection -> PageNode tree (the inverse of compilation)
// ---------------------------------------------------------------------------

/**
 * Decompile: sections -> edit tree.
 * - dialog sections -> each one modal (with an fnForm child node)
 * - tab sections (V2) -> aggregated into a tabs container by group (sectionKey
 *   rewritten to the group name for round-trip), page containers aggregated by
 *   tab label, and section nodes placed into the page children
 * - inline sections -> fnTable/fnFields/fnForm
 * - rowActions/toolbarActions.targetSection (dialog key) -> mapped back to modal node ids
 * - onSuccessRefresh (inline key) -> mapped back to the corresponding node id
 * Returns [tree, warnings] (unmappable references degrade to warnings and are dropped).
 */
export function decompileToTree(sections: SpecSectionLike[]): [PageNode[], string[]] {
  const warnings: string[] = [];
  const keyToNodeId = new Map<string, string>();
  const dialogKeyToModalId = new Map<string, string>();
  const titleOf = (sec: SpecSectionLike, fallback: string): string =>
    localizedText(sec.title as Record<string, string> | string | undefined, 'zh-CN', fallback);
  const tabLabelOf = (sec: SpecSectionLike, fallback: string): string =>
    localizedText(sec.tab as Record<string, string> | string | undefined, 'zh-CN', fallback);

  // First pass: create nodes and register mappings
  const nodes: PageNode[] = [];
  const groupToModal = new Map<string, PageNode>();
  const dialogGroupToModalId = new Map<string, string>();
  // V2: tab aggregation (group -> tabs node; within a group, tab label -> page container)
  const groupToTabs = new Map<string, PageNode>();
  const toolbarButtons: { tableId: string; actions: Array<Record<string, unknown>> }[] = [];
  // Param mapping reverse lookup is deferred (page_state key -> upstream node
  // id requires the complete keyToNodeId)
  const pendingAssignments: { raw: SpecSectionLike['inputAssignments']; ownerKey: string }[] = [];

  /** Tab section placement: create the tabs node when the group lacks one
   * (sectionKey rewritten to the group name), create the page when absent
   * (props.title = tab label), and put the node into the page children. */
  const placeIntoTab = (node: PageNode, group: string, tabLabel: string): void => {
    if (!groupToTabs.has(group)) {
      const tabsNode: PageNode = {
        id: nodeId('tabs'),
        type: 'tabs',
        props: SECTION_KEY_RE.test(group) ? { sectionKey: group } : {},
        children: [],
      };
      groupToTabs.set(group, tabsNode);
      nodes.push(tabsNode);
    }
    const tabsNode = groupToTabs.get(group)!;
    let page = (tabsNode.children ?? []).find(
      (p) => String(p.props.title ?? '') === tabLabel && p.type === 'container',
    );
    if (!page) {
      page = { id: nodeId('container'), type: 'container', props: { title: tabLabel, span: 24 } };
      page.children = [node];
      tabsNode.children = [...(tabsNode.children ?? []), page];
      return;
    }
    page.children = [...(page.children ?? []), node];
  };

  /** #94 card section placement: create the card container when the group
   * lacks one (publishAs='card', sectionKey=group rewriting the group name,
   * title=cardTitle), and put the node into children. */
  const cardTitleOf = (sec: SpecSectionLike, fallback: string): string =>
    localizedText(sec.cardTitle as Record<string, string> | string | undefined, 'zh-CN', fallback);
  const groupToCard = new Map<string, PageNode>();
  const placeIntoCard = (node: PageNode, group: string, sec: SpecSectionLike): void => {
    if (!groupToCard.has(group)) {
      const cardNode: PageNode = {
        id: nodeId('container'),
        type: 'container',
        props: {
          publishAs: 'card',
          title: cardTitleOf(sec, group),
          span: 24,
          ...(SECTION_KEY_RE.test(group) ? { sectionKey: group } : {}),
        },
        children: [],
      };
      groupToCard.set(group, cardNode);
      nodes.push(cardNode);
    }
    const cardNode = groupToCard.get(group)!;
    cardNode.children = [...(cardNode.children ?? []), node];
  };

  /** U10 load-back: spec leaf condition -> editor-state prop {expr,op,value}
   * (key+path restored as an expression literal, same as the V5 multi-segment
   * path pattern for param mapping). Nested composite conditions are not
   * produced by the editor — degraded to a warning and dropped (never
   * silently). */
  const conditionPropOf = (sec: SpecSectionLike): Record<string, unknown> | undefined => {
    const c = sec.visibleWhen;
    if (!c) return undefined;
    const key = String(c.key ?? '');
    const path = typeof c.path === 'string' ? c.path : '';
    if ((c.kind !== 'equals' && c.kind !== 'notEquals' && c.kind !== 'exists') || !key || !path) {
      warnings.push(
        intl.formatMessage(
          {
            id: 'pages.pageStudio.compiler.warning.visibleWhenUnmappable',
            defaultMessage: '区块「{key}」的显示条件无法还原为编辑器形态，已丢弃',
          },
          { key: String(sec.key ?? '') },
        ),
      );
      return undefined;
    }
    const segs = pointerToPath(path);
    const dots = segs.map((s) => (typeof s === 'number' ? `[${s}]` : `.${s}`)).join('');
    return {
      expr: `{{${key}${dots}}}`,
      op: c.kind,
      ...(c.kind !== 'exists' ? { value: String(c.value ?? '') } : {}),
    };
  };

  for (const sec of sections) {
    // Static form: restore into a staticForm node (schema from form.jsonSchema)
    if (sec.static === true) {
      const key = String(sec.key ?? '');
      const schema = (sec.form as { jsonSchema?: Record<string, unknown> } | undefined)?.jsonSchema;
      const node: PageNode = {
        id: nodeId('staticForm'),
        type: 'staticForm',
        props: {
          title: titleOf(sec, key || '常量表单'),
          span: Number(sec.span ?? 12) || 12,
          staticSchema: JSON.stringify(schema ?? { type: 'object', properties: {} }, null, 2),
          refreshOn: sec.refreshOn ?? [],
          // U10 conditional display load-back (inline/tab staticForm)
          ...(conditionPropOf(sec) ? { visibleWhen: conditionPropOf(sec) } : {}),
          // Freeze the section key (round-trip stable, U5)
          sectionKey: key,
        },
      };
      if (sec.display === 'tab') {
        placeIntoTab(node, String(sec.group ?? ''), tabLabelOf(sec, key));
      } else if (sec.display === 'card') {
        placeIntoCard(node, String(sec.group ?? ''), sec);
      } else {
        nodes.push(node);
      }
      keyToNodeId.set(key, node.id);
      continue;
    }
    const fid = String(sec.functionId ?? sec.bindingId ?? '');
    const key = String(sec.key ?? fid);
    if (!fid) {
      warnings.push(
        intl.formatMessage({
          id: 'pages.pageStudio.compiler.warning.sectionMissingFunction',
          defaultMessage: '区块缺少函数绑定，已跳过',
        }),
      );
      continue;
    }
    const view = sec.view === 'table' ? 'fnTable' : sec.view === 'fields' ? 'fnFields' : 'fnForm';
    const fnProps: Record<string, unknown> = {
      functionId: fid,
      title: titleOf(sec, fid),
      span: Number(sec.span ?? 24) || 24,
      autoRun: sec.autoRun === true,
      onSuccessRefresh: undefined,
      // U10 conditional display load-back (inline/tab semantics only; the dialog section spec does not carry this field)
      ...(conditionPropOf(sec) ? { visibleWhen: conditionPropOf(sec) } : {}),
      // U9 cascade failure policy load-back (lenient form: non-whitelisted values are not restored)
      ...(sec.cascadePolicy === 'clear' ||
      sec.cascadePolicy === 'keep' ||
      sec.cascadePolicy === 'pause'
        ? { cascadePolicy: sec.cascadePolicy }
        : {}),
      // Freeze the section key (round-trip stable, U5)
      sectionKey: key,
    };
    if (view === 'fnTable') {
      fnProps.columns = Array.isArray(sec.columns)
        ? sec.columns.map(String).filter(Boolean)
        : (sec.table?.columns ?? []).map((c) => String(c.key ?? '')).filter(Boolean);
      fnProps.rowActions = sec.table?.rowActions ?? [];
      if (sec.toolbar) fnProps.toolbar = sec.toolbar; // restored to button nodes in the second pass, then removed
      // Server-side pagination (D3): restored with the same canonical basis as the compile side; not restored when disabled (the editor default is disabled).
      const pagination = normalizePaginationProp(sec.table?.pagination);
      if (pagination) fnProps.pagination = pagination;
      // Row selection (D2 batch target verification): restored with the same
      // canonical basis as the compile side; not restored when not enabled
      // (the editor default is a single-select radio, avoiding stuffing an
      // unenabled object into props).
      const selection = normalizeSelectionProp(sec.table?.selection);
      if (selection) fnProps.selection = selection;
    }
    if (view === 'fnForm') fnProps.display = 'inline';
    if (Array.isArray(sec.inputAssignments) && sec.inputAssignments.length > 0) {
      // Reverse lookup key -> upstream node id uniformly in the second pass (keyToNodeId is complete only then)
      pendingAssignments.push({ raw: sec.inputAssignments, ownerKey: key });
    }

    if (sec.display === 'dialog') {
      const form: PageNode = { id: nodeId(view), type: view, props: fnProps };
      const group = String(sec.group ?? key);
      if (!groupToModal.has(group)) {
        const modal: PageNode = {
          id: nodeId('modal'),
          type: 'modal',
          // Write the group name back as the modal sectionKey: group stays stable on recompile (round-trip)
          props: {
            title: titleOf(sec, fid),
            width: 'medium',
            ...(SECTION_KEY_RE.test(group) ? { sectionKey: group } : {}),
          },
          children: [form],
        };
        groupToModal.set(group, modal);
        dialogGroupToModalId.set(group, modal.id);
        nodes.push(modal);
      } else {
        groupToModal.get(group)!.children!.push(form);
      }
      keyToNodeId.set(key, form.id);
      dialogKeyToModalId.set(key, groupToModal.get(group)!.id);
    } else if (sec.display === 'tab') {
      // V2: tab section -> tabs container (group) -> page container (label) -> section node
      const node: PageNode = { id: nodeId(view), type: view, props: fnProps };
      placeIntoTab(node, String(sec.group ?? ''), tabLabelOf(sec, key));
      keyToNodeId.set(key, node.id);
    } else if (sec.display === 'card') {
      // #94: card section -> card container (publishAs='card') -> section node
      const node: PageNode = { id: nodeId(view), type: view, props: fnProps };
      placeIntoCard(node, String(sec.group ?? key), sec);
      keyToNodeId.set(key, node.id);
    } else {
      const node: PageNode = { id: nodeId(view), type: view, props: fnProps };
      keyToNodeId.set(key, node.id);
      nodes.push(node);
    }
  }

  // Event bindings staged (mapped to node props by key in the second pass)
  const pendingEvents = new Map<string, NonNullable<SpecSectionLike['events']>>();
  for (const sec of sections) {
    if (sec.events?.length) pendingEvents.set(String(sec.key ?? sec.functionId ?? ''), sec.events);
  }

  // Pre-second-pass: refreshOn restoration (spec key -> upstream node id ->
  // props.refreshOnNode).
  // Missing restoration would lose cascade interactions on load-back ->
  // recompile (a hard requirement of lossless round-trip).
  // Dependencies with nodes -> refreshOnNode (node id references); stale
  // dependencies without nodes -> kept in the refreshOn literals (never
  // silently dropped).
  for (const sec of sections) {
    const deps = (sec.refreshOn ?? []).map(String).filter(Boolean);
    if (!deps.length) continue;
    const key = String(sec.key ?? sec.functionId ?? sec.bindingId ?? '');
    const owner = findInNodes(nodes, keyToNodeId.get(key) ?? '');
    if (!owner) continue;
    const nodeIds: string[] = [];
    const literals: string[] = [];
    for (const dep of deps) {
      const depId = keyToNodeId.get(dep);
      if (depId) nodeIds.push(depId);
      else literals.push(dep);
    }
    if (nodeIds.length) {
      const existingNodeDeps = Array.isArray(owner.props.refreshOnNode)
        ? (owner.props.refreshOnNode as unknown[]).map(String)
        : [];
      (owner.props as Record<string, unknown>).refreshOnNode = [
        ...new Set([...existingNodeDeps, ...nodeIds]),
      ];
    }
    if (literals.length) {
      const existingLiterals = Array.isArray(owner.props.refreshOn)
        ? (owner.props.refreshOn as unknown[]).map(String)
        : [];
      (owner.props as Record<string, unknown>).refreshOn = [
        ...new Set([...existingLiterals, ...literals]),
      ];
    }
  }

  // Pre-second-pass: param mapping reverse lookup (page_state key -> upstream
  // node id; not lost on round-trip).
  // V5: multi-segment paths (/data/total, /values/kw, /selectedRow/uid) ->
  // expression literals {{key.path}}; single-segment flat paths stay
  // structured (source section + field).
  for (const pending of pendingAssignments) {
    const owner = findInNodes(nodes, keyToNodeId.get(pending.ownerKey) ?? '');
    if (!owner) continue;
    (owner.props as Record<string, unknown>).inputAssignments = (
      pending.raw as Array<Record<string, unknown>>
    ).map((m) => {
      const sourceKey = String(m.key ?? '');
      const upstreamId = keyToNodeId.get(sourceKey) ?? '';
      if (m.kind !== 'literal' && sourceKey && !upstreamId) {
        warnings.push(
          intl.formatMessage(
            {
              id: 'pages.pageStudio.compiler.warning.mappingSourceMissing',
              defaultMessage: '区块「{ownerKey}」参数映射来源「{sourceKey}」不存在，已保留字面值',
            },
            { ownerKey: pending.ownerKey, sourceKey },
          ),
        );
      }
      const pointer = typeof m.path === 'string' ? m.path : '';
      const segs = pointerToPath(pointer);
      if (m.kind !== 'literal' && segs.length >= 2) {
        const dots = segs.map((s) => (typeof s === 'number' ? `[${s}]` : `.${s}`)).join('');
        return {
          param: String(m.target ?? '').replace(/^\//, ''),
          kind: 'literal' as const,
          value: `{{${sourceKey}${dots}}}`,
          sourceNodeId: '',
          field: undefined,
        };
      }
      return {
        param: String(m.target ?? '').replace(/^\//, ''),
        kind: m.kind,
        sourceNodeId: upstreamId || sourceKey,
        field: pointer.replace(/^\//, '') || undefined,
        value: m.value,
        // U8 default fallback: wire transform default -> editor-state defaultValue (round-trip)
        defaultValue:
          (m.transform as { type?: string; params?: { value?: unknown } } | undefined)?.type ===
          'default'
            ? (m.transform as { params?: { value?: unknown } }).params?.value
            : undefined,
      };
    });
  }

  // Second pass: rebuild references (events/rowActions/toolbar/onSuccessRefresh).
  // Event restoration assigns directly to the owner; rowActions/toolbar
  // recurse over the whole tree —
  // dialog section nodes live inside modal.children, so scanning only the root
  // level would silently lose modal form event
  // bindings (fnForm is the modal's only legal child, i.e. every modal form
  // event would be lost).
  const evProp: Record<string, string> = {
    rowClick: 'onRowClick',
    rowSelected: 'onRowSelected',
    click: 'onClick',
    success: 'onSuccess',
    error: 'onError',
  };
  // Event restoration: spec.event name -> editor event prop name; target = section key -> node id
  for (const [secKey, evs] of pendingEvents) {
    const owner = findInNodes(nodes, keyToNodeId.get(secKey) ?? '');
    if (!owner) continue;
    for (const ev of evs) {
      const propName = evProp[ev.event];
      if (!propName) continue;
      const mapTarget = (t: string) => {
        if (!t) return '';
        const nid = keyToNodeId.get(t) ?? dialogGroupToModalId.get(t) ?? '';
        return nid;
      };
      (owner.props as Record<string, unknown>)[propName] = {
        kind: ev.action.kind,
        target: mapTarget(ev.action.target),
        ...(ev.action.params ? { params: ev.action.params } : {}),
        ...(ev.chain?.length
          ? {
              chain: ev.chain.map((st) => ({
                kind: st.kind,
                target: mapTarget(st.target),
                ...(st.params ? { params: st.params } : {}),
              })),
            }
          : {}),
      };
    }
  }
  // Label extraction: the backend wraps rowActions/toolbar labels in
  // LocalizedText ({"zh-CN": ...}), so load-back must extract the string —
  // passing it through as-is would make recompilation's String(label) produce
  // "[object Object]" (data corruption).
  const labelOf = (raw: unknown, fallback: string): string =>
    localizedText(raw as Record<string, string> | string | undefined, 'zh-CN', fallback);
  // rowActions/toolbar restoration (recursive: includes fnTables inside dialogs)
  const restoreTableNode = (node: PageNode): void => {
    if (node.type === 'fnTable') {
      const ras = (node.props.rowActions as Array<Record<string, unknown>>) ?? [];
      node.props.rowActions = ras
        .map((ra) => {
          const t = String(ra.targetSection ?? '');
          const modalId = dialogKeyToModalId.get(t) ?? dialogGroupToModalId.get(t);
          if (!modalId) {
            warnings.push(
              intl.formatMessage(
                {
                  id: 'pages.pageStudio.compiler.warning.rowActionTargetLost',
                  defaultMessage: '行操作「{label}」的弹窗目标 {target} 无法还原，已丢弃',
                },
                { label: labelOf(ra.label, ''), target: t },
              ),
            );
            return null;
          }
          // V5 round-trip: compiled row.field -> editor expression {{row.field}}
          const params: Record<string, unknown> = {};
          for (const [k, v] of Object.entries(
            (ra.params as Record<string, unknown> | undefined) ?? {},
          )) {
            params[k] = typeof v === 'string' && /^row\.[^.]+$/.test(v) ? `{{${v}}}` : v;
          }
          return {
            ...ra,
            label: labelOf(ra.label, '操作'),
            ...(Object.keys(params).length ? { params } : { params: undefined }),
            targetSection: modalId,
          };
        })
        .filter((x) => x !== null);
      const tas =
        (node.props.toolbar as { actions?: Array<Record<string, unknown>> } | undefined)?.actions ??
        [];
      delete node.props.toolbar;
      if (tas.length) toolbarButtons.push({ tableId: node.id, actions: tas });
    }
    for (const child of node.children ?? []) restoreTableNode(child);
  };
  for (const node of nodes) restoreTableNode(node);
  // onSuccessRefresh (legacy field): by keyToNodeId (dialog form or inline node)
  for (const sec of sections) {
    const key = String(sec.key ?? sec.functionId ?? sec.bindingId ?? '');
    const target = sec.onSuccessRefresh?.[0];
    if (!target) continue;
    // Find the fnForm/inline node corresponding to the key
    const srcId = keyToNodeId.get(key);
    const tgtId = keyToNodeId.get(target);
    if (srcId && tgtId) {
      const srcNode = findInNodes(nodes, srcId);
      if (srcNode) srcNode.props.onSuccessRefresh = { kind: 'refreshNode', target: tgtId };
    } else {
      warnings.push(
        intl.formatMessage(
          {
            id: 'pages.pageStudio.compiler.warning.successRefreshLost',
            defaultMessage: '「成功后刷新」引用 {target} 无法还原，已丢弃',
          },
          { target },
        ),
      );
    }
  }
  // Restore top buttons as standalone button nodes (inserted after the
  // corresponding table — round-trip equivalent).
  // V2: the table may live inside a container/tabs page, so it must be
  // reinserted into its containing children list (previously only the root
  // level was scanned, and buttons of tables inside containers drifted to
  // the end of the page).
  const owningList = (id: string): PageNode[] => {
    const walk = (list: PageNode[]): PageNode[] | undefined => {
      for (const n of list) {
        if (n.id === id) return list;
        if (n.children) {
          const hit = walk(n.children);
          if (hit) return hit;
        }
      }
      return undefined;
    };
    return walk(nodes) ?? nodes;
  };
  for (const { tableId, actions } of toolbarButtons) {
    const list = owningList(tableId);
    let insertAt = list.findIndex((n) => n.id === tableId);
    if (insertAt === -1) insertAt = list.length - 1;
    for (const ta of actions) {
      insertAt += 1;
      const t = String(ta.targetSection ?? '');
      const modalId = t ? (dialogGroupToModalId.get(t) ?? dialogKeyToModalId.get(t)) : undefined;
      const label = labelOf(ta.label, '操作');
      const chain = Array.isArray(ta.chain)
        ? (
            ta.chain as Array<{ kind: string; target: string; params?: Record<string, string> }>
          ).map((c) => ({
            kind: c.kind,
            target: keyToNodeId.get(String(c.target)) ?? String(c.target),
            ...(c.params ? { params: c.params } : {}),
          }))
        : undefined;
      if (t && !modalId) {
        warnings.push(
          intl.formatMessage(
            {
              id: 'pages.pageStudio.compiler.warning.buttonTargetLost',
              defaultMessage: '按钮「{label}」的弹窗目标 {target} 无法还原，已丢弃',
            },
            { label, target: t },
          ),
        );
        continue;
      }
      const btn: PageNode = {
        id: nodeId('button'),
        type: 'button',
        props: {
          title: label,
          btnStyle: ta.danger === true ? 'danger' : 'default',
          span: 6,
          ...(modalId
            ? {
                // Canonical form: targetSection implicitly openModal; params = prefill initial values;
                // chain holds all subsequent steps
                onClick: {
                  kind: 'openModal',
                  target: modalId,
                  ...(ta.params && Object.keys(ta.params as object).length
                    ? { params: ta.params }
                    : {}),
                  ...(chain ? { chain } : {}),
                },
              }
            : chain
              ? {
                  onClick: {
                    kind: chain[0].kind,
                    target: chain[0].target,
                    ...(chain[0].params ? { params: chain[0].params } : {}),
                    ...(chain.length > 1 ? { chain: chain.slice(1) } : {}),
                  },
                }
              : {}),
        },
      };
      list.splice(insertAt, 0, btn);
    }
  }
  return [nodes, warnings];
}

function findInNodes(nodes: PageNode[], id: string): PageNode | undefined {
  for (const n of nodes) {
    if (n.id === id) return n;
    if (n.children) {
      const hit = findInNodes(n.children, id);
      if (hit) return hit;
    }
  }
  return undefined;
}
