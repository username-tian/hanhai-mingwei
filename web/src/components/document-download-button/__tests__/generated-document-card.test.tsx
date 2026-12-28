import {
  notifyManager,
  QueryClient,
  QueryClientProvider,
} from '@tanstack/react-query';
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react';
import {
  GeneratedDocumentFormat,
  GeneratedDocumentStage,
  GeneratedDocumentStatus,
} from '@/interfaces/database/generated-document';
import { MemoryRouter } from 'react-router';
import { TooltipProvider } from '@/components/ui/tooltip';
import {
  answer,
  askedAgain,
  expiredDocument,
  failedDocument,
  pendingDocument,
  readyDocument,
  refused,
  revised,
  runningDocument,
  savedDocument,
} from '../test-support/documents';
import { ConversationDocuments, renderCard } from '../test-support/render';
import { GeneratedDocumentCard } from '../generated-document-card';

jest.mock(
  'react-i18next',
  () => require('../test-support/translate').zhTranslation,
);

jest.mock('@/services/generated-document-service', () => ({
  listGeneratedDocuments: jest.fn(),
  fetchGeneratedDocument: jest.fn(),
  fetchGeneratedDocumentVersions: jest.fn(),
  reviseGeneratedDocument: jest.fn(),
  regenerateGeneratedDocument: jest.fn(),
  saveGeneratedDocument: jest.fn(),
  downloadGeneratedDocument: jest.fn(),
}));

jest.mock('@/components/ui/message', () => ({
  __esModule: true,
  default: { error: jest.fn(), success: jest.fn() },
}));

jest.mock('@/hooks/use-knowledge-request', () => ({
  useFetchDatasetsByIds: jest.fn(),
  useFetchKnowledgeList: jest.fn(),
}));

// The folders of the files are read from the server, which no test here reaches.
jest.mock('@/hooks/use-folder-tree', () => ({
  useFolderTree: () => ({ treeData: [], loadData: jest.fn() }),
}));

// A page's image is there as soon as it is asked for.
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

const service = jest.requireMock('@/services/generated-document-service');
const message = jest.requireMock('@/components/ui/message').default;
const knowledge = jest.requireMock('@/hooks/use-knowledge-request');

const card = () => screen.getByTestId('generated-document-card');
const button = (name: string) => screen.getByRole('button', { name });

// Answers each document from its own state, whatever is asked when.
const answerEach = (documents: Record<string, object>) =>
  service.fetchGeneratedDocument.mockImplementation((id: string) =>
    Promise.resolve(answer(documents[id])),
  );

// Something the card is made of brings a watcher of the viewport that never
// reports under jsdom. This one says at once that what it watches is in view.
class InViewObserver {
  readonly root = null;
  readonly rootMargin = '';
  readonly thresholds = [];

  constructor(private readonly callback: IntersectionObserverCallback) {}

  observe(target: Element) {
    this.callback(
      [{ isIntersecting: true, target } as IntersectionObserverEntry],
      this as unknown as IntersectionObserver,
    );
  }

  unobserve() {}

  disconnect() {}

  takeRecords() {
    return [];
  }
}

beforeAll(() => {
  global.IntersectionObserver =
    InViewObserver as unknown as typeof IntersectionObserver;
  global.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
  Element.prototype.scrollIntoView = () => {};
});

beforeEach(() => {
  jest.clearAllMocks();
  // The server keeps the message's document alone unless a test says else.
  service.fetchGeneratedDocumentVersions.mockResolvedValue({
    data: { code: 0, data: [], total: 0 },
  });
  knowledge.useFetchDatasetsByIds.mockReturnValue({ data: [] });
  knowledge.useFetchKnowledgeList.mockReturnValue({
    list: [],
    loading: true,
    handleScroll: jest.fn(),
    hasNextPage: false,
  });
});

it('recovers a submitted Word draft by id after a failed first read without submitting it again', async () => {
  const word = {
    ...readyDocument,
    filename: '报告.docx',
    format: GeneratedDocumentFormat.Docx,
  };
  service.fetchGeneratedDocument
    .mockRejectedValueOnce(refused(404, 'generated document not found'))
    .mockResolvedValueOnce(answer(word));
  renderCard({ documentId: 'doc-1' });
  expect(await screen.findByRole('alert')).toHaveTextContent('文档不存在。');
  expect(
    screen.queryByTestId('generated-document-loading'),
  ).not.toBeInTheDocument();
  fireEvent.click(button('重试'));
  expect(
    await screen.findByTestId('generated-document-title'),
  ).toHaveTextContent('报告.docx');
  expect(button('下载')).toBeEnabled();
  expect(service.fetchGeneratedDocument.mock.calls).toEqual([
    ['doc-1'],
    ['doc-1'],
  ]);
  expect(service.regenerateGeneratedDocument).not.toHaveBeenCalled();
});

describe('a document being made', () => {
  beforeEach(() => {
    jest.useFakeTimers();
    // The clock moves only when a test moves it, so a change is told at once.
    notifyManager.setScheduler((callback) => callback());
  });
  afterEach(() => {
    notifyManager.setScheduler((callback) => setTimeout(callback, 0));
    jest.useRealTimers();
  });

  const advance = (ms: number) =>
    act(async () => {
      await jest.advanceTimersByTimeAsync(ms);
    });

  it('shows what a message told of it at once, and follows it until it is ready', async () => {
    service.fetchGeneratedDocument
      // The document is read back when the card is shown.
      .mockResolvedValueOnce(answer(pendingDocument))
      .mockResolvedValueOnce(answer(runningDocument))
      .mockResolvedValueOnce(answer(readyDocument));
    renderCard({ snapshot: pendingDocument });

    expect(card()).toHaveAttribute('data-status', 'pending');
    expect(screen.getByTestId('generated-document-title')).toHaveTextContent(
      '做一份季度总结 PPT',
    );
    expect(screen.getByText('排队中')).toBeInTheDocument();
    // A waiting document is said to be queued, and not to be being made.
    expect(screen.getByTestId('generated-document-progress')).toHaveTextContent(
      '排队中，尚未开始',
    );
    expect(
      screen.queryByRole('button', { name: '下载' }),
    ).not.toBeInTheDocument();

    await advance(1500);
    expect(card()).toHaveAttribute('data-status', 'running');
    expect(screen.getByText('生成中')).toBeInTheDocument();

    await advance(2250);
    expect(card()).toHaveAttribute('data-status', 'ready');
    expect(screen.getByText('已生成')).toBeInTheDocument();
    expect(screen.getByTestId('generated-document-title')).toHaveTextContent(
      '季度总结.pptx',
    );
    expect(screen.getByAltText('第 1 页')).toBeInTheDocument();
    expect(screen.getByAltText('第 2 页')).toBeInTheDocument();
    expect(button('下载')).toBeInTheDocument();
    expect(
      screen.queryByTestId('generated-document-progress'),
    ).not.toBeInTheDocument();

    // The document is finished: it is asked about no more.
    await advance(10 * 60 * 1000);
    expect(service.fetchGeneratedDocument).toHaveBeenCalledTimes(3);
  });

  it('asks no more once the card goes away', async () => {
    service.fetchGeneratedDocument.mockResolvedValue(answer(pendingDocument));
    const { unmount } = renderCard({ snapshot: pendingDocument });

    await advance(1500);
    const asked = service.fetchGeneratedDocument.mock.calls.length;
    expect(asked).toBe(2);

    unmount();
    await advance(10 * 60 * 1000);
    expect(service.fetchGeneratedDocument).toHaveBeenCalledTimes(asked);
  });

  it('says that asking failed, and asks again when told to', async () => {
    service.fetchGeneratedDocument
      .mockResolvedValueOnce(answer(pendingDocument))
      .mockRejectedValueOnce(new Error('Network Error'))
      .mockRejectedValueOnce(new Error('Network Error'))
      .mockRejectedValueOnce(new Error('Network Error'));
    renderCard({ snapshot: pendingDocument });

    await advance(1500 + 2250 + 3375);

    // Once when the card was shown, then three times without an answer.
    expect(service.fetchGeneratedDocument).toHaveBeenCalledTimes(4);
    expect(
      screen.getByTestId('generated-document-polling-failure'),
    ).toHaveTextContent('网络异常，请稍后重试。');

    service.fetchGeneratedDocument.mockResolvedValue(answer(readyDocument));
    fireEvent.click(button('重试'));
    expect(
      screen.queryByTestId('generated-document-polling-failure'),
    ).not.toBeInTheDocument();

    await advance(1500);
    expect(card()).toHaveAttribute('data-status', 'ready');
  });

  it('says so at once when the server refuses to tell of the document', async () => {
    service.fetchGeneratedDocument.mockRejectedValue(
      refused(404, 'generated document not found'),
    );
    renderCard({ snapshot: pendingDocument });

    await advance(1500);

    expect(
      screen.getByTestId('generated-document-polling-failure'),
    ).toHaveTextContent('文档不存在。');
    // The initial read and first poll can overlap. No later polls after refusal.
    await advance(10 * 60 * 1000);
    expect(service.fetchGeneratedDocument).toHaveBeenCalledTimes(2);
  });
});

