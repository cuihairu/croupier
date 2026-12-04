import { useCallback, useState, type Dispatch, type RefObject, type SetStateAction } from 'react';
import { App } from 'antd';
import { useIntl } from '@umijs/max';
import type { DragEndEvent, DragStartEvent } from '@dnd-kit/core';
import type { FunctionDescriptor } from '@/services/api/functions';
import { acceptsChild, scaffoldProps } from './registry';
import { findNode, insertAfter, moveNode, nodeId, scaffoldTabsNode, type PageNode } from './model';
import { assignVarNames, collectVarNames } from './varname';
import {
  instantiateTemplateDetailed,
  type ComponentTemplateDTO,
  type DanglingTemplateRef,
} from './ComponentLibrary';
import { planTemplateDrop } from './templateDrop';
import type { AddFnEvent } from './ComponentPanel';

/** Drag preview item (DragOverlay rendering + drop indicator). */
export type CanvasDragItem =
  | null
  | { kind: 'basic'; basicType: string }
  | { kind: 'fn'; fn: AddFnEvent['fn']; componentType: AddFnEvent['componentType'] }
  | { kind: 'template'; tpl: ComponentTemplateDTO; missing: string[] };

/** Canvas drag hook (panel → canvas insert / in-canvas reorder / modal containment, T2.2/T2.3):
 * - handleDragStart records the panel drag item (consumed by DragOverlay / the drop indicator)
 * - handleDragEnd dispatches: template instantiation inserted at the drop target (planTemplateDrop decides),
 *   panel basic/fn node construction and modal-drop: prefixed drop targets, in-canvas SortableList reorder
 * - applyTemplateInsert is the shared insert entry for direct drag insert and post-confirm insert of parameterized template dialogs */
