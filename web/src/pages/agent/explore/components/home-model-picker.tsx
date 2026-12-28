import { useModuleAccess } from '@/hooks/use-module-access';
import { Routes } from '@/routes';
import { AccessModule, TeamRole } from '@/utils/module-access';
import { Link } from 'react-router';
import { DirectModelTreeSelect } from '@/components/model-tree-select';
import { cn } from '@/lib/utils';
import { useTranslation } from 'react-i18next';

interface HomeModelPickerProps {
  className?: string;
  value: string;
  onChange: (llmId: string) => void;
  disabled?: boolean;
}

// Model the home assistant answers with. The value is the canvas default
// until the user picks another one; clearing returns to that default.
export function HomeModelPicker({
  className,
  value,
  onChange,
  disabled,
}: HomeModelPickerProps) {
  const { t } = useTranslation();
  return (
    <DirectModelTreeSelect
      className={cn('h-9 w-56 max-w-full shrink-0', className)}
      value={value}
      onChange={onChange}
      disabled={disabled}
      allowClear
      placeholder={t('explore.home.modelPlaceholder')}
      testId="home-model-picker"
    />
  );
}

export function HomeModelSetupHint({
  visible,
  unavailable,
  source,
  refresh,
  checking,
}: {
  visible: boolean;
  unavailable?: boolean;
  source?: 'team' | 'public' | 'personal';
  refresh?: () => void;
  checking?: boolean;
}) {
  const { t } = useTranslation();
  const { settled, role, canUse } = useModuleAccess();
  if (!visible)
    return source ? (
      <span className="text-xs text-text-secondary">
        {t('explore.home.modelOrigin.' + source)}
      </span>
    ) : null;
  if (!settled) return null;

  const canConfigure =
    (role === TeamRole.Owner || role === TeamRole.Admin) &&
    canUse(AccessModule.Model);
  return (
    <div
      data-testid="home-model-setup-hint"
      className="flex flex-wrap gap-x-2 gap-y-1 text-xs text-text-secondary"
    >
      {unavailable && (
        <span role="status">{t('explore.home.modelUnavailable')}</span>
      )}
      {canConfigure ? (
        <Link
          to={`${Routes.Integrations}${Routes.Model}`}
          className="underline hover:text-text-primary"
        >
          {t(
            unavailable
              ? 'explore.home.openModelSettings'
              : 'explore.home.configureModel',
          )}
        </Link>
      ) : (
        !unavailable && <span>{t('explore.home.askAdminModel')}</span>
      )}
      {refresh && (
        <button
          type="button"
          disabled={checking}
          onClick={() => refresh()}
          className="underline hover:text-text-primary"
        >
          {t(
            checking
              ? 'explore.home.checkingModel'
              : 'explore.home.recheckModel',
          )}
        </button>
      )}
    </div>
  );
}
