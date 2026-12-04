import React, { useEffect, useState } from 'react';
import { Alert, Button, Modal, Space, Typography } from 'antd';
import { FormattedMessage, request, useIntl } from '@umijs/max';
import ConstantFieldsEditor from '../CompositeEditor/ConstantFieldsEditor';
import {
  fieldsToSchemaJson,
  schemaToFields,
  staticFormNodeFromFields,
  type ConstantField,
} from '../CompositeEditor/constants';
import type { PageNode } from '../CompositeEditor/model';
import { localizedText } from '@/utils/localizedText';
import type { LocalizedText } from '@/types/dashboard';

const { Text } = Typography;

/** The edit target: the minimal structural face of a constant template (decoupled from the page's TemplateDTO to avoid a circular import). */
export interface ConstantTemplateTarget {
  key: string;
  name: LocalizedText | string;
  builtin: boolean;
  tree: PageNode[];
}

/** Reads the staticSchema of the staticForm node in the template tree (an empty string when absent -> the editor's empty state). */
function constantSchemaOf(tpl: ConstantTemplateTarget): string {
  for (const node of tpl.tree ?? []) {
    if (!node || typeof node !== 'object') continue;
    if ((node as { type?: unknown }).type !== 'staticForm') continue;
    const props: unknown = (node as { props?: unknown }).props;
    if (!props || typeof props !== 'object') continue;
    const schema = (props as { staticSchema?: unknown }).staticSchema;
    if (typeof schema === 'string') return schema;
  }
  return '';
}

/**
 * The single-constant edit modal (OPEN-ISSUES #6): constants are added/modified individually during feature
 * development and need not go through batch import. Reuses ConstantFieldsEditor (display name / variable
 * name / per-line option add/remove).
 * - template=null -> create: the same semantics as the import channel; each constant field is POSTed
 *   independently as one `consts--*` component (one constant, one component spec).
 * - template given -> edit: read the in-tree staticSchema to backfill; saving goes through the existing
 *   `PUT /component-templates/:key` (the backend recomputes the digest for the U11 reminder).
 * The batch import channel (ConstantImportModal) is kept as-is.
 */
export default function ConstantEditModal({
  open,
  template,
  onCancel,
  onSaved,
}: {
  open: boolean;
  /** null = create a single constant; otherwise edit that constant template. */
  template: ConstantTemplateTarget | null;
  onCancel: () => void;
  /** The save-success callback (edit passes the constant name; create passes created-count copy). */
  onSaved: (summary: string) => void;
}) {
  const [fields, setFields] = useState<ConstantField[]>([]);
  const [error, setError] = useState('');
  const [saving, setSaving] = useState(false);
  const intl = useIntl();

  // Initialize from the target on open: edit backfills the staticSchema; create starts with one blank constant, edit-as-you-go
  useEffect(() => {
    if (!open) return;
    setError('');
    if (template) {
      setFields(schemaToFields(constantSchemaOf(template)));
    } else {
      setFields([{ key: '新常量', title: '新常量', options: [{ value: '选项1' }] }]);
    }
  }, [open, template]);

  const reset = () => {
    setFields([]);
    setError('');
  };

  const payloadTree = (fs: ConstantField[], displayName: string) => [
    staticFormNodeFromFields(fs, displayName, 12),
  ];

  const payloadBase = (displayName: string, count: number) => ({
    name: { 'zh-CN': displayName, 'en-US': displayName },
    description:
      count === 1
        ? {
            'zh-CN': `常量下拉（${fields[0].options.length} 个选项）`,
            'en-US': `Constant dropdown (${fields[0].options.length} options)`,
          }
        : {
            'zh-CN': `常量组件（${count} 个常量）`,
            'en-US': `Constant component (${count} constants)`,
          },
    category: '常量',
    icon: 'ControlOutlined',
    requiredFunctions: [] as string[],
  });

  const save = async () => {
    if (fields.length === 0) {
      setError(
        intl.formatMessage({
          id: 'pages.pageStudio.templates.constantEdit.emptyFields',
          defaultMessage: '请至少保留一个常量（空模板无法渲染下拉）',
        }),
      );
      return;
    }
    setSaving(true);
    try {
      if (template) {
        // Edit: save the whole template (in the single-constant case just this one constant changes; legacy merged templates write the whole group back,
        // and the "one constant per component" cleanup is guided by the list page's legacy warnings)
        const single = fields.length === 1;
        const displayName = single
          ? fields[0].title || fields[0].key
          : localizedText(template.name, 'zh-CN', template.key);
        await request(`/api/v1/component-templates/${encodeURIComponent(template.key)}`, {
          method: 'PUT',
          data: {
            key: template.key,
            ...payloadBase(displayName, fields.length),
            tree: payloadTree(fields, displayName),
          },
          skipErrorHandler: true,
        });
        onSaved(displayName);
      } else {
        // Create: the same semantics as import -- one independent component per constant, POSTed field by field
        const batch = Date.now().toString(36);
        let created = 0;
        for (const [i, f] of fields.entries()) {
          const displayName = f.title || f.key;
          await request('/api/v1/component-templates', {
            method: 'POST',
            data: {
              key: `consts--${batch}-${i}`,
              ...payloadBase(displayName, 1),
              tree: payloadTree([f], displayName),
            },
            skipErrorHandler: true,
          });
          created += 1;
        }
        onSaved(
          intl.formatMessage(
            {
              id: 'pages.pageStudio.templates.constantEdit.created',
              defaultMessage: '已创建 {count} 个常量组件',
            },
            { count: created },
          ),
        );
      }
      reset();
    } catch (e) {
      setError(
        e instanceof Error
          ? e.message
          : intl.formatMessage({
              id: 'pages.pageStudio.templates.constantEdit.saveFailed',
              defaultMessage: '保存失败',
            }),
      );
    } finally {
      setSaving(false);
    }
  };

  return (
    <Modal
      title={
        template ? (
          <FormattedMessage
            id="pages.pageStudio.templates.constantEdit.titleEdit"
            defaultMessage="编辑常量"
          />
        ) : (
          <FormattedMessage
            id="pages.pageStudio.templates.constantEdit.titleCreate"
            defaultMessage="新增常量"
          />
        )
      }
      width={640}
      open={open}
      onCancel={() => {
        reset();
        onCancel();
      }}
      footer={
        <Space>
          <Button
            onClick={() => {
              reset();
              onCancel();
            }}
          >
            <FormattedMessage id="app.cancel" defaultMessage="取 消" />
          </Button>
          <Button type="primary" loading={saving} onClick={() => void save()}>
            <FormattedMessage
              id="pages.pageStudio.templates.constantEdit.save"
              defaultMessage="保 存"
            />
          </Button>
        </Space>
      }
    >
      <Space orientation="vertical" size={10} style={{ width: '100%' }}>
        <Text type="secondary" style={{ fontSize: 12 }}>
          <FormattedMessage
            id="pages.pageStudio.templates.constantEdit.conventionHint"
            defaultMessage="一种常量一个独立组件：改显示名/变量名/选项后保存即可；批量改多条请走「导入常量」。"
          />
        </Text>
        {error && <Alert type="error" showIcon title={error} />}
        <ConstantFieldsEditor
          value={fieldsToSchemaJson(fields)}
          onChange={(v) => setFields(schemaToFields(v))}
        />
      </Space>
    </Modal>
  );
}
