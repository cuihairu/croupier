/**
 * The online-debug dialog unit test (the SUI-018
 * debug-page acceptance):
 * - the initial request params = the defaults tier (only
 *   the schema-declared defaults; examples and optional
 *   placeholders stay out of the initial values, and an
 *   unfilled optional keeps its default);
 * - the fill-in-example button applies the template tier
 *   explicitly (default > example > the first enum entry >
 *   the type placeholder), overwriting the current params
 *   -- the example appears only when the user clicks the
 *   button;
 * - a schema fetch failure or no schema: the empty
 *   template is kept and the button disabled, without
 *   blocking manual debugging.
 */
import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App as AntdApp } from 'antd';
import DebugModal from '../DebugModal';
import { getFunctionDetail } from '@/services/api';
import type { FunctionDescriptor, FunctionInstance } from '@/services/api';

jest.setTimeout(30000);

jest.mock('@umijs/max', () => {
  const makeIntl = () => ({
    locale: 'zh-CN',
    formatMessage: (opts: { defaultMessage?: string }, values?: Record<string, unknown>) => {
      let text = opts.defaultMessage ?? '';
      if (values) {
        for (const [k, v] of Object.entries(values)) text = text.split(`{${k}}`).join(String(v));
      }
      return text;
    },
  });
  return {
    FormattedMessage: ({ defaultMessage }: { defaultMessage?: string }) => (
      <>{defaultMessage ?? ''}</>
    ),
    useIntl: makeIntl,
    getIntl: makeIntl,
  };
});

jest.mock('@/services/api', () => ({
  __esModule: true,
  getFunctionDetail: jest.fn(),
  invokeFunction: jest.fn(),
}));

// the JSON editor stub: a controlled textarea exposing the current request-params text
jest.mock('@/components/JsonCodeEditor', () => {
  const ReactActual = jest.requireActual<typeof import('react')>('react');
  return {
    __esModule: true,
    default: (props: { value: string; onChange: (value: string) => void }) =>
      ReactActual.createElement('textarea', {
        'data-testid': 'debug-json',
        value: props.value,
        onChange: (event: { target: { value: string } }) => props.onChange(event.target.value),
      }),
  };
});

const mockedGetFunctionDetail = getFunctionDetail as jest.Mock;

/** The debug dialog's request-params editor current text (the raw JSON). jest-dom's toHaveValue
 *  regex form does not apply to textarea; go through value + toMatch uniformly. */
const payloadValue = (): string => screen.getByTestId('debug-json').value;

const instance = {
  functionId: 'demo.grant',
  serviceId: 'svc-1',
  agentId: 'agent-1',
  gameId: 'demo',
  env: 'dev',
} as FunctionInstance;

const renderModal = (props?: { open?: boolean; instance?: FunctionInstance | null }) =>
  render(
    <AntdApp>
      <DebugModal
        open={props?.open ?? true}
        instance={props?.instance ?? instance}
        onClose={() => undefined}
      />
    </AntdApp>,
  );

describe('在线调试弹窗：请求参数初值规则', () => {
  beforeEach(() => {
    mockedGetFunctionDetail.mockReset();
  });

  it('初始参数只含声明 default；示例与可选占位不入初值', async () => {
    mockedGetFunctionDetail.mockResolvedValue({
      inputSchema: JSON.stringify({
        type: 'object',
        properties: {
          declared: { type: 'string', default: 'D' },
          withExample: { type: 'string', example: 'EX' },
          optNum: { type: 'integer' },
          flag: { type: 'boolean' },
        },
      }),
    } as FunctionDescriptor);
    renderModal();

    await waitFor(() => expect(payloadValue()).toMatch(/"declared": "D"/));
    // the example and the type placeholder stay out of the defaults tier
    expect(payloadValue()).not.toMatch(/EX/);
    expect(payloadValue()).not.toMatch(/optNum/);
    expect(payloadValue()).not.toMatch(/flag/);
  });

  it('填入示例：模板层（example + 类型占位）显式应用到请求参数', async () => {
    mockedGetFunctionDetail.mockResolvedValue({
      inputSchema: JSON.stringify({
        type: 'object',
        properties: {
          declared: { type: 'string', default: 'D' },
          withExample: { type: 'string', example: 'EX' },
          optNum: { type: 'integer' },
          flag: { type: 'boolean' },
        },
      }),
    } as FunctionDescriptor);
    renderModal();
    await waitFor(() => expect(payloadValue()).toMatch(/"declared": "D"/));

    fireEvent.click(screen.getByRole('button', { name: '填入示例' }));
    await waitFor(() => expect(payloadValue()).toMatch(/"withExample": "EX"/));
    expect(payloadValue()).toMatch(/"optNum": 0/);
    expect(payloadValue()).toMatch(/"flag": false/);
  });

  it('无 schema：保留空模板，填入示例按钮禁用', async () => {
    mockedGetFunctionDetail.mockResolvedValue({} as FunctionDescriptor);
    renderModal();
    expect(screen.getByTestId('debug-json').value).toBe('{\n  \n}');
    expect(screen.getByRole('button', { name: '填入示例' })).toBeDisabled();
  });

  it('用户手写参数不被初值重算覆盖', async () => {
    mockedGetFunctionDetail.mockResolvedValue({
      inputSchema: JSON.stringify({
        type: 'object',
        properties: { declared: { type: 'string', default: 'D' } },
      }),
    } as FunctionDescriptor);
    renderModal();
    await waitFor(() => expect(payloadValue()).toMatch(/"declared": "D"/));
    fireEvent.change(screen.getByTestId('debug-json'), {
      target: { value: '{\n  "declared": false\n}' },
    });
    await waitFor(() => expect(payloadValue()).toMatch(/"declared": false/));
  });
});
