import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, renderHook, waitFor } from '@testing-library/react';
import {
  useAddTenantUser,
  useAgreeTenant,
  useCreateTenant,
  useDeleteLangfuseConfig,
  useDeleteTenantUser,
  useFetchTenantInfo,
  useListTenant,
  useRemoveSystemToken,
} from './use-user-setting-request';

const mockGetTenantInfo = jest.fn();
const mockDeleteLangfuseConfig = jest.fn();
const mockRemoveToken = jest.fn();
const mockDeleteTenantUser = jest.fn();
const mockAgreeTenant = jest.fn();
const mockAddTenantUser = jest.fn();
const mockCreateTenant = jest.fn();
const mockListTenant = jest.fn();
const mockSuccess = jest.fn();
const mockWarning = jest.fn();
const mockError = jest.fn();

jest.mock('@/services/user-service', () => ({
  __esModule: true,
  default: {
    deleteLangfuseConfig: () => mockDeleteLangfuseConfig(),
    removeToken: (...args: unknown[]) => mockRemoveToken(...args),
    userInfo: async () => ({ data: { code: 0, data: { id: 'user-1' } } }),
    getTenantInfo: () => mockGetTenantInfo(),
  },
  deleteTenantUser: (...args: unknown[]) => mockDeleteTenantUser(...args),
  agreeTenant: (...args: unknown[]) => mockAgreeTenant(...args),
  addTenantUser: (...args: unknown[]) => mockAddTenantUser(...args),
  createTenant: (...args: unknown[]) => mockCreateTenant(...args),
  listTenant: (...args: unknown[]) => mockListTenant(...args),
}));
jest.mock('@/services/knowledge-service', () => ({
  __esModule: true,
  default: {},
}));
jest.mock('./use-llm-request', () => ({
  useFetchDefaultModelDictionary: jest.fn(),
}));
jest.mock('@/locales/config', () => ({
  DEFAULT_LANGUAGE_CODE: 'en',
  supportedLanguages: [],
}));
jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));
jest.mock('@/components/ui/message', () => ({
  __esModule: true,
  default: {
    success: (value: string) => mockSuccess(value),
    warning: (value: string) => mockWarning(value),
    error: (value: string) => mockError(value),
  },
}));

function createWrapper() {
  const queryClient = new QueryClient({
    defaultOptions: {
      queries: { retry: false },
      mutations: { retry: false },
    },
  });
  return function Wrapper({ children }: { children?: any }) {
    return (
      <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    );
  };
}

beforeEach(() => {
  jest.clearAllMocks();
  mockGetTenantInfo.mockResolvedValue({
    data: { code: 0, data: { tenant_id: 'tenant-1' } },
  });
});

it('exposes tenant query settlement and supports imperative refresh', async () => {
  mockGetTenantInfo
    .mockResolvedValueOnce({
      data: { code: 0, data: { tenant_id: 'tenant-1' } },
    })
    .mockResolvedValueOnce({
      data: { code: 0, data: { tenant_id: 'tenant-2' } },
    });
  const { result } = renderHook(() => useFetchTenantInfo(), {
    wrapper: createWrapper(),
  });

  expect(result.current.isFetched).toBe(false);
  await waitFor(() => expect(result.current.isFetched).toBe(true));
  expect(result.current.data.tenant_id).toBe('tenant-1');

  let refreshedTenantId: string | undefined;
  await act(async () => {
    const refreshed = await result.current.refetch();
    refreshedTenantId = refreshed.data?.tenant_id;
  });
  expect(refreshedTenantId).toBe('tenant-2');
  expect(mockGetTenantInfo).toHaveBeenCalledTimes(2);
  await waitFor(() => expect(result.current.data.tenant_id).toBe('tenant-2'));
});

it('exposes a failed tenant refresh while retaining the last tenant', async () => {
  mockGetTenantInfo
    .mockResolvedValueOnce({
      data: { code: 0, data: { tenant_id: 'tenant-1' } },
    })
    .mockRejectedValueOnce(new Error('tenant refresh failed'));
  const { result } = renderHook(() => useFetchTenantInfo(), {
    wrapper: createWrapper(),
  });

  await waitFor(() => expect(result.current.isFetched).toBe(true));
  expect(result.current.data.tenant_id).toBe('tenant-1');
  expect(result.current.isError).toBe(false);

  await act(async () => {
    const refreshed = await result.current.refetch();
    expect(refreshed.isError).toBe(true);
  });

  await waitFor(() => expect(result.current.isError).toBe(true));
  expect(result.current.isFetched).toBe(true);
  expect(result.current.data.tenant_id).toBe('tenant-1');
});

it.each(['success', 'Have not record any Langfuse keys.'])(
  'handles Langfuse deletion without data: %s',
  async (message) => {
    mockDeleteLangfuseConfig.mockResolvedValue({
      data: { code: 0, message },
    });
    const { result } = renderHook(() => useDeleteLangfuseConfig(), {
      wrapper: createWrapper(),
    });

    await act(async () => {
      expect(await result.current.deleteLangfuseConfig()).toBe(0);
    });

    expect(mockSuccess).toHaveBeenCalledWith('message.deleted');
    expect(mockWarning).not.toHaveBeenCalled();
  },
);

