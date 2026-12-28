import { Loader2, LucideFileWarning, LucideShieldCheck } from 'lucide-react';
import { useTranslation } from 'react-i18next';

import { TruncatedText } from '@/components/truncated-text';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { useFetchAuditChainStatus } from '@/hooks/use-admin-audit';

// The chain check is computed over every event on each call, so it runs as its
// own request with its own loading state and never holds up the event list.
function AuditChainStatus() {
  const { t } = useTranslation();
  const { data, isPending, isError, refetch, isFetching } =
    useFetchAuditChainStatus();

  const handleRefetch = () => {
    refetch();
  };

  if (isPending || (isFetching && !data)) {
    return (
      <div className="flex items-center gap-2 text-sm text-text-secondary">
        <Loader2 className="animate-spin size-4" />
        <span>{t('admin.audit.chainVerifying')}</span>
      </div>
    );
  }

  if (isError || !data) {
    return (
      <div className="flex flex-wrap items-center gap-3 text-sm">
        <Badge variant="destructive">
          <LucideFileWarning className="size-[1em] mr-1" />
          {t('admin.audit.loadFailed')}
        </Badge>
        <Button size="sm" variant="outline" onClick={handleRefetch}>
          {t('admin.audit.chainRetry')}
        </Button>
      </div>
    );
  }

  return (
    <div className="space-y-2 text-sm">
      <div className="flex flex-wrap items-center gap-3">
        {data.whole ? (
          <Badge variant="success">
            <LucideShieldCheck className="size-[1em] mr-1" />
            {t('admin.audit.chainWhole')}
          </Badge>
        ) : (
          <Badge variant="destructive">
            <LucideFileWarning className="size-[1em] mr-1" />
            {t('admin.audit.chainBroken')}
          </Badge>
        )}
        <span>
          {t('admin.audit.chainHeadSeq')}: {data.head_seq}
        </span>
        <span>
          {t('admin.audit.chainChecked')}: {data.checked}
        </span>
        <Button size="sm" variant="outline" onClick={handleRefetch}>
          {t('admin.audit.chainRetry')}
        </Button>
      </div>

      <div className="flex min-w-0 items-center gap-2">
        <span className="shrink-0">{t('admin.audit.chainHeadHash')}</span>
        <TruncatedText
          as="span"
          className="min-w-0 truncate font-mono text-xs"
          tooltip={data.head_hash}
        >
          {data.head_hash}
        </TruncatedText>
      </div>

      {!data.whole && (
        <div
          role="alert"
          className="rounded-lg border border-border-button bg-bg-card p-3 text-state-error"
        >
          <div>
            {t('admin.audit.chainBrokenSeq')}: {data.broken_seq}
          </div>
          <div className="break-words">
            {t('admin.audit.chainReason')}: {data.reason}
          </div>
        </div>
      )}
    </div>
  );
}

export default AuditChainStatus;
