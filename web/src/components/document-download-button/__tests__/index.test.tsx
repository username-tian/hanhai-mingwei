import { fireEvent, screen, waitFor } from '@testing-library/react';
import {
  GeneratedDocumentFormat,
  GeneratedDocumentStatus,
} from '@/interfaces/database/generated-document';
import { answer, readyDocument } from '../test-support/documents';
import { renderButton } from '../test-support/render';
import { toAttachmentDownloadInfo } from '../generated-document-utils';

jest.mock(
  'react-i18next',
  () => require('../test-support/translate').zhTranslation,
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

// An attachment of another kind is read by the route of the agent's files.
jest.mock('@/services/file-manager-service', () => ({
  downloadAgentFile: jest.fn(),
}));

jest.mock('@/utils/file-util', () => ({
  downloadFileFromBlob: jest.fn(),
}));

const service = jest.requireMock('@/services/generated-document-service');
const files = jest.requireMock('@/services/file-manager-service');
const fileUtil = jest.requireMock('@/utils/file-util');
const message = jest.requireMock('@/components/ui/message').default;
const knowledge = jest.requireMock('@/hooks/use-knowledge-request');

const attachment = {
  doc_id: 'doc-1',
  filename: '会议纪要.docx',
  mime_type:
    'application/vnd.openxmlformats-officedocument.wordprocessingml.document',
  size: 2048,
};

// Only the ZIP boundaries and declared byte length are used by the UI.
// Real OOXML structure is checked in the document service tests.
function officeEnvelope() {
  const bytes = new Uint8Array(2048);
  bytes.set([80, 75, 3, 4]);
  bytes.set([80, 75, 5, 6], bytes.length - 22);
  return bytes;
}

const download = () => screen.getByRole('button', { name: '下载' });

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
  files.downloadAgentFile.mockResolvedValue({
    data: new Blob([officeEnvelope()], { type: 'text/plain' }),
  });
});

