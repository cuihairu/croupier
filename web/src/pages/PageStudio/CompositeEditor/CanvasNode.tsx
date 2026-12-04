import React, { useCallback, useRef } from 'react';
import { Button, Card, Col, Dropdown, Row, Space, Tag, Typography } from 'antd';
import { CopyOutlined, DeleteOutlined, DragOutlined } from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import type { FunctionDescriptor } from '@/services/api/functions';
import { getComponent } from './registry';
import { parseAction } from './actions';
import type { PageNode } from './model';

const { Text } = Typography;

function spanOf(node: PageNode): number {
  const raw = Number(node.props.span ?? 24);
  return Number.isFinite(raw) && raw >= 4 && raw <= 24 ? raw : 24;
}

export interface CanvasNodeProps {
  node: PageNode;
  fn: FunctionDescriptor | undefined;
  selected: boolean;
  depth: number;
  /** Click to select (passes mouse events through: Shift+click = multi-select toggle, plain click = single select). */
  onSelect: (e?: React.MouseEvent) => void;
  onDelete: () => void;
  onDuplicate: () => void;
  onSpanChange: (span: number) => void;
  /** Selects the parent container (nested upward navigation). */
  onSelectParent?: () => void;
  /** Move up/down (context menu). */
  onMoveUp?: () => void;
  onMoveDown?: () => void;
  /** Save as component (context menu): when the multi-select set contains this node, save the set; otherwise save this node's subtree. */
  onSaveAsComponent?: () => void;
  /** Container child-node interactions: select/delete/sibling move. */
  selectedChildId?: string | null;
  onChildSelect?: (id: string) => void;
  onChildDelete?: (id: string) => void;
  onChildMove?: (id: string, dir: -1 | 1) => void;
  dragHandleProps: React.HTMLAttributes<HTMLElement>;
  canvasWidthRef: React.RefObject<HTMLDivElement | null>;
}

