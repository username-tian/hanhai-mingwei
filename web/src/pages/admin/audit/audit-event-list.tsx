import { useCallback, useMemo, useState } from 'react';
import {
  type ChangeEventHandler,
  type KeyboardEvent,
  type KeyboardEventHandler,
} from 'react';
import { useTranslation } from 'react-i18next';
import { useNavigate } from 'react-router';

import dayjs from 'dayjs';
import { LucideDownload, LucideSearch } from 'lucide-react';

import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { HanhaiMingweiPagination } from '@/components/ui/hanhai-mingwei-pagination';
import { Input } from '@/components/ui/input';
import {
  SelectWithSearch,
  SelectWithSearchOptionType,
} from '@/components/originui/select-with-search';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import {
  useExportAuditEvents,
  useFetchAuditEvents,
} from '@/hooks/use-admin-audit';
import { Routes } from '@/routes';
import { downloadFileFromBlob } from '@/utils/file-util';

import { CellText } from '../components/cell-text';
import AuditChainStatus from './audit-chain-status';
import {
  AuditCategories,
  buildAuditQueryParams,
  getAuditCategoryKey,
  getAuditOperationText,
  getAuditResourceText,
  isAuditEventFailed,
} from './utils';

const DefaultPageSize = 20;

const InitialFilters = {
  from: '',
  to: '',
  userId: '',
  tenantId: '',
  category: '',
  result: '',
  keyword: '',
  operation: '',
  resourceKind: '',
  resourceId: '',
};

type FilterField = keyof typeof InitialFilters;
type SelectFilterField = 'category' | 'result';

// The select cannot hold an empty option value, so "all" stands in for it.
const AllOptionValue = 'all';

const ResultOptions = ['success', 'failed'];

const TextFilterFields: {
  field: FilterField;
  label: string;
}[] = [
  { field: 'userId', label: 'admin.audit.userId' },
  { field: 'tenantId', label: 'admin.audit.tenantId' },
  {
    field: 'keyword',
    label: 'admin.audit.keywordPlaceholder',
  },
  { field: 'operation', label: 'admin.audit.operation' },
  { field: 'resourceKind', label: 'admin.audit.resourceKind' },
  { field: 'resourceId', label: 'admin.audit.resourceId' },
];

const toSelectOption =
  (label: (value: string) => string) =>
  (value: string): SelectWithSearchOptionType => ({
    label: label(value),
    value,
  });

const Columns = [
  { key: 'seq', width: 'w-20' },
  { key: 'time', width: 'w-44' },
  { key: 'user', width: 'w-48' },
  { key: 'tenant', width: 'w-40' },
  { key: 'role', width: 'w-32' },
  { key: 'category', width: 'w-36' },
  { key: 'operation', width: 'w-72' },
  { key: 'resource', width: 'w-48' },
  { key: 'result', width: 'w-24' },
  { key: 'duration', width: 'w-28' },
  { key: 'ip', width: 'w-36' },
];

const MessageCellClass = 'h-24 text-center text-text-secondary';

