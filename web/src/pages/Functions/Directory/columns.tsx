import React from 'react';
import type { ProColumns } from '@ant-design/pro-components';
import { Badge, Button, Space, Tag, Tooltip, Typography } from 'antd';
import { CodeOutlined, InfoCircleOutlined, PlayCircleOutlined } from '@ant-design/icons';
import type { DirectoryPageSchema } from './schema';
import type { SummaryRow } from './types';
import { localizedText } from '@/utils/localizedText';
import VersionFloorSelect from './VersionFloorSelect';

const { Text } = Typography;

/** The module-level copy helper takes the minimal intl structure (@umijs/max does not export the IntlShape type) */
type IntlFormatter = {
  formatMessage: (
    descriptor: { id: string; defaultMessage: string },
    values?: Record<string, string | number>,
  ) => string;
};

type BuildColumnsOptions = {
  intl: IntlFormatter;
  columns: DirectoryPageSchema['columns'];
  rowActions: DirectoryPageSchema['rowActions'];
  /** All function versions appearing in the current dataset (discrete values, for the column filter options) */
  versions: string[];
  /** #26: functionId -> historical version list (threshold dropdown options, aggregated server-side) */
  versionIndex: Record<string, string[]>;
  onFloorChange: (functionId: string, minVersion: string | undefined) => void;
  onOpenDetail: (record: SummaryRow) => void;
  onOpenSchema: (id: string) => void;
  onInvoke: (record: SummaryRow) => void;
  /** Clicking the "open scope" summary goes straight to the function open-scope page */
  onOpenAssignments: () => void;
};

const rowActionIcon = {
  info: <InfoCircleOutlined />,
  code: <CodeOutlined />,
  play: <PlayCircleOutlined />,
} as const;

