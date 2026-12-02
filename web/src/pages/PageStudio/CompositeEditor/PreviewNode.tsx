import React, { useEffect, useMemo, useRef } from 'react';
import { Button, Card, Descriptions, Space, Table, Tabs, Typography } from 'antd';
import { FormattedMessage, useIntl } from '@umijs/max';
import type { FunctionDescriptor } from '@/services/api/functions';
import type { FormPresentationSpec, FormValues, JSONSchema } from '@/types/dashboard';
import SchemaFormRenderer, { type SchemaFormRendererProps } from '@/components/SchemaFormRenderer';
import { derivePresentationSpec } from '@/utils/schemaHints';
import type { PageNode } from './model';
import { rowFieldsOf } from './types';
import { FALLBACK_ROW_FIELDS } from './mockData';
import { itemsOf, payloadOf, type JSONRecord } from './previewShared';

/** Preview rendering subcomponent: node-level rendering (tables/field
 * cards/forms/dialog content) and the live static-form state. The engine
 * (state/execution/action dispatch) lives in ./PreviewRuntime; this file
 * only consumes callbacks to render. */

const { Text } = Typography;

/** Inline node rendering (preview state, no edit decorations). */
export default function PreviewNode({
  node,
  fn,
  data,
  running,
  cascadeInputs,
  onAction,
  onRowAction,
  onSubmit,
  onFormValues,
  onStaticChange,
  onSelectionChange,
  renderChild,
}: {
  node: PageNode;
  fn: FunctionDescriptor | undefined;
  data: unknown;
  running: boolean;
  /** refreshOn cascade-merged inputs (inline form initial values, aligned with the published side's sectionInputs). */
  cascadeInputs?: JSONRecord;
  onAction: (raw: unknown, ctx?: JSONRecord) => void;
  /** V5: row-action click (row field mapping -> dialog prefill); the parent handles targeting and evaluation. */
  onRowAction?: (raw: unknown, row: JSONRecord) => void;
  onSubmit: (params: JSONRecord) => void;
  /** Current form values -> page state (evaluation source for {{var.values.x}}). */
  onFormValues?: (nodeId: string, values: JSONRecord) => void;
  /** staticForm value changes (after debounce) -> preview page state. */
  onStaticChange?: (nodeId: string, values: JSONRecord) => void;
  /** V5: table selection changes -> preview page state (selectedRow/selectedRows) + selection event. */
  onSelectionChange?: (node: PageNode, rows: JSONRecord[]) => void;
  /** Container child render callback (the main component injects the execution context). */
  renderChild?: (child: PageNode) => React.ReactNode;
}) {
  const payload = useMemo(() => payloadOf(data), [data]);
  const items = useMemo(() => itemsOf(payload), [payload]);
  const intl = useIntl();
  const title = String(node.props.title ?? node.type);
  // V5: columns = declared columns/schema fields + row-action column (preview equivalent of the published behavior)
  const rowActionDrafts = useMemo(
    () =>
      Array.isArray(node.props.rowActions)
        ? (node.props.rowActions as Array<Record<string, unknown>>)
        : [],
    [node.props.rowActions],
  );
  const previewColumns = useMemo(() => {
    // BUG-033: declared columns -> schema row fields (element properties of
    // the first array-object field) -> fallback columns (unregistered
    // function). The previous fallback took top-level properties, so the
    // list shape picked up items/total (an items column bare-rendering an
    // object array crashed); unregistered meant zero columns and an empty
    // table.
    const base = (
      Array.isArray(node.props.columns) && node.props.columns.length
        ? (node.props.columns as string[])
        : rowFieldsOf(fn?.outputSchema).length
          ? rowFieldsOf(fn?.outputSchema)
          : FALLBACK_ROW_FIELDS
    )
      .slice(0, 8)
      .map((c) => ({
        title: c,
        dataIndex: c,
        ellipsis: true,
        // Bare-rendering object/array values crashes (Objects are not valid as a React child)
        render: (v: unknown): React.ReactNode =>
          v !== null && typeof v === 'object' ? JSON.stringify(v) : (v as React.ReactNode),
      }));
    if (!rowActionDrafts.length) return base;
    return [
      ...base,
      {
        title: intl.formatMessage({
          id: 'pages.pageStudio.editor.previewNode.rowActionColumn',
          defaultMessage: '操作',
        }),
        key: '__preview_row_actions',
        render: (_: unknown, row: JSONRecord) => (
          <Space size={4}>
            {rowActionDrafts.map((ra, i) => (
              <Button
                key={i}
                size="small"
                type="link"
                danger={ra.danger === true}
                onClick={() => onRowAction?.(ra, row)}
              >
                {/* ra.label is spec data echoed back; the fallback for a missing label shares the same key with PreviewRuntime */}
                {String(
                  ra.label ??
                    intl.formatMessage({
                      id: 'pages.pageStudio.editor.preview.rowActionFallback',
                      defaultMessage: '操作',
                    }),
                )}
              </Button>
            ))}
          </Space>
        ),
      },
    ];
  }, [node.props.columns, fn?.outputSchema, rowActionDrafts, onRowAction, intl]);

  if (node.type === 'text') {
    const level = String(node.props.level ?? 'p');
    const content = String(node.props.content ?? '');
    const inner =
      level === 'h2' ? (
        <Typography.Title level={4}>{content}</Typography.Title>
      ) : level === 'h3' ? (
        <Typography.Title level={5}>{content}</Typography.Title>
      ) : (
        <Text>{content}</Text>
      );
    return node.props.onClick ? (
      <span style={{ cursor: 'pointer' }} onClick={() => onAction(node.props.onClick)}>
        {inner}
      </span>
    ) : (
      inner
    );
  }

  if (node.type === 'button') {
    return (
      <Button
        type={node.props.btnStyle === 'primary' ? 'primary' : 'default'}
        danger={node.props.btnStyle === 'danger'}
        onClick={() => onAction(node.props.onClick)}
      >
        {title}
      </Button>
    );
  }

  // Tab container (V2): uncontrolled Tabs (preview-time switching does not
  // write back to the tree); container children inside a page are rendered
  // recursively via renderChild (isomorphic to the published side's
  // "tab group -> Tabs -> blocks stacked inside the page").
  if (node.type === 'tabs') {
    const pages = (node.children ?? []).filter((c) => c.type === 'container');
    if (pages.length === 0) return null;
    return (
      <Tabs
        size="small"
        items={pages.map((page, i) => ({
          key: page.id,
          label: String(
            typeof page.props.title === 'string' && page.props.title.trim()
              ? page.props.title
              : intl.formatMessage(
                  {
                    id: 'pages.pageStudio.editor.component.tabs.tabFallback',
                    defaultMessage: '页签 {n}',
                  },
                  { n: i + 1 },
                ),
          ),
          children:
            page.children && page.children.length > 0 ? (
              <Space orientation="vertical" size={8} style={{ width: '100%' }}>
                {page.children.map((c) => (
                  <React.Fragment key={c.id}>
                    {renderChild?.(c) ?? <Text type="secondary">{c.type}</Text>}
                  </React.Fragment>
                ))}
              </Space>
            ) : (
              <Text type="secondary">
                <FormattedMessage
                  id="pages.pageStudio.editor.component.tabs.emptyTab"
                  defaultMessage="空页签——拖入组件"
                />
              </Text>
            ),
        }))}
      />
    );
  }

  // fnFields click event (aligned with the published side's fireEvent(sec,'click')): the whole card is clickable
  const fieldsEl = (
    <Descriptions size="small" column={2} bordered>
      {Object.entries(payload)
        .filter(([k]) => k !== 'items' && k !== 'total')
        .slice(0, 10)
        .map(([k, v]) => (
          <Descriptions.Item key={k} label={k}>
            {/* v == null checked first: typeof null === 'object' would be
                stringified into the string "null" and the empty-value
                placeholder "-" would never be reached */}
            {v == null ? '-' : typeof v === 'object' ? JSON.stringify(v) : String(v)}
          </Descriptions.Item>
        ))}
    </Descriptions>
  );

  return (
    <Card
      size="small"
      title={title}
      loading={running}
      extra={
        (node.type === 'fnTable' || node.type === 'fnFields') && node.props.autoRun !== true ? (
          <Button size="small" onClick={() => onSubmit({})}>
            <FormattedMessage
              id="pages.pageStudio.editor.previewNode.executeButton"
              defaultMessage="执行"
            />
          </Button>
        ) : null
      }
    >
      {node.type === 'fnTable' ? (
        <Table
          size="small"
          rowKey={(_, i) => String(i)}
          pagination={{ pageSize: 10, showSizeChanger: false }}
          // Row click event (aligned with the published side's onRow -> rowClick): row serves as the evaluation context
          onRow={
            node.props.onRowClick
              ? (record) => ({
                  onClick: () => onAction(node.props.onRowClick, record as JSONRecord),
                })
              : undefined
          }
          rowSelection={{
            type: 'radio',
            onChange: (_keys, rows) => {
              // V5: write selected rows into state (synchronously) + fire the onRowSelected event action
              onSelectionChange?.(node, rows as JSONRecord[]);
            },
          }}
          columns={previewColumns}
          dataSource={items}
        />
      ) : node.type === 'fnFields' ? (
        node.props.onClick ? (
          <div style={{ cursor: 'pointer' }} onClick={() => onAction(node.props.onClick)}>
            {fieldsEl}
          </div>
        ) : (
          fieldsEl
        )
      ) : node.type === 'fnForm' ? (
        // Inline form: cascade inputs serve as initial values (aligned with
        // the published side's initialValues=sectionInputs); submission goes
        // through runNode (which merges cascade < assignments < params)
        <ModalForm
          fn={fn}
          running={running}
          initialValues={cascadeInputs}
          onValuesChange={(values) => onFormValues?.(node.id, values)}
          onSubmit={onSubmit}
          inline
        />
      ) : node.type === 'staticForm' ? (
        <StaticFormLive
          node={node}
          initialValues={undefined}
          onChange={(values) => onStaticChange?.(node.id, values)}
        />
      ) : node.type === 'container' ? (
        <Space orientation="vertical" size={8} style={{ width: '100%' }}>
          {(node.children ?? []).map((c) => (
            <React.Fragment key={c.id}>
              {renderChild?.(c) ?? <Text type="secondary">{c.type}</Text>}
            </React.Fragment>
          ))}
          {(node.children ?? []).length === 0 && (
            <Text type="secondary">
              <FormattedMessage
                id="pages.pageStudio.editor.previewNode.emptyContainer"
                defaultMessage="空容器"
              />
            </Text>
          )}
        </Space>
      ) : null}
    </Card>
  );
}

