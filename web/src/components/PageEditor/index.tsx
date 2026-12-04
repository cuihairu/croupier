/**
 * PageEditor - the semantic page editor
 *
 * Picks the matching editor panel automatically by page type:
 * - ResourcePage: the resource page editor
 * - OperationPage: the operation page editor
 * - TaskPage: the task page editor
 * - ReportPage: the report page editor
 */

import React from 'react';
import { FormattedMessage, useIntl } from '@umijs/max';
import { localizedText } from '@/utils/localizedText';
import { Card, Empty, Form, InputNumber, Space, Tag, Typography } from 'antd';
import type { PageSpec } from '@/types/dashboard';
import ResourcePageEditor from './ResourcePageEditor';
import OperationPageEditor from './OperationPageEditor';
import TaskPageEditor from './TaskPageEditor';
import ReportPageEditor from './ReportPageEditor';
import LocalizedTextEditor from '@/components/LocalizedTextEditor';
import IconPicker from './IconPicker';

const { Text } = Typography;

// ---------------------------------------------------------------------------
// Props
// ---------------------------------------------------------------------------

export interface PageEditorProps {
  /** The current PageSpec */
  value: PageSpec;
  /** The value-change callback */
  onChange: (value: PageSpec) => void;
  /** Whether read-only */
  readonly?: boolean;
  /**
   * Slot for the menu-attachment selector (the caller injects TreeSelect etc.). Rendered after the "page info"
   * card's title -- menu attachment is the single source of truth for navigation ownership (menu_items).
   */
  mountMenuSlot?: React.ReactNode;
}

// ---------------------------------------------------------------------------
// PageEditor Component
// ---------------------------------------------------------------------------

