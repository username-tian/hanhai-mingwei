import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, renderHook, waitFor } from '@testing-library/react';
import { MemoryRouter, Route, Routes } from 'react-router';
import {
  ArtifactKeys,
  useFetchArtifactPage,
  useUpdateArtifactPage,
} from './use-knowledge-request';

const mockUpdateArtifactPage = jest.fn();
const mockSuccess = jest.fn();
const mockGetArtifactPage = jest.fn();

jest.mock('@/services/knowledge-service', () => ({
  __esModule: true,
  getArtifactPage: (...args: unknown[]) => mockGetArtifactPage(...args),
  updateArtifactPage: (...args: unknown[]) => mockUpdateArtifactPage(...args),
}));

// route-hook (imported by the hook chain) pulls in the app shell, which
// constructs a browser router at module scope.
jest.mock('@/routes', () => ({ Routes: {} }));

jest.mock('@/components/ui/message', () => ({
  __esModule: true,
  default: {
    success: (...args: unknown[]) => mockSuccess(...args),
    error: jest.fn(),
  },
}));

const DetailKey = ArtifactKeys.detail('kb-1', 'entity', 'place');
const Page = {
  slug: 'place',
  title: 'Place',
  page_type: 'entity',
  content_md_rendered: 'old',
  can_edit: true,
};

function pageClient() {
  const queryClient = new QueryClient({
    defaultOptions: { mutations: { retry: false } },
  });
  // `any` on purpose: files with jest.mock go through esbuild-jest's babel
  // pass, which cannot strip imported bindings used as type annotations.
  const wrapper = ({ children }: { children?: any }) => (
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={['/dataset/files/kb-1']}>
        <Routes>
          <Route path="/dataset/files/:id" element={children} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>
  );
  return { queryClient, wrapper };
}

function renderUpdate() {
  const { queryClient, wrapper } = pageClient();
  const { result } = renderHook(() => useUpdateArtifactPage(), { wrapper });
  return { queryClient, result };
}

type UpdateResult = {
  current: { updateArtifactPage: (...args: any[]) => Promise<unknown> };
};

const saveNewBody = (result: UpdateResult) =>
  act(async () => {
    await result.current.updateArtifactPage({
      pageType: 'entity',
      slug: 'place',
      body: { content_md: 'new', comments: '' },
    });
  });

const NewBody = { content_md: 'new', comments: '' };

describe('useUpdateArtifactPage', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    // What the save answers: the page as saved, saying nothing of whether it
    // may be edited.
    mockUpdateArtifactPage.mockResolvedValue({
      data: {
        code: 0,
        data: { ...Page, content_md_rendered: 'new', can_edit: false },
      },
    });
  });

  // Taken as it is, the editor turned read-only until the page was read again.
  it('keeps the permission to edit a page across its save', async () => {
    const { queryClient, result } = renderUpdate();
    queryClient.setQueryData(DetailKey, Page);

    await saveNewBody(result);

    expect(mockUpdateArtifactPage).toHaveBeenCalledWith(
      'kb-1',
      'entity',
      'place',
      NewBody,
    );
    expect(queryClient.getQueryData(DetailKey)).toMatchObject({
      content_md_rendered: 'new',
      can_edit: true,
    });
  });

  it('stores a saved page as it came when none was read before', async () => {
    const { queryClient, result } = renderUpdate();

    await saveNewBody(result);

    expect(queryClient.getQueryData(DetailKey)).toMatchObject({
      content_md_rendered: 'new',
      can_edit: false,
    });
  });
});

describe('Wiki page reads after save', () => {
  it('rechecks edit permission and reopens the saved body with a fresh cache', async () => {
    const saved = { ...Page, content_md_rendered: 'new', can_edit: false };
    mockGetArtifactPage
      .mockResolvedValueOnce({ data: { code: 0, data: Page } })
      .mockResolvedValue({ data: { code: 0, data: saved } });
    mockUpdateArtifactPage.mockResolvedValue({
      data: { code: 0, data: saved },
    });
    const { wrapper } = pageClient();
    const view = renderHook(
      () => ({
        ...useFetchArtifactPage(Page),
        updateArtifactPage: useUpdateArtifactPage().updateArtifactPage,
      }),
      { wrapper },
    );
    await waitFor(() => expect(view.result.current.data).toEqual(Page));
    await saveNewBody(view.result);
    await waitFor(() => expect(view.result.current.data).toEqual(saved));
    view.unmount();

    const reopened = renderHook(() => useFetchArtifactPage(Page), {
      wrapper: pageClient().wrapper,
    });
    await waitFor(() => expect(reopened.result.current.data).toEqual(saved));
    expect(mockGetArtifactPage).toHaveBeenLastCalledWith(
      'kb-1',
      'entity',
      'place',
    );
  });

  it('rejects an error response even if a page is included and allows retry', async () => {
    mockGetArtifactPage
      .mockResolvedValueOnce({ data: { code: 100, data: Page } })
      .mockResolvedValueOnce({ data: { code: 0, data: Page } });
    const { result } = renderHook(() => useFetchArtifactPage(Page), {
      wrapper: pageClient().wrapper,
    });
    await waitFor(() => expect(result.current.data).toBeNull());
    await act(async () => {
      await result.current.refetch();
    });
    await waitFor(() => expect(result.current.data).toEqual(Page));
  });
});
