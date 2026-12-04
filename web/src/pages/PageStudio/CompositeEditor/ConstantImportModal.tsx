import React, { useState } from 'react';
import { Alert, Button, Modal, Radio, Space, Typography, Upload } from 'antd';
import { UploadOutlined } from '@ant-design/icons';
import { FormattedMessage, request, useIntl } from '@umijs/max';
import * as XLSX from 'xlsx';
import {
  fieldsToSchemaJson,
  jsonToFields,
  rowsToFields,
  schemaToFields,
  staticFormNodeFromFields,
  type ConstantField,
  type ImportMode,
} from './constants';
import ConstantFieldsEditor from './ConstantFieldsEditor';

const { Text } = Typography;

/**
 * The import-constants wizard (the component-library entry): upload Excel/JSON -> preview/fine-tune -> save as a
 * constant template (a staticForm subtree). After saving, the template appears in the component library and is ready to
 * drag-select in the composite page; when the constant config changes, delete the old template and re-import (or move to
 * online updates later).
 */
export default function ConstantImportModal({
  open,
  onCancel,
  onSaved,
}: {
  open: boolean;
  onCancel: () => void;
  /** The save-success callback (carries the template name, for the toast/list refresh). */
  onSaved: (name: string) => void;
}) {
  const [fields, setFields] = useState<ConstantField[]>([]);
  const [importMode, setImportMode] = useState<ImportMode>('long');
  const [error, setError] = useState('');
  const [saving, setSaving] = useState(false);
  const intl = useIntl();

  const reset = () => {
    setFields([]);
    setError('');
  };

  const beforeUpload = (file: File) => {
    const reader = new FileReader();
    if (/\.(xlsx|xls|csv)$/i.test(file.name)) {
      reader.onload = () => {
        try {
          const wb = XLSX.read(reader.result, { type: 'array' });
          const sheet = wb.Sheets[wb.SheetNames[0]];
          const rows = XLSX.utils.sheet_to_json<unknown[]>(sheet, { header: 1, defval: '' });
          setFields(rowsToFields(rows, importMode));
          setError('');
        } catch (e) {
          setError(
            e instanceof Error
              ? e.message
              : intl.formatMessage({
                  id: 'pages.pageStudio.editor.constantImport.excelParseFailed',
                  defaultMessage: 'Excel 解析失败',
                }),
          );
        }
      };
      reader.readAsArrayBuffer(file);
    } else {
      reader.onload = () => {
        try {
          const parsed: unknown = JSON.parse(String(reader.result));
          const imported = jsonToFields(parsed);
          if (imported.length === 0) {
            setError(
              intl.formatMessage(
                {
                  id: 'pages.pageStudio.editor.constantImport.jsonFormatHint',
                  // Literal JSON examples go in via an ICU value (embedding braces directly in defaultMessage breaks ICU parsing)
                  defaultMessage: 'JSON 需为 {example}',
                },
                {
                  example: '{"常量名":[选项…]} 或 [{"name":"…","options":[…]}]',
                },
              ),
            );
            return;
          }
          setFields(imported);
          setError('');
        } catch (e) {
          setError(
            e instanceof Error
              ? e.message
              : intl.formatMessage({
                  id: 'pages.pageStudio.editor.constantImport.jsonParseFailed',
                  defaultMessage: 'JSON 解析失败',
                }),
          );
        }
      };
      reader.readAsText(file);
    }
    return Upload.LIST_IGNORE;
  };

  const save = async () => {
    if (fields.length === 0) {
      setError(
        intl.formatMessage({
          id: 'pages.pageStudio.editor.constantImport.emptyFields',
          defaultMessage: '请先导入常量（Excel/JSON）或添加字段',
        }),
      );
      return;
    }
    setSaving(true);
    try {
      // One component per constant: each constant is saved as a standalone single-dropdown staticForm template,
      // shown in the component library by constant name; the composite page drag-selects as many as it needs, wherever it wants
      const batch = Date.now().toString(36);
      let created = 0;
      for (const [i, f] of fields.entries()) {
        await request('/api/v1/component-templates', {
          method: 'POST',
          data: {
            key: `consts--${batch}-${i}`,
            name: { 'zh-CN': f.title || f.key, 'en-US': f.title || f.key },
            description: {
              'zh-CN': `常量下拉（${f.options.length} 个选项）`,
              'en-US': `Constant dropdown (${f.options.length} options)`,
            },
            category: '常量',
            icon: 'ControlOutlined',
            requiredFunctions: [],
            tree: [staticFormNodeFromFields([f], f.title || f.key, 12)],
          },
          skipErrorHandler: true,
        });
        created += 1;
      }
      onSaved(
        intl.formatMessage(
          {
            id: 'pages.pageStudio.editor.constantImport.savedCount',
            defaultMessage: `${created} 个常量组件`,
          },
          { count: created },
        ),
      );
      reset();
    } catch (e) {
      setError(
        e instanceof Error
          ? e.message
          : intl.formatMessage({
              id: 'pages.pageStudio.editor.constantImport.saveFailed',
              defaultMessage: '保存失败',
            }),
      );
    } finally {
      setSaving(false);
    }
  };

  return (
    <Modal
      title={intl.formatMessage({
        id: 'pages.pageStudio.editor.constantImport.title',
        defaultMessage: '导入常量',
      })}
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
            <FormattedMessage
              id="pages.pageStudio.editor.constantImport.cancel"
              defaultMessage="取消"
            />
          </Button>
          <Button type="primary" loading={saving} onClick={() => void save()}>
            {intl.formatMessage(
              {
                id: 'pages.pageStudio.editor.constantImport.saveAll',
                defaultMessage: `全部保存（${fields.length} 个组件）`,
              },
              { count: fields.length },
            )}
          </Button>
        </Space>
      }
    >
      <Space orientation="vertical" size={10} style={{ width: '100%' }}>
        <Space size={8} wrap>
          <Radio.Group
            size="small"
            value={importMode}
            onChange={(e) => setImportMode(e.target.value as ImportMode)}
          >
            <Radio.Button value="long">
              <FormattedMessage
                id="pages.pageStudio.editor.constantImport.modeLong"
                defaultMessage="长表：名称|值|标签"
              />
            </Radio.Button>
            <Radio.Button value="wide">
              <FormattedMessage
                id="pages.pageStudio.editor.constantImport.modeWide"
                defaultMessage="宽表：名称|选项…"
              />
            </Radio.Button>
          </Radio.Group>
          <Upload accept=".xlsx,.xls,.csv,.json" showUploadList={false} beforeUpload={beforeUpload}>
            <Button icon={<UploadOutlined />}>
              <FormattedMessage
                id="pages.pageStudio.editor.constantImport.uploadButton"
                defaultMessage="上传 Excel / JSON"
              />
            </Button>
          </Upload>
        </Space>
        <Text type="secondary" style={{ fontSize: 12 }}>
          {intl.formatMessage(
            {
              id: 'pages.pageStudio.editor.constantImport.formatHint',
              // Literal JSON examples go in via an ICU value (embedding braces directly in defaultMessage breaks ICU parsing)
              defaultMessage:
                'Excel 长表：名称|值|标签（同名称多行聚合）；宽表：名称|选项…；JSON：{example}',
            },
            { example: '{"常量名":[选项…]}' },
          )}
        </Text>

        {error && <Alert type="error" showIcon title={error} />}

        {fields.length > 0 && (
          <>
            <Text strong style={{ fontSize: 12 }}>
              {intl.formatMessage(
                {
                  id: 'pages.pageStudio.editor.constantImport.previewTitle',
                  defaultMessage: `常量预览（${fields.length} 个，每个常量将保存为一个独立下拉组件）`,
                },
                { count: fields.length },
              )}
            </Text>
            <ConstantFieldsEditor
              value={fieldsToSchemaJson(fields)}
              onChange={(v) => setFields(schemaToFields(v))}
            />
          </>
        )}
      </Space>
    </Modal>
  );
}
