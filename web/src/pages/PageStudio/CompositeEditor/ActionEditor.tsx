import React, { useCallback, useMemo, useState } from 'react';
import { Button, Input, Select, Space, Typography } from 'antd';
import { CloseOutlined, PlusOutlined } from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import {
  ACTIONS,
  nodeSummary,
  parseAction,
  type ActionKind,
  type ActionSpec,
  type ActionStep,
} from './actions';
import type { PageNode } from './model';
import type { FunctionDescriptor } from '@/services/api/functions';
import ExpressionInput from './ExpressionInput';
import { buildExprVariables, buildPathRoots, type ExprPathNode } from './exprVariables';
import { localizedText } from '@/utils/localizedText';

const { Text } = Typography;

/** The action editor (Appsmith onClick style): an action-type dropdown + a target-node dropdown.
 * allowedKinds restricts the selectable actions (e.g. onSuccess only allows refresh). */
export default function ActionEditor({
  value,
  nodes,
  allowedKinds,
  allFns,
  fnById,
  onCreateModal,
  onChange,
}: {
  value: unknown;
  nodes: PageNode[];
  allowedKinds?: ActionKind[];
  allFns?: FunctionDescriptor[];
  /** V5: the function-contract mapping needed for the expression-completion context. */
  fnById?: Map<string, FunctionDescriptor>;
  /** Inline-create modal (one step when no usable modal exists: create modal + attach form + bind this button). */
  onCreateModal?: (fn: FunctionDescriptor) => void;
  onChange: (v: ActionSpec | null) => void;
}) {
  const intl = useIntl();
  const [newFnId, setNewFnId] = useState<string | undefined>();
  // chain-step parameter-name manual-input drafts (keyed by `${stepIndex}:${paramName}`): on blur, validate (non-empty / collision-free)
  // then rename in place -- committing the rename per keystroke changes the React key and drops focus, and a name collision would silently overwrite and lose data.
  const [paramDrafts, setParamDrafts] = useState<Record<string, string>>({});
  const action = parseAction(value);
  const kinds = allowedKinds ?? (Object.keys(ACTIONS) as ActionKind[]);

  // the raw kind (parseAction classifies "needs target but target empty" as null -- that is a runtime guard;
  // during editing, right after picking openModal the modal does not exist yet so target is empty; kind must be kept to render the guide box)
  const rawValue = value as { kind?: unknown } | null | undefined;
  const rawKind =
    rawValue &&
    typeof rawValue === 'object' &&
    typeof rawValue.kind === 'string' &&
    rawValue.kind in ACTIONS
      ? (rawValue.kind as ActionKind)
      : undefined;

  const effKind = action?.kind ?? rawKind;
  const targets = effKind ? ACTIONS[effKind].targetFilter(nodes) : [];
  const needModal = effKind === 'openModal' && targets.length === 0;

  // V5: the expression-completion context (page variables + each variable's path tree)
  const exprVariables = useMemo(() => buildExprVariables(nodes), [nodes]);
  const nodeByVar = useMemo(() => {
    const map = new Map<string, PageNode>();
    const walk = (list: PageNode[]) => {
      for (const n of list) {
        const name = typeof n.props.sectionKey === 'string' ? n.props.sectionKey.trim() : '';
        if (name && !map.has(name)) map.set(name, n);
        if (n.children) walk(n.children);
      }
    };
    walk(nodes);
    return map;
  }, [nodes]);
  const rootsOf = useCallback(
    (name: string): ExprPathNode[] => buildPathRoots(nodeByVar.get(name), fnById ?? new Map()),
    [nodeByVar, fnById],
  );

  return (
    <Space orientation="vertical" size={6} style={{ width: '100%' }}>
      <Select
        size="small"
        style={{ width: '100%' }}
        placeholder={intl.formatMessage({
          id: 'pages.pageStudio.editor.action.placeholder.kind',
          defaultMessage: '选择动作',
        })}
        value={effKind}
        onChange={(kind) => {
          // on allowClear, rc-select first dispatches onChange(undefined): set null with the same semantics as onClear
          // (otherwise ACTIONS[undefined] reads needsTarget and crashes)
          if (!kind) {
            onChange(null);
            return;
          }
          const def = ACTIONS[kind];
          if (!def.needsTarget) {
            onChange({ kind, target: '', params: {} });
            return;
          }
          const candidates = def.targetFilter(nodes);
          // keep the kind even with no candidates (leave target empty) -- for openModal the guide box takes over and creates the modal,
          // instead of clearing the action to null so the guide box never appears
          onChange({ kind, target: candidates.length ? candidates[0].id : '' });
        }}
        options={kinds.map((k) => ({ value: k, label: ACTIONS[k].label }))}
        allowClear
        onClear={() => onChange(null)}
      />
      {effKind &&
        (ACTIONS[effKind].paramFields ?? []).map((pf) => (
          /*
           * antd 6 deprecates Input.addonBefore (the runtime console spams deprecated).
           *
           * Here Input's prefix is used instead of the officially recommended Space.Compact:
           * this component is rendered in bulk inside the row-action editor, and antd's Compact
           * builds a new context object per child on every render (CompactItem's useMemo deps
           * are freshly created others per render), forcing every downstream Input to
           * re-render -- measured: wrapping this spot in Space.Compact grew the previewActions
           * case from <1s to 8~13s with widespread timeouts
           * (docs/BUGS.md BUG-009). prefix carries the parameter label just as well, without
           * the extra component.
           */
          <Input
            key={pf.key}
            size="small"
            prefix={<span style={{ fontSize: 11 }}>{pf.label}</span>}
            placeholder={pf.placeholder}
            value={String(action?.params?.[pf.key] ?? '')}
            onChange={(e) =>
              onChange({
                kind: effKind,
                target: action?.target ?? '',
                params: { ...(action?.params ?? {}), [pf.key]: e.target.value },
              })
            }
          />
        ))}
      {effKind && !needModal && ACTIONS[effKind].needsTarget && (
        <Space.Compact style={{ width: '100%' }}>
          <Select
            size="small"
            style={{ width: '100%' }}
            value={targets.some((t) => t.id === action?.target) ? action?.target : undefined}
            placeholder={intl.formatMessage({
              id: 'pages.pageStudio.editor.action.placeholder.target',
              defaultMessage: '选择目标',
            })}
            onChange={(target) => onChange({ kind: effKind, target })}
            options={targets.map((t) => ({ value: t.id, label: nodeSummary(t) }))}
            notFoundContent={
              <Text type="secondary">
                {intl.formatMessage({
                  id: 'pages.pageStudio.editor.action.target.empty',
                  defaultMessage: '无可用目标',
                })}
              </Text>
            }
          />
          <Button size="small" icon={<CloseOutlined />} onClick={() => onChange(null)} />
        </Space.Compact>
      )}
      {needModal && (
        <div
          style={{
            border: '1px dashed #b37feb',
            borderRadius: 6,
            padding: 8,
            background: '#faf5ff',
          }}
        >
          <Text strong style={{ fontSize: 12, display: 'block', marginBottom: 6 }}>
            {intl.formatMessage({
              id: 'pages.pageStudio.editor.action.modalGuide.title',
              defaultMessage: '页面上还没有弹窗——选一个操作函数，一步创建并绑定：',
            })}
          </Text>
          <Space.Compact style={{ width: '100%' }}>
            <Select
              size="small"
              style={{ width: '100%' }}
              showSearch
              optionFilterProp="label"
              placeholder={intl.formatMessage({
                id: 'pages.pageStudio.editor.action.modalGuide.fnPlaceholder',
                defaultMessage: '选操作函数（如 mail.send）',
              })}
              value={newFnId}
              onChange={setNewFnId}
              options={(allFns ?? []).map((f) => {
                const summary = localizedText(f.summary, 'zh-CN');
                return { value: f.id, label: summary ? `${f.id}（${summary}）` : f.id };
              })}
            />
            <Button
              size="small"
              type="primary"
              icon={<PlusOutlined />}
              disabled={!newFnId || !allFns?.some((f) => f.id === newFnId)}
              onClick={() => {
                const fn = allFns?.find((f) => f.id === newFnId);
                if (fn) onCreateModal?.(fn);
              }}
            >
              {intl.formatMessage({
                id: 'pages.pageStudio.editor.action.modalGuide.createButton',
                defaultMessage: '创建弹窗并绑定',
              })}
            </Button>
          </Space.Compact>
          <Text type="secondary" style={{ fontSize: 11 }}>
            {intl.formatMessage({
              id: 'pages.pageStudio.editor.action.modalGuide.autoHint',
              defaultMessage: '自动完成：新建弹窗 → 装入该函数表单 → 绑定到本按钮',
            })}
          </Text>
        </div>
      )}
      {action &&
        ACTIONS[action.kind].needsTarget &&
        !targets.some((t) => t.id === action.target) && (
          <Text type="danger" style={{ fontSize: 11 }}>
            {intl.formatMessage({
              id: 'pages.pageStudio.editor.action.targetDeleted',
              defaultMessage: '目标节点已被删除——请重新选择',
            })}
          </Text>
        )}
      {action && (
        <div style={{ borderTop: '1px dashed #e8e8e8', paddingTop: 6 }}>
          <Text type="secondary" style={{ fontSize: 11, display: 'block', marginBottom: 4 }}>
            {intl.formatMessage({
              id: 'pages.pageStudio.editor.chain.title',
              defaultMessage: '后续动作（主动作完成后按序执行）',
            })}
          </Text>
          {(action.chain ?? []).map((step: ActionStep, i: number) => {
            const stepTargets = ACTIONS[step.kind]?.targetFilter(nodes) ?? [];
            return (
              <div key={i} style={{ marginBottom: 4 }}>
                <Space.Compact style={{ width: '100%' }}>
                  <Select
                    size="small"
                    style={{ width: 90 }}
                    value={step.kind}
                    onChange={(k) => {
                      const cand = ACTIONS[k].targetFilter(nodes);
                      onChange({
                        ...action,
                        chain: (action.chain ?? []).map((s2, j) =>
                          j === i
                            ? { kind: k as ActionStep['kind'], target: cand[0]?.id ?? '' }
                            : s2,
                        ),
                      });
                    }}
                    options={[
                      {
                        value: 'runBinding',
                        label: intl.formatMessage({
                          id: 'pages.pageStudio.editor.action.kind.runBinding',
                          defaultMessage: '执行',
                        }),
                      },
                      {
                        value: 'refreshNode',
                        label: intl.formatMessage({
                          id: 'pages.pageStudio.editor.action.kind.refreshNode',
                          defaultMessage: '刷新',
                        }),
                      },
                      {
                        value: 'closeModal',
                        label: intl.formatMessage({
                          id: 'pages.pageStudio.editor.chain.step.closeModal',
                          defaultMessage: '关弹窗',
                        }),
                      },
                      {
                        value: 'navigate',
                        label: intl.formatMessage({
                          id: 'pages.pageStudio.editor.chain.step.navigate',
                          defaultMessage: '跳转',
                        }),
                      },
                      {
                        value: 'showMessage',
                        label: intl.formatMessage({
                          id: 'pages.pageStudio.editor.chain.step.showMessage',
                          defaultMessage: '提示',
                        }),
                      },
                    ]}
                  />
                  <Select
                    size="small"
                    style={{ width: 150 }}
                    value={stepTargets.some((t) => t.id === step.target) ? step.target : undefined}
                    placeholder={intl.formatMessage({
                      id: 'pages.pageStudio.editor.chain.placeholder.target',
                      defaultMessage: '目标',
                    })}
                    onChange={(t) =>
                      onChange({
                        ...action,
                        chain: (action.chain ?? []).map((s2, j) =>
                          j === i ? { ...s2, target: t } : s2,
                        ),
                      })
                    }
                    options={stepTargets.map((t) => ({ value: t.id, label: nodeSummary(t) }))}
                    notFoundContent={
                      <Text type="secondary">
                        {intl.formatMessage({
                          id: 'pages.pageStudio.editor.chain.targetEmpty',
                          defaultMessage: '无',
                        })}
                      </Text>
                    }
                  />
                  <Button
                    size="small"
                    icon={<CloseOutlined />}
                    onClick={() =>
                      onChange({ ...action, chain: (action.chain ?? []).filter((_, j) => j !== i) })
                    }
                  />
                </Space.Compact>
                {(step.kind === 'runBinding' || step.kind === 'refreshNode') && (
                  <div style={{ marginTop: 4 }}>
                    {Object.entries(step.params ?? {}).map(([pk, pv], pi) => {
                      const draftKey = `${i}:${pk}`;
                      const draft = paramDrafts[draftKey];
                      const params = step.params ?? {};
                      const draftInvalid =
                        draft !== undefined &&
                        (draft.trim() === '' ||
                          (draft.trim() !== pk && params[draft.trim()] !== undefined));
                      const commitRename = () => {
                        if (draft === undefined) return;
                        const to = draft.trim();
                        // rename in place only when non-empty and collision-free
                        if (to && to !== pk && params[to] === undefined && action) {
                          onChange({
                            ...action,
                            chain: (action.chain ?? []).map((s2, j) =>
                              j === i
                                ? {
                                    ...s2,
                                    params: Object.fromEntries(
                                      Object.entries(params).map(([k, v]) => [
                                        k === pk ? to : k,
                                        v,
                                      ]),
                                    ),
                                  }
                                : s2,
                            ),
                          });
                        }
                        setParamDrafts((prev) => {
                          const next = { ...prev };
                          delete next[draftKey];
                          return next;
                        });
                      };
                      return (
                        <Space key={pi} size={4} style={{ display: 'flex', marginBottom: 4 }}>
                          <Input
                            size="small"
                            style={{ width: 90 }}
                            status={draftInvalid ? 'error' : undefined}
                            value={draft ?? pk}
                            placeholder={intl.formatMessage({
                              id: 'pages.pageStudio.editor.chain.paramNamePlaceholder',
                              defaultMessage: '参数名',
                            })}
                            onChange={(e) =>
                              setParamDrafts((prev) => ({ ...prev, [draftKey]: e.target.value }))
                            }
                            onBlur={commitRename}
                            onPressEnter={commitRename}
                          />
                          <Text type="secondary" style={{ fontSize: 11 }}>
                            =
                          </Text>
                          <ExpressionInput
                            size="small"
                            style={{ flex: 1, minWidth: 140 }}
                            value={String(pv)}
                            onChange={(v) =>
                              onChange({
                                ...action,
                                chain: (action.chain ?? []).map((s2, j) =>
                                  j === i
                                    ? { ...s2, params: { ...(step.params ?? {}), [pk]: v } }
                                    : s2,
                                ),
                              })
                            }
                            variables={exprVariables}
                            rootsOf={rootsOf}
                          />
                          <Button
                            size="small"
                            type="text"
                            danger
                            icon={<CloseOutlined />}
                            onClick={() => {
                              const params = { ...(step.params ?? {}) };
                              delete params[pk];
                              onChange({
                                ...action,
                                chain: (action.chain ?? []).map((s2, j) =>
                                  j === i ? { ...s2, params } : s2,
                                ),
                              });
                            }}
                          />
                        </Space>
                      );
                    })}
                    <Button
                      size="small"
                      type="link"
                      style={{ padding: 0, fontSize: 11 }}
                      onClick={() => {
                        const used = new Set(Object.keys(step.params ?? {}));
                        let name = 'param';
                        for (let n = 1; used.has(name); n += 1) name = `param${n}`;
                        onChange({
                          ...action,
                          chain: (action.chain ?? []).map((s2, j) =>
                            j === i
                              ? { ...s2, params: { ...(step.params ?? {}), [name]: '' } }
                              : s2,
                          ),
                        });
                      }}
                    >
                      {intl.formatMessage({
                        id: 'pages.pageStudio.editor.chain.addParam',
                        defaultMessage: '+ 添加参数',
                      })}
                    </Button>
                  </div>
                )}
              </div>
            );
          })}
          <Button
            size="small"
            type="link"
            style={{ padding: 0, fontSize: 11 }}
            onClick={() => {
              const cand = ACTIONS.refreshNode.targetFilter(nodes);
              onChange({
                ...action,
                chain: [
                  ...(action.chain ?? []),
                  { kind: 'refreshNode', target: cand[0]?.id ?? '' },
                ],
              });
            }}
          >
            {intl.formatMessage({
              id: 'pages.pageStudio.editor.chain.addStep',
              defaultMessage: '+ 添加后续动作',
            })}
          </Button>
        </div>
      )}
    </Space>
  );
}
