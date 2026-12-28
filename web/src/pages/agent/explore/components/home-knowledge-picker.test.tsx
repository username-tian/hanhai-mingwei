import { useState } from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { TooltipProvider } from '@/components/ui/tooltip';
import { HomeKnowledgePicker } from './home-knowledge-picker';

const mockUseFetchKnowledgeList = jest.fn();
const mockUseFetchDatasetsByIds = jest.fn();

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('ahooks', () => ({
  useDebounce: (value: unknown) => value,
}));

jest.mock('@/hooks/use-knowledge-request', () => ({
  useFetchKnowledgeList: (...args: unknown[]) =>
    mockUseFetchKnowledgeList(...args),
  useFetchDatasetsByIds: (...args: unknown[]) =>
    mockUseFetchDatasetsByIds(...args),
}));

jest.mock('@/utils/llm-util', () => ({
  getEmbeddingBaseName: (name: string) => name,
}));

jest.mock('@/components/hanhai-mingwei-avatar', () => ({
  HanhaiMingweiAvatar: () => null,
}));

const TeamHandbook = {
  id: 'kb-1',
  name: 'Team handbook',
  embedding_model: 'bge-m3@local',
};

const Withdrawn = {
  id: 'kb-2',
  name: 'Withdrawn knowledge base',
  embedding_model: 'bge-m3@local',
};

const listState = (list: unknown[]) => ({
  list,
  loading: false,
  hasNextPage: false,
  handleScroll: jest.fn(),
});

function renderPicker(value: string[]) {
  const onChange = jest.fn();
  render(
    <TooltipProvider>
      <HomeKnowledgePicker value={value} onChange={onChange} />
    </TooltipProvider>,
  );
  return onChange;
}

describe('HomeKnowledgePicker', () => {
  beforeEach(() => {
    mockUseFetchKnowledgeList.mockReturnValue(listState([]));
    mockUseFetchDatasetsByIds.mockReset();
    mockUseFetchDatasetsByIds.mockReturnValue({ data: [], missingIds: [] });
  });

  // A reopened conversation brings ids, not names.
  it('names the knowledge bases a conversation restored', () => {
    mockUseFetchDatasetsByIds.mockReturnValue({
      data: [TeamHandbook],
      missingIds: [],
    });
    const onChange = renderPicker([TeamHandbook.id]);

    expect(mockUseFetchDatasetsByIds).toHaveBeenCalledWith([TeamHandbook.id]);
    expect(screen.getByText('Team handbook')).toBeVisible();

    fireEvent.click(screen.getByRole('button', { name: 'common.remove' }));
    expect(onChange).toHaveBeenCalledWith([]);
  });

  it('drops a knowledge base the lookup no longer returns', () => {
    mockUseFetchDatasetsByIds.mockReturnValue({
      data: [TeamHandbook],
      missingIds: [Withdrawn.id],
    });
    const onChange = renderPicker([Withdrawn.id, TeamHandbook.id]);

    expect(screen.getByText('Team handbook')).toBeVisible();
    expect(
      screen.queryByText('Withdrawn knowledge base'),
    ).not.toBeInTheDocument();
    expect(onChange).toHaveBeenCalledTimes(1);
    expect(onChange).toHaveBeenCalledWith([TeamHandbook.id]);
  });

  it('keeps the selection while the lookup has not answered', () => {
    const onChange = renderPicker([TeamHandbook.id]);

    expect(onChange).not.toHaveBeenCalled();
    expect(screen.queryByText('Team handbook')).not.toBeInTheDocument();
  });

  it('resolves only the selection it has no name for', () => {
    mockUseFetchKnowledgeList.mockReturnValue(listState([TeamHandbook]));
    const onChange = jest.fn();
    function ControlledPicker() {
      const [ids, setIds] = useState<string[]>([]);
      return (
        <TooltipProvider>
          <HomeKnowledgePicker
            value={ids}
            onChange={(next) => { setIds(next); onChange(next); }}
          />
        </TooltipProvider>
      );
    }
    render(<ControlledPicker />);

    fireEvent.click(
      screen.getByRole('button', { name: /explore\.home\.knowledge/ }),
    );
    fireEvent.click(screen.getByRole('checkbox', { name: 'Team handbook' }));

    expect(onChange).toHaveBeenCalledWith([TeamHandbook.id]);
    expect(screen.getAllByText('Team handbook').length).toBe(2);
    expect(mockUseFetchDatasetsByIds).toHaveBeenLastCalledWith([]);
  });
});