/** Form (shared by dialog and inline): reuses SchemaFormRenderer (the same
 * RJSF runtime as the published renderer), so controls and validation
 * behavior match the Invoke/operation pages. */
export function ModalForm({
  fn,
  running,
  initialValues,
  onValuesChange,
  onSubmit,
}: {
  fn: FunctionDescriptor | undefined;
  running: boolean;
  /** V5: dialog prefill initial values (evaluated results of row actions/parameterized openModal) / inline cascade inputs. */
  initialValues?: JSONRecord;
  /** Current value changes (evaluation source for {{var.values.x}}); the parent writes them into page state. */
  onValuesChange?: (values: JSONRecord) => void;
  onSubmit: (params: JSONRecord) => void | Promise<void>;
  inline?: boolean;
}) {
  const raw = fn?.inputSchema;
  const schema = raw && typeof raw === 'object' && !Array.isArray(raw) ? (raw as JSONSchema) : null;
  const spec = useMemo(() => derivePresentationSpec(schema), [schema]);
  const properties = schema?.properties;
  if (!fn || !properties || typeof properties !== 'object') {
    return (
      <Button type="primary" block loading={running} onClick={() => void onSubmit({})}>
        <FormattedMessage
          id="pages.pageStudio.editor.previewNode.confirmButton"
          defaultMessage="确认执行"
        />
      </Button>
    );
  }
  return (
    <SchemaFormRenderer
      spec={spec}
      initialValues={(initialValues ?? {}) as FormValues}
      disabled={running}
      onValuesChange={(_, all) => onValuesChange?.(all as JSONRecord)}
      onFinish={async (values) => {
        await onSubmit(values as JSONRecord);
      }}
    />
  );
}

