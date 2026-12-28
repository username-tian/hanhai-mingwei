import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';

import {
  deleteModelQuota,
  listModelQuotas,
  setModelQuota,
  showModelUsage,
} from '@/services/admin-service';
import { unwrapServerAnswer } from '@/utils/server-error';

export const AdminModelUsageKeys = {
  report: (params: AdminService.ModelUsageParams) =>
    ['admin', 'model-usage', 'report', params] as const,
  quotas: () => ['admin', 'model-usage', 'quotas'] as const,
};

/** Sums the model usage by a grouping; a day is YYYY-MM-DD on the server's calendar. */
export const useFetchModelUsage = (params: AdminService.ModelUsageParams) =>
  useQuery({
    queryKey: AdminModelUsageKeys.report(params),
    queryFn: () => unwrapServerAnswer(() => showModelUsage(params)),
    retry: false,
  });

/**
 * Lists the quotas. The gateway says with each what its scope has used in the
 * period it is in and when that period began, so no usage is asked for here.
 */
export const useFetchModelQuotas = () =>
  useQuery({
    queryKey: AdminModelUsageKeys.quotas(),
    queryFn: () => unwrapServerAnswer(() => listModelQuotas()),
    retry: false,
  });

/** Stores a quota in place of the one on the scope it names. */
export const useSetModelQuota = () => {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (quota: AdminService.ModelQuotaInput) =>
      unwrapServerAnswer(() => setModelQuota(quota)),
    onSuccess: () =>
      queryClient.invalidateQueries({
        queryKey: AdminModelUsageKeys.quotas(),
      }),
    retry: false,
  });
};

export const useDeleteModelQuota = () => {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => unwrapServerAnswer(() => deleteModelQuota(id)),
    onSuccess: () =>
      queryClient.invalidateQueries({
        queryKey: AdminModelUsageKeys.quotas(),
      }),
    retry: false,
  });
};
