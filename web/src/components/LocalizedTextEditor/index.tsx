/**
 * LocalizedTextEditor - the multilingual text editor (compact)
 *
 * The contract (types/dashboard.ts LocalizedText): keys are BCP47 locales, consistent with the
 * backend's spec.LocalizedText.
 *
 * Language options come uniformly from the global supported list (src/locales/supported.ts, the
 * same source as the UI language switcher); the dropdown shows the full set directly; languages
 * with entered copy carry a check mark, and the current UI language is selected by default.
 * Languages outside the global set (such as ru-RU) add a custom BCP47 locale through the globe bubble.
 *
 * Layout: a single row [locale switch][input][globe icon], fitting inline forms;
 * the placeholder shows the primary language's copy for translation reference.
 */

import React, { useMemo, useState } from 'react';
import { Button, Input, Popover, Select, Space, Typography } from 'antd';
import { GlobalOutlined } from '@ant-design/icons';
import { FormattedMessage, useIntl } from '@umijs/max';
import type { LocalizedText } from '@/types/dashboard';
import { localizedText } from '@/utils/localizedText';
import {
  REQUIRED_LOCALE,
  REQUIRED_LOCALES,
  SUPPORTED_LOCALES,
  SUPPORTED_LOCALE_LABELS,
} from '@/locales/supported';

const { Text } = Typography;

// Coarse BCP47 validation: language-REGION / language-SCRIPT-REGION
const BCP47_PATTERN = /^[a-z]{2,3}(-[A-Za-z]{4})?(-[A-Z]{2}|[0-9]{3})$/i;

export interface LocalizedTextEditorProps {
  /** Injected by antd Form.Item when omitted (controlled mode) */
  value?: LocalizedText;
  onChange?: (value: LocalizedText) => void;
  /** The input placeholder (defaults to the primary locale's copy for translation reference) */
  placeholder?: string;
  size?: 'small' | 'middle';
  disabled?: boolean;
  /** The language edited initially (defaults to following the current UI language) */
  defaultLocale?: string;
  style?: React.CSSProperties;
}

