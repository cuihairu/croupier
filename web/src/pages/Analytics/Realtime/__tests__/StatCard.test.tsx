/** The StatCard migration-semantics regression (moved
 * in 2026-09 from a hand-written Card+Statistic+spark
 * slot to the pro-components StatisticCard's chart
 * slot):
 * 1. the basic form renders the title and the value;
 * 2. with a spark passed, the chart slot renders the
 *    series chart;
 * 3. without a spark no chart placeholder renders
 *    (snapshot metrics carry no dead sparkline);
 * 4. while loading no value content renders. */
import React from 'react';
import { render, screen } from '@testing-library/react';
import StatCard from '../StatCard';

describe('StatCard', () => {
  it('基础形态：渲染标题与数值', () => {
    render(<StatCard title="在线" value={42} />);
    expect(screen.getByText('在线')).toBeInTheDocument();
    expect(screen.getByText('42')).toBeInTheDocument();
  });

  it('带 spark：chart slot 渲染 sparkline（svg）', () => {
    const { container } = render(
      <StatCard
        title="QPS"
        value={7}
        spark={[
          [-2, 1],
          [-1, 3],
          [0, 2],
        ]}
      />,
    );
    expect(container.querySelector('svg')).toBeInTheDocument();
  });

  it('无 spark：不渲染图表占位', () => {
    const { container } = render(<StatCard title="在线" value={1} />);
    expect(container.querySelector('svg')).not.toBeInTheDocument();
  });

  it('loading：不渲染数值内容', () => {
    render(<StatCard loading title="在线" value={42} />);
    expect(screen.queryByText('42')).not.toBeInTheDocument();
  });

  it('contentStyle：映射 antd 6 styles.content（valueStyle 已废弃）', () => {
    const { container } = render(
      <StatCard title="实时在线" value={42} contentStyle={{ color: '#cf1322' }} />,
    );
    const content = container.querySelector('.ant-statistic-content');
    expect(content).toBeInTheDocument();
    expect(content).toHaveStyle({ color: 'rgb(207, 19, 34)' });
  });

  it('无 spark 时渲染与 sparkline 等高的空白占位（网格等高，非 svg）', () => {
    const { container } = render(<StatCard title="在线" value={1} />);
    const placeholder = container.querySelector('div[aria-hidden="true"]');
    expect(placeholder).toBeInTheDocument();
    expect(placeholder).toHaveStyle({ height: '40px' });
    // the placeholder is not a dead sparkline: still no svg
    expect(container.querySelector('svg')).not.toBeInTheDocument();
  });

  it('卡片根 height:100%（配合 grid 单元格拉伸等高）', () => {
    const { container } = render(<StatCard title="在线" value={1} />);
    const card = container.querySelector('.ant-pro-card');
    expect(card).toHaveStyle({ height: '100%' });
  });
});
