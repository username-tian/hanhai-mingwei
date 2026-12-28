import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import {
  createCompilationJobs,
  getCompilationStatus,
} from '@/services/knowledge-service';
import { CompilationStatusStrip } from './status-strip';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));
jest.mock('@/hooks/use-knowledge-request', () => ({
  useKnowledgeBaseId: () => undefined,
}));
jest.mock('@/routes', () => ({ Routes: {} }));
jest.mock('@/services/knowledge-service', () => ({
  createCompilationJobs: jest.fn(),
  getCompilationStatus: jest.fn(),
}));
function show(items: unknown[]) {
  (getCompilationStatus as jest.Mock).mockResolvedValue({
    code: 0,
    data: { items },
  });
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  render(
    <QueryClientProvider client={client}>
      <CompilationStatusStrip datasetId="kb" />
    </QueryClientProvider>,
  );
}
it('only schedules configured missing work for the selected kind and reports rejection', async () => {
  (createCompilationJobs as jest.Mock).mockResolvedValue({ code: 403 });
  show([
    { kind: 'graph', state: 'unconfigured' },
    {
      kind: 'tree',
      state: 'missing',
      configured: true,
      docs_total: 3,
      can_backfill: true,
    },
  ]);
  const action = await screen.findByRole('button', {
    name: 'knowledgeCompilation.backfillMissing',
  });
  expect(screen.getByText(/0\/3/)).toBeInTheDocument();
  fireEvent.click(action);
  await waitFor(() =>
    expect(createCompilationJobs).toHaveBeenCalledWith('kb', {
      mode: 'missing',
      kinds: ['tree'],
    }),
  );
  expect(await screen.findByRole('alert')).toBeInTheDocument();
});
it('never offers repairs to viewers', async () => {
  show([
    { kind: 'wiki', state: 'merging', merging: 1 },
    { kind: 'tree', state: 'failed', failed: 1 },
    { kind: 'graph', state: 'unconfigured' },
  ]);
  expect(
    await screen.findByText('knowledgeCompilation.itemMerging'),
  ).toBeInTheDocument();
  expect(screen.queryByRole('button')).toBeNull();
});
