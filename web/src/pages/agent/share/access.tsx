import { LoadingDots } from '@/components/loading-dots';
import { useFetchExternalAgentInputs } from '@/hooks/use-agent-request';
import { PropsWithChildren, useCallback, useEffect } from 'react';
import { useTranslation } from 'react-i18next';
import { forgetSharedTurn } from '../chat/shared-retry';

// Unmount the whole conversation (including pending uploads and drawers)
// if a previously granted share stops being available.
export function SharedAgentAccess({ children }: PropsWithChildren) {
  const { t } = useTranslation();
  const { ready, unavailable, error, refetch } = useFetchExternalAgentInputs();
  const retry = useCallback(() => {
    void refetch();
  }, [refetch]);

  useEffect(() => {
    if (unavailable) forgetSharedTurn();
  }, [unavailable]);

  useEffect(() => {
    const onShow = (event: PageTransitionEvent) => {
      if (event.persisted) retry();
    };
    window.addEventListener('pageshow', onShow);
    return () => window.removeEventListener('pageshow', onShow);
  }, [retry]);

  if (unavailable || error) {
    return (
      <div role="alert" className="flex items-center justify-center gap-3 p-6">
        {t(unavailable ? 'empty.notFoundAgent' : 'message.requestError')}
        <button type="button" className="underline" onClick={retry}>
          {t('generatedDocument.retry')}
        </button>
      </div>
    );
  }
  return ready ? children : <LoadingDots />;
}
