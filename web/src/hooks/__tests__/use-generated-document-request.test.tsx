import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, renderHook, waitFor } from '@testing-library/react';
import {
  GeneratedDocumentFormat,
  GeneratedDocumentStatus,
} from '@/interfaces/database/generated-document';
import {
  GeneratedDocumentKeys,
  GeneratedDocumentPages,
  GeneratedDocumentWatching,
  useAnotherReplyWord,
  useFetchGeneratedDocument,
  useFetchGeneratedDocuments,
  useGeneratedDocumentPolling,
  useRemakeGeneratedDocument,
  useReviseGeneratedDocument,
  useSaveGeneratedDocument,
  useTurnDocumentTasks,
} from '../use-generated-document-request';

jest.mock('@/services/generated-document-service', () => ({
  listGeneratedDocuments: jest.fn(),
  startReplyWordDocument: jest.fn(),
  fetchGeneratedDocument: jest.fn(),
  reviseGeneratedDocument: jest.fn(),
  regenerateGeneratedDocument: jest.fn(),
  saveGeneratedDocument: jest.fn(),
  downloadGeneratedDocument: jest.fn(),
}));

jest.mock('@/components/ui/message', () => ({
  __esModule: true,
  default: { error: jest.fn(), success: jest.fn() },
}));

const service = jest.requireMock('@/services/generated-document-service');

const pending = {
  id: 'doc-1',
  status: GeneratedDocumentStatus.Pending,
  format: GeneratedDocumentFormat.Pptx,
  size: 0,
  request: '做一份季度总结 PPT',
  created_at: '2026-12-13T08:00:00Z',
  expires_at: '2026-12-20T08:00:00Z',
  expired: false,
  saved: false,
};

const running = {
  ...pending,
  status: GeneratedDocumentStatus.Running,
};

const ready = {
  ...pending,
  status: GeneratedDocumentStatus.Ready,
  filename: '季度总结.pptx',
  mime_type:
    'application/vnd.openxmlformats-officedocument.presentationml.presentation',
  size: 2048,
  path: 'template',
  kind: 'slides',
  pages: [{ index: 1, url: '/api/v1/generated-documents/doc-1/pages/1' }],
};

// What a call answers: HTTP 200, and in the body's code whether it went well.
const answer = (document: unknown) => ({
  data: { code: 0, data: document },
});
const refused = (code: number, message: string) => ({
  response: { status: code, data: { code, message } },
});

function setUp() {
  const queryClient = new QueryClient({
    defaultOptions: {
      queries: { retry: false },
      mutations: { retry: false },
    },
  });
  const wrapper = ({ children }: { children: React.ReactNode }) => (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  );
  return { wrapper, queryClient };
}

beforeEach(() => {
  jest.clearAllMocks();
});

