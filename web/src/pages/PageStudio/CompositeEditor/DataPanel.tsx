import React, { useEffect, useState } from 'react';
import { Button, Table, Typography } from 'antd';
import { CaretDownOutlined, CaretRightOutlined, PlayCircleOutlined } from '@ant-design/icons';
import { FormattedMessage, useIntl } from '@umijs/max';
import { invokeFunction, type FunctionDescriptor } from '@/services/api/functions';
import { extractErrorMessage } from '@/utils/errors';
import { sectionParams } from './types';
import type { PageNode } from './model';

const { Text } = Typography;

type JSONRecord = Record<string, unknown>;

/** Bottom data panel (edit mode): one-click trial run of the selected function
 * component with results shown inline (Appsmith bottom Query panel style --
 * inspect data while editing). */
export default function DataPanel({
  node,
  fn,
}: {
  node: PageNode | undefined;
  fn: FunctionDescriptor | undefined;
}) {
  const [open, setOpen] = useState(false);
  const [running, setRunning] = useState(false);
  const [error, setError] = useState('');
  const [data, setData] = useState<JSONRecord | null>(null);
  const intl = useIntl();

  // Reset data/error when selected node changes to avoid showing stale results
  useEffect(() => {
    setData(null);
    setError('');
  }, [node?.id]);

  if (
    !node ||
    !fn ||
    (node.type !== 'fnTable' && node.type !== 'fnFields' && node.type !== 'fnForm')
  ) {
    return null;
  }

  const params = sectionParams(fn);
  const run = async () => {
    setRunning(true);
    setError('');
    try {
      const resp = (await invokeFunction(fn.id, {})) as JSONRecord;
      setData(resp);
    } catch (err) {
      setError(
        extractErrorMessage(
          err,
          intl.formatMessage({
            id: 'pages.pageStudio.editor.dataPanel.runFailed',
            defaultMessage: '执行失败',
          }),
        ),
      );
    } finally {
      setRunning(false);
    }
  };

  const rawInner = data ? (data.result ?? data) : undefined;
  const inner =
    rawInner && typeof rawInner === 'object' && !Array.isArray(rawInner)
      ? (rawInner as JSONRecord)
      : {};
  const items = Array.isArray(inner?.items) ? (inner!.items as JSONRecord[]) : [];

  return (
    <div style={{ borderTop: '1px solid #f0f0f0', background: '#fff' }}>
      <div
        style={{
          padding: '6px 16px',
          cursor: 'pointer',
          display: 'flex',
          alignItems: 'center',
          gap: 8,
        }}
        onClick={() => setOpen(!open)}
      >
        {open ? <CaretDownOutlined /> : <CaretRightOutlined />}
        <Text strong style={{ fontSize: 12 }}>
          <FormattedMessage id="pages.pageStudio.editor.dataPanel.title" defaultMessage="数据" />
        </Text>
        <Text type="secondary" style={{ fontSize: 11 }}>
          <FormattedMessage
            id="pages.pageStudio.editor.dataPanel.runHint"
            defaultMessage="试跑 {fnId}（{paramCount} 个参数，默认空跑）"
            values={{ fnId: fn.id, paramCount: params.length }}
          />
        </Text>
        <Button
          size="small"
          type="primary"
          ghost
          icon={<PlayCircleOutlined />}
          loading={running}
          onClick={(e) => {
            e.stopPropagation();
            setOpen(true);
            void run();
          }}
        >
          <FormattedMessage
            id="pages.pageStudio.editor.previewNode.executeButton"
            defaultMessage="执行"
          />
        </Button>
      </div>
      {open && (
        <div style={{ padding: '0 16px 12px', maxHeight: 260, overflow: 'auto' }}>
          {error && (
            <Text type="danger" style={{ fontSize: 12 }}>
              {error}
            </Text>
          )}
          {items.length > 0 && (
            <Table<JSONRecord>
              size="small"
              rowKey={(_, i) => String(i)}
              pagination={{ pageSize: 5, size: 'small' }}
              dataSource={items}
              columns={Object.keys(items[0])
                .slice(0, 8)
                .map((k) => ({
                  title: k,
                  key: k,
                  render: (_: unknown, row: JSONRecord) => (
                    <Text style={{ fontSize: 12 }}>{String(row[k] ?? '')}</Text>
                  ),
                }))}
            />
          )}
          {data !== null && !error && items.length === 0 && (
            <pre style={{ fontSize: 12, background: '#fafafa', padding: 8, borderRadius: 4 }}>
              {String(JSON.stringify(inner, null, 2) ?? '')}
            </pre>
          )}
        </div>
      )}
    </div>
  );
}
