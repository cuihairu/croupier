/** Console/TemplatePlayerManage: the player-management
 * CRUD template preview page.
 *
 * The page itself is a pure shell (it renders the
 * built-in demo template and triggers no real function
 * calls), the template component is heavyweight with
 * behavior of its own (covered by its own tests), so
 * this suite mocks it and verifies the shell's mounting
 * and pass-through. */
import { render, screen } from '@testing-library/react';
import PlayerManageTemplate from '@/components/PageRenderer/templates/playerManage';
import TemplatePlayerManagePage from './TemplatePlayerManage';

jest.mock('@/components/PageRenderer/templates/playerManage', () => ({
  __esModule: true,
  default: jest.fn(() => <div data-testid="player-manage-template" />),
}));

const mockedTemplate = jest.mocked(PlayerManageTemplate);

describe('Console/TemplatePlayerManage', () => {
  beforeEach(() => {
    jest.clearAllMocks();
  });

  it('挂载即渲染玩家管理模板（无 props）', () => {
    render(<TemplatePlayerManagePage />);

    expect(screen.getByTestId('player-manage-template')).toBeInTheDocument();
    expect(mockedTemplate).toHaveBeenCalledTimes(1);
    expect(mockedTemplate.mock.calls[0][0]).toEqual({});
  });
});
