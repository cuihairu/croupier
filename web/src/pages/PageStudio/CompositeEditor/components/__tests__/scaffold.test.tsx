import { allowedAtRoot, resetRegistryForTest } from '../../registry';
import { registerBuiltinComponents, viewTypeToComponent } from '../builtin';
import type { ComponentType } from '../../model';
import type { FunctionDescriptor } from '@/services/api/functions';

const listFn: FunctionDescriptor = {
  id: 'inventory.list',
  operation: 'list',
  resource: 'inventory',
  inputSchema: {
    type: 'object',
    required: ['playerId'],
    properties: { playerId: { type: 'string' }, limit: { type: 'integer' } },
  },
  outputSchema: {
    type: 'object',
    properties: { id: { type: 'string' }, name: { type: 'string' }, quantity: { type: 'integer' } },
  },
};

const formFn: FunctionDescriptor = {
  id: 'player.ban',
  operation: 'update',
  resource: 'player',
  inputSchema: {
    type: 'object',
    required: ['playerId', 'reason'],
    properties: {
      playerId: { type: 'string' },
      reason: { type: 'string' },
      days: { type: 'integer' },
    },
  },
  outputSchema: { type: 'object', properties: { ok: { type: 'boolean' } } },
};

const getFn: FunctionDescriptor = {
  id: 'player.get',
  operation: 'get',
  resource: 'player',
  inputSchema: {
    type: 'object',
    required: ['playerId'],
    properties: { playerId: { type: 'string' } },
  },
  outputSchema: {
    type: 'object',
    properties: { uid: { type: 'string' }, level: { type: 'integer' }, vip: { type: 'integer' } },
  },
};

beforeAll(() => {
  resetRegistryForTest();
  registerBuiltinComponents();
});

describe('builtin components scaffold（契约→组件默认值，防回归快照）', () => {
  it('fnTable：列=输出 schema 全选，autoRun 开', () => {
    const props = viewTypeToComponent('table') && (undefined as never);
    void props;
    const def = resetAndGet('fnTable');
    expect(def.scaffold(listFn)).toEqual({
      functionId: 'inventory.list',
      title: 'inventory.list',
      span: 24,
      autoRun: true,
      columns: ['id', 'name', 'quantity'],
    });
  });

  it('fnTable：无契约（拖入时函数列表未就绪/未选函数）回退兜底骨架', () => {
    const def = resetAndGet('fnTable');
    expect(def.scaffold(undefined)).toEqual({
      functionId: '',
      title: '表格',
      span: 24,
      autoRun: true,
      columns: [],
    });
  });

  it('fnForm：display 默认 inline', () => {
    const def = resetAndGet('fnForm');
    expect(def.scaffold(formFn)).toEqual({
      functionId: 'player.ban',
      title: 'player.ban',
      span: 24,
      display: 'inline',
    });
  });

  it('fnFields：默认半宽 autoRun', () => {
    const def = resetAndGet('fnFields');
    expect(def.scaffold(getFn)).toEqual({
      functionId: 'player.get',
      title: 'player.get',
      span: 12,
      autoRun: true,
    });
  });

  it('基础组件 scaffold', () => {
    expect(resetAndGet('button').scaffold()).toEqual({
      title: '按钮',
      btnStyle: 'default',
      span: 6,
    });
    expect(resetAndGet('modal').scaffold()).toEqual({ title: '操作', width: 'medium' });
    expect(resetAndGet('text').scaffold()).toEqual({ content: '说明文本', level: 'p', span: 24 });
  });

  it('modal 只接受 fnForm 子节点', () => {
    const def = resetAndGet('modal');
    expect(def.allowedChildren).toEqual(['fnForm']);
  });

  it('tabs scaffold：默认整宽', () => {
    expect(resetAndGet('tabs').scaffold()).toEqual({ span: 24 });
  });
});

describe('allowedAtRoot（根级放置约束：V1 全部组件可入根级）', () => {
  it.each([
    'fnTable',
    'fnForm',
    'fnFields',
    'staticForm',
    'button',
    'modal',
    'container',
    'tabs',
    'text',
  ] as ComponentType[])('%s → 根级可放置', (type) => {
    // fnForm takes the `|| true` right side, the rest take the `!== 'fnForm'` left side -- both constant true
    expect(allowedAtRoot(type)).toBe(true);
  });
});

function resetAndGet(type: string) {
  const mods = require('../../registry');
  const def = mods.getComponent(type);
  if (!def) throw new Error(`missing ${type}`);
  return def;
}

describe('builtin propSchema 字段声明（属性面板渲染约定）', () => {
  const ctx = {
    nodes: [] as never[],
    fnById: new Map(),
    fn: listFn,
    allFns: [listFn, formFn],
  } as never;

  it('fnTable.columns：format=columns + enum=输出字段（Checkbox.Group 渲染）', () => {
    const schema = resetAndGet('fnTable').propSchema(ctx) as {
      properties: Record<string, { format?: string; items?: { enum?: string[] } }>;
    };
    const cols = schema.properties.columns;
    expect(cols?.format).toBe('columns');
    expect(cols?.items?.enum).toEqual(['id', 'name', 'quantity']);
  });

  it('fnTable.rowActions：format=rowActions（行操作编辑器渲染）', () => {
    const schema = resetAndGet('fnTable').propSchema(ctx) as {
      properties: Record<string, { format?: string }>;
    };
    expect(schema.properties.rowActions?.format).toBe('rowActions');
  });

  it('事件声明：button=onClick；fnForm=onSuccess/onError；fnTable=行点击/行选中', () => {
    expect(resetAndGet('button').events?.map((e) => e.name)).toEqual(['onClick']);
    expect(resetAndGet('fnForm').events?.map((e) => e.name)).toEqual(['onSuccess', 'onError']);
    expect(resetAndGet('fnTable').events?.map((e) => e.name)).toEqual([
      'onRowClick',
      'onRowSelected',
    ]);
    expect(resetAndGet('text').events?.map((e) => e.name)).toEqual(['onClick']);
    expect(resetAndGet('fnFields').events?.map((e) => e.name)).toEqual(['onClick']);
  });
});
