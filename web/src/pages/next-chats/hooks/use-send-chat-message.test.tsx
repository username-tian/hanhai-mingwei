import { MessageType } from '@/constants/chat';
import { act, renderHook } from '@testing-library/react';
import notification from '@/utils/notification';
import { useChatStreamStore } from '../chat-stream/store';
import { useSendMessage } from './use-send-chat-message';

const mockScrollTo = jest.fn();
const mockRunChatCompletionStream = jest.fn();
const mockCreateConversationBeforeSendMessage = jest.fn();
const mockScrollElement = document.createElement('div');
mockScrollElement.scrollTo = mockScrollTo;

const mockNotificationError = notification.error as jest.Mock;
let mockInputValue = '';
let mockDialog: {
  llm_setting?: { thinking?: string; [key: string]: unknown };
} = {};

function setMockScrollHeight(value: number) {
  Object.defineProperty(mockScrollElement, 'scrollHeight', {
    configurable: true,
    value,
  });
}

jest.mock('@/hooks/logic-hooks', () => ({
  useHandleMessageInputChange: () => ({
    handleInputChange: jest.fn(),
    value: mockInputValue,
    setValue: jest.fn(),
  }),
}));
jest.mock('@/hooks/use-chat-request', () => ({
  useFetchChat: () => ({ data: mockDialog }),
  useGetChatSearchParams: () => ({
    conversationId: 'conversation-id',
    isNew: 'false',
  }),
}));
jest.mock('@/hooks/use-virtual-messages', () => ({
  useVirtualMessages: (
    _messages: unknown[],
    containerRef: { current: HTMLDivElement | null },
  ) => {
    containerRef.current = mockScrollElement;
    return {
      virtualizer: {},
      scrollToBottom: jest.fn(),
    };
  },
}));
jest.mock('@/utils/notification', () => ({
  __esModule: true,
  default: { error: jest.fn() },
}));
jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));
jest.mock('react-router', () => ({
  useParams: () => ({ id: 'chat-id' }),
}));
jest.mock('../chat-stream/run-stream', () => ({
  runChatCompletionStream: (...args: unknown[]) =>
    mockRunChatCompletionStream(...args),
}));
jest.mock('../utils', () => ({
  resolveResendOptions: (...args: unknown[]) =>
    jest.requireActual('../utils').resolveResendOptions(...args),
}));
jest.mock('./use-chat-url', () => ({
  useCreateConversationBeforeSendMessage: () => ({
    createConversationBeforeSendMessage: (...args: unknown[]) =>
      mockCreateConversationBeforeSendMessage(...args),
  }),
}));
jest.mock('./use-select-conversation-list', () => ({
  useFindPrologueFromDialogList: () => '',
}));
jest.mock('./use-upload-file', () => ({
  useUploadFile: () => ({
    handleUploadFile: jest.fn(),
    isUploading: false,
    removeFile: jest.fn(),
    files: [],
    clearFiles: jest.fn(),
  }),
}));

function mockControlledCompletion() {
  let finish = () => {};
  mockRunChatCompletionStream.mockImplementation(
    ({ conversationId }: { conversationId: string }) => {
      useChatStreamStore
        .getState()
        .beginStream(conversationId, new AbortController());
      return new Promise<{ ok: boolean; aborted: boolean }>((resolve) => {
        finish = () => {
          useChatStreamStore.getState().endStream(conversationId);
          resolve({ ok: true, aborted: false });
        };
      });
    },
  );

  return { finish: () => finish() };
}

const QuotaMessage =
  'the day tokens quota for team t1 on model m1 is exceeded: 1000 of 1000 tokens used';

