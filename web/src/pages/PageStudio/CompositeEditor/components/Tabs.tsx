import { useState } from 'react';
import { Space, Tabs as AntTabs, Tag, Typography } from 'antd';
import { FormattedMessage, getIntl } from '@umijs/max';
import { getComponent } from '../registry';
import type { ComponentDef } from '../registry';
import type { PageNode } from '../model';
import { spanSchema } from './shared';

const { Text } = Typography;

// The display name/propSchema titles resolve through getIntl (evaluated at module level; precedent: Modal.tsx);
// the scaffold default values are edit-tree data and stay Chinese, untouched.
const intl = getIntl();

/** The default label for an unnamed tab (Tab N). */
const pageLabel = (page: PageNode, idx: number): string =>
  typeof page.props.title === 'string' && page.props.title.trim()
    ? page.props.title
    : intl.formatMessage(
        {
          id: 'pages.pageStudio.editor.component.tabs.tabFallback',
          defaultMessage: '页签 {n}',
        },
        { n: idx + 1 },
      );

/**
 * The tab container (a V2 composite container): children=container (one page per container,
 * props.title = the tab label). The compile output flattens into sections with display='tab' + group
 * (the same group renders into the same Tabs) + tab (the tab label); the publish side aggregates back by group/tab.
 */
export const tabs: ComponentDef = {
  type: 'tabs',
  name: intl.formatMessage({
    id: 'pages.pageStudio.editor.component.tabs.name',
    defaultMessage: '页签容器',
  }),
  icon: (
    <Tag color="cyan">
      <FormattedMessage
        id="pages.pageStudio.editor.component.tabs.name"
        defaultMessage="页签容器"
      />
    </Tag>
  ),
  category: 'basic',
  allowedChildren: ['container'],
  propSchema: () => ({
    type: 'object',
    properties: {
      sectionKey: {
        type: 'string',
        title: intl.formatMessage({
          id: 'pages.pageStudio.editor.component.tabs.prop.sectionKey',
          defaultMessage: '页签组名（可选，缺省自动）',
        }),
      },
      span: { ...spanSchema(), default: 24 },
    },
  }),
  scaffold: () => ({ span: 24 }),
  Preview: ({ node }) => {
    // activeTab is edit-time UI state: the local state exists only to trigger re-renders; the real value is written lightly into
    // node.props.activeTab (it never enters undo/compile output; when a drop lands on tabs, it is read to locate the active page).
    const [, bump] = useState(0);
    const pages = (node.children ?? []).filter((c) => c.type === 'container');
    const activeProp = typeof node.props.activeTab === 'string' ? node.props.activeTab : '';
    const activeKey = pages.some((p) => p.id === activeProp) ? activeProp : pages[0]?.id;
    if (pages.length === 0) {
      return (
        <Text type="secondary" style={{ fontSize: 11 }}>
          {intl.formatMessage({
            id: 'pages.pageStudio.editor.component.tabs.previewHint',
            defaultMessage: '空页签容器——拖入表格/字段卡/按钮/文本（自动进当前页签）',
          })}
        </Text>
      );
    }
    return (
      <AntTabs
        size="small"
        activeKey={activeKey}
        onChange={(k) => {
          node.props.activeTab = k;
          bump((n) => n + 1);
        }}
        items={pages.map((page, i) => ({
          key: page.id,
          label: pageLabel(page, i),
          children:
            page.children && page.children.length > 0 ? (
              <Space orientation="vertical" size={6} style={{ width: '100%' }}>
                {page.children.map((c) => {
                  const def = getComponent(c.type);
                  return def ? (
                    <div key={c.id}>
                      <def.Preview node={c} />
                    </div>
                  ) : null;
                })}
              </Space>
            ) : (
              <Text type="secondary" style={{ fontSize: 11 }}>
                {intl.formatMessage({
                  id: 'pages.pageStudio.editor.component.tabs.emptyTab',
                  defaultMessage: '空页签——拖入组件',
                })}
              </Text>
            ),
        }))}
      />
    );
  },
};