describe('a failed document', () => {
  it('says why it failed', () => {
    answerEach({ 'doc-1': failedDocument });
    renderCard({ snapshot: failedDocument });

    expect(card()).toHaveAttribute('data-status', 'failed');
    expect(screen.getByText('生成失败')).toBeInTheDocument();
    expect(screen.getByTestId('generated-document-failed')).toHaveTextContent(
      '文档服务暂时不可用。',
    );
    expect(
      screen.queryByRole('button', { name: '下载' }),
    ).not.toBeInTheDocument();
  });

  it('is made again by the server from what was asked for it, and the card follows the new try', async () => {
    answerEach({ 'doc-1': failedDocument, 'doc-9': askedAgain });
    service.regenerateGeneratedDocument.mockResolvedValue(answer(askedAgain));
    renderCard({ snapshot: failedDocument });

    fireEvent.click(button('重新生成'));

    // Asked by the failed try's own id: what was asked for it is kept there.
    await waitFor(() =>
      expect(service.regenerateGeneratedDocument).toHaveBeenCalledWith(
        'doc-1',
        {
          request_key: expect.any(String),
        },
      ),
    );
    await waitFor(() =>
      expect(card()).toHaveAttribute('data-status', 'pending'),
    );
    // The new try is a version of its own, with the failed one as its parent,
    // and is no revision.
    expect(screen.getByTestId('generated-document-progress')).toHaveTextContent(
      '排队中，尚未开始',
    );

    // The failed try is still there to step back to.
    expect(screen.getByTestId('generated-document-versions')).toHaveTextContent(
      '第 2 / 2 版',
    );
    expect(button('下一版')).toBeDisabled();

    fireEvent.click(button('上一版'));

    expect(card()).toHaveAttribute('data-status', 'failed');
    expect(button('上一版')).toBeDisabled();
  });

  // What the server refuses to make again it says when asked.
  it('is offered to be made again whatever was asked for it', () => {
    const unsaid = { ...failedDocument, request: '' };
    answerEach({ 'doc-1': unsaid });
    renderCard({ snapshot: unsaid });

    expect(button('重新生成')).toBeInTheDocument();
  });

  it('is not made again from a page shared with others', () => {
    renderCard({ snapshot: failedDocument, readOnly: true });

    expect(card()).toHaveAttribute('data-status', 'failed');
    expect(
      screen.queryByRole('button', { name: '重新生成' }),
    ).not.toBeInTheDocument();
    expect(service.fetchGeneratedDocument).not.toHaveBeenCalled();
  });

  it('quotes what the model gateway refused', () => {
    const refusedByGateway = {
      ...failedDocument,
      error: 'you are not allowed to use this model',
    };
    answerEach({ 'doc-1': refusedByGateway });
    renderCard({ snapshot: refusedByGateway });

    expect(screen.getByTestId('generated-document-failed')).toHaveTextContent(
      'you are not allowed to use this model',
    );
  });

  // A making that was cut off. The server says so of the row, and keeps the
  // reason in its own words.
  const interruptedDocument = {
    ...failedDocument,
    error: 'the making was cut off: the service may have restarted',
    interrupted: true,
    stage: GeneratedDocumentStage.Writing,
    steps: [
      { stage: GeneratedDocumentStage.Planning, at: '2026-12-13T08:00:00Z' },
      { stage: GeneratedDocumentStage.Writing, at: '2026-12-13T08:00:20Z' },
    ],
  };

  it('says that the making was interrupted, keeping where it stopped and the steps it entered', () => {
    answerEach({ 'doc-1': interruptedDocument });
    renderCard({ snapshot: interruptedDocument });

    expect(screen.getByText('已中断')).toBeInTheDocument();
    expect(
      screen.getByTestId('generated-document-interrupted'),
    ).toHaveTextContent('制作已中断');
    expect(
      screen.getByTestId('generated-document-stopped-at'),
    ).toHaveTextContent('在「撰写」这一步停止');
    expect(screen.getByTestId('generated-document-steps')).toBeInTheDocument();
    expect(button('重试')).toBeInTheDocument();
    // The reason the server kept is not quoted, and nothing is said of why
    // the making stopped.
    expect(card().textContent).not.toMatch(/cut off|restart|重启|生成失败/);
  });

  it('is made again from the card when told to, where no question is open', async () => {
    answerEach({ 'doc-1': interruptedDocument, 'doc-9': askedAgain });
    service.regenerateGeneratedDocument.mockResolvedValue(answer(askedAgain));
    renderCard({ snapshot: interruptedDocument });

    fireEvent.click(button('重试'));

    await waitFor(() =>
      expect(service.regenerateGeneratedDocument).toHaveBeenCalledWith(
        'doc-1',
        {
          request_key: expect.any(String),
        },
      ),
    );
  });

  // The question that asked for it has no answer: trying again is continuing
  // that turn, and never a second making from the card.
  it('is tried again by continuing the question where that question has no answer', () => {
    const resume = jest.fn();
    answerEach({ 'doc-1': interruptedDocument });
    renderCard({
      snapshot: interruptedDocument,
      openTurn: { resume, busy: false },
    });

    expect(button('重试')).toBeEnabled();
    expect(
      screen.queryByRole('button', { name: '重新生成' }),
    ).not.toBeInTheDocument();

    fireEvent.click(button('重试'));

    expect(resume).toHaveBeenCalledTimes(1);
    expect(service.regenerateGeneratedDocument).not.toHaveBeenCalled();
  });

  it('offers to continue the question for a making that simply failed', () => {
    const resume = jest.fn();
    answerEach({ 'doc-1': failedDocument });
    renderCard({ snapshot: failedDocument, openTurn: { resume, busy: false } });

    expect(button('重试')).toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: '重新生成' }),
    ).not.toBeInTheDocument();

    fireEvent.click(button('重试'));

    expect(resume).toHaveBeenCalledTimes(1);
    expect(service.regenerateGeneratedDocument).not.toHaveBeenCalled();
  });

  // Even where the card could not make it again.
  it('offers to continue the question for a document the server does not make again', () => {
    const resume = jest.fn();
    const sheet = {
      ...failedDocument,
      format: GeneratedDocumentFormat.Xlsx,
    };
    answerEach({ 'doc-1': sheet });
    renderCard({ snapshot: sheet, openTurn: { resume, busy: false } });

    expect(button('重试')).toBeEnabled();
  });

  it('waits to continue the question while that cannot be done', () => {
    const resume = jest.fn();
    answerEach({ 'doc-1': interruptedDocument });
    renderCard({
      snapshot: interruptedDocument,
      openTurn: { resume, busy: true },
    });

    // Nothing else is offered in its place.
    expect(button('重试')).toBeDisabled();
    expect(
      screen.queryByRole('button', { name: '重新生成' }),
    ).not.toBeInTheDocument();

    fireEvent.click(button('重试'));

    expect(resume).not.toHaveBeenCalled();
    expect(service.regenerateGeneratedDocument).not.toHaveBeenCalled();
  });

  // The question is a key the server takes: asked again under it, the remake
  // the question asked for is answered, however many times it is sent.
  it('is made again under the key of the question that asked for it', async () => {
    const asked = {
      ...failedDocument,
      message_id: '4f0c9d2e-8b17-4a6e-9f3d-2c5b7a8e1d90',
    };
    answerEach({ 'doc-1': asked, 'doc-9': askedAgain });
    service.regenerateGeneratedDocument.mockResolvedValue(answer(askedAgain));
    renderCard({ snapshot: asked });

    fireEvent.click(button('重新生成'));

    await waitFor(() =>
      expect(service.regenerateGeneratedDocument).toHaveBeenCalledWith(
        'doc-1',
        {
          request_key: '4f0c9d2e-8b17-4a6e-9f3d-2c5b7a8e1d90',
        },
      ),
    );
  });
});

