/**
 * The gameOpsTemplates registry + the Console/TemplateGameOps shell
 * coverage.
 *
 * The template components are heavyweight with their own behavior
 * (covered by their own tests); mocked here to verify:
 * - the registry covers the five default menu categories, keys
 *   unique, PageSpec ownership consistent;
 * - the shell renders the matching template by path, and an unknown
 *   key falls back to the list without guessing a default template.
 */
import React from 'react';
import { render, screen, fireEvent } from '@testing-library/react';
import {
  findGameOpsTemplate,
  gameOpsDefaultMenuKeys,
  gameOpsTemplateCategories,
  gameOpsTemplateCrudRoles,
  gameOpsTemplateRoutePrefix,
  gameOpsTemplates,
  missingTemplateCrudRoles,
  templateFunctionRoles,
} from './gameOpsTemplates';
import TemplateGameOpsPage, { templateKeyFromPath } from '@/pages/Console/TemplateGameOps';
import { gameOpsDemoRuntimeStore } from './gameOpsDemoRuntime';

const mockPush = jest.fn();
let mockPathname = '/console/templates/player-manage';

jest.mock('@umijs/max', () => {
  // formatMessage substitutes values by {key} (matching production Intl; undeclared keys emit as-is)
  const formatMessage = (
    descriptor: { defaultMessage?: string },
    values?: Record<string, unknown>,
  ): string =>
    Object.entries(values ?? {}).reduce(
      (msg, [key, val]) => msg.split(`{${key}}`).join(String(val)),
      descriptor.defaultMessage ?? '',
    );
  return {
    useIntl: () => ({ formatMessage }),
    FormattedMessage: ({
      defaultMessage,
      values,
    }: {
      defaultMessage?: string;
      values?: Record<string, unknown>;
    }) => <span>{formatMessage({ defaultMessage }, values)}</span>,
    history: {
      // the factory is hoisted and called before variable initialization; a getter defers reading the outer mutable state
      get location() {
        return { pathname: mockPathname };
      },
      get push() {
        return mockPush;
      },
    },
  };
});

jest.mock('./playerManage', () => ({
  __esModule: true,
  default: () => <div data-testid="tpl-player" />,
  playerManagePageSpec: { pageKey: 'template--player-manage' },
}));
jest.mock('./mailCompensation', () => ({
  __esModule: true,
  default: () => <div data-testid="tpl-mail" />,
  mailCompensationPageSpec: { pageKey: 'template--mail-compensation' },
}));
jest.mock('./banManagement', () => ({
  __esModule: true,
  default: () => <div data-testid="tpl-ban" />,
  banManagementPageSpec: { pageKey: 'template--ban-management' },
}));
jest.mock('./orderReview', () => ({
  __esModule: true,
  default: () => <div data-testid="tpl-order" />,
  orderReviewPageSpec: { pageKey: 'template--order-review' },
}));
jest.mock('./activityConfig', () => ({
  __esModule: true,
  default: () => <div data-testid="tpl-activity" />,
  activityConfigPageSpec: { pageKey: 'template--activity-config' },
}));

