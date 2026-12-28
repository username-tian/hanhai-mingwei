import { act, renderHook, waitFor } from '@testing-library/react';
import { useCreateTeam } from './hooks';

const mockCreateTenant = jest.fn();
const mockSwitchTeam = jest.fn();

// Making the team and switching team are answered as the request hooks answer
// them; what is made of those answers is the hook under test.
jest.mock('@/hooks/use-user-setting-request', () => ({
  useCreateTenant: () => ({
    createTenant: (name: string) => mockCreateTenant(name),
    loading: false,
  }),
}));
jest.mock('@/layouts/components/app-sidebar/use-workspace-scope', () => ({
  useSwitchTeam: () => ({
    switchTeam: (tenantId: string) => mockSwitchTeam(tenantId),
    loading: false,
  }),
}));
jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

const newTeam = { tenant_id: 'team-new', role: 'owner', status: '1' };
const made = { made: true, team: newTeam };

beforeEach(() => {
  jest.clearAllMocks();
});

it('makes the team once and switches into it the way the account menu does', async () => {
  mockCreateTenant.mockResolvedValue(made);
  mockSwitchTeam.mockResolvedValue(true);
  const { result } = renderHook(() => useCreateTeam());

  act(() => {
    result.current.showCreatingTeamModal();
  });
  expect(result.current.creatingTeamModalVisible).toBe(true);

  await act(async () => {
    await result.current.handleCreateTeamOk('市场组');
  });

  expect(mockCreateTenant).toHaveBeenCalledTimes(1);
  expect(mockCreateTenant).toHaveBeenCalledWith('市场组');
  expect(result.current.creatingTeamModalVisible).toBe(false);
  expect(mockSwitchTeam).toHaveBeenCalledTimes(1);
  expect(mockSwitchTeam).toHaveBeenCalledWith('team-new');
  expect(result.current.unswitchedTeam).toBeNull();
});

it('a switch that did not happen stays with its team to be tried again', async () => {
  mockCreateTenant.mockResolvedValue(made);
  mockSwitchTeam.mockResolvedValue(false);
  const { result } = renderHook(() => useCreateTeam());

  await act(async () => {
    await result.current.handleCreateTeamOk('市场组');
  });

  expect(result.current.creatingTeamModalVisible).toBe(false);
  expect(result.current.unswitchedTeam).toEqual({
    tenantId: 'team-new',
    name: '市场组',
  });

  await act(async () => {
    result.current.retrySwitchTeam();
  });

  // Tried again, and only that: the team is not made a second time.
  await waitFor(() => expect(mockSwitchTeam).toHaveBeenCalledTimes(2));
  expect(mockSwitchTeam).toHaveBeenLastCalledWith('team-new');
  expect(mockCreateTenant).toHaveBeenCalledTimes(1);
  expect(result.current.unswitchedTeam).toEqual({
    tenantId: 'team-new',
    name: '市场组',
  });
});

it('a team that is switched into on trying again is no longer one to try for', async () => {
  mockCreateTenant.mockResolvedValue(made);
  mockSwitchTeam.mockResolvedValueOnce(false).mockResolvedValueOnce(true);
  const { result } = renderHook(() => useCreateTeam());

  await act(async () => {
    await result.current.handleCreateTeamOk('市场组');
  });
  await act(async () => {
    result.current.retrySwitchTeam();
  });

  expect(mockSwitchTeam).toHaveBeenCalledTimes(2);
  expect(mockCreateTenant).toHaveBeenCalledTimes(1);
  await waitFor(() => expect(result.current.unswitchedTeam).toBeNull());
});

it('a switch that is not answered at all stays with its team as well', async () => {
  mockCreateTenant.mockResolvedValue(made);
  mockSwitchTeam.mockRejectedValue(new Error('not answered'));
  const { result } = renderHook(() => useCreateTeam());

  await act(async () => {
    await result.current.handleCreateTeamOk('市场组');
  });

  expect(result.current.unswitchedTeam).toEqual({
    tenantId: 'team-new',
    name: '市场组',
  });
});

it('a name the server refuses leaves the form as it is, and nothing is switched', async () => {
  mockCreateTenant.mockResolvedValue({ made: false, answered: true });
  mockSwitchTeam.mockResolvedValue(true);
  const { result } = renderHook(() => useCreateTeam());

  act(() => {
    result.current.showCreatingTeamModal();
  });
  await act(async () => {
    await result.current.handleCreateTeamOk('市场组');
  });

  expect(result.current.creatingTeamModalVisible).toBe(true);
  expect(mockSwitchTeam).not.toHaveBeenCalled();
  expect(result.current.unswitchedTeam).toBeNull();
});

it('where the server was not reached the form closes, and nothing is switched', async () => {
  mockCreateTenant.mockResolvedValue({ made: false, answered: false });
  mockSwitchTeam.mockResolvedValue(true);
  const { result } = renderHook(() => useCreateTeam());

  act(() => {
    result.current.showCreatingTeamModal();
  });
  await act(async () => {
    await result.current.handleCreateTeamOk('市场组');
  });

  // The form is not left to be sent a second time.
  expect(result.current.creatingTeamModalVisible).toBe(false);
  expect(mockSwitchTeam).not.toHaveBeenCalled();
  expect(result.current.unswitchedTeam).toBeNull();
});
