import { useMemo, useState } from 'react';
import type { ChangeEventHandler, KeyboardEventHandler } from 'react';
import { useTranslation } from 'react-i18next';

import { LucideDownload, LucideSearch } from 'lucide-react';

import { TableSkeleton } from '@/components/table-skeleton';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { SelectWithSearch } from '@/components/originui/select-with-search';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { useFetchModelUsage } from '@/hooks/use-admin-model-usage';
import { downloadFileFromBlob } from '@/utils/file-util';

import { CellText } from '../components/cell-text';
import { getSortIcon } from '../utils';
import {
  InitialUsageFilters,
  InitialUsageSort,
  MaxUsageReportDays,
  type UsageColumn,
  type UsageFilterError,
  type UsageKeyColumn,
  type UsageNumericColumn,
  buildUsageCsv,
  buildUsageQueryParams,
  formatCount,
  formatElapsed,
  getUsageKeyText,
  isNumericColumn,
  sortUsageRows,
  toDay,
  usageColumns,
  usageCsvFilename,
  usageRowKey,
  validateUsageFilters,
} from './usage-report-utils';

type TextField = 'from' | 'to' | 'tenantId' | 'userId' | 'modelId';

type SortState = false | 'asc' | 'desc';

const TextFilterFields: {
  field: TextField;
  label: string;
  width: string;
}[] = [
  { field: 'tenantId', label: 'admin.modelGateway.tenantId', width: 'w-52' },
  { field: 'userId', label: 'admin.modelGateway.userId', width: 'w-52' },
  { field: 'modelId', label: 'admin.modelGateway.modelId', width: 'w-56' },
];

const UsageGroupings: AdminService.ModelUsageGrouping[] = [
  'day',
  'team',
  'user',
  'model',
  'provider',
  'type',
];

const FilterErrorKeys: Record<UsageFilterError, string> = {
  fromAfterTo: 'admin.modelGateway.fromAfterTo',
  rangeTooLong: 'admin.modelGateway.rangeTooLong',
  badDate: 'admin.modelGateway.badDate',
};

const KeyColumnWidths: Record<UsageKeyColumn, string> = {
  day: 'w-28',
  tenant_id: 'w-44',
  user_id: 'w-44',
  model_name: 'w-56',
  provider_name: 'w-44',
  model_type: 'w-28',
};

/** The numbers the strip sums up over every row. */
const TotalFields = [
  'calls',
  'polls',
  'prompt_tokens',
  'completion_tokens',
  'total_tokens',
] as const satisfies readonly (keyof AdminService.ModelUsageTotals)[];

const NumberCellClass = 'text-right tabular-nums whitespace-nowrap';
const MessageCellClass = 'h-24 text-center text-text-secondary';

const inputClass =
  'h-10 bg-bg-input border-border-button dark:bg-bg-input dark:border-border-button';
const labelClass = 'mb-1 block truncate text-sm text-text-secondary';

const toAriaSort = (state: SortState) =>
  state === 'desc' ? 'descending' : state === 'asc' ? 'ascending' : 'none';

// A model is listed by its name; the tooltip keeps its id readable.
function UsageKeyCell({
  row,
  column,
}: {
  row: AdminService.ModelUsageGroup;
  column: UsageKeyColumn;
}) {
  if (column === 'day') {
    return <>{toDay(row.day)}</>;
  }
  const text = getUsageKeyText(row, column);
  const tooltip =
    column === 'model_name' && row.model_id && row.model_id !== text
      ? `${text} · ${row.model_id}`
      : text;
  return (
    <CellText
      value={text}
      tooltip={tooltip}
      maxWidth={KeyColumnWidths[column]}
    />
  );
}