export default function PageEditor({
  value,
  onChange,
  readonly = false,
  mountMenuSlot,
}: PageEditorProps) {
  const intl = useIntl();
  const renderBody = () => {
    switch (value.type) {
      case 'resource':
        return value.resource ? (
          <ResourcePageEditor
            value={value.resource}
            onChange={(resource) => onChange({ ...value, resource })}
            readonly={readonly}
          />
        ) : (
          <Empty
            description={intl.formatMessage({
              id: 'component.pageEditor.shell.emptyNoResource',
              defaultMessage: '无资源页面配置',
            })}
          />
        );

      case 'operation':
        return value.operation ? (
          <OperationPageEditor
            value={value.operation}
            onChange={(operation) => onChange({ ...value, operation })}
            readonly={readonly}
          />
        ) : (
          <Empty
            description={intl.formatMessage({
              id: 'component.pageEditor.shell.emptyNoOperation',
              defaultMessage: '无操作页面配置',
            })}
          />
        );

      case 'task':
        return value.task ? (
          <TaskPageEditor
            value={value.task}
            onChange={(task) => onChange({ ...value, task })}
            readonly={readonly}
          />
        ) : (
          <Empty
            description={intl.formatMessage({
              id: 'component.pageEditor.shell.emptyNoTask',
              defaultMessage: '无任务页面配置',
            })}
          />
        );

      case 'report':
        return value.report ? (
          <ReportPageEditor
            value={value.report}
            onChange={(report) => onChange({ ...value, report })}
            readonly={readonly}
          />
        ) : (
          <Empty
            description={intl.formatMessage({
              id: 'component.pageEditor.shell.emptyNoReport',
              defaultMessage: '无报表页面配置',
            })}
          />
        );

      case 'composite':
        return (
          <Card
            size="small"
            title={intl.formatMessage({
              id: 'component.pageEditor.shell.compositeTitle',
              defaultMessage: '组合页（自由函数区块）',
            })}
          >
            <Text type="secondary">
              <FormattedMessage
                id="component.pageEditor.shell.compositeHint"
                defaultMessage="组合页由生成器按资源契约自动维护（每资源一个 tab 视图）；如需调整资源集合，请在提案收件箱删除后重新创建，或等待契约变更触发的提案更新。"
              />
            </Text>
            {(value.composite?.sections || []).map((sec) => (
              <div key={sec.key} style={{ marginTop: 8 }}>
                <Tag color="cyan">{sec.bindingId}</Tag>
                <Text type="secondary">
                  {localizedText(sec.title, 'zh-CN', sec.key)} ·{' '}
                  {intl.formatMessage(
                    {
                      id: 'component.pageEditor.shell.compositeView',
                      defaultMessage: `视图 ${sec.view}`,
                    },
                    { view: sec.view },
                  )}
                  {sec.refreshOn?.length
                    ? ` · ${intl.formatMessage(
                        {
                          id: 'component.pageEditor.shell.compositeLinkage',
                          defaultMessage: `联动 ${sec.refreshOn.join(',')}`,
                        },
                        { deps: sec.refreshOn.join(',') },
                      )}`
                    : ''}
                </Text>
              </div>
            ))}
          </Card>
        );

      default:
        return (
          <Empty
            description={intl.formatMessage({
              id: 'component.pageEditor.shell.emptyUnknownType',
              defaultMessage: '未知页面类型',
            })}
          />
        );
    }
  };

  return (
    <Space orientation="vertical" style={{ width: '100%' }} size={16}>
      <Card
        title={intl.formatMessage({
          id: 'component.pageEditor.shell.metaCardTitle',
          defaultMessage: '页面与菜单信息',
        })}
      >
        <Text type="secondary">
          <FormattedMessage
            id="component.pageEditor.shell.metaHint"
            defaultMessage="这些字段会进入 PublishedPageSpec 并作为页面显示文案来源；导航归属由下方「挂载菜单」决定（menu_items），控制台不再按分类 key 生成菜单。"
          />
        </Text>
        <Form layout="vertical" disabled={readonly} style={{ marginTop: 16 }}>
          <Form.Item
            label={intl.formatMessage({
              id: 'component.pageEditor.shell.pageTitleLabel',
              defaultMessage: '页面标题（多语言）',
            })}
            required
          >
            <LocalizedTextEditor
              value={value.title}
              onChange={(title) => onChange({ ...value, title })}
            />
          </Form.Item>
          {/* Menu attachment (menu_items) is the single source of truth for navigation ownership; the old "category key"
              (category.key drove the editing entry in the menu era) is removed -- the protocol field still passes
              through with legacy data, but editing is no longer offered. */}
          {mountMenuSlot}
          <Form.Item
            label={intl.formatMessage({
              id: 'component.pageEditor.shell.orderLabel',
              defaultMessage: '页面排序',
            })}
            extra={intl.formatMessage({
              id: 'component.pageEditor.shell.orderExtra',
              defaultMessage:
                '挂载菜单内兄弟页面的排列顺序，数字小者在前；可回菜单管理页核对当前值。',
            })}
          >
            <InputNumber
              value={value.order ?? 0}
              onChange={(order) => onChange({ ...value, order: order ?? undefined })}
            />
          </Form.Item>
          <Form.Item
            label={intl.formatMessage({
              id: 'component.pageEditor.shell.iconLabel',
              defaultMessage: '图标',
            })}
          >
            <IconPicker
              value={value.icon}
              onChange={(icon) => onChange({ ...value, icon })}
              placeholder={intl.formatMessage({
                id: 'component.pageEditor.shell.iconPlaceholder',
                defaultMessage: '可选，仅作为菜单图标 hint',
              })}
            />
          </Form.Item>
        </Form>
      </Card>
      <Card
        title={intl.formatMessage({
          id: 'component.pageEditor.shell.structureCardTitle',
          defaultMessage: '页面结构',
        })}
      >
        {renderBody()}
      </Card>
    </Space>
  );
}

// Export the sub-editors
export { default as ResourcePageEditor } from './ResourcePageEditor';
export { default as OperationPageEditor } from './OperationPageEditor';
export { default as TaskPageEditor } from './TaskPageEditor';
export { default as ReportPageEditor } from './ReportPageEditor';