describe('an expired document', () => {
  it('says that the file expired, and makes it again from the server when told to', async () => {
    answerEach({ 'doc-1': expiredDocument, 'doc-9': askedAgain });
    service.regenerateGeneratedDocument.mockResolvedValue(answer(askedAgain));
    renderCard({ snapshot: expiredDocument });

    expect(screen.getByText('文件已过期')).toBeInTheDocument();
    expect(screen.getByTestId('generated-document-expired')).toHaveTextContent(
      '文件过期后不能下载和转存，可以重新生成。',
    );
    expect(
      screen.queryByRole('button', { name: '下载' }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: '转存' }),
    ).not.toBeInTheDocument();

    fireEvent.click(button('重新生成'));

    await waitFor(() =>
      expect(service.regenerateGeneratedDocument).toHaveBeenCalledWith(
        'doc-1',
        {
          request_key: expect.any(String),
        },
      ),
    );
    await waitFor(() =>
      expect(card()).toHaveAttribute('data-status', 'pending'),
    );
  });

  it('is not made again from a page shared with others', () => {
    renderCard({ snapshot: expiredDocument, readOnly: true });

    expect(screen.getByText('文件已过期')).toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: '重新生成' }),
    ).not.toBeInTheDocument();
  });

  // Where the question that asked for it has no answer, trying again is
  // continuing that turn.
  it('is tried again by continuing the question where that question has no answer', () => {
    const resume = jest.fn();
    answerEach({ 'doc-1': expiredDocument });
    renderCard({
      snapshot: expiredDocument,
      openTurn: { resume, busy: false },
    });

    expect(button('重试')).toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: '重新生成' }),
    ).not.toBeInTheDocument();

    fireEvent.click(button('重试'));

    expect(resume).toHaveBeenCalledTimes(1);
    expect(service.regenerateGeneratedDocument).not.toHaveBeenCalled();
  });
});

