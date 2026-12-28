import message from '@/components/ui/message';
import { Spin } from '@/components/ui/spin';
import { Routes } from '@/routes';
import storage, {
  adminStorage,
  getAdminSessionAuthorization,
} from '@/utils/authorization-util';
import { AdminConsoleRefusedEvent } from '@/utils/admin-console';
import { useQuery } from '@tanstack/react-query';
import { useCallback, useContext, useEffect } from 'react';
import { Navigate, Outlet } from 'react-router';
import { useTranslation } from 'react-i18next';
import { CurrentUserInfoContext } from './root-layout';

export default function AdminAuthorizedLayout() {
  const { t } = useTranslation();
  const [{ userInfo }] = useContext(CurrentUserInfoContext);
  const appSession = Boolean(storage.getAuthorization());
  const authorization = getAdminSessionAuthorization();
  const authorized = useQuery({
    queryKey: ['admin-console-session', appSession, userInfo?.email],
    enabled: Boolean(authorization && userInfo),
    retry: false,
    gcTime: 0,
    refetchOnMount: 'always',
    refetchOnWindowFocus: true,
    queryFn: async ({ signal }) => {
      const response = await fetch('/api/v1/admin/auth', {
        headers: { Authorization: authorization },
        signal,
      });
      if (response.status === 401 || response.status === 403) return false;
      if (response.status >= 500) throw new Error('Admin check unavailable');
      const result = await response.json();
      if (result?.code === 401 || result?.code === 403) return false;
      if (!response.ok || result?.code !== 0)
        throw new Error('Admin check unavailable');
      return true;
    },
  });

  // A refusal while the console is open may mean the role was taken away.
  const { refetch } = authorized;
  const recheck = useCallback(() => refetch(), [refetch]);
  useEffect(() => {
    window.addEventListener(AdminConsoleRefusedEvent, recheck);
    return () => window.removeEventListener(AdminConsoleRefusedEvent, recheck);
  }, [recheck]);

  const allowed = authorized.data === true;
  useEffect(() => {
    if (authorized.isSuccess && !allowed) {
      // Only the console credential goes; the workspace session stays usable.
      adminStorage.removeAll();
      if (appSession) {
        message.info(t('admin.consoleAccessLost'));
      }
    }
  }, [allowed, appSession, authorized.isSuccess, t]);

  if (!authorization || !userInfo)
    return <Navigate to={Routes.Login} replace />;
  if (authorized.isPending) {
    return (
      <div className="flex h-full items-center justify-center">
        <Spin />
      </div>
    );
  }
  // A failed recheck may still carry a cached success. Hide the outlet
  // until a fresh check succeeds, but retain credentials for retry.
  if (authorized.isError) {
    return (
      <div
        role="alert"
        className="flex h-full items-center justify-center gap-3 p-4"
      >
        <span>{t('admin.consoleCheckFailed')}</span>
        <button
          className="underline"
          type="button"
          disabled={authorized.isFetching}
          onClick={() => void recheck()}
        >
          {t('admin.consoleRetry')}
        </button>
      </div>
    );
  }
  if (!allowed) {
    return <Navigate to={appSession ? Routes.Root : Routes.Login} replace />;
  }

  return <Outlet />;
}