export default function LocalizedTextEditor({
  value,
  onChange,
  placeholder,
  size = 'middle',
  disabled = false,
  defaultLocale,
  style,
}: LocalizedTextEditorProps) {
  const intl = useIntl();
  const uiLocale = intl.locale;

  const present = useMemo(
    () => Object.keys(value || {}).filter((k) => (value || {})[k] !== undefined),
    [value],
  );

  const [activeLocale, setActiveLocale] = useState<string>(() => {
    if (defaultLocale && present.includes(defaultLocale)) return defaultLocale;
    if (present.includes(uiLocale)) return uiLocale;
    if (present.includes(REQUIRED_LOCALE)) return REQUIRED_LOCALE;
    return present[0] || REQUIRED_LOCALE;
  });
  const [popoverOpen, setPopoverOpen] = useState(false);
  const [customLocale, setCustomLocale] = useState('');

  // The dropdown = global supported languages union the entered custom languages
  const selectableLocales = useMemo(() => {
    const extra = present.filter((k) => !SUPPORTED_LOCALE_LABELS[k]);
    return [...SUPPORTED_LOCALES.map((item) => item.value), ...extra];
  }, [present]);

  const setText = (locale: string, text: string) => {
    onChange?.({ ...(value || {}), [locale]: text });
  };

  const addCustomLocale = (locale: string) => {
    if (!locale || (value || {})[locale] !== undefined) return;
    onChange?.({ ...(value || {}), [locale]: '' });
    setActiveLocale(locale);
  };

  const primaryHint = localizedText(value, REQUIRED_LOCALE, '');

  // A missing default language does not block publishing (publishing requires just one non-empty locale, relaxed in T12),
  // the recommendation to fill it in is only hinted in the globe bubble; a missing non-default language is not flagged
  const missingDefault = REQUIRED_LOCALES.filter((locale) => !(value || {})[locale]?.trim());

  const customContent = (
    <div style={{ width: 280 }}>
      <Space orientation="vertical" size={4} style={{ width: '100%' }}>
        <Text type="secondary" style={{ fontSize: 12 }}>
          <FormattedMessage
            id="component.localizedTextEditor.customLocaleHint"
            defaultMessage={`下方列出平台界面支持的全部 ${SUPPORTED_LOCALES.length} 种语言。需要界面之外的语言 （如 ru-RU、ko-KR）时，在此输入自定义 BCP47 locale：`}
            values={{ count: SUPPORTED_LOCALES.length }}
          />
        </Text>
        <Space.Compact style={{ width: '100%', marginTop: 4 }}>
          <Input
            size="small"
            placeholder={intl.formatMessage({
              id: 'component.localizedTextEditor.customLocalePlaceholder',
              defaultMessage: '自定义 BCP47，如 ko-KR',
            })}
            value={customLocale}
            onChange={(e) => setCustomLocale(e.target.value)}
            onPressEnter={() => {
              if (BCP47_PATTERN.test(customLocale.trim())) {
                addCustomLocale(customLocale.trim());
                setCustomLocale('');
                setPopoverOpen(false);
              }
            }}
          />
          <Button
            size="small"
            disabled={!BCP47_PATTERN.test(customLocale.trim())}
            onClick={() => {
              addCustomLocale(customLocale.trim());
              setCustomLocale('');
              setPopoverOpen(false);
            }}
          >
            <FormattedMessage
              id="component.localizedTextEditor.addCustomLocale"
              defaultMessage="添加"
            />
          </Button>
        </Space.Compact>
        <Text type="secondary" style={{ fontSize: 12 }}>
          <FormattedMessage
            id="component.localizedTextEditor.contractHint"
            defaultMessage="后端契约为 BCP47 locale 键；发布只要求任一语言非空，默认语言 {requiredLocale} 之外均为可选翻译。清除输入框内容即删除该语言文案。"
            values={{ requiredLocale: REQUIRED_LOCALE }}
          />
        </Text>
        {missingDefault.length > 0 && (
          <Text type="secondary" style={{ fontSize: 12 }}>
            <FormattedMessage
              id="component.localizedTextEditor.defaultLocaleMissing"
              defaultMessage="尚未填写默认语言：{locales}（发布不强制，推荐补录）"
              values={{
                locales: missingDefault.map((l) => SUPPORTED_LOCALE_LABELS[l] || l).join('、'),
              }}
            />
          </Text>
        )}
      </Space>
    </div>
  );

  return (
    <Space.Compact style={{ width: '100%', ...style }}>
      <Select
        size={size}
        disabled={disabled}
        value={selectableLocales.includes(activeLocale) ? activeLocale : REQUIRED_LOCALE}
        onChange={setActiveLocale}
        style={{ minWidth: 130 }}
        options={selectableLocales.map((locale) => ({
          value: locale,
          label: (
            <Space size={4}>
              <span>{SUPPORTED_LOCALE_LABELS[locale] || locale}</span>
              <Text type="secondary" style={{ fontSize: 12 }}>
                {locale}
              </Text>
              {(value || {})[locale]?.trim() ? <span style={{ color: '#52c41a' }}>✓</span> : null}
            </Space>
          ),
        }))}
      />
      <Input
        size={size}
        disabled={disabled}
        value={(value || {})[activeLocale] ?? ''}
        placeholder={placeholder || primaryHint}
        onChange={(e) => setText(activeLocale, e.target.value)}
      />
      <Popover
        content={customContent}
        trigger="click"
        open={popoverOpen}
        onOpenChange={setPopoverOpen}
        placement="bottomRight"
      >
        <Button size={size} disabled={disabled} icon={<GlobalOutlined />} />
      </Popover>
    </Space.Compact>
  );
}
