import { Button } from '@/components/ui/button';
import { Spin } from '@/components/ui/spin';
import {
  AgentKeys,
  useFetchBuiltinHomeAgent,
} from '@/hooks/use-agent-request';
import { useQueryClient } from '@tanstack/react-query';
import { rememberBuiltinHomeCanvasId } from '@/layouts/components/app-sidebar/navigation';
import { Routes } from '@/routes';
import { useLayoutEffect } from 'react';
import { Navigate } from 'react-router';
import { useTranslation } from 'react-i18next';

export default function AssistantHomePage() {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const { data, loading, error, refetch } = useFetchBuiltinHomeAgent();
  const canvasId = data?.id;

  useLayoutEffect(() => {
    if (data && canvasId && !loading && !error) {
      // The built-in lookup returns the same detail as the destination.
      // Hand it off before navigation so the chat never paints a generic form.
      queryClient.setQueryData(AgentKeys.detail(canvasId), data);
      rememberBuiltinHomeCanvasId(canvasId);
    }
  }, [canvasId, data, error, loading, queryClient]);

  if (loading) {
    return (
      <div className="flex h-full items-center justify-center">
        <Spin />
      </div>
    );
  }

  if (error || !canvasId) {
    return (
      <div className="flex h-full flex-col items-center justify-center gap-4 text-text-secondary">
        <span>{t('explore.home.loadFailed')}</span>
        <Button variant="outline" onClick={refetch}>
          {t('explore.home.retry')}
        </Button>
      </div>
    );
  }

  return <Navigate to={Routes.AgentExplore.replace(':id', canvasId)} replace />;
}
