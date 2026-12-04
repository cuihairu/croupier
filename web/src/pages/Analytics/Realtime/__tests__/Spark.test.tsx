import { render } from '@testing-library/react';
import Spark from '../Spark';

/** The Spark branch face: the empty-data placeholder, degenerate sequences (equal x/y hit the divide-by-zero guard branches), and the regular polyline path. */
describe('Spark 趋势折线', () => {
  it('data 为 null/undefined 或少于 2 点时渲染空占位（不画线）', () => {
    for (const data of [null, undefined, [], [[1, 2]] as [number, number][]]) {
      const { container, unmount } = render(<Spark data={data as unknown as [number, number][]} />);
      expect(container.querySelector('svg')).toBeNull();
      expect(container.firstChild).toHaveStyle({ height: '40px' });
      unmount();
    }
  });

  it('x 全等（同一时间戳多点）走防除零分支仍成线', () => {
    const { container } = render(
      <Spark
        data={[
          [5, 1],
          [5, 3],
        ]}
      />,
    );
    const path = container.querySelector('path');
    expect(path).not.toBeNull();
    // x1===x0 -> sx stays p=3; both points sit at x=3 (a vertical segment)
    expect(path!.getAttribute('d')).toContain('M3,');
    expect(path!.getAttribute('d')).toMatch(/L3,/);
  });

  it('y 全等（常数值序列）走防除零分支落在底边', () => {
    const { container } = render(
      <Spark
        data={[
          [1, 7],
          [2, 7],
          [3, 7],
        ]}
      />,
    );
    const d = container.querySelector('path')!.getAttribute('d')!;
    // y1===y0 -> sy stays h-p=37: every point's y coordinate is 37 (a horizontal segment)
    const ys = d
      .split(/[ML]/)
      .filter(Boolean)
      .map((seg) => seg.trim().split(',')[1]);
    expect(ys.every((y) => y === '37')).toBe(true);
  });

  it('常规序列生成 M 首点 + L 续点的折线路径', () => {
    const { container } = render(
      <Spark
        data={[
          [1, 1],
          [2, 2],
          [3, 3],
        ]}
      />,
    );
    const d = container.querySelector('path')!.getAttribute('d')!;
    expect(d.startsWith('M')).toBe(true);
    expect((d.match(/L/g) || []).length).toBe(2);
    expect(container.querySelector('svg')).toHaveAttribute('width', '100%');
  });
});
