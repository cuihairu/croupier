/** LocalizedTextEditor coverage (T13: regression for the default-name +
 * optional-translations semantics):
 * a missing default language yields a non-blocking fill-in notice; with only
 * the default language filled there is no notice at all; the dropdown marker
 * regressed to a single check mark (no non-required warning mark); the
 * contract notice no longer describes dual-required/publication-rejected.
 * Note: tests/setupTests.jsx's FormattedMessage mock renders only
 * defaultMessage; assertions avoid the {placeholder} interpolation fragments. */
import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import LocalizedTextEditor from '.';

// covers the intl.locale-related init branches: the global setup mock's useIntl carries no locale
// (uiLocale stays undefined, so present.includes(uiLocale) is always false). On top of the global
// mock semantics this file adds locale: 'zh-CN'; the rest (formatMessage interpolation /
// FormattedMessage rendering defaultMessage) stays consistent with setupTests.jsx.
jest.mock('@umijs/max', () => {
  const formatMessage = (
    descriptor: { defaultMessage: string },
    values?: Record<string, unknown>,
  ) =>
    Object.entries(values || {}).reduce(
      (msg: string, [key, val]) => msg.split(`{${key}}`).join(String(val)),
      descriptor.defaultMessage,
    );
  return {
    __esModule: true,
    useIntl: () => ({ formatMessage, locale: mockUiLocale.locale }),
    FormattedMessage: ({ defaultMessage }: { defaultMessage: string }) => defaultMessage,
  };
});

/** UI-locale holder: defaults to zh-CN; individual cases temporarily switch languages to cover the init fallback branches */
const mockUiLocale = { locale: 'zh-CN' };

/** Open the globe popover (the only button without copy) and wait for the contract notice to render */
const openPopover = async () => {
  fireEvent.click(screen.getByRole('button'));
  await waitFor(() => {
    if (!document.body.textContent?.includes('BCP47')) throw new Error('气泡未渲染');
  });
};

/** Open the locale dropdown and return all option elements */
const openLocaleDropdown = async () => {
  fireEvent.mouseDown(screen.getByRole('combobox'));
  await waitFor(() => {
    if (document.querySelectorAll('.ant-select-item-option').length === 0)
      throw new Error('下拉选项未渲染');
  });
  return Array.from(document.querySelectorAll('.ant-select-item-option'));
};

describe('LocalizedTextEditor：默认语言提示语义（T13）', () => {
  it('默认语言缺失：气泡提示补录，不再表述必填/无法发布', async () => {
    render(<LocalizedTextEditor value={{ 'en-US': 'Players' }} onChange={jest.fn()} />);
    await openPopover();
    expect(document.body.textContent).toContain('尚未填写默认语言');
    expect(document.body.textContent).not.toContain('必填语言');
    expect(document.body.textContent).not.toContain('无法发布');
  });

  it('仅默认语言有值：无任何缺失提示', async () => {
    render(<LocalizedTextEditor value={{ 'zh-CN': '玩家' }} onChange={jest.fn()} />);
    await openPopover();
    expect(document.body.textContent).not.toContain('尚未填写默认语言');
  });

  it('契约提示：只要求任一语言非空，非默认语言为可选翻译', async () => {
    render(<LocalizedTextEditor value={{ 'zh-CN': '玩家' }} onChange={jest.fn()} />);
    await openPopover();
    expect(document.body.textContent).toContain('发布只要求任一语言非空');
    expect(document.body.textContent).not.toContain('缺失时发布会被拒');
  });

  it('下拉标记：已录 ✓，缺失语言（含默认语言之外全部）不再标 ⚠', async () => {
    render(<LocalizedTextEditor value={{ 'zh-CN': '玩家' }} onChange={jest.fn()} />);
    const options = await openLocaleDropdown();
    expect(options.length).toBeGreaterThan(0);
    const zhCN = options.find((o) => o.textContent?.includes('zh-CN'));
    expect(zhCN?.textContent).toContain('✓');
    expect(options.every((o) => !o.textContent?.includes('⚠'))).toBe(true);
  });
});

