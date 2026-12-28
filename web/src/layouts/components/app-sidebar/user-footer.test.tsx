import { fireEvent, render, screen } from '@testing-library/react';
import { TenantMembershipStatus } from '@/constants/setting';
import { readWorkspaceLocation } from '@/utils/admin-console';
import { MemoryRouter } from 'react-router';
import { UserFooter } from './user-footer';

const mockTogglePrimarySidebar = jest.fn();
const mockSwitchTeam = jest.fn();
// A team as the team list gives it, reduced to what the footer reads. The
// shape is written out: a type imported into a file that calls jest.mock
// breaks the transform.
type ListedTeam = {
  tenant_id: string;
  nickname: string;
  status: string;
  public?: boolean;
};
let mockPrimarySidebarCollapsed = false;
let mockExposeApi = true;
let mockModelRole = 'owner';
let mockModelAccess = true;
let mockSystemAdmin = false;
let mockExposeApiLoading = false;
let mockTenantId: string | undefined;
let mockTenantData: ListedTeam[] = [];

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('@/components/hanhai-mingwei-avatar', () => ({
  HanhaiMingweiAvatar: () => <div data-testid="user-avatar" />,
}));

jest.mock('@/ee/hooks/use-private-llm-request', () => ({
  useFetchExposeApi: () => ({
    data: mockExposeApi,
    loading: mockExposeApiLoading,
  }),
}));

jest.mock('@/ee/layouts/components/header-enterprise', () => ({
  EnterpriseHeaderPlanBadge: () => null,
  EnterpriseHeaderTicketsLink: () => null,
  EnterpriseHeaderUpgradeBadge: () => (
    <span data-testid="upgrade-badge">Upgrade</span>
  ),
  EnterpriseSidebarTenantSwitcher: () => null,
}));

jest.mock('@/hooks/use-login-request', () => ({
  useLogout: () => ({ logout: jest.fn() }),
}));

jest.mock('@/hooks/use-user-setting-request', () => ({
  useFetchUserInfo: () => ({
    data: {
      avatar: '',
      nickname: 'Test user',
      email: 'user@example.com',
      id: 'user-1',
      is_superuser: mockSystemAdmin,
    },
  }),
  useFetchTenantInfo: () => ({ data: { tenant_id: mockTenantId } }),
  useListTenant: () => ({ data: mockTenantData }),
}));

jest.mock('./use-workspace-scope', () => ({
  useSwitchTeam: () => ({ switchTeam: mockSwitchTeam, loading: false }),
}));

jest.mock('./use-sidebar-collapse', () => ({
  useSidebarCollapse: () => ({
    collapsed: mockPrimarySidebarCollapsed,
    toggleCollapsed: mockTogglePrimarySidebar,
  }),
}));

jest.mock('./help-menu', () => ({
  HelpMenu: () => <button aria-label="header.help" data-testid="help-menu" />,
}));

jest.mock('@/hooks/use-module-access', () => ({
  useModuleAccess: () => ({
    settled: true,
    role: mockModelRole,
    canUse: () => mockModelAccess,
  }),
}));

jest.mock('./theme-options', () => ({
  ThemeOptions: () => <div data-testid="theme-options" />,
}));

jest.mock('../bell-button', () => ({
  BellButton: () => <button data-testid="invitation-bell" />,
}));

const Team = (
  tenantId: string,
  nickname: string,
  status = TenantMembershipStatus.Joined,
) => ({
  tenant_id: tenantId,
  nickname,
  email: `${tenantId}@example.com`,
  status,
});

function openAccountMenu() {
  fireEvent.keyDown(screen.getByTestId('settings-entrypoint'), {
    key: 'ArrowDown',
  });
}

function renderUserFooter() {
  return render(
    <MemoryRouter>
      <UserFooter />
    </MemoryRouter>,
  );
}

