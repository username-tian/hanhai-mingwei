import '@/locales/config';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { PipelineView } from './pipeline-view';

const mockCopy = jest.fn();
const GeneralPipeline = {
  id: 'general',
  title: 'General',
  description: 'General pipeline',
};
let mockBuiltinPipelines = [GeneralPipeline];

jest.mock('@/hooks/use-agent-request', () => ({
  useFetchBuiltinPipelines: () => ({
    data: { canvas: mockBuiltinPipelines },
    loading: false,
  }),
}));

jest.mock(
  '@/components/agent-creation/hooks/use-copy-builtin-pipeline',
  () => ({
    useCopyBuiltinPipeline: () => ({ copy: mockCopy, copying: false }),
  }),
);

jest.mock('@/components/template-card', () => ({
  TemplateCard: ({
    name,
    description,
    onUse,
  }: {
    name: string;
    description: string;
    onUse: () => void;
  }) => (
    <div>
      <button onClick={onUse}>Use {name}</button>
      <p>{description}</p>
    </div>
  ),
}));

jest.mock('@/components/agent-creation/create-agent-dialog', () => ({
  CreateAgentDialog: ({
    onOk,
    selectedType,
  }: {
    onOk: (payload: { name: string }) => Promise<void>;
    selectedType: string;
  }) => (
    <div data-testid="pipeline-create-dialog">
      <span>{selectedType}</span>
      <button onClick={() => onOk({ name: 'Named pipeline' })}>Confirm</button>
    </div>
  ),
}));

describe('PipelineView', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    mockBuiltinPipelines = [GeneralPipeline];
  });

  it('renders the builtin pipeline catalog with localized titles', () => {
    mockBuiltinPipelines = [
      'General',
      'Q&A',
      'Manual',
      'Table',
      'Paper',
      'Book',
    ].map((title, index) => ({
      ...GeneralPipeline,
      id: ['general', 'qa', 'manual', 'table', 'paper', 'book'][index],
      title,
    }));
    render(<PipelineView />);

    expect(screen.getAllByRole('button', { name: /^Use / })).toHaveLength(6);
    expect(
      screen.getByRole('button', { name: 'Use 通用' }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('button', { name: 'Use 问答' }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('button', { name: 'Use 论文' }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('button', { name: 'Use 书籍' }),
    ).toBeInTheDocument();
  });

  it('shows the zh description for a builtin pipeline', () => {
    render(<PipelineView />);

    expect(
      screen.getByText(
        '此通用模板按 token 数量对解析后的文件进行切片，适用于没有固定版式的非结构化文档。',
      ),
    ).toBeInTheDocument();
    expect(screen.queryByText('General pipeline')).toBeNull();
  });

  it('falls back to the API text for a template without a zh translation', () => {
    mockBuiltinPipelines = [
      {
        ...GeneralPipeline,
        id: 'custom',
        title: 'Custom',
        description: 'Custom pipeline',
      },
    ];
    render(<PipelineView />);

    expect(screen.getByRole('button', { name: 'Use Custom' })).toBeVisible();
    expect(screen.getByText('Custom pipeline')).toBeInTheDocument();
  });

  it('creates the selected builtin with the exact entered name and closes on success', async () => {
    mockCopy.mockResolvedValue({ code: 0 });
    render(<PipelineView />);

    fireEvent.click(screen.getByRole('button', { name: 'Use 通用' }));
    expect(screen.getByTestId('pipeline-create-dialog')).toHaveTextContent(
      'flow',
    );
    fireEvent.click(screen.getByRole('button', { name: 'Confirm' }));

    await waitFor(() => {
      // The canonical API title is sent, not the localized label.
      expect(mockCopy).toHaveBeenCalledWith({
        id: 'general',
        title: 'General',
        name: 'Named pipeline',
      });
      expect(screen.queryByTestId('pipeline-create-dialog')).toBeNull();
    });
  });

  it('keeps the dialog open when creation fails', async () => {
    mockCopy.mockResolvedValue(null);
    render(<PipelineView />);

    fireEvent.click(screen.getByRole('button', { name: 'Use 通用' }));
    fireEvent.click(screen.getByRole('button', { name: 'Confirm' }));

    await waitFor(() => expect(mockCopy).toHaveBeenCalled());
    expect(screen.getByTestId('pipeline-create-dialog')).toBeInTheDocument();
  });
});