describe('LocalizedTextEditor：编辑与自定义 locale', () => {
  it('输入当前 locale 文案：onChange 合并并保留其他语言', () => {
    const onChange = jest.fn();
    render(
      <LocalizedTextEditor value={{ 'zh-CN': '玩家', 'en-US': 'Players' }} onChange={onChange} />,
    );
    fireEvent.change(screen.getByDisplayValue('玩家'), { target: { value: '玩家们' } });
    expect(onChange).toHaveBeenCalledWith({ 'zh-CN': '玩家们', 'en-US': 'Players' });
  });

  it('切换 locale 后输入定位到对应语言文案', async () => {
    const onChange = jest.fn();
    render(
      <LocalizedTextEditor value={{ 'zh-CN': '玩家', 'en-US': 'Players' }} onChange={onChange} />,
    );
    const options = await openLocaleDropdown();
    fireEvent.click(options.find((o) => o.textContent?.includes('en-US')) as HTMLElement);
    fireEvent.change(await screen.findByDisplayValue('Players'), {
      target: { value: 'Gamers' },
    });
    expect(onChange).toHaveBeenCalledWith({ 'zh-CN': '玩家', 'en-US': 'Gamers' });
  });

  it('value 为空：回退默认语言，输入从 zh-CN 开始', () => {
    const onChange = jest.fn();
    render(<LocalizedTextEditor onChange={onChange} />);
    fireEvent.change(screen.getByRole('textbox'), { target: { value: '新页面' } });
    expect(onChange).toHaveBeenCalledWith({ 'zh-CN': '新页面' });
  });

  it('defaultLocale 命中已录入语言时优先选中', () => {
    render(
      <LocalizedTextEditor
        value={{ 'zh-CN': '玩家', 'en-US': 'Players' }}
        defaultLocale="en-US"
        onChange={jest.fn()}
      />,
    );
    expect(screen.getByDisplayValue('Players')).toBeInTheDocument();
  });

  it('placeholder 缺省回退主语言文案做翻译对照', () => {
    render(
      <LocalizedTextEditor value={{ 'zh-CN': '玩家', 'en-US': 'Players' }} onChange={jest.fn()} />,
    );
    expect((screen.getByRole('textbox') as HTMLInputElement).placeholder).toBe('玩家');
  });

  it('自定义 locale：合法 BCP47 点添加，合并空文案并关闭气泡', async () => {
    const onChange = jest.fn();
    render(<LocalizedTextEditor value={{ 'zh-CN': '玩家' }} onChange={onChange} />);
    await openPopover();
    fireEvent.change(screen.getByPlaceholderText(/自定义 BCP47/), {
      target: { value: 'ko-KR' },
    });
    fireEvent.click(screen.getByRole('button', { name: /添\s*加/ }));
    expect(onChange).toHaveBeenCalledWith({ 'zh-CN': '玩家', 'ko-KR': '' });
    // the closing animation hangs in jsdom, leaving the popover DOM behind with frozen values; use setActiveLocale('ko-KR')
    // taking effect and switching the main input to the new locale (no copy -> cleared) as the chain-close signal
    await waitFor(() => expect((screen.getByRole('textbox') as HTMLInputElement).value).toBe(''));
  });

  it('自定义 locale：回车与添加按钮等价', async () => {
    const onChange = jest.fn();
    render(<LocalizedTextEditor value={{ 'zh-CN': '玩家' }} onChange={onChange} />);
    await openPopover();
    const custom = screen.getByPlaceholderText(/自定义 BCP47/);
    fireEvent.change(custom, { target: { value: 'ru-RU' } });
    fireEvent.keyDown(custom, { key: 'Enter' });
    expect(onChange).toHaveBeenCalledWith({ 'zh-CN': '玩家', 'ru-RU': '' });
  });

  it('非法 BCP47：添加按钮 disabled，回车不触发', async () => {
    const onChange = jest.fn();
    render(<LocalizedTextEditor value={{ 'zh-CN': '玩家' }} onChange={onChange} />);
    await openPopover();
    const custom = screen.getByPlaceholderText(/自定义 BCP47/);
    fireEvent.change(custom, { target: { value: 'not-a-locale!' } });
    expect(screen.getByRole('button', { name: /添\s*加/ })).toBeDisabled();
    fireEvent.keyDown(custom, { key: 'Enter' });
    expect(onChange).not.toHaveBeenCalled();
  });

  it('已录入的 locale 不重复添加', async () => {
    const onChange = jest.fn();
    render(<LocalizedTextEditor value={{ 'zh-CN': '玩家' }} onChange={onChange} />);
    await openPopover();
    fireEvent.change(screen.getByPlaceholderText(/自定义 BCP47/), {
      target: { value: 'zh-CN' },
    });
    fireEvent.click(screen.getByRole('button', { name: /添\s*加/ }));
    expect(onChange).not.toHaveBeenCalled();
  });

  it('disabled：locale 下拉 / 输入框 / 🌐 全部禁用', () => {
    render(<LocalizedTextEditor value={{ 'zh-CN': '玩家' }} disabled onChange={jest.fn()} />);
    expect(screen.getByRole('combobox')).toBeDisabled();
    expect(screen.getByRole('textbox')).toBeDisabled();
    expect(screen.getByRole('button')).toBeDisabled();
  });
});

