import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Alert,
  App,
  Button,
  Card,
  Col,
  Empty,
  Input,
  Modal,
  Popconfirm,
  Row,
  Segmented,
  Space,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import {
  AppstoreOutlined,
  DeleteOutlined,
  EditOutlined,
  EyeOutlined,
  PlusOutlined,
  ProfileOutlined,
  ReloadOutlined,
  SearchOutlined,
  ControlOutlined,
  ThunderboltOutlined,
  ExperimentOutlined,
} from '@ant-design/icons';
import { PageContainer } from '@ant-design/pro-components';
import ConstantImportModal from '../CompositeEditor/ConstantImportModal';
import ConstantEditModal from './ConstantEditModal';
import { FormattedMessage, history, request, useIntl } from '@umijs/max';
import { listDescriptors, type FunctionDescriptor } from '@/services/api/functions';
import {
  instantiateTemplate,
  type ComponentTemplateDTO,
} from '../CompositeEditor/ComponentLibrary';
import PreviewRuntime from '../CompositeEditor/PreviewRuntime';
import type { PageNode } from '../CompositeEditor/model';
import { demoConstantTemplatePayloads, findLegacyMergedTemplates } from './constantTemplateAudit';
import { localizedText } from '@/utils/localizedText';
import type { LocalizedText } from '@/types/dashboard';

const { Text, Title } = Typography;

/** Canonical category order: built-in single function → built-in query → built-in resource CRUD → user composite → constant;
 * categories not listed sort alphabetically at the end (free-form custom categories stay visible, never dropped). */
const CATEGORY_ORDER = ['函数组件', '查询组合', '资源管理', '组合组件', '常量'];

/** Component template DTO. */
interface TemplateDTO {
  key: string;
  /** A bare string is the legacy form (historical data from before normalize); localizedText handles it via built-in compatibility */
  name: LocalizedText | string;
  description?: LocalizedText | string;
  category?: string;
  icon?: string;
  stale?: boolean;
  requiredFunctions?: string[];
  tree: PageNode[];
  builtin: boolean;
  createdBy?: string;
  /** Template content digest (U11 update reminder). */
  digest?: string;
  /** Last content update time (U11). */
  updatedAt?: string;
}

function nameOf(t: TemplateDTO): string {
  return localizedText(t.name, 'zh-CN', t.key);
}

function descOf(t: TemplateDTO): string {
  return localizedText(t.description, 'zh-CN');
}

/** Tree node summary (for preview). */
function treeSummary(tree: unknown[]): string {
  if (!Array.isArray(tree)) return '';
  return tree
    .map((n) => {
      const node = n as { type?: string; props?: { functionId?: string; title?: string } };
      const type = node?.type ?? '?';
      const fn = node?.props?.functionId ?? node?.props?.title ?? '';
      return fn ? `${type}(${fn})` : type;
    })
    .join(' → ');
}

/** Required template functions not bound to a runtime (T7/D2): the template can be dragged into a design, but must be bound before execution. */
function unboundRequiredFns(tpl: TemplateDTO, fnById: Map<string, FunctionDescriptor>): string[] {
  return (tpl.requiredFunctions ?? []).filter(
    (fid) => fnById.get(fid)?.executionState === 'unbound',
  );
}

