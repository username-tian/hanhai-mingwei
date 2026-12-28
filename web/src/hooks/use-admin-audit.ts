import { useMutation, useQuery } from '@tanstack/react-query';

import {
  exportAuditEvents,
  getAuditChainStatus,
  listAuditArchives,
  listAuditEvents,
  showAuditEvent,
} from '@/services/admin-service';
import { unwrapServerAnswer } from '@/utils/server-error';

export const AdminAuditKeys = {
  all: ['admin', 'audit'] as const,
  events: (params: AdminService.AuditListParams) =>
    ['admin', 'audit', 'events', params] as const,
  detail: (seq: string | undefined) =>
    ['admin', 'audit', 'detail', seq] as const,
  chain: () => ['admin', 'audit', 'chain'] as const,
  archives: () => ['admin', 'audit', 'archives'] as const,
};

// The list fails with the request: an answer that never arrived must not read
// as a range without events.
export const useFetchAuditEvents = (params: AdminService.AuditListParams) =>
  useQuery({
    queryKey: AdminAuditKeys.events(params),
    queryFn: () => unwrapServerAnswer(() => listAuditEvents(params)),
    retry: false,
  });

export const useFetchAuditEvent = (seq: string | undefined) =>
  useQuery({
    queryKey: AdminAuditKeys.detail(seq),
    queryFn: async () => {
      if (!seq) {
        return undefined;
      }
      const { data } = await showAuditEvent(seq);
      return data.code === 0 ? data.data : undefined;
    },
    enabled: !!seq,
    retry: false,
  });

// The chain check walks the whole chain server side and can be slow, so it is
// a request of its own and is never awaited by the list.
export const useFetchAuditChainStatus = () =>
  useQuery({
    queryKey: AdminAuditKeys.chain(),
    queryFn: async () => {
      const { data } = await getAuditChainStatus();
      return data.code === 0 ? data.data : undefined;
    },
    retry: false,
    refetchOnWindowFocus: false,
  });

// Shown when the server answers with a non-zero code, so the list can render
// an empty state instead of crashing on a missing payload.
function emptyList<T>(): { items: T[]; total: number } {
  return { items: [], total: 0 };
}

export const useFetchAuditArchives = () =>
  useQuery({
    queryKey: AdminAuditKeys.archives(),
    queryFn: async () => {
      const { data } = await listAuditArchives();
      return data.code === 0
        ? data.data
        : emptyList<AdminService.AuditArchive>();
    },
    retry: false,
  });

export const useExportAuditEvents = () =>
  useMutation({
    mutationFn: exportAuditEvents,
    retry: false,
  });
