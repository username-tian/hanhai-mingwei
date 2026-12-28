import { act, renderHook } from '@testing-library/react';
import { MessageType, SharedFrom } from '@/constants/chat';
import { isAgentRequestKey } from '@/utils/agent-request-key';
import { v4 as uuid } from 'uuid';
import { useSendSharedMessage } from './use-send-shared-message';

let mockSearchParams = new URLSearchParams();
let mockDone = true;
let mockInputValue = '';
let mockDerivedMessages: any[] = [];
const mockSend = jest.fn();
const mockSetValue = jest.fn();
const mockAddNewestAnswer = jest.fn();
const mockAddNewestQuestion = jest.fn();
const mockClearHistory = jest.fn();
const mockRemoveLatestMessage = jest.fn();

jest.mock('uuid', () => ({ v4: jest.fn() }));

jest.mock('@/components/ui/message', () => ({
  __esModule: true,
  default: { error: jest.fn(), warning: jest.fn(), success: jest.fn() },
}));

// Fully mocked: the real module imports eventsource-parser, which needs
// TransformStream (unavailable in jsdom).
jest.mock('@/hooks/logic-hooks', () => ({
  useHandleMessageInputChange: () => ({
    handleInputChange: jest.fn(),
    value: mockInputValue,
    setValue: mockSetValue,
  }),
  useSendMessageWithSse: () => ({
    send: mockSend,
    answer: {},
    done: mockDone,
    stopOutputMessage: jest.fn(),
  }),
  useSelectDerivedMessages: () => ({
    derivedMessages: mockDerivedMessages,
    virtualizer: {},
    messageContainerRef: { current: null },
    addNewestAnswer: mockAddNewestAnswer,
    addNewestQuestion: mockAddNewestQuestion,
    removeLatestMessage: mockRemoveLatestMessage,
    removeAllMessages: mockClearHistory,
    removeAllMessagesExceptFirst: jest.fn(),
  }),
}));

jest.mock('react-router', () => ({
  useSearchParams: () => [mockSearchParams, jest.fn()],
}));

jest.mock('@/hooks/use-chat-request', () => ({
  useFetchExternalChatInfo: () => ({}),
}));

const mockUuid = jest.mocked(uuid);

// What the server answers a sending with: it took the question, or it refused.
const accepted = { response: { status: 200 }, data: { code: 0 } };
const refused = { response: { status: 500 }, data: { code: 500 } };

const keyOf = (made: number) => `key-${made}-aaaaaaaaaaaaaaaa`;
const firstKey = keyOf(1);
const secondKey = keyOf(2);

// open is a shared page of a bot, with "你好" typed in it.
// A test file with mocks in it is read by Babel before its types are taken
// off, so a type may not name anything imported: `from` is a SharedFrom.
const renderShared = () => useSendSharedMessage();
const open = (from: string) => {
  mockSearchParams = new URLSearchParams(`from=${from}&shared_id=bot-1`);
  return renderHook(renderShared);
};

// pressEnter sends what the input holds.
const pressEnter = async (view: ReturnType<typeof open>) => {
  await act(async () => {
    view.result.current.handlePressEnter({
      enableThinking: '0',
      enableInternet: false,
    });
  });
};

// questions are the bodies of the questions sent. The first sending of a
// page only asks for its conversation, and is left out.
const questions = () =>
  mockSend.mock.calls.map((call) => call[1]).filter((body) => body.question);

