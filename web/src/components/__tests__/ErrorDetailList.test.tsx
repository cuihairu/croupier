/** ErrorDetailList: the inline detail list for a
 * unified error body's details (shared by the
 * save/publish dialogs and the composite-page preview
 * bar). Covers the map shape, the form-style array
 * shape, and no-details inputs. */
import React from 'react';
import { render, screen } from '@testing-library/react';
import ErrorDetailList from '../ErrorDetailList';

describe('ErrorDetailList', () => {
  it('map 形态 details：字段路径 code + 原因逐条列出', () => {
    render(
      <ErrorDetailList
        error={{
          data: {
            error: 'validation_failed',
            message: 'composite page cannot be generated',
            details: {
              'sections[1].functionId': 'function no.such.fn contract not found',
              'sections[0].key': 'duplicate section key "k1"',
            },
          },
        }}
      />,
    );

    const items = screen.getAllByRole('listitem');
    expect(items).toHaveLength(2);
    expect(items[0].textContent).toBe(
      'sections[1].functionId: function no.such.fn contract not found',
    );
    expect(items[1].textContent).toBe('sections[0].key: duplicate section key "k1"');
    expect(items[0].querySelector('code')?.textContent).toBe('sections[1].functionId');
    expect(document.querySelectorAll('code').length).toBe(2);
  });

  it('表单式数组 details：缺 field 时只渲染 message（不渲染 code 字段）', () => {
    render(
      <ErrorDetailList error={{ data: { details: [{ field: '', message: '整体校验失败' }] } }} />,
    );

    expect(screen.getByText('整体校验失败')).toBeInTheDocument();
    expect(document.querySelectorAll('code').length).toBe(0);
  });

  it('无 details：不渲染任何内容', () => {
    const { container } = render(<ErrorDetailList error={{ data: { message: 'boom' } }} />);
    expect(container).toBeEmptyDOMElement();
  });
});
