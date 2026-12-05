import React from 'react';
import type { Dispatch, SetStateAction } from 'react';
import type { ProColumns } from '@ant-design/pro-components';
import { Badge, Button, Progress, Space, Tag, Tooltip, Typography } from 'antd';
import {
  CheckCircleOutlined,
  DeleteOutlined,
  EditOutlined,
  SettingOutlined,
} from '@ant-design/icons';
import { FormattedMessage } from '@umijs/max';
import type { AssignmentPageSchema } from './pageSchema';
import type { AssignmentGroup, AssignmentItem } from './types';
import { formatDateTime } from './utils';

/** The minimal structure the module-level copy helpers accept for intl (@umijs/max does not export the IntlShape type) */
type IntlFormatter = {
  formatMessage: (
    descriptor: { id: string; defaultMessage: string },
    values?: Record<string, string | number>,
  ) => string;
};

type BuildColumnsOptions = {
  intl: IntlFormatter;
  canWrite: boolean;
  selected: string[];
  setSelected: Dispatch<SetStateAction<string[]>>;
  listColumns: AssignmentPageSchema['listColumns'];
  rowActions: AssignmentPageSchema['rowActions'];
  onOpenDetail: (id: string) => void;
};

export const buildAssignmentColumns = ({
  intl,
  canWrite,
  selected,
  setSelected,
  listColumns,
  rowActions,
  onOpenDetail,
}: BuildColumnsOptions): ProColumns<AssignmentItem>[] =>
  listColumns.map((col) => {
    if (col.key === 'id') {
      return {
        title: col.title,
        dataIndex: 'id',
        width: col.width,
        copyable: col.copyable,
        render: (_, record) => (
          <Space>
            <Badge status={record.status === 'active' ? 'success' : 'default'} />
            {/* Functions disabled by the catalog master switch: grayed out + a "disabled" badge (hover for the reason) */}
            <Typography.Text type={record.directoryDisabled ? 'secondary' : undefined}>
              {record.id}
            </Typography.Text>
            {record.directoryDisabled && (
              <Tooltip
                title={intl.formatMessage({
                  id: 'pages.assignments.directoryDisabled.tooltip',
                  defaultMessage: '由函数目录总开关禁用，本页不可勾选；请到函数目录重新启用',
                })}
              >
                <Tag color="default">
                  {intl.formatMessage({
                    id: 'pages.assignments.directoryDisabled.tag',
                    defaultMessage: '已禁用',
                  })}
                </Tag>
              </Tooltip>
            )}
          </Space>
        ),
      } as ProColumns<AssignmentItem>;
    }
    if (col.key === 'name') {
      return {
        title: col.title,
        dataIndex: 'name',
        width: col.width,
        ellipsis: true,
        render: (_, record) => (
          <Typography.Text
            type={record.directoryDisabled ? 'secondary' : undefined}
            delete={record.directoryDisabled}
          >
            {record.name}
          </Typography.Text>
        ),
      } as ProColumns<AssignmentItem>;
    }
    if (col.key === 'version') {
      return {
        title: col.title,
        dataIndex: 'version',
        width: col.width,
        render: (text) => <Tag color="blue">{text || '-'}</Tag>,
      } as ProColumns<AssignmentItem>;
    }
    if (col.key === 'status') {
      return {
        title: col.title,
        dataIndex: 'status',
        width: col.width,
        render: (text) => {
          const config = {
            active: {
              color: 'success',
              text: intl.formatMessage({
                id: 'pages.assignments.column.status.active',
                defaultMessage: '已启用',
              }),
            },
            disabled: {
              color: 'default',
              text: intl.formatMessage({
                id: 'pages.assignments.column.status.disabled',
                defaultMessage: '未启用',
              }),
            },
          } as const;
          const c = config[text as keyof typeof config] || config.disabled;
          return <Tag color={c.color}>{c.text}</Tag>;
        },
      } as ProColumns<AssignmentItem>;
    }
    if (col.key === 'capability') {
      return {
        title: col.title,
        width: col.width,
        render: (_, record) => {
          return (
            <Space wrap size={[4, 6]}>
              <Tag color={record.resource ? 'blue' : 'default'}>
                {record.resource ||
                  intl.formatMessage({
                    id: 'pages.assignments.column.resourceUnset',
                    defaultMessage: '未声明',
                  })}
              </Tag>
              {record.operation ? <Tag color="purple">{record.operation}</Tag> : null}
            </Space>
          );
        },
      } as ProColumns<AssignmentItem>;
    }
    if (col.key === 'assignedAt') {
      return {
        title: col.title,
        dataIndex: 'assignedAt',
        width: col.width,
        render: (text) => formatDateTime(text as string | number | Date | undefined),
      } as ProColumns<AssignmentItem>;
    }
    return {
      title: col.title,
      width: col.width,
      fixed: 'right',
      render: (_, record) => {
        const iconMap = {
          check: <CheckCircleOutlined />,
          delete: <DeleteOutlined />,
          setting: <SettingOutlined />,
          edit: <EditOutlined />,
        } as const;

        const isVisible = (visibleWhen: 'isActive' | 'notActive' | undefined) => {
          if (!visibleWhen) return true;
          if (visibleWhen === 'isActive') return record.status === 'active';
          return record.status !== 'active';
        };

        // Functions disabled by the catalog master switch: checkbox actions (enable/disable) are hidden, leaving only details
        const isSelectable = !record.directoryDisabled;

        const runAction = (key: AssignmentPageSchema['rowActions'][number]['key']) => {
          if (key === 'enable') {
            setSelected([...selected, record.id]);
            return;
          }
          if (key === 'disable') {
            setSelected(selected.filter((id) => id !== record.id));
            return;
          }
          if (key === 'detail') {
            onOpenDetail(record.id);
          }
        };

        return (
          <Space>
            {rowActions
              .filter((action) => (action.permission === 'write' ? canWrite : true))
              .filter((action) => isSelectable || action.key === 'detail')
              .filter((action) => isVisible(action.visibleWhen))
              .map((action) => (
                <Tooltip key={`${record.id}-${action.key}`} title={action.tooltip}>
                  <Button
                    type="link"
                    size="small"
                    danger={!!action.danger}
                    icon={iconMap[action.icon]}
                    onClick={() => runAction(action.key)}
                  />
                </Tooltip>
              ))}
          </Space>
        );
      },
    } as ProColumns<AssignmentItem>;
  });

