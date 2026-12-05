import React, { useEffect, useState } from 'react';
import { Button, Card, Space, Spin, Tag, Typography } from 'antd';
import { AppstoreOutlined, ThunderboltOutlined } from '@ant-design/icons';
import { request, useIntl } from '@umijs/max';
import {
  instantiateTemplateDetailed,
  type ComponentTemplateDTO,
  type DanglingTemplateRef,
} from './ComponentLibrary';
import TemplateThumb from './TemplateThumb';
import { localizedText } from '@/utils/localizedText';
import type { PageNode } from './model';

const { Text, Title } = Typography;

type QuickStartTemplate = ComponentTemplateDTO & { tree?: PageNode[] };

/**
 * Start from a template (the blank-canvas onboarding): lists composite templates; clicking one instantiates it as
 * the initial page; "start from blank" switches to an empty canvas for free-form building (with a way back).
 * Single-node templates work as a starting point too (D1: a single-block composite page is legal).
 */
export default function TemplateQuickStart({
  templates,
  onPick,
  onStartBlank,
}: {
  /** Templates already loaded externally (tests/reuse); when absent, fetch them here. */
  templates?: QuickStartTemplate[];
  onPick: (nodes: PageNode[], tpl: QuickStartTemplate, dangling?: DanglingTemplateRef[]) => void;
  /** "Start from blank": switch to the empty canvas (drag into the root drop zone or click in the left panel to build). */
  onStartBlank?: () => void;
}) {
  const intl = useIntl();
  const [fetched, setFetched] = useState<QuickStartTemplate[] | null>(null);
  const [loading, setLoading] = useState(false);

  useEffect(() => {
    if (templates) return;
    setLoading(true);
    request('/api/v1/component-templates', { skipErrorHandler: true })
      .then((resp) => {
        const items = Array.isArray(resp)
          ? resp
          : ((resp as { items?: QuickStartTemplate[] })?.items ?? []);
        setFetched(items);
      })
      .catch(() => setFetched([]))
      .finally(() => setLoading(false));
  }, [templates]);

  const list = templates ?? fetched ?? [];
  const combos = list;

  return (
    <Card size="small">
      <Space size={6} style={{ marginBottom: 8 }}>
        <ThunderboltOutlined style={{ color: 'var(--brand-2)' }} />
        <Title level={5} style={{ margin: 0 }}>
          {intl.formatMessage({
            id: 'pages.pageStudio.editor.quickStart.title',
            defaultMessage: '从模板开始',
          })}
        </Title>
        <Text type="secondary" style={{ fontSize: 12 }}>
          {intl.formatMessage({
            id: 'pages.pageStudio.editor.quickStart.subtitle',
            defaultMessage: '选择一个组合模板作为页面起点，之后可继续拖入积木微调',
          })}
        </Text>
        {onStartBlank && (
          <Button
            type="link"
            size="small"
            style={{ marginLeft: 'auto', padding: 0 }}
            onClick={onStartBlank}
          >
            {intl.formatMessage({
              id: 'pages.pageStudio.editor.quickStart.startBlank',
              defaultMessage: '从空白开始',
            })}
          </Button>
        )}
      </Space>
      {loading ? (
        <Spin size="small" />
      ) : combos.length === 0 ? (
        <Text type="secondary" style={{ fontSize: 12 }}>
          {intl.formatMessage({
            id: 'pages.pageStudio.editor.quickStart.empty',
            defaultMessage:
              '暂无组合模板——可先到「组件模板」页从契约重新生成，或直接从左侧面板拖入组件',
          })}
        </Text>
      ) : (
        <div
          style={{
            display: 'grid',
            gridTemplateColumns: 'repeat(auto-fill, minmax(220px, 1fr))',
            gap: 8,
          }}
        >
          {combos.map((tpl) => {
            const name = localizedText(tpl.name, 'zh-CN', tpl.key);
            const desc = localizedText(tpl.description, 'zh-CN');
            const fns = tpl.requiredFunctions ?? [];
            return (
              <Card
                key={tpl.key}
                size="small"
                hoverable
                style={{ borderColor: '#f0f0f0' }}
                onClick={() => {
                  const { nodes, dangling } = instantiateTemplateDetailed(tpl);
                  onPick(nodes, tpl, dangling);
                }}
              >
                <Space size={6}>
                  <AppstoreOutlined style={{ color: 'var(--brand-2)' }} />
                  <Text strong style={{ fontSize: 12 }}>
                    {name}
                  </Text>
                  {tpl.builtin && (
                    <Tag style={{ marginRight: 0, fontSize: 10 }}>
                      {intl.formatMessage({
                        id: 'pages.pageStudio.templates.tag.builtin',
                        defaultMessage: '内置',
                      })}
                    </Tag>
                  )}
                </Space>
                <TemplateThumb tree={tpl.tree ?? []} />
                <div>
                  <Text type="secondary" style={{ fontSize: 11 }}>
                    {desc ||
                      intl.formatMessage(
                        {
                          id: 'pages.pageStudio.editor.quickStart.sectionCount',
                          defaultMessage: '{count} 个区块',
                        },
                        { count: tpl.tree?.length ?? 0 },
                      )}
                  </Text>
                </div>
                {fns.length > 0 && (
                  <div style={{ marginTop: 4 }}>
                    {fns.slice(0, 3).map((f) => (
                      <Tag key={f} style={{ fontSize: 10, marginRight: 2 }}>
                        {f}
                      </Tag>
                    ))}
                    {fns.length > 3 && (
                      <Text type="secondary" style={{ fontSize: 10 }}>
                        +{fns.length - 3}
                      </Text>
                    )}
                  </div>
                )}
              </Card>
            );
          })}
        </div>
      )}
    </Card>
  );
}
