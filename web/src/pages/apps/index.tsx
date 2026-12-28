import { Button } from '@/components/ui/button';
import { Spin } from '@/components/ui/spin';
import {
  useFetchBuiltinApps,
  usePublishBuiltinApp,
} from '@/hooks/use-agent-request';
import { rememberBuiltinAppCanvasIds } from '@/layouts/components/app-sidebar/navigation';
import { Routes } from '@/routes';
import { formatDate } from '@/utils/date';
import { BuiltinAppVersions } from './builtin-app-versions';
import { useCallback, useEffect, useMemo } from 'react';
import { Link } from 'react-router';
import { useTranslation } from 'react-i18next';

// The built-in apps: one canvas each, with its own prompt and tools, that the
// whole team shares.
export default function AppsPage() {
  const { t } = useTranslation();
  const { data: apps, loading, refetch } = useFetchBuiltinApps();
  const { releasing, publishBuiltinApp } = usePublishBuiltinApp();
  const appCanvasIds = useMemo(() => apps?.map((app) => app.id), [apps]);

  const handleRelease = useCallback(
    (appId: string) => () => {
      publishBuiltinApp({ appId });
    },
    [publishBuiltinApp],
  );

  // The retry asks for the list again; the click that made it is no option.
  const handleRetry = useCallback(() => {
    void refetch();
  }, [refetch]);

  // The sidebar and the chat tell an app's canvas apart by its id.
  useEffect(() => {
    if (appCanvasIds?.length) {
      rememberBuiltinAppCanvasIds(appCanvasIds);
    }
  }, [appCanvasIds]);

  if (loading) {
    return (
      <div className="flex h-full items-center justify-center">
        <Spin />
      </div>
    );
  }

  if (!apps?.length) {
    return (
      <div className="flex h-full flex-col items-center justify-center gap-4 text-text-secondary">
        <span>{t('apps.loadFailed')}</span>
        <Button variant="outline" onClick={handleRetry}>
          {t('explore.home.retry')}
        </Button>
      </div>
    );
  }

  return (
    <section className="mx-auto flex h-full w-full max-w-5xl flex-col gap-6 overflow-y-auto p-6 md:p-10">
      <header>
        <h1 className="text-2xl font-semibold text-text-title">
          {t('apps.title')}
        </h1>
        <p className="mt-2 text-sm text-text-secondary">
          {t('apps.description')}
        </p>
      </header>
      <ul className="grid grid-cols-[repeat(auto-fit,minmax(min(100%,18rem),1fr))] gap-4">
        {apps.map((app) => (
          <li
            key={app.id}
            data-testid="builtin-app-card"
            className="flex min-w-0 flex-col gap-3 rounded-lg border border-border-button bg-bg-card p-5"
          >
            <h2 className="truncate text-lg font-medium text-text-primary">
              {app.title}
            </h2>
            <p className="line-clamp-3 text-sm text-text-secondary break-words">
              {app.description}
            </p>
            <p
              className="flex flex-wrap gap-x-3 gap-y-1 text-xs text-text-secondary break-words"
              data-testid="builtin-app-access"
            >
              {app.permission === 'team' && (
                <span>{t('apps.grantTeam')}</span>
              )}
              {app.release_time ? (
                <span>
                  {t('flow.publishedAt')}: {formatDate(app.release_time)}
                </span>
              ) : null}
            </p>
            <div className="mt-auto flex flex-wrap gap-2">
              <Button asChild variant="secondary">
                <Link
                  to={Routes.AgentExplore.replace(':id', app.id)}
                  data-testid="builtin-app-start"
                >
                  {t('apps.start')}
                </Link>
              </Button>
              {app.can_release && (
                <Button
                  variant="outline"
                  disabled={releasing}
                  onClick={handleRelease(app.id)}
                  data-testid="builtin-app-release"
                >
                  {t('apps.release')}
                </Button>
              )}
            </div>
            {app.can_release && <BuiltinAppVersions app={app} />}
          </li>
        ))}
      </ul>
    </section>
  );
}
