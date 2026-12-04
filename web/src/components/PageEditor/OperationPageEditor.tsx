/**
 * OperationPageEditor - the semantic editor for operation pages
 *
 * Provides semantic editing for an OperationPage, including:
 * - Form configuration
 * - Confirm configuration
 * - Result view configuration
 */

import React, { useState, useCallback } from 'react';
import { Card, Collapse, Form, Select, Space, Tag, Typography } from 'antd';
import { FormattedMessage, useIntl } from '@umijs/max';
import {
  FormOutlined,
  CheckCircleOutlined,
  FileTextOutlined,
  HolderOutlined,
} from '@ant-design/icons';
import type { OperationPageSpec, ConfirmActionSpec, ResultViewSpec } from '@/types/dashboard';
import FormPresentationEditor from './FormPresentationEditor';
import LocalizedTextEditor from '@/components/LocalizedTextEditor';
import { SortableList } from '@/components/SortableList';

const { Text } = Typography;
const { Panel } = Collapse;

// ---------------------------------------------------------------------------
// Props
// ---------------------------------------------------------------------------

export interface OperationPageEditorProps {
  /** The current OperationPageSpec */
  value: OperationPageSpec;
  /** Change callback */
  onChange: (value: OperationPageSpec) => void;
  /** Whether read-only */
  readonly?: boolean;
}

// ---------------------------------------------------------------------------
// OperationPageEditor Component
// ---------------------------------------------------------------------------

