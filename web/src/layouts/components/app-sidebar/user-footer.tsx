import { useModuleAccess } from '@/hooks/use-module-access';
import { Routes } from '@/routes';
import { AccessModule, TeamRole } from '@/utils/module-access';
import { Link, useLocation } from 'react-router';
import { HanhaiMingweiAvatar } from '@/components/hanhai-mingwei-avatar';
import { Button } from '@/components/ui/button';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { TenantMembershipStatus } from '@/constants/setting';
import { useFetchExposeApi } from '@/ee/hooks/use-private-llm-request';
import {
  EnterpriseHeaderPlanBadge,
  EnterpriseHeaderTicketsLink,
  EnterpriseHeaderUpgradeBadge,
} from '@/ee/layouts/components/header-enterprise';
import { useNavigatePage } from '@/hooks/logic-hooks/navigate-hooks';
import { useLogout } from '@/hooks/use-login-request';
import {
  useFetchTenantInfo,
  useFetchUserInfo,
  useListTenant,
} from '@/hooks/use-user-setting-request';
import { cn } from '@/lib/utils';
import { rememberWorkspaceLocation } from '@/utils/admin-console';
import { teamDisplayName } from '@/utils/team';
import {
  LucideChevronLeft,
  LucideChevronRight,
  LucideLogOut,
  LucideSettings2,
  LucideShieldCheck,
  LucideUnplug,
  LucideUser,
} from 'lucide-react';
import { useCallback, useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import { BellButton } from '../bell-button';
import { HelpMenu } from './help-menu';
import { findWorkingTeam } from './team-switch';
import { TeamSwitchItems } from './team-switch-items';
import { ThemeOptions } from './theme-options';
import { useSidebarCollapse } from './use-sidebar-collapse';

const AccountActionClassName = 'px-3 py-2.5 [&_svg]:size-3.5';

function AccountApiMenuItem({
  label,
  onClick,
}: {
  label: string;
  onClick: () => void;
}) {
  const { data: exposeApi, loading } = useFetchExposeApi();
  if (loading || !exposeApi) {
    return null;
  }

  return (
    <DropdownMenuItem
      justifyBetween={false}
      className={AccountActionClassName}
      onClick={onClick}
    >
      <LucideUnplug />
      {label}
    </DropdownMenuItem>
  );
}

export function UserFooter() {
  const { t } = useTranslation();
  const { settled, canUse, role } = useModuleAccess();
  const showModelSettings =
    settled &&
    (role === TeamRole.Owner || role === TeamRole.Admin) &&
    canUse(AccessModule.Model);
  const { navigateToUserSettingProfile, navigateToUserSettingApi } =
    useNavigatePage();
  const location = useLocation();
  const openAdminConsole = useCallback(() => {
    rememberWorkspaceLocation(location);
  }, [location]);
  const { logout } = useLogout();
  const { collapsed, toggleCollapsed } = useSidebarCollapse();

  const {
    data: { id, avatar, nickname, email, is_superuser },
  } = useFetchUserInfo();

  const { data: tenantInfo } = useFetchTenantInfo();
  const { data: tenantData } = useListTenant();
  const workingTeam = useMemo(
    () =>
      findWorkingTeam({
        userId: id,
        activeTenantId: tenantInfo?.tenant_id,
        tenants: tenantData,
      }),
    [id, tenantInfo?.tenant_id, tenantData],
  );
  const hasNotification = useMemo(
    () => tenantData?.some((x) => x.status === TenantMembershipStatus.Invited),
    [tenantData],
  );

  const handleLogout = useCallback(() => {
    logout();
  }, [logout]);

  const collapseLabel = collapsed
    ? t('sidebar.expandSidebar')
    : t('sidebar.collapseSidebar');
  const CollapseIcon = collapsed ? LucideChevronRight : LucideChevronLeft;

  return (
    <footer
      className={cn(
        'mt-auto flex shrink-0 flex-col gap-2 p-2',
        !collapsed && 'md:p-3',
      )}
    >
      <div
        className={cn(
          'flex items-center justify-center gap-1',
          !collapsed && 'md:justify-end',
        )}
      >
        <EnterpriseHeaderTicketsLink />
      </div>

      <div
        className={cn(
          'flex items-center gap-1 max-md:flex-col',
          collapsed && 'md:flex-col',
        )}
      >
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button
              variant="ghost"
              aria-label={nickname || email}
              data-testid="settings-entrypoint"
              className={cn(
                'h-auto justify-start gap-2.5 px-2 py-2 md:px-1',
                !collapsed && 'md:min-w-0 md:flex-1',
                collapsed
                  ? 'size-10 justify-center p-0'
                  : 'max-md:size-10 max-md:justify-center max-md:p-0',
              )}
            >
              <span className="relative shrink-0">
                <HanhaiMingweiAvatar
                  name={nickname}
                  avatar={avatar}
                  isPerson
                  className="size-8"
                />
                <EnterpriseHeaderPlanBadge />
              </span>
              <span
                className={cn(
                  'hidden min-w-0 flex-1 text-start',
                  !collapsed && 'md:inline',
                )}
              >
                <span className="block truncate text-sm">
                  {nickname || email}
                </span>
                {workingTeam && (
                  <span
                    className="block truncate text-xs text-text-secondary"
                    data-testid="active-team-name"
                  >
                    {workingTeam.public
                      ? t('setting.publicTeam')
                      : teamDisplayName(workingTeam)}
                  </span>
                )}
              </span>
            </Button>
          </DropdownMenuTrigger>

          <DropdownMenuContent side="top" align="start" className="w-64 p-2">
            <DropdownMenuLabel className="flex items-center gap-3 px-2 py-3 font-normal">
              <HanhaiMingweiAvatar
                name={nickname}
                avatar={avatar}
                isPerson
                className="size-9 shrink-0"
              />
              <span className="min-w-0 flex-1 truncate" title={email}>
                {email}
              </span>
            </DropdownMenuLabel>
            <DropdownMenuSeparator />

            <DropdownMenuItem
              justifyBetween={false}
              className={AccountActionClassName}
              onClick={navigateToUserSettingProfile}
            >
              <LucideUser />
              {t('setting.profile')}
            </DropdownMenuItem>
            <TeamSwitchItems />
            {showModelSettings && (
              <DropdownMenuItem
                justifyBetween={false}
                className={AccountActionClassName}
                asChild
              >
                <Link
                  to={`${Routes.Integrations}${Routes.Model}`}
                  data-testid="model-settings-menu-item"
                >
                  <LucideSettings2 aria-hidden="true" />
                  {t('setting.modelSettings', { defaultValue: 'Model settings' })}
                </Link>
              </DropdownMenuItem>
            )}
            <AccountApiMenuItem
              label={t('setting.api')}
              onClick={navigateToUserSettingApi}
            />

            <DropdownMenuSeparator />
            {is_superuser === true && (
              <>
                <DropdownMenuItem
                  justifyBetween={false}
                  className={AccountActionClassName}
                  asChild
                >
                  <Link
                    to={Routes.AdminServices}
                    data-testid="admin-console-entry"
                    onClick={openAdminConsole}
                  >
                    <LucideShieldCheck aria-hidden="true" />
                    {t('admin.consoleEntry', { defaultValue: 'Administration' })}
                  </Link>
                </DropdownMenuItem>
                <DropdownMenuSeparator />
              </>
            )}
            <ThemeOptions />
            <DropdownMenuSeparator />

            <DropdownMenuItem
              justifyBetween={false}
              className={AccountActionClassName}
              onClick={handleLogout}
            >
              <LucideLogOut />
              {t('setting.logout')}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>

        <div className={cn('hidden shrink-0', !collapsed && 'md:block')}>
          <EnterpriseHeaderUpgradeBadge />
        </div>
        {hasNotification && <BellButton className="!size-8" />}
        <HelpMenu />
      </div>

      <Button
        variant="ghost"
        size="auto"
        aria-label={collapseLabel}
        title={collapseLabel}
        onClick={toggleCollapsed}
        className={cn(
          'h-8 w-full shrink-0 bg-bg-card px-2 max-md:hidden',
          collapsed ? 'justify-center' : 'justify-end',
        )}
      >
        <CollapseIcon className="size-4" />
      </Button>
    </footer>
  );
}
