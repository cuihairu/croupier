import { getIntl } from '@umijs/max';
import { acceptsChild } from './registry';
import type { PageNode } from './model';

/**
 * Drop-target decision for a dropped template (a pure function).
 *
 * Target priority matches the function-component path: modal placeholder card / the modal being edited
 * (fnForm only in V1) -> a container (children go inside; the child type must satisfy the
 * allowedChildren contract) -> after the node (chaining keeps the template order) -> the end at root level.
 */
export type TemplateDropPlan =
  | { kind: 'modal'; targetId: string }
  | { kind: 'container'; targetId: string }
  | { kind: 'after'; afterId?: string }
  | { kind: 'blocked'; reason: string };

export function planTemplateDrop(
  nodes: PageNode[],
  overId: string,
  editingModalId: string | null,
  afterNode?: PageNode,
): TemplateDropPlan {
  if (nodes.length === 0) {
    return {
      kind: 'blocked',
      reason: getIntl().formatMessage({
        id: 'pages.pageStudio.editor.canvas.templateEmpty',
        defaultMessage: '模板为空',
      }),
    };
  }

  const modalTarget = overId.startsWith('modal-drop:')
    ? overId.slice('modal-drop:'.length)
    : editingModalId;
  if (modalTarget) {
    if (!nodes.every((n) => n.type === 'fnForm')) {
      return {
        kind: 'blocked',
        reason: getIntl().formatMessage({
          id: 'pages.pageStudio.editor.canvas.modalFormOnly',
          defaultMessage: '弹窗内只能放函数表单（V1）',
        }),
      };
    }
    return { kind: 'modal', targetId: modalTarget };
  }

  if (afterNode?.type === 'container') {
    // Contract check: the container's allowedChildren (the same path as dragging a single node); intercept when unsatisfied
    const bad = nodes.find((n) => !acceptsChild(afterNode, n.type));
    if (bad) {
      return {
        kind: 'blocked',
        reason: getIntl().formatMessage(
          {
            id: 'pages.pageStudio.editor.canvas.containerNotAllowed',
            defaultMessage: '容器不接受「{type}」子组件（容器仅允许表格/字段卡/按钮/文本）',
          },
          { type: bad.type },
        ),
      };
    }
    return { kind: 'container', targetId: afterNode.id };
  }
  if (afterNode?.type === 'tabs') {
    // Tab container: the template goes into the currently active page as a whole (a page is a container, same contract check);
    // no page -> intercept (a tab container ships with 2 empty tabs at construction, so this branch catches abnormal shapes).
    const pages = (afterNode.children ?? []).filter((p) => p.type === 'container');
    const activeProp =
      typeof afterNode.props.activeTab === 'string' ? afterNode.props.activeTab : '';
    const page = pages.find((p) => p.id === activeProp) ?? pages[0];
    if (!page) {
      return {
        kind: 'blocked',
        reason: getIntl().formatMessage({
          id: 'pages.pageStudio.editor.canvas.tabsNoPage',
          defaultMessage: '页签容器没有可用的页，无法放入模板',
        }),
      };
    }
    const bad = nodes.find((n) => !acceptsChild(page, n.type));
    if (bad) {
      return {
        kind: 'blocked',
        reason: getIntl().formatMessage(
          {
            id: 'pages.pageStudio.editor.canvas.tabsNotAllowed',
            defaultMessage: '页签内不接受「{type}」子组件（页签页仅允许表格/字段卡/按钮/文本）',
          },
          { type: bad.type },
        ),
      };
    }
    return { kind: 'container', targetId: page.id };
  }
  return { kind: 'after', afterId: overId === 'canvas-root' ? undefined : overId };
}
