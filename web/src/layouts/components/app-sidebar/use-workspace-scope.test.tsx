import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, renderHook } from '@testing-library/react';
import { Authorization } from '@/constants/authorization';
import {
  useActiveTeamGuard,
  useSessionScopeSync,
  useSwitchTeam,
} from './use-workspace-scope';

const mockSwitchTenant = jest.fn();
const mockSetAuthorization = jest.fn();
const mockReloadWorkspace = jest.fn();
const mockAbortPendingRequests = jest.fn();
const mockClearLlmCache = jest.fn();
const mockForgetBuiltinCanvasIds = jest.fn();
const mockForgetConversationKbIds = jest.fn();
const mockForgetWorkspaceLocation = jest.fn();
let mockTenantId: string | undefined;

jest.mock('@/hooks/use-user-setting-request', () => ({
  useFetchTenantInfo: () => ({ data: { tenant_id: mockTenantId } }),
}));

jest.mock('@/services/user-service', () => ({
  switchTenant: (...args: unknown[]) => mockSwitchTenant(...args),
}));

jest.mock('@/utils/authorization-util', () => ({
  __esModule: true,
  default: {
    setAuthorization: (...args: unknown[]) => mockSetAuthorization(...args),
  },
  reloadWorkspace: () => mockReloadWorkspace(),
}));

jest.mock('@/utils/next-request', () => ({
  abortPendingRequests: () => mockAbortPendingRequests(),
}));

jest.mock('@/utils/llm-cache', () => ({
  clearLlmCache: () => mockClearLlmCache(),
}));

jest.mock('@/utils/admin-console', () => ({
  forgetWorkspaceLocation: () => mockForgetWorkspaceLocation(),
}));

jest.mock('@/utils/conversation-kb-ids', () => ({
  forgetConversationKbIds: () => mockForgetConversationKbIds(),
}));

jest.mock('./navigation', () => ({
  forgetBuiltinCanvasIds: () => mockForgetBuiltinCanvasIds(),
}));

// The answer of the switch: its code, and the session the server signed for
// the team in the Authorization header, the way a login answers.
const answeredWith = (code: number, session?: string) => ({
  data: { code },
  response: { headers: { get: () => session ?? null } },
});

const storedByAnotherTab = (key: string | null, newValue: string | null) =>
  new StorageEvent('storage', { key, newValue });

// What leaving a workspace does besides starting the application over.
const expectWorkspaceLeft = () => {
  expect(mockAbortPendingRequests).toHaveBeenCalledTimes(1);
  expect(mockClearLlmCache).toHaveBeenCalledTimes(1);
  expect(mockForgetBuiltinCanvasIds).toHaveBeenCalledTimes(1);
  expect(mockForgetConversationKbIds).toHaveBeenCalledTimes(1);
  expect(mockForgetWorkspaceLocation).toHaveBeenCalledTimes(1);
  expect(mockReloadWorkspace).toHaveBeenCalledTimes(1);
};

// Nothing of the workspace is touched: no session stored, nothing cancelled
// or forgotten, no reload.
const expectWorkspaceUntouched = () => {
  expect(mockSetAuthorization).not.toHaveBeenCalled();
  expect(mockAbortPendingRequests).not.toHaveBeenCalled();
  expect(mockClearLlmCache).not.toHaveBeenCalled();
  expect(mockForgetBuiltinCanvasIds).not.toHaveBeenCalled();
  expect(mockForgetConversationKbIds).not.toHaveBeenCalled();
  expect(mockForgetWorkspaceLocation).not.toHaveBeenCalled();
  expect(mockReloadWorkspace).not.toHaveBeenCalled();
};

function renderSwitch() {
  const queryClient = new QueryClient({
    defaultOptions: { mutations: { retry: false } },
  });
  const cancelQueries = jest.spyOn(queryClient, 'cancelQueries');
  const clear = jest.spyOn(queryClient, 'clear');
  // Typed by renderHook: a type imported into a file that calls jest.mock
  // breaks the transform.
  const { result } = renderHook(() => useSwitchTeam(), {
    wrapper: ({ children }) => (
      <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    ),
  });
  return { result, cancelQueries, clear };
}

// What the request layer answers with when the server cannot be reached.
const unanswered = () => ({ data: { code: 1999 } });

