import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { render, screen } from '@testing-library/react';
import type { ReactElement } from 'react';
import { MemoryRouter, Route, Routes as Switch } from 'react-router';

import { adminStorage } from '@/utils/authorization-util';

import AdminAuthorizedLayout from '../../layouts/authorized-layout';
import {
  CurrentUserInfoContext,
  type CurrentUserInfo,
} from '../../layouts/root-layout';
// The real router: jest maps `@/routes` to a stub that carries no routes.
import { Routes, routers } from '../../../../routes';

const AdminPage = () => <div>admin page</div>;
const LoginPage = () => <div>shared login</div>;

type AdminRoute = {
  path?: string;
  element?: ReactElement;
  children?: AdminRoute[];
};

const isModelUsagePage = (route: AdminRoute) =>
  route.path === Routes.AdminModelUsage;

const hasModelUsagePageBelow = (route: AdminRoute): boolean =>
  !!route.children?.some(
    (child) => isModelUsagePage(child) || hasModelUsagePageBelow(child),
  );

const countModelUsagePages = (routes: AdminRoute[]): number =>
  routes.reduce(
    (count, route) =>
      count +
      (isModelUsagePage(route) ? 1 : 0) +
      countModelUsagePages(route.children ?? []),
    0,
  );

// The routes from the admin entry down to the model usage page, found by what
// they hold and not by the order they are declared in. Every page of the
// admin interface is declared the same way: the navigation layout inside the
// route guarded by the shared login, itself inside the admin entry.
const findRouteTree = () => {
  const adminRoute = routers.routes.find(
    (route) => route.path === Routes.Admin,
  ) as AdminRoute | undefined;
  const guardedRoute = adminRoute?.children?.find(hasModelUsagePageBelow);
  const navigationRoute = guardedRoute?.children?.find(hasModelUsagePageBelow);
  return { adminRoute, guardedRoute, navigationRoute };
};

// A synthetic session is still subject to the server role check.
const savedFetch = window.fetch;
beforeEach(() => {
  window.fetch = jest
    .fn()
    .mockResolvedValue({
      ok: true,
      status: 200,
      json: async () => ({ code: 0 }),
    });
});
const renderThroughGuard = ({ userInfo = false } = {}) => {
  const info: [CurrentUserInfo, () => void] = userInfo
    ? [
        {
          userInfo: { avatar: null, name: 'admin', email: 'a@b.c' },
          source: 'localStorage',
        },
        jest.fn(),
      ]
    : [{ userInfo: null, source: null }, jest.fn()];
  render(
    <QueryClientProvider client={new QueryClient()}>
      <MemoryRouter initialEntries={[Routes.AdminModelUsage]}>
        <CurrentUserInfoContext.Provider value={info}>
          <Switch>
            <Route element={<AdminAuthorizedLayout />}>
              <Route path={Routes.AdminModelUsage} element={<AdminPage />} />
            </Route>
            <Route path={Routes.Login} element={<LoginPage />} />
          </Switch>
        </CurrentUserInfoContext.Provider>
      </MemoryRouter>
    </QueryClientProvider>,
  );
};

const expectLoginPage = async () => {
  expect(await screen.findByText('shared login')).toBeInTheDocument();
  expect(screen.queryByText('admin page')).not.toBeInTheDocument();
};

afterEach(() => {
  window.fetch = savedFetch;
  adminStorage.removeAll();
});

describe('admin model usage route', () => {
  it('is declared once, where every other admin page is: inside the guarded layout', () => {
    expect(Routes.AdminModelUsage).toBe('/admin/model-usage');
    const { adminRoute, guardedRoute, navigationRoute } = findRouteTree();

    expect(adminRoute).toBeDefined();
    expect(guardedRoute).toBeDefined();
    expect(navigationRoute).toBeDefined();
    expect(countModelUsagePages(routers.routes as AdminRoute[])).toBe(1);
    // The page sits next to the pages that were already there.
    expect(navigationRoute!.children).toEqual(
      expect.arrayContaining([
        expect.objectContaining({ path: Routes.AdminModelUsage }),
        expect.objectContaining({ path: Routes.AdminAudit }),
        expect.objectContaining({ path: Routes.AdminUserManagement }),
      ]),
    );
    // The layout is inside the guarded route, which is inside the admin
    // entry; the login page is outside of it.
    expect(guardedRoute!.children).toContain(navigationRoute);
    expect(adminRoute!.children).toContain(guardedRoute);
    expect(adminRoute!.children).not.toContain(navigationRoute);
  });

  it('sends a visitor who is not logged in to the shared login', async () => {
    renderThroughGuard();

    await expectLoginPage();
  });

  it('sends a visitor with no admin token to the shared login', async () => {
    renderThroughGuard({ userInfo: true });

    await expectLoginPage();
  });

  it('sends a visitor whose user information is missing to the shared login', async () => {
    adminStorage.setAuthorization('Bearer stub-token-for-tests');
    renderThroughGuard();

    await expectLoginPage();
  });

  it('does not show usage when a previously valid role is now refused', async () => {
    adminStorage.setAuthorization('Bearer stub-token-for-tests');
    window.fetch = jest.fn().mockResolvedValue({ ok: false, status: 403 });
    renderThroughGuard({ userInfo: true });
    await expectLoginPage();
    expect(window.fetch).toHaveBeenCalledTimes(1);
  });

  it('lets a logged-in administrator through', async () => {
    adminStorage.setAuthorization('Bearer stub-token-for-tests');
    renderThroughGuard({ userInfo: true });

    expect(await screen.findByText('admin page')).toBeInTheDocument();
    expect(window.fetch).toHaveBeenCalledWith(
      '/api/v1/admin/auth',
      expect.any(Object),
    );
    expect(screen.queryByText('shared login')).not.toBeInTheDocument();
  });
});