describe('a finished document', () => {
  beforeEach(() => {
    answerEach({ 'doc-1': readyDocument, 'doc-2': revised });
    service.reviseGeneratedDocument.mockResolvedValue(answer(revised));
  });

  // The file is named and typed like any other deck: the document alone says
  // which it is, and the card goes by what it says.
  it('is named by the format the document says it is', () => {
    const pictures = {
      ...readyDocument,
      format: GeneratedDocumentFormat.PptxImages,
    };
    answerEach({ 'doc-1': pictures });
    renderCard({ snapshot: pictures });

    expect(screen.getByText(/^PPT（图片版） · 共 2 页/)).toBeInTheDocument();
  });

  // The page the document service could not take a picture of is not offered,
  // and does not make the document look shorter.
  it('counts a page that has no picture among the pages of the document', () => {
    const gapped = {
      ...readyDocument,
      pages: [
        { index: 1, url: '/api/v1/generated-documents/doc-1/pages/1' },
        { index: 3, url: '/api/v1/generated-documents/doc-1/pages/3' },
      ],
    };
    answerEach({ 'doc-1': gapped });
    renderCard({ snapshot: gapped });

    expect(screen.getByText(/^PPT · 共 3 页/)).toBeInTheDocument();
    expect(screen.getByAltText('第 1 页')).toBeInTheDocument();
    expect(screen.queryByAltText('第 2 页')).not.toBeInTheDocument();
    expect(screen.getByAltText('第 3 页')).toBeInTheDocument();
  });

  it('shows its pages, how long it is kept, and what can be done with it', () => {
    renderCard({ snapshot: readyDocument });

    expect(screen.getByText('已生成')).toBeInTheDocument();
    expect(screen.getByAltText('第 1 页')).toBeInTheDocument();
    expect(screen.getByAltText('第 2 页')).toBeInTheDocument();
    expect(screen.getByText(/未转存，保留至/)).toBeInTheDocument();
    expect(button('下载')).toBeInTheDocument();
    expect(button('转存')).toBeInTheDocument();
    expect(button('修改')).toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: '重新生成' }),
    ).not.toBeInTheDocument();
    // Not the Word of a chat reply: no other Word is offered.
    expect(
      screen.queryByRole('button', { name: '再生成一份' }),
    ).not.toBeInTheDocument();
  });

  it('says that it is saved, and to which datasets', () => {
    answerEach({ 'doc-1': savedDocument });
    knowledge.useFetchDatasetsByIds.mockReturnValue({
      data: [
        { id: 'kb-1', name: '产品手册' },
        { id: 'kb-2', name: '培训资料' },
      ],
    });
    renderCard({ snapshot: savedDocument });

    expect(screen.getByTestId('generated-document-saved')).toHaveTextContent(
      '已转存到知识库 产品手册、培训资料',
    );
    expect(screen.getByText('已转存')).toBeInTheDocument();
    expect(screen.getByText(/已转存，长期保留/)).toBeInTheDocument();
    // It is saved already: it is not offered to be saved again.
    expect(
      screen.queryByRole('button', { name: '转存' }),
    ).not.toBeInTheDocument();
    expect(button('下载')).toBeInTheDocument();
  });

  it('links to the personal files for a document saved there', () => {
    const inFiles = { ...savedDocument, saved_to: 'file:9' };
    answerEach({ 'doc-1': inFiles });
    renderCard({ snapshot: inFiles });

    expect(screen.getByTestId('generated-document-saved')).toHaveTextContent(
      '已转存到个人文件',
    );
    expect(screen.getByRole('link', { name: '个人文件' })).toHaveAttribute(
      'href',
      '/files',
    );
  });

  it('keeps what is wrong with the pages closed until asked', () => {
    const withIssues = {
      ...readyDocument,
      issues: ['第 3 页文字太多', '第 5 页有一处重叠'],
    };
    answerEach({ 'doc-1': withIssues });
    renderCard({ snapshot: withIssues });

    const trigger = button('仍有 2 处待完善');
    expect(trigger).toHaveAttribute('aria-expanded', 'false');
    // Closed, what is wrong is not even drawn.
    expect(screen.queryByText('第 3 页文字太多')).not.toBeInTheDocument();

    fireEvent.click(trigger);

    expect(trigger).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByText('第 3 页文字太多')).toBeVisible();
    expect(screen.getByText('第 5 页有一处重叠')).toBeVisible();
  });

  it('shows what a revision changed, and why', () => {
    const changed = {
      ...revised,
      status: GeneratedDocumentStatus.Ready,
      changes: [
        { what: '精简了第 3 页的文字', why: '文字太多' },
        { what: '换了一张封面图', why: '' },
      ],
    };
    answerEach({ 'doc-1': changed });
    renderCard({ snapshot: changed });

    const changes = screen.getByTestId('generated-document-changes');
    expect(changes).toHaveTextContent('改了什么');
    expect(changes).toHaveTextContent('精简了第 3 页的文字');
    expect(changes).toHaveTextContent('原因：文字太多');
    expect(changes).toHaveTextContent('换了一张封面图');
  });

  it('sends a revision with the tag of the chip that was picked', async () => {
    const tagged = {
      ...readyDocument,
      tags: [
        { label: '文字太多', feedback: '文字太多：请精简每页的文字。' },
        { label: '换个配色', feedback: '换个配色：请用深蓝色。' },
      ],
    };
    answerEach({ 'doc-1': tagged, 'doc-2': revised });
    renderCard({ snapshot: tagged });

    fireEvent.click(button('换个配色'));

    await waitFor(() =>
      expect(service.reviseGeneratedDocument).toHaveBeenCalledWith('doc-1', {
        tags: ['换个配色'],
        request_key: expect.any(String),
      }),
    );
    await waitFor(() =>
      expect(card()).toHaveAttribute('data-status', 'pending'),
    );
    expect(screen.getByTestId('generated-document-progress')).toHaveTextContent(
      '排队中，尚未开始',
    );
  });

  it('keeps a clarification off the download path and answers against the parent', async () => {
    const asked = {
      ...readyDocument,
      status: GeneratedDocumentStatus.Clarify,
      parent_id: 'original',
      download_url: '',
      pages: [],
      question: { a: '更详细一些', b: '更简短一些' },
    };
    answerEach({ 'doc-1': asked, 'doc-2': revised });
    renderCard({ snapshot: asked });
    expect(
      screen.queryByRole('button', { name: '下载' }),
    ).not.toBeInTheDocument();
    fireEvent.click(button('更详细一些'));
    await waitFor(() =>
      expect(service.reviseGeneratedDocument).toHaveBeenCalledWith('original', {
        feedback: '更详细一些',
        request_key: expect.any(String),
      }),
    );
  });

  it.each(['更详细一些', '更简短一些'])(
    'sends "%s" as what is said against the document',
    async (picked) => {
      const asked = {
        ...readyDocument,
        question: {
          a: '更详细一些',
          b: '更简短一些',
          why: '不确定读者是否熟悉这个主题',
        },
      };
      answerEach({ 'doc-1': asked, 'doc-2': revised });
      renderCard({ snapshot: asked });

      expect(
        screen.getByTestId('generated-document-question'),
      ).toHaveTextContent('不确定读者是否熟悉这个主题');

      fireEvent.click(button(picked));

      await waitFor(() =>
        expect(service.reviseGeneratedDocument).toHaveBeenCalledWith('doc-1', {
          feedback: picked,
          request_key: expect.any(String),
        }),
      );
    },
  );

  it('says what the server refused instead of starting a revision', async () => {
    const tagged = {
      ...readyDocument,
      tags: [{ label: '文字太多', feedback: '文字太多：请精简每页的文字。' }],
    };
    answerEach({ 'doc-1': tagged });
    service.reviseGeneratedDocument.mockRejectedValue(
      refused(409, 'this generated document is not finished'),
    );
    renderCard({ snapshot: tagged });

    fireEvent.click(button('文字太多'));

    await waitFor(() => expect(message.error).toHaveBeenCalledTimes(1));
    expect(message.error).toHaveBeenCalledWith('文档还在生成中，请稍候。');
    expect(card()).toHaveAttribute('data-status', 'ready');
  });

  it('opens the saving of the document', () => {
    renderCard({ snapshot: readyDocument });

    fireEvent.click(button('转存'));

    expect(
      screen.getByTestId('save-generated-document-dialog'),
    ).toBeInTheDocument();
  });

  it('opens the revising of the document', () => {
    renderCard({ snapshot: readyDocument });

    fireEvent.click(button('修改'));

    expect(
      screen.getByTestId('revise-generated-document-dialog'),
    ).toBeInTheDocument();
  });

  // The Word of a chat reply. Asked for another on purpose, the reply's next
  // Word is shown on this card as a version of it, and the one before is left
  // as it was.
  it('shows another Word of the reply as its next version when asked for, and keeps the one before', async () => {
    // What the asking answers: the new version as it stands. A document read
    // alone names no family.
    const another = {
      ...pendingDocument,
      id: 'doc-8',
      parent_id: 'doc-1',
      session_id: 'session-1',
      message_id: 'reply-1',
    };
    const again = jest.fn().mockResolvedValue(another);
    answerEach({ 'doc-1': readyDocument, 'doc-8': another });
    renderCard({
      snapshot: readyDocument,
      anotherWord: { again, busy: false },
    });

    fireEvent.click(button('再生成一份'));

    expect(again).toHaveBeenCalledTimes(1);
    // Shown at once as it was answered: being made, a version of this one and
    // no revision.
    await waitFor(() =>
      expect(card()).toHaveAttribute('data-status', 'pending'),
    );
    expect(screen.getByTestId('generated-document-progress')).toHaveTextContent(
      '排队中，尚未开始',
    );
    expect(screen.getByTestId('generated-document-versions')).toHaveTextContent(
      '第 2 / 2 版',
    );
    expect(button('下一版')).toBeDisabled();
    // A version is being made: no other is asked for meanwhile.
    expect(
      screen.queryByRole('button', { name: '再生成一份' }),
    ).not.toBeInTheDocument();

    // The one made before is still there, as it was.
    fireEvent.click(button('上一版'));

    expect(card()).toHaveAttribute('data-status', 'ready');
    expect(screen.getByTestId('generated-document-title')).toHaveTextContent(
      '季度总结.pptx',
    );
    expect(button('下载')).toBeEnabled();
  });

  it('waits while another Word of the reply is asked for', () => {
    const again = jest.fn();
    answerEach({ 'doc-1': readyDocument });
    renderCard({ snapshot: readyDocument, anotherWord: { again, busy: true } });

    const asking = button('再生成一份');
    expect(asking).toBeDisabled();
    // Nothing else is started meanwhile.
    expect(button('修改')).toBeDisabled();

    fireEvent.click(asking);

    expect(again).not.toHaveBeenCalled();
  });

  // A reply that has no Word is refused there, and nothing is registered: no
  // version appears that was not made.
  it('says what the server refused instead of another Word, and shows nothing else', async () => {
    const again = jest
      .fn()
      .mockRejectedValue(refused(404, 'generated document not found'));
    answerEach({ 'doc-1': readyDocument });
    renderCard({
      snapshot: readyDocument,
      anotherWord: { again, busy: false },
    });

    fireEvent.click(button('再生成一份'));

    await waitFor(() => expect(message.error).toHaveBeenCalledTimes(1));
    expect(message.error).toHaveBeenCalledWith('文档不存在。');
    expect(card()).toHaveAttribute('data-status', 'ready');
    expect(
      screen.queryByTestId('generated-document-versions'),
    ).not.toBeInTheDocument();
  });

  it('offers no revision of text that was only written out', () => {
    const writtenOut = {
      ...readyDocument,
      format: GeneratedDocumentFormat.Markdown,
      pages: undefined,
    };
    answerEach({ 'doc-1': writtenOut });
    renderCard({ snapshot: writtenOut });

    expect(screen.getByText(/^Markdown ·/)).toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: '修改' }),
    ).not.toBeInTheDocument();
    expect(button('下载')).toBeInTheDocument();
  });
});

