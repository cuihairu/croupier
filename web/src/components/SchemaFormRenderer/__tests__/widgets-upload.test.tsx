/**
 * F4 acceptance test: the Upload family and the KeyValue widget
 */
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import SchemaFormRenderer from '@/components/SchemaFormRenderer';
import { uploadValueFromFileList } from '@/components/SchemaFormRenderer/widgets-upload';
import type { FormPresentationSpec, JSONSchema } from '@/types/dashboard';

// the heavy DOM suite (the full Upload/KeyValue chain) under coverage instrumentation load
// hits the default 5s case budget (always green in isolation); relaxed the same way as heavy suites like Ops/Jobs
jest.setTimeout(20000);

const schemaOf = (value: Record<string, unknown>): JSONSchema => value as unknown as JSONSchema;

describe('F4: uploadValueFromFileList 值归一', () => {
  const done = (url: string) => ({ uid: url, name: 'f', url, status: 'done' });
  const uploading = { uid: 'u', name: 'f', status: 'uploading' };
  const errored = { uid: 'e', name: 'f', status: 'error' };

  test('仅收集 done 文件的 URL；单值取首个，多值收集数组', () => {
    expect(uploadValueFromFileList([done('http://x/a.png')] as never, false)).toBe(
      'http://x/a.png',
    );
    expect(
      uploadValueFromFileList([done('http://x/a.png'), done('http://x/b.png')] as never, true),
    ).toEqual(['http://x/a.png', 'http://x/b.png']);
    expect(uploadValueFromFileList([uploading, errored] as never, true)).toEqual([]);
  });

  test('response.url / response 字符串 兜底；空 done 列表单值为空串', () => {
    expect(
      uploadValueFromFileList(
        [{ uid: 'r', name: 'f', status: 'done', response: { url: 'http://r/1' } }] as never,
        false,
      ),
    ).toBe('http://r/1');
    expect(
      uploadValueFromFileList(
        [{ uid: 's', name: 'f', status: 'done', response: 'http://s/2' }] as never,
        false,
      ),
    ).toBe('http://s/2');
    expect(uploadValueFromFileList([{ uid: 'd', name: 'f', status: 'done' }] as never, false)).toBe(
      '',
    );
  });
});

describe('F4: KeyValue widget', () => {
  test('渲染既有键值对、编辑值、新增行、删除行', async () => {
    const spec: FormPresentationSpec = {
      jsonSchema: schemaOf({
        type: 'object',
        properties: { extra: { type: 'object', additionalProperties: true, title: '扩展信息' } },
      }),
      fields: [{ key: 'extra', widget: 'KeyValue' }],
    };
    const onFinish = jest.fn();
    const { container } = render(
      <SchemaFormRenderer
        spec={spec}
        initialValues={{ extra: { env: 'prod' } }}
        onFinish={onFinish}
      />,
    );
    // existing rows render
    expect(screen.getByDisplayValue('env')).toBeTruthy();
    const valueInput = screen.getByDisplayValue('prod');
    expect(valueInput).toBeTruthy();
    // edit a value
    fireEvent.change(valueInput, { target: { value: 'prod2' } });
    // add a row and fill it
    fireEvent.click(screen.getByRole('button', { name: /添\s*加/ }));
    const rows = container.querySelectorAll('[data-testid^="keyValue-row-"]');
    expect(rows.length).toBe(2);
    const inputs = rows[1].querySelectorAll('input');
    fireEvent.change(inputs[0], { target: { value: 'k1' } });
    fireEvent.change(inputs[1], { target: { value: 'v1' } });
    fireEvent.click(screen.getByRole('button', { name: /提\s*交/ }));
    await waitFor(() =>
      expect(onFinish).toHaveBeenCalledWith(
        expect.objectContaining({ extra: { env: 'prod2', k1: 'v1' } }),
      ),
    );

    // delete the first row
    onFinish.mockClear();
    fireEvent.click(
      within(container.querySelectorAll('[data-testid^="keyValue-row-"]')[0]).getByText(/删\s*除/),
    );
    fireEvent.click(screen.getByRole('button', { name: /提\s*交/ }));
    await waitFor(() =>
      expect(onFinish).toHaveBeenCalledWith(expect.objectContaining({ extra: { k1: 'v1' } })),
    );
  });

  test('空 key 的行不计入提交对象（空 object 被 omitExtraData 剪除）', async () => {
    const spec: FormPresentationSpec = {
      jsonSchema: schemaOf({
        type: 'object',
        properties: { extra: { type: 'object', additionalProperties: true } },
      }),
      fields: [{ key: 'extra', widget: 'KeyValue' }],
    };
    const onFinish = jest.fn();
    render(<SchemaFormRenderer spec={spec} onFinish={onFinish} />);
    fireEvent.click(screen.getByRole('button', { name: /添\s*加/ }));
    fireEvent.change(screen.getByPlaceholderText('值'), { target: { value: 'orphan' } });
    fireEvent.click(screen.getByRole('button', { name: /提\s*交/ }));
    await waitFor(() => expect(onFinish).toHaveBeenCalledWith({}));
  });
});

describe('F4: Upload widget', () => {
  test('渲染既有 URL 为 done 列表，移除后值清空；required 空串提交被拦（必填串=非空）', async () => {
    const spec: FormPresentationSpec = {
      jsonSchema: schemaOf({
        type: 'object',
        properties: { logo: { type: 'string', title: '图标' } },
        required: ['logo'],
      }),
      fields: [{ key: 'logo', widget: 'Upload', widgetProps: { action: '/upload' } }],
    };
    const onFinish = jest.fn();
    render(
      <SchemaFormRenderer
        spec={spec}
        initialValues={{ logo: 'http://x/a.png' }}
        onFinish={onFinish}
      />,
    );
    // the list shows the existing file name
    expect(screen.getByText('a.png')).toBeTruthy();
    // click remove
    const remove = document.querySelector('.ant-upload-list-item-action .anticon-delete');
    expect(remove).toBeTruthy();
    // antd Upload's removal triggers rjsf's onChange through a Promise microtask; flush before submitting
    await act(async () => {
      fireEvent.click(remove as Element);
    });
    fireEvent.click(screen.getByRole('button', { name: /提\s*交/ }));
    // after removal the value is an empty string; the required field no longer lets an empty string reach the network (a BUG-038-adjacent observation, fixed)
    await screen.findByText('「图标」不能为空');
    expect(onFinish).not.toHaveBeenCalled();
  });
});