describe('LocalizedTextEditor：locale 初始化与选项兜底', () => {
  it('界面语言（zh-CN）已录入：activeLocale 直接跟随界面语言', () => {
    render(
      <LocalizedTextEditor value={{ 'zh-CN': '玩家', 'en-US': 'Players' }} onChange={jest.fn()} />,
    );
    expect(screen.getByDisplayValue('玩家')).toBeInTheDocument();
  });

  it('defaultLocale 未命中已录入语言：不选中 defaultLocale，回退界面语言', () => {
    render(
      <LocalizedTextEditor
        value={{ 'zh-CN': '玩家', 'en-US': 'Players' }}
        defaultLocale="fr-FR"
        onChange={jest.fn()}
      />,
    );
    expect(screen.getByDisplayValue('玩家')).toBeInTheDocument();
  });

  it('value 携带自定义 locale：下拉出现该语言并以 BCP47 串为标签', async () => {
    render(
      <LocalizedTextEditor value={{ 'zh-CN': '玩家', 'ko-KR': '한국어' }} onChange={jest.fn()} />,
    );
    expect(screen.getByDisplayValue('玩家')).toBeInTheDocument();
    const options = await openLocaleDropdown();
    const koOption = options.find((o) => o.textContent?.includes('ko-KR'));
    expect(koOption).toBeTruthy();
    // no display-name mapping for the locale -> the label shows the locale string itself, not the recorded copy
    expect(koOption?.textContent).not.toContain('한국어');
  });

  it('value 移除当前编辑语言：下拉值回退默认语言（activeLocale 失效兜底）', () => {
    const { rerender } = render(
      <LocalizedTextEditor value={{ 'ko-KR': '한국어' }} onChange={jest.fn()} />,
    );
    expect(screen.getByDisplayValue('한국어')).toBeInTheDocument();

    // after ko-KR is removed from value it is no longer selectable -> the Select value falls back to zh-CN;
    // the input still reads by the old activeLocale (ko-KR) and shows empty
    rerender(<LocalizedTextEditor value={{ 'zh-CN': '玩家' }} onChange={jest.fn()} />);
    expect((screen.getByRole('textbox') as HTMLInputElement).value).toBe('');
  });

  it('placeholder 透传优先于主语言文案对照', () => {
    render(
      <LocalizedTextEditor
        value={{ 'zh-CN': '玩家' }}
        placeholder="请输入名称"
        onChange={jest.fn()}
      />,
    );
    expect((screen.getByRole('textbox') as HTMLInputElement).placeholder).toBe('请输入名称');
  });
});

describe('LocalizedTextEditor：初始化兜底与无 onChange 行为', () => {
  it('value 缺省：按空对象初始化，不抛错且输入为空', () => {
    render(<LocalizedTextEditor />);
    expect((screen.getByRole('textbox') as HTMLInputElement).value).toBe('');
  });

  it('界面语言未录入但默认语言已录入：activeLocale 回退默认语言', () => {
    mockUiLocale.locale = 'en-US';
    try {
      render(<LocalizedTextEditor value={{ 'zh-CN': '玩家' }} onChange={jest.fn()} />);
      expect(screen.getByDisplayValue('玩家')).toBeInTheDocument();
    } finally {
      mockUiLocale.locale = 'zh-CN';
    }
  });

  it('无 onChange 时添加自定义语言：不抛错，编辑语言切到新 locale', async () => {
    render(<LocalizedTextEditor value={{ 'zh-CN': '玩家' }} />);
    await openPopover();
    const customInput = screen.getByPlaceholderText('自定义 BCP47，如 ko-KR');
    fireEvent.change(customInput, { target: { value: 'ko-KR' } });
    fireEvent.keyDown(customInput, { key: 'Enter' });
    // with onChange absent, value updates are silently skipped; setActiveLocale('ko-KR') still takes effect --
    // the main input switches to the new locale with no copy and shows an empty string (jsdom popover DOM lingers; trust this)
    await waitFor(() => expect((screen.getByRole('textbox') as HTMLInputElement).value).toBe(''));
  });
});
