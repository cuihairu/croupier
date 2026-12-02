import React, { useCallback, useMemo, useRef, useState } from 'react';
import { Alert, App, Button, Card, Col, Input, Row, Space, Tabs, Tooltip, Typography } from 'antd';
import { AppstoreOutlined, ArrowLeftOutlined, EyeOutlined, SaveOutlined } from '@ant-design/icons';
import { FormattedMessage, history, request, useIntl, useSearchParams } from '@umijs/max';
import { subscribeScope } from '@/stores/scope';
import { PageContainer } from '@ant-design/pro-components';
import {
  DndContext,
  DragOverlay,
  PointerSensor,
  closestCenter,
  useSensor,
  useSensors,
} from '@dnd-kit/core';
import { sortableKeyboardCoordinates } from '@dnd-kit/sortable';
import { KeyboardSensor } from '@dnd-kit/core';
import { SortableList } from '@/components/SortableList';
import Canvas, { CanvasNode, ModalPlaceholder } from './Canvas';
import SaveComponentModal from './SaveComponentModal';
import InsertTemplateModal from './InsertTemplateModal';
import OutlinePanel from './OutlinePanel';
import DataPanel from './DataPanel';
import PreviewPane from './PreviewPane';
import { compileTree, decompileToTree, type SpecSectionLike } from './compiler';
import { scanParamCandidates, type ParamCandidate } from './types';
import { extractErrorMessage } from '@/utils/errors';
import { collectFormValidationIssues } from '@/utils/formValidation';
import {
  duplicateNode as duplicateTree,
  findInsertedSubtree,
  moveNode,
  replaceSubtree,
} from './model';
import ComponentPanel, { type AddFnEvent } from './ComponentPanel';
import TemplateQuickStart from './TemplateQuickStart';
import ComponentLibrary, {
  reconnectTemplateRefs,
  type ComponentTemplateDTO,
  type DanglingTemplateRef,
} from './ComponentLibrary';
import DanglingRefsModal from './DanglingRefsModal';
import PropsPanel from './PropsPanel';
import BindingDrawer, { decideBindOutcome } from './BindingDrawer';
import { registerBuiltinComponents } from './components/builtin';
import { scaffoldProps } from './registry';
import { useCanvasDnd } from './useCanvasDnd';
import { listDescriptors, type FunctionDescriptor } from '@/services/api/functions';
import {
  countNodes,
  findNode,
  insertNode,
  nodeId,
  removeNode,
  scaffoldTabsNode,
  updateProps,
  type PageNode,
} from './model';
import { assignVarNames, collectVarNames, renameVariable } from './varname';
import { localizedText } from '@/utils/localizedText';
import { computeStaleTemplateNames } from './templateFreshness';
import type { ComponentTemplateUsage } from '@/types/dashboard';
import { useEditorHistory } from './useEditorHistory';

const { Text } = Typography;

registerBuiltinComponents();

/**
 * Composite page editor V3 (componentized): left = component panel/outline
 * Tabs, center = canvas (component tree), right = props panel (rjsf
 * schema-driven), top bar = pageKey/preview toggle/save.
 * Page state is a PageNode component tree; on save it compiles into a
 * CompositePageSpec (P4).
 */
