import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';

import { TooltipProvider } from '@/components/ui/tooltip';
import { downloadFileFromBlob } from '@/utils/file-util';

import UsageReport from '../usage-report';

// The shared Input loads the app i18n config, which cannot initialise once
// react-i18next is mocked below; a plain input is all the report needs. The
// select becomes a native one, so a change is one event.
jest.mock('@/components/ui/input', () => ({
  Input: (props: React.InputHTMLAttributes<HTMLInputElement>) => (
    <input {...props} />
  ),
}));
jest.mock('@/components/originui/select-with-search', () => ({
  SelectWithSearch: ({
    triggerId,
    value,
    onChange,
    options,
  }: {
    triggerId?: string;
    value: string;
    onChange?: (value: string) => void;
    options: { label: string; value: string }[];
  }) => (
    <select
      id={triggerId}
      value={value}
      onChange={(event) => onChange?.(event.target.value)}
    >
      {options.map((option) => (
        <option key={option.value} value={option.value}>
          {option.label}
        </option>
      ))}
    </select>
  ),
}));
jest.mock('@/utils/file-util', () => ({ downloadFileFromBlob: jest.fn() }));

jest.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, options?: Record<string, unknown>) =>
      options ? `${key}:${JSON.stringify(options)}` : key,
  }),
}));

const mockRefetch = jest.fn();

// What the page reads in place of the report hook.
let mockReportState: {
  data?: AdminService.ModelUsageReport;
  isPending?: boolean;
  isError?: boolean;
  error?: Error;
};

// The page calls it with the query it asks for.
const mockUseFetchModelUsage = jest
  .fn<unknown, [AdminService.ModelUsageParams]>()
  .mockImplementation(() => ({
    data: mockReportState.data,
    isPending: mockReportState.isPending,
    isError: mockReportState.isError,
    error: mockReportState.error,
    refetch: mockRefetch,
  }));

jest.mock('@/hooks/use-admin-model-usage', () => ({
  useFetchModelUsage: (params: AdminService.ModelUsageParams) =>
    mockUseFetchModelUsage(params),
}));

const mockDownloadFileFromBlob = downloadFileFromBlob as jest.Mock;

const Row = (
  overrides: Partial<AdminService.ModelUsageGroup>,
): AdminService.ModelUsageGroup => ({
  calls: 0,
  succeeded_calls: 0,
  polls: 0,
  prompt_tokens: 0,
  completion_tokens: 0,
  total_tokens: 0,
  elapsed_ms: 0,
  ...overrides,
});

const Report = (): AdminService.ModelUsageReport => ({
  group_by: 'day',
  from: '2026-11-14T00:00:00+08:00',
  to: '2026-12-13T00:00:00+08:00',
  rows: [
    Row({
      day: '2026-12-12T00:00:00+08:00',
      calls: 2,
      polls: 1,
      total_tokens: 300,
    }),
    Row({ day: '2026-12-13T00:00:00+08:00', calls: 5, total_tokens: 100 }),
  ],
  total: Row({
    calls: 7,
    polls: 1,
    prompt_tokens: 250,
    completion_tokens: 150,
    total_tokens: 400,
  }),
});

const lastQuery = () =>
  mockUseFetchModelUsage.mock.calls[
    mockUseFetchModelUsage.mock.calls.length - 1
  ][0];

const ReportWithProviders = () => (
  <QueryClientProvider client={new QueryClient()}>
    <TooltipProvider>
      <UsageReport />
    </TooltipProvider>
  </QueryClientProvider>
);

const renderReport = () => render(<ReportWithProviders />);

const readBlob = (blob: Blob) =>
  new Promise<string>((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(reader.result as string);
    reader.onerror = () => reject(reader.error);
    reader.readAsText(blob);
  });

const changeInput = (label: string, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });

const numericColumn = (column: string) =>
  screen.getAllByTestId(`usage-cell-${column}`).map((node) => node.textContent);

beforeEach(() => {
  jest.clearAllMocks();
  mockReportState = { data: Report(), isPending: false };
});

it('opens with the report the server picks the days of', async () => {
  renderReport();

  expect(
    await screen.findByText(
      'admin.modelGateway.coveredDays:{"from":"2026-11-14","to":"2026-12-13"}',
    ),
  ).toBeInTheDocument();
  expect(mockUseFetchModelUsage).toHaveBeenCalledWith({ group_by: 'day' });
  expect(screen.getByTestId('usage-total-calls')).toHaveTextContent('7');
  expect(screen.getByTestId('usage-total-polls')).toHaveTextContent('1');
  expect(screen.getByTestId('usage-total-total_tokens')).toHaveTextContent(
    '400',
  );
  expect(screen.getByTestId('usage-table')).toHaveTextContent('2026-12-12');
});

it('sends the filters on search and leaves the empty ones out', async () => {
  renderReport();
  await screen.findByTestId('usage-total-calls');

  changeInput('admin.modelGateway.tenantId', ' team-1 ');
  changeInput('admin.modelGateway.modelId', 'm-9');
  // Typing alone asks for nothing new.
  expect(lastQuery()).toEqual({ group_by: 'day' });

  fireEvent.click(screen.getByTestId('usage-search'));

  expect(lastQuery()).toEqual({
    tenant_id: 'team-1',
    model_id: 'm-9',
    group_by: 'day',
  });
});