export function useCanvasDnd({
  treeRef,
  editingModalRef,
  allFns,
  addChild,
  registerFn,
  setTree,
  setSelectedId,
  setInsertTpl,
  onTemplateUsed,
  onDanglingRefs,
}: {
  treeRef: RefObject<PageNode[]>;
  editingModalRef: RefObject<string | null>;
  allFns: FunctionDescriptor[];
  addChild: (parentId: string, node: PageNode) => void;
  registerFn: (fn: FunctionDescriptor) => void;
  setTree: (action: SetStateAction<PageNode[]>) => void;
  setSelectedId: Dispatch<SetStateAction<string | null>>;
  setInsertTpl: Dispatch<SetStateAction<{ tpl: ComponentTemplateDTO; overId: string } | null>>;
  /** Registers a snapshot after successful template instantiation (U11: key+digest goes into the page-level save payload). */
  onTemplateUsed?: (tpl: ComponentTemplateDTO) => void;
  /** U7: instantiation reports dangling references across template boundaries (editor hint / reconnect). */
  onDanglingRefs?: (refs: DanglingTemplateRef[]) => void;
}) {
  const { message } = App.useApp();
  const intl = useIntl();
  const [dragItem, setDragItem] = useState<CanvasDragItem>(null);
  const [overNodeId, setOverNodeId] = useState<string | null>(null);

  const handleDragStart = useCallback((e: DragStartEvent) => {
    const data = e.active.data.current as
      | { source: 'panel'; kind: 'basic'; basicType: string }
      | {
          source: 'panel';
          kind: 'fn';
          fn: AddFnEvent['fn'];
          componentType: AddFnEvent['componentType'];
        }
      | { source: 'panel'; kind: 'template'; tpl: ComponentTemplateDTO; missing: string[] }
      | { source: 'canvas' }
      | undefined;
    if (data?.source === 'panel') {
      setDragItem(
        data.kind === 'basic'
          ? { kind: 'basic', basicType: data.basicType }
          : data.kind === 'template'
            ? { kind: 'template', tpl: data.tpl, missing: data.missing }
            : { kind: 'fn', fn: data.fn, componentType: data.componentType },
      );
    } else {
      setDragItem(null);
    }
  }, []);

  /** Instantiates a template and inserts it at the drop target (shared by direct drag insert and post-confirm of parameterized dialogs):
   * instantiateTemplate (id/reference remap) → assignVarNames semantic naming →
   * function contract registration → planTemplateDrop decides dialog / container / chained insert. */
  const applyTemplateInsert = useCallback(
    (tpl: ComponentTemplateDTO, values: Record<string, unknown>, overId: string) => {
      const instantiated = instantiateTemplateDetailed(tpl, values);
      const nodes = assignVarNames(instantiated.nodes, collectVarNames(treeRef.current));
      if (nodes.length === 0) return;
      for (const fid of tpl.requiredFunctions ?? []) {
        const fn = allFns.find((f) => f.id === fid);
        if (fn) registerFn(fn);
      }
      const after = overId === 'canvas-root' ? undefined : findNode(treeRef.current, overId);
      const plan = planTemplateDrop(nodes, overId, editingModalRef.current, after);
      if (plan.kind === 'blocked') {
        message.warning(plan.reason);
        return;
      }
      if (plan.kind === 'modal' || plan.kind === 'container') {
        for (const node of nodes) addChild(plan.targetId, node);
      } else {
        // Chained insert: each node goes after the previous one, preserving
        // template order
        let anchorId = plan.afterId;
        for (const node of nodes) {
          setTree((prev) => (anchorId ? insertAfter(prev, node, anchorId!) : [...prev, node]));
          anchorId = node.id;
        }
      }
      setSelectedId(nodes[0].id);
      onTemplateUsed?.(tpl);
      // U7: dangling cross-template reference alert (reported after the
      // insert completes; the editor pops a reconnect Modal)
      if (instantiated.dangling.length) onDanglingRefs?.(instantiated.dangling);
    },
    [
      addChild,
      message,
      registerFn,
      allFns,
      setTree,
      onTemplateUsed,
      onDanglingRefs,
      editingModalRef,
      setSelectedId,
      treeRef,
    ],
  );

  const handleDragEnd = useCallback(
    (e: DragEndEvent) => {
      setDragItem(null);
      const { active, over } = e;
      if (!over) return;
      const data = active.data.current as
        | { source: 'panel'; kind: 'basic'; basicType: string }
        | {
            source: 'panel';
            kind: 'fn';
            fn: AddFnEvent['fn'];
            componentType: AddFnEvent['componentType'];
          }
        | { source: 'panel'; kind: 'template'; tpl: ComponentTemplateDTO; missing: string[] }
        | { source: 'canvas' }
        | undefined;
      const overId = String(over.id);

      if (data?.source === 'panel' && data.kind === 'template') {
        // Template drop: instantiate the subtree (id/reference remapping) and
        // insert the resulting nodes at the drop target
        if (data.missing.length > 0) {
          message.warning(
            intl.formatMessage(
              {
                id: 'pages.pageStudio.editor.canvas.missingDeps',
                defaultMessage: '缺少依赖函数：{fns}',
              },
              { fns: data.missing.join(', ') },
            ),
          );
          return;
        }
        // Parameterized template (U6): pop the params form first, instantiate
        // on confirm - the drop target is kept and used for the insert
        if (data.tpl.params?.length) {
          setInsertTpl({ tpl: data.tpl, overId });
          return;
        }
        applyTemplateInsert(data.tpl, {}, overId);
        return;
      }

      if (data?.source === 'panel') {
        // Build the new node
        let node: PageNode | null = null;
        if (data.kind === 'basic') {
          // tabs drops come with 2 empty pages: scaffoldProps only yields
          // props, so the subtree builder fills the children in
          node =
            data.basicType === 'tabs'
              ? scaffoldTabsNode()
              : {
                  id: nodeId(data.basicType as PageNode['type']),
                  type: data.basicType as PageNode['type'],
                  props: scaffoldProps(data.basicType as PageNode['type']),
                };
        } else {
          registerFn(data.fn);
          node = {
            id: nodeId(data.componentType),
            type: data.componentType,
            props: scaffoldProps(data.componentType, data.fn),
          };
        }
        // Modal placeholder-card drop: fnForm goes into the modal
        if (overId.startsWith('modal-drop:')) {
          const modalId = overId.slice('modal-drop:'.length);
          if (node.type === 'fnForm') addChild(modalId, node);
          else
            message.warning(
              intl.formatMessage({
                id: 'pages.pageStudio.editor.canvas.modalFormOnly',
                defaultMessage: '弹窗内只能放函数表单（V1）',
              }),
            );
          return;
        }
        // While editing a modal: nodes added from the panel land in the
        // current modal's children (forms only)
        if (editingModalRef.current) {
          if (node.type !== 'fnForm') {
            message.warning(
              intl.formatMessage({
                id: 'pages.pageStudio.editor.canvas.modalFormOnly',
                defaultMessage: '弹窗内只能放函数表单（V1）',
              }),
            );
            return;
          }
          addChild(editingModalRef.current, node);
          return;
        }
        // Drop target is a container node: insert into children after the
        // contract check; otherwise insert after the node; root means append
        const after = overId === 'canvas-root' ? undefined : findNode(treeRef.current, overId);
        if (after?.type === 'tabs') {
          // Tab container: the component goes into the active page
          // (props.activeTab UI state, defaults to the first page); a page is
          // itself a container and reuses the same allowedChildren contract
          // check. No page / contract rejected: fall back to a sibling insert
          // after the tab container (same fallback as containers).
          const pages = (after.children ?? []).filter((p) => p.type === 'container');
          const activeProp = typeof after.props.activeTab === 'string' ? after.props.activeTab : '';
          const page = pages.find((p) => p.id === activeProp) ?? pages[0];
          if (page && acceptsChild(page, node.type)) {
            addChild(page.id, node);
          } else {
            message.warning(
              intl.formatMessage(
                {
                  id: 'pages.pageStudio.editor.canvas.tabsFallback',
                  defaultMessage: '页签内不接受「{type}」子组件，已放到页签容器之后',
                },
                { type: node.type },
              ),
            );
            setTree((prev) => {
              const [named] = assignVarNames([node], collectVarNames(prev));
              return insertAfter(prev, named, after.id);
            });
          }
        } else if (after?.type === 'container') {
          if (acceptsChild(after, node.type)) {
            addChild(after.id, node);
          } else {
            // Container rejects the child type (allowedChildren contract):
            // fall back to a sibling insert after the container
            message.warning(
              intl.formatMessage(
                {
                  id: 'pages.pageStudio.editor.canvas.containerFallback',
                  defaultMessage: '容器不接受「{type}」子组件，已放到容器之后',
                },
                { type: node.type },
              ),
            );
            setTree((prev) => {
              const [named] = assignVarNames([node], collectVarNames(prev));
              return insertAfter(prev, named, after.id);
            });
          }
        } else {
          setTree((prev) => {
            const [named] = assignVarNames([node], collectVarNames(prev));
            return after ? insertAfter(prev, named, after.id) : [...prev, named];
          });
        }
        setSelectedId(node.id);
        return;
      }

      // In-canvas reorder (active id = sortable node id)
      if (overId === 'canvas-root') return;
      const activeId = String(active.id);
      const dragList = editingModalRef.current
        ? (treeRef.current.find((n) => n.id === editingModalRef.current)?.children ?? [])
        : treeRef.current;
      const overIdx = dragList.findIndex((n) => n.id === overId);
      if (overIdx === -1) return;
      setTree((prev) => {
        if (editingModalRef.current) {
          const m = prev.find((n) => n.id === editingModalRef.current);
          const kids = m?.children ?? [];
          const moved = moveNode(kids, activeId, overIdx);
          if (moved === kids) return prev;
          return prev.map((n) => (n.id === m?.id ? { ...n, children: moved } : n));
        }
        const moved = moveNode(prev, activeId, overIdx);
        return moved === prev ? prev : moved;
      });
    },
    [
      addChild,
      intl,
      message,
      registerFn,
      applyTemplateInsert,
      editingModalRef,
      setInsertTpl,
      setSelectedId,
      setTree,
      treeRef,
    ],
  );

  return {
    dragItem,
    overNodeId,
    setOverNodeId,
    handleDragStart,
    handleDragEnd,
    applyTemplateInsert,
  };
}