export default function CompositeEditorPage() {
  const { message, modal } = App.useApp();
  const intl = useIntl();
  // useIntl returns a new reference on every render under the test mock;
  // putting it into useCallback/effect dependencies would re-trigger the
  // load-back effect repeatedly; text inside callbacks uniformly goes through
  // intlRef (synchronously written back during render).
  const intlRef = useRef(intl);
  intlRef.current = intl;
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const selectedIdRef = useRef<string | null>(null);
  selectedIdRef.current = selectedId;
  /** Shift multi-select set (for batch deletion). */
  const [multiIds, setMultiIds] = useState<Set<string>>(new Set());
  const [saveModalState, setSaveModalState] = useState<null | {
    fnIds: string[];
    selectedNodes: PageNode[];
    /** Param candidates (U6): whitelist prop scan results. */
    paramCandidates: ParamCandidate[];
  }>(null);
  /** Quick configuration for dragging in a parameterized template (U6). */
  // Parameterized template pending insertion (template + drag drop position:
  // inserted at the drop position after params are confirmed, without losing
  // the drop position)
  const [insertTpl, setInsertTpl] = useState<{ tpl: ComponentTemplateDTO; overId: string } | null>(
    null,
  );
  /** U7: dangling references across template boundaries detected during template instantiation (the data source for the reconnect Modal). */
  const [danglingRefs, setDanglingRefs] = useState<DanglingTemplateRef[]>([]);
  const [pageKey, setPageKey] = useState('');
  const [keyTouched, setKeyTouched] = useState(false);
  const [mode, setMode] = useState<'edit' | 'preview'>('edit');
  const [leftTab, setLeftTab] = useState('components');
  /** In-modal editing (breadcrumb): the id of the currently entered modal node. */
  const [editingModalId, setEditingModalId] = useState<string | null>(null);
  /** Empty-canvas start mode: false = template guide (default), true = blank whiteboard (drop into the root drop zone). */
  const [startBlank, setStartBlank] = useState(false);
  /** Page-level template snapshot (U11): records key+digest on
   * instantiation, submitted together with sections on save; compared
   * against the template library's current digest when opening an old page,
   * and a mismatch warns of a new version (no automatic sync). */
  const [tplUsage, setTplUsage] = useState<ComponentTemplateUsage[]>([]);
  /** Display names of templates whose digest differs from the snapshot (determined by comparison when opening the page). */
  const [staleTplNames, setStaleTplNames] = useState<string[]>([]);
  const recordTemplateUse = useCallback((tpl: ComponentTemplateDTO) => {
    if (!tpl.key) return;
    setTplUsage((prev) =>
      prev.some((u) => u.key === tpl.key)
        ? prev
        : [...prev, { key: tpl.key, digest: tpl.digest ?? '' }],
    );
  }, []);
  /** Compares the page snapshot against the template library's current digest
   * (gate logic in computeStaleTemplateNames); fetch failures are silent — the
   * reminder is value-added information and must not block editing. */
  const checkTemplateFreshness = useCallback(async (usage: ComponentTemplateUsage[]) => {
    if (usage.length === 0) return;
    try {
      const resp = (await request('/api/v1/component-templates', {
        skipErrorHandler: true,
      })) as { items?: ComponentTemplateDTO[] } | ComponentTemplateDTO[];
      const items = Array.isArray(resp) ? resp : (resp?.items ?? []);
      setStaleTplNames(computeStaleTemplateNames(usage, items));
    } catch {
      // The reminder is value-added information and must not block editing
    }
  }, []);
  // Tree history (undo/redo 50 steps + the unified tree write entry setTree); selection clearing is injected via setters
  const { tree, setTree, treeRef, undo, redo, past, future } = useEditorHistory({
    setSelectedId,
    setMultiIds,
    setEditingModalId,
  });
  const [searchParams] = useSearchParams();
  const loadKey = searchParams.get('pageKey');

  // Template library "create composite component" entry (?createComponent=1): one-time guidance for the compose -> save-as-component path
  React.useEffect(() => {
    if (searchParams.get('createComponent') !== '1') return;
    message.info(
      intlRef.current.formatMessage({
        id: 'pages.pageStudio.editor.component.createGuidance',
        defaultMessage:
          '拖入组件自由组合 → 框选节点（Shift+点击）→ 顶栏「保存为组件」即存为可复用模板',
      }),
    );
    // Fire once and close out: clear the query to avoid repeating the prompt on refresh/back navigation
    const rest = new URLSearchParams(searchParams);
    rest.delete('createComponent');
    const qs = rest.toString();
    history.replace({ pathname: window.location.pathname, search: qs ? `?${qs}` : '' });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const fnById = useRef(new Map<string, FunctionDescriptor>());
  const [allFns, setAllFns] = useState<FunctionDescriptor[]>([]);
  const canvasRef = useRef<HTMLDivElement>(null);
  // T9 in-editor binding drawer: opened by the props panel's unbound "bind" action; null = closed
  const [bindingFn, setBindingFn] = useState<FunctionDescriptor | null>(null);

  // Full function list (for the props panel rebinding dropdown); reloaded automatically on scope switch
  const [fnReload, setFnReload] = useState(0);
  React.useEffect(() => {
    listDescriptors()
      .then((fns) => {
        setAllFns(fns);
        for (const f of fns) fnById.current.set(f.id, f);
      })
      .catch(() => undefined);
  }, [fnReload]);
  React.useEffect(() => subscribeScope(() => setFnReload((k) => k + 1)), []);

  // Load-back editing: ?pageKey= with an existing composite page -> decompile into a tree (save after edits = upsert under the same proposalKey)
  React.useEffect(() => {
    if (!loadKey || tree.length > 0) return;
    let cancelled = false;
    void (async () => {
      const fetchers: Array<
        () => Promise<
          | { sections?: SpecSectionLike[]; componentTemplates?: ComponentTemplateUsage[] }
          | undefined
        >
      > = [
        async () => {
          const resp = (await request(
            `/api/v1/proposals/${encodeURIComponent(`composite--${loadKey}`)}`,
            {
              skipErrorHandler: true,
            },
          )) as {
            pageSpec?: {
              composite?: { sections?: SpecSectionLike[] };
              componentTemplates?: ComponentTemplateUsage[];
            };
          };
          return resp?.pageSpec?.composite
            ? {
                sections: resp.pageSpec.composite.sections,
                componentTemplates: resp.pageSpec.componentTemplates,
              }
            : undefined;
        },
        async () => {
          const resp = (await request(`/api/v1/proposals/${encodeURIComponent(loadKey)}`, {
            skipErrorHandler: true,
          })) as {
            pageSpec?: {
              composite?: { sections?: SpecSectionLike[] };
              componentTemplates?: ComponentTemplateUsage[];
            };
          };
          return resp?.pageSpec?.composite
            ? {
                sections: resp.pageSpec.composite.sections,
                componentTemplates: resp.pageSpec.componentTemplates,
              }
            : undefined;
        },
        async () => {
          // draft/published page (when no proposal exists): GET /versioning/pages/:pageKey
          const resp = (await request(`/api/v1/versioning/pages/${encodeURIComponent(loadKey)}`, {
            skipErrorHandler: true,
          })) as Record<string, unknown>;
          const spec = (resp?.pageSpec ?? resp?.spec ?? resp) as
            | {
                composite?: { sections?: SpecSectionLike[] };
                componentTemplates?: ComponentTemplateUsage[];
              }
            | undefined;
          return spec?.composite
            ? { sections: spec.composite.sections, componentTemplates: spec.componentTemplates }
            : undefined;
        },
      ];
      for (const fetchSpec of fetchers) {
        try {
          const loaded = await fetchSpec();
          const sections = loaded?.sections;
          if (!sections?.length) continue;
          // Race protection: the user already started editing during the
          // request (tree has nodes / cancelled) -> abandon the load-back
          // overwrite
          if (cancelled || treeRef.current.length > 0) return;
          const [nodes, warnings] = decompileToTree(sections);
          // Function contract registration (fnById for the canvas/props panel)
          setTree(nodes);
          setPageKey(loadKey);
          setKeyTouched(true);
          // U11: restore the template snapshot and compare against the template library's current digest (a mismatch warns of a new version)
          const usage = loaded?.componentTemplates ?? [];
          setTplUsage(usage);
          if (!cancelled) void checkTemplateFreshness(usage);
          if (warnings.length)
            message.warning(
              intlRef.current.formatMessage(
                {
                  id: 'pages.pageStudio.editor.loadback.warnings',
                  defaultMessage: '回读警告：{warnings}',
                },
                { warnings: warnings.join('；') },
              ),
            );
          message.success(
            intlRef.current.formatMessage(
              {
                id: 'pages.pageStudio.editor.loadback.success',
                defaultMessage: '已载入页面 {pageKey}（{sections} 个区块）',
              },
              { pageKey: loadKey, sections: sections.length },
            ),
          );
          return;
        } catch {
          // Try the next data source
        }
      }
      if (!cancelled)
        message.warning(
          intlRef.current.formatMessage(
            {
              id: 'pages.pageStudio.editor.loadback.notFound',
              defaultMessage: '未找到页面 {pageKey} 的提案/草稿/发布 spec',
            },
            { pageKey: loadKey },
          ),
        );
    })();
    return () => {
      cancelled = true;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [loadKey, fnReload]);
  const [, forceFn] = useState(0);
  const registerFn = useCallback((fn: FunctionDescriptor) => {
    fnById.current.set(fn.id, fn);
    forceFn((n) => n + 1);
  }, []);

  const selected = useMemo(() => findNode(tree, selectedId ?? ''), [tree, selectedId]);
  const editingModal = useMemo(
    () => (editingModalId ? (tree.find((n) => n.id === editingModalId) ?? null) : null),
    [tree, editingModalId],
  );
  /** The node list currently rendered by the canvas: modal level = its children; page level = the full tree. */
  const canvasNodes = editingModal ? (editingModal.children ?? []) : tree;

  /** Function -> component node (scaffold instantiates by contract, drag-in yields a skeleton amis-style). */
  /** Put child nodes into the container (modal children); V5: a semantic variable name is assigned when it lands in the tree. */
  const addChild = useCallback(
    (parentId: string, node: PageNode) => {
      setTree((prev) => {
        const [named] = assignVarNames([node], collectVarNames(prev));
        return insertNode(prev, named, parentId);
      });
      setSelectedId(node.id);
    },
    [setTree],
  );

  const addFunction = useCallback(
    (e: AddFnEvent) => {
      registerFn(e.fn);
      const node: PageNode = {
        id: nodeId(e.componentType),
        type: e.componentType,
        props: scaffoldProps(e.componentType, e.fn),
      };
      if (editingModalId) {
        if (node.type !== 'fnForm') {
          message.warning(
            intlRef.current.formatMessage({
              id: 'pages.pageStudio.editor.modal.fnFormOnly',
              defaultMessage: '弹窗内只能放函数表单（V1）',
            }),
          );
          return;
        }
        addChild(editingModalId, node);
        return;
      }
      setTree((prev) => {
        const [named] = assignVarNames([node], collectVarNames(prev));
        return [...prev, named];
      });
      setSelectedId(node.id);
    },
    [registerFn, editingModalId, addChild, message, setTree],
  );

  /** Basic component -> node (V5: a variable name is likewise assigned — usable as an action target and in the completion list).
   * tabs come with 2 empty tabs built in (scaffoldProps only produces props; the tab subtrees are completed at the node construction layer). */
  const addBasic = useCallback(
    (type: 'button' | 'modal' | 'container' | 'tabs' | 'text') => {
      const node: PageNode =
        type === 'tabs'
          ? scaffoldTabsNode()
          : { id: nodeId(type), type, props: scaffoldProps(type) };
      if (editingModalId) {
        message.warning(
          intlRef.current.formatMessage({
            id: 'pages.pageStudio.editor.modal.basicNotSupported',
            defaultMessage: '弹窗内只能放函数表单（V1）——返回页面级再添加',
          }),
        );
        return;
      }
      setTree((prev) => {
        const [named] = assignVarNames([node], collectVarNames(prev));
        return [...prev, named];
      });
      setSelectedId(node.id);
    },
    [editingModalId, message, setTree],
  );

  // pageKey auto-derivation (the function id resource segment)
  const derivedKey = useMemo(
    () =>
      tree
        .map((n) => String(n.props.functionId ?? ''))
        .filter(Boolean)
        .map((fid) => fid.split('.')[0])
        .filter(Boolean)
        .filter((v, i, a) => a.indexOf(v) === i)
        .join('-'),
    [tree],
  );
  React.useEffect(() => {
    if (!keyTouched) setPageKey((prev) => (prev === derivedKey ? prev : derivedKey));
  }, [derivedKey, keyTouched]);

  const [saving, setSaving] = useState(false);
  const save = useCallback(async () => {
    const key = pageKey.trim();
    if (!key) {
      message.warning(
        intlRef.current.formatMessage({
          id: 'pages.pageStudio.editor.save.keyRequired',
          defaultMessage: '请填写页面 Key',
        }),
      );
      return;
    }
    const { sections, warnings, blockers } = compileTree(tree);
    if (blockers.length > 0) {
      message.error(
        intlRef.current.formatMessage(
          {
            id: 'pages.pageStudio.editor.save.compileBlocked',
            defaultMessage: '存在无法无损发布的内容，已阻止保存：{blockers}',
          },
          { blockers: blockers.join('\n') },
        ),
      );
      return;
    }
    // SUI-021: forms carried in the compile output (the current editor only
    // emits form.jsonSchema; fields/groups are derived server-side by
    // default) also go through pre-save validation, so extending the config
    // requires no changes to this call site.
    const formIssues = collectFormValidationIssues({ type: 'composite', composite: { sections } });
    if (formIssues.length > 0) {
      message.error(formIssues.map((issue) => `${issue.field}: ${issue.message}`).join('\n'));
      return;
    }
    setSaving(true);
    try {
      const resp = (await request('/api/v1/versioning/pages/composite', {
        method: 'POST',
        data: {
          pageKey: key,
          sections,
          // U11 template snapshot: merged in on save (the basis for the "templates in use have a new version" comparison on load-back)
          ...(tplUsage.length > 0 ? { componentTemplates: tplUsage } : {}),
        },
      })) as { proposalKey?: unknown; published?: boolean; publishError?: unknown };
      // Publish tiering (T10) three-state feedback: under the auto policy the
      // server may have published directly (published) or the auto-publish
      // was rejected (publishError, the proposal is retained for a manual
      // retry); the default state is still entering the inbox.
      const fmt = intlRef.current.formatMessage;
      const proposalKeyText = String(resp?.proposalKey ?? '');
      const warningsPrefix = warnings.length
        ? fmt(
            {
              id: 'pages.pageStudio.editor.save.compileWarnings',
              defaultMessage: '编译警告：{warnings}。',
            },
            { warnings: warnings.join('；') },
          )
        : '';
      let title: string;
      let content: string;
      if (resp?.published === true) {
        title = fmt({
          id: 'pages.pageStudio.editor.save.published',
          defaultMessage: '页面已发布',
        });
        content =
          warningsPrefix +
          fmt(
            {
              id: 'pages.pageStudio.editor.save.publishedContent',
              defaultMessage:
                '提案 {proposalKey} 已自动发布生效（当前环境为保存即发布策略），无需人工接受。',
            },
            { proposalKey: proposalKeyText },
          );
      } else if (resp?.published === false && resp?.publishError) {
        title = fmt({
          id: 'pages.pageStudio.editor.save.autoPublishFailed',
          defaultMessage: '提案已创建，自动发布失败',
        });
        content =
          warningsPrefix +
          fmt(
            {
              id: 'pages.pageStudio.editor.save.autoPublishFailedContent',
              defaultMessage:
                '提案 {proposalKey} 已保留在收件箱；自动发布未完成：{reason}。可在提案收件箱人工接受发布重试。',
            },
            { proposalKey: proposalKeyText, reason: String(resp.publishError) },
          );
      } else {
        title = fmt({
          id: 'pages.pageStudio.editor.save.proposalCreated',
          defaultMessage: '提案已创建',
        });
        content =
          warningsPrefix +
          fmt(
            {
              id: 'pages.pageStudio.editor.save.proposalCreatedContent',
              defaultMessage: '提案 {proposalKey} 已进入提案收件箱，接受并发布后生效。',
            },
            { proposalKey: proposalKeyText },
          );
      }
      modal.success({
        title,
        content,
        onOk: () => {
          setSaving(false);
          history.push('/functions/pages');
        },
        onCancel: () => setSaving(false),
      });
    } catch (err) {
      message.error(
        extractErrorMessage(
          err,
          intlRef.current.formatMessage({
            id: 'pages.pageStudio.editor.save.failed',
            defaultMessage: '创建提案失败',
          }),
        ),
      );
      setSaving(false);
    }
  }, [pageKey, tree, tplUsage, message, modal]);

  const patchProps = useCallback(
    (patch: Record<string, unknown>) => {
      if (!selectedId) return;
      // Rebound function: re-scaffold (columns/fields/interactions follow the new function)
      if (typeof patch.functionId === 'string') {
        const node = findNode(tree, selectedId);
        if (node && patch.functionId !== node.props.functionId) {
          const fn = fnById.current.get(patch.functionId);
          setTree((prev) =>
            updateProps(prev, selectedId, {
              ...scaffoldProps(node.type, fn),
              functionId: patch.functionId,
            }),
          );
          return;
        }
      }
      setTree((prev) => updateProps(prev, selectedId, patch));
    },
    [selectedId, setTree, tree],
  );

  /** T9 binding drawer save success: re-fetch contracts (a same-name binding
   * flips bound in place -> the props panel's unbound hint and the component
   * panel Tag disappear); a different name (the bound contract lands under a
   * runtime function, the unbound row remains) -> guide switching the
   * component to the bound function (rebind scaffold). */
  const handleBindingSaved = useCallback(
    async (boundFunctionId: string) => {
      // Fetch once synchronously first to fill fnById: scaffoldProps gets the new function when the switch is confirmed
      try {
        const fns = await listDescriptors();
        setAllFns(fns);
        for (const f of fns) fnById.current.set(f.id, f);
      } catch {
        /* A refresh failure does not block the switch guidance (the fnReload chain retries later) */
      }
      setFnReload((k) => k + 1); // Trigger the existing refresh chain (the load-back effect has a tree>0 guard)
      // Read selectedId from ref (not closure) to avoid stale value when user
      // switches canvas selection between drawer open and confirm click.
      const currentSelectedId = selectedIdRef.current;
      if (
        decideBindOutcome(bindingFn?.id, boundFunctionId) !== 'swap' ||
        !bindingFn ||
        !currentSelectedId
      ) {
        return;
      }
      const unboundId = bindingFn.id;
      modal.confirm({
        title: intl.formatMessage({
          id: 'pages.pageStudio.editor.binding.swapTitle',
          defaultMessage: '切换到已绑定函数？',
        }),
        content: intl.formatMessage(
          {
            id: 'pages.pageStudio.editor.binding.swapContent',
            defaultMessage:
              '绑定函数「{fn}」与组件当前函数「{unbound}」不同名：bound 契约已建在运行时函数名下，组件不切换则执行仍被阻断。是否切换？列/字段/映射将按新函数重建。',
          },
          { fn: boundFunctionId, unbound: unboundId },
        ),
        okText: intl.formatMessage({
          id: 'pages.pageStudio.editor.binding.swapOk',
          defaultMessage: '切换组件函数',
        }),
        cancelText: intl.formatMessage({
          id: 'pages.pageStudio.editor.binding.swapCancel',
          defaultMessage: '暂不切换',
        }),
        onOk: () => patchProps({ functionId: boundFunctionId }),
      });
    },
    [bindingFn, patchProps, setFnReload, modal, intl],
  );

  // ---- Drag & drop (T2.2/T2.3): panel->canvas insertion / in-canvas reorder / modal tucking ----
  const editingModalRef = useRef<string | null>(null);
  editingModalRef.current = editingModalId;
  const {
    dragItem,
    overNodeId,
    setOverNodeId,
    handleDragStart,
    handleDragEnd,
    applyTemplateInsert,
  } = useCanvasDnd({
    treeRef,
    editingModalRef,
    allFns,
    addChild,
    registerFn,
    setTree,
    setSelectedId,
    setInsertTpl,
    onTemplateUsed: recordTemplateUse,
    onDanglingRefs: setDanglingRefs,
  });

  /** V5 variable rename: synchronously rewrites all expressions/bare
   * references in the tree (§3.2).
   * Conflicts/invalid names are validated by PropsPanel first; renameVariable
   * here is a second line of defense. */
  const renameVarOfSelected = useCallback(
    (newName: string) => {
      if (!selectedId) return;
      setTree((prev) => {
        const node = findNode(prev, selectedId);
        const oldName =
          typeof node?.props.sectionKey === 'string' ? node.props.sectionKey.trim() : '';
        if (!oldName) return prev;
        return renameVariable(prev, oldName, newName);
      });
    },
    [selectedId, setTree],
  );

  const sensors = useSensors(
    useSensor(PointerSensor, { activationConstraint: { distance: 4 } }),
    useSensor(KeyboardSensor, { coordinateGetter: sortableKeyboardCoordinates }),
  );

  /** Duplicate node: the copy does not inherit variable names (clone strips
   * them); semantic renaming re-derives them when the copy lands in the tree,
   * avoiding same-name badges on the canvas and later rename conflicts. */
  /** Duplicate node: the copy does not inherit variable names (clone strips
   * them); only the copy's subtree is re-named semantically — the original
   * node and its references are untouched. */
  const duplicateNode = useCallback(
    (id: string) => {
      setTree((prev) => {
        const next = duplicateTree(prev, id);
        if (next === prev) return prev;
        const copy = findInsertedSubtree(prev, next);
        if (!copy) return next;
        const [named] = assignVarNames([copy], collectVarNames(prev));
        return replaceSubtree(next, named);
      });
    },
    [setTree],
  );

  const patchSpan = useCallback(
    (id: string, span: number) => {
      setTree((prev) => updateProps(prev, id, { span }));
    },
    [setTree],
  );

  /** Move up/down within the current canvas list (context menu). */
  const moveWithin = useCallback(
    (list: PageNode[], id: string, dir: -1 | 1) => {
      const idx = list.findIndex((n) => n.id === id);
      if (idx === -1) return;
      setTree(() => moveNode(list, id, idx + dir));
    },
    [setTree],
  );

  /** Inline-create a modal for a button action: build a modal (holding the fn form) -> bind the current button's onClick. */
  const createModalForButton = useCallback(
    (fn: FunctionDescriptor) => {
      if (!selectedId) return;
      registerFn(fn);
      const form: PageNode = {
        id: nodeId('fnForm'),
        type: 'fnForm',
        props: scaffoldProps('fnForm', fn),
      };
      const modal: PageNode = {
        id: nodeId('modal'),
        type: 'modal',
        props: { title: localizedText(fn.summary, 'zh-CN', fn.id), width: 'medium' },
        children: [form],
      };
      setTree((prev) => {
        const [named] = assignVarNames([modal], collectVarNames(prev));
        return [...prev, named];
      });
      setTree((prev) =>
        updateProps(prev, selectedId, { onClick: { kind: 'openModal', target: modal.id } }),
      );
      message.success(
        intlRef.current.formatMessage(
          {
            id: 'pages.pageStudio.editor.action.modalCreated',
            defaultMessage: '弹窗已创建并绑定（{fnId}）——可双击弹窗卡片编辑内部',
          },
          { fnId: fn.id },
        ),
      );
    },
    [selectedId, registerFn, message, setTree],
  );

  /** Save multi-selected nodes as a component template (V4: user-defined components).
   * Supports naming/description/category; nodes at any level (including
   * subtrees nested inside modals/containers) can be saved.
   * ids may be passed explicitly (right-click single-node save/panel entry);
   * defaults to the current multi-select set. */
  const saveSelectionAsComponent = useCallback(
    async (ids?: Set<string>) => {
      const selection = ids ?? multiIds;
      if (selection.size < 1) {
        message.warning(
          intlRef.current.formatMessage({
            id: 'pages.pageStudio.editor.component.selectionRequired',
            defaultMessage: '请先选中至少一个组件',
          }),
        );
        return;
      }
      // Any level: look up by subtree first (nested nodes), fall back to root level if not found
      const selectedNodes = Array.from(selection)
        .map((id) => findNode(tree, id))
        .filter((n): n is PageNode => n !== null);
      if (selectedNodes.length === 0) {
        message.warning(
          intlRef.current.formatMessage({
            id: 'pages.pageStudio.editor.component.selectionMissing',
            defaultMessage: '选中的组件不存在',
          }),
        );
        return;
      }
      const fnIds: string[] = [];
      const collectFns = (nodes: PageNode[]) => {
        for (const n of nodes) {
          const fid = String(n.props.functionId ?? '');
          if (fid && !fnIds.includes(fid)) fnIds.push(fid);
          if (n.children) collectFns(n.children);
        }
      };
      collectFns(selectedNodes);

      setSaveModalState({
        fnIds,
        selectedNodes,
        paramCandidates: scanParamCandidates(selectedNodes),
      });
    },
    [multiIds, tree, message],
  );

  /** Right-click "save as component": if the multi-select set contains this node, save the whole set; otherwise save the single-node subtree. */
  const saveNodeAsComponent = useCallback(
    (id: string) => {
      const ids = multiIds.size > 1 && multiIds.has(id) ? multiIds : new Set([id]);
      void saveSelectionAsComponent(ids);
    },
    [multiIds, saveSelectionAsComponent],
  );

  /** Component library panel "create from canvas selection": with no selection, show a teaching hint first; with a selection, open the save modal directly. */
  const handleCreateFromCanvas = useCallback(() => {
    if (multiIds.size === 0) {
      message.info(
        intlRef.current.formatMessage({
          id: 'pages.pageStudio.editor.library.createHint',
          defaultMessage: '先在画布 Shift+点击 多选节点，再保存为组件',
        }),
      );
      return;
    }
    void saveSelectionAsComponent();
  }, [multiIds, message, saveSelectionAsComponent]);

  const deleteNode = useCallback(
    (id: string) => {
      setTree((prev) => removeNode(prev, id)[0]);
      setSelectedId((cur) => (cur === id ? null : cur));
      // Remove it from the multi-select set in sync (to prevent dangling id leftovers)
      setMultiIds((prev) => {
        if (!prev.has(id)) return prev;
        const next = new Set(prev);
        next.delete(id);
        return next;
      });
      // Deleting the modal currently being edited internally -> exit in-modal editing state
      setEditingModalId((cur) => (cur === id ? null : cur));
    },
    [setTree],
  );

  const preview = mode === 'preview';

  return (
    <PageContainer
      header={{
        title: intl.formatMessage({
          id: 'pages.pageStudio.editor.title',
          defaultMessage: '组合页编辑器',
        }),
        onBack: () => history.push('/functions/pages'),
        backIcon: <ArrowLeftOutlined />,
        extra: [
          <Button
            key="undo"
            disabled={preview || past.length === 0}
            onClick={undo}
            title={intl.formatMessage({
              id: 'pages.pageStudio.editor.undo.tooltip',
              defaultMessage: '撤销 (Ctrl+Z)',
            })}
          >
            ↩
          </Button>,
          <Button
            key="redo"
            disabled={preview || future.length === 0}
            onClick={redo}
            title={intl.formatMessage({
              id: 'pages.pageStudio.editor.redo.tooltip',
              defaultMessage: '重做 (Ctrl+Shift+Z)',
            })}
          >
            ↪
          </Button>,
          <Button
            key="mode"
            type={preview ? 'primary' : 'default'}
            icon={<EyeOutlined />}
            onClick={() => setMode(preview ? 'edit' : 'preview')}
          >
            {preview
              ? intl.formatMessage({
                  id: 'pages.pageStudio.editor.preview.exit',
                  defaultMessage: '退出预览',
                })
              : intl.formatMessage({
                  id: 'pages.pageStudio.editor.preview.enter',
                  defaultMessage: '预览',
                })}
          </Button>,
          multiIds.size > 0 && (
            <Button
              key="save-component"
              icon={<AppstoreOutlined />}
              onClick={() => void saveSelectionAsComponent()}
            >
              <FormattedMessage
                id="pages.pageStudio.editor.saveComponent.button"
                defaultMessage="保存为组件（{count}）"
                values={{ count: multiIds.size }}
              />
            </Button>
          ),
          multiIds.size === 0 && (
            <Tooltip
              key="save-component-idle"
              title={
                <FormattedMessage
                  id="pages.pageStudio.editor.saveComponent.hint"
                  defaultMessage="Shift+点击 多选画布节点后，可保存为可复用组件模板"
                />
              }
            >
              {/* A native disabled button does not dispatch mouse events; wrap it in a span to carry the hover (the official antd pattern) */}
              <span>
                <Button icon={<AppstoreOutlined />} disabled>
                  <FormattedMessage
                    id="pages.pageStudio.editor.saveComponent.buttonIdle"
                    defaultMessage="保存为组件"
                  />
                </Button>
              </span>
            </Tooltip>
          ),
          multiIds.size > 1 && (
            <Button
              key="batch-del"
              danger
              onClick={() => {
                setTree((prev) => {
                  let next = prev;
                  for (const id of multiIds) next = removeNode(next, id)[0];
                  return next;
                });
                setMultiIds(new Set());
                setSelectedId(null);
                // Batch deletion includes the modal being edited -> exit in-modal editing state (preventing a dangling editingModalId)
                setEditingModalId((cur) => (cur && multiIds.has(cur) ? null : cur));
              }}
            >
              <FormattedMessage
                id="pages.pageStudio.editor.deleteSelected.button"
                defaultMessage="删除所选（{count}）"
                values={{ count: multiIds.size }}
              />
            </Button>
          ),
          <Button
            key="save"
            type="primary"
            icon={<SaveOutlined />}
            loading={saving}
            disabled={preview}
            onClick={() => void save()}
          >
            <FormattedMessage
              id="pages.pageStudio.editor.save.button"
              defaultMessage="保存为提案"
            />
          </Button>,
        ],
      }}
    >
      {staleTplNames.length > 0 && (
        <Alert
          type="warning"
          showIcon
          style={{ marginBottom: 8 }}
          title={intl.formatMessage({
            id: 'pages.pageStudio.editor.templateStale.title',
            defaultMessage: '所用模板有新版本',
          })}
          description={intl.formatMessage(
            {
              id: 'pages.pageStudio.editor.templateStale.desc',
              defaultMessage:
                '以下模板在本页面创建后已更新：{names}。页面保持当前配置不受影响；如需新版内容，请重新拖入模板（不会自动同步）。',
            },
            { names: staleTplNames.join('、') },
          )}
        />
      )}
      <Space wrap style={{ marginBottom: 12 }}>
        <Text type="secondary" style={{ fontSize: 10 }}>
          v3.2.1
        </Text>
        <Text strong>
          <FormattedMessage id="pages.pageStudio.editor.pageKey.label" defaultMessage="页面 Key" />
        </Text>
        <Input
          placeholder={intl.formatMessage({
            id: 'pages.pageStudio.editor.pageKey.placeholder',
            defaultMessage: '按组件自动生成，可修改',
          })}
          value={pageKey}
          onChange={(e) => {
            setKeyTouched(true);
            setPageKey(e.target.value);
          }}
          style={{ width: 320 }}
        />
        <Text type="secondary">
          {intl.formatMessage(
            { id: 'pages.pageStudio.editor.nodeCount', defaultMessage: '{count} 个组件' },
            { count: countNodes(tree) },
          )}
        </Text>
      </Space>

      <DndContext
        sensors={sensors}
        collisionDetection={closestCenter}
        onDragStart={handleDragStart}
        onDragOver={(e) => setOverNodeId(e.over ? String(e.over.id) : null)}
        onDragEnd={(e) => {
          setOverNodeId(null);
          handleDragEnd(e);
        }}
      >
        <Row gutter={12} wrap={false}>
          {/* Left: component panel / outline */}
          {!preview && (
            <Col flex="300px" style={{ minWidth: 260 }}>
              <Card size="small" styles={{ body: { padding: 8 } }}>
                <Tabs
                  activeKey={leftTab}
                  onChange={setLeftTab}
                  items={[
                    {
                      key: 'library',
                      label: intl.formatMessage({
                        id: 'pages.pageStudio.editor.tab.library',
                        defaultMessage: '组件库',
                      }),
                      children: (
                        <ComponentLibrary
                          availableFnIds={new Set(allFns.map((f) => f.id))}
                          onCreateFromCanvas={handleCreateFromCanvas}
                          onInsert={(nodes, tpl, dangling) => {
                            // Parameterized template (U6): empty nodes = pending
                            // param config, inserted after the modal is confirmed
                            // (click-insert has no drag drop position -> handled as a root-level append)
                            if (tpl.params?.length && nodes.length === 0) {
                              setInsertTpl({ tpl, overId: 'canvas-root' });
                              return;
                            }
                            recordTemplateUse(tpl);
                            // Semantic naming (instantiateTemplate strips the
                            // sectionKey; variable names must be reassigned)
                            setTree((prev) => [
                              ...prev,
                              ...assignVarNames(nodes, collectVarNames(prev)),
                            ]);
                            for (const fid of tpl.requiredFunctions ?? []) {
                              const fn = allFns.find((f) => f.id === fid);
                              if (fn) registerFn(fn);
                            }
                            if (nodes.length > 0) setSelectedId(nodes[0].id);
                            // U7: dangling reference hint (reconnect Modal)
                            if (dangling?.length) setDanglingRefs(dangling);
                          }}
                        />
                      ),
                    },
                    {
                      key: 'components',
                      label: intl.formatMessage({
                        id: 'pages.pageStudio.editor.tab.functions',
                        defaultMessage: '函数',
                      }),
                      children: (
                        <ComponentPanel
                          onAddBasic={addBasic}
                          onAddFunction={addFunction}
                          refreshKey={fnReload}
                        />
                      ),
                    },
                    {
                      key: 'outline',
                      label: intl.formatMessage({
                        id: 'pages.pageStudio.editor.tab.outline',
                        defaultMessage: '大纲',
                      }),
                      children: (
                        <OutlinePanel
                          tree={tree}
                          selectedId={selectedId}
                          onSelect={setSelectedId}
                        />
                      ),
                    },
                  ]}
                />
              </Card>
            </Col>
          )}

          {/* Center: preview = published form (real renderer + mocked execute adapter); edit = canvas */}
          <Col flex="auto" style={{ minWidth: 420 }}>
            {preview ? (
              <PreviewPane
                tree={tree}
                fnById={fnById.current}
                pageKey={pageKey}
                componentTemplates={tplUsage}
              />
            ) : (
              <div
                ref={canvasRef}
                style={{
                  border: '1px solid #f0f0f0',
                  borderRadius: 8,
                  minHeight: 'calc(100vh - 300px)',
                  padding: 12,
                  background: '#fafafa',
                }}
              >
                {editingModal && (
                  <div style={{ marginBottom: 8 }}>
                    <Space size={8}>
                      <Button
                        type="link"
                        onClick={() => setEditingModalId(null)}
                        style={{ fontSize: 12 }}
                      >
                        <FormattedMessage
                          id="pages.pageStudio.editor.breadcrumb.page"
                          defaultMessage="页面"
                        />
                      </Button>
                      <span style={{ fontSize: 12 }}>/</span>
                      <Text strong style={{ fontSize: 12 }}>
                        {String(
                          editingModal.props.title ??
                            intl.formatMessage({
                              id: 'pages.pageStudio.editor.breadcrumb.modalFallback',
                              defaultMessage: '弹窗',
                            }),
                        )}
                        {intl.formatMessage({
                          id: 'pages.pageStudio.editor.breadcrumb.editingInside',
                          defaultMessage: '（内部编辑）',
                        })}
                      </Text>
                      <Text type="secondary" style={{ fontSize: 11 }}>
                        <FormattedMessage
                          id="pages.pageStudio.editor.modal.editHint"
                          defaultMessage="从左栏拖入/点击添加表单；拖拽排序"
                        />
                      </Text>
                    </Space>
                  </div>
                )}
                {canvasNodes.length === 0 && !editingModal && !startBlank ? (
                  <TemplateQuickStart
                    onPick={(nodes, tpl, dangling) => {
                      // Semantic naming (instantiateTemplate strips the sectionKey; variable names must be reassigned)
                      setTree((prev) => [...prev, ...assignVarNames(nodes, collectVarNames(prev))]);
                      recordTemplateUse(tpl);
                      for (const fid of tpl.requiredFunctions ?? []) {
                        const fnDesc = allFns.find((f) => f.id === fid);
                        if (fnDesc) registerFn(fnDesc);
                      }
                      setSelectedId(nodes[0]?.id ?? null);
                      // U7: dangling reference hint (reconnect Modal)
                      if (dangling?.length) setDanglingRefs(dangling);
                      message.success(
                        intlRef.current.formatMessage(
                          {
                            id: 'pages.pageStudio.editor.template.applied',
                            defaultMessage: '已从模板「{name}」创建页面骨架',
                          },
                          {
                            name: tpl.name
                              ? ((tpl.name as Record<string, string>)['zh-CN'] ?? tpl.key)
                              : '',
                          },
                        ),
                      );
                    }}
                    onStartBlank={() => setStartBlank(true)}
                  />
                ) : (
                  <Canvas
                    tree={canvasNodes}
                    selectedId={selectedId}
                    fnById={fnById.current}
                    onSelect={setSelectedId}
                    onDelete={deleteNode}
                    onDuplicate={duplicateNode}
                    onSpanChange={patchSpan}
                    onEnterModal={setEditingModalId}
                    canvasWidthRef={canvasRef}
                    onShowTemplates={
                      canvasNodes.length === 0 && !editingModal
                        ? () => setStartBlank(false)
                        : undefined
                    }
                  >
                    <div
                      style={{
                        display: 'flex',
                        flexWrap: 'wrap',
                        gap: 12,
                        alignContent: 'flex-start',
                      }}
                    >
                      <SortableList
                        items={canvasNodes}
                        getKey={(n) => n.id}
                        onReorder={(next) => {
                          if (editingModal) {
                            setTree((prev) =>
                              prev.map((n) =>
                                n.id === editingModal.id ? { ...n, children: next } : n,
                              ),
                            );
                          } else {
                            setTree(next);
                          }
                        }}
                        externalDnd
                      >
                        {(n, _idx, dragHandleProps) => {
                          const spanNum = Math.min(
                            24,
                            Math.max(4, Number(n.props.span ?? 24) || 24),
                          );
                          return (
                            <div
                              key={n.id}
                              style={{
                                gridColumn: `span ${spanNum}`,
                                borderTop:
                                  dragItem && overNodeId === n.id
                                    ? '3px solid var(--brand-2)'
                                    : '3px solid transparent',
                                transition: 'border-color 0.1s',
                              }}
                            >
                              {n.type === 'modal' ? (
                                // Pure event-bubbling guard: the inner content
                                // carries its own interactive elements; this
                                // layer is not an interaction surface, so it is
                                // wrapped as a no-op to waive two a11y warnings
                                // eslint-disable-next-line jsx-a11y/click-events-have-key-events, jsx-a11y/no-static-element-interactions
                                <div onClick={(e) => e.stopPropagation()}>
                                  <ModalPlaceholder
                                    modal={n}
                                    selected={selectedId === n.id}
                                    fnById={fnById.current}
                                    onSelect={(e) => {
                                      setSelectedId(n.id);
                                      // Shift+click = toggle multi-select; plain click = single select (clears multi-select)
                                      if (e?.shiftKey) {
                                        setMultiIds((prev) => {
                                          const next = new Set(prev);
                                          if (next.has(n.id)) next.delete(n.id);
                                          else next.add(n.id);
                                          return next;
                                        });
                                      } else {
                                        setMultiIds((prev) => (prev.size === 0 ? prev : new Set()));
                                      }
                                    }}
                                    onEnterModal={() => setEditingModalId(n.id)}
                                  />
                                </div>
                              ) : (
                                <CanvasNode
                                  node={n}
                                  fn={
                                    n.props.functionId
                                      ? fnById.current.get(String(n.props.functionId))
                                      : undefined
                                  }
                                  selected={selectedId === n.id || multiIds.has(n.id)}
                                  depth={0}
                                  onSelect={(e) => {
                                    setSelectedId(n.id);
                                    // Shift+click = toggle multi-select; plain click = single select (clears multi-select)
                                    if (e?.shiftKey) {
                                      setMultiIds((prev) => {
                                        const next = new Set(prev);
                                        if (next.has(n.id)) next.delete(n.id);
                                        else next.add(n.id);
                                        return next;
                                      });
                                    } else {
                                      setMultiIds((prev) => (prev.size === 0 ? prev : new Set()));
                                    }
                                  }}
                                  onDelete={() => deleteNode(n.id)}
                                  onDuplicate={() => duplicateNode(n.id)}
                                  onSpanChange={(span: number) => patchSpan(n.id, span)}
                                  onSelectParent={
                                    editingModal
                                      ? () => {
                                          setEditingModalId(null);
                                          setSelectedId(editingModal.id);
                                        }
                                      : undefined
                                  }
                                  onMoveUp={() => moveWithin(canvasNodes, n.id, -1)}
                                  onMoveDown={() => moveWithin(canvasNodes, n.id, 1)}
                                  onSaveAsComponent={() => saveNodeAsComponent(n.id)}
                                  selectedChildId={selectedId}
                                  onChildSelect={(id) => setSelectedId(id)}
                                  onChildDelete={(id) => deleteNode(id)}
                                  onChildMove={(id, dir) => {
                                    const container = findNode(tree, n.id);
                                    const kids = container?.children ?? [];
                                    const idx = kids.findIndex((k) => k.id === id);
                                    if (idx === -1) return;
                                    setTree((prev) =>
                                      prev.map((x) =>
                                        x.id === n.id
                                          ? { ...x, children: moveNode(kids, id, idx + dir) }
                                          : x,
                                      ),
                                    );
                                  }}
                                  dragHandleProps={dragHandleProps}
                                  canvasWidthRef={canvasRef}
                                />
                              )}
                            </div>
                          );
                        }}
                      </SortableList>
                    </div>
                  </Canvas>
                )}
              </div>
            )}
          </Col>

          {/* Right: props panel (rjsf schema-driven) */}
          {!preview && (
            <Col flex="360px" style={{ minWidth: 320 }}>
              <PropsPanel
                node={selected}
                nodes={tree}
                allFns={allFns}
                fnById={fnById.current}
                onPatch={patchProps}
                onRenameVariable={renameVarOfSelected}
                onCreateModal={createModalForButton}
                onOpenBinding={setBindingFn}
                onDelete={() => selected && deleteNode(selected.id)}
              />
            </Col>
          )}
        </Row>
        {!preview && (
          <div style={{ position: 'sticky', bottom: 0, zIndex: 5 }}>
            <DataPanel
              node={selected}
              fn={
                selected?.props.functionId
                  ? fnById.current.get(String(selected.props.functionId))
                  : undefined
              }
            />
          </div>
        )}
        <DragOverlay dropAnimation={null}>
          {dragItem ? (
            <div
              style={{
                background: '#fff',
                border: '1px solid var(--brand-2)',
                borderRadius: 6,
                padding: '4px 10px',
                fontSize: 12,
                opacity: 0.9,
              }}
            >
              {dragItem.kind === 'basic'
                ? intl.formatMessage(
                    { id: 'pages.pageStudio.editor.drag.basic', defaultMessage: '组件：{type}' },
                    { type: dragItem.basicType },
                  )
                : dragItem.kind === 'template'
                  ? intl.formatMessage(
                      {
                        id: 'pages.pageStudio.editor.drag.template',
                        defaultMessage: '模板：{name}',
                      },
                      { name: localizedText(dragItem.tpl.name, 'zh-CN', dragItem.tpl.key) },
                    )
                  : intl.formatMessage(
                      {
                        id: 'pages.pageStudio.editor.drag.function',
                        defaultMessage: '函数：{fnId}',
                      },
                      { fnId: dragItem.fn.id },
                    )}
            </div>
          ) : null}
        </DragOverlay>
      </DndContext>
      <SaveComponentModal state={saveModalState} onClose={() => setSaveModalState(null)} />
      <InsertTemplateModal
        tplState={insertTpl}
        onClose={() => setInsertTpl(null)}
        onConfirm={applyTemplateInsert}
      />
      <DanglingRefsModal
        open={danglingRefs.length > 0}
        refs={danglingRefs}
        candidateNodes={flattenForCandidates(tree)}
        onClose={() => setDanglingRefs([])}
        onApply={(fixes) => {
          if (fixes.length) setTree((prev) => reconnectTemplateRefs(prev, fixes));
          setDanglingRefs([]);
        }}
      />
      <BindingDrawer
        open={bindingFn !== null}
        functionId={bindingFn?.id}
        allFns={allFns}
        onClose={() => setBindingFn(null)}
        onBound={handleBindingSaved}
      />
    </PageContainer>
  );
}

/** U7: reconnect candidates = all canvas nodes (including inside
 * containers/modals), titles fall back to the component type. */
function flattenForCandidates(
  nodes: PageNode[],
): Array<{ id: string; title: string; type: string }> {
  const out: Array<{ id: string; title: string; type: string }> = [];
  const walk = (list: PageNode[]) => {
    for (const node of list) {
      out.push({
        id: node.id,
        title: String(node.props.title ?? node.type),
        type: node.type,
      });
      if (node.children) walk(node.children);
    }
  };
  walk(nodes);
  return out;
}
