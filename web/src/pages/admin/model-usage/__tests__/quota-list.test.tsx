import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';

import { TooltipProvider } from '@/components/ui/tooltip';

import QuotaList from '../quota-list';

// The shared Input loads the app i18n config, which cannot initialise once
// react-i18next is mocked below; a plain input is all the list needs. The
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
    disabled,
    onChange,
    options,
  }: {
    triggerId?: string;
    value: string;
    disabled?: boolean;
    onChange?: (value: string) => void;
    options: { label: string; value: string }[];
  }) => (
    <select
      id={triggerId}
      value={value}
      disabled={disabled}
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

jest.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, options?: Record<string, unknown>) =>
      options ? `${key}:${JSON.stringify(options)}` : key,
  }),
}));

const Quota = (
  overrides: Partial<AdminService.ModelQuota>,
): AdminService.ModelQuota => ({
  id: 'q1',
  tenant_id: '',
  user_id: '',
  model_id: '',
  period: 'month',
  max_tokens: 100000,
  max_calls: 0,
  update_date: '2026-12-13T09:00:00+08:00',
  ...overrides,
});

// What the list reads in place of the hooks.
let mockQuotaList:
  | { items: AdminService.ModelQuota[]; total: number }
  | undefined;
let mockQuotaListState: 'pending' | 'ready' | 'error' = 'ready';

// The usage report is not the list's to ask for: the quotas come with what
// they have used.
const mockUseFetchModelUsage = jest.fn<
  unknown,
  [AdminService.ModelUsageParams]
>();
const mockUseFetchModelQuotas = jest.fn(() => ({
  data: mockQuotaList,
  isPending: mockQuotaListState === 'pending',
  isError: mockQuotaListState === 'error',
  error: new Error('store is away'),
  refetch: jest.fn(),
}));
const mockSetQuota = jest.fn();
const mockDeleteQuota = jest.fn();

jest.mock('@/hooks/use-admin-model-usage', () => ({
  useFetchModelUsage: (params: AdminService.ModelUsageParams) =>
    mockUseFetchModelUsage(params),
  useFetchModelQuotas: () => mockUseFetchModelQuotas(),
  useSetModelQuota: () => ({
    mutate: (...args: unknown[]) => mockSetQuota(...args),
    isPending: false,
  }),
  useDeleteModelQuota: () => ({
    mutate: (...args: unknown[]) => mockDeleteQuota(...args),
  }),
}));

const renderList = () =>
  render(
    <QueryClientProvider client={new QueryClient()}>
      <TooltipProvider>
        <QuotaList />
      </TooltipProvider>
    </QueryClientProvider>,
  );

const setField = (label: string, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });

beforeEach(() => {
  jest.clearAllMocks();
  mockQuotaList = undefined;
  mockQuotaListState = 'ready';
});

it('names what an open scope stands for and what an unlimited limit is', async () => {
  mockQuotaList = { items: [Quota({})], total: 1 };
  renderList();

  expect(
    await screen.findByText('admin.modelGateway.wildcards.tenant_id'),
  ).toBeInTheDocument();
  expect(
    screen.getByText('admin.modelGateway.wildcards.user_id'),
  ).toBeInTheDocument();
  expect(
    screen.getByText('admin.modelGateway.wildcards.model_id'),
  ).toBeInTheDocument();
  expect(
    screen.getByText('admin.modelGateway.periodOptions.month'),
  ).toBeInTheDocument();
  expect(screen.getByText('admin.modelGateway.unlimited')).toBeInTheDocument();
});

it('shows what each quota has spent in its current period, as the server says', async () => {
  mockQuotaList = {
    items: [
      Quota({
        tenant_id: 'team-1',
        user_id: 'user-1',
        model_id: 'model-1',
        max_tokens: 100,
        used_tokens: 80,
        used_calls: 7,
        period_start: '2026-12-01T00:00:00+08:00',
      }),
    ],
    total: 1,
  };
  renderList();

  expect(await screen.findByText('80 / 100')).toBeInTheDocument();
  expect(
    screen.getByText('7 / admin.modelGateway.unlimited'),
  ).toBeInTheDocument();
  // The usage is counted from the day the server says the period began.
  expect(screen.getByTestId('quota-used-tokens')).toHaveAttribute(
    'title',
    'admin.modelGateway.usedSince:{"date":"2026-12-01"}',
  );
  // No report of the usage is asked for: the quotas come with what they used.
  expect(mockUseFetchModelUsage).not.toHaveBeenCalled();
});

it('marks a quota that is used up, so that the next call is refused', async () => {
  mockQuotaList = {
    items: [
      Quota({
        tenant_id: 'team-1',
        period: 'day',
        max_calls: 10,
        used_calls: 10,
        period_start: '2026-12-13T00:00:00+08:00',
      }),
    ],
    total: 1,
  };
  renderList();

  expect(await screen.findByText('10 / 10')).toHaveClass('text-state-error');
});

it('shows nothing for the usage a server does not tell', async () => {
  mockQuotaList = { items: [Quota({ model_id: 'model-1' })], total: 1 };
  renderList();

  await screen.findByText('admin.modelGateway.wildcards.tenant_id');
  // One blank for each of the two usage columns, and no number in their place.
  expect(screen.getAllByText('-')).toHaveLength(2);
  expect(screen.getByTestId('quota-table')).not.toHaveTextContent('0 /');
  expect(screen.getByTestId('quota-table')).not.toHaveTextContent(
    'common.loading',
  );
});