describe('useSendSharedMessage names a question of an agent with a key', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    mockDone = true;
    mockInputValue = ' 你好 ';
    mockDerivedMessages = [];
    let made = 0;
    mockUuid.mockReset();
    mockUuid.mockImplementation(() => keyOf(++made));
    mockSend.mockResolvedValue(accepted);
  });

  it('sends with the question the key the page made at random', async () => {
    const view = open(SharedFrom.Agent);
    await pressEnter(view);
    expect(mockSend.mock.calls[0][0]).toBe(
      '/api/v1/agentbots/bot-1/completions',
    );
    expect(questions()[0]).toMatchObject({
      question: '你好',
      request_key: firstKey,
    });
    expect(mockAddNewestQuestion).toHaveBeenCalledWith(
      expect.objectContaining({ id: firstKey, role: MessageType.User }),
    );
  });

  it('makes another key for another question, and for the same one asked again on purpose', async () => {
    const view = open(SharedFrom.Agent);
    await pressEnter(view);
    mockInputValue = '还有吗';
    view.rerender(renderShared);
    await pressEnter(view);
    mockInputValue = ' 你好 ';
    view.rerender(renderShared);
    await pressEnter(view);
    expect(questions()).toEqual([
      expect.objectContaining({ question: '你好', request_key: firstKey }),
      expect.objectContaining({ question: '还有吗', request_key: secondKey }),
      expect.objectContaining({ question: '你好', request_key: keyOf(3) }),
    ]);
  });

  it('keeps the key of a question a failed send handed back, sent again as it was', async () => {
    const view = open(SharedFrom.Agent);
    mockSend.mockResolvedValueOnce(refused);
    await pressEnter(view);
    const restore = mockSetValue.mock.calls.at(-1)[0];
    expect(restore('')).toBe('你好');
    expect(restore('next')).toBe('next');
    expect(mockRemoveLatestMessage).toHaveBeenCalledTimes(1);

    await pressEnter(view);
    expect(questions()[1]).toMatchObject({
      question: '你好',
      request_key: firstKey,
    });
  });

  it('keeps the key of a sending cut off before the question was answered', async () => {
    const view = open(SharedFrom.Agent);
    mockSend.mockResolvedValueOnce(undefined);
    await pressEnter(view);
    expect(mockSetValue.mock.calls.at(-1)[0]('')).toBe('你好');

    await pressEnter(view);
    expect(questions()[1]).toMatchObject({ request_key: firstKey });
  });

  it('gives a new key to a failed question sent again with other words', async () => {
    const view = open(SharedFrom.Agent);
    mockSend.mockResolvedValueOnce(refused);
    await pressEnter(view);
    mockInputValue = '还有吗';
    view.rerender(renderShared);
    await pressEnter(view);
    expect(questions()[1]).toMatchObject({
      question: '还有吗',
      request_key: secondKey,
    });
  });

  it('gives a new key to a failed question once the conversation said its id', async () => {
    const view = open(SharedFrom.Agent);
    mockSend.mockResolvedValueOnce(refused);
    await pressEnter(view);
    mockDerivedMessages = [{ session_id: 'session-1' }];
    view.rerender(renderShared);
    await pressEnter(view);
    expect(questions()[1]).toMatchObject({
      session_id: 'session-1',
      request_key: secondKey,
    });
  });

  it('sends no key with a question of a chatbot, before or after a failure', async () => {
    const view = open(SharedFrom.Chat);
    await act(async () => {});
    mockSend.mockResolvedValueOnce(refused);
    await pressEnter(view);
    await pressEnter(view);
    expect(mockSend.mock.calls[0][0]).toBe(
      '/api/v1/chatbots/bot-1/completions',
    );
    expect(questions()).toHaveLength(2);
    questions().forEach((body) =>
      expect(body).not.toHaveProperty('request_key'),
    );
  });

  it('does not run an agent to obtain a session on page open', () => {
    open(SharedFrom.Agent);
    expect(mockSend).not.toHaveBeenCalled();
  });

  it.each([
    [200, 404],
    [403, 403],
  ])('discards a revoked chat on HTTP %d code %d', async (status, code) => {
    mockSend.mockResolvedValueOnce({
      response: { status: 200 },
      data: { code: 0, data: { session_id: 'before-revoke' } },
    });
    const view = open(SharedFrom.Chat);
    await act(async () => {});
    mockSend.mockResolvedValueOnce({ response: { status }, data: { code } });
    await pressEnter(view);
    expect(questions()[0].session_id).toBe('before-revoke');
    expect(view.result.current.hasError).toBe(true);
    expect(mockClearHistory).toHaveBeenCalledTimes(1);
    await pressEnter(view);
    expect(questions()).toHaveLength(1);
    await act(async () => view.result.current.removeAllMessagesExceptFirst());
    await pressEnter(view);
    expect(questions()[1].session_id).toBeUndefined();
  });

  it('keeps the session returned with an empty chatbot prologue and starts a new one on reset', async () => {
    mockSend.mockResolvedValueOnce({
      ...accepted,
      data: { code: 0, data: { session_id: 'empty' } },
    });
    const view = open(SharedFrom.Chat);
    await act(async () => {});
    await pressEnter(view);
    expect(questions()[0].session_id).toBe('empty');
    await act(async () => {
      view.result.current.removeAllMessagesExceptFirst();
    });
    await pressEnter(view);
    expect(questions()[1].session_id).toBeUndefined();
  });

  it('makes keys the server takes as keys', () => {
    const { v4 } = jest.requireActual('uuid') as { v4: () => string };
    expect(isAgentRequestKey(v4())).toBe(true);
  });

  // Nothing of a question is kept in the browser, so a page opened again
  // cannot know the key its last question was sent with.
  it('names the same question with a new key on a page opened again', async () => {
    const first = open(SharedFrom.Agent);
    mockSend.mockResolvedValueOnce(refused);
    await pressEnter(first);
    first.unmount();

    const again = open(SharedFrom.Agent);
    await pressEnter(again);
    expect(questions()).toEqual([
      expect.objectContaining({ question: '你好', request_key: firstKey }),
      expect.objectContaining({ question: '你好', request_key: secondKey }),
    ]);
  });

  it('keeps nothing of a question in the browser', async () => {
    const view = open(SharedFrom.Agent);
    mockSend.mockResolvedValueOnce(refused);
    await pressEnter(view);
    mockSend.mockResolvedValueOnce(undefined);
    await pressEnter(view);
    await pressEnter(view);
    expect(mockSend).toHaveBeenCalledTimes(3);

    const stored = [window.localStorage, window.sessionStorage]
      .map((storage) => JSON.stringify({ ...storage }))
      .join();
    expect(stored).not.toContain('你好');
    expect(stored).not.toContain(firstKey);
    expect(stored).not.toContain(secondKey);
  });
});
