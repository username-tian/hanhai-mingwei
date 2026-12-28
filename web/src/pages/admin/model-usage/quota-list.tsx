import { useState } from 'react';
import { useTranslation } from 'react-i18next';

import { LucidePlus, LucideTrash2, LucideUserPen } from 'lucide-react';

import { ConfirmDeleteDialog } from '@/components/confirm-delete-dialog';
import { TableSkeleton } from '@/components/table-skeleton';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import {
  useDeleteModelQuota,
  useFetchModelQuotas,
  useSetModelQuota,
} from '@/hooks/use-admin-model-usage';
import { cn } from '@/lib/utils';
import { formatDate } from '@/utils/date';

import { CellText } from '../components/cell-text';
import useModelQuotaForm from '../forms/model-quota-form';
import {
  InitialQuotaFormValues,
  type QuotaFormValues,
  type QuotaScopeField,
  getQuotaScope,
  quotaScopeKey,
  toQuotaFormValues,
  toQuotaPayload,
} from './quota-utils';
import { formatCount, toDay } from './usage-report-utils';

enum QuotaDialog {
  Closed = '',
  Create = 'create',
  Edit = 'edit',
}

type QuotaColumn =
  | QuotaScopeField
  | 'maxTokens'
  | 'maxCalls'
  | 'usedTokens'
  | 'usedCalls'
  | 'updated';

type UsageMetric = 'tokens' | 'calls';

const Columns: QuotaColumn[] = [
  'tenant_id',
  'user_id',
  'model_id',
  'period',
  'maxTokens',
  'maxCalls',
  'usedTokens',
  'usedCalls',
  'updated',
];

const ColumnCount = Columns.length + 1;

const ColumnWidths: Record<QuotaColumn, string> = {
  tenant_id: 'w-44',
  user_id: 'w-44',
  model_id: 'w-52',
  period: 'w-24',
  maxTokens: 'w-32',
  maxCalls: 'w-32',
  usedTokens: 'w-52',
  usedCalls: 'w-44',
  updated: 'w-40',
};

const UsageMetrics = {
  usedTokens: 'tokens',
  usedCalls: 'calls',
} as const satisfies Record<string, UsageMetric>;

const MessageCellClass = 'h-24 text-center text-text-secondary';

function ScopeValue({
  field,
  value,
}: {
  field: QuotaScopeField;
  value: string;
}) {
  const { t } = useTranslation();

  if (field === 'period') {
    return <>{t(`admin.modelGateway.periodOptions.${value}`)}</>;
  }
  if (!value) {
    return (
      <span className="italic text-text-secondary">
        {t(`admin.modelGateway.wildcards.${field}`)}
      </span>
    );
  }
  return <CellText value={value} maxWidth={ColumnWidths[field]} />;
}

// What a quota has spent in its current period, as the gateway counts it
// before a call. The server says it with the quota, and when its period began;
// a server that does not say is shown as having said nothing.
function QuotaUsageCell({
  quota,
  limit,
  metric,
}: {
  quota: AdminService.ModelQuota;
  limit: number;
  metric: UsageMetric;
}) {
  const { t } = useTranslation();
  const used = metric === 'tokens' ? quota.used_tokens : quota.used_calls;

  if (used === undefined || used === null) {
    return <span className="text-text-disabled">-</span>;
  }
  // At the limit a quota refuses the next call.
  const exhausted = limit > 0 && used >= limit;
  const since = toDay(quota.period_start ?? undefined);

  return (
    <span
      className={cn('tabular-nums', exhausted && 'text-state-error')}
      title={
        since ? t('admin.modelGateway.usedSince', { date: since }) : undefined
      }
      data-testid={
        metric === 'tokens' ? 'quota-used-tokens' : 'quota-used-calls'
      }
    >
      {formatCount(used)} /{' '}
      {limit > 0 ? formatCount(limit) : t('admin.modelGateway.unlimited')}
    </span>
  );
}