describe('useGeneratedDocumentPolling', () => {
  beforeEach(() => {
    jest.useFakeTimers();
  });
  afterEach(() => {
    jest.useRealTimers();
  });

  const advance = (ms: number) =>
    act(async () => {
      await jest.advanceTimersByTimeAsync(ms);
    });

  it('asks about a document while it is made and stops once it is ready', async () => {
    service.fetchGeneratedDocument
      .mockResolvedValueOnce(answer(pending))
      .mockResolvedValueOnce(answer(running))
      .mockResolvedValueOnce(answer(ready));
    const { wrapper, queryClient } = setUp();
    const { result } = renderHook(
      () => useGeneratedDocumentPolling('doc-1', true),
      { wrapper },
    );

    // The first wait is 1500 ms.
    await advance(1499);
    expect(service.fetchGeneratedDocument).not.toHaveBeenCalled();
    await advance(1);
    expect(service.fetchGeneratedDocument).toHaveBeenCalledTimes(1);
    // Each wait is 1.5 times the one before: 2250 ms, then 3375 ms.
    await advance(2249);
    expect(service.fetchGeneratedDocument).toHaveBeenCalledTimes(1);
    await advance(1);
    expect(service.fetchGeneratedDocument).toHaveBeenCalledTimes(2);
    await advance(3375);
    expect(service.fetchGeneratedDocument).toHaveBeenCalledTimes(3);

    expect(result.current.failure).toBeUndefined();
    expect(
      queryClient.getQueryData(GeneratedDocumentKeys.detail('doc-1')),
    ).toEqual(ready);
  });

  it('asks no more once the document is ready, however long one waits', async () => {
    service.fetchGeneratedDocument.mockResolvedValue(answer(ready));
    const { wrapper } = setUp();
    renderHook(() => useGeneratedDocumentPolling('doc-1', true), { wrapper });

    await advance(1500);
    await advance(10 * 60 * 1000);
    expect(service.fetchGeneratedDocument).toHaveBeenCalledTimes(1);
  });

  it('asks no more once the document failed', async () => {
    service.fetchGeneratedDocument.mockResolvedValue(
      answer({ ...pending, status: GeneratedDocumentStatus.Failed }),
    );
    const { wrapper } = setUp();
    renderHook(() => useGeneratedDocumentPolling('doc-1', true), { wrapper });

    await advance(1500);
    await advance(10 * 60 * 1000);
    expect(service.fetchGeneratedDocument).toHaveBeenCalledTimes(1);
  });

  it('stops asking when the caller goes away', async () => {
    service.fetchGeneratedDocument.mockResolvedValue(answer(pending));
    const { wrapper } = setUp();
    const { unmount } = renderHook(
      () => useGeneratedDocumentPolling('doc-1', true),
      { wrapper },
    );

    await advance(1500);
    expect(service.fetchGeneratedDocument).toHaveBeenCalledTimes(1);
    unmount();
    await advance(10 * 60 * 1000);
    expect(service.fetchGeneratedDocument).toHaveBeenCalledTimes(1);
  });

  it('keeps what was asked before the caller went away out of the cache', async () => {
    let resolveAsk: (value: ReturnType<typeof answer>) => void = () => {};
    service.fetchGeneratedDocument.mockImplementation(
      () =>
        new Promise((resolve) => {
          resolveAsk = resolve;
        }),
    );
    const { wrapper, queryClient } = setUp();
    const { unmount } = renderHook(
      () => useGeneratedDocumentPolling('doc-1', true),
      { wrapper },
    );

    await advance(1500);
    unmount();
    await act(async () => {
      resolveAsk(answer(ready));
    });

    expect(
      queryClient.getQueryData(GeneratedDocumentKeys.detail('doc-1')),
    ).toBeUndefined();
    await advance(10 * 60 * 1000);
    expect(service.fetchGeneratedDocument).toHaveBeenCalledTimes(1);
  });

  it('stops and says so when the server answers with an error', async () => {
    service.fetchGeneratedDocument.mockRejectedValue(
      refused(404, 'generated document not found'),
    );
    const { wrapper } = setUp();
    const { result } = renderHook(
      () => useGeneratedDocumentPolling('doc-1', true),
      { wrapper },
    );

    await advance(1500);
    await advance(10 * 60 * 1000);

    expect(service.fetchGeneratedDocument).toHaveBeenCalledTimes(1);
    expect(result.current.failure?.code).toBe(404);
    expect(result.current.failure?.message).toBe(
      'generated document not found',
    );
  });

  it('asks a few more times when nothing answers, then gives up until asked again', async () => {
    service.fetchGeneratedDocument.mockRejectedValue(
      new Error('Network Error'),
    );
    const { wrapper } = setUp();
    const { result } = renderHook(
      () => useGeneratedDocumentPolling('doc-1', true),
      { wrapper },
    );

    await advance(1500 + 2250 + 3375);
    await advance(10 * 60 * 1000);
    expect(service.fetchGeneratedDocument).toHaveBeenCalledTimes(3);
    expect(result.current.failure?.code).toBe(0);

    act(() => result.current.retry());
    expect(result.current.failure).toBeUndefined();
    await advance(1500);
    expect(service.fetchGeneratedDocument).toHaveBeenCalledTimes(4);
  });

  it('waits longer after each answer, but never longer than a cap', async () => {
    const askedAt: number[] = [];
    service.fetchGeneratedDocument.mockImplementation(() => {
      askedAt.push(Date.now());
      return Promise.resolve(answer(askedAt.length >= 8 ? ready : pending));
    });
    const { wrapper } = setUp();
    renderHook(() => useGeneratedDocumentPolling('doc-1', true), { wrapper });

    for (let index = 0; index < 8; index++) {
      await advance(10 * 1000);
    }

    expect(askedAt).toHaveLength(8);
    const waits = askedAt.slice(1).map((at, index) => at - askedAt[index]);
    expect(waits).toEqual([2250, 3375, 5063, 7594, 10000, 10000, 10000]);
  });

  it('asks nothing about a document that is not being made', async () => {
    service.fetchGeneratedDocument.mockResolvedValue(answer(ready));
    const { wrapper } = setUp();
    renderHook(() => useGeneratedDocumentPolling('doc-1', false), { wrapper });

    await advance(10 * 60 * 1000);
    expect(service.fetchGeneratedDocument).not.toHaveBeenCalled();
  });

  it('asks nothing without a document', async () => {
    const { wrapper } = setUp();
    renderHook(() => useGeneratedDocumentPolling(undefined, true), { wrapper });

    await advance(10 * 60 * 1000);
    expect(service.fetchGeneratedDocument).not.toHaveBeenCalled();
  });

  it('keeps a failure with the document it happened to', async () => {
    service.fetchGeneratedDocument.mockRejectedValue(
      refused(404, 'generated document not found'),
    );
    const { wrapper } = setUp();
    const { result, rerender } = renderHook(
      ({ documentId }: { documentId: string }) =>
        useGeneratedDocumentPolling(documentId, true),
      { wrapper, initialProps: { documentId: 'doc-1' } },
    );

    await advance(1500);
    expect(result.current.failure?.code).toBe(404);

    // Another document is asked about by the same caller.
    rerender({ documentId: 'doc-2' });
    expect(result.current.failure).toBeUndefined();
    await advance(1500);
    expect(service.fetchGeneratedDocument).toHaveBeenLastCalledWith('doc-2');
  });
});

describe('useFetchGeneratedDocuments', () => {
  it('asks for the page the list is on and says what was answered', async () => {
    service.listGeneratedDocuments.mockResolvedValue({
      data: { code: 0, data: [ready], total: 41 },
    });
    const { wrapper } = setUp();
    const { result } = renderHook(
      () => useFetchGeneratedDocuments({ page: 2, page_size: 20 }),
      { wrapper },
    );

    await waitFor(() => expect(result.current.total).toBe(41));
    expect(service.listGeneratedDocuments).toHaveBeenCalledTimes(1);
    expect(service.listGeneratedDocuments).toHaveBeenCalledWith({
      page: 2,
      page_size: 20,
    });
    expect(result.current.documents).toEqual([ready]);
    expect(result.current.loading).toBe(false);
    expect(result.current.isError).toBe(false);
  });

  it('says of an empty list that it is empty', async () => {
    service.listGeneratedDocuments.mockResolvedValue({
      data: { code: 0, data: [], total: 0 },
    });
    const { wrapper } = setUp();
    const { result } = renderHook(() => useFetchGeneratedDocuments({}), {
      wrapper,
    });

    await waitFor(() => expect(result.current.loading).toBe(false));
    expect(service.listGeneratedDocuments).toHaveBeenCalledWith({});
    expect(result.current.documents).toEqual([]);
    expect(result.current.total).toBe(0);
  });

  it('says what went wrong rather than showing an empty list', async () => {
    service.listGeneratedDocuments.mockResolvedValue({
      data: {
        code: 403,
        message: 'not allowed to open this generated document',
      },
    });
    const { wrapper } = setUp();
    const { result } = renderHook(() => useFetchGeneratedDocuments({}), {
      wrapper,
    });

    await waitFor(() => expect(result.current.isError).toBe(true));
    expect(result.current.error?.code).toBe(403);
    expect(result.current.error?.message).toBe(
      'not allowed to open this generated document',
    );
    expect(result.current.documents).toBeUndefined();
  });

  it('says of a request that failed on the way that it failed', async () => {
    service.listGeneratedDocuments.mockRejectedValue(
      new Error('Network Error'),
    );
    const { wrapper } = setUp();
    const { result } = renderHook(() => useFetchGeneratedDocuments({}), {
      wrapper,
    });

    await waitFor(() => expect(result.current.isError).toBe(true));
    expect(result.current.error?.code).toBe(0);
  });
});