it('goes back to the open report on reset', async () => {
  renderReport();
  await screen.findByTestId('usage-total-calls');

  changeInput('admin.modelGateway.tenantId', 'team-1');
  fireEvent.click(screen.getByTestId('usage-search'));
  expect(lastQuery().tenant_id).toBe('team-1');

  fireEvent.click(screen.getByTestId('usage-reset'));

  expect(lastQuery()).toEqual({ group_by: 'day' });
  expect(screen.getByLabelText('admin.modelGateway.tenantId')).toHaveValue('');
});

it('refuses a range that ends before it starts and keeps the last report', async () => {
  renderReport();
  await screen.findByTestId('usage-total-calls');

  changeInput('admin.modelGateway.from', '2026-12-02');
  changeInput('admin.modelGateway.to', '2026-12-01');
  fireEvent.click(screen.getByTestId('usage-search'));

  expect(screen.getByTestId('usage-filter-error')).toHaveTextContent(
    'admin.modelGateway.fromAfterTo',
  );
  // The report on screen is still the one asked for before.
  expect(lastQuery()).toEqual({ group_by: 'day' });
});

it('refuses a range longer than the server counts', async () => {
  renderReport();
  await screen.findByTestId('usage-total-calls');

  changeInput('admin.modelGateway.from', '2025-01-01');
  changeInput('admin.modelGateway.to', '2026-01-02');
  fireEvent.click(screen.getByTestId('usage-search'));

  expect(screen.getByTestId('usage-filter-error')).toHaveTextContent(
    'admin.modelGateway.rangeTooLong:{"days":366}',
  );
  expect(lastQuery()).toEqual({ group_by: 'day' });
});

it('switches the grouping at once and follows its columns', async () => {
  const { rerender } = renderReport();
  await screen.findByTestId('usage-total-calls');

  changeInput('admin.modelGateway.grouping', 'provider');

  await waitFor(() => expect(lastQuery()).toEqual({ group_by: 'provider' }));

  // The server answers with the providers, and no day column.
  mockReportState = {
    data: {
      ...Report(),
      group_by: 'provider',
      rows: [Row({ provider_name: 'OpenAI', calls: 7 })],
    },
  };
  rerender(<ReportWithProviders />);

  expect(
    await screen.findByText('admin.modelGateway.columns.provider_name'),
  ).toBeInTheDocument();
  expect(
    screen.queryByText('admin.modelGateway.columns.day'),
  ).not.toBeInTheDocument();
  expect(screen.getByText('OpenAI')).toBeInTheDocument();
});

it('puts the largest number first and turns the sort around on click', async () => {
  renderReport();
  await screen.findByTestId('usage-total-calls');

  // Largest first: 300 then 100. Every number moves with its row.
  expect(numericColumn('total_tokens')).toEqual(['300', '100']);
  expect(numericColumn('calls')).toEqual(['2', '5']);
  expect(
    screen.getByTestId('usage-sort-total_tokens').closest('th'),
  ).toHaveAttribute('aria-sort', 'descending');

  fireEvent.click(screen.getByTestId('usage-sort-total_tokens'));

  expect(numericColumn('total_tokens')).toEqual(['100', '300']);
  expect(numericColumn('calls')).toEqual(['5', '2']);
  expect(
    screen.getByTestId('usage-sort-total_tokens').closest('th'),
  ).toHaveAttribute('aria-sort', 'ascending');
});

it('exports the rows as a CSV in the order the table shows them', async () => {
  renderReport();
  await screen.findByTestId('usage-total-calls');

  fireEvent.click(screen.getByTestId('usage-export'));

  const [blob, filename] = mockDownloadFileFromBlob.mock.calls[0];
  expect(filename).toBe('model-usage-2026-11-14_2026-12-13-by-day.csv');
  expect(blob.type).toBe('text/csv;charset=utf-8');
  const columns = [
    'day',
    'calls',
    'succeeded_calls',
    'polls',
    'prompt_tokens',
    'completion_tokens',
    'total_tokens',
    'elapsed_ms',
  ].map((column) => `admin.modelGateway.columns.${column}`);
  const table = [
    columns.join(','),
    // Sorted by total tokens, largest first.
    '2026-12-12,2,0,1,0,0,300,0',
    '2026-12-13,5,0,0,0,0,100,0',
  ].join('\r\n');
  // The reader strips the byte order mark; the file is three bytes longer
  // than the text, which is the mark.
  expect(await readBlob(blob)).toBe(table);
  expect(blob.size).toBe(new Blob([table]).size + 3);
});

it('shows the loading state until the report arrives', () => {
  mockReportState = { isPending: true };
  renderReport();

  expect(screen.getByTestId('usage-total-calls')).toHaveTextContent('-');
  expect(screen.queryByTestId('usage-cell-calls')).not.toBeInTheDocument();
  expect(screen.getByTestId('usage-export')).toBeDisabled();
});

it("shows the server's message with a way to retry when the report fails", () => {
  mockReportState = { isError: true, error: new Error('gateway is away') };
  renderReport();

  expect(screen.getByTestId('usage-load-error')).toHaveTextContent(
    'admin.modelGateway.loadFailed: gateway is away',
  );
  expect(screen.getByTestId('usage-export')).toBeDisabled();

  fireEvent.click(
    screen.getByRole('button', { name: 'admin.modelGateway.retry' }),
  );
  expect(mockRefetch).toHaveBeenCalledTimes(1);
});

it('says so when nothing was used', async () => {
  mockReportState = { data: { ...Report(), rows: [] } };
  renderReport();

  expect(
    await screen.findByText('admin.modelGateway.empty'),
  ).toBeInTheDocument();
  expect(screen.getByTestId('usage-export')).toBeDisabled();
});
