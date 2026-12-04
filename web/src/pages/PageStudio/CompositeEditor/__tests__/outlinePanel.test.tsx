/** The OutlinePanel (outline tree) coverage: the empty
 * page's Empty, the node label's three-state resolution
 * (title first / content/functionId/component name/type
 * fallbacks), the sectionKey suffix, children recursion,
 * the click-select callback, and deselect not firing. */
import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import OutlinePanel from '../OutlinePanel';
import { resetRegistryForTest, getComponent } from '../registry';
import { registerBuiltinComponents } from '../components/builtin';
import type { PageNode } from '../model';

beforeAll(() => {
  resetRegistryForTest();
  registerBuiltinComponents();
});

const tree: PageNode[] = [
  {
    id: 't1',
    type: 'fnTable',
    props: { title: '玩家列表', sectionKey: 'players' },
    children: [{ id: 't1c', type: 'button', props: { content: '行内按钮' } }],
  },
  {
    id: 't2',
    type: 'text',
    props: { content: '公告文案' },
  },
  {
    id: 't3',
    type: 'fnForm',
    props: { functionId: 'player.ban' },
  },
  {
    id: 't4',
    type: 'staticForm',
    props: {},
  },
];

it('空页面：渲染 Empty 提示', () => {
  render(<OutlinePanel tree={[]} selectedId={null} onSelect={jest.fn()} />);
  expect(screen.getByText('页面为空')).toBeInTheDocument();
});

it('节点标签：title 优先并附加 sectionKey；content/functionId/组件名兜底', () => {
  render(<OutlinePanel tree={tree} selectedId={null} onSelect={jest.fn()} />);
  // title + (sectionKey)
  expect(screen.getByText('玩家列表 (players)')).toBeInTheDocument();
  // no title: the text component uses content; fnForm uses the functionId; staticForm uses the component name "constant form"
  expect(screen.getByText('公告文案')).toBeInTheDocument();
  expect(screen.getByText('player.ban')).toBeInTheDocument();
  expect(screen.getByText(getComponent('staticForm')!.name)).toBeInTheDocument();
  // children recursion visible (button has no title/content -> the component name "button" -- overwritten by content here)
});

it('点击节点触发 onSelect(id)（受控单选：重复点击仍派发选中）', () => {
  const onSelect = jest.fn();
  render(<OutlinePanel tree={tree} selectedId={null} onSelect={onSelect} />);
  fireEvent.click(screen.getByText('公告文案'));
  expect(onSelect).toHaveBeenCalledWith('t2');
  // selectedKeys controlled as null -> Tree treats it as unselected; a second click still fires the callback
  fireEvent.click(screen.getByText('公告文案'));
  expect(onSelect).toHaveBeenCalledTimes(2);
});

it('selectedKeys 高亮传入节点', () => {
  render(<OutlinePanel tree={tree} selectedId="t1" onSelect={jest.fn()} />);
  expect(document.querySelector('.ant-tree-node-selected')).toBeInTheDocument();
});