it.each([0, 102])(
  'uses code %s for acknowledgments without data',
  async (code) => {
    const response = {
      data: { code, message: code === 0 ? 'success' : 'failed' },
    };
    mockRemoveToken.mockResolvedValue(response);
    mockDeleteTenantUser.mockResolvedValue(response);
    mockAgreeTenant.mockResolvedValue(response);
    const { result } = renderHook(
      () => ({
        tokens: useRemoveSystemToken(),
        members: useDeleteTenantUser(),
        invites: useAgreeTenant(),
      }),
      { wrapper: createWrapper() },
    );

    await act(async () => {
      expect(await result.current.tokens.removeToken('token-1')).toBe(code);
      expect(
        await result.current.members.deleteTenantUser({
          userId: 'user-1',
          tenantId: 'tenant-1',
        }),
      ).toBe(code);
      expect(await result.current.invites.agreeTenant('tenant-1')).toBe(code);
    });

    expect(mockRemoveToken).toHaveBeenCalledWith({}, 'token-1');
    expect(mockDeleteTenantUser).toHaveBeenCalledWith({
      tenantId: 'tenant-1',
      userId: 'user-1',
    });
    expect(mockAgreeTenant).toHaveBeenCalledWith('tenant-1');
  },
);

const newTeam = { tenant_id: 'team-new', role: 'owner', status: '1' };

it('makes a team of the caller under the name sent and answers with it', async () => {
  mockCreateTenant.mockResolvedValue({ data: { code: 0, data: newTeam } });
  const { result } = renderHook(() => useCreateTenant(), {
    wrapper: createWrapper(),
  });

  let made: unknown;
  await act(async () => {
    made = await result.current.createTenant('市场组');
  });

  expect(mockCreateTenant).toHaveBeenCalledWith('市场组');
  expect(made).toEqual({ made: true, team: newTeam });
  expect(mockSuccess).toHaveBeenCalledWith('message.created');
  expect(mockError).not.toHaveBeenCalled();
});

it('a team the server refuses was not made, and nothing more is said of it', async () => {
  mockCreateTenant.mockResolvedValue({
    data: { code: 101, message: 'Invalid argument' },
  });
  const { result } = renderHook(() => useCreateTenant(), {
    wrapper: createWrapper(),
  });

  let made: unknown;
  await act(async () => {
    made = await result.current.createTenant('市场组');
  });

  expect(made).toEqual({ made: false, answered: true });
  // The refusal is the request layer's to tell.
  expect(mockSuccess).not.toHaveBeenCalled();
  expect(mockError).not.toHaveBeenCalled();
});

it('where the server was not reached nobody knows whether the team was made, and it is said so', async () => {
  mockCreateTenant.mockResolvedValue({ data: { code: 1999 } });
  const { result } = renderHook(() => useCreateTenant(), {
    wrapper: createWrapper(),
  });

  let made: unknown;
  await act(async () => {
    made = await result.current.createTenant('市场组');
  });

  expect(made).toEqual({ made: false, answered: false });
  expect(mockError).toHaveBeenCalledWith('setting.createTeamUnanswered');
  expect(mockSuccess).not.toHaveBeenCalled();
});

it('shows a team that was made in the lists at once, and nothing when it was refused', async () => {
  mockListTenant.mockResolvedValue({ data: { code: 0, data: [] } });
  const { result } = renderHook(
    () => ({ teams: useListTenant(), maker: useCreateTenant() }),
    { wrapper: createWrapper() },
  );
  // The list is read once the team of the session is known.
  await waitFor(() => expect(mockListTenant).toHaveBeenCalledTimes(1));

  mockCreateTenant.mockResolvedValue({ data: { code: 102, message: 'name' } });
  await act(async () => {
    await result.current.maker.createTenant('市场组');
  });
  expect(mockListTenant).toHaveBeenCalledTimes(1);

  mockCreateTenant.mockResolvedValue({ data: { code: 0, data: newTeam } });
  await act(async () => {
    await result.current.maker.createTenant('市场组');
  });
  // The list is read again, whichever team it is read in.
  await waitFor(() => expect(mockListTenant).toHaveBeenCalledTimes(2));
});

it('where the server was not reached the list is read again: the team may have been made', async () => {
  mockListTenant.mockResolvedValue({ data: { code: 0, data: [] } });
  const { result } = renderHook(
    () => ({ teams: useListTenant(), maker: useCreateTenant() }),
    { wrapper: createWrapper() },
  );
  await waitFor(() => expect(mockListTenant).toHaveBeenCalledTimes(1));

  mockCreateTenant.mockResolvedValue({ data: { code: 1999 } });
  await act(async () => {
    await result.current.maker.createTenant('市场组');
  });

  await waitFor(() => expect(mockListTenant).toHaveBeenCalledTimes(2));
});

it('invites into the team of the session, which is the team last switched into', async () => {
  mockGetTenantInfo.mockResolvedValue({
    data: { code: 0, data: { tenant_id: 'team-new' } },
  });
  mockAddTenantUser.mockResolvedValue({ data: { code: 0 } });
  const { result } = renderHook(
    () => ({ team: useFetchTenantInfo(), add: useAddTenantUser() }),
    { wrapper: createWrapper() },
  );
  await waitFor(() =>
    expect(result.current.team.data.tenant_id).toBe('team-new'),
  );

  let code: unknown;
  await act(async () => {
    code = await result.current.add.addTenantUser('member@example.com');
  });

  expect(mockAddTenantUser).toHaveBeenCalledWith(
    'team-new',
    'member@example.com',
  );
  expect(code).toBe(0);
});