describe('useFetchGeneratedDocument', () => {
  it('shows what a message told of the document at once, and reads the document all the same', async () => {
    // The message was written when the document was still being made.
    service.fetchGeneratedDocument.mockResolvedValue(answer(ready));
    const { wrapper } = setUp();
    const { result } = renderHook(
      () => useFetchGeneratedDocument('doc-1', { initialData: pending }),
      { wrapper },
    );

    expect(result.current.data?.status).toBe(GeneratedDocumentStatus.Pending);
    await waitFor(() =>
      expect(result.current.data?.status).toBe(GeneratedDocumentStatus.Ready),
    );
    expect(service.fetchGeneratedDocument).toHaveBeenCalledWith('doc-1');
  });

  it('reads nothing while it is told not to', async () => {
    service.fetchGeneratedDocument.mockResolvedValue(answer(ready));
    const { wrapper } = setUp();
    const { result } = renderHook(
      () =>
        useFetchGeneratedDocument('doc-1', {
          enabled: false,
          initialData: ready,
        }),
      { wrapper },
    );

    expect(result.current.data).toEqual(ready);
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 50));
    });
    expect(service.fetchGeneratedDocument).not.toHaveBeenCalled();
  });
});

describe('useReviseGeneratedDocument', () => {
  it('sends the tags picked and keeps the new version where its card reads it', async () => {
    const next = {
      ...pending,
      id: 'doc-2',
      parent_id: 'doc-1',
    };
    service.reviseGeneratedDocument.mockResolvedValue(answer(next));
    const { wrapper, queryClient } = setUp();
    const { result } = renderHook(() => useReviseGeneratedDocument(), {
      wrapper,
    });

    let made: unknown;
    await act(async () => {
      made = await result.current.mutateAsync({
        documentId: 'doc-1',
        tags: ['文字太多'],
      });
    });

    expect(service.reviseGeneratedDocument).toHaveBeenCalledWith('doc-1', {
      tags: ['文字太多'],
      request_key: expect.any(String),
    });
    expect(made).toEqual(next);
    expect(
      queryClient.getQueryData(GeneratedDocumentKeys.detail('doc-2')),
    ).toEqual(next);
  });

  it('says what went wrong instead of keeping a version', async () => {
    service.reviseGeneratedDocument.mockRejectedValue(
      refused(
        409,
        'this document was not written by a model and cannot be revised',
      ),
    );
    const { wrapper, queryClient } = setUp();
    const { result } = renderHook(() => useReviseGeneratedDocument(), {
      wrapper,
    });

    await expect(
      result.current.mutateAsync({ documentId: 'doc-1', feedback: '再短一些' }),
    ).rejects.toMatchObject({ code: 409 });
    expect(
      queryClient.getQueryData(GeneratedDocumentKeys.detail('doc-1')),
    ).toBeUndefined();
  });

  it('names an asking with a key, and keeps it while the same asking is sent again after it failed', async () => {
    const next = { ...pending, id: 'doc-2', parent_id: 'doc-1' };
    service.reviseGeneratedDocument
      .mockRejectedValueOnce({ message: 'Network Error' })
      .mockResolvedValue(answer(next));
    const { wrapper } = setUp();
    const { result } = renderHook(() => useReviseGeneratedDocument(), {
      wrapper,
    });

    const asking = { documentId: 'doc-1', feedback: '再短一些' };
    await expect(result.current.mutateAsync(asking)).rejects.toBeDefined();
    const key = service.reviseGeneratedDocument.mock.calls[0][1].request_key;
    expect(key).toMatch(/^[0-9a-f-]{36}$/);

    // Sent again as it was, the asking keeps its key: the server answers the
    // revision the first sending already asked for.
    await act(async () => {
      await result.current.mutateAsync(asking);
    });
    expect(service.reviseGeneratedDocument.mock.calls[1][1].request_key).toBe(
      key,
    );

    // Answered once, the asking is over: asked for again, it is a new asking.
    await act(async () => {
      await result.current.mutateAsync(asking);
    });
    expect(
      service.reviseGeneratedDocument.mock.calls[2][1].request_key,
    ).not.toBe(key);
  });

  it('gives an asking that says something else a key of its own', async () => {
    const next = { ...pending, id: 'doc-2', parent_id: 'doc-1' };
    service.reviseGeneratedDocument
      .mockRejectedValueOnce({ message: 'Network Error' })
      .mockResolvedValue(answer(next));
    const { wrapper } = setUp();
    const { result } = renderHook(() => useReviseGeneratedDocument(), {
      wrapper,
    });

    await expect(
      result.current.mutateAsync({ documentId: 'doc-1', feedback: '再短一些' }),
    ).rejects.toBeDefined();
    const key = service.reviseGeneratedDocument.mock.calls[0][1].request_key;

    await act(async () => {
      await result.current.mutateAsync({
        documentId: 'doc-1',
        feedback: '再长一些',
      });
    });
    expect(
      service.reviseGeneratedDocument.mock.calls[1][1].request_key,
    ).not.toBe(key);
  });
});

