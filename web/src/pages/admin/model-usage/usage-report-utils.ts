/**
 * Pure helpers of the model usage report: the query sent for a set of
 * filters, the sorting of its rows, and its CSV export.
 *
 * A day is YYYY-MM-DD on the server's own calendar, which is the calendar the
 * gateway counts usage on. The server names the days a report covers when the
 * filters leave them open.
 */

import dayjs from 'dayjs';

/** What the inputs show. A field left empty matches everything. */
export type UsageFilters = {
  from: string;
  to: string;
  tenantId: string;
  userId: string;
  modelId: string;
  groupBy: AdminService.ModelUsageGrouping;
};

export const InitialUsageFilters: UsageFilters = {
  from: '',
  to: '',
  tenantId: '',
  userId: '',
  modelId: '',
  groupBy: 'day',
};

/** The most days one report covers, which is the server's own limit. */
export const MaxUsageReportDays = 366;

export type UsageFilterError = 'fromAfterTo' | 'rangeTooLong' | 'badDate';

const DayPattern = /^\d{4}-\d{2}-\d{2}$/;

/** The day of a date, in the calendar the date is written in. */
export function toDay(value: string | undefined): string {
  return value?.slice(0, 10) ?? '';
}

/** How many days a closed range covers, both ends included. */
export function daySpan(from: string, to: string): number {
  return dayjs(to).diff(dayjs(from), 'day') + 1;
}

/**
 * Checks a date range before it is sent. An empty end leaves it open, and the
 * server then counts to today; an empty start leaves the last thirty days.
 */
export function validateUsageFilters(
  filters: Pick<UsageFilters, 'from' | 'to'>,
): UsageFilterError | undefined {
  const { from, to } = filters;
  if ((from && !DayPattern.test(from)) || (to && !DayPattern.test(to))) {
    return 'badDate';
  }
  if (from && to && from > to) {
    return 'fromAfterTo';
  }
  if (from && to && daySpan(from, to) > MaxUsageReportDays) {
    return 'rangeTooLong';
  }
  return undefined;
}

/** The query for a set of filters: what is filled in, and nothing else. */
export function buildUsageQueryParams(
  filters: UsageFilters,
): AdminService.ModelUsageParams {
  return {
    from: filters.from || undefined,
    to: filters.to || undefined,
    tenant_id: filters.tenantId.trim() || undefined,
    user_id: filters.userId.trim() || undefined,
    model_id: filters.modelId.trim() || undefined,
    group_by: filters.groupBy,
  };
}

/** The key columns of the table, by grouping; the numbers follow them. */
export const UsageGroupingKeyColumns: Record<
  AdminService.ModelUsageGrouping,
  UsageKeyColumn[]
> = {
  day: ['day'],
  team: ['tenant_id'],
  user: ['tenant_id', 'user_id'],
  model: ['model_name', 'provider_name'],
  provider: ['provider_name'],
  type: ['model_type'],
};

export type UsageKeyColumn =
  | 'day'
  | 'tenant_id'
  | 'user_id'
  | 'model_name'
  | 'provider_name'
  | 'model_type';

export type UsageNumericColumn =
  | 'calls'
  | 'succeeded_calls'
  | 'polls'
  | 'prompt_tokens'
  | 'completion_tokens'
  | 'total_tokens'
  | 'elapsed_ms';

export const UsageNumericColumns: UsageNumericColumn[] = [
  'calls',
  'succeeded_calls',
  'polls',
  'prompt_tokens',
  'completion_tokens',
  'total_tokens',
  'elapsed_ms',
];

export type UsageColumn = UsageKeyColumn | UsageNumericColumn;

/** Every column of the table for a grouping, its key columns first. */
export function usageColumns(
  groupBy: AdminService.ModelUsageGrouping,
): UsageColumn[] {
  return [...UsageGroupingKeyColumns[groupBy], ...UsageNumericColumns];
}

export function isNumericColumn(
  column: UsageColumn,
): column is UsageNumericColumn {
  return (UsageNumericColumns as string[]).includes(column);
}

export type UsageSort = {
  column: UsageNumericColumn;
  descending: boolean;
};

export const InitialUsageSort: UsageSort = {
  column: 'total_tokens',
  descending: true,
};

/** The text a key column shows for a row. */
export function getUsageKeyText(
  row: AdminService.ModelUsageGroup,
  column: UsageKeyColumn,
): string {
  switch (column) {
    case 'day':
      return toDay(row.day);
    case 'model_name':
      // A model that was renamed is listed under its latest name.
      return row.model_name || row.model_id || '';
    default:
      return row[column] || '';
  }
}

/** The cells of one row in the table's order: the keys, then the numbers. */
export function usageRowCells(
  row: AdminService.ModelUsageGroup,
  groupBy: AdminService.ModelUsageGrouping,
): (string | number)[] {
  return [
    ...UsageGroupingKeyColumns[groupBy].map((column) =>
      getUsageKeyText(row, column),
    ),
    ...UsageNumericColumns.map((column) => row[column] ?? 0),
  ];
}

/** Tells two rows of one grouping apart. */
export function usageRowKey(
  row: AdminService.ModelUsageGroup,
  groupBy: AdminService.ModelUsageGrouping,
): string {
  switch (groupBy) {
    case 'day':
      return toDay(row.day);
    case 'team':
      return row.tenant_id ?? '';
    case 'user':
      return `${row.tenant_id ?? ''}|${row.user_id ?? ''}`;
    // Models are summed by id: two of them may share a name.
    case 'model':
      return row.model_id ?? '';
    case 'provider':
      return row.provider_name ?? '';
    case 'type':
      return row.model_type ?? '';
  }
}

/** Sorts the rows by one numeric column, most first or last, keeping ties in the server's order. */
export function sortUsageRows(
  rows: AdminService.ModelUsageGroup[],
  sort: UsageSort,
): AdminService.ModelUsageGroup[] {
  return [...rows].sort((a, b) => {
    const difference = (a[sort.column] ?? 0) - (b[sort.column] ?? 0);
    return sort.descending ? -difference : difference;
  });
}

/** A count as people read it: thousands kept apart. */
export function formatCount(value: number | undefined): string {
  return (value ?? 0).toLocaleString();
}

/** The time calls took: milliseconds up to a second, then seconds. */
export function formatElapsed(ms: number | undefined): string {
  const value = ms ?? 0;
  return value < 1000 ? `${value} ms` : `${(value / 1000).toFixed(1)} s`;
}

/** One CSV cell: quoted when it could be read as more than one. */
function csvCell(value: string | number): string {
  const text = String(value ?? '');
  return /[",\r\n]/.test(text) ? `"${text.replace(/"/g, '""')}"` : text;
}

/**
 * A CSV document. It starts with a byte order mark so that a spreadsheet
 * reads the headers in whatever language they are written in.
 */
export function buildCsv(
  header: string[],
  rows: (string | number)[][],
): string {
  return `\uFEFF${[
    header.map(csvCell).join(','),
    ...rows.map((row) => row.map(csvCell).join(',')),
  ].join('\r\n')}`;
}

/** The report as a CSV document; `label` names a column for its reader. */
export function buildUsageCsv(
  report: AdminService.ModelUsageReport,
  label: (column: UsageColumn) => string,
): string {
  return buildCsv(
    usageColumns(report.group_by).map(label),
    report.rows.map((row) => usageRowCells(row, report.group_by)),
  );
}

export function usageCsvFilename(
  report: AdminService.ModelUsageReport,
): string {
  return `model-usage-${toDay(report.from)}_${toDay(report.to)}-by-${report.group_by}.csv`;
}