function QuotaList() {
  const { t } = useTranslation();

  const {
    data: quotaList,
    isPending,
    isError,
    error,
    refetch,
  } = useFetchModelQuotas();

  const setQuotaMutation = useSetModelQuota();
  const deleteQuotaMutation = useDeleteModelQuota();
  const quotaForm = useModelQuotaForm();

  const [dialog, setDialog] = useState(QuotaDialog.Closed);
  const [deleting, setDeleting] = useState<AdminService.ModelQuota | null>(
    null,
  );

  // A form is reset as its dialog opens, so it never shows the last quota.
  const openCreate = () => {
    quotaForm.form.reset(InitialQuotaFormValues);
    setDialog(QuotaDialog.Create);
  };

  const openEdit = (quota: AdminService.ModelQuota) => () => {
    quotaForm.form.reset(toQuotaFormValues(quota));
    setDialog(QuotaDialog.Edit);
  };

  const openDelete = (quota: AdminService.ModelQuota) => () =>
    setDeleting(quota);

  const handleDialogOpenChange = (open: boolean) => {
    if (!open) {
      setDialog(QuotaDialog.Closed);
    }
  };

  const handleCancel = () => setDialog(QuotaDialog.Closed);

  const handleDeleteOpenChange = (open: boolean) => {
    if (!open) {
      setDeleting(null);
    }
  };

  const handleConfirmDelete = () => {
    if (deleting) {
      deleteQuotaMutation.mutate(deleting.id);
    }
  };

  // The set call replaces whatever is on the scope it names.
  const handleSubmit = (values: QuotaFormValues) => {
    setQuotaMutation.mutate(toQuotaPayload(values), {
      onSuccess: () => setDialog(QuotaDialog.Closed),
    });
  };

  const handleRetry = () => {
    refetch();
  };

  const [tenantId, userId, modelId, period] = quotaForm.form.watch([
    'tenantId',
    'userId',
    'modelId',
    'period',
  ]);
  const replacing =
    dialog === QuotaDialog.Create &&
    !!quotaList?.items.some(
      (quota) =>
        quotaScopeKey(quota) ===
        quotaScopeKey({
          tenant_id: tenantId.trim(),
          user_id: userId.trim(),
          model_id: modelId.trim(),
          period,
        }),
    );

  const quotas = quotaList?.items ?? [];

  const getColumnLabel = (column: QuotaColumn) =>
    t(`admin.modelGateway.quotaColumns.${column}`);

  const renderLimit = (limit: number) =>
    limit > 0 ? (
      formatCount(limit)
    ) : (
      <span className="text-text-secondary">
        {t('admin.modelGateway.unlimited')}
      </span>
    );

  const renderUsageCell = (
    quota: AdminService.ModelQuota,
    column: 'usedTokens' | 'usedCalls',
  ) => {
    const metric = UsageMetrics[column];
    return (
      <TableCell key={column} className="tabular-nums">
        <QuotaUsageCell
          quota={quota}
          limit={metric === 'tokens' ? quota.max_tokens : quota.max_calls}
          metric={metric}
        />
      </TableCell>
    );
  };

  const renderCell =
    (quota: AdminService.ModelQuota) => (column: QuotaColumn) => {
      switch (column) {
        case 'tenant_id':
        case 'user_id':
        case 'model_id':
        case 'period':
          return (
            <TableCell key={column}>
              <ScopeValue field={column} value={quota[column]} />
            </TableCell>
          );
        case 'maxTokens':
          return (
            <TableCell
              key={column}
              className="tabular-nums"
              data-testid="quota-max-tokens"
            >
              {renderLimit(quota.max_tokens)}
            </TableCell>
          );
        case 'maxCalls':
          return (
            <TableCell key={column} className="tabular-nums">
              {renderLimit(quota.max_calls)}
            </TableCell>
          );
        case 'usedTokens':
        case 'usedCalls':
          return renderUsageCell(quota, column);
        case 'updated':
          return (
            <TableCell key={column} className="whitespace-nowrap">
              {quota.update_date ? formatDate(quota.update_date) : '-'}
            </TableCell>
          );
      }
    };

  const renderBody = () => {
    if (isPending) {
      return <TableSkeleton columnsLength={ColumnCount} />;
    }
    if (isError || !quotaList) {
      return (
        <TableRow>
          <TableCell colSpan={ColumnCount} className={MessageCellClass}>
            <span className="mr-2" data-testid="quotas-load-error">
              {t('admin.modelGateway.quotasLoadFailed')}
              {error instanceof Error && error.message
                ? `: ${error.message}`
                : ''}
            </span>
            <Button variant="ghost" onClick={handleRetry}>
              {t('admin.modelGateway.retry')}
            </Button>
          </TableCell>
        </TableRow>
      );
    }
    if (!quotas.length) {
      return (
        <TableRow>
          <TableCell colSpan={ColumnCount} className={MessageCellClass}>
            {t('admin.modelGateway.emptyQuotas')}
          </TableCell>
        </TableRow>
      );
    }
    return quotas.map((quota) => (
      <TableRow key={quota.id}>
        {Columns.map(renderCell(quota))}
        <TableCell>
          <div className="flex gap-1">
            <Button
              variant="transparent"
              size="icon"
              className="border-0"
              aria-label={t('common.edit')}
              onClick={openEdit(quota)}
              data-testid="quota-edit"
            >
              <LucideUserPen />
            </Button>
            <Button
              variant="danger"
              size="icon"
              className="border-0"
              aria-label={t('common.delete')}
              onClick={openDelete(quota)}
              data-testid="quota-delete"
            >
              <LucideTrash2 />
            </Button>
          </div>
        </TableCell>
      </TableRow>
    ));
  };

  const scopeLabel = (field: QuotaScopeField) =>
    field === 'period' ? t('admin.modelGateway.period') : getColumnLabel(field);

  return (
    <div className="space-y-4">
      <div className="flex justify-end">
        <Button
          className="h-10"
          onClick={openCreate}
          data-testid="quota-create"
        >
          <LucidePlus />
          {t('admin.modelGateway.createQuota')}
        </Button>
      </div>

      <div className="overflow-x-auto" data-testid="quota-table">
        <Table>
          <colgroup>
            {Columns.map((column) => (
              <col key={column} className={ColumnWidths[column]} />
            ))}
            <col className="w-28" />
          </colgroup>
          <TableHeader>
            <TableRow>
              {Columns.map((column) => (
                <TableHead key={column}>{getColumnLabel(column)}</TableHead>
              ))}
              <TableHead>{t('admin.actions')}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>{renderBody()}</TableBody>
        </Table>
      </div>

      <Dialog
        open={dialog !== QuotaDialog.Closed}
        onOpenChange={handleDialogOpenChange}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>
              {dialog === QuotaDialog.Edit
                ? t('admin.modelGateway.editQuota')
                : t('admin.modelGateway.createQuota')}
            </DialogTitle>
          </DialogHeader>

          <section className="px-6">
            <quotaForm.FormComponent
              onSubmit={handleSubmit}
              scopeLocked={dialog === QuotaDialog.Edit}
            />
            {replacing && (
              <p className="mt-4 text-sm text-text-secondary">
                {t('admin.modelGateway.scopeTaken')}
              </p>
            )}
          </section>

          <DialogFooter className="gap-4 px-6 py-4">
            <Button
              className="h-10 px-4 dark:border-border-button"
              variant="outline"
              onClick={handleCancel}
              disabled={setQuotaMutation.isPending}
            >
              {t('common.cancel')}
            </Button>
            <Button
              form={quotaForm.id}
              type="submit"
              className="h-10 px-4"
              loading={setQuotaMutation.isPending}
              disabled={setQuotaMutation.isPending}
            >
              {t('common.confirm')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <ConfirmDeleteDialog
        open={!!deleting}
        onOpenChange={handleDeleteOpenChange}
        title={t('admin.modelGateway.deleteQuota')}
        onOk={handleConfirmDelete}
        content={{
          title: t('admin.modelGateway.deleteQuota'),
          node: (
            <div className="space-y-2">
              <div className="rounded-lg border-0.5 border-border-button p-4 [overflow-wrap:anywhere]">
                {deleting &&
                  getQuotaScope(deleting).map(({ field, value }) => (
                    <div key={field} className="flex gap-2">
                      <span className="shrink-0 text-text-secondary">
                        {scopeLabel(field)}
                      </span>
                      <ScopeValue field={field} value={value} />
                    </div>
                  ))}
              </div>
              <div className="text-xs text-text-secondary">
                {t('admin.modelGateway.deleteQuotaHint')}
              </div>
            </div>
          ),
        }}
      />
    </div>
  );
}

export default QuotaList;