describe('useRemakeGeneratedDocument', () => {
  it.each([GeneratedDocumentStatus.Expired, GeneratedDocumentStatus.Failed])(
    'has a document whose state is %s made again by the server',
    async (status) => {
      const again = { ...pending, id: 'doc-9' };
      service.regenerateGeneratedDocument.mockResolvedValue(answer(again));
      const { wrapper, queryClient } = setUp();
      const { result } = renderHook(() => useRemakeGeneratedDocument(), {
        wrapper,
      });

      // From the document's own id: what was asked for it is kept there.
      const document = { ...ready, status };
      let made: unknown;
      await act(async () => {
        made = await result.current.mutateAsync(document);
      });

      expect(service.regenerateGeneratedDocument).toHaveBeenCalledWith(
        'doc-1',
        { request_key: expect.any(String) },
      );
      expect(made).toEqual(again);
      expect(
        queryClient.getQueryData(GeneratedDocumentKeys.detail('doc-9')),
      ).toEqual(again);
    },
  );

  it('says what the server refused instead of keeping a version', async () => {
    service.regenerateGeneratedDocument.mockRejectedValue(
      refused(
        409,
        'this document was a file kept as it was, and cannot be generated again',
      ),
    );
    const { wrapper } = setUp();
    const { result } = renderHook(() => useRemakeGeneratedDocument(), {
      wrapper,
    });

    const failed = { ...ready, status: GeneratedDocumentStatus.Failed };
    await expect(result.current.mutateAsync(failed)).rejects.toMatchObject({
      code: 409,
    });
  });

  it('keeps the key while the document is asked to be made again after the asking failed', async () => {
    const again = { ...pending, id: 'doc-9' };
    service.regenerateGeneratedDocument
      .mockRejectedValueOnce({ message: 'Network Error' })
      .mockResolvedValue(answer(again));
    const { wrapper } = setUp();
    const { result } = renderHook(() => useRemakeGeneratedDocument(), {
      wrapper,
    });

    const failed = { ...ready, status: GeneratedDocumentStatus.Failed };
    await expect(result.current.mutateAsync(failed)).rejects.toBeDefined();
    const key =
      service.regenerateGeneratedDocument.mock.calls[0][1].request_key;
    expect(key).toMatch(/^[0-9a-f-]{36}$/);

    // Sent again for the same document, from whatever the page read of it
    // since, the asking keeps its key.
    const reread = { ...failed, error: 'the model refused' };
    await act(async () => {
      await result.current.mutateAsync(reread);
    });
    expect(
      service.regenerateGeneratedDocument.mock.calls[1][1].request_key,
    ).toBe(key);

    // Answered once, the asking is over: asked for again, it is a new asking.
    await act(async () => {
      await result.current.mutateAsync(failed);
    });
    expect(
      service.regenerateGeneratedDocument.mock.calls[2][1].request_key,
    ).not.toBe(key);
  });

  // A question is a key the server takes: asked again under it, the one
  // remake the question asked for is answered, even from a page reloaded.
  it("has a document a question asked for made again under that question's key", async () => {
    const key = '4f0c9d2e-8b17-4a6e-9f3d-2c5b7a8e1d90';
    const again = { ...pending, id: 'doc-9', parent_id: 'doc-1' };
    service.regenerateGeneratedDocument.mockResolvedValue(answer(again));
    const { wrapper } = setUp();
    const { result } = renderHook(() => useRemakeGeneratedDocument(), {
      wrapper,
    });
    const asked = {
      ...ready,
      status: GeneratedDocumentStatus.Failed,
      message_id: key,
    };

    // Sent again although the asking before was answered.
    await act(async () => {
      await result.current.mutateAsync(asked);
    });
    await act(async () => {
      await result.current.mutateAsync(asked);
    });

    expect(
      service.regenerateGeneratedDocument.mock.calls.map(
        ([, body]: [string, { request_key?: string }]) => body.request_key,
      ),
    ).toEqual([key, key]);
  });

  it('names the asking of a document no question asked for with a key of its own', async () => {
    const again = { ...pending, id: 'doc-9', parent_id: 'doc-1' };
    service.regenerateGeneratedDocument.mockResolvedValue(answer(again));
    const { wrapper } = setUp();
    const { result } = renderHook(() => useRemakeGeneratedDocument(), {
      wrapper,
    });
    const asked = {
      ...ready,
      status: GeneratedDocumentStatus.Failed,
      // Told of a message whose id is of another kind than a key.
      message_id: 'has spaces in it',
    };

    await act(async () => {
      await result.current.mutateAsync(asked);
    });
    await act(async () => {
      await result.current.mutateAsync(asked);
    });

    const keys = service.regenerateGeneratedDocument.mock.calls.map(
      ([, body]: [string, { request_key?: string }]) => body.request_key,
    );
    expect(keys[0]).toMatch(/^[0-9a-f-]{36}$/);
    expect(keys[1]).not.toBe(keys[0]);
  });
});

// How long one waits under made-up timers for what was asked to be answered.
const advanceBy = (ms: number) =>
  act(async () => {
    await jest.advanceTimersByTimeAsync(ms);
  });

// Lets a chain of reads be answered and shown: each page's answer is told of
// in a tick of its own. No single wait is long enough to reach a next poll.
const settle = async (ticks = 4) => {
  for (let tick = 0; tick < ticks; tick++) {
    await advanceBy(1);
  }
};

const conversation = {
  session_id: 'session-1',
  page: 1,
  page_size: GeneratedDocumentPages.size,
};

// The pages the conversation's documents were read from, in order.
const pagesRead = (): number[] =>
  service.listGeneratedDocuments.mock.calls.map(
    ([params]: [{ page?: number }]) => params.page ?? 1,
  );

describe('useFetchGeneratedDocuments while a turn is answered', () => {
  beforeEach(() => {
    jest.useFakeTimers();
  });
  afterEach(() => {
    jest.useRealTimers();
  });

  it('reads the conversation again and again while watching, and no more once not', async () => {
    service.listGeneratedDocuments.mockResolvedValue(answer([ready]));
    const { wrapper } = setUp();
    const { result, rerender } = renderHook(
      ({ watching }: { watching: boolean }) =>
        useFetchGeneratedDocuments(conversation, 'user-1', { watching }),
      { wrapper, initialProps: { watching: true } },
    );

    await advanceBy(0);
    expect(result.current.documents).toEqual([ready]);
    expect(service.listGeneratedDocuments).toHaveBeenCalledTimes(1);
    // Asked again at each interval.
    await advanceBy(GeneratedDocumentWatching.intervalMs - 1);
    expect(service.listGeneratedDocuments).toHaveBeenCalledTimes(1);
    await advanceBy(1);
    expect(service.listGeneratedDocuments).toHaveBeenCalledTimes(2);

    // No longer watching: read once more, for the turn may have made a
    // document after the last read, and then no more.
    rerender({ watching: false });
    await advanceBy(GeneratedDocumentWatching.intervalMs * 10);
    expect(service.listGeneratedDocuments).toHaveBeenCalledTimes(3);
  });

  it('reads nothing while it is told not to', async () => {
    const { wrapper } = setUp();
    renderHook(
      () =>
        useFetchGeneratedDocuments(conversation, 'user-1', {
          enabled: false,
          watching: true,
        }),
      { wrapper },
    );

    await advanceBy(GeneratedDocumentWatching.intervalMs * 10);
    expect(service.listGeneratedDocuments).not.toHaveBeenCalled();
  });
});

