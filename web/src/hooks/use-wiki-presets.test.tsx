import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, renderHook, waitFor } from '@testing-library/react';
import { useFetchWikiPresets } from './use-compilation-template-request';

const mockList = jest.fn();

jest.mock('@/services/compilation-template-service', () => ({
  __esModule: true,
  listWikiPresets: () => mockList(),
}));
jest.mock('@/routes', () => ({ Routes: {} }));

function renderPresets() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderHook(() => useFetchWikiPresets(), {
    wrapper: ({ children }) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    ),
  });
}

describe('useFetchWikiPresets', () => {
  beforeEach(() => {
    mockList.mockReset();
  });

  it.each([{ data: [] }, { data: null }])(
    'accepts an empty preset list %j',
    async (body) => {
      mockList.mockResolvedValue({ data: { code: 0, ...body } });
      const { result } = renderPresets();
      await waitFor(() => expect(result.current.loading).toBe(false));
      expect(result.current.isError).toBe(false);
      expect(result.current.data).toEqual([]);
    },
  );

  it.each([
    { code: 1999 },
    { code: 100, data: false },
    { code: 0, data: [{ id: 'broken' }] },
  ])('allows retry after an unusable response %j', async (body) => {
    const presets = [
      { id: 'general', topic: 'general', instruction: '指示', example: '示例' },
    ];
    mockList
      .mockResolvedValueOnce({ data: body })
      .mockResolvedValueOnce({ data: { code: 0, data: presets } });

    const { result } = renderPresets();
    await waitFor(() => expect(result.current.loading).toBe(false));
    expect(result.current.isError).toBe(true);
    expect(result.current.data).toEqual([]);
    await act(async () => {
      await result.current.refetch();
    });
    await waitFor(() => expect(result.current.data).toEqual(presets));
    expect(result.current.isError).toBe(false);
  });
});
