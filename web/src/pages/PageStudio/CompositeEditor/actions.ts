import { getIntl } from '@umijs/max';
import type { PageNode } from './model';

/** Event actions: the target is always a node id. */
export type ActionKind =
  'openModal' | 'closeModal' | 'runBinding' | 'refreshNode' | 'navigate' | 'showMessage';

export type ActionSpec = {
  kind: ActionKind;
  /** The target node id (openModal=modal; run/refresh=function component; the rest may be empty). */
  target: string;
  /** Action params: navigate={url}; showMessage={message}; run/refresh=a parameter mapping. */
  params?: Record<string, string>;
  chain?: ActionStep[];
};

/** The next steps of an action chain. */
export type ActionStep = {
  kind: ActionKind;
  target: string;
  params?: Record<string, string>;
};

export interface ActionDef {
  kind: ActionKind;
  label: string;
  /** Optional target node (for the property panel's target dropdown filter). */
  targetFilter: (nodes: PageNode[]) => PageNode[];
}

// display label/placeholder are resolved at module level via getIntl (precedent services/api/bugs.ts;
// a SelectLang switch reloads the whole page and re-evaluates); kind/Map keys are action contract identifiers and stay unchanged.
const intl = getIntl();

/** The action registry: labels, target filters, parameter field declarations, whether a target is required. */
export const ACTIONS: Record<
  ActionKind,
  ActionDef & {
    /** The action's own parameter fields (e.g. navigate's url). */
    paramFields?: Array<{ key: string; label: string; placeholder: string }>;
    needsTarget: boolean;
  }
> = {
  openModal: {
    kind: 'openModal',
    label: intl.formatMessage({
      id: 'pages.pageStudio.editor.action.kind.openModal',
      defaultMessage: '打开弹窗',
    }),
    targetFilter: (nodes) => nodes.filter((n) => n.type === 'modal'),
    needsTarget: true,
  },
  closeModal: {
    kind: 'closeModal',
    label: intl.formatMessage({
      id: 'pages.pageStudio.editor.action.kind.closeModal',
      defaultMessage: '关闭弹窗',
    }),
    targetFilter: () => [],
    needsTarget: false,
  },
  runBinding: {
    kind: 'runBinding',
    label: intl.formatMessage({
      id: 'pages.pageStudio.editor.action.kind.runBinding',
      defaultMessage: '执行',
    }),
    targetFilter: (nodes) => nodes.filter((n) => n.type.startsWith('fn')),
    needsTarget: true,
  },
  refreshNode: {
    kind: 'refreshNode',
    label: intl.formatMessage({
      id: 'pages.pageStudio.editor.action.kind.refreshNode',
      defaultMessage: '刷新',
    }),
    targetFilter: (nodes) => nodes.filter((n) => n.type.startsWith('fn')),
    needsTarget: true,
  },
  navigate: {
    kind: 'navigate',
    label: intl.formatMessage({
      id: 'pages.pageStudio.editor.action.kind.navigate',
      defaultMessage: '跳转链接',
    }),
    targetFilter: () => [],
    needsTarget: false,
    paramFields: [
      {
        key: 'url',
        label: intl.formatMessage({
          id: 'pages.pageStudio.editor.action.param.url.label',
          defaultMessage: '地址',
        }),
        placeholder: intl.formatMessage({
          id: 'pages.pageStudio.editor.action.param.url.placeholder',
          defaultMessage: 'https://… 或 /页面路径',
        }),
      },
    ],
  },
  showMessage: {
    kind: 'showMessage',
    label: intl.formatMessage({
      id: 'pages.pageStudio.editor.action.kind.showMessage',
      defaultMessage: '提示消息',
    }),
    targetFilter: () => [],
    needsTarget: false,
    paramFields: [
      {
        key: 'message',
        label: intl.formatMessage({
          id: 'pages.pageStudio.editor.action.param.message.label',
          defaultMessage: '文案',
        }),
        placeholder: intl.formatMessage({
          id: 'pages.pageStudio.editor.action.param.message.placeholder',
          defaultMessage: '提示内容',
        }),
      },
    ],
  },
};

/** Component event registration (WinForms style: each component declares its own event set). */
export interface ComponentEvent {
  /** The event name (a props key). */
  name: string;
  label: string;
}

/** Built-in events -> each component's declaration (referenced by the builtin registration). name is a props key and stays fixed by contract. */
export const EVENTS = {
  onClick: {
    name: 'onClick',
    label: intl.formatMessage({
      id: 'pages.pageStudio.editor.action.event.onClick',
      defaultMessage: '点击',
    }),
  },
  onRowClick: {
    name: 'onRowClick',
    label: intl.formatMessage({
      id: 'pages.pageStudio.editor.action.event.onRowClick',
      defaultMessage: '行点击',
    }),
  },
  onRowSelected: {
    name: 'onRowSelected',
    label: intl.formatMessage({
      id: 'pages.pageStudio.editor.action.event.onRowSelected',
      defaultMessage: '行选中',
    }),
  },
  onSuccess: {
    name: 'onSuccess',
    label: intl.formatMessage({
      id: 'pages.pageStudio.editor.action.event.onSuccess',
      defaultMessage: '执行成功后',
    }),
  },
  onError: {
    name: 'onError',
    label: intl.formatMessage({
      id: 'pages.pageStudio.editor.action.event.onError',
      defaultMessage: '执行失败时',
    }),
  },
} satisfies Record<string, ComponentEvent>;

/** Parses the action fields in props (returns null for invalid actions, or a missing target on target-required actions). */
export function parseAction(v: unknown): ActionSpec | null {
  if (!v || typeof v !== 'object') return null;
  const a = v as {
    kind?: unknown;
    target?: unknown;
    params?: unknown;
    chain?: unknown;
  };
  if (typeof a.kind !== 'string' || !(a.kind in ACTIONS)) return null;
  const def = ACTIONS[a.kind as ActionKind];
  const target = typeof a.target === 'string' ? a.target : '';
  if (def.needsTarget && !target) return null; // only target-required actions are invalid when the target is missing
  return {
    kind: a.kind as ActionKind,
    target,
    ...(a.params && typeof a.params === 'object'
      ? { params: a.params as Record<string, string> }
      : {}),
    ...(Array.isArray(a.chain) ? { chain: a.chain as ActionStep[] } : {}),
  };
}

/** The target node summary (the dropdown label). */
export function nodeSummary(n: PageNode): string {
  return String(n.props.title ?? n.props.functionId ?? n.type);
}
