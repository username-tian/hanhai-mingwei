import { Form } from '@/components/ui/form';
import { TooltipProvider } from '@/components/ui/tooltip';
import { fireEvent, render, screen } from '@testing-library/react';
import { useForm } from 'react-hook-form';
import { transformGroupDetailToForm } from '../utils';
import { BlueprintSection } from './blueprint-section';

// This file uses jest.mock: keep imported bindings out of type positions,
// because the esbuild-jest babel pass does not strip TypeScript.

const mockPresets = jest.fn();
const mockRefetch = jest.fn();

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('@/hooks/use-compilation-template-request', () => ({
  useFetchWikiPresets: () => mockPresets(),
}));

jest.mock('@/components/originui/select-with-search', () => ({
  SelectWithSearch: (props: Record<string, any>) => (
    <select
      aria-label="blueprint"
      data-testid="blueprint-preset"
      value={props.value}
      onChange={(event) => props.onChange(event.target.value)}
    >
      {props.options.map((option: { value: string; label: string }) => (
        <option key={option.value} value={option.value}>
          {option.label}
        </option>
      ))}
    </select>
  ),
}));

jest.mock('@/components/markdown-editor', () => ({
  __esModule: true,
  default: ({ content }: { content: string }) => (
    <div data-testid="blueprint-example">{content}</div>
  ),
}));

const Builtins = [
  {
    id: 'wiki',
    kind: 'wiki',
    display_name: 'Wiki',
    description: '',
    config: {
      kind: 'wiki',
      mode: 'entity' as const,
      instruction: '内置指示',
      example: '内置示例',
    },
  },
];

const Presets = [
  {
    id: 'general',
    topic: 'general',
    instruction: '通用指示',
    example: '通用示例',
  },
];

function renderSection(onSubmit = jest.fn()) {
  // A new object each render, so one test's edits to the fields never reach
  // the next.
  const defaultValues = transformGroupDetailToForm({
    id: 'group-1',
    name: '制度 Wiki',
    templates: [
      {
        id: 'template-1',
        name: '制度 Wiki',
        description: '',
        kind: 'wiki',
        config: {
          kind: 'wiki',
          mode: 'entity',
          instruction: '内置指示',
          example: '内置示例',
        },
      },
    ],
  });
  const Harness = () => {
    const form = useForm({ defaultValues });
    return (
      <Form {...form}>
        <form
          onSubmit={(event) => {
            event.preventDefault();
            onSubmit();
          }}
        >
          <BlueprintSection
            form={form}
            selectedTemplateIndex={0}
            builtins={Builtins}
          />
        </form>
      </Form>
    );
  };
  render(
    <TooltipProvider>
      <Harness />
    </TooltipProvider>,
  );
}

const instruction = () => screen.getByRole('textbox');
const preset = () => screen.getByTestId('blueprint-preset');
const example = () => screen.getByTestId('blueprint-example');

const withPresets = () =>
  mockPresets.mockReturnValue({
    data: Presets,
    isError: false,
    refetch: mockRefetch,
  });

const withoutPresets = (failed: boolean) =>
  mockPresets.mockReturnValue({
    data: [],
    isError: failed,
    refetch: mockRefetch,
  });

describe('BlueprintSection', () => {
  beforeEach(() => {
    mockPresets.mockReset();
    mockRefetch.mockReset();
  });

  // The instruction is the template's own setting: it is not withheld because
  // the presets did not come.
  it('shows the instruction and the example while no preset is there', () => {
    withoutPresets(false);

    renderSection();

    expect(instruction()).toHaveValue('内置指示');
    expect(example()).toHaveTextContent('内置示例');
    expect(screen.queryByTestId('blueprint-preset')).not.toBeInTheDocument();
  });

  it('says the presets failed to load, keeps the fields and tries again', () => {
    withoutPresets(true);

    renderSection();

    expect(screen.getByRole('alert')).toHaveTextContent(
      'knowledgeCompilation.wikiPresetsFailed',
    );
    expect(instruction()).toHaveValue('内置指示');

    fireEvent.click(
      screen.getByRole('button', { name: 'knowledgeCompilation.retryQuery' }),
    );

    expect(mockRefetch).toHaveBeenCalledTimes(1);
  });

  it('retries presets without submitting the edited template', () => {
    const onSubmit = jest.fn();
    withoutPresets(true);
    renderSection(onSubmit);

    fireEvent.change(instruction(), { target: { value: '未保存的草稿' } });
    fireEvent.click(
      screen.getByRole('button', { name: 'knowledgeCompilation.retryQuery' }),
    );

    expect(mockRefetch).toHaveBeenCalledTimes(1);
    expect(onSubmit).not.toHaveBeenCalled();
    expect(instruction()).toHaveValue('未保存的草稿');
  });

  it('names the preset the fields hold, and Custom for anything typed', () => {
    withPresets();

    renderSection();
    expect(preset()).toHaveValue('__custom__');

    fireEvent.change(preset(), { target: { value: 'general' } });
    expect(instruction()).toHaveValue('通用指示');
    expect(preset()).toHaveValue('general');

    fireEvent.change(instruction(), { target: { value: '通用指示，补充' } });
    expect(preset()).toHaveValue('__custom__');
  });

  // Picking Custom over an edit of a preset used to replace the edit with the
  // built-in text.
  it('keeps what was typed when Custom is picked over it', () => {
    withPresets();

    renderSection();
    fireEvent.change(preset(), { target: { value: 'general' } });
    fireEvent.change(instruction(), { target: { value: '通用指示，补充' } });

    fireEvent.change(preset(), { target: { value: '__custom__' } });

    expect(instruction()).toHaveValue('通用指示，补充');
  });

  it('starts Custom from the built-in text when a preset is left', () => {
    withPresets();

    renderSection();
    fireEvent.change(preset(), { target: { value: 'general' } });
    expect(example()).toHaveTextContent('通用示例');

    fireEvent.change(preset(), { target: { value: '__custom__' } });

    expect(instruction()).toHaveValue('内置指示');
    expect(example()).toHaveTextContent('内置示例');
  });
});
