/** The PropsPanel custom propSchema path (registry-isolated
 * direct rendering): the built-in components' propSchema
 * always produces properties, so the empty-bucket side
 * with no properties and the bucket-title ?? key fallback
 * cannot be covered -- this file resets and re-registers
 * the same-named types ('text'/'button') with custom
 * schemas to trigger these two fallback chains precisely.
 */
import React from 'react';
import { render, screen } from '@testing-library/react';
import { App } from 'antd';
import PropsPanel from '../PropsPanel';
import { registerComponent, resetRegistryForTest, type PreviewProps } from '../registry';
import type { PageNode } from '../model';
import type { JSONSchema } from '@/types/dashboard';

const stubPreview = ({ node }: PreviewProps) => <div data-testid={`preview-${node.id}`} />;

beforeAll(() => {
  resetRegistryForTest();
  // bare text: the propSchema has no properties -> the buckets all empty (the Empty fallback path)
  registerComponent({
    type: 'text',
    name: '裸文本',
    icon: null,
    category: 'basic',
    propSchema: () => ({ type: 'object' }) as JSONSchema,
    scaffold: () => ({}),
    Preview: stubPreview,
  });
  // bare button: the staticSchema/condition fields both lack titles -> the bucket titles fall back to the key
  registerComponent({
    type: 'button',
    name: '裸按钮',
    icon: null,
    category: 'basic',
    propSchema: () =>
      ({
        type: 'object',
        properties: {
          rawStatic: { type: 'string', format: 'staticSchema' },
          rawCond: { type: 'object', format: 'condition' },
        },
      }) as JSONSchema,
    scaffold: () => ({}),
    Preview: stubPreview,
  });
});

function renderPanel(node: PageNode) {
  render(
    <App>
      <PropsPanel
        node={node}
        nodes={[node]}
        allFns={[]}
        fnById={new Map()}
        onPatch={jest.fn()}
        onDelete={jest.fn()}
      />
    </App>,
  );
}

describe('schema 无 properties：分桶全空 → Empty 兜底', () => {
  it('properties 缺省：渲染「无配置字段」提示', () => {
    renderPanel({ id: 't-empty', type: 'text', props: {} });
    expect(screen.getByText('无配置字段')).toBeInTheDocument();
  });
});

describe('分桶标题兜底（字段无 title → 显示 key）', () => {
  it('staticSchema / condition 字段标题回退 key；非全空不出 Empty', async () => {
    renderPanel({ id: 'b-fallback', type: 'button', props: {} });
    expect(await screen.findByText('rawStatic')).toBeInTheDocument();
    expect(screen.getByText('rawCond')).toBeInTheDocument();
    // plainKeys empty + staticSchemaKeys non-empty -> the Empty condition does not hold
    expect(screen.queryByText('无配置字段')).not.toBeInTheDocument();
  });
});
