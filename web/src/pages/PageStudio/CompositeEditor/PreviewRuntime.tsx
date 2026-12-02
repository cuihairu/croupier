import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { App, Col, Modal, Row, Space, Switch, Tag, Typography } from 'antd';
import { FormattedMessage, useIntl } from '@umijs/max';
import type { FunctionDescriptor } from '@/services/api/functions';
import type { JSONValue } from '@/types/dashboard';
import { invokeFunction } from '@/services/api/functions';
import { resolveStepParams } from '@/components/PageRenderer';
import { parseAction, type ActionSpec, type ActionStep } from './actions';
import type { PageNode } from './model';
import { extractErrorMessage } from '@/utils/errors';
import { generateMockResponse } from './mockData';
import PreviewNode, { ModalForm } from './PreviewNode';
import { findIn, payloadOf, type JSONRecord, type StepLike } from './previewShared';

const { Text } = Typography;

/** Flatten into the auto-executable node set (including in-page children of
 * container/tabs; modal subtrees excluded — modal forms execute on
 * trigger). autoRun/refreshOn preview interactions traverse this set,
 * aligned with the published side's "in-page sections keep running data". */
function flattenInline(nodes: PageNode[]): PageNode[] {
  return nodes.flatMap((n) => (n.type === 'modal' ? [] : [n, ...flattenInline(n.children ?? [])]));
}

/**
 * Preview runtime (the in-editor equivalent of published behavior):
 * autoRun auto-executes; button.onClick actions (open dialog/execute/refresh);
 * a successful fnForm submission (inline or in-dialog) fires onSuccessRefresh;
 * tables render real data.
 * The data flow aligns with the published CompositeRenderer: function output
 * normalizes into {data} page state, form current values are written into
 * values, inputAssignments explicit mappings are evaluated, and failures keep
 * the dialog open.
 */
