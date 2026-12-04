import React, { useRef, useState } from 'react';
import { App, Card, Space, Button, Input, Select, Switch, Form } from 'antd';
import {
  ModalForm,
  PageContainer,
  ProTable,
  type ActionType,
  type ProColumns,
} from '@ant-design/pro-components';
import {
  listFAQ,
  listFAQCategories,
  createFAQ,
  updateFAQ,
  deleteFAQ,
  type FAQPayload,
} from '@/services/api/support';
import { FormattedMessage, useAccess, useIntl } from '@umijs/max';
import type { JSONValue } from '@/types/dashboard';
import { extractErrorMessage } from '@/utils/errors';
import { formatDateTime } from '@/utils/format';
import ServerOptionsSelect from '@/components/ServerOptionsSelect';

interface FAQItem {
  id: number;
  question: string;
  answer: string;
  category?: string;
  tags?: string[];
  visible?: boolean;
  sort?: number;
  updatedAt?: string;
  [key: string]: JSONValue | undefined;
}

interface AccessState {
  canSupportManage?: boolean;
}

export default function SupportFAQPage() {
  const { message, modal } = App.useApp();
  const intl = useIntl();
  const actionRef = useRef<ActionType | undefined>(undefined);
  const [q, setQ] = useState('');
  const [category, setCategory] = useState('');
  const [visible, setVisible] = useState<string>('');
  const [open, setOpen] = useState(false);
  const [editing, setEditing] = useState<FAQItem | null>(null);
  const access: AccessState = useAccess?.() || {};
  // #22: after a write operation, bump the epoch to re-fetch category options (counts follow the data)
  const [optionEpoch, setOptionEpoch] = useState(0);

  // After data changes, refresh both the table and the category-option counts
  const reloadTable = () => {
    actionRef.current?.reload();
    setOptionEpoch((e) => e + 1);
  };

  // destroyOnHidden unmounts the form each time the modal closes; on reopen it remounts from the latest initialValues,
  // so switching between create/edit never keeps the previous prefill values
  const openAdd = () => {
    setEditing(null);
    setOpen(true);
  };
  const openEdit = (rec: FAQItem) => {
    setEditing(rec);
    setOpen(true);
  };
  const onFinish = async (v: FAQPayload) => {
    try {
      if (editing) {
        await updateFAQ(editing.id, v);
      } else {
        await createFAQ(v);
      }
      reloadTable();
      return true;
    } catch {
      // The original implementation had no local error popup (the global interceptor already toasts); on failure the modal stays open
      return false;
    }
  };
  const onDelete = (rec: FAQItem) => {
    modal.confirm({
      title: intl.formatMessage({
        id: 'pages.supportFaq.deleteConfirm.title',
        defaultMessage: '删除 FAQ',
      }),
      onOk: async () => {
        await deleteFAQ(rec.id);
        reloadTable();
      },
    });
  };

  const columns: ProColumns<FAQItem>[] = [
    {
      title: intl.formatMessage({
        id: 'pages.supportFaq.field.question',
        defaultMessage: '问题',
      }),
      dataIndex: 'question',
      ellipsis: true,
    },
    {
      title: intl.formatMessage({
        id: 'pages.supportFaq.field.category',
        defaultMessage: '分类',
      }),
      dataIndex: 'category',
    },
    {
      title: intl.formatMessage({
        id: 'pages.supportFaq.field.tags',
        defaultMessage: '标签',
      }),
      dataIndex: 'tags',
    },
    {
      title: intl.formatMessage({
        id: 'pages.supportFaq.field.visible',
        defaultMessage: '可见',
      }),
      dataIndex: 'visible',
      render: (_, row) =>
        row.visible
          ? intl.formatMessage({ id: 'pages.supportFaq.visible.yes', defaultMessage: '是' })
          : intl.formatMessage({ id: 'pages.supportFaq.visible.no', defaultMessage: '否' }),
    },
    {
      title: intl.formatMessage({
        id: 'pages.supportFaq.field.sort',
        defaultMessage: '排序',
      }),
      dataIndex: 'sort',
    },
    {
      title: intl.formatMessage({
        id: 'pages.supportFaq.field.updatedAt',
        defaultMessage: '更新时间',
      }),
      dataIndex: 'updatedAt',
      render: (_, row) => formatDateTime(row.updatedAt ?? ''),
    },
    {
      title: intl.formatMessage({
        id: 'pages.supportFaq.field.actions',
        defaultMessage: '操作',
      }),
      render: (_: unknown, r: FAQItem) => (
        <Space>
          {access.canSupportManage && (
            <Button size="small" onClick={() => openEdit(r)}>
              <FormattedMessage id="pages.supportFaq.action.edit" defaultMessage="编辑" />
            </Button>
          )}
          {access.canSupportManage && (
            <Button size="small" danger onClick={() => onDelete(r)}>
              <FormattedMessage id="pages.supportFaq.action.delete" defaultMessage="删除" />
            </Button>
          )}
        </Space>
      ),
    },
  ];

  return (
    <PageContainer>
      <Card
        title={intl.formatMessage({
          id: 'pages.supportFaq.card.title',
          defaultMessage: '常见问题（FAQ）',
        })}
        extra={
          <Space>
            <Input
              placeholder={intl.formatMessage({
                id: 'pages.supportFaq.search.keyword',
                defaultMessage: '关键词',
              })}
              value={q}
              onChange={(e) => {
                setQ(e.target.value);
                // The original implementation went back to page 1 on filter changes; keep that semantics; the double trigger of
                // params change and setPageInfo is merged by ProTable's internal debounce + abort
                actionRef.current?.setPageInfo?.({ current: 1 });
              }}
              style={{ width: 200 }}
            />
            {/* #22: category options come from the server-side aggregate endpoint (distinct+count);
                no longer free-text input, and not derived client-side from the current list */}
            <ServerOptionsSelect
              placeholder={intl.formatMessage({
                id: 'pages.supportFaq.search.category',
                defaultMessage: '分类',
              })}
              value={category}
              onChange={(v) => {
                setCategory(v ?? '');
                // Filter changes go back to page 1; the double trigger is merged by ProTable debounce + abort
                actionRef.current?.setPageInfo?.({ current: 1 });
              }}
              allowClear
              style={{ width: 160 }}
              fetchOptions={async () =>
                (await listFAQCategories()).map((o) => ({
                  value: o.name,
                  label: o.name,
                  count: o.count,
                }))
              }
              epoch={optionEpoch}
            />
            <Select
              placeholder={intl.formatMessage({
                id: 'pages.supportFaq.search.visible',
                defaultMessage: '是否可见(true/false)',
              })}
              value={visible || undefined}
              onChange={(v) => {
                setVisible(v ?? '');
                actionRef.current?.setPageInfo?.({ current: 1 });
              }}
              allowClear
              style={{ width: 140 }}
              options={[
                {
                  label: intl.formatMessage({
                    id: 'pages.supportFaq.search.visible.true',
                    defaultMessage: '可见',
                  }),
                  value: 'true',
                },
                {
                  label: intl.formatMessage({
                    id: 'pages.supportFaq.search.visible.false',
                    defaultMessage: '隐藏',
                  }),
                  value: 'false',
                },
              ]}
            />
            <Button
              type="primary"
              onClick={() => {
                // Back to page 1 and re-query: when already on page 1, setPageInfo does not trigger a request,
                // so reload covers it; from another page, the double trigger merges through debounce + abort
                actionRef.current?.setPageInfo?.({ current: 1 });
                actionRef.current?.reload();
              }}
            >
              <FormattedMessage id="pages.supportFaq.action.query" defaultMessage="查询" />
            </Button>
            {access.canSupportManage && (
              <Button onClick={openAdd}>
                <FormattedMessage id="pages.supportFaq.action.create" defaultMessage="新建 FAQ" />
              </Button>
            )}
          </Space>
        }
      >
        <ProTable<FAQItem>
          actionRef={actionRef}
          rowKey="id"
          columns={columns}
          search={false}
          options={false}
          toolBarRender={false}
          params={{ q, category, visible }}
          request={async ({
            current = 1,
            pageSize = 10,
            q: qFilter,
            category: categoryFilter,
            visible: visibleFilter,
          }) => {
            try {
              const res = await listFAQ({
                q: qFilter ?? '',
                category: categoryFilter ?? '',
                visible: visibleFilter ?? '',
                page: current,
                pageSize,
              });
              const items = (res.faq || res.items || []) as unknown as FAQItem[];
              return { data: items, total: res.total ?? items.length, success: true };
            } catch (error) {
              message.error(
                extractErrorMessage(
                  error,
                  intl.formatMessage({
                    id: 'pages.supportFaq.loadFailed',
                    defaultMessage: '加载 FAQ 失败',
                  }),
                ),
              );
              return { data: [], total: 0, success: false };
            }
          }}
          pagination={{
            pageSize: 10,
            showSizeChanger: true,
            pageSizeOptions: [10, 20, 50],
            showTotal: (t) =>
              intl.formatMessage(
                { id: 'pages.supportFaq.pagination.total', defaultMessage: `共 ${t} 条` },
                { total: t },
              ),
          }}
        />
        <ModalForm<FAQPayload>
          title={
            editing
              ? intl.formatMessage({
                  id: 'pages.supportFaq.form.editTitle',
                  defaultMessage: '编辑 FAQ',
                })
              : intl.formatMessage({
                  id: 'pages.supportFaq.form.createTitle',
                  defaultMessage: '新建 FAQ',
                })
          }
          open={open}
          onOpenChange={setOpen}
          modalProps={{ destroyOnHidden: true }}
          width={520}
          submitter={{
            searchConfig: {
              submitText: intl.formatMessage({
                id: 'pages.supportFaq.form.submit',
                defaultMessage: '确定',
              }),
            },
          }}
          initialValues={editing ?? { visible: true, sort: 0 }}
          onFinish={onFinish}
        >
          <Form.Item
            label={intl.formatMessage({
              id: 'pages.supportFaq.field.question',
              defaultMessage: '问题',
            })}
            name="question"
            rules={[
              {
                required: true,
                message: intl.formatMessage({
                  id: 'pages.supportFaq.form.questionRequired',
                  defaultMessage: '请输入问题',
                }),
              },
            ]}
          >
            <Input.TextArea rows={3} />
          </Form.Item>
          <Form.Item
            label={intl.formatMessage({
              id: 'pages.supportFaq.field.answer',
              defaultMessage: '答案',
            })}
            name="answer"
            rules={[
              {
                required: true,
                message: intl.formatMessage({
                  id: 'pages.supportFaq.form.answerRequired',
                  defaultMessage: '请输入答案',
                }),
              },
            ]}
          >
            <Input.TextArea rows={6} />
          </Form.Item>
          <Form.Item
            label={intl.formatMessage({
              id: 'pages.supportFaq.field.category',
              defaultMessage: '分类',
            })}
            name="category"
          >
            <Input />
          </Form.Item>
          <Form.Item
            label={intl.formatMessage({
              id: 'pages.supportFaq.field.tags',
              defaultMessage: '标签',
            })}
            name="tags"
          >
            <Input placeholder="," />
          </Form.Item>
          <Form.Item
            label={intl.formatMessage({
              id: 'pages.supportFaq.field.visible',
              defaultMessage: '可见',
            })}
            name="visible"
            valuePropName="checked"
          >
            <Switch />
          </Form.Item>
          <Form.Item
            label={intl.formatMessage({
              id: 'pages.supportFaq.field.sort',
              defaultMessage: '排序',
            })}
            name="sort"
          >
            <Input type="number" />
          </Form.Item>
        </ModalForm>
      </Card>
    </PageContainer>
  );
}