/** The canvas node: a real Preview + editing decorations (selection frame/drag handle/right-edge resize/action bar). */
export const CanvasNode: React.FC<CanvasNodeProps> = ({
  node,
  fn,
  selected,
  depth,
  onSelect,
  onDelete,
  onDuplicate,
  onSpanChange,
  onSelectParent,
  onMoveUp,
  onMoveDown,
  onSaveAsComponent,
  selectedChildId,
  onChildSelect,
  onChildDelete,
  onChildMove,
  dragHandleProps,
  canvasWidthRef,
}) => {
  const intl = useIntl();
  const def = getComponent(node.type);
  const Comp = def?.Preview;

  // Right-edge drag resize: px -> 24-grid
  const resizeRef = useRef<{ startX: number; startSpan: number } | null>(null);
  const onResizeDown = useCallback(
    (e: React.PointerEvent) => {
      e.preventDefault();
      e.stopPropagation();
      resizeRef.current = { startX: e.clientX, startSpan: spanOf(node) };
      const move = (ev: PointerEvent) => {
        if (!resizeRef.current || !canvasWidthRef.current) return;
        const total = canvasWidthRef.current.clientWidth || 1;
        const dx = ev.clientX - resizeRef.current.startX;
        const delta = Math.round((dx / total) * 24);
        onSpanChange(Math.min(24, Math.max(4, resizeRef.current.startSpan + delta)));
      };
      const up = () => {
        resizeRef.current = null;
        window.removeEventListener('pointermove', move);
        window.removeEventListener('pointerup', up);
      };
      window.addEventListener('pointermove', move);
      window.addEventListener('pointerup', up);
    },
    [node, onSpanChange, canvasWidthRef],
  );

  if (!Comp) return null;

  return (
    <Dropdown
      trigger={['contextMenu']}
      menu={{
        items: [
          {
            key: 'up',
            label: intl.formatMessage({
              id: 'pages.pageStudio.editor.node.moveUp',
              defaultMessage: '上移',
            }),
            onClick: ({ domEvent }) => {
              domEvent.stopPropagation();
              onMoveUp?.();
            },
            disabled: !onMoveUp,
          },
          {
            key: 'down',
            label: intl.formatMessage({
              id: 'pages.pageStudio.editor.node.moveDown',
              defaultMessage: '下移',
            }),
            onClick: ({ domEvent }) => {
              domEvent.stopPropagation();
              onMoveDown?.();
            },
            disabled: !onMoveDown,
          },
          {
            key: 'parent',
            label: intl.formatMessage({
              id: 'pages.pageStudio.editor.node.selectParent',
              defaultMessage: '选择父容器',
            }),
            onClick: ({ domEvent }) => {
              domEvent.stopPropagation();
              onSelectParent?.();
            },
            disabled: !onSelectParent,
          },
          { type: 'divider' as const },
          {
            key: 'save-component',
            label: intl.formatMessage({
              id: 'pages.pageStudio.editor.node.saveAsComponent',
              defaultMessage: '保存为组件',
            }),
            onClick: ({ domEvent }) => {
              domEvent.stopPropagation();
              onSaveAsComponent?.();
            },
            disabled: !onSaveAsComponent,
          },
          {
            key: 'dup',
            label: intl.formatMessage({
              id: 'pages.pageStudio.editor.node.duplicate',
              defaultMessage: '复制',
            }),
            onClick: ({ domEvent }) => {
              domEvent.stopPropagation();
              onDuplicate();
            },
          },
          {
            key: 'del',
            label: intl.formatMessage({
              id: 'pages.pageStudio.editor.node.delete',
              defaultMessage: '删除',
            }),
            danger: true,
            onClick: ({ domEvent }) => {
              domEvent.stopPropagation();
              onDelete();
            },
          },
        ],
      }}
    >
      <div onClick={onSelect} style={{ cursor: 'pointer', position: 'relative' }}>
        <Card
          size="small"
          style={{
            borderColor: selected ? 'var(--brand-2)' : undefined,
            boxShadow: selected ? '0 0 0 2px rgba(var(--brand-2-rgb), 0.15)' : undefined,
            height: '100%',
          }}
          title={
            <Space size={6}>
              <span
                {...dragHandleProps}
                onClick={(e) => e.stopPropagation()}
                style={{ cursor: 'grab', touchAction: 'none' }}
              >
                <DragOutlined style={{ color: selected ? 'var(--brand-2)' : '#999' }} />
              </span>
              {def?.icon}
              <Text strong style={{ fontSize: 13 }}>
                {String(node.props.title ?? node.props.content ?? def?.name ?? node.type)}
              </Text>
              {typeof node.props.sectionKey === 'string' && node.props.sectionKey && (
                <Tag
                  style={{ marginRight: 0, fontSize: 11, fontFamily: 'monospace' }}
                  color="geekblue"
                >
                  ⌗{node.props.sectionKey}
                </Tag>
              )}
            </Space>
          }
          extra={
            <Space size={2} onClick={(e) => e.stopPropagation()}>
              {node.type === 'button' && (
                <Tag
                  color={parseAction(node.props.onClick) ? 'blue' : 'default'}
                  style={{ marginRight: 0, cursor: 'pointer', fontSize: 11 }}
                  onClick={(e) => {
                    e.stopPropagation();
                    onSelect();
                  }}
                >
                  {parseAction(node.props.onClick)
                    ? intl.formatMessage({
                        id: 'pages.pageStudio.editor.node.actionBound',
                        defaultMessage: '已绑定动作',
                      })
                    : intl.formatMessage({
                        id: 'pages.pageStudio.editor.node.bindActionHint',
                        defaultMessage: '点击绑定动作 →',
                      })}
                </Tag>
              )}
              {node.props.autoRun === true && (
                <Tag color="green" style={{ marginRight: 0 }}>
                  {intl.formatMessage({
                    id: 'pages.pageStudio.editor.node.autoRunTag',
                    defaultMessage: '自动',
                  })}
                </Tag>
              )}
              {node.type === 'fnForm' && node.props.display === 'dialog' && (
                <Tag color="purple" style={{ marginRight: 0 }}>
                  {intl.formatMessage({
                    id: 'pages.pageStudio.editor.node.dialogTag',
                    defaultMessage: '弹窗',
                  })}
                </Tag>
              )}
              <Button size="small" type="text" icon={<CopyOutlined />} onClick={onDuplicate} />
              <Button
                size="small"
                type="text"
                danger
                icon={<DeleteOutlined />}
                onClick={onDelete}
              />
            </Space>
          }
        >
          <Comp node={node} fn={fn} />
          {/* Child-node interaction rendering applies only to container (V1 single-level container); a tabs page's container is
              rendered inside the Tabs Preview (tab interactions), and modal never renders through CanvasNode. */}
          {node.type === 'container' && node.children && node.children.length > 0 && (
            <Row gutter={[8, 8]} style={{ marginTop: 8 }}>
              {node.children.map((c, ci) => {
                const cdef = getComponent(c.type);
                if (!cdef) return null;
                return (
                  <Col key={c.id} span={spanOf(c)}>
                    <Dropdown
                      trigger={['contextMenu']}
                      menu={{
                        items: [
                          {
                            key: 'up',
                            label: intl.formatMessage({
                              id: 'pages.pageStudio.editor.node.moveUp',
                              defaultMessage: '上移',
                            }),
                            disabled: ci === 0,
                            onClick: ({ domEvent }) => {
                              domEvent.stopPropagation();
                              onChildMove?.(c.id, -1);
                            },
                          },
                          {
                            key: 'down',
                            label: intl.formatMessage({
                              id: 'pages.pageStudio.editor.node.moveDown',
                              defaultMessage: '下移',
                            }),
                            disabled: ci === node.children!.length - 1,
                            onClick: ({ domEvent }) => {
                              domEvent.stopPropagation();
                              onChildMove?.(c.id, 1);
                            },
                          },
                          { type: 'divider' as const },
                          {
                            key: 'del',
                            label: intl.formatMessage({
                              id: 'pages.pageStudio.editor.node.delete',
                              defaultMessage: '删除',
                            }),
                            danger: true,
                            onClick: ({ domEvent }) => {
                              domEvent.stopPropagation();
                              onChildDelete?.(c.id);
                            },
                          },
                        ],
                      }}
                    >
                      {/* The context-menu event is cut off here: rc-dropdown's contextMenu handler does not
                          stopPropagation, so nested Dropdowns open two stacked menus (the submenu hidden
                          under the later-rendered main menu). The child block div itself is the Dropdown's
                          child, whose onContextMenu gets overridden by rc-dropdown; an outer wrapper is required. */}
                      <div
                        onContextMenu={(e) => e.stopPropagation()}
                        onClick={(e) => e.stopPropagation()}
                      >
                        <div
                          onClick={(e) => {
                            e.stopPropagation();
                            onChildSelect?.(c.id);
                          }}
                          style={{
                            border:
                              selectedChildId === c.id
                                ? '1px solid var(--brand-2)'
                                : '1px dashed #d9d9d9',
                            borderRadius: 6,
                            padding: 6,
                            cursor: 'pointer',
                          }}
                        >
                          <cdef.Preview node={c} fn={undefined} />
                          <div style={{ textAlign: 'right' }}>
                            <Button
                              size="small"
                              type="text"
                              danger
                              style={{ height: 20, fontSize: 11 }}
                              onClick={(e) => {
                                e.stopPropagation();
                                onChildDelete?.(c.id);
                              }}
                            >
                              {intl.formatMessage({
                                id: 'pages.pageStudio.editor.node.delete',
                                defaultMessage: '删除',
                              })}
                            </Button>
                          </div>
                        </div>
                      </div>
                    </Dropdown>
                  </Col>
                );
              })}
            </Row>
          )}
          {depth === 0 && node.type !== 'modal' && node.type !== 'text' && node.type !== 'tabs' && (
            <Text type="secondary" style={{ fontSize: 10 }}>
              {intl.formatMessage({
                id: 'pages.pageStudio.editor.node.editHint',
                defaultMessage: '拖手柄排序 · 拖右缘调宽 · 点击配置',
              })}
            </Text>
          )}
        </Card>
        {/* Right-edge width handle (tabs compile into a full-row tab group with no grid semantics, so resizing is not offered) */}
        {node.type !== 'tabs' && (
          <div
            onPointerDown={onResizeDown}
            onClick={(e) => e.stopPropagation()}
            style={{
              position: 'absolute',
              top: 0,
              right: -5,
              width: 8,
              height: '100%',
              cursor: 'col-resize',
              zIndex: 2,
            }}
          />
        )}
      </div>
    </Dropdown>
  );
};