export const buildDirectoryColumns = ({
  intl,
  columns,
  rowActions,
  versions,
  versionIndex,
  onFloorChange,
  onOpenDetail,
  onOpenSchema,
  onInvoke,
  onOpenAssignments,
}: BuildColumnsOptions): ProColumns<SummaryRow>[] =>
  columns.map((col) => {
    if (col.key === 'id') {
      return {
        title: col.title,
        dataIndex: 'id',
        width: col.width,
        copyable: col.copyable,
        ellipsis: true,
        render: (_, record) => (
          <Space>
            <Badge status={record.enabled ? 'success' : 'default'} />
            <Text code>{record.id}</Text>
          </Space>
        ),
      } as ProColumns<SummaryRow>;
    }
    if (col.key === 'version') {
      // The version is independent, important information: it gets its own column with version filtering (no longer squeezed after the function ID)
      return {
        title: col.title,
        dataIndex: 'version',
        width: col.width,
        filters: versions.map((v) => ({ text: `v${v}`, value: v })),
        onFilter: (value, record) => record.version === value,
        render: (_, record) => (record.version ? <Tag color="blue">v{record.version}</Tag> : '-'),
      } as ProColumns<SummaryRow>;
    }
    if (col.key === 'minVersion') {
      // Function-level minimum SDK version threshold (#26): edited by the inline dropdown; options come only from the
      // server-side function historical-version index -- clicking the cell opens the dropdown; no more jumping to the settings panel
      // to type by hand. Clearing the dropdown = clearing the threshold (via DELETE).
      return {
        title: col.title,
        dataIndex: 'minVersion',
        width: col.width,
        render: (_, record) => (
          <VersionFloorSelect
            value={record.minVersion}
            options={versionIndex[record.id] ?? []}
            onChange={(next) => onFloorChange(record.id, next)}
          />
        ),
      } as ProColumns<SummaryRow>;
    }
    if (col.key === 'displayName') {
      return {
        title: col.title,
        dataIndex: 'displayName',
        width: col.width,
        ellipsis: true,
        render: (_, record) => localizedText(record.displayName, 'zh-CN', record.id),
      } as ProColumns<SummaryRow>;
    }
    if (col.key === 'summary') {
      return {
        title: col.title,
        dataIndex: 'summary',
        width: col.width,
        ellipsis: true,
        render: (_, record) => {
          const text = localizedText(record.summary, 'zh-CN', '');
          if (!text) return '-';
          const truncated = text.length > 50 ? text.slice(0, 50) + '...' : text;
          return (
            <Tooltip title={text}>
              <span>{truncated}</span>
            </Tooltip>
          );
        },
      } as ProColumns<SummaryRow>;
    }
    if (col.key === 'resource') {
      return {
        title: col.title,
        dataIndex: 'resource',
        width: col.width,
        filters: true,
        onFilter: (value, record) => record.resource === value,
        render: (_, record) => (
          <Tag color={record.resource ? 'geekblue' : 'default'}>
            {record.resource ||
              intl.formatMessage({
                id: 'pages.functionsDirectory.desc.undeclared',
                defaultMessage: '未声明',
              })}
          </Tag>
        ),
      } as ProColumns<SummaryRow>;
    }
    if (col.key === 'operation') {
      return {
        title: col.title,
        dataIndex: 'operation',
        width: col.width,
        render: (_, record) => (
          <Tag color={record.operation ? 'purple' : 'default'}>
            {record.operation ||
              intl.formatMessage({
                id: 'pages.functionsDirectory.desc.undeclared',
                defaultMessage: '未声明',
              })}
          </Tag>
        ),
      } as ProColumns<SummaryRow>;
    }
    if (col.key === 'tags') {
      return {
        title: col.title,
        dataIndex: 'tags',
        width: col.width,
        render: (_, record) => (
          <Space wrap>
            {(record.tags || []).slice(0, 3).map((tag) => (
              <Tag key={tag}>{tag}</Tag>
            ))}
            {(record.tags || []).length > 3 && <Tag>+{(record.tags || []).length - 3}</Tag>}
          </Space>
        ),
      } as ProColumns<SummaryRow>;
    }
    if (col.key === 'assignments') {
      // Open-scope summary: open/total environment whitelist counts; clicking goes straight to the "function open scope" page.
      // total=0 -> this game has no whitelist configured (open by default); undefined -> the whitelist fetch failed.
      return {
        title: col.title,
        dataIndex: 'assignmentScope',
        width: col.width,
        render: (_, record) => {
          const scope = record.assignmentScope;
          if (!scope) {
            return (
              <Tooltip
                title={intl.formatMessage({
                  id: 'pages.functionsDirectory.assignments.unknownTooltip',
                  defaultMessage: '开放范围数据拉取失败，请刷新重试',
                })}
              >
                <Text type="secondary">-</Text>
              </Tooltip>
            );
          }
          if (scope.total === 0) {
            return (
              <Tooltip
                title={intl.formatMessage({
                  id: 'pages.functionsDirectory.assignments.tooltip',
                  defaultMessage:
                    '该游戏尚未保存过环境白名单：默认开放全部函数。点击进入「函数开放范围」配置。',
                })}
              >
                <Button type="link" size="small" onClick={onOpenAssignments}>
                  {intl.formatMessage({
                    id: 'pages.functionsDirectory.assignments.defaultOpen',
                    defaultMessage: '默认开放',
                  })}
                </Button>
              </Tooltip>
            );
          }
          return (
            <Tooltip
              title={intl.formatMessage(
                {
                  id: 'pages.functionsDirectory.assignments.tooltipScoped',
                  defaultMessage:
                    '已保存白名单的 {total} 个环境中开放 {open} 个。统计口径：未保存白名单的环境默认开放全部函数。点击进入「函数开放范围」调整。',
                },
                { open: scope.open, total: scope.total },
              )}
            >
              <Button type="link" size="small" onClick={onOpenAssignments}>
                {scope.open === 0
                  ? intl.formatMessage({
                      id: 'pages.functionsDirectory.assignments.none',
                      defaultMessage: '未开放',
                    })
                  : intl.formatMessage(
                      {
                        id: 'pages.functionsDirectory.assignments.openScopes',
                        defaultMessage: '开放 {open}/{total} 环境',
                      },
                      { open: scope.open, total: scope.total },
                    )}
              </Button>
            </Tooltip>
          );
        },
      } as ProColumns<SummaryRow>;
    }
    if (col.key === 'enabled') {
      return {
        title: col.title,
        dataIndex: 'enabled',
        width: col.width,
        filters: [
          {
            text: intl.formatMessage({
              id: 'pages.functionsDirectory.state.enabled',
              defaultMessage: '启用',
            }),
            value: true,
          },
          {
            text: intl.formatMessage({
              id: 'pages.functionsDirectory.state.disabled',
              defaultMessage: '禁用',
            }),
            value: false,
          },
        ],
        onFilter: (value, record) => record.enabled === value,
        render: (_, record) => (
          <Badge
            status={record.enabled ? 'success' : 'default'}
            text={
              record.enabled
                ? intl.formatMessage({
                    id: 'pages.functionsDirectory.state.enabled',
                    defaultMessage: '启用',
                  })
                : intl.formatMessage({
                    id: 'pages.functionsDirectory.state.disabled',
                    defaultMessage: '禁用',
                  })
            }
          />
        ),
      } as ProColumns<SummaryRow>;
    }
    return {
      title: col.title,
      valueType: 'option',
      width: col.width,
      fixed: 'right',
      render: (_, record) =>
        rowActions.map((action) => (
          <Tooltip key={`${record.id}-${action.key}`} title={action.tooltip}>
            <Button
              type="link"
              size="small"
              icon={rowActionIcon[action.icon]}
              onClick={() => {
                if (action.key === 'detail') return onOpenDetail(record);
                if (action.key === 'schema') return onOpenSchema(record.id);
                return onInvoke(record);
              }}
            />
          </Tooltip>
        )),
    } as ProColumns<SummaryRow>;
  });
