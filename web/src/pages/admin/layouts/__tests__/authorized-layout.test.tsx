import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
} from '@testing-library/react';
import { MemoryRouter, Route, Routes, useLocation } from 'react-router';
import { AdminAuthorization, Authorization } from '@/constants/authorization';
import { AdminConsoleRefusedEvent } from '@/utils/admin-console';
import AuthorizedLayout from '../authorized-layout';
import { CurrentUserInfoContext } from '../root-layout';

const mockInfo = jest.fn();

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('@/components/ui/message', () => ({
  __esModule: true,
  default: {
    info: (text: string) => mockInfo(text),
  },
}));

const ConsoleUser = { avatar: '', name: 'Admin', email: 'admin@example.com' };
const grantsTheRole = () =>
  Promise.resolve({ ok: true, json: () => Promise.resolve({ code: 0 }) });
const refusesTheRole = () =>
  Promise.resolve({ ok: false, json: () => Promise.resolve({ code: 403 }) });
const savedFetch = window.fetch;

function CurrentPage() {
  const { pathname } = useLocation();
  return <div data-testid="current-page">{pathname}</div>;
}

function renderConsole(answerWith: () => ReturnType<typeof grantsTheRole>) {
  window.fetch = jest.fn(() => answerWith()) as unknown as typeof fetch;
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <MemoryRouter initialEntries={['/admin/users']}>
      <QueryClientProvider client={client}>
        <CurrentUserInfoContext.Provider
          value={[{ userInfo: ConsoleUser, source: 'localStorage' }, jest.fn()]}
        >
          <Routes>
            <Route path="/" element={<CurrentPage />} />
            <Route path="/login-next" element={<CurrentPage />} />
            <Route path="/admin/users" element={<AuthorizedLayout />} />
          </Routes>
        </CurrentUserInfoContext.Provider>
      </QueryClientProvider>
    </MemoryRouter>,
  );
}

describe('AdminAuthorizedLayout', () => {
  beforeEach(() => {
    mockInfo.mockReset();
    localStorage.clear();
    localStorage.setItem(Authorization, 'Bearer workspace-token');
    localStorage.setItem(AdminAuthorization, 'Bearer console-token');
  });

  afterEach(() => {
    window.fetch = savedFetch;
  });

  it('returns a workspace user who lost the role, and keeps that session', async () => {
    renderConsole(refusesTheRole);

    expect(await screen.findByTestId('current-page')).toHaveTextContent('/');
    expect(mockInfo).toHaveBeenCalledWith('admin.consoleAccessLost');
    expect(localStorage.getItem(Authorization)).toBe('Bearer workspace-token');
    expect(localStorage.getItem(AdminAuthorization)).toBeNull();
  });

  it('returns to the workspace when a request is refused while the console is open', async () => {
    let answerWith = grantsTheRole;
    renderConsole(() => answerWith());
    await waitFor(() => expect(window.fetch).toHaveBeenCalledTimes(1));
    expect(screen.queryByTestId('current-page')).toBeNull();

    answerWith = refusesTheRole;
    act(() => {
      window.dispatchEvent(new Event(AdminConsoleRefusedEvent));
    });

    expect(await screen.findByTestId('current-page')).toHaveTextContent('/');
    expect(mockInfo).toHaveBeenCalledTimes(1);
    expect(localStorage.getItem(Authorization)).toBe('Bearer workspace-token');
  });

  it.each(['network', 'server'])(
    'retains login but hides the console on a %s error until retry',
    async (reason) => {
      let available = true;
      renderConsole(() => {
        if (available) return grantsTheRole();
        if (reason === 'network') return Promise.reject(new Error('offline'));
        return Promise.resolve({
          ok: false,
          status: 503,
          json: async () => ({ code: 503 }),
        });
      });
      await waitFor(() => expect(window.fetch).toHaveBeenCalledTimes(1));
      available = false;
      act(() => {
        window.dispatchEvent(new Event(AdminConsoleRefusedEvent));
      });
      expect(await screen.findByRole('alert')).toHaveTextContent(
        'admin.consoleCheckFailed',
      );
      expect(screen.queryByTestId('current-page')).toBeNull();
      expect(localStorage.getItem(AdminAuthorization)).toBe(
        'Bearer console-token',
      );
      expect(mockInfo).not.toHaveBeenCalled();
      available = true;
      fireEvent.click(
        screen.getByRole('button', { name: 'admin.consoleRetry' }),
      );
      await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
      expect(window.fetch).toHaveBeenCalledTimes(3);
      expect(screen.queryByTestId('current-page')).toBeNull();
    },
  );

  it('stays in the console when the server still grants the role', async () => {
    renderConsole(grantsTheRole);
    await waitFor(() => expect(window.fetch).toHaveBeenCalledTimes(1));

    act(() => {
      window.dispatchEvent(new Event(AdminConsoleRefusedEvent));
    });

    await waitFor(() => expect(window.fetch).toHaveBeenCalledTimes(2));
    expect(screen.queryByTestId('current-page')).toBeNull();
    expect(mockInfo).not.toHaveBeenCalled();
    expect(localStorage.getItem(AdminAuthorization)).toBe(
      'Bearer console-token',
    );
  });

  it('sends a console user without a workspace session to the login page', async () => {
    localStorage.removeItem(Authorization);
    renderConsole(refusesTheRole);

    expect(await screen.findByTestId('current-page')).toHaveTextContent(
      '/login-next',
    );
    expect(mockInfo).not.toHaveBeenCalled();
  });
});
