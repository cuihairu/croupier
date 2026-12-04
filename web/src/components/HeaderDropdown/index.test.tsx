/** HeaderDropdown: a pass-through Dropdown wrapper --
 * overlayClassName merges with the createStyles built-in
 * classes, placement/children/menu pass through, and
 * without an overlayClassName only the built-in styles
 * apply. */
import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import HeaderDropdown from './index';

const menuProps = { items: [{ key: 'edit', label: '下拉菜单项' }] };

/** Opens the popup by hovering the trigger; returns the popup root element (.ant-dropdown). */
async function openDropdown(triggerText: string): Promise<HTMLElement> {
  fireEvent.mouseEnter(screen.getByText(triggerText));
  const item = await screen.findByText('下拉菜单项', undefined, { timeout: 5000 });
  return item.closest('.ant-dropdown') as HTMLElement;
}

describe('HeaderDropdown', () => {
  it('渲染触发器，hover 打开菜单，overlayClassName 与内置样式类合并', async () => {
    render(
      <HeaderDropdown overlayClassName="my-overlay-cls" menu={menuProps}>
        <span>触发器甲</span>
      </HeaderDropdown>,
    );
    expect(screen.getByText('触发器甲')).toBeInTheDocument();
    const popup = await openDropdown('触发器甲');
    expect(popup.className).toContain('ant-dropdown');
    expect(popup.className).toContain('my-overlay-cls');
  });

  it('不传 overlayClassName：弹层仅含内置样式类，placement 透传生效', async () => {
    render(
      <HeaderDropdown placement="bottomCenter" menu={menuProps}>
        <span>触发器乙</span>
      </HeaderDropdown>,
    );
    const popup = await openDropdown('触发器乙');
    expect(popup.className).toContain('ant-dropdown');
    expect(popup.className).not.toContain('my-overlay-cls');
    // antd normalizes bottomCenter to placement-bottom (distinct from the default bottomLeft)
    expect(popup.classList.contains('ant-dropdown-placement-bottom')).toBe(true);
    expect(popup.classList.contains('ant-dropdown-placement-bottomLeft')).toBe(false);
  });
});
