import { fireEvent, render, screen, within } from '@testing-library/react';
import { LucideIconMap } from '@/components/operator-icon';
import { Operator } from '@/pages/agent/constant';
import { lowerFirst } from 'lodash';
import { t } from 'i18next';
import { ConfiglessTools } from '../agent-tools';
import { ToolCommand } from './tool-command';

// A tool is named in the picker by the key it is asked for.
jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
  initReactI18next: { type: '3rdParty', init: () => {} },
}));

// The picker reads the agent node it is opened for; a test says what is
// picked already and takes what is picked.
jest.mock('./use-update-tools', () => ({
  useGetNodeTools: jest.fn(),
  useUpdateAgentNodeTools: jest.fn(),
}));

// The list of the picker measures itself against the page to scroll, which
// nothing lays out here. It is drawn plain: what it offers is what is asked
// of it.
jest.mock('@/components/ui/command', () => ({
  Command: ({ children }: { children?: React.ReactNode }) => (
    <div role="listbox">{children}</div>
  ),
  CommandEmpty: () => null,
  CommandGroup: ({
    heading,
    children,
  }: {
    heading?: React.ReactNode;
    children?: React.ReactNode;
  }) => (
    <section role="group" aria-label={String(heading)}>
      {children}
    </section>
  ),
  CommandInput: () => null,
  CommandItem: ({
    children,
    onSelect,
  }: {
    children?: React.ReactNode;
    onSelect?: () => void;
  }) => (
    <div role="option" aria-selected={false} onClick={() => onSelect?.()}>
      {children}
    </div>
  ),
  CommandList: ({ children }: { children?: React.ReactNode }) => (
    <div>{children}</div>
  ),
}));

const tools = jest.requireMock('./use-update-tools');
const documentTools = [Operator.GenerateDocument, Operator.ReviseDocument];
// A tool is named in the picker after itself, starting in lower case.
const option = (tool: string) =>
  screen.getByRole('option', { name: `flow.${lowerFirst(tool)}` });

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
  tools.useGetNodeTools.mockReturnValue([]);
  tools.useUpdateAgentNodeTools.mockReturnValue({
    updateNodeTools: jest.fn(),
  });
});

describe('the document tools in the agent tool picker', () => {
  it('are both offered under a heading of their own, and nothing else is', () => {
    render(<ToolCommand />);

    // The headings are said by the interface's own words, whichever language
    // it is in; a tool is named by the key it is asked for.
    const group = screen.getByRole('group', { name: t('flow.documents') });
    documentTools.forEach((tool) => {
      expect(option(tool)).toBeInTheDocument();
      expect(group).toContainElement(option(tool));
    });
    expect(within(group).getAllByRole('option')).toHaveLength(
      documentTools.length,
    );
  });

  it('are drawn with an icon each of their own', () => {
    render(<ToolCommand />);

    documentTools.forEach((tool) => {
      expect(option(tool).querySelector('svg')).not.toBeNull();
    });
    expect(LucideIconMap[Operator.GenerateDocument]).toBeDefined();
    expect(LucideIconMap[Operator.ReviseDocument]).toBeDefined();
    expect(LucideIconMap[Operator.GenerateDocument]).not.toBe(
      LucideIconMap[Operator.ReviseDocument],
    );
  });

  it('are added to the agent when picked, by the name the server knows', () => {
    const updateNodeTools = jest.fn();
    tools.useUpdateAgentNodeTools.mockReturnValue({ updateNodeTools });
    render(<ToolCommand />);

    fireEvent.click(option(Operator.GenerateDocument));
    fireEvent.click(option(Operator.ReviseDocument));

    expect(updateNodeTools.mock.calls).toEqual([
      [Operator.GenerateDocument],
      [Operator.ReviseDocument],
    ]);
  });

  it('show as picked for a tool the agent already has', () => {
    tools.useGetNodeTools.mockReturnValue([
      {
        component_name: Operator.ReviseDocument,
        name: Operator.ReviseDocument,
      },
    ]);
    render(<ToolCommand />);

    expect(
      within(option(Operator.ReviseDocument)).getByRole('checkbox'),
    ).toBeChecked();
    expect(
      within(option(Operator.GenerateDocument)).getByRole('checkbox'),
    ).not.toBeChecked();
  });

  it('take nothing to configure', () => {
    documentTools.forEach((tool) => {
      expect(ConfiglessTools.has(tool)).toBe(true);
    });
    // A tool with a form of its own is not among them.
    expect(ConfiglessTools.has(Operator.Retrieval)).toBe(false);
  });
});