describe('a document on a page shared with others', () => {
  it('never resolves private save destinations from a read-only snapshot', () => {
    renderCard({ snapshot: savedDocument, readOnly: true });
    expect(screen.queryByTestId('generated-document-saved')).not.toBeInTheDocument();
    expect(knowledge.useFetchDatasetsByIds).not.toHaveBeenCalled();
    expect(button('下载')).toBeInTheDocument();
  });

  it('is shown, and nothing is offered that would change it', () => {
    const offered = {
      ...readyDocument,
      tags: [{ label: '文字太多', feedback: '文字太多：请精简每页的文字。' }],
      question: { a: '更详细一些', b: '更简短一些' },
    };
    renderCard({
      snapshot: offered,
      readOnly: true,
      anotherWord: { again: jest.fn(), busy: false },
    });

    expect(card()).toHaveAttribute('data-status', 'ready');
    expect(screen.getByAltText('第 1 页')).toBeInTheDocument();
    expect(button('下载')).toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: '转存' }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: '再生成一份' }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: '修改' }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: '文字太多' }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByTestId('generated-document-question'),
    ).not.toBeInTheDocument();
    // Nothing is read that the page was not given.
    expect(service.fetchGeneratedDocument).not.toHaveBeenCalled();
    expect(service.fetchGeneratedDocumentVersions).not.toHaveBeenCalled();
  });
});

// A document is saved once whatever may be asked at once: of the requests that
// arrive together the first puts the copy where it is kept, and the others are
// refused before they put anything anywhere. While a saving goes on the
// document is told of as not saved; it is said to be saved only when a read
// says so.
describe('a document being saved', () => {
  const dialog = () =>
    within(screen.getByTestId('save-generated-document-dialog'));
  const savedInFiles = { ...savedDocument, saved_to: 'file:9' };

  it('sends a saving once however many times it is asked for while it goes on', async () => {
    service.saveGeneratedDocument.mockReturnValue(new Promise(() => {}));
    renderCard({ snapshot: readyDocument });
    fireEvent.click(button('转存'));
    const saving = dialog();

    fireEvent.click(saving.getByRole('button', { name: '转存' }));

    await waitFor(() =>
      expect(service.saveGeneratedDocument).toHaveBeenCalledTimes(1),
    );
    // On its way, the saving is not sent again.
    expect(saving.getByRole('button', { name: '转存' })).toBeDisabled();
    fireEvent.click(saving.getByRole('button', { name: '转存' }));
    expect(service.saveGeneratedDocument).toHaveBeenCalledTimes(1);
  });

  it('is not said to be saved while another saving of it goes on: it says to wait, and reads again when told to', async () => {
    // Read as not saved: when shown, right after the refusal, and again after.
    answerEach({ 'doc-1': readyDocument });
    service.saveGeneratedDocument.mockRejectedValue(
      refused(409, 'the document was already started'),
    );
    renderCard({ snapshot: readyDocument });
    fireEvent.click(button('转存'));
    const saving = dialog();

    fireEvent.click(saving.getByRole('button', { name: '转存' }));

    expect(await saving.findByRole('alert')).toHaveTextContent(
      '这份文档正在转存',
    );
    expect(message.success).not.toHaveBeenCalled();
    expect(screen.queryByText('已转存')).not.toBeInTheDocument();

    // The document is read again: once when shown, once after the refusal.
    await waitFor(() =>
      expect(service.fetchGeneratedDocument).toHaveBeenCalledTimes(2),
    );
    // Nothing is sent again until the document is read once more.
    expect(
      saving.queryByRole('button', { name: '转存' }),
    ).not.toBeInTheDocument();

    fireEvent.click(saving.getByRole('button', { name: '刷新' }));

    await waitFor(() =>
      expect(service.fetchGeneratedDocument).toHaveBeenCalledTimes(3),
    );
    expect(service.saveGeneratedDocument).toHaveBeenCalledTimes(1);
    // Still not saved: the saving may be asked for again.
    expect(await saving.findByRole('button', { name: '转存' })).toBeEnabled();
    expect(screen.queryByText('已转存')).not.toBeInTheDocument();
  });

  it('is said to be saved once a read says so, and the saving is over then', async () => {
    service.fetchGeneratedDocument
      // Not saved when shown and right after the refusal; the other saving
      // ends before the document is read again.
      .mockResolvedValueOnce(answer(readyDocument))
      .mockResolvedValueOnce(answer(readyDocument))
      .mockResolvedValueOnce(answer(savedInFiles));
    service.saveGeneratedDocument.mockRejectedValue(
      refused(409, 'the document was already started'),
    );
    renderCard({ snapshot: readyDocument });
    fireEvent.click(button('转存'));
    fireEvent.click(dialog().getByRole('button', { name: '转存' }));
    await dialog().findByRole('alert');
    await waitFor(() =>
      expect(service.fetchGeneratedDocument).toHaveBeenCalledTimes(2),
    );

    fireEvent.click(dialog().getByRole('button', { name: '刷新' }));

    await waitFor(() =>
      expect(
        screen.queryByTestId('save-generated-document-dialog'),
      ).not.toBeInTheDocument(),
    );
    expect(service.fetchGeneratedDocument).toHaveBeenCalledTimes(3);
    // Said by what was read, and by nothing else: this request saved nothing.
    expect(screen.getByText('已转存')).toBeInTheDocument();
    expect(screen.getByTestId('generated-document-saved')).toHaveTextContent(
      '已转存到个人文件',
    );
    expect(
      screen.queryByRole('button', { name: '转存' }),
    ).not.toBeInTheDocument();
    expect(message.success).not.toHaveBeenCalled();
    expect(service.saveGeneratedDocument).toHaveBeenCalledTimes(1);
  });

  it('is not asked to be saved again once told it was saved already', async () => {
    service.fetchGeneratedDocument
      .mockResolvedValueOnce(answer(readyDocument))
      .mockResolvedValue(answer(savedInFiles));
    service.saveGeneratedDocument.mockRejectedValue(
      refused(409, 'this generated document was already saved'),
    );
    renderCard({ snapshot: readyDocument });
    fireEvent.click(button('转存'));
    fireEvent.click(dialog().getByRole('button', { name: '转存' }));

    expect(await dialog().findByRole('alert')).toHaveTextContent(
      '这份文档已经转存过了。',
    );
    // The document is read again, and says saved: nothing offers to save it
    // again.
    await waitFor(() =>
      expect(
        screen.getByTestId('generated-document-saved'),
      ).toBeInTheDocument(),
    );
    expect(dialog().getByRole('button', { name: '转存' })).toBeDisabled();
    expect(message.success).not.toHaveBeenCalled();
  });
});

