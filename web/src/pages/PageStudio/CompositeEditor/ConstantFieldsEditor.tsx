import React, { useMemo, useState } from 'react';
import { Button, Input, Space, Typography } from 'antd';
import { DeleteOutlined, PlusOutlined } from '@ant-design/icons';
import { FormattedMessage, useIntl } from '@umijs/max';
import { fieldsToSchemaJson, schemaToFields, type ConstantField } from './constants';

const { Text } = Typography;
const { TextArea } = Input;

/**
 * The constant-fields editor (used by the instance property panel): display name / variable name / options editing.
 * The import entry lives in the component library (ConstantImportModal) -- instances do not re-import.
 */
export default function ConstantFieldsEditor({
  value,
  onChange,
}: {
  /** The JSON Schema string (staticSchema). */
  value?: string;
  onChange: (v: string) => void;
}) {
  const fields: ConstantField[] = useMemo(() => schemaToFields(value), [value]);
  const intl = useIntl();
  const [advanced, setAdvanced] = useState(false);
  // Variable-name edit drafts (keyed by the committed key): input does not commit per keystroke; on blur it validates (non-empty/dedup)
  // then commits -- per-keystroke trim + commit would collapse duplicate/empty keys into rebounding during schema round-trips.
  const [keyDrafts, setKeyDrafts] = useState<Record<string, string>>({});

  const commit = (next: ConstantField[]) => onChange(fieldsToSchemaJson(next));

  const updateField = (index: number, patch: Partial<ConstantField>) => {
    commit(fields.map((f, i) => (i === index ? { ...f, ...patch } : f)));
  };

  const removeField = (index: number) => {
    commit(fields.filter((_, i) => i !== index));
  };

  const addField = () => {
    const base = '新常量';
    let key = base;
    let i = 1;
    const keys = new Set(fields.map((f) => f.key));
    while (keys.has(key)) key = `${base}${++i}`;
    commit([...fields, { key, title: key, options: [{ value: '选项1' }] }]);
  };

  /** Variable-name blur commit: lands in the schema only if trim leaves it non-empty and unique across rows; otherwise it reverts. */
  const commitRename = (index: number) => {
    const f = fields[index];
    const draft = keyDrafts[f.key];
    if (draft === undefined) return;
    const next = draft.trim();
    const dup = fields.some((o, oi) => oi !== index && o.key === next);
    if (next && next !== f.key && !dup) updateField(index, { key: next });
    setKeyDrafts((prev) => {
      const nextDrafts = { ...prev };
      delete nextDrafts[f.key];
      return nextDrafts;
    });
  };

  return (
    <div>
      <div style={{ marginBottom: 8 }}>
        <Button size="small" icon={<PlusOutlined />} onClick={addField}>
          <FormattedMessage
            id="pages.pageStudio.editor.constantFields.addField"
            defaultMessage="添加常量"
          />
        </Button>
        <Button size="small" style={{ marginLeft: 8 }} onClick={() => setAdvanced((v) => !v)}>
          {advanced ? (
            <FormattedMessage
              id="pages.pageStudio.editor.constantFields.advancedJsonCollapse"
              defaultMessage="收起 JSON"
            />
          ) : (
            <FormattedMessage
              id="pages.pageStudio.editor.constantFields.advancedJson"
              defaultMessage="JSON"
            />
          )}
        </Button>
      </div>

      {fields.length === 0 && (
        <Text type="secondary" style={{ fontSize: 12 }}>
          <FormattedMessage
            id="pages.pageStudio.editor.constantFields.emptyHint"
            defaultMessage="暂无常量。导入常量请到组件库 Tab 的「导入常量」。"
          />
        </Text>
      )}

      {fields.map((f, i) => {
        const draft = keyDrafts[f.key];
        // Draft live validation (the hint does not block typing; illegal values are rejected at blur commit)
        const draftInvalid =
          draft !== undefined &&
          (draft.trim() === '' || fields.some((o, oi) => oi !== i && o.key === draft.trim()));
        // f.key is the committed variable name (data); the "(not set)" shown before committing is UI fallback copy
        const refName =
          f.key ||
          intl.formatMessage({
            id: 'pages.pageStudio.editor.constantFields.varRefUnset',
            defaultMessage: '（未设置）',
          });
        return (
          <div
            key={i}
            style={{ border: '1px solid #f0f0f0', borderRadius: 6, padding: 8, marginBottom: 8 }}
          >
            <Space size={6} style={{ width: '100%' }} wrap>
              {/*
               * antd 6 deprecates Input.addonBefore (the runtime console spams deprecated),
               * so the field label moves to the non-deprecated Input.prefix. prefix over the official
               * recommendation Space.Compact, same reason as ActionEditor: Compact rebuilds a context object
               * for the children on every render, which in the editor's batch rendering drags every downstream Input
               * into re-rendering (docs/BUGS.md BUG-009).
               */}
              <Input
                size="small"
                prefix={
                  <span style={{ fontSize: 11 }}>
                    {intl.formatMessage({
                      id: 'pages.pageStudio.editor.constantFields.titleAddon',
                      defaultMessage: '显示名',
                    })}
                  </span>
                }
                value={f.title}
                onChange={(e) => updateField(i, { title: e.target.value })}
                style={{ width: 150 }}
              />
              <Input
                size="small"
                prefix={
                  <span style={{ fontSize: 11 }}>
                    {intl.formatMessage({
                      id: 'pages.pageStudio.editor.constantFields.varNameAddon',
                      defaultMessage: '变量名',
                    })}
                  </span>
                }
                status={draftInvalid ? 'error' : undefined}
                value={draft ?? f.key}
                onChange={(e) => setKeyDrafts((prev) => ({ ...prev, [f.key]: e.target.value }))}
                onBlur={() => commitRename(i)}
                onPressEnter={() => commitRename(i)}
                style={{ width: 150 }}
              />
              <Button
                size="small"
                type="text"
                danger
                icon={<DeleteOutlined />}
                onClick={() => removeField(i)}
              />
            </Space>
            <TextArea
              rows={2}
              size="small"
              style={{ marginTop: 6, fontSize: 12 }}
              value={f.options
                .map((o) => (o.label && o.label !== o.value ? `${o.value}|${o.label}` : o.value))
                .join('\n')}
              onChange={(e) => {
                const options = e.target.value
                  .split('\n')
                  .map((line) => line.trim())
                  .filter(Boolean)
                  .map((line) => {
                    const idx = line.indexOf('|');
                    return idx > 0
                      ? { value: line.slice(0, idx), label: line.slice(idx + 1) }
                      : { value: line };
                  });
                updateField(i, { options });
              }}
              placeholder={intl.formatMessage({
                id: 'pages.pageStudio.editor.constantFields.optionEditorPlaceholder',
                defaultMessage: '每行一个选项：值 或 值|标签',
              })}
            />
            {draftInvalid ? (
              <Text type="danger" style={{ fontSize: 11, marginTop: 4 }}>
                <FormattedMessage
                  id="pages.pageStudio.editor.constantFields.varInvalid"
                  defaultMessage="变量名不能为空、且不能与其他常量重复"
                />
              </Text>
            ) : (
              <Text type="secondary" style={{ fontSize: 11 }}>
                {intl.formatMessage(
                  {
                    id: 'pages.pageStudio.editor.constantFields.varRefHint',
                    defaultMessage: `下游引用变量名：${refName}`,
                  },
                  { name: refName },
                )}
              </Text>
            )}
          </div>
        );
      })}

      {advanced && (
        <>
          <Text type="secondary" style={{ fontSize: 11, display: 'block', marginBottom: 4 }}>
            <FormattedMessage
              id="pages.pageStudio.editor.constantFields.jsonSchemaLabel"
              defaultMessage="JSON Schema（高级，双向同步）"
            />
          </Text>
          <TextArea
            rows={8}
            style={{ fontFamily: 'monospace', fontSize: 12 }}
            value={value ?? ''}
            onChange={(e) => onChange(e.target.value)}
          />
        </>
      )}
    </div>
  );
}