type BuildCategoryColumnsOptions = {
  resourceColumns: AssignmentPageSchema['resourceColumns'];
  onBatchAssign: (resource: string, assign: boolean) => void;
};

export const buildCategoryColumns = ({
  resourceColumns,
  onBatchAssign,
}: BuildCategoryColumnsOptions): ProColumns<AssignmentGroup>[] =>
  resourceColumns.map((col) => {
    if (col.key === 'resource') {
      return {
        title: col.title,
        dataIndex: 'resource',
        width: col.width,
      } as ProColumns<AssignmentGroup>;
    }
    if (col.key === 'count') {
      return {
        title: col.title,
        dataIndex: 'items',
        width: col.width,
        render: (_, record) => record.items.length,
      } as ProColumns<AssignmentGroup>;
    }
    if (col.key === 'activeCount') {
      return {
        title: col.title,
        dataIndex: 'activeCount',
        width: col.width,
        render: (text) => <Tag color="green">{text}</Tag>,
      } as ProColumns<AssignmentGroup>;
    }
    if (col.key === 'activeRate') {
      return {
        title: col.title,
        width: col.width,
        render: (_, record) => {
          const percent =
            record.items.length > 0
              ? Math.round((record.activeCount / record.items.length) * 100)
              : 0;
          return (
            <Progress
              percent={percent}
              size="small"
              status={percent === 100 ? 'success' : undefined}
            />
          );
        },
      } as ProColumns<AssignmentGroup>;
    }
    return {
      title: col.title,
      width: col.width,
      render: (_, record) => (
        <Space>
          <Button
            size="small"
            type="primary"
            ghost
            onClick={() => onBatchAssign(record.resource, true)}
          >
            <FormattedMessage id="pages.assignments.column.enableAll" defaultMessage="全部启用" />
          </Button>
          <Button size="small" danger onClick={() => onBatchAssign(record.resource, false)}>
            <FormattedMessage id="pages.assignments.column.disableAll" defaultMessage="全部禁用" />
          </Button>
        </Space>
      ),
    } as ProColumns<AssignmentGroup>;
  });

type BuildRouteColumnsOptions = {
  intl: IntlFormatter;
  capabilityColumns: AssignmentPageSchema['capabilityColumns'];
  onOpenDetail: (id: string) => void;
};

export const buildRouteColumns = ({
  intl,
  capabilityColumns,
  onOpenDetail,
}: BuildRouteColumnsOptions): ProColumns<AssignmentItem>[] =>
  capabilityColumns.map((col) => {
    if (col.key === 'id') {
      return {
        title: col.title,
        dataIndex: 'id',
        width: col.width,
        copyable: col.copyable,
      } as ProColumns<AssignmentItem>;
    }
    if (col.key === 'name') {
      return {
        title: col.title,
        dataIndex: 'name',
        width: col.width,
        ellipsis: true,
      } as ProColumns<AssignmentItem>;
    }
    if (col.key === 'capability') {
      return {
        title: col.title,
        width: col.width,
        render: (_, record) => (
          <Space wrap size={[4, 6]}>
            <Tag color={record.resource ? 'blue' : 'default'}>
              {record.resource ||
                intl.formatMessage({
                  id: 'pages.assignments.column.resourceUnset',
                  defaultMessage: '未声明',
                })}
            </Tag>
            {record.operation ? <Tag color="purple">{record.operation}</Tag> : null}
          </Space>
        ),
      } as ProColumns<AssignmentItem>;
    }
    return {
      title: col.title,
      width: col.width,
      render: (_, record) => (
        <Button
          type="link"
          size="small"
          icon={<SettingOutlined />}
          onClick={() => onOpenDetail(record.id)}
        >
          <FormattedMessage id="pages.assignments.column.viewFunction" defaultMessage="查看函数" />
        </Button>
      ),
    } as ProColumns<AssignmentItem>;
  });