describe('the versions of a document', () => {
  // What the server answers when asked what it keeps of a document.
  const kept = (...documents: object[]) =>
    Promise.resolve({
      data: { code: 0, data: documents, total: documents.length },
    });
  // The first version, and the revision made of it in a session that is over:
  // the message still tells of the first alone.
  const newestVersion = {
    ...readyDocument,
    id: 'doc-2',
    parent_id: 'doc-1',
    filename: '季度总结（第二版）.pptx',
  };

  it('drops previously visited versions once a refreshed history excludes them', async () => {
    const client = new QueryClient();
    answerEach({ 'doc-1': readyDocument, 'doc-2': newestVersion });
    service.fetchGeneratedDocumentVersions
      .mockResolvedValueOnce(kept(readyDocument, newestVersion))
      .mockResolvedValue(kept(readyDocument));
    render(
      <QueryClientProvider client={client}>
        <MemoryRouter>
          <TooltipProvider>
            <GeneratedDocumentCard
              documentId="doc-1"
              snapshot={readyDocument}
            />
          </TooltipProvider>
        </MemoryRouter>
      </QueryClientProvider>,
    );
    await screen.findByTestId('generated-document-versions');
    fireEvent.click(button('上一版'));
    fireEvent.click(button('下一版'));
    expect(screen.getByTestId('generated-document-title')).toHaveTextContent(
      newestVersion.filename,
    );
    await act(async () => {
      await client.invalidateQueries();
    });
    await waitFor(() =>
      expect(
        screen.queryByTestId('generated-document-versions'),
      ).not.toBeInTheDocument(),
    );
    expect(screen.getByTestId('generated-document-title')).toHaveTextContent(
      '季度总结.pptx',
    );
  });

  it('shows only the supplied read-only snapshot even when a private version is cached', () => {
    const client = new QueryClient();
    client.setQueryData(
      ['generated-document', 'detail', 'doc-1'],
      readyDocument,
    );
    client.setQueryData(
      ['generated-document', 'versions', 'doc-1'],
      [readyDocument, newestVersion],
    );
    const shared = { ...readyDocument, filename: '已分享.pptx' };
    render(
      <QueryClientProvider client={client}>
        <MemoryRouter>
          <TooltipProvider>
            <GeneratedDocumentCard
              documentId="doc-1"
              snapshot={shared}
              readOnly
            />
          </TooltipProvider>
        </MemoryRouter>
      </QueryClientProvider>,
    );
    expect(screen.getByTestId('generated-document-title')).toHaveTextContent(
      shared.filename,
    );
    expect(
      screen.queryByTestId('generated-document-versions'),
    ).not.toBeInTheDocument();
    expect(service.fetchGeneratedDocument).not.toHaveBeenCalled();
    expect(service.fetchGeneratedDocumentVersions).not.toHaveBeenCalled();
  });

  it('are found again when the card is mounted anew', async () => {
    answerEach({ 'doc-1': readyDocument, 'doc-2': newestVersion });
    service.fetchGeneratedDocumentVersions.mockResolvedValue(
      kept(readyDocument, newestVersion),
    );
    const { unmount } = renderCard({ snapshot: readyDocument });
    unmount();

    renderCard({ snapshot: readyDocument });

    // The newest is shown, and the one before it is stepped back to.
    await waitFor(() =>
      expect(screen.getByTestId('generated-document-title')).toHaveTextContent(
        '季度总结（第二版）.pptx',
      ),
    );
    expect(screen.getByTestId('generated-document-versions')).toHaveTextContent(
      '第 2 / 2 版',
    );
    expect(button('下一版')).toBeDisabled();

    fireEvent.click(button('上一版'));

    expect(screen.getByTestId('generated-document-title')).toHaveTextContent(
      '季度总结.pptx',
    );
    expect(button('上一版')).toBeDisabled();

    fireEvent.click(button('下一版'));

    expect(screen.getByTestId('generated-document-title')).toHaveTextContent(
      '季度总结（第二版）.pptx',
    );
  });

  // Two messages of a conversation carry the first version and the revision.
  // Each card shows the version its message carries, so no file shows twice.
  it('leaves the newest to the message that carries it, and shows its own', async () => {
    answerEach({ 'doc-1': readyDocument, 'doc-2': newestVersion });
    service.fetchGeneratedDocumentVersions.mockResolvedValue(
      kept(readyDocument, newestVersion),
    );

    renderCard({ snapshot: readyDocument, messageDocuments: ['doc-2'] });

    await waitFor(() =>
      expect(
        screen.getByTestId('generated-document-versions'),
      ).toHaveTextContent('第 1 / 2 版'),
    );
    expect(screen.getByTestId('generated-document-title')).toHaveTextContent(
      '季度总结.pptx',
    );
    expect(button('上一版')).toBeDisabled();

    // The version the other message carries is still a step away.
    fireEvent.click(button('下一版'));

    expect(screen.getByTestId('generated-document-title')).toHaveTextContent(
      '季度总结（第二版）.pptx',
    );
  });

  it('shows the newest when its own message carries it', async () => {
    answerEach({ 'doc-1': readyDocument, 'doc-2': newestVersion });
    service.fetchGeneratedDocumentVersions.mockResolvedValue(
      kept(readyDocument, newestVersion),
    );

    renderCard({
      documentId: 'doc-2',
      snapshot: newestVersion,
      messageDocuments: ['doc-2'],
    });

    await waitFor(() =>
      expect(
        screen.getByTestId('generated-document-versions'),
      ).toHaveTextContent('第 2 / 2 版'),
    );
    expect(screen.getByTestId('generated-document-title')).toHaveTextContent(
      '季度总结（第二版）.pptx',
    );
  });

  // A revision made from one card of a conversation is shown by that card
  // alone: another card of the family keeps the version its message carries.
  it.each([
    ['doc-1', ['第三版.pptx', newestVersion.filename]],
    ['doc-2', [readyDocument.filename, '第三版.pptx']],
  ] as const)('restores the revision of %s only on the correct message', async (parent, names) => {
    const third = {
      ...readyDocument,
      id: 'doc-3',
      parent_id: parent,
      filename: '第三版.pptx',
    };
    answerEach({ 'doc-1': readyDocument, 'doc-2': newestVersion, 'doc-3': third });
    service.fetchGeneratedDocumentVersions.mockResolvedValue(
      kept(readyDocument, newestVersion, third),
    );
    render(
      <QueryClientProvider client={new QueryClient()}>
        <MemoryRouter>
          <TooltipProvider>
            <ConversationDocuments documents={['doc-1', 'doc-2']}>
              <GeneratedDocumentCard documentId="doc-1" snapshot={readyDocument} />
              <GeneratedDocumentCard documentId="doc-2" snapshot={newestVersion} />
            </ConversationDocuments>
          </TooltipProvider>
        </MemoryRouter>
      </QueryClientProvider>,
    );
    await waitFor(() => {
      const badges = screen.getAllByTestId('generated-document-versions');
      expect(badges).toHaveLength(2);
      const titles = screen.getAllByTestId('generated-document-title');
      expect(titles.map((title) => title.textContent)).toEqual(names);
    });
  });

  it('leaves to its own card the version a card made', async () => {
    const tagged = {
      ...readyDocument,
      tags: [{ label: '换个配色', feedback: '换个配色：请用深蓝色。' }],
    };
    const third = {
      ...readyDocument,
      id: 'doc-3',
      parent_id: 'doc-1',
      filename: '季度总结（第三版）.pptx',
    };
    answerEach({ 'doc-1': tagged, 'doc-2': newestVersion, 'doc-3': third });
    let family = [readyDocument, newestVersion];
    service.fetchGeneratedDocumentVersions.mockImplementation(() =>
      kept(...family),
    );
    service.reviseGeneratedDocument.mockImplementation(() => {
      family = [readyDocument, newestVersion, third];
      return Promise.resolve(answer(third));
    });

    const client = new QueryClient({
      defaultOptions: {
        queries: { retry: false },
        mutations: { retry: false },
      },
    });
    const cards = (key: string) => (
      <QueryClientProvider client={client}>
        <MemoryRouter>
          <TooltipProvider>
            <ConversationDocuments documents={['doc-2']}>
              <GeneratedDocumentCard key={key} documentId="doc-1" snapshot={tagged} />
              <GeneratedDocumentCard
                documentId="doc-2"
                snapshot={newestVersion}
              />
            </ConversationDocuments>
          </TooltipProvider>
        </MemoryRouter>
      </QueryClientProvider>
    );
    const view = render(cards('initial'));
    const [first, second] = view.getAllByTestId('generated-document-card');
    const titleOf = (card: HTMLElement) =>
      within(card).getByTestId('generated-document-title');
    await waitFor(() =>
      expect(
        within(first).getByTestId('generated-document-versions'),
      ).toHaveTextContent('第 1 / 2 版'),
    );
    expect(titleOf(second)).toHaveTextContent('季度总结（第二版）.pptx');

    fireEvent.click(within(first).getByRole('button', { name: '换个配色' }));

    await waitFor(() =>
      expect(titleOf(first)).toHaveTextContent('季度总结（第三版）.pptx'),
    );
    // Both cards read the family again once the version was made.
    await waitFor(() =>
      expect(service.fetchGeneratedDocumentVersions).toHaveBeenCalledTimes(4),
    );
    await waitFor(() =>
      expect(
        within(second).getByTestId('generated-document-versions'),
      ).toHaveTextContent('第 2 / 3 版'),
    );
    expect(titleOf(second)).toHaveTextContent('季度总结（第二版）.pptx');

    // Scrolling off screen recycles just this card. The conversation stays.
    view.rerender(cards('remounted'));
    await waitFor(() =>
      expect(view.getAllByTestId('generated-document-title').map((el) => el.textContent))
        .toEqual([third.filename, newestVersion.filename]),
    );
  });

  it('are read again once a version was made, and are listed once', async () => {
    answerEach({ 'doc-1': failedDocument, 'doc-9': askedAgain });
    service.regenerateGeneratedDocument.mockResolvedValue(answer(askedAgain));
    service.fetchGeneratedDocumentVersions
      .mockResolvedValueOnce(kept(failedDocument))
      .mockResolvedValue(kept(failedDocument, askedAgain));
    renderCard({ snapshot: failedDocument });

    fireEvent.click(button('重新生成'));

    await waitFor(() =>
      expect(service.fetchGeneratedDocumentVersions).toHaveBeenCalledTimes(2),
    );
    await waitFor(() =>
      expect(card()).toHaveAttribute('data-status', 'pending'),
    );
    expect(screen.getByTestId('generated-document-versions')).toHaveTextContent(
      '第 2 / 2 版',
    );
    expect(button('下一版')).toBeDisabled();
  });

  it('leave the document as it is when they cannot be read', async () => {
    answerEach({ 'doc-1': readyDocument });
    service.fetchGeneratedDocumentVersions.mockRejectedValue(
      new Error('Network Error'),
    );
    renderCard({ snapshot: readyDocument });

    await waitFor(() =>
      expect(service.fetchGeneratedDocumentVersions).toHaveBeenCalledTimes(1),
    );
    expect(button('下载')).toBeInTheDocument();
    expect(
      screen.queryByTestId('generated-document-versions'),
    ).not.toBeInTheDocument();
  });
});

