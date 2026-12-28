import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import {
  GeneratedDocumentFormat,
  GeneratedDocumentStatus,
} from '@/interfaces/database/generated-document';
import { PublicationStatus } from '@/interfaces/database/sharing';
import {
  SaveDocumentTarget,
  SaveGeneratedDocumentDialog,
  buildSaveGeneratedDocumentRequest,
} from '../save-generated-document-dialog';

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

jest.mock('@/hooks/use-folder-tree', () => ({
  useFolderTree: () => ({
    treeData: [
      { id: 'root', parentId: '', title: '/' },
      { id: 'folder-1', parentId: 'root', title: '季度报告' },
    ],
    loadData: jest.fn(),
  }),
}));

jest.mock('@/hooks/use-knowledge-request', () => ({
  useFetchKnowledgeList: jest.fn(),
}));

// The edition of this tree lets everyone edit; the test stands in for one
// that tells permissions apart.
jest.mock('@/ee/utils/permission-util', () => ({
  hasEditPermission: (permission: number) => permission !== 0,
}));

// The pickers are told apart by what they hand on, not by how they look.
jest.mock('@/components/ui/async-tree-select', () => ({
  AsyncTreeSelect: ({
    value,
    onChange,
  }: {
    value?: string;
    onChange?: (value: string) => void;
  }) => (
    <div>
      {['', 'folder-1'].map((id) => (
        <button
          key={id || 'root'}
          type="button"
          aria-pressed={value === id}
          onClick={() => onChange?.(id)}
        >
          {id || '/'}
        </button>
      ))}
    </div>
  ),
}));

jest.mock('@/components/ui/multi-select', () => ({
  MultiSelect: ({
    options,
    value,
    onValueChange,
  }: {
    options: { label: string; value: string }[];
    value: string[];
    onValueChange: (value: string[]) => void;
  }) => (
    <div>
      {options.map((option) => (
        <label key={option.value}>
          <input
            type="checkbox"
            checked={value.includes(option.value)}
            onChange={(event) =>
              onValueChange(
                event.target.checked
                  ? [...value, option.value]
                  : value.filter((picked) => picked !== option.value),
              )
            }
          />
          {option.label}
        </label>
      ))}
    </div>
  ),
}));

const service = jest.requireMock('@/services/generated-document-service');
const message = jest.requireMock('@/components/ui/message').default;
const knowledge = jest.requireMock('@/hooks/use-knowledge-request');

const readyDocument = {
  id: 'doc-1',
  status: GeneratedDocumentStatus.Ready,
  format: GeneratedDocumentFormat.Pptx,
  filename: '季度总结.pptx',
  size: 2048,
  request: '做一份季度总结 PPT',
  created_at: '2026-12-13T08:00:00Z',
  expires_at: '2026-12-20T08:00:00Z',
  expired: false,
  saved: false,
};

const saved = {
  ...readyDocument,
  saved: true,
  saved_to: 'file:9',
};

const mine = { id: 'kb-1', name: '产品手册', operator_permission: 8 };
const notMine = { id: 'kb-2', name: '只读知识库', operator_permission: 1 };
const published = {
  id: 'kb-3',
  name: '已发布知识库',
  operator_permission: 8,
  publication_status: PublicationStatus.PublishedTeam,
};

function renderDialog() {
  const onOpenChange = jest.fn();
  const client = new QueryClient({
    defaultOptions: { mutations: { retry: false } },
  });
  const view = render(
    <QueryClientProvider client={client}>
      <SaveGeneratedDocumentDialog
        document={readyDocument}
        open
        onOpenChange={onOpenChange}
      />
    </QueryClientProvider>,
  );
  return { ...view, onOpenChange };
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
  knowledge.useFetchKnowledgeList.mockReturnValue({
    list: [mine, notMine, published],
    loading: false,
    handleScroll: jest.fn(),
    hasNextPage: false,
  });
  service.saveGeneratedDocument.mockResolvedValue({
    data: { code: 0, data: { document: saved, dataset_ids: [] } },
  });
});

describe('buildSaveGeneratedDocumentRequest', () => {
  it('names no folder for the root of the files', () => {
    expect(
      buildSaveGeneratedDocumentRequest({
        documentId: 'doc-1',
        target: SaveDocumentTarget.Files,
        folderId: '',
        datasetIds: [],
      }),
    ).toEqual({ documentId: 'doc-1' });
  });

  it('names the folder chosen for a folder of the files', () => {
    expect(
      buildSaveGeneratedDocumentRequest({
        documentId: 'doc-1',
        target: SaveDocumentTarget.Files,
        folderId: 'folder-1',
        datasetIds: [],
      }),
    ).toEqual({ documentId: 'doc-1', folder_id: 'folder-1' });
  });

  it('names the datasets chosen and no folder', () => {
    expect(
      buildSaveGeneratedDocumentRequest({
        documentId: 'doc-1',
        target: SaveDocumentTarget.Dataset,
        folderId: 'folder-1',
        datasetIds: ['kb-1', 'kb-2'],
      }),
    ).toEqual({ documentId: 'doc-1', dataset_ids: ['kb-1', 'kb-2'] });
  });
});

