import {
  shouldShowBuiltinForCategory,
  filterBuiltinByKeyword,
  toBuiltinListItem,
  localizeBuiltinPipeline,
  resolveAgentsEmptyState,
} from './builtin-pipeline-list';
import { AgentCategory } from '@/constants/agent';
import { AgentListItemType } from '@/interfaces/database/agent';

jest.mock('@/hooks/use-agent-request', () => ({
  useFetchBuiltinPipelines: jest.fn(),
}));

const sample = [
  {
    id: 'general',
    title: 'General',
    description: 'Default parsing method',
    filename: 'ingestion_pipeline_general.json',
  },
  {
    id: 'book',
    title: 'Book',
    description: 'Long document parsing',
    filename: 'ingestion_pipeline_book.json',
  },
  {
    id: 'naive',
    title: 'Naive',
    description: undefined,
    filename: 'ingestion_pipeline_naive.json',
  },
];

describe('shouldShowBuiltinForCategory', () => {
  it('shows builtin in the Pipeline (dataflow) tab', () => {
    expect(shouldShowBuiltinForCategory(AgentCategory.DataflowCanvas)).toBe(
      true,
    );
  });

  it('hides builtin in the Workflow tab', () => {
    expect(shouldShowBuiltinForCategory(AgentCategory.AgentCanvas)).toBe(false);
  });

  it('hides builtin in the Compilation tab', () => {
    expect(
      shouldShowBuiltinForCategory(AgentListItemType.CompilationTemplateGroup),
    ).toBe(false);
  });
});

describe('filterBuiltinByKeyword', () => {
  it('returns all items when the keyword is empty/undefined', () => {
    expect(filterBuiltinByKeyword(sample, undefined)).toHaveLength(3);
    expect(filterBuiltinByKeyword(sample, '')).toHaveLength(3);
    expect(filterBuiltinByKeyword(sample, '   ')).toHaveLength(3);
  });

  it('matches case-insensitively against the title', () => {
    const result = filterBuiltinByKeyword(sample, 'BOOK');
    expect(result).toHaveLength(1);
    expect(result[0].id).toBe('book');
  });

  it('matches against the description', () => {
    const result = filterBuiltinByKeyword(sample, 'long document');
    expect(result).toHaveLength(1);
    expect(result[0].id).toBe('book');
  });

  it('matches a partial substring', () => {
    const result = filterBuiltinByKeyword(sample, 'parsing');
    // "General" -> "Default parsing method", "Book" -> "Long document parsing"
    expect(result.map((r) => r.id).sort()).toEqual(['book', 'general']);
  });

  it('returns an empty list when nothing matches', () => {
    expect(filterBuiltinByKeyword(sample, 'zzz-no-match')).toEqual([]);
  });

  it('does not throw on items with undefined description', () => {
    expect(() => filterBuiltinByKeyword(sample, 'naive')).not.toThrow();
    const result = filterBuiltinByKeyword(sample, 'naive');
    expect(result[0].id).toBe('naive');
  });
});

describe('toBuiltinListItem', () => {
  it('tags the item as a read-only builtin dataflow canvas', () => {
    const item = toBuiltinListItem(sample[0]);
    expect(item.type).toBe(AgentListItemType.BuiltinPipeline);
    expect(item.builtin).toBe(true);
    expect(item.canvas_category).toBe(AgentCategory.DataflowCanvas);
  });

  it('preserves the source fields', () => {
    const item = toBuiltinListItem(sample[0]);
    expect(item.id).toBe('general');
    expect(item.title).toBe('General');
    expect(item.description).toBe('Default parsing method');
    expect(item.filename).toBe('ingestion_pipeline_general.json');
  });

  it('keeps an undefined description as undefined', () => {
    const item = toBuiltinListItem(sample[2]);
    expect(item.description).toBeUndefined();
  });
});

describe('localizeBuiltinPipeline', () => {
  const zh: Record<string, string> = {
    'flow.builtinPipeline.general.title': '通用',
    'flow.builtinPipeline.general.description':
      '此通用模板按 token 数量对解析后的文件进行切片。',
  };
  // Stands in for i18next: a known key resolves, an unknown key falls back to
  // the API-provided defaultValue. Declared structurally on purpose: this file
  // goes through babel for jest.mock hoisting, which rejects any imported
  // binding used in a type annotation.
  const t = (key: string, options: { defaultValue?: string } = {}) =>
    zh[key] ?? options.defaultValue ?? key;

  it('overrides the English API title and description with the locale text', () => {
    const item = localizeBuiltinPipeline(toBuiltinListItem(sample[0]), t);
    expect(item.title).toBe('通用');
    expect(item.description).toBe(
      '此通用模板按 token 数量对解析后的文件进行切片。',
    );
    expect(item.type).toBe(AgentListItemType.BuiltinPipeline);
  });

  it('keeps the API text when the locale has no entry for the id', () => {
    const item = localizeBuiltinPipeline(toBuiltinListItem(sample[1]), t);
    expect(item.title).toBe('Book');
    expect(item.description).toBe('Long document parsing');
  });

  it('keeps an undefined description undefined', () => {
    const item = localizeBuiltinPipeline(toBuiltinListItem(sample[2]), t);
    expect(item.title).toBe('Naive');
    expect(item.description).toBeUndefined();
  });

  it('lets the keyword filter match the localized title', () => {
    const items = [
      toBuiltinListItem(sample[0]),
      toBuiltinListItem(sample[1]),
    ].map((item) => localizeBuiltinPipeline(item, t));
    const result = filterBuiltinByKeyword(items, '通用');
    expect(result).toHaveLength(1);
    expect(result[0].id).toBe('general');
  });
});

describe('resolveAgentsEmptyState', () => {
  const base = {
    dataLength: 0,
    builtinItemsLength: 0,
    searchString: '',
    listLoading: false,
    builtinVisible: true,
    builtinLoading: false,
  };

  it('shows the empty card (no search) when there is nothing at all', () => {
    expect(resolveAgentsEmptyState(base)).toBe('empty');
  });

  it('shows the search empty card when a search yields no user or builtin hits', () => {
    expect(
      resolveAgentsEmptyState({ ...base, searchString: 'zzz-no-match' }),
    ).toBe('search-empty');
  });

  it('renders content when user items exist even with no search', () => {
    expect(resolveAgentsEmptyState({ ...base, dataLength: 3 })).toBe('content');
  });

  it('renders content when filtered builtin items exist (the zero-match-search regression)', () => {
    // Category-eligible view (builtinVisible true) + search that did not match
    // anything would previously leave a blank CardContainer; the matched
    // builtin count now drives the decision.
    expect(
      resolveAgentsEmptyState({
        ...base,
        searchString: 'zzz-no-match',
        builtinItemsLength: 2,
      }),
    ).toBe('content');
  });

  it('keeps the container mounted while the eligible builtin catalog loads', () => {
    expect(resolveAgentsEmptyState({ ...base, builtinLoading: true })).toBe(
      'content',
    );
  });

  it('renders nothing while the user list is loading', () => {
    expect(resolveAgentsEmptyState({ ...base, listLoading: true })).toBe(
      'loading',
    );
  });

  it('treats a non-eligible (Agent) view as if builtins were absent', () => {
    // builtinVisible false => the builtin probe is not mounted, so the reported
    // builtin count stays 0; with no user items and a search, it is a
    // search-empty, not content.
    expect(
      resolveAgentsEmptyState({
        ...base,
        builtinVisible: false,
        searchString: 'zzz-no-match',
        builtinItemsLength: 0,
      }),
    ).toBe('search-empty');
  });
});
