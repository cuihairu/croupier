import type React from 'react';
import { Badge, Button, Space, Tag, Typography } from 'antd';
import type { FunctionDescriptor } from '@/services/api/functions';
import { useDroppable } from '@dnd-kit/core';
import { useIntl } from '@umijs/max';
import { localizedText } from '@/utils/localizedText';
import type { PageNode } from './model';

// CanvasNode split into ./CanvasNode (editing decorations/context menu/width handles); this re-export
// keeps `import Canvas, { CanvasNode, ModalPlaceholder } from './Canvas'` unchanged.
export { CanvasNode } from './CanvasNode';

const { Text } = Typography;

/** The canvas: root-level grid rendering + a modal parking area. The drag context is provided by the parent (T2.2/T2.3). */
export default function Canvas({
  tree,
  fnById,
  onDuplicate,
  onSpanChange,
  onEnterModal,
  onShowTemplates,
  children,
}: {
  tree: PageNode[];
  selectedId: string | null;
  fnById: Map<string, FunctionDescriptor>;
  onSelect: (id: string) => void;
  onDelete: (id: string) => void;
  onDuplicate: (id: string) => void;
  onSpanChange: (id: string, span: number) => void;
  /** Clicking the modal placeholder card enters internal editing (breadcrumb mode). */
  onEnterModal: (id: string) => void;
  canvasWidthRef: React.RefObject<HTMLDivElement | null>;
  /** The empty-canvas dropzone's "view composite template" link (provided by the page-level empty state, not shown at modal level). */
  onShowTemplates?: () => void;
  /** The root-level node rendered by SortableList (with drag-handle props injected). */
  children: React.ReactNode;
}) {
  void onEnterModal;
  void fnById;
  void onDuplicate;
  void onSpanChange;

  return <>{tree.length === 0 ? <RootDropZone onShowTemplates={onShowTemplates} /> : children}</>;
}

/** The modal placeholder card (inside the grid): droppable form drag-in + double-click/button to enter internal editing. */
export function ModalPlaceholder({
  modal,
  selected,
  fnById,
  onSelect,
  onEnterModal,
}: {
  modal: PageNode;
  selected: boolean;
  fnById: Map<string, FunctionDescriptor>;
  /** Click to select (passes mouse events through: Shift+click = multi-select toggle, plain click = single select). */
  onSelect: (e?: React.MouseEvent) => void;
  onEnterModal: () => void;
}) {
  const intl = useIntl();
  const { setNodeRef, isOver } = useDroppable({ id: `modal-drop:${modal.id}` });
  const kids = modal.children ?? [];
  return (
    <div
      ref={setNodeRef}
      onClick={(e) => {
        e.stopPropagation();
        onSelect(e);
      }}
      onDoubleClick={(e) => {
        e.stopPropagation();
        onEnterModal();
      }}
      style={{
        // The theme accent color goes through CSS variables; use longhand (jsdom cannot decompose shorthand containing var())
        borderWidth: 1,
        borderStyle: selected ? 'solid' : 'dashed',
        borderColor: selected ? 'var(--brand-2)' : '#b37feb',
        borderRadius: 8,
        padding: 12,
        cursor: 'pointer',
        background: isOver ? '#f6ffed' : '#faf5ff',
        minHeight: 100,
      }}
    >
      <Space orientation="vertical" size={4} style={{ width: '100%' }}>
        <Badge
          color="purple"
          text={
            <Space size={6}>
              <Text strong style={{ fontSize: 13 }}>
                {String(
                  modal.props.title ??
                    intl.formatMessage({
                      id: 'pages.pageStudio.editor.breadcrumb.modalFallback',
                      defaultMessage: '弹窗',
                    }),
                )}
              </Text>
              {typeof modal.props.sectionKey === 'string' && modal.props.sectionKey && (
                <Tag
                  style={{ marginRight: 0, fontSize: 11, fontFamily: 'monospace' }}
                  color="geekblue"
                >
                  ⌗{modal.props.sectionKey}
                </Tag>
              )}
            </Space>
          }
        />
        {kids.length === 0 ? (
          <Text type="secondary" style={{ fontSize: 11 }}>
            {intl.formatMessage({
              id: 'pages.pageStudio.editor.modal.emptyHint',
              defaultMessage: '空弹窗——拖入函数表单，或双击进入内部编辑',
            })}
          </Text>
        ) : (
          kids.map((c) => {
            const fn = c.props.functionId ? fnById.get(String(c.props.functionId)) : undefined;
            return (
              <div
                key={c.id}
                style={{
                  border: '1px solid #e6d5f5',
                  borderRadius: 4,
                  padding: '3px 8px',
                  background: '#fff',
                }}
              >
                <Space size={6}>
                  <Tag color="green" style={{ marginRight: 0, fontSize: 11 }}>
                    {c.type === 'fnForm'
                      ? intl.formatMessage({
                          id: 'pages.pageStudio.editor.component.fnForm.icon',
                          defaultMessage: '表单',
                        })
                      : c.type}
                  </Tag>
                  <Text code style={{ fontSize: 11 }}>
                    {String(c.props.functionId ?? '')}
                  </Text>
                  <Text type="secondary" style={{ fontSize: 11 }}>
                    {localizedText(fn?.summary, 'zh-CN')}
                  </Text>
                </Space>
              </div>
            );
          })
        )}
        <Button
          size="small"
          type="link"
          style={{ padding: 0 }}
          onClick={(e) => {
            e.stopPropagation();
            onEnterModal();
          }}
        >
          {intl.formatMessage({
            id: 'pages.pageStudio.editor.modal.enterEdit',
            defaultMessage: '进入弹窗编辑 →',
          })}
        </Button>
      </Space>
    </div>
  );
}

/** The empty-canvas root dropzone: droppable('canvas-root'). */
function RootDropZone({ onShowTemplates }: { onShowTemplates?: () => void }) {
  const intl = useIntl();
  const { setNodeRef, isOver } = useDroppable({ id: 'canvas-root' });
  return (
    <div
      ref={setNodeRef}
      style={{
        marginTop: 100,
        textAlign: 'center',
        padding: '40px 0',
        borderWidth: isOver ? 2 : 1,
        borderStyle: 'dashed',
        borderColor: isOver ? 'var(--brand-2)' : '#d9d9d9',
        borderRadius: 8,
        background: isOver ? '#f0f7ff' : 'transparent',
      }}
    >
      <div>
        {intl.formatMessage({
          id: 'pages.pageStudio.editor.canvas.emptyHint',
          defaultMessage: '从左侧点击或拖入组件，开始搭建页面',
        })}
      </div>
      {onShowTemplates && (
        <Button
          type="link"
          size="small"
          style={{ padding: 0, marginTop: 8 }}
          onClick={onShowTemplates}
        >
          {intl.formatMessage({
            id: 'pages.pageStudio.editor.canvas.showTemplates',
            defaultMessage: '查看组合模板',
          })}
        </Button>
      )}
    </div>
  );
}
