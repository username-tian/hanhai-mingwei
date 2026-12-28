import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';

import { TooltipProvider } from '@/components/ui/tooltip';

import AuditEventList from '../audit-event-list';

// The shared Input loads the app i18n config, which cannot initialise once
// react-i18next is mocked below; a plain input is all the list needs.
jest.mock('@/components/ui/input', () => ({
  Input: (props: React.InputHTMLAttributes<HTMLInputElement>) => (
    <input {...props} />
  ),
}));
jest.mock('@/utils/file-util', () => ({ downloadFileFromBlob: jest.fn() }));

const mockNavigate = jest.fn();

const LongUserId = 'user-' + 'x'.repeat(300);

const Event = (overrides: Partial<AdminService.AuditEvent>) => ({
  event_id: 'e1',
  time: '2026-12-11T01:02:03Z',
  seq: 7,
  user_id: 'u1',
  tenant_id: 't1',
  role: 'admin',
  ip: '10.0.0.1',
  user_agent: '',
  auth_via: 'session',
  category: 'request',
  operation: 'POST /api/v1/datasets',
  api_path: '/api/v1/datasets',
  http_method: 'POST',
  status_code: 200,
  error: '',
  duration_ms: 12,
  request_id: '',
  session_id: '',
  resource_kind: '',
  resource_id: '',
  detail: null,
  incomplete: false,
  prev_hash: '',
  hash: '',
  ...overrides,
});

const mockListAuditEvents: jest.Mock = jest.fn(async () => ({
  data: {
    code: 0,
    message: 'success',
    data: {
      total: 3,
      items: [
        Event({
          seq: 7,
          category: 'authorization',
          operation: 'grant.set',
          api_path: '',
          http_method: '',
          resource_kind: 'dataset',
          resource_id: 'd1',
        }),
        Event({ seq: 6, user_id: LongUserId }),
        Event({
          seq: 5,
          category: 'future_category',
          api_path: '/api/v1/other',
          operation: 'POST /api/v1/other',
          status_code: 500,
          error: 'boom',
        }),
      ],
    },
  },
}));

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('react-router', () => ({
  useNavigate: () => mockNavigate,
}));

jest.mock('@/services/admin-service', () => ({
  // Resolved lazily: jest hoists this factory above the mock's declaration.
  listAuditEvents: (...args: unknown[]) => mockListAuditEvents(...args),
  getAuditChainStatus: async () => ({
    data: {
      code: 0,
      message: 'success',
      data: {
        head_seq: 7,
        head_hash: 'a'.repeat(64),
        checked: 7,
        whole: true,
        broken_seq: 0,
        reason: '',
      },
    },
  }),
  exportAuditEvents: jest.fn(),
  listAuditArchives: jest.fn(),
}));

const renderList = () =>
  render(
    <QueryClientProvider client={new QueryClient()}>
      <TooltipProvider>
        <AuditEventList />
      </TooltipProvider>
    </QueryClientProvider>,
  );

beforeEach(() => {
  mockNavigate.mockClear();
});

it('renders translated category labels and the operation text', async () => {
  renderList();

  expect(
    await screen.findByText('admin.audit.categoryOptions.authorization'),
  ).toBeInTheDocument();
  expect(
    screen.getByText('admin.audit.categoryOptions.request'),
  ).toBeInTheDocument();
  expect(screen.getByText('POST /api/v1/datasets')).toBeInTheDocument();
  expect(screen.getByText('grant.set')).toBeInTheDocument();
  expect(screen.getByText('dataset / d1')).toBeInTheDocument();
});

it('never shows a raw category value to the user', async () => {
  renderList();

  await screen.findByText('admin.audit.unknownCategory');
  expect(screen.queryByText('future_category')).not.toBeInTheDocument();
});

it('filters by operation and by the resource an event is about', async () => {
  renderList();
  await screen.findByText('admin.audit.chainWhole');

  fireEvent.change(document.getElementById('audit-operation')!, {
    target: { value: ' grant.set ' },
  });
  fireEvent.change(document.getElementById('audit-resourceKind')!, {
    target: { value: 'dataset' },
  });
  fireEvent.change(document.getElementById('audit-resourceId')!, {
    target: { value: 'kb-1' },
  });
  fireEvent.click(screen.getByRole('button', { name: 'admin.audit.search' }));

  expect(mockListAuditEvents).toHaveBeenLastCalledWith(
    expect.objectContaining({
      operation: 'grant.set',
      resource_kind: 'dataset',
      resource_id: 'kb-1',
    }),
  );
});

it('marks 5xx events as failed and shows the chain status separately', async () => {
  renderList();

  await screen.findByText('admin.audit.failed');
  expect(screen.getAllByText('admin.audit.failed')).toHaveLength(1);
  expect(screen.getAllByText('admin.audit.success')).toHaveLength(2);
  expect(screen.getByText('admin.audit.chainWhole')).toBeInTheDocument();
  expect(screen.getByText('a'.repeat(64))).toBeInTheDocument();
});

it('opens the detail page when a row is clicked', async () => {
  renderList();

  const firstCell = await screen.findByText('7');
  firstCell.closest('tr')!.click();

  await waitFor(() =>
    expect(mockNavigate).toHaveBeenCalledWith('/admin/audit/7'),
  );
});

it('gives long server text an overflow strategy', async () => {
  renderList();

  const userId = await screen.findByText(LongUserId);
  expect(userId.className.split(' ')).toContain('truncate');
  expect(userId).toHaveTextContent(LongUserId);
});

it('sends the applied filters and pagination to the list endpoint', async () => {
  renderList();

  await screen.findByText('POST /api/v1/datasets');
  expect(mockListAuditEvents).toHaveBeenCalledWith({ page: 1, page_size: 20 });
});

it('tells a failed request from a range without events', async () => {
  // The server answers HTTP 200 with a non-zero code when the audit store is
  // away, which must not read as a range that happens to be empty.
  mockListAuditEvents
    .mockResolvedValueOnce({
      data: {
        code: 500,
        message: 'the audit store is not configured',
        data: null,
      },
    })
    .mockResolvedValueOnce({
      data: { code: 0, message: 'success', data: { total: 0, items: [] } },
    });

  renderList();

  const failure = await screen.findByTestId('audit-events-load-error');
  expect(failure).toHaveTextContent(
    'admin.audit.loadFailed: the audit store is not configured',
  );
  expect(failure).toHaveAttribute('role', 'alert');
  // Nothing says the range is empty, and no total is claimed.
  expect(screen.queryByText('admin.audit.emptyEvents')).not.toBeInTheDocument();
  expect(screen.queryByText('pagination.total')).not.toBeInTheDocument();

  fireEvent.click(screen.getByRole('button', { name: 'admin.audit.retry' }));

  // Only an answer that arrived says the range has no events; its zero is real.
  expect(await screen.findByText('admin.audit.emptyEvents')).toBeInTheDocument();
  expect(screen.getByText('pagination.total')).toBeInTheDocument();
});
