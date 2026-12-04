/**
 * SUI-024 acceptance: the form copy follows the current language,
 * and switching between Chinese and English does not reset entered
 * data.
 *
 * Real RJSF engine + real antd Input/Select. A reload=false language
 * switch triggers derived recomputation through the window
 * 'languagechange' event broadcast by umi plugin-locale (the
 * renderer subscribes to that event); the formData mirror is the
 * live value -- schema/uiSchema changing language does not roll
 * back entered data.
 * Tests control the locale via the global @umijs/max stand-in's
 * getLocale.
 */
import React from 'react';
import * as umiMax from '@umijs/max';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import SchemaFormRenderer from '@/components/SchemaFormRenderer';
import type { FormPresentationSpec, JSONSchema } from '@/types/dashboard';

const umiMock = umiMax as unknown as { getLocale?: () => string };

const spec: FormPresentationSpec = {
  jsonSchema: {
    type: 'object',
    properties: {
      name: { type: 'string', title: '名称' },
      mode: {
        type: 'string',
        title: '类型',
        enum: ['mail', 'broadcast'],
        'x-enum-options': [
          { value: 'mail', label: { 'zh-CN': '邮件', 'en-US': 'Mail' } },
          { value: 'broadcast', label: { 'zh-CN': '全服广播', 'en-US': 'Broadcast' } },
        ],
      },
    },
  } as unknown as JSONSchema,
};

function switchLocale(getLocale: () => string): void {
  umiMock.getLocale = getLocale;
  act(() => {
    window.dispatchEvent(new Event('languagechange'));
  });
}

describe('SUI-024: 切换语言不重置已填写数据（真实 RJSF 提交路径）', () => {
  afterEach(() => {
    delete umiMock.getLocale;
  });

  it('填值 → 切 en-US：文案换语言、输入值保留、提交值不变', async () => {
    const onFinish = jest.fn();
    const view = render(<SchemaFormRenderer spec={spec} onFinish={onFinish} />);

    const nameInput = await screen.findByLabelText('名称');
    await act(async () => {
      fireEvent.change(nameInput, { target: { value: 'hello' } });
    });

    switchLocale((): string => 'en-US');

    // the field title changes language (the schema title comes from spec.jsonSchema's static zh -- here we verify
    // the enum dropdown label changing language: x-enum-options is the SUI-024 surface that reads the locale dynamically)
    fireEvent.mouseDown(screen.getByRole('combobox'));
    await waitFor(() => {
      expect(
        document.querySelectorAll('.ant-select-dropdown .ant-select-item-option').length,
      ).toBeGreaterThan(0);
    });
    const labels = Array.from(
      document.querySelectorAll('.ant-select-dropdown .ant-select-item-option'),
    )
      .filter((el) => (el.textContent ?? '').length > 0)
      .map((el) => el.textContent);
    expect(labels).toEqual(['Mail', 'Broadcast']);

    // entered data is not reset
    expect((screen.getByLabelText('名称') as HTMLInputElement).value).toBe('hello');

    // enum pick + submit: the mirror value is complete (name preserved + mode's raw enum value)
    await act(async () => {
      const target = Array.from(
        document.querySelectorAll('.ant-select-dropdown .ant-select-item-option'),
      ).find((el) => el.textContent === 'Broadcast');
      fireEvent.click(target as Element);
    });
    fireEvent.click(screen.getByRole('button', { name: /提\s*交|submit/i }));
    await waitFor(() => expect(onFinish).toHaveBeenCalled());
    expect(onFinish.mock.calls[0][0]).toEqual({ name: 'hello', mode: 'broadcast' });

    // switching back to zh-CN: labels restored (a fresh mount after restoring the default locale)
    view.unmount();
    delete umiMock.getLocale;
    const second = render(<SchemaFormRenderer spec={spec} onFinish={jest.fn()} />);
    fireEvent.mouseDown(second.getByRole('combobox'));
    await waitFor(() => {
      expect(
        document.querySelectorAll('.ant-select-dropdown .ant-select-item-option').length,
      ).toBeGreaterThan(0);
    });
    const zhLabels = Array.from(
      document.querySelectorAll('.ant-select-dropdown .ant-select-item-option'),
    )
      .filter((el) => (el.textContent ?? '').length > 0)
      .map((el) => el.textContent);
    expect(zhLabels).toEqual(['邮件', '全服广播']);
    second.unmount();
  }, 15000);

  it('挂载后订阅 languagechange：en-US 下挂载直接渲染 en 文案', async () => {
    umiMock.getLocale = (): string => 'en-US';
    const view = render(<SchemaFormRenderer spec={spec} onFinish={jest.fn()} />);
    fireEvent.mouseDown(view.getByRole('combobox'));
    await waitFor(() => {
      expect(
        document.querySelectorAll('.ant-select-dropdown .ant-select-item-option').length,
      ).toBeGreaterThan(0);
    });
    const labels = Array.from(
      document.querySelectorAll('.ant-select-dropdown .ant-select-item-option'),
    )
      .filter((el) => (el.textContent ?? '').length > 0)
      .map((el) => el.textContent);
    expect(labels).toEqual(['Mail', 'Broadcast']);
    view.unmount();
  }, 15000);
});