/** Component template management page. */
export default function ComponentTemplatesPage() {
  const { message } = App.useApp();
  const intl = useIntl();
  // Under the test mock, useIntl returns a new reference on every render; putting it directly into useCallback dependencies
  // makes the request effect fire repeatedly; message text inside callbacks goes through intlRef (written back synchronously during render).
  const intlRef = useRef(intl);
  intlRef.current = intl;
  const [templates, setTemplates] = useState<TemplateDTO[]>([]);
  const [loading, setLoading] = useState(false);
  const [search, setSearch] = useState('');
  const [previewKey, setPreviewKey] = useState<string | null>(null);
  const [previewTab, setPreviewTab] = useState<'ui' | 'json'>('ui');
  const [regenerating, setRegenerating] = useState(false);
  const [importOpen, setImportOpen] = useState(false);
  // Single-constant editing (#6): target=null means create, a given template means edit
  const [constEditOpen, setConstEditOpen] = useState(false);
  const [constEditTarget, setConstEditTarget] = useState<TemplateDTO | null>(null);
  // Function contracts (fnForm/fnTable rendering needs the schema; a failed fetch degrades to an empty set —
  // the component structure can still be previewed, only the form lacks field hints).
  const [fnById, setFnById] = useState<Map<string, FunctionDescriptor>>(new Map());
  useEffect(() => {
    listDescriptors()
      .then((fns) => setFnById(new Map(fns.map((f) => [f.id, f]))))
      .catch(() => undefined);
  }, []);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const resp = (await request('/api/v1/component-templates', {
        skipErrorHandler: true,
      })) as { items?: TemplateDTO[] } | TemplateDTO[];
      setTemplates(Array.isArray(resp) ? resp : (resp?.items ?? []));
    } catch {
      message.error(
        intlRef.current.formatMessage({
          id: 'pages.pageStudio.templates.load.failed',
          defaultMessage: '加载组件模板失败',
        }),
      );
    } finally {
      setLoading(false);
    }
  }, [message]);

  useEffect(() => {
    void load();
  }, [load]);

  const handleRegenerate = useCallback(async () => {
    setRegenerating(true);
    try {
      const resp = (await request('/api/v1/component-templates/regenerate', {
        method: 'POST',
        skipErrorHandler: true,
      })) as { regenerated?: number };
      message.success(
        intlRef.current.formatMessage(
          {
            id: 'pages.pageStudio.templates.regenerate.success',
            defaultMessage: '已从 {count} 个契约重新生成内置组件',
          },
          { count: resp?.regenerated ?? 0 },
        ),
      );
      await load();
    } catch {
      message.error(
        intlRef.current.formatMessage({
          id: 'pages.pageStudio.templates.regenerate.failed',
          defaultMessage: '重新生成失败',
        }),
      );
    } finally {
      setRegenerating(false);
    }
  }, [load, message]);

  const handleDelete = useCallback(
    async (key: string) => {
      try {
        await request(`/api/v1/component-templates/${encodeURIComponent(key)}`, {
          method: 'DELETE',
          skipErrorHandler: true,
        });
        message.success(
          intlRef.current.formatMessage(
            { id: 'pages.pageStudio.templates.delete.success', defaultMessage: '已删除 {key}' },
            { key },
          ),
        );
        await load();
      } catch {
        message.error(
          intlRef.current.formatMessage({
            id: 'pages.pageStudio.templates.delete.failed',
            defaultMessage: '删除失败（内置组件不可删除）',
          }),
        );
      }
    },
    [load, message],
  );

  // Detection of legacy merged constant templates (one staticForm stuffed with several constants) — the canonical
  // rule is "one constant per standalone template"; legacy data must be cleaned up and then re-imported.
  const legacyMerged = useMemo(() => findLegacyMergedTemplates(templates), [templates]);
  const [cleaningLegacy, setCleaningLegacy] = useState(false);
  const handleCleanLegacy = useCallback(async () => {
    setCleaningLegacy(true);
    let removed = 0;
    try {
      for (const tpl of legacyMerged) {
        try {
          await request(`/api/v1/component-templates/${encodeURIComponent(tpl.key)}`, {
            method: 'DELETE',
            skipErrorHandler: true,
          });
          removed += 1;
        } catch {
          // A single failure does not block cleaning up the rest (e.g. built-in templates cannot be deleted)
        }
      }
      message.success(
        intlRef.current.formatMessage(
          {
            id: 'pages.pageStudio.templates.cleanLegacy.success',
            defaultMessage: '已清理 {count} 个旧版合并模板——请重新「导入常量」生成独立组件',
          },
          { count: removed },
        ),
      );
      await load();
    } finally {
      setCleaningLegacy(false);
    }
  }, [legacyMerged, load, message]);

  // Sample constant templates (demo fake data): fixed consts--demo-* keys; existing ones are skipped automatically (idempotent).
  const [seedingDemo, setSeedingDemo] = useState(false);
  const handleSeedDemo = useCallback(async () => {
    setSeedingDemo(true);
    try {
      const existing = new Set(templates.map((t) => t.key));
      const payloads = demoConstantTemplatePayloads().filter((p) => !existing.has(p.key));
      if (payloads.length === 0) {
        message.info(
          intlRef.current.formatMessage({
            id: 'pages.pageStudio.templates.seedDemo.alreadyExists',
            defaultMessage: '示例常量模板已存在',
          }),
        );
        return;
      }
      for (const payload of payloads) {
        await request('/api/v1/component-templates', {
          method: 'POST',
          data: payload,
          skipErrorHandler: true,
        });
      }
      message.success(
        intlRef.current.formatMessage(
          {
            id: 'pages.pageStudio.templates.seedDemo.success',
            defaultMessage: '已生成 {count} 个示例常量组件——组合页编辑器中可拖入使用',
          },
          { count: payloads.length },
        ),
      );
      await load();
    } catch {
      message.error(
        intlRef.current.formatMessage({
          id: 'pages.pageStudio.templates.seedDemo.failed',
          defaultMessage: '生成示例常量模板失败',
        }),
      );
    } finally {
      setSeedingDemo(false);
    }
  }, [templates, load, message]);

  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return templates;
    return templates.filter(
      (t) =>
        nameOf(t).toLowerCase().includes(q) ||
        t.key.toLowerCase().includes(q) ||
        (t.category ?? '').toLowerCase().includes(q),
    );
  }, [templates, search]);

  const grouped = useMemo(() => {
    const byCat = new Map<string, TemplateDTO[]>();
    for (const t of filtered) {
      // Grouping fallback: a template's own category is shown as-is from the data; when missing, a default group name is filled in by built-in/custom
      const cat =
        t.category ||
        (t.builtin
          ? intlRef.current.formatMessage({
              id: 'pages.pageStudio.templates.category.builtin',
              defaultMessage: '内置',
            })
          : intlRef.current.formatMessage({
              id: 'pages.pageStudio.templates.category.custom',
              defaultMessage: '自定义',
            }));
      if (!byCat.has(cat)) byCat.set(cat, []);
      byCat.get(cat)!.push(t);
    }
    return Array.from(byCat.entries()).sort(([a], [b]) => {
      const ia = CATEGORY_ORDER.indexOf(a);
      const ib = CATEGORY_ORDER.indexOf(b);
      if (ia !== -1 || ib !== -1) {
        if (ia === -1) return 1;
        if (ib === -1) return -1;
        return ia - ib;
      }
      return a.localeCompare(b);
    });
  }, [filtered]);

  const previewTpl = templates.find((t) => t.key === previewKey);
  // Instantiate once (reassigning ids / remapping references); rebuilt only when previewKey changes —
  // PreviewRuntime's autoRun semantics depend on mount timing.
  const previewTree = useMemo(
    () => (previewTpl ? instantiateTemplate(previewTpl as unknown as ComponentTemplateDTO) : []),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [previewKey],
  );

  return (
    <PageContainer
      header={{
        title: intl.formatMessage({
          id: 'pages.pageStudio.templates.title',
          defaultMessage: '组件模板',
        }),
        extra: [
          <Button
            key="create-component"
            type="primary"
            icon={<AppstoreOutlined />}
            onClick={() => history.push('/functions/pages/composite-editor?createComponent=1')}
          >
            <FormattedMessage
              id="pages.pageStudio.templates.action.createComponent"
              defaultMessage="新建组合组件"
            />
          </Button>,
          <Button
            key="create-composite"
            icon={<ProfileOutlined />}
            onClick={() => history.push('/functions/pages/composite-editor')}
          >
            <FormattedMessage
              id="pages.pageStudio.templates.action.createComposite"
              defaultMessage="创建组合页"
            />
          </Button>,
          <Button
            key="add-const"
            icon={<PlusOutlined />}
            onClick={() => {
              setConstEditTarget(null);
              setConstEditOpen(true);
            }}
          >
            <FormattedMessage
              id="pages.pageStudio.templates.action.addConstant"
              defaultMessage="新增常量"
            />
          </Button>,
          <Button
            key="import-consts"
            icon={<ControlOutlined />}
            onClick={() => setImportOpen(true)}
          >
            <FormattedMessage
              id="pages.pageStudio.templates.action.importConstants"
              defaultMessage="导入常量"
            />
          </Button>,
          <Button
            key="seed-demo-consts"
            icon={<ExperimentOutlined />}
            loading={seedingDemo}
            onClick={() => void handleSeedDemo()}
          >
            <FormattedMessage
              id="pages.pageStudio.templates.action.seedDemo"
              defaultMessage="生成示例常量"
            />
          </Button>,
          <Button
            key="regen"
            icon={<ThunderboltOutlined />}
            loading={regenerating}
            onClick={() => void handleRegenerate()}
          >
            <FormattedMessage
              id="pages.pageStudio.templates.action.regenerate"
              defaultMessage="手动重建（兜底）"
            />
          </Button>,
          <Button key="reload" icon={<ReloadOutlined />} onClick={() => void load()} />,
          <a key="editor" href="/functions/pages/composite-editor" target="_blank" rel="noreferrer">
            <Button icon={<AppstoreOutlined />}>
              <FormattedMessage
                id="pages.pageStudio.templates.action.openEditor"
                defaultMessage="在编辑器中使用"
              />
            </Button>
          </a>,
        ],
      }}
    >
      <Input
        allowClear
        prefix={<SearchOutlined style={{ color: '#999' }} />}
        placeholder={intl.formatMessage({
          id: 'pages.pageStudio.templates.search.placeholder',
          defaultMessage: '搜索组件名 / key / 分类',
        })}
        value={search}
        onChange={(e) => setSearch(e.target.value)}
        style={{ width: 320, marginBottom: 16 }}
      />

      {legacyMerged.length > 0 && (
        <Alert
          type="warning"
          showIcon
          style={{ marginBottom: 16 }}
          title={intl.formatMessage(
            {
              id: 'pages.pageStudio.templates.legacy.alertMessage',
              defaultMessage: '检测到 {count} 个旧版合并常量模板（一个模板包含多个常量）',
            },
            { count: legacyMerged.length },
          )}
          description={
            <Space orientation="vertical" size={4}>
              <Text type="secondary" style={{ fontSize: 12 }}>
                {intl.formatMessage(
                  {
                    id: 'pages.pageStudio.templates.legacy.alertDescription',
                    defaultMessage:
                      '现行规范是「一种常量一个独立组件」。旧模板：{keys}——清理后请重新「导入常量」。',
                  },
                  { keys: legacyMerged.map((t) => t.key).join('、') },
                )}
              </Text>
              <Button
                size="small"
                danger
                loading={cleaningLegacy}
                onClick={() => void handleCleanLegacy()}
              >
                <FormattedMessage
                  id="pages.pageStudio.templates.legacy.cleanButton"
                  defaultMessage="一键清理旧模板"
                />
              </Button>
            </Space>
          }
        />
      )}

      {loading ? (
        <Empty
          description={intl.formatMessage({
            id: 'pages.pageStudio.templates.empty.loading',
            defaultMessage: '加载中…',
          })}
          image={Empty.PRESENTED_IMAGE_SIMPLE}
        />
      ) : filtered.length === 0 ? (
        <Empty
          description={intl.formatMessage({
            id: 'pages.pageStudio.templates.empty.none',
            defaultMessage:
              '暂无组件模板——点击「生成示例常量」体验、导入常量，或注册函数契约后自动生成',
          })}
          image={Empty.PRESENTED_IMAGE_SIMPLE}
        />
      ) : (
        grouped.map(([category, items]) => (
          <div key={category} style={{ marginBottom: 24 }}>
            <Title level={5} style={{ marginBottom: 12 }}>
              {category}
              {intl.formatMessage(
                { id: 'pages.pageStudio.templates.groupCount', defaultMessage: '（{count}）' },
                { count: items.length },
              )}
            </Title>
            <Row gutter={[12, 12]}>
              {items.map((tpl) => {
                // T7: when a dependency hits an unbound contract → the card is labeled "unbound" (not grayed out).
                const unboundFns = unboundRequiredFns(tpl, fnById);
                return (
                  <Col key={tpl.key} xs={24} sm={12} md={8} lg={6}>
                    <Card
                      size="small"
                      hoverable
                      actions={[
                        <Button
                          key="preview"
                          size="small"
                          type="text"
                          icon={<EyeOutlined />}
                          onClick={() => setPreviewKey(tpl.key)}
                        >
                          <FormattedMessage
                            id="pages.pageStudio.templates.action.preview"
                            defaultMessage="预览"
                          />
                        </Button>,
                        ...(!tpl.builtin && tpl.category === '常量'
                          ? [
                              <Button
                                key="edit"
                                size="small"
                                type="text"
                                icon={<EditOutlined />}
                                onClick={() => {
                                  setConstEditTarget(tpl);
                                  setConstEditOpen(true);
                                }}
                              >
                                <FormattedMessage
                                  id="pages.pageStudio.templates.action.editConstant"
                                  defaultMessage="编辑"
                                />
                              </Button>,
                            ]
                          : []),
                        ...(!tpl.builtin
                          ? [
                              <Popconfirm
                                key="del"
                                title={intl.formatMessage({
                                  id: 'pages.pageStudio.templates.delete.confirm',
                                  defaultMessage: '确认删除？',
                                })}
                                onConfirm={() => void handleDelete(tpl.key)}
                              >
                                <Button size="small" type="text" danger icon={<DeleteOutlined />}>
                                  <FormattedMessage
                                    id="pages.pageStudio.templates.action.delete"
                                    defaultMessage="删除"
                                  />
                                </Button>
                              </Popconfirm>,
                            ]
                          : []),
                      ]}
                    >
                      <Card.Meta
                        avatar={
                          <AppstoreOutlined style={{ fontSize: 24, color: 'var(--brand-2)' }} />
                        }
                        title={
                          <Space size={6}>
                            <Text strong>{nameOf(tpl)}</Text>
                            {tpl.builtin && (
                              <Tag style={{ fontSize: 10 }}>
                                <FormattedMessage
                                  id="pages.pageStudio.templates.tag.builtin"
                                  defaultMessage="内置"
                                />
                              </Tag>
                            )}
                            {tpl.stale && (
                              <Tag color="orange" style={{ fontSize: 10 }}>
                                <FormattedMessage
                                  id="pages.pageStudio.templates.tag.stale"
                                  defaultMessage="已过期"
                                />
                              </Tag>
                            )}
                            {unboundFns.length > 0 && (
                              <Tooltip
                                title={intl.formatMessage(
                                  {
                                    id: 'pages.pageStudio.templates.tag.unbound.tooltip',
                                    defaultMessage:
                                      '依赖函数未绑定运行时：{fns}（模板可拖入设计，执行前需绑定）',
                                  },
                                  { fns: unboundFns.join(', ') },
                                )}
                              >
                                <Tag color="gold" style={{ fontSize: 10 }}>
                                  <FormattedMessage
                                    id="pages.pageStudio.templates.tag.unbound"
                                    defaultMessage="未绑定"
                                  />
                                </Tag>
                              </Tooltip>
                            )}
                          </Space>
                        }
                        description={
                          <div>
                            <Text type="secondary" style={{ fontSize: 12 }}>
                              {descOf(tpl) || tpl.key}
                            </Text>
                            {tpl.requiredFunctions?.length ? (
                              <div>
                                <Text type="secondary" style={{ fontSize: 11 }}>
                                  <FormattedMessage
                                    id="pages.pageStudio.templates.requiredFunctions"
                                    defaultMessage="依赖：{fns}"
                                    values={{ fns: tpl.requiredFunctions.join(', ') }}
                                  />
                                </Text>
                              </div>
                            ) : null}
                          </div>
                        }
                      />
                    </Card>
                  </Col>
                );
              })}
            </Row>
          </div>
        ))
      )}

      <Modal
        title={previewTpl ? nameOf(previewTpl) : ''}
        open={!!previewKey}
        onCancel={() => setPreviewKey(null)}
        footer={null}
        width={880}
      >
        {previewTpl && (
          <div>
            <Space style={{ marginBottom: 12, width: '100%', justifyContent: 'space-between' }}>
              <Segmented
                value={previewTab}
                onChange={(v) => setPreviewTab(v as 'ui' | 'json')}
                options={[
                  {
                    label: intl.formatMessage({
                      id: 'pages.pageStudio.templates.previewTab.ui',
                      defaultMessage: '界面预览',
                    }),
                    value: 'ui',
                  },
                  { label: 'JSON', value: 'json' },
                ]}
              />
              <Text type="secondary" style={{ fontSize: 12 }}>
                <FormattedMessage
                  id="pages.pageStudio.templates.previewStructure"
                  defaultMessage="结构：{structure}"
                  values={{ structure: treeSummary(previewTpl.tree) }}
                />
              </Text>
            </Space>
            {previewTab === 'ui' ? (
              <div
                style={{
                  border: '1px solid #f0f0f0',
                  borderRadius: 6,
                  padding: 16,
                  maxHeight: 480,
                  overflow: 'auto',
                  background: '#fff',
                }}
              >
                <PreviewRuntime tree={previewTree} fnById={fnById} />
              </div>
            ) : (
              <pre
                style={{
                  background: '#fafafa',
                  padding: 12,
                  borderRadius: 6,
                  fontSize: 12,
                  maxHeight: 400,
                  overflow: 'auto',
                }}
              >
                {JSON.stringify(previewTpl.tree, null, 2)}
              </pre>
            )}
          </div>
        )}
      </Modal>
      <ConstantImportModal
        open={importOpen}
        onCancel={() => setImportOpen(false)}
        onSaved={() => {
          setImportOpen(false);
          message.success(
            intlRef.current.formatMessage({
              id: 'pages.pageStudio.templates.importSaved',
              defaultMessage: '常量模板已保存——组合页编辑器组件库中可拖入使用',
            }),
          );
          void load();
        }}
      />
      <ConstantEditModal
        open={constEditOpen}
        template={constEditTarget}
        onCancel={() => setConstEditOpen(false)}
        onSaved={(summary) => {
          setConstEditOpen(false);
          message.success(summary);
          void load();
        }}
      />
    </PageContainer>
  );
}
