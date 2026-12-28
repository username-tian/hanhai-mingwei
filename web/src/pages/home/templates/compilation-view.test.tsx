import '@/locales/config';
import { fireEvent, render, screen } from '@testing-library/react';
import { CompilationView } from './compilation-view';

const mockNavigateToCompilationEditor = jest.fn();
const GeneralTemplate = {
  id: 'general',
  kind: 'general',
  display_name: 'General compilation',
  description: 'Compile documents',
  config: { global_rules: 'Preserve meaning' },
};
let mockBuiltinTemplates = [GeneralTemplate];

jest.mock('@/hooks/use-compilation-template-request', () => ({
  useFetchBuiltinCompilationTemplates: () => ({
    data: mockBuiltinTemplates,
    loading: false,
  }),
}));

jest.mock('@/hooks/logic-hooks/navigate-hooks', () => ({
  useNavigatePage: () => ({
    navigateToCompilationEditor: mockNavigateToCompilationEditor,
  }),
}));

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

jest.mock('@/components/create-compilation-template-group-dialog', () => ({
  CreateCompilationTemplateGroupDialog: ({
    lockedTemplate,
    onCreated,
  }: {
    lockedTemplate: { kind: string };
    onCreated: (group: { id: string }) => void;
  }) => (
    <div data-testid="compilation-create-dialog">
      <span>{lockedTemplate.kind}</span>
      <button onClick={() => onCreated({ id: 'created-group' })}>Saved</button>
    </div>
  ),
}));

describe('CompilationView', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    mockBuiltinTemplates = [GeneralTemplate];
  });

  it('renders every builtin available in the editor template selector', () => {
    mockBuiltinTemplates = [
      ['knowledge_graph', 'Knowledge graph'],
      ['mind_map', 'Mind map - Radial concept hierarchy'],
      ['page_index', 'PageIndex — Hierarchical table of contents'],
      ['timeline', 'List (Timeline) — Chronological events / Graph'],
      ['tree', 'Tree — RAPTOR-based document tree'],
      ['wiki', 'Wiki — Graph-based wiki'],
    ].map(([kind, displayName]) => ({
      ...GeneralTemplate,
      id: kind,
      kind,
      display_name: displayName,
      description: '',
    }));
    render(<CompilationView />);

    expect(screen.getAllByRole('button', { name: /^Use / })).toHaveLength(6);
    expect(
      screen.getByRole('button', { name: 'Use 知识图谱' }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('button', { name: 'Use 思维导图 - 放射状概念层级' }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('button', { name: 'Use PageIndex — 层级目录' }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('button', { name: 'Use 树 — 基于 RAPTOR 的文档树' }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('button', { name: 'Use 维基 — 基于图结构的百科' }),
    ).toBeInTheDocument();
    // A kind without a zh entry keeps the API display name.
    expect(
      screen.getByRole('button', {
        name: 'Use List (Timeline) — Chronological events / Graph',
      }),
    ).toBeInTheDocument();
  });

  it('shows the zh description and keeps an empty API description empty', () => {
    mockBuiltinTemplates = [
      {
        ...GeneralTemplate,
        id: 'tree',
        kind: 'tree',
        display_name: 'Tree — RAPTOR-based document tree',
        description:
          "Recursive Abstractive Processing for Tree-Organized Retrieval over a single document's chunks.",
      },
      {
        ...GeneralTemplate,
        id: 'knowledge_graph',
        kind: 'knowledge_graph',
        display_name: 'Knowledge graph',
        description: '',
      },
    ];
    render(<CompilationView />);

    expect(
      screen.getByText(
        '对单个文档的切片执行递归抽象处理（RAPTOR），生成一棵层级摘要树（根摘要 → 聚类摘要 → 叶子聚类的 source_chunk_ids）。',
      ),
    ).toBeInTheDocument();
    expect(screen.queryByText(/Recursive Abstractive/)).toBeNull();
    expect(screen.getByText('', { selector: 'p' })).toBeEmptyDOMElement();
  });

  it('locks the selected builtin and navigates to the created group editor', () => {
    render(<CompilationView />);

    fireEvent.click(
      screen.getByRole('button', { name: 'Use General compilation' }),
    );
    expect(screen.getByTestId('compilation-create-dialog')).toHaveTextContent(
      'general',
    );

    fireEvent.click(screen.getByRole('button', { name: 'Saved' }));
    expect(mockNavigateToCompilationEditor).toHaveBeenCalledWith(
      'created-group',
    );
    expect(screen.queryByTestId('compilation-create-dialog')).toBeNull();
  });
});