describe('the steps of a making', () => {
  // What the server tells while a document is written: planning began, then
  // writing. Nothing is told of the steps after, for none began.
  const writing = {
    ...runningDocument,
    stage: GeneratedDocumentStage.Writing,
    steps: [
      { stage: GeneratedDocumentStage.Planning, at: '2026-12-13T08:00:00Z' },
      { stage: GeneratedDocumentStage.Writing, at: '2026-12-13T08:00:20Z' },
    ],
  };

  it('says the step the server tells of, and no other', () => {
    service.fetchGeneratedDocument.mockResolvedValue(answer(writing));
    renderCard({ snapshot: writing });

    expect(screen.getByTestId('generated-document-progress')).toHaveTextContent(
      '正在撰写…',
    );
    // No step that did not begin is named, and no share of the work is said.
    expect(card().textContent).not.toMatch(/排版|检查|导出|保存|%|％/);
  });

  it('lists the steps entered so far, each with when it began', () => {
    service.fetchGeneratedDocument.mockResolvedValue(answer(writing));
    renderCard({ snapshot: writing });

    const steps = screen.getByTestId('generated-document-steps');
    const told = [...steps.querySelectorAll('li')].map(
      (item) => item.textContent,
    );
    expect(told).toEqual([
      expect.stringMatching(/^规划\d{2}:\d{2}:\d{2}$/),
      expect.stringMatching(/^撰写\d{2}:\d{2}:\d{2}$/),
    ]);
    expect(steps.querySelector('li:last-child')).toHaveAttribute(
      'aria-current',
      'step',
    );

    // They are read when asked for.
    fireEvent.click(screen.getByText('查看已进行的步骤'));
    expect(within(steps).getAllByRole('listitem')).toHaveLength(2);
  });

  // The register tells of its own step and no other: a generation made today
  // is told of saving alone.
  it('says a single step without a list of steps', () => {
    const saving = {
      ...runningDocument,
      stage: GeneratedDocumentStage.Saving,
      steps: [
        { stage: GeneratedDocumentStage.Saving, at: '2026-12-13T08:00:40Z' },
      ],
    };
    service.fetchGeneratedDocument.mockResolvedValue(answer(saving));
    renderCard({ snapshot: saving });

    expect(screen.getByTestId('generated-document-progress')).toHaveTextContent(
      '正在保存…',
    );
    expect(
      screen.queryByTestId('generated-document-steps'),
    ).not.toBeInTheDocument();
  });

  // A document made before steps were kept, or one that began none: only that
  // it is being made is said, as before.
  it('says only that the document is being made while no step was told of', () => {
    service.fetchGeneratedDocument.mockResolvedValue(answer(runningDocument));
    renderCard({ snapshot: runningDocument });

    expect(screen.getByTestId('generated-document-progress')).toHaveTextContent(
      '正在生成文档…',
    );
    expect(
      screen.queryByTestId('generated-document-steps'),
    ).not.toBeInTheDocument();
  });

  // A step this does not know is not guessed at.
  it('says only that the document is being made of a step it does not know', () => {
    const unknown = { ...runningDocument, stage: 'rendering' } as never;
    service.fetchGeneratedDocument.mockResolvedValue(answer(unknown));
    renderCard({ snapshot: unknown });

    expect(screen.getByTestId('generated-document-progress')).toHaveTextContent(
      '正在生成文档…',
    );
    expect(
      screen.queryByTestId('generated-document-steps'),
    ).not.toBeInTheDocument();
  });

  // Where a making stopped is told with the failure.
  it('says where a failed making stopped', () => {
    const stopped = {
      ...failedDocument,
      stage: GeneratedDocumentStage.Layout,
      steps: [
        { stage: GeneratedDocumentStage.Writing, at: '2026-12-13T08:00:20Z' },
        { stage: GeneratedDocumentStage.Layout, at: '2026-12-13T08:00:30Z' },
      ],
    };
    service.fetchGeneratedDocument.mockResolvedValue(answer(stopped));
    renderCard({ snapshot: stopped });

    expect(
      screen.getByTestId('generated-document-stopped-at'),
    ).toHaveTextContent('在「排版」这一步停止');
  });

  it('says nothing of a step for a failure that carries none', () => {
    service.fetchGeneratedDocument.mockResolvedValue(answer(failedDocument));
    renderCard({ snapshot: failedDocument });

    expect(
      screen.queryByTestId('generated-document-stopped-at'),
    ).not.toBeInTheDocument();
  });
});