export default function PreviewRuntime({
  tree,
  fnById,
}: {
  tree: PageNode[];
  fnById: Map<string, FunctionDescriptor>;
}) {
  const { message, modal } = App.useApp();
  const intl = useIntl();
  const [results, setResults] = useState<Record<string, unknown>>({});
  // Cascade trigger: bumped by external events (form change, static form,
  // selection, mode switch) so refreshOnNode effect fires on value changes,
  // not just key additions. NOT bumped by runNode to prevent cascade loops.
  const cascadeTriggerRef = useRef(0);
  const [cascadeTrigger, setCascadeTrigger] = useState(0);
  const bumpCascade = useCallback(() => {
    cascadeTriggerRef.current++;
    setCascadeTrigger(cascadeTriggerRef.current);
  }, []);
  const [running, setRunning] = useState<Record<string, boolean>>({});
  const [dialogId, setDialogId] = useState<string | null>(null);
  // V5: dialog form prefill initial values (evaluated results of row
  // actions/parameterized actions, keyed by form node id)
  const [dialogInputs, setDialogInputs] = useState<Record<string, JSONRecord>>({});
  // Mock data mode (default on): fake data is synthesized from the function's
  // outputSchema without calling real functions —
  // preview is a safe in-editor environment and must not make real agent calls
  // by default (a scope mismatch would surface real routing errors like
  // "no live agent"); switching to "real data" uses the published runtime.
  const [mock, setMock] = useState(true);
  const mockRef = useRef(mock);
  mockRef.current = mock;
  // Nodes already warned about empty mock state (once per node, so autoRun
  // does not re-prompt repeatedly)
  const mockWarnedRef = useRef(new Set<string>());
  // Same-name field merged inputs of refreshOnNode cascades (same semantics as
  // the published runtime's sectionInputs).
  const cascadeInputsRef = useRef<Record<string, JSONRecord>>({});
  const runningRef = useRef<Record<string, boolean>>({});
  runningRef.current = running;

  // staticForm values: StaticFormLive debounces and merges them into results
  // (consistent with the published runtime's
  // value buffer), driving refreshOnNode interactions.
  const handleStaticChange = useCallback(
    (nodeId: string, values: JSONRecord) => {
      setResults((r) => ({ ...r, [nodeId]: { data: values } }));
      bumpCascade();
    },
    [bumpCascade],
  );

  const treeRef = useRef(tree);
  treeRef.current = tree;
  const fnRef = useRef(fnById);
  fnRef.current = fnById;

  // V5: expression evaluation space — sectionKey -> that node's runtime state
  // (isomorphic to the published runtime)
  const stateByVar = useMemo(() => {
    const state: Record<string, unknown> = {};
    const walk = (list: PageNode[]) => {
      for (const n of list) {
        const name = typeof n.props.sectionKey === 'string' ? n.props.sectionKey.trim() : '';
        if (name) state[name] = results[n.id];
        if (n.children) walk(n.children);
      }
    };
    walk(tree);
    return state;
  }, [tree, results]);
  const stateByVarRef = useRef(stateByVar);
  stateByVarRef.current = stateByVar;
  // Runtime state snapshot ref (read within the event frame for evaluation/
  // execution, avoiding stale values from setState async within the same frame)
  const resultsRef = useRef(results);

  /** Open the dialog (modal node id) and prefill its function form's initial values.
   * inputs overwrite unconditionally (replacement semantics, consistent with
   * the published openDialog) —
   * opening the same dialog via a parameterless action must not retain the
   * previous prefill;
   * it must also open unconditionally (toggle semantics would wrongly close
   * the dialog when "an action fires while the dialog is open"). */
  const openDialogPrefill = useCallback((modalId: string, inputs: JSONRecord) => {
    const modalNode = findIn(treeRef.current, modalId);
    const form = modalNode?.children?.find((c) => c.type === 'fnForm');
    if (form) {
      setDialogInputs((prev) => ({ ...prev, [form.id]: inputs }));
    }
    setDialogId(modalId);
  }, []);

  /** Explicit param mapping evaluation (aligned with the published server-side
   * inputAssignment semantics):
   * page_state -> page state var[key] read by field path (the frontend
   * equivalent of the compiled /a/b JSON Pointer); literal -> the raw value
   * (single expressions {{var.path}} are evaluated in place within preview,
   * echoing the compile-side rule "expression literals compile into
   * page_state"). */
  const evalInputAssignments = useCallback((node: PageNode): JSONRecord => {
    const raw = Array.isArray(node.props.inputAssignments)
      ? (node.props.inputAssignments as Array<Record<string, unknown>>)
      : [];
    const out: JSONRecord = {};
    for (const m of raw) {
      const param = String(m.param ?? '').replace(/^\//, '');
      if (!param) continue;
      if (m.kind === 'page_state') {
        const srcNode = findIn(treeRef.current, String(m.sourceNodeId ?? ''));
        const varName =
          typeof srcNode?.props.sectionKey === 'string' && srcNode.props.sectionKey.trim()
            ? srcNode.props.sectionKey.trim()
            : String(m.sourceNodeId ?? '');
        let cur: unknown = stateByVarRef.current[varName];
        for (const seg of String(m.field ?? '')
          .split('/')
          .filter(Boolean)) {
          cur = cur && typeof cur === 'object' ? (cur as JSONRecord)[seg] : undefined;
          if (cur === undefined) break;
        }
        out[param] = cur;
      } else {
        const v = m.value;
        out[param] =
          typeof v === 'string' && v.startsWith('{{')
            ? resolveStepParams({ [param]: v }, stateByVarRef.current)?.[param]
            : v;
      }
    }
    return out;
  }, []);

  const runNode = useCallback(
    async (node: PageNode, params: JSONRecord = {}): Promise<boolean> => {
      const fid = String(node.props.functionId ?? '');
      if (!fid) return false;
      setRunning((r) => ({ ...r, [node.id]: true }));
      try {
        // Input merge (aligned with the published runSection's
        // {...sectionInputs, ...overrides}):
        // refreshOn cascade same-name fields < inputAssignments explicit
        // mappings < action explicit params.
        const merged: JSONRecord = {
          ...(cascadeInputsRef.current[node.id] ?? {}),
          ...evalInputAssignments(node),
          ...params,
        };
        if (mockRef.current) {
          // Mock mode: synthesize fake data from the outputSchema (skipping
          // real calls and error prompts)
          const mockResp = generateMockResponse(fnRef.current.get(fid), fid);
          // Missing schema/unsupported top-level structure -> empty mock data
          // (a real published-side call would also be empty; faking data would
          // fork preview/publish) — one prompt per node is enough
          if (!mockResp && !mockWarnedRef.current.has(node.id)) {
            mockWarnedRef.current.add(node.id);
            const nodeTitle = String(node.props.title ?? fid);
            message.warning(
              intl.formatMessage(
                {
                  id: 'pages.pageStudio.editor.preview.mockNoSchema',
                  defaultMessage: `「${nodeTitle}」无可用 outputSchema（或顶层结构不支持），模拟数据为空`,
                },
                { title: nodeTitle },
              ),
            );
          }
          setResults((r) => {
            const prev = r[node.id] as Record<string, unknown> | undefined;
            const next = mockResp ?? { data: {} };
            // Preserve table selection state (selectedRow/selectedRows) across refreshes
            if (prev?.selectedRow || prev?.selectedRows) {
              return {
                ...r,
                [node.id]: {
                  ...next,
                  selectedRow: prev.selectedRow,
                  selectedRows: prev.selectedRows,
                },
              };
            }
            return { ...r, [node.id]: next };
          });
        } else {
          // Real responses normalize into {data: payload}: only
          // FunctionInvokeResponse.result is the function output — isomorphic
          // to how the published side reads {{var.data.x}} / cascade .data
          // (storing the raw response directly would leave both forever
          // undefined).
          const resp = (await invokeFunction(fid, merged as JSONValue)) as JSONRecord;
          if (typeof resp?.error === 'string' && resp.error) return false;
          setResults((r) => {
            const prev = r[node.id] as Record<string, unknown> | undefined;
            const next = { data: payloadOf(resp) };
            if (prev?.selectedRow || prev?.selectedRows) {
              return {
                ...r,
                [node.id]: {
                  ...next,
                  selectedRow: prev.selectedRow,
                  selectedRows: prev.selectedRows,
                },
              };
            }
            return { ...r, [node.id]: next };
          });
        }
        // fnForm success -> refresh downstream (failure paths do not fire).
        // Two sources (already deduped in compile output, defensively deduped
        // again in preview): props.onSuccess (canonical path) + legacy
        // props.onSuccessRefresh.
        if (node.type === 'fnForm') {
          const fired = new Set<string>();
          const fireRefresh = (raw: unknown) => {
            const act = parseAction(raw);
            if (act?.kind === 'refreshNode' && !fired.has(act.target)) {
              fired.add(act.target);
              const target = findIn(treeRef.current, act.target);
              if (target) void runNode(target, {});
            }
          };
          fireRefresh(node.props.onSuccess);
          fireRefresh(node.props.onSuccessRefresh);
        }
        return true;
      } catch (err) {
        const failedTitle = String(node.props.title ?? fid);
        message.error(
          extractErrorMessage(
            err,
            intl.formatMessage(
              {
                id: 'pages.pageStudio.editor.preview.invokeFailed',
                defaultMessage: `${failedTitle} 执行失败`,
              },
              { title: failedTitle },
            ),
          ),
        );
        // Real call failure (no agent online / missing contract) -> guide
        // enabling mock data
        if (!mockRef.current) {
          message.warning(
            intl.formatMessage({
              id: 'pages.pageStudio.editor.preview.mockSuggest',
              defaultMessage: '可开启顶部「模拟数据」安全体验完整流程（不触发真实操作）',
            }),
          );
        }
        return false;
      } finally {
        setRunning((r) => ({ ...r, [node.id]: false }));
      }
    },
    [message, intl, evalInputAssignments],
  );

  const runRef = useRef(runNode);
  runRef.current = runNode;

  /** Single-step action execution (shared by primary actions and chain steps):
   * dispatched by kind —
   * openModal/closeModal/navigate/showMessage take effect immediately;
   * runBinding/refreshNode execute the target function component (param
   * expressions evaluated).
   * Chain steps no longer just find a node to execute — otherwise
   * target-less steps like openModal/navigate would be silently dropped. */
  const runStep = useCallback(
    (step: StepLike, ctx?: JSONRecord) => {
      const kind = String(step.kind ?? 'refreshNode');
      const target = String(step.target ?? '');
      switch (kind) {
        case 'openModal': {
          const node = findIn(treeRef.current, target);
          if (!node) {
            message.warning(
              intl.formatMessage({
                id: 'pages.pageStudio.editor.preview.targetMissing',
                defaultMessage: '动作目标不存在（可能已删除）',
              }),
            );
            return;
          }
          // V5: params expression evaluation -> dialog form prefill
          openDialogPrefill(target, resolveStepParams(step.params, stateByVarRef.current, ctx));
          return;
        }
        case 'closeModal':
          // No target = close the currently open dialog; with a target = close only if it is the one currently open
          setDialogId((cur) => (cur && (!target || cur === target) ? null : cur));
          return;
        case 'navigate': {
          const url = String(step.params?.url ?? '');
          if (url) window.open(url, '_blank', 'noopener');
          return;
        }
        case 'showMessage':
          message.info(String(step.params?.message ?? ''));
          return;
        default: {
          // runBinding / refreshNode -> execute the target function component (V5: param expressions evaluated)
          const node = findIn(treeRef.current, target);
          if (!node) {
            message.warning(
              intl.formatMessage({
                id: 'pages.pageStudio.editor.preview.targetMissing',
                defaultMessage: '动作目标不存在（可能已删除）',
              }),
            );
            return;
          }
          void runRef.current(node, resolveStepParams(step.params, stateByVarRef.current, ctx));
        }
      }
    },
    [message, intl, openDialogPrefill],
  );

  const runStepRef = useRef(runStep);
  runStepRef.current = runStep;

  const handleAction = useCallback(
    (raw: unknown, ctx?: JSONRecord) => {
      const act = parseAction(raw) as (ActionSpec & StepLike) | null;
      if (!act) return;
      runStep(act, ctx);
      // Action chain: subsequent steps dispatched by kind (same-context evaluation, aligned with the published runChain)
      const chain = (raw as { chain?: ActionStep[] | undefined })?.chain ?? [];
      for (const step of chain) runStep(step, ctx);
    },
    [runStep],
  );

  /** Row action click (V5): row field mapping (row.x / {{row.x}} / bare field)
   * -> prefill the dialog, then run the row action chain (aligned with the
   * published openDialog followed by runChain, with row data as the evaluation
   * context). */
  const handleRowAction = useCallback(
    (raw: unknown, row: JSONRecord) => {
      const ra = raw as {
        label?: unknown;
        targetSection?: unknown;
        params?: Record<string, string>;
        danger?: boolean;
        chain?: ActionStep[];
      } | null;
      if (!ra?.targetSection) return;
      const modalNode = findIn(treeRef.current, String(ra.targetSection));
      if (!modalNode) {
        message.warning(
          intl.formatMessage({
            id: 'pages.pageStudio.editor.preview.targetMissing',
            defaultMessage: '动作目标不存在（可能已删除）',
          }),
        );
        return;
      }
      const inputs: JSONRecord = {};
      for (const [param, src] of Object.entries(ra.params ?? {})) {
        let field = String(src);
        // Support the editor's three forms: row.x (compiled output) /
        // {{row.x}} (expression input as typed) / bare field name
        if (field.startsWith('{{row.') && field.endsWith('}}')) field = field.slice(6, -2);
        else if (field.startsWith('row.')) field = field.slice(4);
        inputs[param] = row[field];
      }
      const openWithChain = () => {
        openDialogPrefill(String(ra.targetSection), inputs);
        for (const step of ra.chain ?? []) runStepRef.current(step, row);
      };
      if (ra.danger) {
        // ra.label is spec data echoed back; when missing, the fallback action
        // label is UI fallback text (intl)
        const label = String(
          ra.label ??
            intl.formatMessage({
              id: 'pages.pageStudio.editor.preview.rowActionFallback',
              defaultMessage: '操作',
            }),
        );
        modal.confirm({
          title: intl.formatMessage(
            {
              id: 'pages.pageStudio.editor.preview.rowActionConfirm',
              defaultMessage: `确认执行「${label}」`,
            },
            { label },
          ),
          onOk: openWithChain,
        });
        return;
      }
      openWithChain();
    },
    [message, modal, intl, openDialogPrefill],
  );

  /** Selection change (V5): synchronously written into results/the variable
   * snapshot (visible to same-frame event evaluation) ->
   * fires the onRowSelected event action (the selected row as row context). */
  const handleSelection = useCallback(
    (node: PageNode, rows: JSONRecord[]) => {
      const cur = (resultsRef.current[node.id] ?? {}) as Record<string, unknown>;
      const entry = { ...cur, selectedRow: rows[0], selectedRows: rows };
      resultsRef.current = { ...resultsRef.current, [node.id]: entry };
      setResults(resultsRef.current);
      bumpCascade();
      const name = typeof node.props.sectionKey === 'string' ? node.props.sectionKey.trim() : '';
      if (name) {
        stateByVarRef.current = { ...stateByVarRef.current, [name]: entry };
      }
      if (rows[0]) handleAction(node.props.onRowSelected, rows[0]);
    },
    [handleAction, bumpCascade],
  );

  /** Form current values written into page state results[id].values (the
   * {{var.values.x}} evaluation source) —
   * aligned with the published valuesMergeRef debounced merge (preview scale
   * is small, so a direct write suffices). */
  const handleFormValues = useCallback(
    (formNodeId: string, values: JSONRecord) => {
      setResults((r) => {
        const cur = (r[formNodeId] ?? {}) as JSONRecord;
        return { ...r, [formNodeId]: { ...cur, values } };
      });
      bumpCascade();
    },
    [bumpCascade],
  );

  // autoRun (once when entering preview)
  useEffect(() => {
    for (const n of flattenInline(tree)) {
      if (n.props.autoRun === true) void runNode(n);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  /** Mock/real mode switch: refresh the ref synchronously (effective in the
   * same frame) -> clear state -> re-run autoRun sections. */
  const applyMockMode = useCallback(
    (v: boolean) => {
      mockRef.current = v;
      setMock(v);
      setResults({});
      bumpCascade();
      cascadeInputsRef.current = {};
      for (const n of flattenInline(treeRef.current)) {
        if (n.props.autoRun === true) void runRef.current(n);
      }
    },
    [bumpCascade],
  );

  // refreshOnNode cascade: when upstream (including staticForm values)
  // produces output, rerun downstream + merge same-name fields
  // into the inputs — semantics aligned with the published runtime
  // CompositeRenderer.
  //(the node set flattens into container/tabs pages — published-side
  // sibling sections all participate in interactions.)
  useEffect(() => {
    resultsRef.current = results;
  }, [results]);
  useEffect(() => {
    const nodes = flattenInline(treeRef.current);
    for (const node of nodes) {
      const deps = Array.isArray(node.props.refreshOnNode)
        ? (node.props.refreshOnNode as unknown[]).map(String)
        : [];
      if (deps.length === 0) continue;
      // Merge fresh from deps each cycle (don't accumulate from previous cycle
      // which would retain stale fields when upstream removes them)
      const merged: JSONRecord = {};
      for (const dep of deps) {
        const depData = (resultsRef.current[dep] as { data?: JSONRecord } | undefined)?.data;
        if (depData) Object.assign(merged, depData);
      }
      cascadeInputsRef.current[node.id] = merged;
    }
    for (const node of nodes) {
      const deps = Array.isArray(node.props.refreshOnNode)
        ? (node.props.refreshOnNode as unknown[]).map(String)
        : [];
      if (deps.length === 0) continue;
      if (String(node.props.display ?? '') === 'dialog') continue;
      const depChanged = deps.some((dep) => dep in resultsRef.current);
      if (depChanged && !runningRef.current[node.id]) {
        void runRef.current(node, cascadeInputsRef.current[node.id] ?? {});
      }
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [cascadeTrigger]); // external-event-driven trigger, not results object

  const inline = tree.filter((n) => n.type !== 'modal');
  const modals = tree.filter((n) => n.type === 'modal');
  const openModal = modals.find((m) => m.id === dialogId);
  const openForms = (openModal?.children ?? []).filter((c) => c.type === 'fnForm');

  return (
    <>
      {/* Preview toolbar: the mode stays visible — mock = safe exploration (no side effects), real = published behavior */}
      <div style={{ marginBottom: 12, display: 'flex', alignItems: 'center', gap: 8 }}>
        <Tag color="orange" style={{ marginRight: 0 }}>
          <FormattedMessage id="pages.pageStudio.editor.preview.modeTag" defaultMessage="预览" />
        </Tag>
        <Text type="secondary" style={{ fontSize: 12 }}>
          <FormattedMessage
            id="pages.pageStudio.editor.preview.dataSource"
            defaultMessage="数据来源"
          />
        </Text>
        <Switch
          size="small"
          checked={mock}
          onChange={(v) => {
            applyMockMode(v);
            message.info(
              v
                ? intl.formatMessage({
                    id: 'pages.pageStudio.editor.preview.mockEnabledHint',
                    defaultMessage: '模拟数据：按 outputSchema 生成假数据，不触发真实操作',
                  })
                : intl.formatMessage({
                    id: 'pages.pageStudio.editor.preview.realEnabledHint',
                    defaultMessage: '真实调用：将实际执行函数（注意操作类函数有真实副作用）',
                  }),
            );
          }}
        />
        <Tag
          color={mock ? 'orange' : 'default'}
          style={{ marginRight: 0 }}
          data-mock-state={mock ? 'mock' : 'real'}
        >
          {mock ? (
            <FormattedMessage
              id="pages.pageStudio.editor.preview.mockTag"
              defaultMessage="模拟中"
            />
          ) : (
            <FormattedMessage
              id="pages.pageStudio.editor.preview.realTag"
              defaultMessage="真实调用"
            />
          )}
        </Tag>
        <Text type="secondary" style={{ fontSize: 11 }}>
          {mock ? (
            <FormattedMessage
              id="pages.pageStudio.editor.preview.mockHint"
              defaultMessage="假数据按函数 outputSchema 动态生成，可安全验证绑定/联动/弹窗预填"
            />
          ) : (
            <FormattedMessage
              id="pages.pageStudio.editor.preview.realHint"
              defaultMessage="实际执行函数——操作类函数（如发邮件）将产生真实副作用"
            />
          )}
        </Text>
      </div>
      <Row gutter={[12, 12]}>
        {inline.map((node) => (
          <Col key={node.id} span={Number(node.props.span ?? 24) || 24}>
            <PreviewNode
              node={node}
              fn={node.props.functionId ? fnById.get(String(node.props.functionId)) : undefined}
              data={results[node.id]}
              running={running[node.id] || false}
              cascadeInputs={cascadeInputsRef.current[node.id]}
              onAction={handleAction}
              onRowAction={handleRowAction}
              onSubmit={(params) => void runNode(node, params)}
              onFormValues={handleFormValues}
              onStaticChange={handleStaticChange}
              onSelectionChange={handleSelection}
              renderChild={(child) => (
                <PreviewNode
                  node={child}
                  fn={
                    child.props.functionId ? fnById.get(String(child.props.functionId)) : undefined
                  }
                  data={results[child.id]}
                  running={running[child.id] || false}
                  cascadeInputs={cascadeInputsRef.current[child.id]}
                  onAction={handleAction}
                  onRowAction={handleRowAction}
                  onSubmit={(params) => void runNode(child, params)}
                  onFormValues={handleFormValues}
                  onStaticChange={handleStaticChange}
                  onSelectionChange={handleSelection}
                />
              )}
            />
          </Col>
        ))}
      </Row>

      {openModal && (
        <Modal
          title={String(
            openModal.props.title ??
              intl.formatMessage({
                id: 'pages.pageStudio.editor.preview.modalTitleFallback',
                defaultMessage: '弹窗',
              }),
          )}
          open
          onCancel={() => setDialogId(null)}
          footer={null}
          destroyOnHidden
          width={
            openModal.props.width === 'narrow' ? 420 : openModal.props.width === 'wide' ? 720 : 560
          }
        >
          {openForms.length > 0 ? (
            <Space orientation="vertical" size={16} style={{ width: '100%' }}>
              {openForms.map((form) => (
                <ModalForm
                  key={form.id}
                  fn={fnById.get(String(form.props.functionId))}
                  running={running[form.id] || false}
                  initialValues={dialogInputs[form.id]}
                  onValuesChange={(values) => handleFormValues(form.id, values)}
                  onSubmit={async (params) => {
                    // On failure: keep the dialog open (params can be adjusted and retried), with no
                    // success toast — aligned with the published behavior of
                    // "not closing the dialog when runSection throws".
                    const ok = await runNode(form, params);
                    if (!ok) return;
                    setDialogId(null);
                    // openModal.props.title is spec data echoed back; when missing, the
                    // fallback action label reuses the component's default title
                    // key (component.modal.defaultTitle, same semantics as canvas preview)
                    const doneTitle = String(
                      openModal.props.title ??
                        intl.formatMessage({
                          id: 'pages.pageStudio.editor.component.modal.defaultTitle',
                          defaultMessage: '操作',
                        }),
                    );
                    message.success(
                      intl.formatMessage(
                        {
                          id: 'pages.pageStudio.editor.preview.dialogExecuted',
                          defaultMessage: `${doneTitle} 执行成功`,
                        },
                        { title: doneTitle },
                      ),
                    );
                  }}
                />
              ))}
            </Space>
          ) : (
            <Text type="secondary">
              <FormattedMessage
                id="pages.pageStudio.editor.preview.dialogEmpty"
                defaultMessage="弹窗没有内容——编辑态拖入函数表单"
              />
            </Text>
          )}
        </Modal>
      )}
    </>
  );
}

// Constant-form live state consumed externally by template preview, etc. (the historical export path is unchanged, so tests need zero changes)
export { StaticFormLive } from './PreviewNode';