describe('SaveGeneratedDocumentDialog', () => {
  it('saves to the root of the personal files when no folder is chosen', async () => {
    const { onOpenChange } = renderDialog();

    fireEvent.click(screen.getByRole('button', { name: '转存' }));

    await waitFor(() =>
      expect(service.saveGeneratedDocument).toHaveBeenCalled(),
    );
    expect(service.saveGeneratedDocument).toHaveBeenCalledWith('doc-1', {});
    await waitFor(() => expect(onOpenChange).toHaveBeenCalledWith(false));
    expect(message.success).toHaveBeenCalledWith('已转存');
  });

  it('saves into the folder that was chosen', async () => {
    const { onOpenChange } = renderDialog();

    // The root is what is chosen at first; another folder is chosen here.
    fireEvent.click(screen.getByRole('button', { name: 'folder-1' }));
    fireEvent.click(screen.getByRole('button', { name: '转存' }));

    await waitFor(() =>
      expect(service.saveGeneratedDocument).toHaveBeenCalled(),
    );
    expect(service.saveGeneratedDocument).toHaveBeenCalledWith('doc-1', {
      folder_id: 'folder-1',
    });
    await waitFor(() => expect(onOpenChange).toHaveBeenCalledWith(false));
  });

  it('offers only the datasets the user may edit, and saves to the ones chosen', async () => {
    const { onOpenChange } = renderDialog();

    fireEvent.click(screen.getByRole('radio', { name: '知识库' }));

    expect(screen.getByLabelText('产品手册')).not.toBeChecked();
    expect(screen.queryByLabelText('只读知识库')).not.toBeInTheDocument();
    expect(screen.queryByLabelText('已发布知识库')).not.toBeInTheDocument();

    fireEvent.click(screen.getByLabelText('产品手册'));
    fireEvent.click(screen.getByRole('button', { name: '转存' }));

    await waitFor(() =>
      expect(service.saveGeneratedDocument).toHaveBeenCalled(),
    );
    expect(service.saveGeneratedDocument).toHaveBeenCalledWith('doc-1', {
      dataset_ids: ['kb-1'],
    });
    await waitFor(() => expect(onOpenChange).toHaveBeenCalledWith(false));
  });

  it('cannot send a save to datasets with none chosen', () => {
    renderDialog();

    fireEvent.click(screen.getByRole('radio', { name: '知识库' }));

    expect(screen.getByRole('button', { name: '转存' })).toBeDisabled();
    fireEvent.click(screen.getByLabelText('产品手册'));
    expect(screen.getByRole('button', { name: '转存' })).toBeEnabled();
  });

  it('does not offer a dataset when there is none the user may edit, and says why', async () => {
    knowledge.useFetchKnowledgeList.mockReturnValue({
      list: [notMine, published],
      loading: false,
      handleScroll: jest.fn(),
      hasNextPage: false,
    });
    const { onOpenChange } = renderDialog();

    const dataset = screen.getByRole('radio', { name: '知识库' });
    expect(dataset).toBeDisabled();
    expect(
      screen.getByText('没有你有编辑权限的知识库，暂不能转存到知识库。'),
    ).toBeInTheDocument();

    // The files are still there to save to.
    fireEvent.click(screen.getByRole('button', { name: '转存' }));
    await waitFor(() =>
      expect(service.saveGeneratedDocument).toHaveBeenCalled(),
    );
    expect(service.saveGeneratedDocument).toHaveBeenCalledWith('doc-1', {});
    await waitFor(() => expect(onOpenChange).toHaveBeenCalledWith(false));
  });

  it('keeps the dialog open and says what went wrong', async () => {
    service.saveGeneratedDocument.mockRejectedValue({
      response: {
        status: 409,
        data: {
          code: 409,
          message: 'this generated document was already saved',
        },
      },
    });
    const { onOpenChange } = renderDialog();

    fireEvent.click(screen.getByRole('button', { name: '转存' }));

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('这份文档已经转存过了。');
    expect(onOpenChange).not.toHaveBeenCalled();
    expect(message.success).not.toHaveBeenCalled();
  });

  it('quotes what the model gateway said', async () => {
    service.saveGeneratedDocument.mockRejectedValue({
      response: {
        status: 403,
        data: { code: 403, message: 'you are not allowed to use this model' },
      },
    });
    renderDialog();

    fireEvent.click(screen.getByRole('button', { name: '转存' }));

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'you are not allowed to use this model',
    );
  });

  // A saving on its way is not sent again: the server keeps one saving of a
  // document at a time, and answers the others before they put anything
  // anywhere.
  it('sends a saving once however many times the button is pressed while it goes on', async () => {
    service.saveGeneratedDocument.mockReturnValue(new Promise(() => {}));
    renderDialog();

    const confirm = screen.getByRole('button', { name: '转存' });
    fireEvent.click(confirm);

    await waitFor(() =>
      expect(service.saveGeneratedDocument).toHaveBeenCalledTimes(1),
    );
    // On its way, the saving is not sent again.
    expect(confirm).toBeDisabled();
    fireEvent.click(confirm);
    expect(service.saveGeneratedDocument).toHaveBeenCalledTimes(1);
  });
});