describe('useSendMessage regenerateMessage', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    setMockScrollHeight(1000);
    mockInputValue = '';
    mockDialog = {};
    mockRunChatCompletionStream.mockResolvedValue({ ok: true, aborted: false });
    mockCreateConversationBeforeSendMessage.mockResolvedValue({
      targetConversationId: 'conversation-id',
      currentMessages: [],
    });
    useChatStreamStore.setState({
      sessions: {
        'conversation-id': {
          chatId: 'chat-id',
          messages: [
            {
              id: 'question-id',
              role: MessageType.User,
              content: 'Original question',
              conversationId: 'conversation-id',
            },
            {
              id: 'question-id',
              role: MessageType.Assistant,
              content: 'Original answer',
              conversationId: 'conversation-id',
            },
          ],
          isStreaming: false,
          lastActiveAt: 0,
        },
      },
    });
  });

  afterEach(() => {
    act(() => {
      useChatStreamStore.setState({ sessions: {} });
    });
    jest.restoreAllMocks();
  });

  it('follows the real scroll height throughout the regenerated stream', async () => {
    const stream = mockControlledCompletion();
    const { result } = renderHook(() => useSendMessage());

    await act(async () => {
      result.current.regenerateMessage(result.current.messages[0]);
      await Promise.resolve();
    });
    expect(mockScrollTo).toHaveBeenNthCalledWith(1, { top: 1000 });

    await act(async () => {
      setMockScrollHeight(1600);
      useChatStreamStore.getState().applyAnswer('conversation-id', {
        id: 'regenerated-id',
        answer: 'Regenerated answer',
      });
      stream.finish();
      await Promise.resolve();
    });

    expect(result.current.messages).toHaveLength(4);
    expect(mockScrollTo).toHaveBeenCalledTimes(2);
    expect(mockScrollTo).toHaveBeenNthCalledWith(2, { top: 1600 });
  });

  it('stops following when the user scrolls during regeneration', async () => {
    const stream = mockControlledCompletion();
    const { result } = renderHook(() => useSendMessage());

    await act(async () => {
      result.current.regenerateMessage(result.current.messages[0]);
      await Promise.resolve();
    });
    expect(mockScrollTo).toHaveBeenCalledTimes(1);

    act(() => {
      mockScrollElement.dispatchEvent(new WheelEvent('wheel'));
      setMockScrollHeight(1600);
      useChatStreamStore.getState().applyAnswer('conversation-id', {
        id: 'regenerated-id',
        answer: 'Regenerated answer',
      });
    });

    expect(mockScrollTo).toHaveBeenCalledTimes(1);

    await act(async () => {
      stream.finish();
      await Promise.resolve();
    });
  });

  it("shows the gateway's own words when the completion is refused", async () => {
    mockRunChatCompletionStream.mockResolvedValue({
      ok: false,
      aborted: false,
      error: {
        code: 429,
        message: QuotaMessage,
        errorCode: 'quota_exceeded',
      },
    });
    const { result } = renderHook(() => useSendMessage());

    await act(async () => {
      result.current.regenerateMessage(result.current.messages[0]);
    });

    // The message names the limit and what was used of it, so it is shown
    // as it is and stays on screen longer than an ordinary error.
    expect(mockNotificationError).toHaveBeenCalledWith({
      message: QuotaMessage,
      duration: 10,
    });
    // The refused exchange is dropped again, leaving the original two.
    expect(
      useChatStreamStore.getState().sessions['conversation-id'].messages,
    ).toHaveLength(2);
  });

  it('reports a failure the server left unexplained with the generic text', async () => {
    mockRunChatCompletionStream.mockResolvedValue({
      ok: false,
      aborted: false,
    });
    const { result } = renderHook(() => useSendMessage());

    await act(async () => {
      result.current.regenerateMessage(result.current.messages[0]);
    });

    expect(mockNotificationError).toHaveBeenCalledWith({
      message: 'message.requestError',
      duration: undefined,
    });
  });

  it('keeps quiet about a completion the user stopped', async () => {
    mockRunChatCompletionStream.mockResolvedValue({
      ok: false,
      aborted: true,
    });
    const { result } = renderHook(() => useSendMessage());

    await act(async () => {
      result.current.regenerateMessage(result.current.messages[0]);
    });

    expect(mockNotificationError).not.toHaveBeenCalled();
  });
});

describe('useSendMessage deep thinking', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    mockInputValue = '';
    mockDialog = {};
    mockRunChatCompletionStream.mockResolvedValue({ ok: true, aborted: false });
    mockCreateConversationBeforeSendMessage.mockResolvedValue({
      targetConversationId: 'conversation-id',
      currentMessages: [],
    });
    useChatStreamStore.setState({
      sessions: {
        'conversation-id': {
          chatId: 'chat-id',
          messages: [],
          isStreaming: false,
          lastActiveAt: 0,
        },
      },
    });
  });

  afterEach(() => {
    act(() => {
      useChatStreamStore.setState({ sessions: {} });
    });
    jest.restoreAllMocks();
  });

  const sentLlmSetting = (call = 0) =>
    mockRunChatCompletionStream.mock.calls[call][0].llmSetting;

  it("sends the toggle's state as the chat's llm_setting.thinking", async () => {
    mockInputValue = 'Think harder';
    mockDialog = { llm_setting: { thinking: 'disabled', temperature: 0.2 } };
    const { result } = renderHook(() => useSendMessage());

    await act(async () => {
      result.current.handlePressEnter({ deepThinking: true });
    });

    expect(sentLlmSetting()).toEqual({ thinking: 'enabled', temperature: 0.2 });
  });

  it('sends the setting as saved while the toggle is untouched', async () => {
    mockInputValue = 'Answer';
    mockDialog = { llm_setting: { thinking: 'enabled' } };
    const { result, rerender } = renderHook(() => useSendMessage());

    await act(async () => {
      result.current.handlePressEnter({});
    });
    expect(sentLlmSetting(0)).toEqual({ thinking: 'enabled' });

    // A chat that saved no setting sends none of its own.
    mockDialog = {};
    rerender();
    await act(async () => {
      result.current.handlePressEnter({});
    });
    expect(sentLlmSetting(1)).toBeUndefined();
  });

  it('replays the toggle state of the last send when regenerating', async () => {
    mockInputValue = 'Think harder';
    const { result } = renderHook(() => useSendMessage());

    await act(async () => {
      result.current.handlePressEnter({ deepThinking: false });
    });
    await act(async () => {
      result.current.regenerateMessage(result.current.messages[0]);
    });

    expect(mockRunChatCompletionStream).toHaveBeenCalledTimes(2);
    expect(sentLlmSetting(0)).toEqual({ thinking: 'disabled' });
    expect(sentLlmSetting(1)).toEqual({ thinking: 'disabled' });
  });
});