export default function OperationPageEditor({
  value,
  onChange,
  readonly = false,
}: OperationPageEditorProps) {
  const intl = useIntl();
  const [activeKey, setActiveKey] = useState<string[]>(['form']);

  // Update the confirm configuration
  const handleConfirmChange = useCallback(
    (updates: Partial<ConfirmActionSpec>) => {
      onChange({
        ...value,
        confirm: {
          ...value.confirm,
          ...updates,
        } as ConfirmActionSpec,
      });
    },
    [value, onChange],
  );

  // Update the result view configuration
  const handleResultViewChange = useCallback(
    (updates: Partial<ResultViewSpec>) => {
      onChange({
        ...value,
        resultView: {
          ...value.resultView,
          ...updates,
        } as ResultViewSpec,
      });
    },
    [value, onChange],
  );

  return (
    <Collapse activeKey={activeKey} onChange={setActiveKey} bordered={false}>
      {/* Form configuration */}
      <Panel
        header={
          <Space>
            <FormOutlined />
            <Text strong>
              <FormattedMessage
                id="component.pageEditor.operationPage.formPanelTitle"
                defaultMessage="表单配置"
              />
            </Text>
            <Tag>
              {value.form
                ? intl.formatMessage({
                    id: 'component.pageEditor.operationPage.statusConfigured',
                    defaultMessage: '已配置',
                  })
                : intl.formatMessage({
                    id: 'component.pageEditor.operationPage.statusNotConfigured',
                    defaultMessage: '未配置',
                  })}
            </Tag>
          </Space>
        }
        key="form"
      >
        <FormPresentationEditor
          value={value.form}
          onChange={(form) => onChange({ ...value, form })}
          readonly={readonly}
        />
      </Panel>

      {/* Confirm configuration */}
      <Panel
        header={
          <Space>
            <CheckCircleOutlined />
            <Text strong>
              <FormattedMessage
                id="component.pageEditor.operationPage.confirmPanelTitle"
                defaultMessage="确认配置"
              />
            </Text>
            <Tag>
              {value.confirm
                ? intl.formatMessage({
                    id: 'component.pageEditor.operationPage.statusConfigured',
                    defaultMessage: '已配置',
                  })
                : intl.formatMessage({
                    id: 'component.pageEditor.operationPage.statusNotConfigured',
                    defaultMessage: '未配置',
                  })}
            </Tag>
          </Space>
        }
        key="confirm"
      >
        <Form layout="vertical" disabled={readonly}>
          {value.confirm && (
            <>
              <Form.Item
                label={intl.formatMessage({
                  id: 'component.pageEditor.operationPage.confirmTitleLabel',
                  defaultMessage: '确认标题（多语言）',
                })}
              >
                <LocalizedTextEditor
                  value={value.confirm.title}
                  onChange={(title) => handleConfirmChange({ title })}
                />
              </Form.Item>
              <Form.Item
                label={intl.formatMessage({
                  id: 'component.pageEditor.operationPage.confirmDescriptionLabel',
                  defaultMessage: '确认描述（多语言）',
                })}
              >
                <LocalizedTextEditor
                  value={value.confirm.description}
                  onChange={(description) => handleConfirmChange({ description })}
                />
              </Form.Item>
            </>
          )}
          {!value.confirm && (
            <Text type="secondary">
              <FormattedMessage
                id="component.pageEditor.operationPage.confirmHint"
                defaultMessage="确认要求由已发布 binding 的风险与审批策略决定，不能在页面编辑器中新增或移除。"
              />
            </Text>
          )}
        </Form>
      </Panel>

      {/* Result view configuration */}
      <Panel
        header={
          <Space>
            <FileTextOutlined />
            <Text strong>
              <FormattedMessage
                id="component.pageEditor.operationPage.resultViewPanelTitle"
                defaultMessage="结果视图"
              />
            </Text>
            <Tag>
              {intl.formatMessage(
                {
                  id: 'component.pageEditor.operationPage.resultFieldCount',
                  defaultMessage: `${value.resultView?.fields?.length || 0} 字段`,
                },
                { count: value.resultView?.fields?.length || 0 },
              )}
            </Tag>
          </Space>
        }
        key="resultView"
      >
        <Text type="secondary">
          <FormattedMessage
            id="component.pageEditor.operationPage.resultViewHint"
            defaultMessage="结果字段来自已发布输出映射；这里只调整展示标题、格式和顺序（拖动 ⠿）。"
          />
        </Text>
        {value.resultView && (value.resultView.fields?.length || 0) > 0 ? (
          <SortableList
            items={value.resultView.fields || []}
            getKey={(field) => field.key}
            onReorder={(fields) => handleResultViewChange({ fields })}
          >
            {(field, index, dragHandleProps) => (
              <Card
                size="small"
                style={{ marginBottom: 8 }}
                title={
                  <Space size={12} wrap>
                    {!readonly && (
                      <span {...dragHandleProps}>
                        <HolderOutlined />
                      </span>
                    )}
                    <Text code>{field.key}</Text>
                    <Select
                      size="small"
                      value={field.dataType}
                      onChange={(dataType) => {
                        const fields = [...(value.resultView?.fields || [])];
                        fields[index] = { ...fields[index], dataType };
                        handleResultViewChange({ fields });
                      }}
                      style={{ width: 100 }}
                      options={[
                        {
                          value: 'string',
                          label: intl.formatMessage({
                            id: 'component.pageEditor.operationPage.dataType.string',
                            defaultMessage: '字符串',
                          }),
                        },
                        {
                          value: 'number',
                          label: intl.formatMessage({
                            id: 'component.pageEditor.operationPage.dataType.number',
                            defaultMessage: '数字',
                          }),
                        },
                        {
                          value: 'boolean',
                          label: intl.formatMessage({
                            id: 'component.pageEditor.operationPage.dataType.boolean',
                            defaultMessage: '布尔',
                          }),
                        },
                      ]}
                    />
                  </Space>
                }
              >
                <Form layout="vertical" disabled={readonly} style={{ marginBottom: 0 }}>
                  <Form.Item
                    label={intl.formatMessage({
                      id: 'component.pageEditor.operationPage.fieldTitleLabel',
                      defaultMessage: '标题',
                    })}
                    style={{ marginBottom: 0 }}
                  >
                    <LocalizedTextEditor
                      value={field.title}
                      onChange={(title) => {
                        const fields = [...(value.resultView?.fields || [])];
                        fields[index] = { ...fields[index], title };
                        handleResultViewChange({ fields });
                      }}
                    />
                  </Form.Item>
                </Form>
              </Card>
            )}
          </SortableList>
        ) : null}

        <Form layout="vertical" disabled={readonly} style={{ marginTop: 16 }}>
          <Form.Item
            label={intl.formatMessage({
              id: 'component.pageEditor.operationPage.successMessageLabel',
              defaultMessage: '成功消息（多语言）',
            })}
          >
            <LocalizedTextEditor
              value={value.resultView?.successMessage}
              onChange={(successMessage) => handleResultViewChange({ successMessage })}
            />
          </Form.Item>
          <Form.Item
            label={intl.formatMessage({
              id: 'component.pageEditor.operationPage.errorMessageLabel',
              defaultMessage: '错误消息（多语言）',
            })}
          >
            <LocalizedTextEditor
              value={value.resultView?.errorMessage}
              onChange={(errorMessage) => handleResultViewChange({ errorMessage })}
            />
          </Form.Item>
        </Form>
      </Panel>
    </Collapse>
  );
}