function AuditEventList() {
  const { t } = useTranslation();
  const navigate = useNavigate();

  // `filters` is what the inputs show; `appliedFilters` is what was last
  // submitted, so typing does not fire a request per keystroke.
  const [filters, setFilters] = useState(InitialFilters);
  const [appliedFilters, setAppliedFilters] = useState(InitialFilters);
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(DefaultPageSize);

  const params = useMemo(
    () => buildAuditQueryParams(appliedFilters, { page, pageSize }),
    [appliedFilters, page, pageSize],
  );

  const { data, isPending, isError, error, refetch } =
    useFetchAuditEvents(params);

  const exportMutation = useExportAuditEvents();

  const handleTextFilterChange =
    (field: FilterField): ChangeEventHandler<HTMLInputElement> =>
    (event) =>
      setFilters((prev) => ({ ...prev, [field]: event.target.value }));

  const handleSelectFilterChange =
    (field: SelectFilterField) => (value: string) =>
      setFilters((prev) => ({
        ...prev,
        [field]: value === AllOptionValue ? '' : value,
      }));

  const handleSearch = (nextFilters = filters) => {
    setAppliedFilters(nextFilters);
    setPage(1);
  };

  const handleFilterKeyDown: KeyboardEventHandler<HTMLElement> = (event) => {
    if (
      event.key === 'Enter' &&
      event.target instanceof HTMLInputElement &&
      event.target.id.startsWith('audit-')
    ) {
      event.preventDefault();
      handleSearch();
    }
  };

  const handleSearchClick = () => handleSearch();

  const handleReset = () => {
    setFilters(InitialFilters);
    handleSearch(InitialFilters);
  };

  const handleRetry = () => {
    refetch();
  };

  const handlePageChange = useCallback(
    (nextPage: number, nextPageSize: number) => {
      setPage(nextPage);
      setPageSize(nextPageSize);
    },
    [],
  );

  const handleExport = () => {
    exportMutation.mutate(buildAuditQueryParams(appliedFilters), {
      onSuccess: ({ blob, filename }) => downloadFileFromBlob(blob, filename),
    });
  };

  const handleRowActivate = (event: KeyboardEvent<HTMLElement>) => {
    if (event.key !== 'Enter' && event.key !== ' ') {
      return;
    }
    event.preventDefault();
    navigate(`${Routes.AdminAudit}/${event.currentTarget.dataset.seq}`);
  };

  const handleRowClick = (seq: number) => () =>
    navigate(`${Routes.AdminAudit}/${seq}`);

  const renderBody = () => {
    if (isPending) {
      return (
        <TableRow>
          <TableCell colSpan={Columns.length} className={MessageCellClass}>
            {t('common.loading')}
          </TableCell>
        </TableRow>
      );
    }
    if (isError || !data) {
      return (
        <TableRow>
          <TableCell colSpan={Columns.length} className={MessageCellClass}>
            <span
              className="mr-2 break-words"
              role="alert"
              data-testid="audit-events-load-error"
            >
              {t('admin.audit.loadFailed')}
              {error instanceof Error && error.message
                ? `: ${error.message}`
                : ''}
            </span>
            <Button variant="ghost" onClick={handleRetry}>
              {t('admin.audit.retry')}
            </Button>
          </TableCell>
        </TableRow>
      );
    }
    if (!data.items.length) {
      return (
        <TableRow>
          <TableCell colSpan={Columns.length} className={MessageCellClass}>
            {t('admin.audit.emptyEvents')}
          </TableCell>
        </TableRow>
      );
    }
    return data.items.map((event) => {
      const categoryLabel = t(getAuditCategoryKey(event.category));
      const failed = isAuditEventFailed(event);
      return (
        <TableRow
          key={event.seq}
          className="cursor-pointer"
          tabIndex={0}
          data-seq={event.seq}
          onClick={handleRowClick(event.seq)}
          onKeyDown={handleRowActivate}
        >
          <TableCell className="whitespace-nowrap">{event.seq}</TableCell>
          <TableCell className="whitespace-nowrap">
            {dayjs(event.time).format('YYYY-MM-DD HH:mm:ss')}
          </TableCell>
          <TableCell>
            <CellText value={event.user_id} maxWidth="max-w-48" />
          </TableCell>
          <TableCell>
            <CellText value={event.tenant_id} maxWidth="max-w-40" />
          </TableCell>
          <TableCell>
            <CellText value={event.role} maxWidth="max-w-32" />
          </TableCell>
          <TableCell>
            <CellText value={categoryLabel} maxWidth="max-w-36" />
          </TableCell>
          <TableCell>
            <CellText
              value={getAuditOperationText(event)}
              maxWidth="max-w-72"
              font="font-mono text-xs"
            />
          </TableCell>
          <TableCell>
            <CellText
              value={getAuditResourceText(event)}
              maxWidth="max-w-48"
            />
          </TableCell>
          <TableCell>
            <Badge variant={failed ? 'destructive' : 'success'}>
              {failed ? t('admin.audit.failed') : t('admin.audit.success')}
            </Badge>
          </TableCell>
          <TableCell className="whitespace-nowrap">
            {event.duration_ms} ms
          </TableCell>
          <TableCell>
            <CellText value={event.ip} maxWidth="max-w-36" />
          </TableCell>
        </TableRow>
      );
    });
  };

  const selectOptions = [AllOptionValue, ...AuditCategories].map(
    toSelectOption((value) =>
      value === AllOptionValue
        ? t('admin.audit.all')
        : t(getAuditCategoryKey(value)),
    ),
  );
  const resultOptions = [AllOptionValue, ...ResultOptions].map(
    toSelectOption((value) =>
      value === AllOptionValue
        ? t('admin.audit.all')
        : t(`admin.audit.${value}`),
    ),
  );

  const inputClass =
    'h-10 min-w-0 w-full bg-bg-input border-border-button dark:bg-bg-input dark:border-border-button';
  const labelClass = 'mb-1 block text-sm text-text-secondary';

  return (
    <div className="space-y-4">
      <section className="rounded-lg border border-border-button bg-bg-card p-4">
        <div className="mb-2 font-bold">{t('admin.audit.chainTitle')}</div>
        <AuditChainStatus />
      </section>

      <section
        data-testid="audit-filters"
        className="grid min-w-0 grid-cols-[repeat(auto-fit,minmax(min(100%,13rem),1fr))] items-end gap-x-4 gap-y-3"
        onKeyDown={handleFilterKeyDown}
      >
        <div className="min-w-0">
          <label className={labelClass} htmlFor="audit-from">
            {t('admin.audit.from')}
          </label>
          <Input
            id="audit-from"
            type="datetime-local"
            className={inputClass + ' dark:[color-scheme:dark]'}
            value={filters.from}
            max={filters.to || undefined}
            onChange={handleTextFilterChange('from')}
          />
        </div>

        <div className="min-w-0">
          <label className={labelClass} htmlFor="audit-to">
            {t('admin.audit.to')}
          </label>
          <Input
            id="audit-to"
            type="datetime-local"
            className={inputClass + ' dark:[color-scheme:dark]'}
            value={filters.to}
            min={filters.from || undefined}
            onChange={handleTextFilterChange('to')}
          />
        </div>

        {TextFilterFields.map(({ field, label }) => (
          <div key={field} className="min-w-0">
            <label className={labelClass} htmlFor={`audit-${field}`}>
              {t(label)}
            </label>
            <Input
              id={`audit-${field}`}
              className={inputClass}
              value={filters[field]}
              onChange={handleTextFilterChange(field)}
            />
          </div>
        ))}

        <div className="min-w-0">
          <label className={labelClass} htmlFor="audit-category">
            {t('admin.audit.category')}
          </label>
          <SelectWithSearch
            triggerId="audit-category"
            triggerClassName={inputClass}
            value={filters.category || AllOptionValue}
            onChange={handleSelectFilterChange('category')}
            options={selectOptions}
          />
        </div>

        <div className="min-w-0">
          <label className={labelClass} htmlFor="audit-result">
            {t('admin.audit.result')}
          </label>
          <SelectWithSearch
            triggerId="audit-result"
            triggerClassName={inputClass}
            value={filters.result || AllOptionValue}
            onChange={handleSelectFilterChange('result')}
            options={resultOptions}
          />
        </div>

        <div
          data-testid="audit-filter-actions"
          className="col-span-full flex min-w-0 flex-wrap justify-end gap-2"
        >
          <Button className="h-10" onClick={handleSearchClick}>
            <LucideSearch />
            {t('admin.audit.search')}
          </Button>
          <Button className="h-10" variant="outline" onClick={handleReset}>
            {t('admin.audit.reset')}
          </Button>
          <Button
            className="h-10"
            variant="outline"
            loading={exportMutation.isPending}
            disabled={exportMutation.isPending}
            onClick={handleExport}
          >
            <LucideDownload />
            {exportMutation.isPending
              ? t('admin.audit.exporting')
              : t('admin.audit.export')}
          </Button>
        </div>
      </section>

      <div data-testid="audit-event-table" className="min-w-0">
        <Table
          className="min-w-[1120px]"
          rootClassName="max-w-full overflow-x-auto"
        >
          <colgroup>
            {Columns.map(({ key, width }) => (
              <col key={key} className={width} />
            ))}
          </colgroup>
          <TableHeader>
            <TableRow>
              {Columns.map(({ key }) => (
                <TableHead key={key} className="whitespace-nowrap">
                  {t(`admin.audit.${key}`)}
                </TableHead>
              ))}
            </TableRow>
          </TableHeader>
          <TableBody>{renderBody()}</TableBody>
        </Table>
      </div>

      {/* No count is known for a request that failed, so none is shown. */}
      {!isError && (
        <div className="flex items-center justify-end">
          <HanhaiMingweiPagination
            current={page}
            pageSize={pageSize}
            total={data?.total ?? 0}
            onChange={handlePageChange}
          />
        </div>
      )}
    </div>
  );
}

export default AuditEventList;
