import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react';
import { MemoryRouter } from 'react-router';
import { TooltipProvider } from '@/components/ui/tooltip';
import { answer } from '@/components/document-download-button/test-support/documents';
import { MessageType } from '@/constants/chat';
import { GeneratedDocumentStatus } from '@/interfaces/database/generated-document';
import MessageItem from '../index';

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

jest.mock('@/hooks/use-knowledge-request', () => ({
  useFetchDatasetsByIds: jest.fn(),
  useFetchKnowledgeList: jest.fn(),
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

// What is around the answer of a message has no say in its export.
jest.mock('@/components/next-markdown-content', () => ({
  __esModule: true,
  default: () => null,
}));
jest.mock('../reference-image-list', () => ({
  ReferenceImageList: () => null,
}));
jest.mock('../uploaded-message-files', () => ({
  UploadedMessageFiles: () => null,
}));
jest.mock('../../hanhai-mingwei-avatar', () => ({
  HanhaiMingweiAvatar: () => null,
}));
jest.mock('@/components/svg-icon', () => ({
  __esModule: true,
  default: () => null,
}));
jest.mock('@/pages/agent/log-sheet/workflow-timeline', () => ({
  WorkFlowTimeline: () => null,
}));
jest.mock('../../theme-provider', () => ({
  useTheme: () => ({ theme: 'light' }),
}));
jest.mock('../group-button', () => ({
  AssistantGroupButton: () => <div data-testid="assistant-buttons" />,
  UserGroupButton: () => null,
}));

jest.mock('@/utils/file-util', () => ({
  ...jest.requireActual('@/utils/file-util'),
  downloadFileFromBlob: jest.fn(),
}));

jest.mock('@/utils/authorization-util', () => ({
  __esModule: true,
  ...jest.requireActual('@/utils/authorization-util'),
  redirectToLogin: jest.fn(),
}));

const service = jest.requireMock('@/services/generated-document-service');
const knowledge = jest.requireMock('@/hooks/use-knowledge-request');

// What the Message node tells of the file it exported a message as.
const exported = {
  doc_id: 'doc-7',
  format: 'pdf',
  file_name: '会议纪要.pdf',
  filename: '会议纪要.pdf',
  download_url: '/api/v1/generated-documents/doc-7/download',
  preview_url: '/api/v1/generated-documents/doc-7/pages/1',
  status: GeneratedDocumentStatus.Ready,
  expires_at: '2026-12-20T08:00:00Z',
  expired: false,
  saved: false,
};

// What the document says of itself.
const exportedDocument = {
  id: 'doc-7',
  status: GeneratedDocumentStatus.Ready,
  kind: 'message_export',
  format: 'pdf',
  path: 'text',
  filename: '会议纪要.pdf',
  request: '',
  size: 2048,
  created_at: '2026-12-13T08:00:00Z',
  expires_at: '2026-12-20T08:00:00Z',
  expired: false,
  saved: false,
  download_url: '/api/v1/generated-documents/doc-7/download',
};

const card = () => screen.getByTestId('generated-document-card');

// A message of a conversation, as the conversation shows it.
function renderMessage(item: Record<string, unknown>, isShare = false) {
  const client = new QueryClient({
    defaultOptions: {
      queries: { retry: false },
      mutations: { retry: false },
    },
  });
  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter>
        <TooltipProvider>
          <MessageItem
            item={{
              id: 'message-1',
              role: MessageType.Assistant,
              content: '会议纪要已整理好。',
              ...item,
            }}
            isShare={isShare}
          />
        </TooltipProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

beforeAll(() => {
  global.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
  Element.prototype.scrollIntoView = () => {};
});

beforeEach(() => {
  jest.clearAllMocks();
  knowledge.useFetchDatasetsByIds.mockReturnValue({ data: [] });
  knowledge.useFetchKnowledgeList.mockReturnValue({
    list: [],
    loading: true,
    handleScroll: jest.fn(),
    hasNextPage: false,
  });
});

describe("a message's export", () => {
  it('is shown under the answer as the card of the document it is', async () => {
    service.fetchGeneratedDocument.mockResolvedValue(answer(exportedDocument));
    renderMessage({ attachment: exported });

    expect(screen.getByTestId('assistant-buttons')).toBeInTheDocument();
    expect(card()).toHaveAttribute('data-status', 'ready');
    expect(
      within(card()).getByTestId('generated-document-title'),
    ).toHaveTextContent('会议纪要.pdf');
    expect(within(card()).getByText(/^PDF/)).toBeInTheDocument();
    expect(within(card()).getByText(/未转存，保留至/)).toBeInTheDocument();
    // The document is read for what it is now, and offers what any document
    // does: its download, and its saving elsewhere. It is the message's own
    // text, not a model's writing, so it is not offered to be revised.
    expect(within(card()).getByRole('button', { name: '下载' })).toBeEnabled();
    expect(
      within(card()).queryByRole('button', { name: '修改' }),
    ).not.toBeInTheDocument();
    expect(
      await within(card()).findByRole('button', { name: '转存' }),
    ).toBeEnabled();
    await waitFor(() =>
      expect(service.fetchGeneratedDocument).toHaveBeenCalledWith('doc-7'),
    );
    expect(
      within(card()).queryByRole('button', { name: '修改' }),
    ).not.toBeInTheDocument();
  });

  it('offers the saving of the document', async () => {
    service.fetchGeneratedDocument.mockResolvedValue(answer(exportedDocument));
    renderMessage({ attachment: exported });

    fireEvent.click(await screen.findByRole('button', { name: '转存' }));

    expect(
      screen.getByTestId('save-generated-document-dialog'),
    ).toBeInTheDocument();
  });

  // The message told of its file when it was written; the file is kept for the
  // retention only, and the expired one is made again from the server.
  it('says that the file expired since, and has the server make it again', async () => {
    const expiredNow = {
      ...exportedDocument,
      status: GeneratedDocumentStatus.Expired,
      expired: true,
      download_url: undefined,
    };
    const again = {
      ...exportedDocument,
      id: 'doc-9',
      status: GeneratedDocumentStatus.Pending,
      parent_id: 'doc-7',
      download_url: undefined,
    };
    service.fetchGeneratedDocument.mockImplementation((id: string) =>
      Promise.resolve(answer(id === 'doc-9' ? again : expiredNow)),
    );
    service.regenerateGeneratedDocument.mockResolvedValue(answer(again));
    renderMessage({ attachment: exported });

    expect(await within(card()).findByText('文件已过期')).toBeInTheDocument();
    expect(
      within(card()).queryByRole('button', { name: '下载' }),
    ).not.toBeInTheDocument();

    fireEvent.click(within(card()).getByRole('button', { name: '重新生成' }));

    await waitFor(() =>
      expect(service.regenerateGeneratedDocument).toHaveBeenCalledWith('doc-7', {
        request_key: expect.any(String),
      }),
    );
    await waitFor(() =>
      expect(card()).toHaveAttribute('data-status', 'pending'),
    );
  });

  it('is only shown, on a page shared with others', () => {
    renderMessage({ attachment: exported }, true);

    expect(card()).toHaveAttribute('data-status', 'ready');
    expect(
      within(card()).getByRole('button', { name: '下载' }),
    ).toBeInTheDocument();
    expect(
      within(card()).queryByRole('button', { name: '转存' }),
    ).not.toBeInTheDocument();
    // Nothing is read that the page was not given.
    expect(service.fetchGeneratedDocument).not.toHaveBeenCalled();
  });

  it('renders a restored attachment and identical download records only once per ID', () => {
    renderMessage(
      {
        attachment: exported,
        downloads: [exported, exported, { ...exported, doc_id: 'doc-8' }],
      },
      true,
    );
    expect(screen.getAllByTestId('generated-document-card')).toHaveLength(2);
    expect(service.fetchGeneratedDocument).not.toHaveBeenCalled();
  });

  it('is not shown for a message that exported nothing', () => {
    renderMessage({});

    expect(
      screen.queryByTestId('generated-document-card'),
    ).not.toBeInTheDocument();
  });
});

describe('shared message download credentials', () => {
  const auth = jest.requireMock<typeof import('@/utils/authorization-util')>(
    '@/utils/authorization-util',
  );
  const request = jest.requireActual<typeof import('@/utils/next-request')>(
    '@/utils/next-request',
  ).default;
  const real = jest.requireActual<typeof import('@/services/generated-document-service')>(
    '@/services/generated-document-service',
  );
  const files = jest.requireMock<typeof import('@/utils/file-util')>(
    '@/utils/file-util',
  );
  const originalAdapter = request.defaults.adapter;

  afterEach(() => {
    request.defaults.adapter = originalAdapter;
    auth.default.removeAll();
    document.cookie = 'hanhai_mingwei_auth=; Max-Age=0; path=/';
  });

  it.each([
    ['docx', 'PK\x03\x04syntheticPK\x05\x06'],
    ['pdf', '%PDF-1.7\nsynthetic\n%%EOF'],
  ])('sends the signed-in user header on a read-only %s card', async (format, content) => {
    const download = files.downloadFileFromBlob;
    const filename = 'report.' + format;
    auth.default.setAuthorization('synthetic-member');
    const adapter = jest.fn(async (config) => ({
      status: 200,
      statusText: 'OK',
      config,
      headers: {},
      data: new Blob([content], { type: 'application/octet-stream' }),
    }));
    request.defaults.adapter = adapter;
    service.downloadGeneratedDocument.mockImplementationOnce(real.downloadGeneratedDocument);

    renderMessage({ attachment: { ...exported, format, filename, file_name: filename } }, true);
    fireEvent.click(within(card()).getByRole('button', { name: '下载' }));

    await waitFor(() => expect(download).toHaveBeenCalledTimes(1));
    expect(adapter).toHaveBeenCalledTimes(1);
    const [config] = adapter.mock.calls[0];
    expect(config.url).toBe(exported.download_url);
    expect(config.responseType).toBe('blob');
    expect(config.headers.get('Authorization')).toBe('synthetic-member');
    expect(download).toHaveBeenCalledWith(expect.any(Blob), filename);
  });

  it('does not offer a JSON access refusal as a downloaded PDF', async () => {
    const error = jest.requireMock('@/components/ui/message').default.error;
    auth.default.setAuthorization('synthetic-member');
    request.defaults.adapter = async (config) => ({
      status: 200,
      statusText: 'OK',
      config,
      headers: {},
      data: new Blob([JSON.stringify({ code: 404, message: 'Not found' })], {
        type: 'application/json',
      }),
    });
    service.downloadGeneratedDocument.mockImplementationOnce(real.downloadGeneratedDocument);
    renderMessage({ attachment: exported }, true);
    fireEvent.click(within(card()).getByRole('button', { name: '下载' }));
    await waitFor(() => expect(error).toHaveBeenCalled());
    expect(files.downloadFileFromBlob).not.toHaveBeenCalled();
  });

  it('does not treat cookie-only chat access as file authorization', async () => {
    document.cookie = 'hanhai_mingwei_auth=synthetic-only; path=/';
    const download = files.downloadFileFromBlob;
    const login = auth.redirectToLogin;
    const adapter = jest.fn(async (config) => {
      throw { config, response: { status: 401, config, data: new Blob([]) } };
    });
    request.defaults.adapter = adapter;
    service.downloadGeneratedDocument.mockImplementationOnce(real.downloadGeneratedDocument);
    renderMessage({ attachment: exported }, true);
    fireEvent.click(within(card()).getByRole('button', { name: '下载' }));

    await waitFor(() => expect(login).toHaveBeenCalledTimes(1));
    expect(adapter.mock.calls[0][0].headers.get('Authorization')).toBeFalsy();
    expect(download).not.toHaveBeenCalled();
  });
});
