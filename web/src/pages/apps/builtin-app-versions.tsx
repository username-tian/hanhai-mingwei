import { ConfirmDeleteDialog } from '@/components/confirm-delete-dialog';
import { TruncatedText } from '@/components/truncated-text';
import { Button } from '@/components/ui/button';
import {
  ICanvasVersionRow,
  useFetchCanvasVersionList,
  useRollbackBuiltinApp,
} from '@/hooks/use-agent-request';
import { IBuiltinApp } from '@/interfaces/database/agent';
import { formatDate } from '@/utils/date';
import { useCallback, useState } from 'react';
import { useTranslation } from 'react-i18next';

// The version history of a built-in app, for whoever may release it: the
// versions the app released, the one the team's app runs, and a rollback to
// another one, confirmed before it is sent.
export function BuiltinAppVersions({ app }: { app: IBuiltinApp }) {
  const { t } = useTranslation();
  const [opened, setOpened] = useState(false);

  const handleToggle = useCallback(() => {
    setOpened((current) => !current);
  }, []);

  return (
    <div
      className="flex w-full flex-col gap-2"
      data-testid="builtin-app-versions"
    >
      <Button
        variant="ghost"
        size="sm"
        aria-expanded={opened}
        onClick={handleToggle}
        data-testid="builtin-app-versions-toggle"
      >
        {t('apps.versionHistory')}
      </Button>
      {opened && <BuiltinAppVersionList app={app} />}
    </div>
  );
}

function BuiltinAppVersionList({ app }: { app: IBuiltinApp }) {
  const { t } = useTranslation();
  const { data, isError } = useFetchCanvasVersionList(app.id);
  const { rollingBack, rollbackBuiltinApp } = useRollbackBuiltinApp();
  const [picked, setPicked] = useState<ICanvasVersionRow | null>(null);
  const released = data?.filter((version) => version.release);

  const handlePick = useCallback(
    (version: ICanvasVersionRow) => () => {
      setPicked(version);
    },
    [],
  );
  const handleClose = useCallback(() => {
    setPicked(null);
  }, []);
  const handleOpenChange = useCallback(
    (open: boolean) => {
      if (!open) {
        handleClose();
      }
    },
    [handleClose],
  );
  const handleRollback = useCallback(() => {
    if (!picked) {
      return;
    }
    rollbackBuiltinApp({ appId: app.id, versionId: picked.id });
    handleClose();
  }, [app.id, handleClose, picked, rollbackBuiltinApp]);

  if (isError) {
    return (
      <p
        className="text-xs text-text-secondary"
        data-testid="builtin-app-versions-failed"
      >
        {t('apps.versionHistoryFailed')}
      </p>
    );
  }
  if (!released) {
    return null;
  }
  if (!released.length) {
    return (
      <p
        className="text-xs text-text-secondary"
        data-testid="builtin-app-versions-empty"
      >
        {t('apps.versionHistoryEmpty')}
      </p>
    );
  }

  return (
    <>
      <ul className="flex flex-col gap-2" data-testid="builtin-app-version-list">
        {released.map((version) => (
          <li
            key={version.id}
            className="flex min-w-0 flex-wrap items-center gap-2 text-xs text-text-secondary"
            data-testid="builtin-app-version"
          >
            <TruncatedText
              as="span"
              className="min-w-0 flex-1 truncate text-sm text-text-primary"
              tooltip={version.title}
            >
              {version.title}
            </TruncatedText>
            <span>{formatDate(version.create_time)}</span>
            {version.id === app.active_version_id ? (
              <span data-testid="builtin-app-version-active">
                {t('apps.currentVersion')}
              </span>
            ) : (
              <Button
                variant="outline"
                size="sm"
                disabled={rollingBack}
                onClick={handlePick(version)}
                data-testid="builtin-app-rollback"
              >
                {t('apps.rollback')}
              </Button>
            )}
          </li>
        ))}
      </ul>
      <ConfirmDeleteDialog
        open={picked !== null}
        onOpenChange={handleOpenChange}
        title={t('apps.rollbackTitle')}
        content={{ title: t('apps.rollbackDescription') }}
        okButtonText={t('apps.rollback')}
        onOk={handleRollback}
        onCancel={handleClose}
        testId="builtin-app-rollback-confirm"
        confirmButtonTestId="builtin-app-rollback-confirm-btn"
      />
    </>
  );
}
