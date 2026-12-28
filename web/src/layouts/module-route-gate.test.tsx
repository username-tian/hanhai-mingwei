import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, render, screen, waitFor } from '@testing-library/react';
import { MemoryRouter } from 'react-router';
import { PermissionRefusedEvent } from '@/utils/server-error';
import { ModuleRouteGate } from './module-route-gate';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
  initReactI18next: { type: '3rdParty', init: () => {} },
}));

jest.mock('@/hooks/logic-hooks/navigate-hooks', () => ({
  useNavigatePage: () => ({ navigateToDefaultPage: () => () => {} }),
}));

const mockGetModuleAccess = jest.fn();
const mockUserInfo = jest.fn();
const mockListTenant = jest.fn();
const mockGetTenantInfo = jest.fn();
const mockReloadWorkspace = jest.fn();

jest.mock('@/services/sharing-service', () => ({
  __esModule: true,
  default: {
    getModuleAccess: (...args: unknown[]) => mockGetModuleAccess(...args),
  },
}));

jest.mock('@/services/user-service', () => ({
  __esModule: true,
  default: {
    userInfo: (...args: unknown[]) => mockUserInfo(...args),
    getTenantInfo: (...args: unknown[]) => mockGetTenantInfo(...args),
  },
  listTenant: (...args: unknown[]) => mockListTenant(...args),
}));

// Only the reload is held back: jsdom does not navigate.
jest.mock('@/utils/authorization-util', () => ({
  __esModule: true,
  ...jest.requireActual('@/utils/authorization-util'),
  reloadWorkspace: () => mockReloadWorkspace(),
}));

const OpenToMembers = { rules: {} };
const AdminsOnly = { rules: { dataset: ['admin'] } };

function renderGate() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <MemoryRouter initialEntries={['/datasets']}>
      <QueryClientProvider client={client}>
        <ModuleRouteGate>
          <div>dataset page</div>
        </ModuleRouteGate>
      </QueryClientProvider>
    </MemoryRouter>,
  );
}

describe('ModuleRouteGate', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    localStorage.clear();
    sessionStorage.clear();
    mockUserInfo.mockResolvedValue({
      data: { code: 0, data: { id: 'user-1', is_superuser: false } },
    });
    mockGetTenantInfo.mockResolvedValue({
      data: { code: 0, data: { tenant_id: 'team-1' } },
    });
    mockListTenant.mockResolvedValue({
      data: {
        code: 0,
        data: [{ tenant_id: 'team-1', role: 'normal' }],
      },
    });
    mockGetModuleAccess.mockResolvedValue({
      data: { code: 0, data: OpenToMembers },
    });
  });

  it('shows the page to a member the rules allow', async () => {
    renderGate();

    expect(await screen.findByText('dataset page')).toBeInTheDocument();
  });

  it('takes the page away once a refusal showed that the rules changed', async () => {
    renderGate();
    expect(await screen.findByText('dataset page')).toBeInTheDocument();

    await waitFor(() => expect(mockListTenant).toHaveBeenCalledTimes(1));
    mockGetModuleAccess.mockResolvedValue({
      data: { code: 0, data: AdminsOnly },
    });
    act(() => {
      window.dispatchEvent(new Event(PermissionRefusedEvent));
    });

    expect(await screen.findByTestId('module-access-denied')).toBeInTheDocument();
    expect(screen.queryByText('dataset page')).toBeNull();
    expect(mockUserInfo).toHaveBeenCalledTimes(2);
    expect(mockListTenant).toHaveBeenCalledTimes(2);
    expect(mockGetModuleAccess).toHaveBeenCalledTimes(2);
  });

  it('starts the workspace over, leaving nothing of the team, once the server moves the session out of it', async () => {
    localStorage.setItem('hanhai_mingwei_llm_list_cache', '{"data":{}}');
    localStorage.setItem('builtin-home-canvas-id', 'home-of-team-1');
    sessionStorage.setItem('hanhai-mingwei.workspace-location', '/team');
    renderGate();
    // The team of the session is known once the team list is asked for it.
    await waitFor(() => expect(mockListTenant).toHaveBeenCalledTimes(1));

    mockGetTenantInfo.mockResolvedValue({
      data: { code: 0, data: { tenant_id: 'user-1' } },
    });
    act(() => {
      window.dispatchEvent(new Event(PermissionRefusedEvent));
    });

    await waitFor(() => expect(mockReloadWorkspace).toHaveBeenCalledTimes(1));
    expect(localStorage.getItem('hanhai_mingwei_llm_list_cache')).toBeNull();
    expect(localStorage.getItem('builtin-home-canvas-id')).toBeNull();
    expect(
      sessionStorage.getItem('hanhai-mingwei.workspace-location'),
    ).toBeNull();
  });
});
