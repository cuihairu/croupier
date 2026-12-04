import React, { useEffect, useMemo, useState } from 'react';
import { Alert, Button, Card, Empty, Input, Space, Tabs, Tooltip, Typography } from 'antd';
import { DeleteOutlined } from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import SchemaFormRenderer from '@/components/SchemaFormRenderer';
import type { FunctionDescriptor } from '@/services/api/functions';
import { getComponent } from './registry';
import type { PageNode } from './model';
import type { JSONSchema } from '@/types/dashboard';
import { collectVarNames, isValidVarName } from './varname';
import ActionEditor from './ActionEditor';
import RowActionsEditor from './RowActionsEditor';
import ParamMappingEditor, { type InputAssignment } from './ParamMappingEditor';
import ConstantFieldsEditor from './ConstantFieldsEditor';
import ConditionEditor, { type VisibleWhenProp } from './ConditionEditor';
import { schemaProperties } from './types';

const { Text } = Typography;

/** Props panel: reads the selected component's propSchema -> rendered via rjsf (the shape of amis panelControls).
 * Appsmith-style split: the config / actions tabs; selecting a button auto-switches to "actions". */
export default function PropsPanel({
  node,
  nodes,
  allFns,
  fnById,
  onPatch,
  onRenameVariable,
  onDelete,
  onCreateModal,
  onOpenBinding,
}: {
  node: PageNode | undefined;
  nodes: PageNode[];
  allFns: FunctionDescriptor[];
  fnById: Map<string, FunctionDescriptor>;
  onPatch: (patch: Record<string, unknown>) => void;
  /** V5: variable rename (references in the tree are rewritten in sync); invalid/conflicting names are intercepted here by validation first. */
  onRenameVariable?: (newName: string) => void;
  onDelete: () => void;
  /** Inline creation for button actions when there is no modal (create modal + attach form + bind). */
  onCreateModal?: (fn: FunctionDescriptor) => void;
  /** T9: "unbind" for unbound functions -- opens the in-editor binding drawer. */
  onOpenBinding?: (fn: FunctionDescriptor) => void;
}) {
  const intl = useIntl();
  const def = node ? getComponent(node.type) : undefined;
  const [activeTab, setActiveTab] = useState<string>('config');

  // selecting a button auto-switches to the "actions" tab (users usually pick a button precisely to configure its events)
  useEffect(() => {
    if (node?.type === 'button') setActiveTab('actions');
    else setActiveTab('config');
  }, [node?.id, node?.type]);

  const schema = useMemo(
    () =>
      def
        ? def.propSchema({
            nodes,
            fnById,
            allFns,
            fn: node?.props.functionId ? fnById.get(String(node.props.functionId)) : undefined,
          })
        : undefined,
    [def, nodes, fnById, allFns, node?.props.functionId],
  );

  const fn = node?.props.functionId ? fnById.get(String(node.props.functionId)) : undefined;

  if (!node || !def || !schema) {
    return (
      <Card
        size="small"
        title={
          <Text strong>
            {intl.formatMessage({
              id: 'pages.pageStudio.editor.props.title',
              defaultMessage: '属性',
            })}
          </Text>
        }
        styles={{ body: { padding: 16 } }}
      >
        <Empty
          description={intl.formatMessage({
            id: 'pages.pageStudio.editor.props.emptyHint',
            defaultMessage: '点击画布组件进行配置',
          })}
          image={Empty.PRESENTED_IMAGE_SIMPLE}
        />
      </Card>
    );
  }

  const props = (schema.properties ?? {}) as Record<string, JSONSchema>;
  const fmt = (k: string) => (props[k] as { format?: string })?.format;
  const staticSchemaKeys = Object.keys(props).filter((k) => fmt(k) === 'staticSchema');
  const conditionKeys = Object.keys(props).filter((k) => fmt(k) === 'condition');
  const plainKeys = Object.keys(props).filter((k) => !fmt(k));
  const rowActionsKeys = Object.keys(props).filter((k) => fmt(k) === 'rowActions');
  const events = def.events ?? [];
  const hasActions = rowActionsKeys.length > 0 || events.length > 0;
  const plainSchema: JSONSchema = {
    ...schema,
    properties: Object.fromEntries(plainKeys.map((k) => [k, props[k]])),
  };

  return (
    <Card
      size="small"
      title={
        <Space size={6}>
          {def.icon}
          <Text strong>{def.name}</Text>
        </Space>
      }
      extra={
        <Button size="small" type="text" danger icon={<DeleteOutlined />} onClick={onDelete} />
      }
      styles={{ body: { padding: 8, height: 'calc(100vh - 220px)', overflow: 'hidden' } }}
    >
      <Tabs
        size="small"
        activeKey={hasActions ? activeTab : 'config'}
        onChange={setActiveTab}
        style={{ height: '100%' }}
        items={[
          {
            key: 'config',
            label: intl.formatMessage({
              id: 'pages.pageStudio.editor.props.tab.config',
              defaultMessage: '配置',
            }),
            forceRender: true,
            children: (
              <div style={{ maxHeight: 'calc(100vh - 300px)', overflow: 'auto', paddingRight: 4 }}>
                {fn?.executionState === 'unbound' && onOpenBinding && (
                  <Alert
                    type="warning"
                    showIcon
                    style={{ marginBottom: 12 }}
                    title={intl.formatMessage({
                      id: 'pages.pageStudio.editor.binding.unboundLabel',
                      defaultMessage: '执行器：未绑定',
                    })}
                    description={intl.formatMessage({
                      id: 'pages.pageStudio.editor.binding.unboundDesc',
                      defaultMessage:
                        '该组件引用的函数来自上传物料，尚未绑定运行时执行器；发布后执行将被阻断（409 executor_unbound）。',
                    })}
                    action={
                      <Button size="small" type="primary" onClick={() => onOpenBinding(fn)}>
                        {intl.formatMessage({
                          id: 'pages.pageStudio.editor.binding.goBind',
                          defaultMessage: '去绑定',
                        })}
                      </Button>
                    }
                  />
                )}
                {staticSchemaKeys.map((key) => (
                  <div key={key} style={{ marginBottom: 12 }}>
                    <Typography.Text
                      type="secondary"
                      style={{ fontSize: 11, display: 'block', marginBottom: 4 }}
                    >
                      {(props[key] as { title?: string })?.title ?? key}
                    </Typography.Text>
                    <ConstantFieldsEditor
                      value={
                        typeof node.props[key] === 'string'
                          ? (node.props[key] as string)
                          : JSON.stringify(node.props[key] ?? {}, null, 2)
                      }
                      onChange={(v) => onPatch({ [key]: v })}
                    />
                  </div>
                ))}
                {(def.category === 'function' ||
                  node.type.startsWith('fn') ||
                  node.type === 'staticForm') && (
                  <VarNameInput
                    node={node}
                    nodes={nodes}
                    onPatch={onPatch}
                    onRename={onRenameVariable}
                  />
                )}
                {(def.category === 'function' || node.type.startsWith('fn')) && (
                  <div style={{ marginBottom: 12 }}>
                    <Typography.Text
                      type="secondary"
                      style={{ fontSize: 11, display: 'block', marginBottom: 4 }}
                    >
                      {intl.formatMessage({
                        id: 'pages.pageStudio.editor.props.paramMappingLabel',
                        defaultMessage: '参数映射',
                      })}
                    </Typography.Text>
                    <ParamMappingEditor
                      fn={fn}
                      nodes={nodes}
                      selfId={node.id}
                      fnById={fnById}
                      value={(node.props.inputAssignments as InputAssignment[] | undefined) ?? []}
                      onChange={(v) =>
                        onPatch({ inputAssignments: v } as unknown as Record<string, unknown>)
                      }
                    />
                  </div>
                )}
                {conditionKeys.map((key) => (
                  <div key={key} style={{ marginBottom: 12 }}>
                    <Typography.Text
                      type="secondary"
                      style={{ fontSize: 11, display: 'block', marginBottom: 4 }}
                    >
                      {(props[key] as { title?: string })?.title ?? key}
                    </Typography.Text>
                    <ConditionEditor
                      value={node.props[key] as VisibleWhenProp | undefined}
                      onChange={(v) => onPatch({ [key]: v })}
                      nodes={nodes}
                      selfId={node.id}
                      fnById={fnById}
                    />
                  </div>
                ))}
                {plainKeys.length > 0 && (
                  <SchemaFormRenderer
                    spec={{ jsonSchema: plainSchema, layout: 'vertical' }}
                    initialValues={node.props as Record<string, never>}
                    hideSubmit
                    onValuesChange={(_, all) => {
                      // the SchemaFormRenderer contract: (changedValues, allValues) and the first argument
                      // is always {} (see its handleChangeEvent) -- the second argument must be used, otherwise edits
                      // never land in the tree. Only keys that differ from the current value are emitted, so every keystroke does not write the entire props
                      // in full (the rebind branch decides by functionId change, so a full write-back would be harmless,
                      // but the diff gives more precise semantics).
                      const next = all as Record<string, unknown>;
                      const patch: Record<string, unknown> = {};
                      for (const k of plainKeys) {
                        if (!Object.is(node.props[k], next[k])) patch[k] = next[k];
                      }
                      if (Object.keys(patch).length > 0) onPatch(patch);
                    }}
                  />
                )}
                {plainKeys.length === 0 && staticSchemaKeys.length === 0 && (
                  <Empty
                    image={Empty.PRESENTED_IMAGE_SIMPLE}
                    description={intl.formatMessage({
                      id: 'pages.pageStudio.editor.props.noFields',
                      defaultMessage: '无配置字段',
                    })}
                  />
                )}
              </div>
            ),
          },
          ...(hasActions
            ? [
                {
                  key: 'actions',
                  label: intl.formatMessage({
                    id: 'pages.pageStudio.editor.props.tab.actions',
                    defaultMessage: '动作',
                  }),
                  forceRender: true,
                  children: (
                    <div
                      style={{
                        maxHeight: 'calc(100vh - 300px)',
                        overflow: 'auto',
                        paddingRight: 4,
                      }}
                    >
                      {events.map((ev) => (
                        <div key={ev.name} style={{ marginBottom: 16 }}>
                          <Typography.Text
                            type="secondary"
                            style={{ fontSize: 11, display: 'block', marginBottom: 4 }}
                          >
                            {ev.label}（{ev.name}）
                          </Typography.Text>
                          <ActionEditor
                            value={node.props[ev.name]}
                            nodes={nodes}
                            allFns={allFns}
                            fnById={fnById}
                            onCreateModal={onCreateModal}
                            onChange={(v) => onPatch({ [ev.name]: v ?? undefined })}
                          />
                        </div>
                      ))}
                      {rowActionsKeys.map((key) => (
                        <div key={key} style={{ marginBottom: 12 }}>
                          <Typography.Text
                            type="secondary"
                            style={{ fontSize: 11, display: 'block', marginBottom: 4 }}
                          >
                            {intl.formatMessage({
                              id: 'pages.pageStudio.editor.props.rowActionsTitle',
                              defaultMessage: '行操作（行尾按钮打开弹窗表单）',
                            })}
                          </Typography.Text>
                          <RowActionsEditor
                            value={node.props[key]}
                            nodes={nodes}
                            fnById={fnById}
                            rowFields={schemaProperties(
                              node.props.functionId
                                ? fnById.get(String(node.props.functionId))?.outputSchema
                                : undefined,
                            )}
                            onChange={(v) => onPatch({ [key]: v ?? [] })}
                          />
                        </div>
                      ))}
                    </div>
                  ),
                },
              ]
            : []),
        ]}
      />
    </Card>
  );
}