describe('gameOpsTemplates 注册表', () => {
  it('恰好五个条目，menuKey 与默认菜单前五类一一对应且顺序一致', () => {
    expect(gameOpsTemplates.map((entry) => entry.menuKey)).toEqual([...gameOpsDefaultMenuKeys]);
  });

  it('key 唯一且与 PageSpec pageKey / 路由段一致', () => {
    const keys = gameOpsTemplates.map((entry) => entry.key);
    expect(new Set(keys).size).toBe(keys.length);
    for (const entry of gameOpsTemplates) {
      expect(entry.pageSpec.pageKey).toBe(`template--${entry.key}`);
      expect(entry.title['zh-CN']).toBeTruthy();
      expect(entry.title['en-US']).toBeTruthy();
      expect(entry.component).toBeInstanceOf(Function);
    }
  });

  it('每个模板声明能力分类、函数绑定与能力说明', () => {
    const categoryKeys = gameOpsTemplateCategories.map((c) => c.key);
    for (const entry of gameOpsTemplates) {
      expect(entry.categories.length).toBeGreaterThan(0);
      for (const category of entry.categories) {
        expect(categoryKeys).toContain(category);
      }
      expect(entry.functions.length).toBeGreaterThan(0);
      for (const fn of entry.functions) {
        expect(fn.id).toBeTruthy();
        expect(fn.role).toBeTruthy();
      }
      expect(entry.capabilitiesNote['zh-CN']).toBeTruthy();
      expect(entry.capabilitiesNote['en-US']).toBeTruthy();
    }
    // the CRUD capability axis is fixed to create/edit/delete; the gap query stays in bounds
    expect(gameOpsTemplateCrudRoles).toEqual(['create', 'update', 'delete']);
    for (const entry of gameOpsTemplates) {
      const roles = templateFunctionRoles(entry);
      for (const missing of missingTemplateCrudRoles(entry)) {
        expect(roles).not.toContain(missing);
        expect(gameOpsTemplateCrudRoles).toContain(missing);
      }
    }
  });

  it('findGameOpsTemplate 命中/未命中', () => {
    expect(findGameOpsTemplate('ban-management')?.menuKey).toBe('ban');
    expect(findGameOpsTemplate('nope')).toBeUndefined();
  });

  it('templateKeyFromPath 提取路由段', () => {
    expect(templateKeyFromPath('/console/templates/order-review')).toBe('order-review');
    expect(templateKeyFromPath('/console/home')).toBe('');
  });
});

describe('Console/TemplateGameOps 壳', () => {
  beforeEach(() => {
    jest.clearAllMocks();
  });

  it.each([
    ['player-manage', 'tpl-player'],
    ['mail-compensation', 'tpl-mail'],
    ['ban-management', 'tpl-ban'],
    ['order-review', 'tpl-order'],
    ['activity-config', 'tpl-activity'],
  ])('渲染 %s 模板并携带示例数据横幅', (key, testId) => {
    mockPathname = `${gameOpsTemplateRoutePrefix}/${key}`;
    render(<TemplateGameOpsPage />);
    expect(screen.getByTestId(testId)).toBeInTheDocument();
    expect(screen.getByText(/默认菜单分类/)).toBeInTheDocument();
  });

  it('未知 key 兜底：不渲染模板，列出可用模板并可跳转', () => {
    mockPathname = '/console/templates/nope';
    render(<TemplateGameOpsPage />);
    expect(screen.queryByTestId('tpl-player')).not.toBeInTheDocument();
    expect(screen.getByText('ban-management')).toBeInTheDocument();
    fireEvent.click(screen.getByText('order-review'));
    expect(mockPush).toHaveBeenCalledWith('/console/templates/order-review');
  });

  it('兜底列表按四类能力分组，展示函数绑定与能力缺口提示', () => {
    mockPathname = '/console/templates/nope';
    render(<TemplateGameOpsPage />);

    // the four capability category titles all present (task monitoring carried by the mail and compensation templates)
    for (const category of gameOpsTemplateCategories) {
      expect(screen.getAllByText(new RegExp(category.label['zh-CN'])).length).toBeGreaterThan(0);
    }
    // function bindings display as tags, appearing once each in the player workbench and the order review
    expect(screen.getByText('player.list')).toBeInTheDocument();
    expect(screen.getByText('order.recredit')).toBeInTheDocument();
    // capability gaps get an explicit note (not provided: ... + the template capability description)
    expect(screen.getAllByText(/不提供：/).length).toBeGreaterThan(0);
    expect(screen.getByText(/不提供：create \/ update \/ delete/)).toBeInTheDocument();
  });

  it('示例数据重置入口恢复共享 store 初始状态', () => {
    mockPathname = `${gameOpsTemplateRoutePrefix}/player-manage`;
    gameOpsDemoRuntimeStore.players = [];
    gameOpsDemoRuntimeStore.opRecords = [];
    render(<TemplateGameOpsPage />);

    fireEvent.click(screen.getByRole('button', { name: '重置示例数据' }));

    expect(gameOpsDemoRuntimeStore.players).toHaveLength(26);
    expect(gameOpsDemoRuntimeStore.opRecords).toHaveLength(3);
  });
});
