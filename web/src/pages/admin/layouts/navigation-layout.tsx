import { useContext, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { NavLink, Outlet, useNavigate } from 'react-router';

import { useMutation, useQuery } from '@tanstack/react-query';

import {
  LucideArrowLeft,
  LucideChartColumn,
  LucideLogOut,
  LucideFileClock,
  LucideMonitor,
  LucideServerCrash,
  LucideSquareUserRound,
  LucideUserCog,
  LucideUserStar,
  LucideZap,
} from 'lucide-react';

import { Button } from '@/components/ui/button';
import { useEnterpriseAdminNav } from '@/ee/pages/admin/layouts/navigation-private';
import { cn } from '@/lib/utils';
import { Routes } from '@/routes';
import { getSystemVersion, logout } from '@/services/admin-service';

import storage, { adminStorage } from '@/utils/authorization-util';
import {
  forgetWorkspaceLocation,
  readWorkspaceLocation,
} from '@/utils/admin-console';

import ThemeSwitch from '../../../components/theme-switch';
import { IS_ENTERPRISE } from '../utils';
import { CurrentUserInfoContext } from './root-layout';

const AdminNavigationLayout = () => {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const [, setCurrentUserInfo] = useContext(CurrentUserInfoContext);
  // Read once per visit, so that a reload inside the console keeps the way back.
  const [workspaceLocation] = useState(
    () => readWorkspaceLocation() ?? Routes.Root,
  );

  const { data: version } = useQuery({
    queryKey: ['admin/version'],
    queryFn: async () => (await getSystemVersion())?.data?.data?.version,
  });

  const enterpriseNav = useEnterpriseAdminNav();

  const navItems = useMemo(
    () => [
      {
        path: Routes.AdminServices,
        name: t('admin.serviceStatus'),
        icon: <LucideServerCrash className="size-[1em]" />,
      },
      {
        path: Routes.AdminUserManagement,
        name: t('admin.userManagement'),
        icon: <LucideUserCog className="size-[1em]" />,
      },
      {
        path: Routes.AdminAudit,
        name: t('admin.auditLog'),
        icon: <LucideFileClock className="size-[1em]" />,
      },
      {
        path: Routes.AdminModelConfiguration,
        name: t('admin.modelConfiguration.title'),
        icon: <LucideSquareUserRound className="size-[1em]" />,
      },
      {
        path: Routes.AdminModelUsage,
        name: t('admin.modelUsage'),
        icon: <LucideChartColumn className="size-[1em]" />,
      },
      {
        path: Routes.AdminSandboxSettings,
        name: t('admin.sandboxSettings'),
        icon: <LucideZap className="size-[1em]" />,
      },
      ...(IS_ENTERPRISE
        ? [
            {
              path: Routes.AdminWhitelist,
              name: t('admin.registrationWhitelist'),
              icon: <LucideUserStar className="size-[1em]" />,
            },
            {
              path: Routes.AdminRoles,
              name: t('admin.roles'),
              icon: <LucideSquareUserRound className="size-[1em]" />,
            },
            {
              path: Routes.AdminMonitoring,
              name: t('admin.monitoring'),
              icon: <LucideMonitor className="size-[1em]" />,
            },
          ]
        : []),
    ],
    [t],
  );

  const visibleNavItems = useMemo(
    () => [
      ...navItems.filter(
        ({ path }) => !enterpriseNav.hiddenPaths.includes(path),
      ),
      ...enterpriseNav.items,
    ],
    [navItems, enterpriseNav.items, enterpriseNav.hiddenPaths],
  );

  const logoutMutation = useMutation({
    mutationKey: ['adminLogout'],
    mutationFn: async () => {
      await logout();
      adminStorage.removeAll();
      storage.removeAll();
      navigate(Routes.Login);
      setCurrentUserInfo({
        userInfo: null,
        source: null,
      });
    },
    retry: false,
  });

  return (
    <main className="flex h-dvh w-full min-w-0 dark:*:focus-visible:ring-white">
      <aside className="flex w-16 min-h-0 shrink-0 flex-col bg-bg-base md:w-60">
        <div className="flex h-16 shrink-0 items-center justify-center gap-3 px-3 md:justify-start md:px-4">
          <img className="size-5 shrink-0 md:size-8" src="/logo.png" alt="logo" />
          <span className="hidden truncate text-base font-semibold md:inline">{t('admin.title')}</span>
        </div>

        <nav className="flex-1 min-h-0 overflow-x-hidden overflow-y-auto px-2 py-3 md:px-3">
          <ul className="space-y-1">
            {visibleNavItems.map((it) => (
              <li key={it.path}>
                <NavLink
                  to={it.path}
                  aria-label={it.name}
                  title={it.name}
                  className={({ isActive }) =>
                    cn(
                      'h-10 rounded-lg md:px-3',
                      'flex w-full items-center justify-center gap-2 text-sm text-text-secondary md:justify-start',
                      'hover:bg-bg-card focus:bg-bg-card focus-visible:bg-bg-card',
                      'hover:text-text-primary focus:text-text-primary focus-visible:text-text-primary',
                      'active:text-text-primary',
                      'transition-colors',
                      {
                        'bg-bg-card text-text-primary': isActive,
                      },
                    )
                  }
                >
                  {it.icon}
                  <span className="hidden truncate md:inline">{it.name}</span>
                </NavLink>
              </li>
            ))}
          </ul>
        </nav>

        <div className="mt-auto shrink-0 space-y-3 px-2 pb-3 md:px-3">
          {storage.getAuthorization() && (
            <Button
              asLink
              to={workspaceLocation}
              onClick={forgetWorkspaceLocation}
              block
              variant="ghost"
              className="max-md:px-0"
              aria-label={t('admin.backToWorkspace', { defaultValue: 'Back to workspace' })}
            >
              <LucideArrowLeft aria-hidden="true" className="size-4" />
              <span className="hidden md:inline">
                {t('admin.backToWorkspace', { defaultValue: 'Back to workspace' })}
              </span>
            </Button>
          )}
          <div className="hidden items-center justify-between md:flex">
            <span className="leading-none text-xs text-accent-primary">
              {version}
            </span>

            <ThemeSwitch />
          </div>

          <Button
            size="lg"
            variant="transparent"
            block
            className="max-md:px-0"
            aria-label={t('header.logout')}
            onClick={() => logoutMutation.mutate()}
          >
            <LucideLogOut aria-hidden='true' className='size-4' />
            <span className='hidden md:inline'>{t('header.logout')}</span>
          </Button>
        </div>
      </aside>

      <section className="h-full min-w-0 flex-1 overflow-hidden pb-2.5 pr-2.5 pt-2.5">
        <Outlet />
      </section>
    </main>
  );
};

export default AdminNavigationLayout;
