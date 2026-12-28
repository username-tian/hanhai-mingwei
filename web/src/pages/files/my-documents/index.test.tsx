import {
  QueryClient,
  QueryClientProvider,
  notifyManager,
} from '@tanstack/react-query';
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react';
import { MemoryRouter } from 'react-router';
import { TooltipProvider } from '@/components/ui/tooltip';
import { GeneratedDocumentFormat } from '@/interfaces/database/generated-document';
import {
  answer,
  askedAgain,
  expiredDocument,
  failedDocument,
  pendingDocument,
  readyDocument,
  refused,
  savedDocument,
} from '@/components/document-download-button/test-support/documents';
import MyDocuments from './index';

// React Query tells its readers of a change on the next tick of the clock.
// A test that holds the clock still would never be told: here they are told
// at once.
notifyManager.setScheduler((callback) => callback());

jest.mock(
  'react-i18next',
  () =>
    require('@/components/document-download-button/test-support/translate')
      .zhTranslation,
);

jest.mock('@/services/generated-document-service', () => ({
  listGeneratedDocuments: jest.fn(),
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

jest.mock('@/components/list-filter-bar', () => ({
  __esModule: true,
  default: ({ leftPanel }: { leftPanel?: React.ReactNode }) => (
    <header>{leftPanel}</header>
  ),
}));

jest.mock('@/components/table-skeleton', () => ({
  TableSkeleton: () => <tr data-testid="list-skeleton" />,
}));

jest.mock('@/components/ui/hanhai-mingwei-pagination', () => ({
  HanhaiMingweiPagination: ({ total }: { total: number }) => (
    <nav data-testid="pagination">{total}</nav>
  ),
}));

jest.mock('@/hooks/use-knowledge-request', () => ({
  useFetchDatasetsByIds: jest.fn(),
  useFetchKnowledgeList: jest.fn(),
}));

jest.mock('@/hooks/use-folder-tree', () => ({
  useFolderTree: () => ({ treeData: [], loadData: jest.fn() }),
}));

jest.mock('@/components/image', () => ({
  useAuthenticatedImageUrl: (url: string | null) => ({
    src: url ?? '',
    status: url ? 'ready' : 'loading',
  }),
}));

jest.mock('react-photo-view', () => ({
  PhotoProvider: ({ children }: { children?: React.ReactNode }) => children,
  PhotoView: ({ children }: { children?: React.ReactNode }) => children,
}));

jest.mock('@/utils/file-util', () => ({
  downloadFileFromBlob: jest.fn(),
}));

const service = jest.requireMock('@/services/generated-document-service');
const message = jest.requireMock('@/components/ui/message').default;
const knowledge = jest.requireMock('@/hooks/use-knowledge-request');
const fileUtil = jest.requireMock('@/utils/file-util');

const rows = () => screen.getAllByTestId('my-document-row');
// The row of one document of the list.
const row = (documentId: string) =>
  rows().find((element) => element.dataset.documentId === documentId)!;
const action = (inRow: HTMLElement, name: string) =>
  within(inRow).getByRole('button', { name });

const listed = (documents: object[], total = documents.length) =>
  service.listGeneratedDocuments.mockResolvedValue({
    data: { code: 0, data: documents, total },
  });

// The page as it stands at an address of its own.
function renderPage(address = '/files/my-documents') {
  const client = new QueryClient({
    defaultOptions: {
      queries: { retry: false },
      mutations: { retry: false },
    },
  });
  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[address]}>
        <TooltipProvider>
          <MyDocuments />
        </TooltipProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

beforeAll(() => {
  global.IntersectionObserver =
    undefined as unknown as typeof IntersectionObserver;
  global.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
  Element.prototype.scrollIntoView = () => {};
});

beforeEach(() => {
  jest.clearAllMocks();
  window.localStorage.clear();
  knowledge.useFetchDatasetsByIds.mockReturnValue({ data: [] });
  knowledge.useFetchKnowledgeList.mockReturnValue({
    list: [],
    loading: true,
    handleScroll: jest.fn(),
    hasNextPage: false,
  });
  const bytes = new Uint8Array(2048);
  bytes.set([80, 75, 3, 4]);
  bytes.set([80, 75, 5, 6], bytes.length - 22);
  service.downloadGeneratedDocument.mockResolvedValue({
    data: new Blob([bytes], { type: 'application/octet-stream' }),
  });
});

describe('MyDocuments', () => {
  it('asks for the first page of the list when the address says no other', async () => {
    listed([readyDocument], 41);
    renderPage();

    await waitFor(() => expect(rows()).toHaveLength(1));
    expect(service.listGeneratedDocuments).toHaveBeenCalledWith({
      page: 1,
      page_size: 50,
    });
    expect(screen.getByText('我的文档')).toBeInTheDocument();
    expect(screen.getByTestId('pagination')).toHaveTextContent('41');
  });

  it('asks for the page and the size the address names', async () => {
    listed([], 21);
    renderPage('/files/my-documents?page=3&size=10');

    await waitFor(() =>
      expect(service.listGeneratedDocuments).toHaveBeenCalledWith({
        page: 3,
        page_size: 10,
      }),
    );
  });

  it('says of each document what it is, how long it is kept, and what can be done with it', async () => {
    const madeYesterday = {
      ...readyDocument,
      id: 'doc-ready',
      created_at: '2026-12-12T08:00:00Z',
    };
    listed([
      madeYesterday,
      { ...savedDocument, id: 'doc-saved' },
      { ...failedDocument, id: 'doc-failed' },
      { ...expiredDocument, id: 'doc-expired' },
    ]);
    renderPage();

    await waitFor(() => expect(rows()).toHaveLength(4));

    const made = row('doc-ready');
    expect(made).toHaveTextContent('季度总结.pptx');
    expect(made).toHaveTextContent('已生成');
    expect(made).toHaveTextContent('PPT');
    expect(made).toHaveTextContent('未转存，保留至');
    ['预览', '下载', '转存', '修改'].forEach((name) =>
      expect(action(made, name)).toBeInTheDocument(),
    );
    expect(within(made).queryByRole('button', { name: '重新生成' })).toBeNull();

    const saved = row('doc-saved');
    expect(saved).toHaveTextContent('已转存');
    expect(saved).toHaveTextContent('已转存，长期保留');
    expect(within(saved).queryByRole('button', { name: '转存' })).toBeNull();
    expect(action(saved, '下载')).toBeInTheDocument();

    const failed = row('doc-failed');
    expect(failed).toHaveTextContent('生成失败');
    expect(failed).toHaveTextContent('文档服务暂时不可用。');
    expect(action(failed, '重新生成')).toBeInTheDocument();
    expect(within(failed).queryByRole('button', { name: '预览' })).toBeNull();

    const expired = row('doc-expired');
    expect(expired).toHaveTextContent('文件已过期');
    expect(expired).toHaveTextContent('已过期');
    expect(action(expired, '重新生成')).toBeInTheDocument();
    expect(within(expired).queryByRole('button', { name: '下载' })).toBeNull();
  });

  it('says of an empty list that nothing was made yet', async () => {
    listed([]);
    renderPage();

    expect(await screen.findByTestId('my-documents-empty')).toHaveTextContent(
      '还没有生成过文档',
    );
  });

  it('says what went wrong with the list, and asks again when told to', async () => {
    service.listGeneratedDocuments.mockRejectedValue(
      refused(403, 'not allowed to open this generated document'),
    );
    renderPage();

    expect(await screen.findByTestId('my-documents-error')).toHaveTextContent(
      '没有权限操作这份文档。',
    );
    expect(screen.queryByTestId('my-documents-empty')).not.toBeInTheDocument();

    listed([readyDocument]);
    fireEvent.click(screen.getByRole('button', { name: '重试' }));

    await waitFor(() => expect(rows()).toHaveLength(1));
    expect(screen.queryByTestId('my-documents-error')).not.toBeInTheDocument();
  });

  it('opens a document to look through its pages', async () => {
    listed([readyDocument]);
    renderPage();
    await waitFor(() => expect(rows()).toHaveLength(1));

    fireEvent.click(action(row('doc-1'), '预览'));

    const preview = await screen.findByTestId(
      'generated-document-preview-dialog',
    );
    expect(preview).toHaveTextContent('季度总结.pptx');
    expect(within(preview).getByAltText('第 1 页')).toBeInTheDocument();
    expect(within(preview).getByAltText('第 2 页')).toBeInTheDocument();
  });

  it('opens the saving and the revising of a document', async () => {
    listed([readyDocument]);
    renderPage();
    await waitFor(() => expect(rows()).toHaveLength(1));

    fireEvent.click(action(row('doc-1'), '转存'));
    expect(
      await screen.findByTestId('save-generated-document-dialog'),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: '取消' }));
    await waitFor(() =>
      expect(
        screen.queryByTestId('save-generated-document-dialog'),
      ).not.toBeInTheDocument(),
    );

    fireEvent.click(action(row('doc-1'), '修改'));
    expect(
      await screen.findByTestId('revise-generated-document-dialog'),
    ).toBeInTheDocument();
  });

  // The server makes both again from what was asked for them, by their own id.
  it.each([
    ['doc-expired', expiredDocument],
    ['doc-failed', failedDocument],
  ])(
    'has the document %s made again from its row',
    async (documentId, asListed) => {
      listed([{ ...asListed, id: documentId }]);
      service.regenerateGeneratedDocument.mockResolvedValue(
        answer({ ...askedAgain, id: 'doc-new' }),
      );
      renderPage();
      await waitFor(() => expect(rows()).toHaveLength(1));

      fireEvent.click(action(row(documentId), '重新生成'));

      await waitFor(() =>
        expect(service.regenerateGeneratedDocument).toHaveBeenCalledWith(
          documentId,
          { request_key: expect.any(String) },
        ),
      );
      await waitFor(() =>
        expect(message.success).toHaveBeenCalledWith('已开始重新生成'),
      );
    },
  );

  // The name is the interface's own for the format, as the document says it is.
  it('names a deck of page pictures by its own name', async () => {
    listed([
      {
        ...readyDocument,
        id: 'doc-pictures',
        format: GeneratedDocumentFormat.PptxImages,
        filename: '产品图集.pptx',
      },
    ]);
    renderPage();
    await waitFor(() => expect(rows()).toHaveLength(1));

    expect(
      within(row('doc-pictures')).getByText('PPT（图片版）'),
    ).toBeInTheDocument();
  });

  it('says what the server refused instead of making a document again', async () => {
    const expired = { ...expiredDocument, id: 'doc-expired' };
    listed([expired]);
    service.regenerateGeneratedDocument.mockRejectedValue(
      refused(409, 'the document was already started'),
    );
    renderPage();
    await waitFor(() => expect(rows()).toHaveLength(1));

    fireEvent.click(action(row('doc-expired'), '重新生成'));

    await waitFor(() => expect(message.error).toHaveBeenCalledTimes(1));
    expect(message.error).toHaveBeenCalledWith('这份文档正在处理中，请稍候。');
  });

  it('downloads the file of a document from its row', async () => {
    listed([readyDocument]);
    renderPage();
    await waitFor(() => expect(rows()).toHaveLength(1));

    fireEvent.click(action(row('doc-1'), '下载'));

    await waitFor(() =>
      expect(service.downloadGeneratedDocument).toHaveBeenCalledWith('doc-1'),
    );
    await waitFor(() =>
      expect(fileUtil.downloadFileFromBlob).toHaveBeenCalledWith(
        expect.any(Blob),
        '季度总结.pptx',
      ),
    );
  });

  it('offers no revision of text that was only written out', async () => {
    listed([
      {
        ...readyDocument,
        id: 'doc-text',
        format: GeneratedDocumentFormat.Markdown,
        pages: undefined,
      },
    ]);
    renderPage();
    await waitFor(() => expect(rows()).toHaveLength(1));

    const writtenOut = row('doc-text');
    expect(
      within(writtenOut).queryByRole('button', { name: '修改' }),
    ).toBeNull();
    expect(action(writtenOut, '下载')).toBeInTheDocument();
  });
});

describe('a document of the list that is still being made', () => {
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

  it('is followed until it is finished, and the list is read again', async () => {
    listed([pendingDocument], 1);
    service.fetchGeneratedDocument
      .mockResolvedValueOnce(answer(pendingDocument))
      .mockResolvedValueOnce(answer(readyDocument));
    renderPage();

    await waitFor(() => expect(rows()).toHaveLength(1));
    expect(row('doc-1')).toHaveTextContent('排队中');
    expect(row('doc-1')).toHaveAttribute('data-status', 'pending');
    expect(
      within(row('doc-1')).queryByRole('button', { name: '预览' }),
    ).toBeNull();
    expect(service.fetchGeneratedDocument).not.toHaveBeenCalled();

    await advance(1500);
    expect(row('doc-1')).toHaveAttribute('data-status', 'pending');

    await advance(2250);
    expect(row('doc-1')).toHaveAttribute('data-status', 'ready');
    expect(row('doc-1')).toHaveTextContent('已生成');
    expect(action(row('doc-1'), '预览')).toBeInTheDocument();

    // The list said the document was being made; it is read to say otherwise.
    await waitFor(() =>
      expect(service.listGeneratedDocuments).toHaveBeenCalledTimes(2),
    );
  });
});