function UsageReport() {
  const { t } = useTranslation();

  // `filters` is what the inputs show; `appliedFilters` is what was last
  // submitted, so typing does not fire a request per keystroke.
  const [filters, setFilters] = useState(InitialUsageFilters);
  const [appliedFilters, setAppliedFilters] = useState(InitialUsageFilters);
  const [filterError, setFilterError] = useState<UsageFilterError>();
  const [sort, setSort] = useState(InitialUsageSort);

  const params = useMemo(
    () => buildUsageQueryParams(appliedFilters),
    [appliedFilters],
  );

  const {
    data: report,
    isPending,
    isError,
    error,
    refetch,
  } = useFetchModelUsage(params);

  const columns = usageColumns(appliedFilters.groupBy);

  const rows = useMemo(
    () => (report ? sortUsageRows(report.rows, sort) : []),
    [report, sort],
  );

  const handleTextFilterChange =
    (field: TextField): ChangeEventHandler<HTMLInputElement> =>
    (event) =>
      setFilters((prev) => ({ ...prev, [field]: event.target.value }));

  // The grouping is a switch rather than a filter, so it applies at once.
  const handleGroupingChange = (value: string) => {
    const groupBy = value as AdminService.ModelUsageGrouping;
    setFilters((prev) => ({ ...prev, groupBy }));
    setAppliedFilters((prev) => ({ ...prev, groupBy }));
  };

  const handleSearch = () => {
    const nextError = validateUsageFilters(filters);
    setFilterError(nextError);
    if (!nextError) {
      setAppliedFilters(filters);
    }
  };

  const handleReset = () => {
    setFilters(InitialUsageFilters);
    setFilterError(undefined);
    setAppliedFilters(InitialUsageFilters);
  };

  const handleFilterKeyDown: KeyboardEventHandler<HTMLElement> = (event) => {
    if (event.key === 'Enter') {
      event.preventDefault();
      handleSearch();
    }
  };

  const handleSort = (column: UsageNumericColumn) => () =>
    setSort((prev) =>
      prev.column === column
        ? { column, descending: !prev.descending }
        : { column, descending: true },
    );

  const handleRetry = () => {
    refetch();
  };

  const handleExport = () => {
    if (!report) {
      return;
    }
    // What leaves is what the table shows: the rows in their sorted order.
    const csv = buildUsageCsv({ ...report, rows }, (column) =>
      t(`admin.modelGateway.columns.${column}`),
    );
    downloadFileFromBlob(
      new Blob([csv], { type: 'text/csv;charset=utf-8' }),
      usageCsvFilename(report),
    );
  };

  const groupingOptions = UsageGroupings.map((groupBy) => ({
    label: t(`admin.modelGateway.groupBy.${groupBy}`),
    value: groupBy,
  }));

  const getSortState = (column: UsageNumericColumn): SortState =>
    sort.column === column ? (sort.descending ? 'desc' : 'asc') : false;

  const renderHead = (column: UsageColumn) => {
    const label = t(`admin.modelGateway.columns.${column}`);
    if (!isNumericColumn(column)) {
      return <TableHead key={column}>{label}</TableHead>;
    }
    const state = getSortState(column);
    return (
      <TableHead
        key={column}
        className={NumberCellClass}
        aria-sort={toAriaSort(state)}
      >
        <Button
          variant="ghost"
          className="hover:bg-transparent"
          onClick={handleSort(column)}
          data-testid={`usage-sort-${column}`}
        >
          {label}
          {getSortIcon(state)}
        </Button>
      </TableHead>
    );
  };

  const renderCell =
    (row: AdminService.ModelUsageGroup) => (column: UsageColumn) => {
      if (!isNumericColumn(column)) {
        return (
          <TableCell key={column}>
            <UsageKeyCell row={row} column={column} />
          </TableCell>
        );
      }
      return (
        <TableCell
          key={column}
          className={NumberCellClass}
          data-testid={`usage-cell-${column}`}
        >
          {column === 'elapsed_ms'
            ? formatElapsed(row[column])
            : formatCount(row[column])}
        </TableCell>
      );
    };

  const renderBody = () => {
    if (isPending) {
      return <TableSkeleton columnsLength={columns.length} />;
    }
    if (isError || !report) {
      return (
        <TableRow>
          <TableCell colSpan={columns.length} className={MessageCellClass}>
            <span className="mr-2" data-testid="usage-load-error">
              {t('admin.modelGateway.loadFailed')}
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
    if (!rows.length) {
      return (
        <TableRow>
          <TableCell colSpan={columns.length} className={MessageCellClass}>
            {t('admin.modelGateway.empty')}
          </TableCell>
        </TableRow>
      );
    }
    return rows.map((row) => (
      <TableRow key={usageRowKey(row, report.group_by)}>
        {columns.map(renderCell(row))}
      </TableRow>
    ));
  };

  return (
    <div className="space-y-4">
      <section
        className="grid grid-cols-[repeat(auto-fill,minmax(13rem,1fr))] items-end gap-x-4 gap-y-3"
        onKeyDown={handleFilterKeyDown}
      >
        <div>
          <label className={labelClass} htmlFor="usage-from">
            {t('admin.modelGateway.from')}
          </label>
          <Input
            id="usage-from"
            type="date"
            className={inputClass}
            value={filters.from}
            max={filters.to || undefined}
            onChange={handleTextFilterChange('from')}
          />
        </div>

        <div>
          <label className={labelClass} htmlFor="usage-to">
            {t('admin.modelGateway.to')}
          </label>
          <Input
            id="usage-to"
            type="date"
            className={inputClass}
            value={filters.to}
            min={filters.from || undefined}
            onChange={handleTextFilterChange('to')}
          />
        </div>

        {TextFilterFields.map(({ field, label, width }) => (
          <div key={field} className={`min-w-0 ${width}`}>
            <label className={labelClass} htmlFor={`usage-${field}`}>
              {t(label)}
            </label>
            <Input
              id={`usage-${field}`}
              className={inputClass}
              value={filters[field]}
              onChange={handleTextFilterChange(field)}
            />
          </div>
        ))}

        <div className="w-40">
          <label className={labelClass} htmlFor="usage-group-by">
            {t('admin.modelGateway.grouping')}
          </label>
          <SelectWithSearch
            triggerId="usage-group-by"
            triggerClassName={inputClass}
            value={filters.groupBy}
            onChange={handleGroupingChange}
            options={groupingOptions}
          />
        </div>

        <div className="flex gap-2">
          <Button
            className="h-10"
            onClick={handleSearch}
            data-testid="usage-search"
          >
            <LucideSearch />
            {t('common.search')}
          </Button>
          <Button
            className="h-10"
            variant="outline"
            onClick={handleReset}
            data-testid="usage-reset"
          >
            {t('common.reset')}
          </Button>
          <Button
            className="h-10"
            variant="outline"
            disabled={!report?.rows.length}
            onClick={handleExport}
            data-testid="usage-export"
          >
            <LucideDownload />
            {t('admin.modelGateway.exportCsv')}
          </Button>
        </div>

        {filterError && (
          <p
            role="alert"
            className="text-sm text-state-error"
            data-testid="usage-filter-error"
          >
            {t(FilterErrorKeys[filterError], { days: MaxUsageReportDays })}
          </p>
        )}
      </section>

      <section
        className="grid grid-cols-[repeat(auto-fit,minmax(10rem,1fr))] gap-3"
        data-testid="usage-totals"
      >
        {TotalFields.map((field) => (
          <div
            key={field}
            className="rounded-lg border border-border-button bg-bg-card p-4"
            data-testid={`usage-total-${field}`}
          >
            <div className="text-sm text-text-secondary">
              {t(`admin.modelGateway.columns.${field}`)}
            </div>
            <div className="mt-1 text-xl font-semibold tabular-nums">
              {report ? formatCount(report.total[field]) : '-'}
            </div>
          </div>
        ))}
      </section>

      {report && (
        <div className="text-sm text-text-secondary" data-testid="usage-window">
          {t('admin.modelGateway.coveredDays', {
            from: toDay(report.from),
            to: toDay(report.to),
          })}
        </div>
      )}

      <div className="overflow-x-auto" data-testid="usage-table">
        <Table>
          <colgroup>
            {columns.map((column) => (
              <col
                key={column}
                className={
                  isNumericColumn(column) ? 'w-32' : KeyColumnWidths[column]
                }
              />
            ))}
          </colgroup>
          <TableHeader>
            <TableRow>{columns.map(renderHead)}</TableRow>
          </TableHeader>
          <TableBody>{renderBody()}</TableBody>
        </Table>
      </div>
    </div>
  );
}

export default UsageReport;
