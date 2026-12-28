import { TooltipProvider } from '@/components/ui/tooltip';
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
} from '@testing-library/react';
import { WikiDetailContentBasic } from './wiki-detail-content-basic';

const mockRefetch = jest.fn();
const mockUpdateArtifactPage = jest.fn();
let mockPage: Record<string, unknown> | null = {};

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('@/hooks/use-knowledge-request', () => ({
  useFetchArtifactPage: () => ({
    data: mockPage,
    loading: false,
    refetch: mockRefetch,
  }),
  useUpdateArtifactPage: () => ({
    updateArtifactPage: mockUpdateArtifactPage,
    loading: false,
  }),
}));

jest.mock('@/hooks/use-document-request', () => ({
  useFetchDocumentsByIds: () => ({ documents: [] }),
}));

jest.mock('@/components/markdown-editor', () => ({
  __esModule: true,
  default: (props: Record<string, any>) => (
    <textarea
      aria-label="wiki page"
      value={props.content}
      readOnly={props.readOnly}
      onChange={(event) => props.onChange(event.target.value)}
    />
  ),
}));

jest.mock('@/components/next-message-item/reference-document-list', () => ({
  ReferenceDocumentList: () => null,
}));

jest.mock('@/utils/file-util', () => ({ downloadMarkdownFile: jest.fn() }));

const selected = { slug: 'place', page_type: 'entity', title: 'Place' };

const readPage = (canEdit: boolean) => {
  mockPage = {
    slug: 'place',
    title: 'Place',
    page_type: 'entity',
    content_md_rendered: '原文',
    summary: '',
    entity_names: [],
    outlinks: [],
    related_kb_pages: [],
    source_chunk_ids: [],
    source_doc_ids: [],
    can_edit: canEdit,
  };
};

function pageView() {
  return (
    <TooltipProvider>
      <WikiDetailContentBasic
        selectedArtifact={selected}
        onSelectArtifact={jest.fn()}
      />
    </TooltipProvider>
  );
}

const renderPage = () => render(pageView());
const editor = () => screen.getByLabelText('wiki page');
const saveButton = () => screen.getByRole('button', { name: 'common.save' });

describe('WikiDetailContentBasic', () => {
  beforeEach(() => {
    mockUpdateArtifactPage.mockReset();
    readPage(true);
  });

  // A member who may only read the knowledge base could type into the page
  // and lost the edit when the save was refused.
  it('shows a page that may not be changed as read-only, with no save', () => {
    readPage(false);

    renderPage();

    expect(editor()).toHaveAttribute('readonly');
    expect(
      screen.queryByRole('button', { name: 'common.save' }),
    ).not.toBeInTheDocument();
  });

  it('does not offer unsavable edits when the page was not loaded', () => {
    mockPage = null;
    renderPage();
    expect(screen.queryByLabelText('wiki page')).not.toBeInTheDocument();
    expect(screen.getByRole('alert')).toHaveTextContent(
      'knowledgeCompilation.wikiPageFailed',
    );
    fireEvent.click(
      screen.getByRole('button', { name: 'knowledgeCompilation.retryQuery' }),
    );
    expect(mockRefetch).toHaveBeenCalledTimes(1);
    expect(mockUpdateArtifactPage).not.toHaveBeenCalled();
  });

  it('keeps later typing when the first save refreshes the page', async () => {
    let finish!: () => void;
    mockUpdateArtifactPage.mockReturnValueOnce(
      new Promise((resolve) => {
        finish = () => resolve({ code: 0 });
      }),
    );
    const view = renderPage();
    fireEvent.change(editor(), { target: { value: '第一稿' } });
    fireEvent.click(saveButton());
    fireEvent.change(editor(), { target: { value: '第二稿' } });

    mockPage = { ...mockPage, content_md_rendered: '第一稿' };
    view.rerender(pageView());
    await act(async () => finish());
    expect(editor()).toHaveValue('第二稿');
    expect(saveButton()).toBeEnabled();
    mockUpdateArtifactPage.mockResolvedValueOnce({ code: 0 });
    fireEvent.click(saveButton());
    mockPage = { ...mockPage, content_md_rendered: '第二稿' };
    view.rerender(pageView());
    await waitFor(() =>
      expect(screen.queryByRole('button', { name: 'common.save' })).toBeNull(),
    );
    view.unmount();
    renderPage();
    expect(editor()).toHaveValue('第二稿');
  });

  it('does not submit an empty body that the server would ignore', () => {
    renderPage();
    fireEvent.change(editor(), { target: { value: '' } });
    expect(saveButton()).toBeDisabled();
    expect(screen.getByRole('alert')).toHaveTextContent(
      'knowledgeCompilation.wikiBodyRequired',
    );
    fireEvent.click(saveButton());
    expect(mockUpdateArtifactPage).not.toHaveBeenCalled();
  });

  it('discards private edits when the page becomes read-only', () => {
    const view = renderPage();
    fireEvent.change(editor(), { target: { value: '草稿' } });
    readPage(false);
    view.rerender(pageView());
    expect(editor()).toHaveAttribute('readonly');
    expect(editor()).toHaveValue('原文');
    expect(screen.queryByRole('button', { name: 'common.save' })).toBeNull();
  });

  it('keeps edits available after a rejected save and lets the user cancel', async () => {
    mockUpdateArtifactPage.mockResolvedValueOnce({ code: 100 });
    renderPage();
    fireEvent.change(editor(), { target: { value: '未提交' } });
    await act(async () => {
      fireEvent.click(saveButton());
    });
    expect(editor()).toHaveValue('未提交');
    expect(saveButton()).toBeEnabled();
    fireEvent.click(screen.getByRole('button', { name: 'common.cancel' }));
    expect(editor()).toHaveValue('原文');
  });

  it('lets a page that may be changed be edited and saved', async () => {
    mockUpdateArtifactPage.mockResolvedValue({ code: 0 });
    renderPage();

    const pageEditor = editor();
    expect(pageEditor).not.toHaveAttribute('readonly');
    fireEvent.change(pageEditor, { target: { value: '改过的正文' } });

    fireEvent.click(saveButton());

    await waitFor(() =>
      expect(mockUpdateArtifactPage).toHaveBeenCalledWith({
        pageType: 'entity',
        slug: 'place',
        body: { content_md: '改过的正文', comments: '' },
      }),
    );
  });
});
