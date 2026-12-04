/**
 * The components barrel (index.ts) export-face smoke:
 * every re-export of the unified outlet is accessible and
 * truthy (covering the compiled artifact's export
 * getters), with shape-classified assertions, so a
 * re-export path/typo regression cannot silently produce
 * undefined.
 */
import {
  AvatarDropdown,
  AvatarName,
  DASHBOARD_PAGE_TOKENS,
  Footer,
  OperationPageRenderer,
  PageRenderer,
  PageStatePanel,
  PlayerManageTemplate,
  Question,
  ReportPageRenderer,
  ResourcePageRenderer,
  SchemaFormRenderer,
  SelectLang,
  StandardFilterBar,
  StandardListSection,
  SummaryOverview,
  TaskPageRenderer,
  createPlayerManageDemoExecute,
  playerManagePageSpec,
} from '../index';

describe('components barrel 导出面', () => {
  it('全部 19 个导出经 barrel 访问为真值', () => {
    const exports: Record<string, unknown> = {
      Footer,
      Question,
      SelectLang,
      AvatarDropdown,
      AvatarName,
      SummaryOverview,
      StandardFilterBar,
      StandardListSection,
      PageStatePanel,
      DASHBOARD_PAGE_TOKENS,
      PageRenderer,
      ResourcePageRenderer,
      OperationPageRenderer,
      TaskPageRenderer,
      ReportPageRenderer,
      SchemaFormRenderer,
      PlayerManageTemplate,
      playerManagePageSpec,
      createPlayerManageDemoExecute,
    };
    expect(Object.keys(exports)).toHaveLength(19);
    for (const [name, value] of Object.entries(exports)) {
      if (value == null) {
        throw new Error(`barrel 导出 ${name} 不应为空`);
      }
    }
  });

  it('布局与标准页组件为可渲染函数', () => {
    const components: Record<string, unknown> = {
      Footer,
      Question,
      SelectLang,
      AvatarDropdown,
      AvatarName,
      SummaryOverview,
      StandardFilterBar,
      StandardListSection,
      PageStatePanel,
    };
    for (const [name, comp] of Object.entries(components)) {
      if (typeof comp !== 'function') {
        throw new Error(`布局组件 ${name} 应为函数，实际 ${typeof comp}`);
      }
    }
  });

  it('设计令牌与模板 spec 为对象；demo 执行器为函数', () => {
    expect(typeof DASHBOARD_PAGE_TOKENS).toBe('object');
    expect(typeof playerManagePageSpec).toBe('object');
    expect(typeof createPlayerManageDemoExecute).toBe('function');
    // the PageRenderer family and SchemaFormRenderer come through a default export (a function or
    // a memo/forwardRef wrapper object, typeof object); only the truthy shape is asserted
    for (const renderer of [
      PageRenderer,
      ResourcePageRenderer,
      OperationPageRenderer,
      TaskPageRenderer,
      ReportPageRenderer,
      SchemaFormRenderer,
      PlayerManageTemplate,
    ]) {
      expect(renderer != null).toBe(true);
    }
  });
});