/** Static form preview state: the same rjsf runtime as the published
 * renderer (real interactive controls), with values debounced into the
 * preview page state (driving refreshOn/action chains consumed inside the
 * preview). */
export function StaticFormLive({
  node,
  initialValues,
  onChange,
  debounceMs = 300,
}: {
  node: PageNode;
  initialValues?: JSONRecord;
  onChange?: (values: JSONRecord) => void;
  debounceMs?: number;
}) {
  const raw = node.props.staticSchema;
  const spec = useMemo<FormPresentationSpec | null>(() => {
    try {
      const schema =
        typeof raw === 'string' ? (JSON.parse(raw) as JSONSchema) : (raw as unknown as JSONSchema);
      if (!schema || typeof schema !== 'object') return null;
      return derivePresentationSpec(schema);
    } catch {
      return null;
    }
  }, [raw]);

  const timerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  useEffect(
    () => () => {
      if (timerRef.current) clearTimeout(timerRef.current);
    },
    [],
  );

  if (!spec) {
    return (
      <Text type="warning">
        {/* Same meaning as the canvas staticForm preview (invalid field-definition JSON); reuses the same key */}
        <FormattedMessage
          id="pages.pageStudio.editor.component.staticForm.preview.invalid"
          defaultMessage="字段定义 JSON 无效"
        />
      </Text>
    );
  }
  const handleValuesChange: SchemaFormRendererProps['onValuesChange'] = (_changed, all) => {
    if (timerRef.current) clearTimeout(timerRef.current);
    timerRef.current = setTimeout(() => {
      onChange?.(all as JSONRecord);
    }, debounceMs);
  };
  return (
    <SchemaFormRenderer
      spec={spec}
      initialValues={initialValues as SchemaFormRendererProps['initialValues']}
      hideSubmit
      disabled={false}
      onValuesChange={handleValuesChange}
    />
  );
}