describe('UserFooter', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    mockPrimarySidebarCollapsed = false;
    mockExposeApi = true;
    mockModelRole = 'owner';
    mockModelAccess = true;
    mockSystemAdmin = false;
    mockExposeApiLoading = false;
    mockTenantId = undefined;
    mockTenantData = [];
  });

  it('admin console entry uses the same layout as other account actions', () => {
    mockSystemAdmin = true;
    renderUserFooter();
    fireEvent.keyDown(screen.getByTestId('settings-entrypoint'), { key: 'ArrowDown' });
    const profile = screen.getByRole('menuitem', { name: 'setting.profile' });
    const admin = screen.getByTestId('admin-console-entry');
    expect(admin.className).toBe(profile.className);
    expect(admin).toHaveAttribute('href', '/admin/services');
    expect(admin).not.toHaveClass('justify-between');
  });

  it('ordinary users never see a management console entry', () => {
    renderUserFooter();
    fireEvent.keyDown(screen.getByTestId('settings-entrypoint'), { key: 'ArrowDown' });
    expect(screen.queryByTestId('admin-console-entry')).not.toBeInTheDocument();
  });

  it('remembers the page the console is opened from', () => {
    mockSystemAdmin = true;
    sessionStorage.clear();
    render(
      <MemoryRouter initialEntries={['/dataset/dataset/kb-1?own=1']}>
        <UserFooter />
      </MemoryRouter>,
    );
    fireEvent.keyDown(screen.getByTestId('settings-entrypoint'), { key: 'ArrowDown' });

    fireEvent.click(screen.getByTestId('admin-console-entry'));

    expect(readWorkspaceLocation()).toBe('/dataset/dataset/kb-1?own=1');
  });

  it('collapses the primary sidebar from the bottom bar', () => {
    renderUserFooter();

    fireEvent.click(
      screen.getByRole('button', { name: 'sidebar.collapseSidebar' }),
    );

    expect(mockTogglePrimarySidebar).toHaveBeenCalledTimes(1);
    expect(screen.getByTestId('help-menu')).toBeInTheDocument();
    expect(screen.getByTestId('upgrade-badge')).toBeInTheDocument();
  });

  it('keeps account actions and theme separate from the help menu', () => {
    renderUserFooter();

    fireEvent.keyDown(screen.getByTestId('settings-entrypoint'), {
      key: 'ArrowDown',
    });

    expect(
      screen.getByRole('menuitem', { name: 'setting.profile' }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('menuitem', { name: 'setting.api' }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('menuitem', { name: 'setting.logout' }),
    ).toBeInTheDocument();
    expect(screen.getByTestId('theme-options')).toBeInTheDocument();
    expect(screen.queryByText('sidebar.language')).not.toBeInTheDocument();
    expect(screen.queryByText('header.github')).not.toBeInTheDocument();
    expect(screen.queryByText('header.discord')).not.toBeInTheDocument();
    expect(screen.queryByText('sidebar.version')).not.toBeInTheDocument();
  });

  it.each([
    { exposeApi: false, loading: false },
    { exposeApi: true, loading: true },
  ])(
    'hides the API item with exposure $exposureApi and loading $loading',
    ({ exposeApi, loading }) => {
      mockExposeApi = exposeApi;
      mockExposeApiLoading = loading;
      renderUserFooter();

      fireEvent.keyDown(screen.getByTestId('settings-entrypoint'), {
        key: 'ArrowDown',
      });

      expect(
        screen.getByRole('menuitem', { name: 'setting.profile' }),
      ).toBeInTheDocument();
      expect(
        screen.queryByRole('menuitem', { name: 'setting.api' }),
      ).not.toBeInTheDocument();
    },
  );
  it('places the invitation bell between the avatar and help when collapsed', () => {
    mockPrimarySidebarCollapsed = true;
    mockTenantData = [Team('team-x', 'Team X', TenantMembershipStatus.Invited)];
    renderUserFooter();

    const avatarButton = screen.getByTestId('settings-entrypoint');
    const bellButton = screen.getByTestId('invitation-bell');
    const helpButton = screen.getByTestId('help-menu');

    expect(bellButton.parentElement).toHaveClass('md:flex-col');
    expect(
      avatarButton.compareDocumentPosition(bellButton) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    expect(
      bellButton.compareDocumentPosition(helpButton) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
  });

  it('expands from the bottom bar and hides Upgrade when collapsed', () => {
    mockPrimarySidebarCollapsed = true;
    renderUserFooter();

    fireEvent.click(
      screen.getByRole('button', { name: 'sidebar.expandSidebar' }),
    );

    expect(mockTogglePrimarySidebar).toHaveBeenCalledTimes(1);
    expect(
      screen.queryByRole('button', { name: 'sidebar.collapseSidebar' }),
    ).not.toBeInTheDocument();
    expect(screen.getByTestId('settings-entrypoint')).toBeInTheDocument();
    expect(screen.getByTestId('upgrade-badge').parentElement).toHaveClass(
      'hidden',
    );
  });

  it.each([
    ['owner', true, true],
    ['admin', true, true],
    ['normal', true, false],
    ['owner', false, false],
  ])('offers model settings only to authorized %s role', (role, allowed, visible) => {
    mockModelRole = role;
    mockModelAccess = allowed;
    renderUserFooter();
    fireEvent.keyDown(screen.getByTestId('settings-entrypoint'), { key: 'ArrowDown' });
    const entry = screen.queryByTestId('model-settings-menu-item');
    if (visible) expect(entry).toHaveAttribute('href', '/integrations/model');
    else expect(entry).not.toBeInTheDocument();
  });

  it('offers no team to switch to while the user has only their own workspace', () => {
    mockTenantId = 'user-1';
    mockTenantData = [Team('user-1', 'Test user')];
    renderUserFooter();
    openAccountMenu();

    expect(screen.queryByText('setting.switchTeam')).not.toBeInTheDocument();
    expect(screen.queryByTestId('active-team-name')).not.toBeInTheDocument();
  });

  it('lists the personal workspace and the joined teams, marking the one in use', () => {
    mockTenantId = 'team-a';
    mockTenantData = [
      Team('user-1', 'Test user'),
      Team('team-a', 'Team A'),
      Team('team-b', 'Team B', TenantMembershipStatus.Invited),
    ];
    renderUserFooter();
    openAccountMenu();

    const personal = screen.getByRole('menuitemradio', {
      name: 'setting.personalWorkspace',
    });
    expect(
      screen.getByRole('menuitemradio', { name: 'Team A' }),
    ).toHaveAttribute('aria-checked', 'true');
    expect(personal).toHaveAttribute('aria-checked', 'false');
    expect(screen.queryByTestId('team-switch-team-b')).not.toBeInTheDocument();
  });

  it('switches to the team picked from the menu', () => {
    mockTenantId = 'user-1';
    mockTenantData = [Team('user-1', 'Test user'), Team('team-a', 'Team A')];
    renderUserFooter();
    openAccountMenu();

    fireEvent.click(screen.getByTestId('team-switch-team-a'));

    expect(mockSwitchTeam).toHaveBeenCalledWith('team-a');
  });

  it('names the team the session works in, and nothing in the personal workspace', () => {
    mockTenantData = [Team('user-1', 'Test user'), Team('team-a', 'Team A')];
    mockTenantId = 'team-a';
    const { unmount } = renderUserFooter();
    expect(screen.getByTestId('active-team-name')).toHaveTextContent('Team A');
    unmount();

    mockTenantId = 'user-1';
    renderUserFooter();
    expect(screen.queryByTestId('active-team-name')).not.toBeInTheDocument();
  });

  it('names the public team by what it is, not by who owns it', () => {
    mockTenantData = [
      Team('user-1', 'Test user'),
      { ...Team('admin-1', 'Admin'), public: true },
    ];
    mockTenantId = 'admin-1';
    renderUserFooter();

    expect(screen.getByTestId('active-team-name')).toHaveTextContent(
      'setting.publicTeam',
    );
  });
});
