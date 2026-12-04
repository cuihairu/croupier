/**
 * The JSON editor assembly layer unit test (coverage gap round:
 * components/JsonCodeEditor.tsx 78 lines 0% -> closed -- the
 * consumers' suites (Invoke/RequestBodyEditor and Instances/
 * DebugModal) never touched this component; the v8 baseline
 * 0/0/0/0 is the evidence).
 *
 * Locked contracts:
 * - the SUBLIME_THEME constant = 'croupier-sublime' (the external
 *   contract key, same source as the theme registration and the
 *   CodeEditor theme pass-through);
 * - the defineSublimeTheme guard chain: monaco null/undefined
 *   returns directly without throwing; the first call to defineTheme
 *   registers the full theme payload (six rules tokens + ten colors
 *   keys); the module-level themeRegistered memoizes -- the second
 *   call is a no-op (registered only once);
 * - the default export = the CodeEditor config wrapper: value/
 *   onChange/height (default 260)/readOnly pass-through,
 *   language='json', theme=SUBLIME_THEME, beforeMount bound to
 *   defineSublimeTheme (the same function reference), and the eight
 *   options keys (lineNumbers on / folding / tabSize 2 / fontSize 13 /
 *   formatOnPaste / scrollBeyondLastLine / renderLineHighlight all /
 *   a monospace font family).
 *
 * Mock conventions: @/components/MonacoDynamic's CodeEditor mocked
 * into a component stub that captures props (monaco cannot render
 * under jsdom; the config contract is this component's entire
 * logic; theme registration is covered by testing defineSublimeTheme
 * directly). Empirical pit R26: jest.fn inside the factory; the
 * test side takes the handle from the mocked module's exports.
 * themeRegistered is a module-level singleton -- the registration
 * sequence is asserted in order within a single case, preventing
 * cross-case order dependence.
 */
import React from 'react';
import { render } from '@testing-library/react';
import JsonCodeEditor, { SUBLIME_THEME, defineSublimeTheme } from './JsonCodeEditor';
import { CodeEditor } from '@/components/MonacoDynamic';

jest.mock('@/components/MonacoDynamic', () => ({
  CodeEditor: jest.fn(() => null),
}));

const mCode = CodeEditor as unknown as jest.Mock;

/** The monaco stub recording defineTheme calls */
function fakeMonaco() {
  return { editor: { defineTheme: jest.fn() } };
}

describe('SUBLIME_THEME 与主题注册', () => {
  it('常量契约 + 守卫链：null 不抛 → 首次注册完整负载 → 二次 no-op', () => {
    expect(SUBLIME_THEME).toBe('croupier-sublime');

    // arm one: the !monaco guard (no throw, no defineTheme call)
    expect(() => defineSublimeTheme(null)).not.toThrow();
    expect(() => defineSublimeTheme(undefined)).not.toThrow();

    // the first real registration: the full theme payload
    const first = fakeMonaco();
    defineSublimeTheme(first);
    expect(first.editor.defineTheme).toHaveBeenCalledTimes(1);
    const [name, data] = first.editor.defineTheme.mock.calls[0] as [
      string,
      {
        base: string;
        inherit: boolean;
        rules: { token: string }[];
        colors: Record<string, string>;
      },
    ];
    expect(name).toBe('croupier-sublime');
    expect(data.base).toBe('vs-dark');
    expect(data.inherit).toBe(true);
    // the six token rules (string/number/constant/keyword/comment/delimiter)
    expect(data.rules.map((r) => r.token)).toEqual([
      'string',
      'number',
      'constant',
      'keyword',
      'comment',
      'delimiter',
    ]);
    expect(data.colors['editor.background']).toBe('#272822');
    expect(data.colors['editorCursor.foreground']).toBe('#F8F8F0');

    // memoization: the second call (including a fresh monaco instance) is a no-op
    const second = fakeMonaco();
    defineSublimeTheme(second);
    expect(second.editor.defineTheme).not.toHaveBeenCalled();
  });
});

describe('JsonCodeEditor 装配', () => {
  it('默认包装：height 260、theme、json、options 全键透传', () => {
    mCode.mockClear();
    const onChange = jest.fn();
    render(<JsonCodeEditor value={'{"a":1}'} onChange={onChange} />);

    expect(mCode).toHaveBeenCalledTimes(1);
    const props = mCode.mock.calls[0][0] as Record<string, unknown>;
    expect(props.value).toBe('{"a":1}');
    expect(props.onChange).toBe(onChange);
    expect(props.language).toBe('json');
    expect(props.height).toBe(260); // the default height
    expect(props.readOnly).toBeUndefined(); // not passed
    expect(props.theme).toBe(SUBLIME_THEME);
    expect(props.beforeMount).toBe(defineSublimeTheme); // bound to the same reference
    expect(props.options).toEqual({
      lineNumbers: 'on',
      folding: true,
      tabSize: 2,
      fontSize: 13,
      fontFamily: 'Menlo, Consolas, "Courier New", monospace',
      formatOnPaste: true,
      scrollBeyondLastLine: false,
      renderLineHighlight: 'all',
    });
  });

  it('显式 height/readOnly 透传', () => {
    mCode.mockClear();
    render(<JsonCodeEditor value="x" onChange={jest.fn()} height={480} readOnly />);

    const props = mCode.mock.calls[0][0] as Record<string, unknown>;
    expect(props.height).toBe(480);
    expect(props.readOnly).toBe(true);
  });
});