describe('DocumentDownloadButton', () => {
  it.each([
    ['report.html', 'text/html', '<html>Report</html>'],
    ['result.json', 'application/json', '{"code":123}'],
  ])(
    'keeps genuine %s attachments downloadable',
    async (filename, type, body) => {
      files.downloadAgentFile.mockResolvedValueOnce({
        data: new Blob([body], { type }),
      });
      renderButton({
        downloadInfo: { ...attachment, filename, mime_type: type },
      });
      fireEvent.click(download());
      await waitFor(() =>
        expect(fileUtil.downloadFileFromBlob).toHaveBeenCalledWith(
          expect.any(Blob),
          filename,
        ),
      );
      expect(message.error).not.toHaveBeenCalled();
    },
  );

  it.each([
    ['agent', 'text/html', '<html>Unavailable</html>'],
    ['agent', 'application/octet-stream', '<html>Unavailable</html>'],
    ['agent', 'application/octet-stream', 'PK\x03\x04incomplete'],
    ['generated', 'application/octet-stream', 'PK\x03\x04shortPK\x05\x06'],
    ['agent', 'application/json', '{"code":404,"message":"not found"}'],
    ['generated', 'text/html', '<html>Unavailable</html>'],
    ['generated', 'application/octet-stream', ''],
  ])(
    'rejects a non-file download for %s (%s) and allows a retry',
    async (route, type, body) => {
      const generated = route === 'generated';
      const request = generated
        ? service.downloadGeneratedDocument
        : files.downloadAgentFile;
      service.fetchGeneratedDocument.mockResolvedValue(answer(readyDocument));
      request
        .mockResolvedValueOnce({ data: new Blob([body], { type }) })
        .mockResolvedValueOnce({
          data: new Blob([officeEnvelope()], { type: 'application/octet-stream' }),
        });
      renderButton({
        downloadInfo: generated
          ? { ...attachment, status: GeneratedDocumentStatus.Ready }
          : attachment,
      });
      fireEvent.click(download());
      await waitFor(() => expect(message.error).toHaveBeenCalledTimes(1));
      expect(fileUtil.downloadFileFromBlob).not.toHaveBeenCalled();
      await waitFor(() => expect(download()).toBeEnabled());
      fireEvent.click(download());
      await waitFor(() =>
        expect(fileUtil.downloadFileFromBlob).toHaveBeenCalledTimes(1),
      );
      expect(request).toHaveBeenCalledTimes(2);
    },
  );

  it('reports a rejected agent download to the user', async () => {
    files.downloadAgentFile.mockRejectedValueOnce(new Error('connection lost'));
    renderButton({ downloadInfo: attachment });
    fireEvent.click(download());
    await waitFor(() =>
      expect(message.error).toHaveBeenCalledWith('网络异常，请稍后重试。'),
    );
    expect(fileUtil.downloadFileFromBlob).not.toHaveBeenCalled();
  });

  it('shows a document the document pipeline made as its card', async () => {
    service.fetchGeneratedDocument.mockResolvedValue(answer(readyDocument));
    renderButton({
      downloadInfo: { ...attachment, status: GeneratedDocumentStatus.Ready },
    });

    expect(screen.getByTestId('generated-document-card')).toBeInTheDocument();
    expect(screen.getAllByRole('button', { name: '下载' })).toHaveLength(1);
    // The message told of the document; the document is read all the same.
    await waitFor(() =>
      expect(service.fetchGeneratedDocument).toHaveBeenCalledWith('doc-1'),
    );
    await waitFor(() =>
      expect(screen.getByAltText('第 1 页')).toBeInTheDocument(),
    );
  });

  it('shows what a message told of a document still being made, without waiting', () => {
    renderButton({
      downloadInfo: { ...attachment, status: GeneratedDocumentStatus.Pending },
    });

    expect(screen.getByTestId('generated-document-card')).toHaveAttribute(
      'data-status',
      'pending',
    );
    expect(screen.getByTestId('generated-document-title')).toHaveTextContent(
      '会议纪要.docx',
    );
    // A waiting document is said to be queued.
    expect(screen.getByTestId('generated-document-progress')).toHaveTextContent(
      '排队中，尚未开始',
    );
  });

  it('shows an attachment of another kind as a file, and downloads it', async () => {
    renderButton({ downloadInfo: attachment });

    expect(screen.getByText('会议纪要.docx')).toBeInTheDocument();
    expect(screen.getByText('Word')).toBeInTheDocument();
    expect(
      screen.queryByTestId('generated-document-card'),
    ).not.toBeInTheDocument();

    fireEvent.click(download());

    await waitFor(() =>
      expect(files.downloadAgentFile).toHaveBeenCalledWith({
        docId: 'doc-1',
        ext: 'docx',
      }),
    );
    await waitFor(() =>
      expect(fileUtil.downloadFileFromBlob).toHaveBeenCalledWith(
        expect.any(Blob),
        '会议纪要.docx',
      ),
    );
    expect(service.downloadGeneratedDocument).not.toHaveBeenCalled();
  });

  it('downloads the file of a generated document from the document', async () => {
    service.fetchGeneratedDocument.mockResolvedValue(answer(readyDocument));
    service.downloadGeneratedDocument.mockResolvedValue({
      data: new Blob([officeEnvelope()], {
        type: 'application/vnd.openxmlformats-officedocument.presentationml.presentation',
      }),
    });
    renderButton({
      downloadInfo: { ...attachment, status: GeneratedDocumentStatus.Ready },
    });
    // What the message told is replaced by the document once it is read.
    await screen.findByAltText('第 1 页');

    fireEvent.click(download());

    await waitFor(() =>
      expect(service.downloadGeneratedDocument).toHaveBeenCalledWith('doc-1'),
    );
    await waitFor(() =>
      expect(fileUtil.downloadFileFromBlob).toHaveBeenCalledWith(
        expect.any(Blob),
        '季度总结.pptx',
      ),
    );
    expect(files.downloadAgentFile).not.toHaveBeenCalled();
    expect(message.error).not.toHaveBeenCalled();
  });

  it('says of a download the server refused, in words of its own', async () => {
    service.fetchGeneratedDocument.mockResolvedValue(answer(readyDocument));
    service.downloadGeneratedDocument.mockResolvedValue({
      data: new Blob(
        [
          JSON.stringify({
            code: 409,
            message: 'this generated document expired; generate it again',
          }),
        ],
        { type: 'application/json' },
      ),
    });
    renderButton({
      downloadInfo: { ...attachment, status: GeneratedDocumentStatus.Ready },
    });

    fireEvent.click(download());

    await waitFor(() => expect(message.error).toHaveBeenCalledTimes(1));
    expect(message.error).toHaveBeenCalledWith('文档已过期，请重新生成。');
    expect(fileUtil.downloadFileFromBlob).not.toHaveBeenCalled();
  });
});

