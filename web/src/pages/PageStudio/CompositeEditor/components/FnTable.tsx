import { Table, Tag, Typography } from 'antd';
import { FormattedMessage, getIntl, useIntl } from '@umijs/max';
import type { ComponentDef } from '../registry';
import { EVENTS } from '../actions';
import { localizedText } from '@/utils/localizedText';
import { schemaProperties } from '../types';
import { cascadePolicySchema, commonFnSchema, spanSchema, visibleWhenSchema } from './shared';

const { Text } = Typography;

// Display titles for name/icon/propSchema resolve through getIntl (module-level evaluation; precedent services/api/bugs.ts);
// scaffold titles are persisted payloads (default titles generated from the function contract) and stay untouched.
const intl = getIntl();

export const fnTable: ComponentDef = {
  type: 'fnTable',
  name: intl.formatMessage({
    id: 'pages.pageStudio.editor.component.fnTable.name',
    defaultMessage: '函数表格',
  }),
  icon: (
    <Tag color="blue">
      <FormattedMessage id="pages.pageStudio.editor.component.fnTable.icon" defaultMessage="表格" />
    </Tag>
  ),
  category: 'function',
  events: [EVENTS.onRowClick, EVENTS.onRowSelected],
  propSchema: ({ fn, allFns }) => {
    const cols = schemaProperties(fn?.outputSchema);
    return commonFnSchema(fn, allFns, {
      span: spanSchema(),
      autoRun: {
        type: 'boolean',
        title: intl.formatMessage({
          id: 'pages.pageStudio.editor.component.fn.autoRun',
          defaultMessage: '进入页面自动执行',
        }),
        default: true,
      },
      ...(cols.length
        ? {
            columns: {
              type: 'array',
              title: intl.formatMessage({
                id: 'pages.pageStudio.editor.component.fnTable.prop.columns',
                defaultMessage: '展示列',
              }),
              format: 'columns',
              items: { type: 'string', enum: cols },
              default: cols,
            },
          }
        : {}),
      // Server-side pagination (D3): when enabled the published table fetches page by page via page/pageSize/offset,
      // the same contract as the resource page's listView.pagination (the renderer's clamp and defaults match).
      pagination: {
        type: 'object',
        title: intl.formatMessage({
          id: 'pages.pageStudio.editor.component.fnTable.prop.pagination',
          defaultMessage: '服务端分页',
        }),
        additionalProperties: false,
        properties: {
          enabled: {
            type: 'boolean',
            title: intl.formatMessage({
              id: 'pages.pageStudio.editor.component.fnTable.prop.pagination.enabled',
              defaultMessage: '启用服务端分页',
            }),
            default: false,
          },
          defaultSize: {
            type: 'integer',
            title: intl.formatMessage({
              id: 'pages.pageStudio.editor.component.fnTable.prop.pagination.defaultSize',
              defaultMessage: '每页条数',
            }),
            minimum: 1,
            maximum: 200,
            default: 10,
          },
          pageSizes: {
            type: 'array',
            title: intl.formatMessage({
              id: 'pages.pageStudio.editor.component.fnTable.prop.pagination.pageSizes',
              defaultMessage: '可选每页条数',
            }),
            uniqueItems: true,
            items: { type: 'integer', minimum: 1, maximum: 200 },
            default: [10, 20, 50],
          },
        },
      },
      rowActions: {
        type: 'array',
        title: intl.formatMessage({
          id: 'pages.pageStudio.editor.component.fnTable.prop.rowActions',
          defaultMessage: '行操作',
        }),
        format: 'rowActions',
      },
      // Row selection (the D2 batch-target check): with multiple=true the published table enables checkbox
      // multi-select + a selection bar (cross-page retention / counts / target list / clear / filter-change check). The row identity
      // column must be a stable unique field of the output schema -- cross-page selection retention in multi-select needs stable keys
      // (when absent the renderer falls back from the table's identity column to the row index; keys can misalign across pages).
      selection: {
        type: 'object',
        title: intl.formatMessage({
          id: 'pages.pageStudio.editor.component.fnTable.prop.selection',
          defaultMessage: '行选择',
        }),
        additionalProperties: false,
        properties: {
          multiple: {
            type: 'boolean',
            title: intl.formatMessage({
              id: 'pages.pageStudio.editor.component.fnTable.prop.selection.multiple',
              defaultMessage: '启用多选（目标可核对）',
            }),
            default: false,
          },
          identityKey: {
            type: 'string',
            title: intl.formatMessage({
              id: 'pages.pageStudio.editor.component.fnTable.prop.selection.identityKey',
              defaultMessage: '行身份列（多选必须）',
            }),
            ...(cols.length
              ? { enum: cols, enumNames: cols }
              : {
                  description: intl.formatMessage({
                    id: 'pages.pageStudio.editor.component.fnTable.prop.selection.identityKeyHint',
                    defaultMessage: '列来自输出 schema',
                  }),
                }),
          },
        },
      },
      visibleWhen: visibleWhenSchema(),
      cascadePolicy: cascadePolicySchema(),
    });
  },
  scaffold: (fn) => ({
    functionId: fn?.id ?? '',
    title: localizedText(fn?.summary, 'zh-CN', fn?.id ?? '表格') || '表格',
    span: 24,
    autoRun: true,
    columns: schemaProperties(fn?.outputSchema),
  }),
  Preview: ({ node, fn }) => {
    const intlPreview = useIntl();
    const cols = (
      Array.isArray(node.props.columns)
        ? (node.props.columns as string[])
        : schemaProperties(fn?.outputSchema)
    ).slice(0, 6);
    return (
      <Table
        size="small"
        rowKey={(_, i) => String(i)}
        pagination={false}
        columns={cols.map((c) => ({ title: c, dataIndex: c, ellipsis: true }))}
        locale={{
          emptyText: (
            <Text type="secondary" style={{ fontSize: 11 }}>
              {intlPreview.formatMessage({
                id: 'pages.pageStudio.editor.component.fnTable.preview.emptyHint',
                defaultMessage: '列来自输出 schema；试跑/预览后显示真实数据',
              })}
            </Text>
          ),
        }}
      />
    );
  },
};