/** V5 variable-name input (§3.2): format + uniqueness validation; submitting a rename rewrites in-tree references in sync.
 * Legacy keys read back from old pages (e.g. player.list, non-camelCase) show an amber notice and are not forcibly rewritten. */
function VarNameInput({
  node,
  nodes,
  onPatch,
  onRename,
}: {
  node: PageNode;
  nodes: PageNode[];
  onPatch: (patch: Record<string, unknown>) => void;
  onRename?: (newName: string) => void;
}) {
  const intl = useIntl();
  const declared = typeof node.props.sectionKey === 'string' ? node.props.sectionKey : '';
  const [draft, setDraft] = useState(declared);
  const [touched, setTouched] = useState(false);
  useEffect(() => {
    setDraft(declared);
    setTouched(false);
  }, [node.id, declared]);

  const others = useMemo(() => {
    const names = collectVarNames(nodes);
    names.delete(declared);
    return names;
  }, [nodes, declared]);

  const edited = touched && draft !== declared;
  const formatError = edited && draft !== '' && !isValidVarName(draft);
  const conflictError = edited && draft !== '' && others.has(draft);
  const legacy = !!declared && !isValidVarName(declared);
  const invalid = formatError || conflictError;

  const commit = () => {
    setTouched(false);
    const next = draft.trim();
    if (next === declared || invalid || next === '') return;
    // with onRenameVariable, references are rewritten in sync; otherwise it degrades to a direct patch (references untouched)
    if (onRename) onRename(next);
    else onPatch({ sectionKey: next });
  };

  return (
    <div style={{ marginBottom: 12 }}>
      <Typography.Text type="secondary" style={{ fontSize: 11, display: 'block', marginBottom: 4 }}>
        {intl.formatMessage({
          id: 'pages.pageStudio.editor.props.varName.label',
          defaultMessage: '变量名（页面内唯一；表达式/refreshOn/参数映射按此引用）',
        })}
      </Typography.Text>
      <Input
        size="small"
        allowClear
        placeholder={intl.formatMessage({
          id: 'pages.pageStudio.editor.props.varName.placeholder',
          defaultMessage: '留空自动分配',
        })}
        value={draft}
        onChange={(e) => {
          setDraft(e.target.value);
          setTouched(true);
        }}
        onBlur={commit}
        onPressEnter={(e) => (e.target as HTMLInputElement).blur()}
        status={invalid ? 'error' : undefined}
        suffix={
          edited && !invalid ? (
            <Text type="secondary" style={{ fontSize: 11 }}>
              {intl.formatMessage({
                id: 'pages.pageStudio.editor.props.varName.renameHint',
                defaultMessage: '回车确认改名（同步重写引用）',
              })}
            </Text>
          ) : undefined
        }
      />
      {formatError && (
        <Text type="danger" style={{ fontSize: 11, display: 'block', marginTop: 2 }}>
          {intl.formatMessage({
            id: 'pages.pageStudio.editor.props.varName.formatError',
            defaultMessage: '格式：小写字母开头的 camelCase（仅 ASCII 字母数字）',
          })}
        </Text>
      )}
      {conflictError && (
        <Text type="danger" style={{ fontSize: 11, display: 'block', marginTop: 2 }}>
          {intl.formatMessage({
            id: 'pages.pageStudio.editor.props.varName.conflictError',
            defaultMessage: '与其他组件的变量名冲突',
          })}
        </Text>
      )}
      {legacy && !edited && (
        <Tooltip
          title={intl.formatMessage({
            id: 'pages.pageStudio.editor.props.varName.legacyTooltip',
            defaultMessage: '旧页面区块 key，保留原样即可继续被引用；改名后将同步重写全部引用',
          })}
        >
          <Text type="warning" style={{ fontSize: 11, display: 'block', marginTop: 2 }}>
            {intl.formatMessage({
              id: 'pages.pageStudio.editor.props.varName.legacyHint',
              defaultMessage: '旧 key（非 camelCase）——表达式仍可引用',
            })}
          </Text>
        </Tooltip>
      )}
    </div>
  );
}