describe('useTurnDocumentTasks', () => {
  beforeEach(() => {
    jest.useFakeTimers();
  });
  afterEach(() => {
    jest.useRealTimers();
  });

  // Documents of the conversation, each bound to the question that asked for
  // it, unless told else.
  const asked = {
    ...running,
    session_id: 'session-1',
    message_id: 'question-1',
  };
  const finished = {
    ...ready,
    session_id: 'session-1',
    message_id: 'question-1',
  };
  const carried = {
    ...ready,
    id: 'doc-7',
    session_id: 'session-1',
    message_id: 'question-1',
  };
  const elsewhere = {
    ...running,
    id: 'doc-9',
    session_id: 'session-2',
    message_id: 'question-1',
  };

  // Without a conversation the list would be every document of the user, and
  // without who is asking it would not be one user's own.
  it('reads nothing without a conversation or without who is asking', async () => {
    const { wrapper } = setUp();
    const turns = new Set(['question-1']);
    const shown = new Set<string>();
    renderHook(
      () =>
        useTurnDocumentTasks({
          sessionId: 'session-1',
          turns,
          shown,
          watching: true,
        }),
      { wrapper },
    );
    renderHook(
      () =>
        useTurnDocumentTasks({
          sessionId: 'session-1',
          actor: 'user-1',
          turns,
          shown,
          watching: true,
          enabled: false,
        }),
      { wrapper },
    );
    renderHook(
      () =>
        useTurnDocumentTasks({ actor: 'user-1', turns, shown, watching: true }),
      { wrapper },
    );

    await advanceBy(GeneratedDocumentWatching.intervalMs * 10);
    expect(service.listGeneratedDocuments).not.toHaveBeenCalled();
  });

  it('names the documents of the turns that no message shows, and reads once while nothing is answered', async () => {
    service.listGeneratedDocuments.mockResolvedValue(
      answer([elsewhere, carried, asked]),
    );
    const { wrapper } = setUp();
    const { result } = renderHook(
      () =>
        useTurnDocumentTasks({
          sessionId: 'session-1',
          actor: 'user-1',
          turns: new Set(['question-1']),
          shown: new Set(['doc-7']),
          watching: false,
        }),
      { wrapper },
    );

    await advanceBy(0);
    expect(service.listGeneratedDocuments).toHaveBeenCalledWith(conversation);
    expect(result.current.get('question-1')).toEqual([asked]);
    await advanceBy(GeneratedDocumentWatching.intervalMs * 10);
    expect(service.listGeneratedDocuments).toHaveBeenCalledTimes(1);
  });

  it('follows them while a turn is answered', async () => {
    service.listGeneratedDocuments
      .mockResolvedValueOnce(answer([asked, carried]))
      .mockResolvedValue(answer([finished, carried]));
    const { wrapper } = setUp();
    const { result } = renderHook(
      () =>
        useTurnDocumentTasks({
          sessionId: 'session-1',
          actor: 'user-1',
          turns: new Set(['question-1']),
          shown: new Set(['doc-7']),
          watching: true,
        }),
      { wrapper },
    );

    await advanceBy(0);
    expect(result.current.get('question-1')).toEqual([asked]);
    // Told of again with the next read.
    await advanceBy(GeneratedDocumentWatching.intervalMs + 1);
    expect(service.listGeneratedDocuments).toHaveBeenCalledTimes(2);
    expect(result.current.get('question-1')).toEqual([finished]);
  });

  // A page of the conversation's documents, each bound to the question that
  // asked for it.
  const pageOf = (count: number, first: number) =>
    Array.from({ length: count }, (_, index) => ({
      ...ready,
      id: `doc-${first + index}`,
      session_id: 'session-1',
      message_id: `question-${first + index}`,
    }));
  const listed = (documents: unknown[], total: number) => ({
    data: { code: 0, data: documents, total },
  });
  const askedIn = (documents: { message_id: string }[]) =>
    new Set(documents.map((document) => document.message_id));
  const size = GeneratedDocumentPages.size;

  it('drops cached turns when reading is disabled or a refresh removes older documents', async () => {
    const first = pageOf(size, 1);
    const older = pageOf(1, size + 1);
    service.listGeneratedDocuments
      .mockResolvedValueOnce(listed(first, size + 1))
      .mockResolvedValueOnce(listed(older, size + 1))
      .mockResolvedValue(listed(first, size));
    const { wrapper, queryClient } = setUp();
    const { result, rerender } = renderHook(
      ({ enabled }) =>
        useTurnDocumentTasks({
          sessionId: 'session-1',
          actor: 'user-1',
          turns: askedIn([...first, ...older]),
          shown: new Set<string>(),
          watching: false,
          enabled,
        }),
      { wrapper, initialProps: { enabled: true } },
    );
    await settle();
    expect(result.current.size).toBe(size + 1);
    rerender({ enabled: false });
    expect(result.current.size).toBe(0);
    rerender({ enabled: true });
    await settle();
    await act(async () => {
      await queryClient.invalidateQueries({
        queryKey: GeneratedDocumentKeys.lists(),
      });
    });
    await settle();
    expect(result.current.size).toBe(size);
    expect(result.current.has(`question-${size + 1}`)).toBe(false);
  });

  // The conversation outgrew one page: the tasks of its older turns are on
  // the pages after the first.
  it('reads the pages after the first of a conversation longer than one page', async () => {
    const first = pageOf(size, 1);
    const older = pageOf(40, size + 1);
    service.listGeneratedDocuments
      .mockResolvedValueOnce(listed(first, size + older.length))
      .mockResolvedValueOnce(listed(older, size + older.length));
    const { wrapper } = setUp();
    const { result } = renderHook(
      () =>
        useTurnDocumentTasks({
          sessionId: 'session-1',
          actor: 'user-1',
          turns: askedIn([...first, ...older]),
          shown: new Set<string>(),
          watching: false,
        }),
      { wrapper },
    );

    await settle();

    expect(service.listGeneratedDocuments).toHaveBeenCalledTimes(2);
    expect(service.listGeneratedDocuments).toHaveBeenLastCalledWith({
      ...conversation,
      page: 2,
    });
    // The last task of the first page and the first of the next are found.
    expect(result.current.get(`question-${size}`)).toEqual([first[size - 1]]);
    expect(result.current.get(`question-${size + 1}`)).toEqual([older[0]]);
  });

  it('names once a document the first page and a later one both hold', async () => {
    const first = pageOf(size, 1);
    // A document made in between pushed the first page's last onto the next.
    const again = pageOf(2, size);
    service.listGeneratedDocuments
      .mockResolvedValueOnce(listed(first, size + 2))
      .mockResolvedValueOnce(listed(again, size + 2));
    const { wrapper } = setUp();
    const { result } = renderHook(
      () =>
        useTurnDocumentTasks({
          sessionId: 'session-1',
          actor: 'user-1',
          turns: askedIn([...first, ...again]),
          shown: new Set<string>(),
          watching: false,
        }),
      { wrapper },
    );

    await settle();

    expect(result.current.get(`question-${size}`)).toEqual([first[size - 1]]);
    expect(result.current.get(`question-${size + 1}`)).toEqual([again[1]]);
  });

  it('reads only the first page again while a turn is answered, and the pages after it once that ends', async () => {
    const first = pageOf(size, 1);
    const older = pageOf(40, size + 1);
    const total = size + older.length;
    service.listGeneratedDocuments.mockImplementation(
      (params: { page?: number }) =>
        Promise.resolve(listed(params.page === 2 ? older : first, total)),
    );
    const { wrapper } = setUp();
    const { result, rerender } = renderHook(
      ({ watching }: { watching: boolean }) =>
        useTurnDocumentTasks({
          sessionId: 'session-1',
          actor: 'user-1',
          turns: askedIn([...first, ...older]),
          shown: new Set<string>(),
          watching,
        }),
      { wrapper, initialProps: { watching: false } },
    );
    await settle();
    expect(pagesRead()).toEqual([1, 2]);

    rerender({ watching: true });
    const readBefore = pagesRead().length;
    await advanceBy(GeneratedDocumentWatching.intervalMs * 10);
    expect(pagesRead().length).toBeGreaterThan(readBefore);
    expect(pagesRead().filter((page) => page === 2)).toHaveLength(1);
    // What the later pages told is not forgotten meanwhile.
    expect(result.current.get(`question-${size + 1}`)).toEqual([older[0]]);

    rerender({ watching: false });
    await settle();
    expect(pagesRead().filter((page) => page === 2)).toHaveLength(2);
  });

  it('keeps what was read before a page that cannot be read', async () => {
    const first = pageOf(size, 1);
    const second = pageOf(size, size + 1);
    service.listGeneratedDocuments
      .mockResolvedValueOnce(listed(first, size * 3))
      .mockResolvedValueOnce(listed(second, size * 3))
      .mockRejectedValueOnce(new Error('Network Error'));
    const { wrapper } = setUp();
    const { result } = renderHook(
      () =>
        useTurnDocumentTasks({
          sessionId: 'session-1',
          actor: 'user-1',
          turns: askedIn([...first, ...second]),
          shown: new Set<string>(),
          watching: false,
        }),
      { wrapper },
    );

    await settle();

    expect(pagesRead()).toEqual([1, 2, 3]);
    expect(result.current.get(`question-${size}`)).toEqual([first[size - 1]]);
    expect(result.current.get(`question-${size + 1}`)).toEqual([second[0]]);
  });

  // The total leaves out only what is hidden on the page it comes with, so a
  // later page can hold fewer than it says: an empty page ends the reading.
  it('stops at an empty page, whatever the total says of documents hidden before it', async () => {
    const first = pageOf(size, 1);
    const short = pageOf(40, size + 1);
    service.listGeneratedDocuments
      .mockResolvedValueOnce(listed(first, size * 3))
      .mockResolvedValueOnce(listed(short, size * 3))
      .mockResolvedValueOnce(listed([], size * 3));
    const { wrapper } = setUp();
    const { result } = renderHook(
      () =>
        useTurnDocumentTasks({
          sessionId: 'session-1',
          actor: 'user-1',
          turns: askedIn([...first, ...short]),
          shown: new Set<string>(),
          watching: false,
        }),
      { wrapper },
    );

    await settle();

    expect(pagesRead()).toEqual([1, 2, 3]);
    expect(result.current.get(`question-${size + 1}`)).toEqual([short[0]]);
  });

  it('reads no more than the most pages of one conversation', async () => {
    service.listGeneratedDocuments.mockImplementation(
      (params: { page?: number }) =>
        Promise.resolve(
          listed(pageOf(size, ((params.page ?? 1) - 1) * size + 1), size * 100),
        ),
    );
    const { wrapper } = setUp();
    const { result } = renderHook(
      () =>
        useTurnDocumentTasks({
          sessionId: 'session-1',
          actor: 'user-1',
          turns: new Set([
            `question-${size * GeneratedDocumentPages.most}`,
            `question-${size * GeneratedDocumentPages.most + 1}`,
          ]),
          shown: new Set<string>(),
          watching: false,
        }),
      { wrapper },
    );

    await settle(GeneratedDocumentPages.most + 4);

    expect(service.listGeneratedDocuments).toHaveBeenCalledTimes(
      GeneratedDocumentPages.most,
    );
    expect(
      result.current.get(`question-${size * GeneratedDocumentPages.most}`),
    ).toHaveLength(1);
    expect(
      result.current.get(`question-${size * GeneratedDocumentPages.most + 1}`),
    ).toBeUndefined();
  });

  it.each([
    { name: 'a full page', documents: pageOf(size, 1), total: size },
    {
      name: 'a page the total leaves the hidden documents of',
      documents: pageOf(size - 3, 1),
      total: size - 3,
    },
  ])(
    'reads nothing after the first page of a conversation that fits in one: $name',
    async ({ documents, total }) => {
      service.listGeneratedDocuments.mockResolvedValue(
        listed(documents, total),
      );
      const { wrapper } = setUp();
      renderHook(
        () =>
          useTurnDocumentTasks({
            sessionId: 'session-1',
            actor: 'user-1',
            turns: askedIn(documents),
            shown: new Set<string>(),
            watching: false,
          }),
        { wrapper },
      );

      await settle();

      expect(service.listGeneratedDocuments).toHaveBeenCalledTimes(1);
    },
  );

  // The pages after the first are read for whoever is asking, as the first
  // is: nothing one user read is shown as another's.
  it("reads the pages after the first for whoever is asking, and keeps none of another user's", async () => {
    const first = pageOf(size, 1);
    const older = pageOf(40, size + 1);
    service.listGeneratedDocuments
      .mockResolvedValueOnce(listed(first, size + older.length))
      .mockResolvedValueOnce(listed(older, size + older.length));
    const { wrapper } = setUp();
    const { result, rerender } = renderHook(
      ({ actor }: { actor: string }) =>
        useTurnDocumentTasks({
          sessionId: 'session-1',
          actor,
          turns: askedIn([...first, ...older]),
          shown: new Set<string>(),
          watching: false,
        }),
      { wrapper, initialProps: { actor: 'user-1' } },
    );
    await settle();
    expect(result.current.get('question-1')).toEqual([first[0]]);

    // Another user signs in: nothing of the first one's is left to show, and
    // the conversation is read again from its first page, for that user.
    service.listGeneratedDocuments.mockResolvedValue(listed([], 0));
    rerender({ actor: 'user-2' });
    expect(result.current.size).toBe(0);
    await settle();
    expect(result.current.size).toBe(0);
    expect(pagesRead()).toEqual([1, 2, 1]);
  });

  it("reads nothing, the first page nor the rest, where the conversation is not the user's own", async () => {
    service.listGeneratedDocuments.mockResolvedValue(
      listed(pageOf(size, 1), size * 3),
    );
    const { wrapper } = setUp();
    renderHook(
      () =>
        useTurnDocumentTasks({
          sessionId: 'session-1',
          actor: 'user-1',
          turns: askedIn([]),
          shown: new Set<string>(),
          watching: false,
          enabled: false,
        }),
      { wrapper },
    );

    await settle();

    expect(service.listGeneratedDocuments).not.toHaveBeenCalled();
  });
});