// A making of a version that kept no heartbeat: the server cannot say whether
// it is still being made, and neither does the card.
describe('a making whose maker reports nothing', () => {
  const silent = {
    ...runningDocument,
    heartbeat_at: undefined,
    stage: GeneratedDocumentStage.Writing,
    steps: [
      { stage: GeneratedDocumentStage.Planning, at: '2026-12-13T08:00:00Z' },
      { stage: GeneratedDocumentStage.Writing, at: '2026-12-13T08:00:20Z' },
    ],
  };

  it('says that it cannot be confirmed, and not that it is being made', () => {
    service.fetchGeneratedDocument.mockResolvedValue(answer(silent));
    renderCard({ snapshot: silent });

    expect(screen.getByText('无法确认')).toBeInTheDocument();
    expect(screen.queryByText('生成中')).not.toBeInTheDocument();
    expect(screen.getByTestId('generated-document-progress')).toHaveTextContent(
      '无法确认是否仍在制作',
    );
    expect(card().textContent).not.toMatch(/正在/);
  });

  // The steps the pipeline told of are kept: they are what the server keeps.
  it('still lists the steps it was told of', () => {
    service.fetchGeneratedDocument.mockResolvedValue(answer(silent));
    renderCard({ snapshot: silent });

    const steps = screen.getByTestId('generated-document-steps');
    expect(
      [...steps.querySelectorAll('li')].map((item) => item.textContent),
    ).toEqual([
      expect.stringMatching(/^规划\d{2}:\d{2}:\d{2}$/),
      expect.stringMatching(/^撰写\d{2}:\d{2}:\d{2}$/),
    ]);
  });

  // A heartbeat of the zero time is no heartbeat.
  it('is taken for silent while the heartbeat is the zero time', () => {
    const unset = { ...runningDocument, heartbeat_at: '0001-01-01T00:00:00Z' };
    service.fetchGeneratedDocument.mockResolvedValue(answer(unset));
    renderCard({ snapshot: unset });

    expect(screen.getByText('无法确认')).toBeInTheDocument();
  });
});

it('hides stale file metadata after permission loss and rechecks without a new generation', async () => {
  service.fetchGeneratedDocument
    .mockRejectedValueOnce(refused(403, 'permission denied'))
    .mockResolvedValueOnce(answer(readyDocument));
  renderCard({ snapshot: readyDocument });
  await screen.findByRole('alert');
  expect(screen.queryByText('季度总结.pptx')).not.toBeInTheDocument();
  expect(
    screen.queryByTestId('generated-document-title'),
  ).not.toBeInTheDocument();
  fireEvent.click(button('重试'));
  expect(
    await screen.findByTestId('generated-document-title'),
  ).toHaveTextContent('季度总结.pptx');
  expect(service.fetchGeneratedDocument).toHaveBeenCalledTimes(2);
});

it('hides a ready file when its version history is denied and rechecks on retry', async () => {
  service.fetchGeneratedDocument.mockResolvedValue(answer(readyDocument));
  service.fetchGeneratedDocumentVersions.mockRejectedValueOnce(
    refused(403, 'permission denied'),
  );
  renderCard({ snapshot: readyDocument });
  await screen.findByRole('alert');
  expect(
    screen.queryByTestId('generated-document-title'),
  ).not.toBeInTheDocument();
  fireEvent.click(button('重试'));
  expect(
    await screen.findByTestId('generated-document-title'),
  ).toHaveTextContent('季度总结.pptx');
  expect(service.fetchGeneratedDocumentVersions).toHaveBeenCalledTimes(2);
});
