import { fireEvent, render, screen } from '@testing-library/react';
import { ThinkingSupport } from '@/utils/model-capability';
import { NextMessageInput } from './next';

// This file uses jest.mock: keep imported bindings out of type positions because
// the esbuild-jest babel pass does not strip TypeScript from mock factories.
const mockOnPressEnter = jest.fn();
const mockOnInputChange = jest.fn();

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('@/hooks/use-thinking-level', () => ({
  ThinkingMode: { Naive: '0', Agentic: '5' },
  setThinkingLevel: jest.fn(),
  useThinkingLevel: () => '0',
}));

jest.mock('../ui/audio-button', () => ({
  AudioButton: () => <button data-testid="chat-detail-audio-toggle" />,
}));

type InputOverrides = {
  disabled?: boolean;
  showDeepThinking?: boolean;
  defaultDeepThinking?: boolean;
  thinkingSupport?: 'supported' | 'unsupported' | 'unknown';
};

function renderInput(overrides: InputOverrides = {}) {
  return render(
    <NextMessageInput
      disabled={false}
      value="Hello"
      sendDisabled={false}
      sendLoading={false}
      conversationId="conversation-1"
      onPressEnter={mockOnPressEnter}
      onInputChange={mockOnInputChange}
      showDeepThinking
      {...overrides}
    />,
  );
}

const getToggle = () => screen.getByTestId('chat-detail-deep-thinking-toggle');
const lastPressEnter = () => mockOnPressEnter.mock.calls.at(-1)?.[0];

beforeAll(() => {
  global.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
  if (!Element.prototype.hasPointerCapture) {
    Element.prototype.hasPointerCapture = () => false;
  }
  if (!Element.prototype.scrollIntoView) {
    Element.prototype.scrollIntoView = () => {};
  }
});

beforeEach(() => {
  mockOnPressEnter.mockReset();
  mockOnInputChange.mockReset();
});

describe('NextMessageInput deep-thinking toggle', () => {
  // The toggle sends the state it shows, not only a switch the user made, so
  // that what it shows is what is asked for.
  it('follows the chat setting as its default and sends that state', () => {
    const { rerender } = renderInput({ defaultDeepThinking: false });

    expect(getToggle()).toHaveAttribute('aria-pressed', 'false');
    fireEvent.click(screen.getByTestId('chat-detail-send'));
    expect(lastPressEnter()).toEqual({
      enableThinking: '0',
      enableInternet: false,
      deepThinking: false,
    });

    rerender(
      <NextMessageInput
        disabled={false}
        value="Hello"
        sendDisabled={false}
        sendLoading={false}
        conversationId="conversation-1"
        onPressEnter={mockOnPressEnter}
        onInputChange={mockOnInputChange}
        showDeepThinking
        defaultDeepThinking
      />,
    );

    expect(getToggle()).toHaveAttribute('aria-pressed', 'true');
    fireEvent.click(screen.getByTestId('chat-detail-send'));

    expect(lastPressEnter()).toEqual({
      enableThinking: '0',
      enableInternet: false,
      deepThinking: true,
    });
  });

  it('starts over from the default when the chat default changes', () => {
    const { rerender } = renderInput({ defaultDeepThinking: false });
    fireEvent.click(getToggle());

    const renderWithDefault = (defaultDeepThinking: boolean) =>
      rerender(
        <NextMessageInput
          disabled={false}
          value="Hello"
          sendDisabled={false}
          sendLoading={false}
          conversationId="conversation-1"
          onPressEnter={mockOnPressEnter}
          onInputChange={mockOnInputChange}
          showDeepThinking
          defaultDeepThinking={defaultDeepThinking}
        />,
      );

    // The switch the user made belonged to the old default, and is dropped.
    renderWithDefault(true);
    expect(getToggle()).toHaveAttribute('aria-pressed', 'true');
    fireEvent.click(screen.getByTestId('chat-detail-send'));
    expect(lastPressEnter().deepThinking).toBe(true);
  });

  it("sends the toggle's state as deep thinking for the request", () => {
    renderInput({ defaultDeepThinking: false });

    fireEvent.click(getToggle());
    expect(getToggle()).toHaveAttribute('aria-pressed', 'true');
    fireEvent.click(screen.getByTestId('chat-detail-send'));
    expect(lastPressEnter()).toMatchObject({ deepThinking: true });

    fireEvent.click(getToggle());
    expect(getToggle()).toHaveAttribute('aria-pressed', 'false');
    fireEvent.click(screen.getByTestId('chat-detail-send'));
    expect(lastPressEnter()).toMatchObject({ deepThinking: false });
  });

  it('keeps the reasoning level and web search as they were', () => {
    renderInput();

    fireEvent.click(screen.getByTestId('chat-detail-send'));

    expect(lastPressEnter()).toMatchObject({
      enableThinking: '0',
      enableInternet: false,
    });
  });

  it('marks a model the list says nothing about as the model decision', () => {
    const { rerender } = renderInput({
      thinkingSupport: ThinkingSupport.Unknown,
    });
    expect(
      screen.getByTestId('chat-detail-deep-thinking-model-decides'),
    ).toHaveTextContent('chat.thinkingDecidedByModel');

    rerender(
      <NextMessageInput
        disabled={false}
        value="Hello"
        sendDisabled={false}
        sendLoading={false}
        conversationId="conversation-1"
        onPressEnter={mockOnPressEnter}
        onInputChange={mockOnInputChange}
        showDeepThinking
        thinkingSupport={ThinkingSupport.Supported}
      />,
    );
    expect(
      screen.queryByTestId('chat-detail-deep-thinking-model-decides'),
    ).not.toBeInTheDocument();
  });

  it('is disabled together with the input', () => {
    renderInput({ disabled: true });

    expect(getToggle()).toBeDisabled();
  });

  it('is not rendered unless the caller asks for it', () => {
    renderInput({ showDeepThinking: false });

    expect(
      screen.queryByTestId('chat-detail-deep-thinking-toggle'),
    ).not.toBeInTheDocument();
  });
});
