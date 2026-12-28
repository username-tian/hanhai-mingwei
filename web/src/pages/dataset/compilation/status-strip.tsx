import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link } from 'react-router';
import { useTranslation } from 'react-i18next';

import {
  createCompilationJobs,
  getCompilationStatus,
} from '@/services/knowledge-service';
import { useKnowledgeBaseId } from '@/hooks/use-knowledge-request';
import { Routes } from '@/routes';

export interface CompilationStatusItem {
  kind: string;
  state: string;
  configured: boolean;
  disabled?: boolean;
  docs_total?: number;
  docs_done?: number;
  pending?: number;
  failed?: number;
  blocked?: number;
  error_code?: string;
  can_retry?: boolean;
  can_backfill?: boolean;
  merging?: number;
}

export interface CompilationStatusWithItems {
  state?: string;
  error?: string;
  inflight?: number;
  backlog?: number;
  items?: CompilationStatusItem[];
}

export const useDatasetCompilationStatus = (datasetId?: string) => {
  const queryClient = useQueryClient();
  const query = useQuery<CompilationStatusWithItems | null>({
    queryKey: ['datasetCompilationStatus', datasetId],
    enabled: !!datasetId,
    refetchInterval: (q) =>
      q.state.data &&
      (q.state.data.state === 'pending' ||
        q.state.data.state === 'running' ||
        q.state.data.items?.some((item) => item.pending || item.merging))
        ? 8000
        : false,
    queryFn: async () => {
      const body = await getCompilationStatus(datasetId as string);
      if (body?.code !== 0) {
        throw new Error(body?.message || 'compilation status unavailable');
      }
      return body.data as CompilationStatusWithItems;
    },
  });

  const refresh = () =>
    queryClient.invalidateQueries({
      queryKey: ['datasetCompilationStatus', datasetId],
    });

  return {
    status: query.data,
    isError: query.isError,
    refetch: query.refetch,
    refresh,
  };
};

const KindLabelKeyMap: Record<string, string> = {
  wiki: 'knowledgeCompilation.kindWiki',
  tree: 'knowledgeCompilation.kindTree',
  page_index: 'knowledgeCompilation.kindPageIndex',
  graph: 'knowledgeCompilation.kindGraph',
  mind_map: 'knowledgeCompilation.kindMindMap',
};

const StateLabelKeyMap: Record<string, string> = {
  idle: 'knowledgeCompilation.itemIdle',
  merging: 'knowledgeCompilation.itemMerging',
  missing: 'knowledgeCompilation.itemMissing',
  unconfigured: 'knowledgeCompilation.itemUnconfigured',
  disabled: 'knowledgeCompilation.itemDisabled',
  blocked: 'knowledgeCompilation.itemBlocked',
  failed: 'knowledgeCompilation.itemFailed',
  running: 'knowledgeCompilation.itemRunning',
  completed: 'knowledgeCompilation.itemCompleted',
  empty: 'knowledgeCompilation.itemEmpty',
};

const StateClassNameMap: Record<string, string> = {
  unconfigured: 'text-text-secondary',
  disabled: 'text-text-secondary',
  blocked: 'text-state-warning',
  failed: 'text-state-error',
  running: 'text-state-info',
  completed: 'text-state-success',
  empty: 'text-text-secondary',
};

export function CompilationStatusStrip({ datasetId }: { datasetId?: string }) {
  const { t } = useTranslation();
  const { status, isError, refetch, refresh } =
    useDatasetCompilationStatus(datasetId);
  const knowledgeBaseId = useKnowledgeBaseId();
  const [busy, setBusy] = useState(false);
  const [failedId, setFailedId] = useState<string>();

  if (isError || (status && !status.items?.length)) {
    return (
      <div
        data-testid="compilation-status-strip"
        className="mb-2 flex items-center gap-3 rounded-md border px-3 py-2 text-sm"
      >
        <span className="text-state-error">
          {t('knowledgeCompilation.statusQueryFailed')}
        </span>
        <button type="button" className="underline" onClick={() => refetch()}>
          {t('knowledgeCompilation.retryQuery')}
        </button>
      </div>
    );
  }
  if (!status || !status.items || status.items.length === 0) {
    return null;
  }
  const items = status.items;
  const submit = async (mode: 'missing' | 'retry_failed', kind: string) => {
    if (!datasetId || busy) return;
    setBusy(true);
    setFailedId(undefined);
    try {
      const body = await createCompilationJobs(datasetId, {
        mode,
        kinds: [kind],
      });
      if (body?.code !== 0) setFailedId(datasetId);
      await refresh();
    } catch {
      setFailedId(datasetId);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div
      data-testid="compilation-status-strip"
      className="mb-2 flex flex-wrap items-center gap-x-4 gap-y-1 rounded-md border px-3 py-2 text-sm"
    >
      <span className="font-medium">{t('knowledgeCompilation.artifacts')}</span>
      {items.map((item) => (
        <span key={item.kind} className="inline-flex items-center gap-1">
          <span className="text-text-secondary">
            {t(KindLabelKeyMap[item.kind] ?? item.kind)}
          </span>
          <span
            className={StateClassNameMap[item.state] ?? 'text-text-secondary'}
          >
            {t(StateLabelKeyMap[item.state] ?? item.state)}
            {item.configured && item.docs_total
              ? ` · ${item.docs_done ?? 0}/${item.docs_total}`
              : ''}
          </span>
          {item.can_retry && (
            <button
              type="button"
              className="underline"
              disabled={busy}
              onClick={() => submit('retry_failed', item.kind)}
            >
              {t('knowledgeCompilation.retryFailed')}
            </button>
          )}
          {item.can_backfill && (
            <button
              type="button"
              className="underline"
              disabled={busy}
              onClick={() => submit('missing', item.kind)}
            >
              {t('knowledgeCompilation.backfillMissing')}
            </button>
          )}
        </span>
      ))}
      {failedId && failedId === datasetId && (
        <span role="alert" className="text-state-error">
          {t('knowledgeCompilation.submitFailed')}
        </span>
      )}
      {knowledgeBaseId && (
        <Link
          to={`${Routes.DatasetBase}${Routes.Compilation}/${knowledgeBaseId}`}
          className="ml-auto underline"
        >
          {t('knowledgeCompilation.viewResults')}
        </Link>
      )}
    </div>
  );
}

export default CompilationStatusStrip;
