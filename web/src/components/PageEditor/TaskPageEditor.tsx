/**
 * TaskPageEditor - the semantic editor for task pages.
 *
 * Edits only the existing strongly typed presentation configuration in a TaskPageSpec; task function binding and the
 * taskId/status/events/result selectors are constrained by the PageSpec validation chain.
 */

import React, { useCallback, useState } from 'react';
import { Card, Collapse, Form, Select, Space, Switch, Tag, Typography } from 'antd';
import {
  FileTextOutlined,
  HolderOutlined,
  ProfileOutlined,
  ScheduleOutlined,
} from '@ant-design/icons';
import { FormattedMessage, useIntl } from '@umijs/max';
import type { ResultViewSpec, TaskPageSpec, TaskViewSpec } from '@/types/dashboard';
import FormPresentationEditor from './FormPresentationEditor';
import LocalizedTextEditor from '@/components/LocalizedTextEditor';
import { SortableList } from '@/components/SortableList';

const { Text } = Typography;
const { Panel } = Collapse;

export interface TaskPageEditorProps {
  value: TaskPageSpec;
  onChange: (value: TaskPageSpec) => void;
  readonly?: boolean;
}

export default function TaskPageEditor({ value, onChange, readonly = false }: TaskPageEditorProps) {
  const intl = useIntl();
  const [activeKey, setActiveKey] = useState<string[]>(['taskView']);

  const handleTaskViewChange = useCallback(
    (updates: Partial<TaskViewSpec>) => {
      onChange({
        ...value,
        taskView: {
          ...value.taskView,
          ...updates,
        },
      });
    },
    [onChange, value],
  );

  const handleResultViewChange = useCallback(
    (updates: Partial<ResultViewSpec>) => {
      onChange({
        ...value,
        resultView: {
          ...value.resultView,
          ...updates,
        },
      });
    },
    [onChange, value],
  );

  return (
    <Collapse activeKey={activeKey} onChange={setActiveKey} bordered={false}>
      <Panel
        header={
          <Space>
            <ScheduleOutlined />
            <Text strong>
              <FormattedMessage
                id="component.pageEditor.taskPage.taskView.title"
                defaultMessage="任务视图"
              />
            </Text>
          </Space>
        }
        key="taskView"
      >
        <Form layout="vertical" disabled={readonly}>
          <Form.Item
            label={intl.formatMessage({
              id: 'component.pageEditor.taskPage.taskView.showTimeline',
              defaultMessage: '显示时间线',
            })}
          >
            <Switch
              checked={value.taskView.showTimeline}
              onChange={(showTimeline) => handleTaskViewChange({ showTimeline })}
            />
          </Form.Item>
          <Form.Item
            label={intl.formatMessage({
              id: 'component.pageEditor.taskPage.taskView.showProgress',
              defaultMessage: '显示进度',
            })}
          >
            <Switch
              checked={value.taskView.showProgress}
              onChange={(showProgress) => handleTaskViewChange({ showProgress })}
            />
          </Form.Item>
          <Form.Item
            label={intl.formatMessage({
              id: 'component.pageEditor.taskPage.taskView.showEvents',
              defaultMessage: '显示事件',
            })}
          >
            <Switch
              checked={value.taskView.showEvents}
              disabled={readonly || !value.taskView.eventsBindingId}
              onChange={(showEvents) => handleTaskViewChange({ showEvents })}
            />
            {!value.taskView.eventsBindingId ? (
              <Text type="secondary" style={{ marginLeft: 8 }}>
                <FormattedMessage
                  id="component.pageEditor.taskPage.taskView.eventsMissingHint"
                  defaultMessage="未生成 events binding，不能开启事件展示。"
                />
              </Text>
            ) : null}
          </Form.Item>
          <Form.Item
            label={intl.formatMessage({
              id: 'component.pageEditor.taskPage.taskView.cancelable',
              defaultMessage: '允许取消',
            })}
          >
            <Switch
              checked={value.taskView.cancelable}
              disabled={readonly || !value.taskView.cancelBindingId}
              onChange={(cancelable) => handleTaskViewChange({ cancelable })}
            />
            {!value.taskView.cancelBindingId ? (
              <Text type="secondary" style={{ marginLeft: 8 }}>
                <FormattedMessage
                  id="component.pageEditor.taskPage.taskView.cancelMissingHint"
                  defaultMessage="未生成 cancel binding，不能开启取消入口。"
                />
              </Text>
            ) : null}
          </Form.Item>
          <Form.Item
            label={intl.formatMessage({
              id: 'component.pageEditor.taskPage.taskView.retryable',
              defaultMessage: '允许重试',
            })}
          >
            <Switch checked={false} disabled />
            <Text type="secondary" style={{ marginLeft: 8 }}>
              <FormattedMessage
                id="component.pageEditor.taskPage.taskView.retryUnavailableHint"
                defaultMessage="当前未配置真实 retry function，不能生成重试入口。"
              />
            </Text>
          </Form.Item>
          <Form.Item label="Lifecycle bindings">
            <Space orientation="vertical" size={4}>
              <Text type="secondary">
                taskId state: <Text code>{value.taskView.taskIdStateKey || 'taskId'}</Text>
              </Text>
              <Text type="secondary">
                status:{' '}
                <Text code>
                  {value.taskView.statusBindingId ||
                    intl.formatMessage({
                      id: 'component.pageEditor.taskPage.bindingNotConfigured',
                      defaultMessage: '未配置',
                    })}
                </Text>
              </Text>
              <Text type="secondary">
                status path:{' '}
                <Text code>
                  {value.taskView.statusStatePath ||
                    intl.formatMessage({
                      id: 'component.pageEditor.taskPage.bindingNotConfigured',
                      defaultMessage: '未配置',
                    })}
                </Text>
              </Text>
              <Text type="secondary">
                events:{' '}
                <Text code>
                  {value.taskView.eventsBindingId ||
                    intl.formatMessage({
                      id: 'component.pageEditor.taskPage.bindingNotConfigured',
                      defaultMessage: '未配置',
                    })}
                </Text>
              </Text>
              <Text type="secondary">
                result:{' '}
                <Text code>
                  {value.taskView.resultBindingId ||
                    intl.formatMessage({
                      id: 'component.pageEditor.taskPage.bindingNotConfigured',
                      defaultMessage: '未配置',
                    })}
                </Text>
              </Text>
              <Text type="secondary">
                cancel:{' '}
                <Text code>
                  {value.taskView.cancelBindingId ||
                    intl.formatMessage({
                      id: 'component.pageEditor.taskPage.bindingNotConfigured',
                      defaultMessage: '未配置',
                    })}
                </Text>
              </Text>
            </Space>
          </Form.Item>
        </Form>
      </Panel>

      <Panel
        header={
          <Space>
            <ProfileOutlined />
            <Text strong>
              <FormattedMessage
                id="component.pageEditor.taskPage.form.title"
                defaultMessage="启动表单"
              />
            </Text>
            <Tag>
              <FormattedMessage
                id="component.pageEditor.taskPage.form.fieldCount"
                defaultMessage={`${value.form?.fields?.length || 0} 字段`}
                values={{ count: value.form?.fields?.length || 0 }}
              />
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

      <Panel
        header={
          <Space>
            <FileTextOutlined />
            <Text strong>
              <FormattedMessage
                id="component.pageEditor.taskPage.resultView.title"
                defaultMessage="结果视图"
              />
            </Text>
            <Tag>
              <FormattedMessage
                id="component.pageEditor.taskPage.resultView.fieldCount"
                defaultMessage={`${value.resultView?.fields?.length || 0} 字段`}
                values={{ count: value.resultView?.fields?.length || 0 }}
              />
            </Tag>
          </Space>
        }
        key="resultView"
      >
        <Text type="secondary">
          <FormattedMessage
            id="component.pageEditor.taskPage.resultView.hint"
            defaultMessage="结果字段来自已发布输出映射；这里只调整展示标题和格式。"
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
                        const fields = (value.resultView?.fields || []).map(
                          (current, currentIndex) =>
                            currentIndex === index ? { ...current, dataType } : current,
                        );
                        handleResultViewChange({ fields });
                      }}
                      style={{ width: 110 }}
                      options={[
                        {
                          value: 'string',
                          label: intl.formatMessage({
                            id: 'component.pageEditor.taskPage.dataType.string',
                            defaultMessage: '字符串',
                          }),
                        },
                        {
                          value: 'number',
                          label: intl.formatMessage({
                            id: 'component.pageEditor.taskPage.dataType.number',
                            defaultMessage: '数字',
                          }),
                        },
                        {
                          value: 'boolean',
                          label: intl.formatMessage({
                            id: 'component.pageEditor.taskPage.dataType.boolean',
                            defaultMessage: '布尔',
                          }),
                        },
                        {
                          value: 'datetime',
                          label: intl.formatMessage({
                            id: 'component.pageEditor.taskPage.dataType.datetime',
                            defaultMessage: '日期时间',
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
                      id: 'component.pageEditor.taskPage.resultView.fieldTitle',
                      defaultMessage: '标题',
                    })}
                    style={{ marginBottom: 0 }}
                  >
                    <LocalizedTextEditor
                      value={field.title}
                      onChange={(title) => {
                        const fields = (value.resultView?.fields || []).map(
                          (current, currentIndex) =>
                            currentIndex === index ? { ...current, title } : current,
                        );
                        handleResultViewChange({ fields });
                      }}
                    />
                  </Form.Item>
                </Form>
              </Card>
            )}
          </SortableList>
        ) : null}
      </Panel>
    </Collapse>
  );
}