it('does not send back what the server said was used when a quota is edited', async () => {
  mockQuotaList = {
    items: [
      Quota({
        tenant_id: 'team-1',
        used_tokens: 80,
        used_calls: 7,
        period_start: '2026-12-01T00:00:00+08:00',
      }),
    ],
    total: 1,
  };
  renderList();
  await waitFor(() =>
    expect(screen.getByTestId('quota-used-tokens')).toHaveTextContent('80 /'),
  );

  fireEvent.click(screen.getByTestId('quota-edit'));
  setField('admin.modelGateway.maxTokens', '1000');
  fireEvent.submit(document.querySelector('form')!);

  await waitFor(() => expect(mockSetQuota).toHaveBeenCalledTimes(1));
  expect(mockSetQuota.mock.calls[0][0]).toEqual({
    tenant_id: 'team-1',
    user_id: '',
    model_id: '',
    period: 'month',
    max_tokens: 1000,
    max_calls: 0,
  });
});

it('deletes a quota once it is confirmed', async () => {
  mockQuotaList = {
    items: [
      Quota({ id: 'q-1', tenant_id: 'team-1' }),
      Quota({ id: 'q-2', user_id: 'user-2' }),
    ],
    total: 2,
  };
  renderList();
  await screen.findByText('team-1');

  fireEvent.click(screen.getAllByTestId('quota-delete')[0]);

  const dialog = await screen.findByTestId('confirm-delete-dialog');
  expect(dialog).toHaveTextContent('admin.modelGateway.deleteQuota');
  expect(dialog).toHaveTextContent('team-1');
  expect(mockDeleteQuota).not.toHaveBeenCalled();

  fireEvent.click(screen.getByTestId('confirm-delete-dialog-confirm-btn'));

  expect(mockDeleteQuota).toHaveBeenCalledWith('q-1');
});

it('keeps the quota when the deletion is cancelled', async () => {
  mockQuotaList = { items: [Quota({ id: 'q-1' })], total: 1 };
  renderList();
  await screen.findByText('admin.modelGateway.wildcards.tenant_id');

  fireEvent.click(screen.getByTestId('quota-delete'));
  fireEvent.click(
    await screen.findByTestId('confirm-delete-dialog-cancel-btn'),
  );

  expect(mockDeleteQuota).not.toHaveBeenCalled();
});

it('creates a quota with the scope and limits that were typed', async () => {
  mockQuotaList = { items: [], total: 0 };
  renderList();
  await screen.findByText('admin.modelGateway.emptyQuotas');

  fireEvent.click(screen.getByTestId('quota-create'));

  setField('admin.modelGateway.tenantId', ' team-1 ');
  setField('admin.modelGateway.modelId', 'model-1');
  setField('admin.modelGateway.maxTokens', '1000');
  fireEvent.submit(document.querySelector('form')!);

  await waitFor(() => expect(mockSetQuota).toHaveBeenCalledTimes(1));
  expect(mockSetQuota).toHaveBeenCalledWith(
    {
      tenant_id: 'team-1',
      user_id: '',
      model_id: 'model-1',
      period: 'month',
      max_tokens: 1000,
      max_calls: 0,
    },
    expect.anything(),
  );
});

it('does not send a quota that limits nothing', async () => {
  mockQuotaList = { items: [], total: 0 };
  renderList();
  await screen.findByText('admin.modelGateway.emptyQuotas');

  fireEvent.click(screen.getByTestId('quota-create'));
  fireEvent.submit(document.querySelector('form')!);

  await screen.findByText('admin.modelGateway.limitRequired');
  expect(mockSetQuota).not.toHaveBeenCalled();
});

it('opens a stored quota with its scope kept and its limits editable', async () => {
  mockQuotaList = {
    items: [Quota({ tenant_id: 'team-1', period: 'day', max_calls: 30 })],
    total: 1,
  };
  renderList();
  await screen.findByText('team-1');

  fireEvent.click(screen.getByTestId('quota-edit'));

  expect(
    await screen.findByText('admin.modelGateway.editQuota'),
  ).toBeInTheDocument();
  expect(screen.getByLabelText('admin.modelGateway.tenantId')).toBeDisabled();
  expect(screen.getByLabelText('admin.modelGateway.tenantId')).toHaveValue(
    'team-1',
  );
  expect(screen.getByLabelText('admin.modelGateway.maxCalls')).toHaveValue(
    '30',
  );
  expect(screen.getByLabelText('admin.modelGateway.maxCalls')).toBeEnabled();
});

it('warns that a new quota replaces the one already on its scope', async () => {
  mockQuotaList = { items: [Quota({ tenant_id: 'team-1' })], total: 1 };
  renderList();
  await screen.findByText('team-1');

  fireEvent.click(screen.getByTestId('quota-create'));
  await screen.findByRole('dialog');
  expect(
    screen.queryByText('admin.modelGateway.scopeTaken'),
  ).not.toBeInTheDocument();

  setField('admin.modelGateway.tenantId', 'team-1');

  expect(screen.getByText('admin.modelGateway.scopeTaken')).toBeInTheDocument();
});

it("shows the server's message when the quotas cannot be read", async () => {
  mockQuotaListState = 'error';
  renderList();

  expect(await screen.findByTestId('quotas-load-error')).toHaveTextContent(
    'admin.modelGateway.quotasLoadFailed: store is away',
  );
});