describe("a message's export", () => {
  // What the Message node tells of the file it exported a message as. It says
  // no more of itself than this: the rest is read from the document.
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

  // What the document says of itself: a file made of the message's text.
  const exportedDocument = {
    id: 'doc-7',
    status: GeneratedDocumentStatus.Ready,
    kind: 'message_export',
    format: GeneratedDocumentFormat.Pdf,
    path: 'text',
    filename: '会议纪要.pdf',
    request: '',
    size: 2048,
    created_at: '2026-12-13T08:00:00Z',
    expires_at: '2026-12-20T08:00:00Z',
    expired: false,
    saved: false,
    pages: [{ index: 1, url: '/api/v1/generated-documents/doc-7/pages/1' }],
    download_url: '/api/v1/generated-documents/doc-7/download',
    preview_url: '/api/v1/generated-documents/doc-7/pages/1',
  };

  const button = (name: string) => screen.getByRole('button', { name });

  // A page is asked for at once where nothing can watch the viewport.
  beforeEach(() => {
    global.IntersectionObserver =
      undefined as unknown as typeof IntersectionObserver;
  });

  it('is shown as the card of the document it is, with its download and its saving', async () => {
    service.fetchGeneratedDocument.mockResolvedValue(answer(exportedDocument));
    renderButton({ downloadInfo: toAttachmentDownloadInfo(exported) });

    expect(screen.getByTestId('generated-document-card')).toHaveAttribute(
      'data-status',
      'ready',
    );
    expect(screen.getByTestId('generated-document-title')).toHaveTextContent(
      '会议纪要.pdf',
    );
    expect(button('下载')).toBeInTheDocument();
    expect(button('转存')).toBeInTheDocument();
    // It is the message's own text, not a model's writing: it is not revised.
    expect(
      screen.queryByRole('button', { name: '修改' }),
    ).not.toBeInTheDocument();
    await waitFor(() =>
      expect(service.fetchGeneratedDocument).toHaveBeenCalledWith('doc-7'),
    );
    // What the message told is replaced by the document once it is read.
    await screen.findByText(/^PDF · 共 1 页/);
    expect(screen.getByAltText('第 1 页')).toBeInTheDocument();
  });

  // A message is told of its file when it is written; the file is kept for
  // the retention only, so it is the document that says where it stands.
  it('is told of the state it is in now, and made again by the server once it expired', async () => {
    const expiredNow = {
      ...exportedDocument,
      status: GeneratedDocumentStatus.Expired,
      expired: true,
      pages: undefined,
      download_url: undefined,
      preview_url: undefined,
    };
    const again = {
      ...exportedDocument,
      id: 'doc-9',
      status: GeneratedDocumentStatus.Pending,
      parent_id: 'doc-7',
    };
    service.fetchGeneratedDocument.mockImplementation((id: string) =>
      Promise.resolve(answer(id === 'doc-9' ? again : expiredNow)),
    );
    service.regenerateGeneratedDocument.mockResolvedValue(answer(again));
    renderButton({ downloadInfo: toAttachmentDownloadInfo(exported) });

    await screen.findByText('文件已过期');
    expect(
      screen.queryByRole('button', { name: '下载' }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: '转存' }),
    ).not.toBeInTheDocument();

    fireEvent.click(button('重新生成'));

    await waitFor(() =>
      expect(service.regenerateGeneratedDocument).toHaveBeenCalledWith('doc-7', {
        request_key: expect.any(String),
      }),
    );
    await waitFor(() =>
      expect(screen.getByTestId('generated-document-card')).toHaveAttribute(
        'data-status',
        'pending',
      ),
    );
    expect(screen.getByTestId('generated-document-title')).toHaveTextContent(
      '会议纪要.pdf',
    );
  });

  it('is named by the format the message says it is, before the document is read', () => {
    // A deck of page pictures is named and typed like any other deck.
    renderButton({
      downloadInfo: toAttachmentDownloadInfo({
        ...exported,
        format: 'pptx-images',
        file_name: '方案.pptx',
        filename: '方案.pptx',
      }),
    });

    expect(screen.getByText(/^PPT（图片版）/)).toBeInTheDocument();
  });

  it('is only shown, on a page shared with others', () => {
    renderButton({
      downloadInfo: toAttachmentDownloadInfo(exported),
      readOnly: true,
    });

    expect(screen.getByTestId('generated-document-card')).toHaveAttribute(
      'data-status',
      'ready',
    );
    expect(button('下载')).toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: '转存' }),
    ).not.toBeInTheDocument();
    expect(service.fetchGeneratedDocument).not.toHaveBeenCalled();
  });
});
