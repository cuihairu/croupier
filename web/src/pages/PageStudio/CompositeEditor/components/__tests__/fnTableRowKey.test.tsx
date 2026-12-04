/** The direct test of FnTable.Preview's Table rowKey:
 * rowKey uses the row-index string
 * (`(_, i) => String(i)`), but Preview passes no
 * dataSource and rc-table never calls it on the
 * production path -- this suite mocks the antd Table,
 * captures the props, and calls it directly, asserting
 * the index -> string mapping (filling the FN coverage
 * gap). */
import React from 'react';
import { render } from '@testing-library/react';
import { fnTable } from '../FnTable';
import type { PageNode } from '../../model';

jest.mock('antd', () => {
  const R = require('react') as typeof React;
  const actual = jest.requireActual('antd');
  let captured: Record<string, unknown> | null = null;
  const Table = (props: Record<string, unknown>) => {
    captured = props;
    return R.createElement('div', { 'data-testid': 'table-stub' });
  };
  return { ...actual, Table, __tableProps: () => captured };
});

const antdMock = jest.requireMock('antd') as {
  __tableProps: () => Record<string, unknown> | null;
};

describe('FnTable.Preview rowKey（行索引键映射）', () => {
  it('rowKey 把行索引映射为字符串（String(i)）', () => {
    const node: PageNode = { id: 't1', type: 'fnTable', props: { columns: ['id'] } };
    const { getByTestId } = render(<fnTable.Preview node={node} />);
    expect(getByTestId('table-stub')).toBeInTheDocument();
    const rowKey = antdMock.__tableProps()?.rowKey as
      ((record: unknown, index?: number) => string) | undefined;
    expect(rowKey).toBeInstanceOf(Function);
    expect(rowKey?.(undefined, 0)).toBe('0');
    expect(rowKey?.(undefined, 3)).toBe('3');
    expect(rowKey?.(undefined, 12)).toBe('12');
  });
});