// Asking for another Word of a chat reply, on purpose. Each asking is named
// with a key, as a revision and a remake are.
describe('useAnotherReplyWord', () => {
  // A reply of a chat, as the page under the reply knows it.
  const reply = {
    chat_id: 'chat-1',
    session_id: 'session-1',
    message_id: 'reply-1',
  };
  const conversation = { session_id: 'session-1', page_size: 8 };
  // What the asking answers: the next version of the reply's Word, as it
  // stands. A document read alone names no family.
  const another = {
    ...pending,
    id: 'doc-9',
    parent_id: 'doc-1',
    session_id: 'session-1',
    message_id: 'reply-1',
  };
  const keysSent = (): string[] =>
    service.startReplyWordDocument.mock.calls.map(
      ([body]: [{ request_key?: string }]) => body.request_key ?? '',
    );

  it('asks for another Word of the reply with a key the server takes, and has the conversation read again', async () => {
    service.startReplyWordDocument.mockResolvedValue(answer(another));
    service.listGeneratedDocuments.mockResolvedValue({
      data: { code: 0, data: [], total: 0 },
    });
    const { wrapper, queryClient } = setUp();
    const { result } = renderHook(
      () => ({
        asking: useAnotherReplyWord(),
        documents: useFetchGeneratedDocuments(conversation, 'user-1'),
      }),
      { wrapper },
    );
    await waitFor(() =>
      expect(service.listGeneratedDocuments).toHaveBeenCalledTimes(1),
    );

    let made: unknown;
    await act(async () => {
      made = await result.current.asking.mutateAsync(reply);
    });

    expect(service.startReplyWordDocument).toHaveBeenCalledTimes(1);
    const [key] = keysSent();
    // A key too short or of other signs is as none, and the Word the reply
    // already had is answered instead of another.
    expect(key).toMatch(/^[A-Za-z0-9_-]{8,64}$/);
    expect(service.startReplyWordDocument).toHaveBeenCalledWith({
      ...reply,
      request_key: key,
    });
    expect(made).toEqual(another);
    expect(
      queryClient.getQueryData(GeneratedDocumentKeys.detail('doc-9')),
    ).toEqual(another);
    // The answer names no family: the conversation's documents are read again,
    // and the list groups the new version with the Word the reply had.
    await waitFor(() =>
      expect(service.listGeneratedDocuments).toHaveBeenCalledTimes(2),
    );
    expect(service.listGeneratedDocuments).toHaveBeenLastCalledWith(
      conversation,
    );
  });

  it('keeps the key while the same asking is sent again after it failed, and forgets it once answered', async () => {
    service.startReplyWordDocument
      .mockRejectedValueOnce({ message: 'Network Error' })
      .mockResolvedValue(answer(another));
    const { wrapper } = setUp();
    const { result } = renderHook(() => ({ asking: useAnotherReplyWord() }), {
      wrapper,
    });

    await expect(
      result.current.asking.mutateAsync(reply),
    ).rejects.toBeDefined();

    // Sent again as it was, the asking keeps its key: the server answers the
    // version the first sending already asked for, and makes no other.
    await act(async () => {
      await result.current.asking.mutateAsync(reply);
    });
    expect(keysSent()[1]).toBe(keysSent()[0]);

    // Answered once, the asking is over: asked for again on purpose, it is an
    // asking of its own, for another version.
    await act(async () => {
      await result.current.asking.mutateAsync(reply);
    });
    expect(keysSent()).toHaveLength(3);
    expect(keysSent()[2]).not.toBe(keysSent()[0]);
  });

  it('names one asking however many times it is sent while it is on its way', async () => {
    service.startReplyWordDocument.mockResolvedValue(answer(another));
    const { wrapper } = setUp();
    const { result } = renderHook(() => ({ asking: useAnotherReplyWord() }), {
      wrapper,
    });

    await act(async () => {
      await Promise.all([
        result.current.asking.mutateAsync(reply),
        result.current.asking.mutateAsync(reply),
      ]);
    });

    expect(keysSent()).toHaveLength(2);
    expect(keysSent()[1]).toBe(keysSent()[0]);
  });

  it('recovers a lost acknowledgement after remount only for its actor and reply', async () => {
    const { wrapper } = setUp();
    service.startReplyWordDocument
      .mockRejectedValueOnce({ message: 'Network Error' })
      .mockResolvedValue(answer(another));
    const first = renderHook(() => useAnotherReplyWord('member-a'), {
      wrapper,
    });
    await expect(first.result.current.mutateAsync(reply)).rejects.toBeDefined();
    first.unmount();
    const other = renderHook(() => useAnotherReplyWord('member-b'), {
      wrapper,
    });
    const resumed = renderHook(() => useAnotherReplyWord('member-a'), {
      wrapper,
    });
    await act(async () => {
      await other.result.current.mutateAsync(reply);
      await resumed.result.current.mutateAsync({
        ...reply,
        message_id: 'other',
      });
      await resumed.result.current.mutateAsync(reply);
      await resumed.result.current.mutateAsync(reply);
    });
    const [original, otherActor, otherMessage, retry, fresh] = keysSent();
    expect(retry).toBe(original);
    expect(new Set([original, otherActor, otherMessage, fresh]).size).toBe(4);
  });

  it('keeps a failed request separate from a successful request in the same hook', async () => {
    const { wrapper } = setUp();
    const { result } = renderHook(() => useAnotherReplyWord(), { wrapper });
    service.startReplyWordDocument
      .mockResolvedValueOnce({ data: { code: 0 } })
      .mockResolvedValue(answer(another));
    await expect(result.current.mutateAsync(reply)).rejects.toBeDefined();
    await act(async () => {
      await result.current.mutateAsync({ ...reply, message_id: 'second' });
      await result.current.mutateAsync(reply);
    });
    expect(keysSent()[2]).toBe(keysSent()[0]);
    expect(keysSent()[1]).not.toBe(keysSent()[0]);
  });

  // A reply that has no Word yet is refused there, and nothing is registered:
  // no version is kept for a card to show.
  it('says what the server refused of a reply that has no Word, and keeps no version', async () => {
    service.startReplyWordDocument.mockRejectedValue(
      refused(404, 'generated document not found'),
    );
    const { wrapper, queryClient } = setUp();
    const { result } = renderHook(() => ({ asking: useAnotherReplyWord() }), {
      wrapper,
    });

    await expect(
      result.current.asking.mutateAsync(reply),
    ).rejects.toMatchObject({
      code: 404,
    });
    expect(
      queryClient.getQueryCache().findAll({
        queryKey: GeneratedDocumentKeys.details(),
      }),
    ).toEqual([]);
  });
});

