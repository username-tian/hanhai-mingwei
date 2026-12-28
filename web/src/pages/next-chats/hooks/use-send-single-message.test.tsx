import { act, renderHook } from '@testing-library/react';

import api from '@/utils/api';
import { useSendSingleMessage } from './use-send-single-message';

const mockSend = jest.fn();
const mockSetValue = jest.fn();
const mockAddNewestQuestion = jest.fn();
const mockRemoveLatestMessage = jest.fn();

jest.mock('@/hooks/logic-hooks', () => ({
  useHandleMessageInputChange: () => ({
    handleInputChange: jest.fn(),
    value: 'Question',
    setValue: mockSetValue,
  }),
  useSelectDerivedMessages: () => ({
    virtualizer: {},
    messageContainerRef: { current: null },
    setDerivedMessages: jest.fn(),
    derivedMessages: [],
    addNewestAnswer: jest.fn(),
    addNewestQuestion: mockAddNewestQuestion,
    removeLatestMessage: mockRemoveLatestMessage,
    removeMessageById: jest.fn(),
    removeMessagesAfterCurrentMessage: jest.fn(),
  }),
  useSendMessageWithSse: () => ({
    send: mockSend,
    answer: {},
    done: true,
  }),
}));
jest.mock('@/hooks/use-chat-request', () => ({
  useGetChatSearchParams: () => ({ conversationId: 'conversation-1' }),
}));
jest.mock('react-router', () => ({
  useParams: () => ({ id: 'chat-1' }),
}));

// What a card sends with a message: what the input names, and the settings a
// card's form carries on top, among them the chat's saved thinking setting.
type CardParams = {
  enableThinking: string;
  enableInternet: boolean;
  thinking: string;
  temperature: number;
  storeHistoryMessages: boolean;
  omitSessionId: boolean;
  deepThinking?: boolean;
};

const cardParams = (thinking: string): CardParams => ({
  enableThinking: '0',
  enableInternet: false,
  thinking,
  temperature: 0.2,
  storeHistoryMessages: false,
  omitSessionId: true,
});

const renderHookToSend = () => {
  const controller = new AbortController();
  const { result } = renderHook(() =>
    useSendSingleMessage({
      controller,
      value: 'Question',
      setValue: mockSetValue,
      files: [],
      clearFiles: jest.fn(),
    }),
  );
  return { result, controller };
};

const sentBody = () => mockSend.mock.calls[0][1];

beforeEach(() => {
  jest.clearAllMocks();
  mockSend.mockResolvedValue({
    response: { status: 200 },
    data: { code: 0 },
  });
});

describe('useSendSingleMessage deep thinking', () => {
  it("sends the toggle's state as thinking, over the setting a card carries", async () => {
    const { result, controller } = renderHookToSend();

    await act(async () => {
      await result.current.handlePressEnter({
        ...cardParams('default'),
        deepThinking: true,
      });
    });

    expect(mockSend).toHaveBeenCalledWith(
      api.completionUrl,
      expect.objectContaining({ thinking: 'enabled' }),
      controller,
    );
    expect(sentBody().thinking).toBe('enabled');
    // The other settings of the card go as they were.
    expect(sentBody().temperature).toBe(0.2);
    // The toggle's own name is not one the server reads.
    expect(sentBody()).not.toHaveProperty('deepThinking');
  });

  it('says thinking is disabled when the toggle is off', async () => {
    const { result } = renderHookToSend();

    await act(async () => {
      await result.current.handlePressEnter({
        ...cardParams('enabled'),
        deepThinking: false,
      });
    });

    expect(sentBody().thinking).toBe('disabled');
  });

  it('leaves the thinking a card carries when the toggle was not shown', async () => {
    const { result } = renderHookToSend();

    await act(async () => {
      await result.current.handlePressEnter(cardParams('enabled'));
    });

    expect(sentBody().thinking).toBe('enabled');
  });

  it('keeps the envelope the cards send without a session', async () => {
    const { result } = renderHookToSend();

    await act(async () => {
      await result.current.handlePressEnter({
        ...cardParams('default'),
        deepThinking: true,
      });
    });

    expect(sentBody().store_history_messages).toBe(false);
    expect(sentBody()).not.toHaveProperty('session_id');
    expect(sentBody()).not.toHaveProperty('storeHistoryMessages');
    expect(sentBody()).not.toHaveProperty('omitSessionId');
    expect(sentBody().reasoning).toBe(0);
    expect(sentBody().internet).toBe(false);
  });
});
