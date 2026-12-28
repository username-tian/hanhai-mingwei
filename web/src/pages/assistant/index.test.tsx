import { QueryClient, QueryClientProvider, useQueryClient } from '@tanstack/react-query';
import { render, screen } from '@testing-library/react';
import { MemoryRouter, Route, Routes } from 'react-router';
import AssistantHomePage from './index';

jest.mock('react-i18next', () => ({ useTranslation: () => ({ t: (key: string) => key }) }));
jest.mock('@/routes', () => ({
  Routes: { AgentExplore: '/agent/:id/explore' },
}));
jest.mock('@/components/ui/button', () => ({ Button: 'button' }));
jest.mock('@/components/ui/spin', () => ({ Spin: () => <span>Loading</span> }));
jest.mock('@/layouts/components/app-sidebar/navigation', () => ({
  rememberBuiltinHomeCanvasId: jest.fn(),
}));
jest.mock('@/hooks/use-agent-request', () => ({
  AgentKeys: { detail: (id: string) => ['test-agent-detail', id] },
  useFetchBuiltinHomeAgent: () => ({
    data: { id: 'test-home', title: 'Ready assistant' },
    loading: false,
    error: null,
  }),
}));

function FirstDestinationRender() {
  const queryClient = useQueryClient();
  const { title } =
    queryClient.getQueryData<{ title: string }>([
      'test-agent-detail',
      'test-home',
    ]) ?? {};
  return <span>{title ?? 'Generic chat rendered'}</span>;
}

test('the destination receives agent detail before its first render', async () => {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <MemoryRouter initialEntries={['/assistant']}>
        <Routes>
          <Route path="/assistant" element={<AssistantHomePage />} />
          <Route path="/agent/:id/explore" element={<FirstDestinationRender />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
  expect(await screen.findByText('Ready assistant')).toBeInTheDocument();
  expect(screen.queryByText('Generic chat rendered')).not.toBeInTheDocument();
});