// A document is saved once whatever may be asked at once: of the requests that
// arrive together the first puts the copy where it is kept, and the others are
// refused before they put anything anywhere.
describe('useSaveGeneratedDocument', () => {
  const saved = { ...ready, saved: true, saved_to: 'file:9' };
  const taken = () => {
    const { wrapper, queryClient } = setUp();
    const { result } = renderHook(
      () => ({
        save: useSaveGeneratedDocument(),
        document: useFetchGeneratedDocument('doc-1'),
      }),
      { wrapper },
    );
    return { result, queryClient };
  };

  // While a saving goes on the document is not told of as saved.
  it('reads the document again when another saving has it, and leaves it as not saved', async () => {
    service.fetchGeneratedDocument.mockResolvedValue(answer(ready));
    service.saveGeneratedDocument.mockRejectedValue(
      refused(409, 'the document was already started'),
    );
    const { result, queryClient } = taken();
    await waitFor(() => expect(result.current.document.data).toEqual(ready));
    expect(service.fetchGeneratedDocument).toHaveBeenCalledTimes(1);

    await expect(
      result.current.save.mutateAsync({ documentId: 'doc-1' }),
    ).rejects.toMatchObject({ code: 409 });

    // Read again, and as the server tells of it now: not saved.
    await waitFor(() =>
      expect(service.fetchGeneratedDocument).toHaveBeenCalledTimes(2),
    );
    expect(result.current.document.data).toEqual(ready);
    expect(
      queryClient.getQueryData(GeneratedDocumentKeys.detail('doc-1')),
    ).toEqual(ready);
  });

  it('reads the document again when told it was saved already, and is told it was', async () => {
    service.fetchGeneratedDocument
      // Read as not saved when shown; the other saving ends meanwhile.
      .mockResolvedValueOnce(answer(ready))
      .mockResolvedValue(answer(saved));
    service.saveGeneratedDocument.mockRejectedValue(
      refused(409, 'this generated document was already saved'),
    );
    const { result } = taken();
    await waitFor(() => expect(result.current.document.data).toEqual(ready));

    await expect(
      result.current.save.mutateAsync({ documentId: 'doc-1' }),
    ).rejects.toMatchObject({ code: 409 });

    await waitFor(() => expect(result.current.document.data).toEqual(saved));
    expect(service.fetchGeneratedDocument).toHaveBeenCalledTimes(2);
  });
});
