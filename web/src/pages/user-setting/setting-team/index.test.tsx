import { fireEvent, render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router';
import TeamSettings from './index';

const mockInvite = jest.fn();
const mockRetry = jest.fn();
let mockOwner = false;
let mockSwitching = false;
let mockFailed = false;
let mockInviting = false;

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));
jest.mock('@/hooks/use-module-access', () => ({
  useModuleAccess: () => ({ tenantId: 'current', isOwner: mockOwner }),
}));
jest.mock('./hooks', () => ({
  useAddUser: () => ({
    showAddingTenantModal: mockInvite,
    addingTenantModalVisible: mockInviting,
    inviting: mockInviting,
  }),
  useCreateTeam: () => ({
    switchingTeam: mockSwitching,
    unswitchedTeam: mockFailed ? { tenantId: 'new', name: '研发组' } : null,
    retrySwitchTeam: mockRetry,
  }),
}));
jest.mock('@/components/page-frame', () => ({
  PageFrame: ({ children }: { children: React.ReactNode }) => children,
}));
jest.mock('@/components/spotlight', () => () => null);
jest.mock('@/components/ui/input', () => ({ SearchInput: () => null }));
jest.mock('@/routes', () => ({ Routes: { ApprovalCenter: '/approval' } }));
jest.mock('./tenant-table', () => () => <div data-testid="my-teams" />);
jest.mock('./user-table', () => () => <div data-testid="member-list" />);
jest.mock('./document-design-card', () => ({
  DocumentDesignCard: () => <div data-testid="design" />,
}));
jest.mock('./compile-defaults-card', () => ({
  CompileDefaultsCard: () => null,
}));
jest.mock('./create-team-modal', () => () => null);
// The dialog is told apart by what it is given, not by how it looks.
jest.mock('./add-user-modal', () => ({
  __esModule: true,
  default: ({ loading }: { loading?: boolean }) => (
    <div data-testid="invite-dialog" data-loading={String(loading)} />
  ),
}));
jest.mock('./module-access-matrix', () => ({
  ModuleAccessSettings: () => null,
}));

function showTeam() {
  render(
    <MemoryRouter>
      <TeamSettings />
    </MemoryRouter>,
  );
}

beforeEach(() => {
  jest.clearAllMocks();
  mockOwner = false;
  mockSwitching = false;
  mockFailed = false;
  mockInviting = false;
});

it('lets a member create a team without mounting the owner-only member list', () => {
  showTeam();
  expect(screen.getByTestId('create-team')).toBeEnabled();
  expect(screen.queryByTestId('design')).not.toBeInTheDocument();
  expect(screen.getByTestId('my-teams')).toBeInTheDocument();
  expect(screen.getByTestId('team-approval-center-link')).toBeInTheDocument();
  expect(screen.queryByTestId('member-list')).not.toBeInTheDocument();
  expect(screen.queryByText('setting.invite')).not.toBeInTheDocument();
});

it('keeps invitations available to the active owner', () => {
  mockOwner = true;
  showTeam();
  expect(screen.getByTestId('member-list')).toBeInTheDocument();
  expect(screen.getByTestId('design')).toBeInTheDocument();
  fireEvent.click(screen.getByText('setting.invite'));
  expect(mockInvite).toHaveBeenCalledTimes(1);
});

it('tells the invitation dialog that an invitation is on its way', () => {
  mockOwner = true;
  mockInviting = true;
  showTeam();
  expect(screen.getByTestId('invite-dialog')).toHaveAttribute(
    'data-loading',
    'true',
  );
});

it.each([true, false])(
  'never offers invites into the old team during a pending or failed switch (pending=%s)',
  (pending) => {
    mockOwner = true;
    mockSwitching = pending;
    mockFailed = !pending;
    showTeam();
    const invite = screen.queryByText('setting.invite');
    if (invite) fireEvent.click(invite);
    expect(mockInvite).not.toHaveBeenCalled();
    if (pending) {
      expect(screen.getByTestId('create-team')).toBeDisabled();
    } else {
      fireEvent.click(screen.getByText('setting.retrySwitchTeam'));
      expect(mockRetry).toHaveBeenCalledTimes(1);
    }
  },
);