describe('useSwitchTeam', () => {
  beforeEach(() => {
    jest.clearAllMocks();
  });

  it('takes the answered session, leaves the workspace and starts over', async () => {
    mockSwitchTenant.mockResolvedValue(answeredWith(0, 'v2.signed-for-team-b'));
    const { result, cancelQueries, clear } = renderSwitch();

    await act(async () => {
      await expect(result.current.switchTeam('team-b')).resolves.toBe(true);
    });

    expect(mockSwitchTenant).toHaveBeenCalledWith('team-b');
    expect(mockSetAuthorization).toHaveBeenCalledWith('v2.signed-for-team-b');
    expect(cancelQueries).toHaveBeenCalledTimes(1);
    expect(clear).toHaveBeenCalledTimes(1);
    expectWorkspaceLeft();
  });

  it('keeps the workspace as it is when the server refuses the team', async () => {
    mockSwitchTenant.mockResolvedValue(answeredWith(403));
    const { result, cancelQueries, clear } = renderSwitch();

    await act(async () => {
      await expect(result.current.switchTeam('team-c')).resolves.toBe(false);
    });

    expectWorkspaceUntouched();
    expect(cancelQueries).not.toHaveBeenCalled();
    expect(clear).not.toHaveBeenCalled();
  });

  it('keeps the workspace as it is when the answer carries no session', async () => {
    mockSwitchTenant.mockResolvedValue(answeredWith(0));
    const { result, cancelQueries, clear } = renderSwitch();

    await act(async () => {
      await expect(result.current.switchTeam('team-b')).resolves.toBe(false);
    });

    expectWorkspaceUntouched();
    expect(cancelQueries).not.toHaveBeenCalled();
    expect(clear).not.toHaveBeenCalled();
  });

  it('says the switch did not happen when the server was not reached', async () => {
    mockSwitchTenant.mockResolvedValue(unanswered());
    const { result, cancelQueries, clear } = renderSwitch();

    await act(async () => {
      await expect(result.current.switchTeam('team-b')).resolves.toBe(false);
    });

    expectWorkspaceUntouched();
    expect(cancelQueries).not.toHaveBeenCalled();
    expect(clear).not.toHaveBeenCalled();
  });
});

describe('useActiveTeamGuard', () => {
  beforeEach(() => {
    jest.clearAllMocks();
  });

  it('keeps the page while the session stays in the team it started in', () => {
    mockTenantId = 'team-a';
    const { rerender } = renderHook(() => useActiveTeamGuard());
    rerender();
    rerender();

    expectWorkspaceUntouched();
  });

  it('takes the first team the server names as the one of the session', () => {
    mockTenantId = undefined;
    const { rerender } = renderHook(() => useActiveTeamGuard());
    rerender();

    mockTenantId = 'team-a';
    rerender();

    expectWorkspaceUntouched();
  });

  it('leaves the team the server moved the session out of', () => {
    mockTenantId = 'team-a';
    const { rerender } = renderHook(() => useActiveTeamGuard());

    mockTenantId = 'user-1';
    rerender();

    expectWorkspaceLeft();
    // The session is the server's to change; this tab only follows it.
    expect(mockSetAuthorization).not.toHaveBeenCalled();
  });
});

describe('useSessionScopeSync', () => {
  beforeEach(() => {
    jest.clearAllMocks();
  });

  it('leaves the workspace when another tab stored another session', () => {
    renderHook(() => useSessionScopeSync());

    act(() => {
      window.dispatchEvent(
        storedByAnotherTab(Authorization, 'v2.another-session'),
      );
    });

    expectWorkspaceLeft();
    expect(mockSetAuthorization).not.toHaveBeenCalled();
  });

  it('ignores other stored values and a session removed by a logout', () => {
    renderHook(() => useSessionScopeSync());

    act(() => {
      window.dispatchEvent(storedByAnotherTab('lng', 'en'));
      window.dispatchEvent(storedByAnotherTab(Authorization, null));
    });

    expectWorkspaceUntouched();
  });

  it('stops listening once unmounted', () => {
    const { unmount } = renderHook(() => useSessionScopeSync());
    unmount();

    act(() => {
      window.dispatchEvent(
        storedByAnotherTab(Authorization, 'v2.another-session'),
      );
    });

    expectWorkspaceUntouched();
  });
});
