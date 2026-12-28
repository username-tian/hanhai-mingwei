import { act, renderHook } from '@testing-library/react';
import { MessageEventType } from '@/hooks/use-send-message';
import { MessageType } from '@/constants/chat';
import {
  buildRequestBody,
  findMessageFromList,
  useSendAgentMessage,
  useSetUploadResponseData,
} from './use-send-agent-message';

let mockAnswerList: any[] = [];
let mockDone = true;
let mockInputValue = '';
// What the conversation shows, as a page hydrates it from its history.
let mockDerivedMessages: any[] = [];
const mockSend = jest.fn();
const mockAddNewestOneAnswer = jest.fn();
const mockAddNewestOneQuestion = jest.fn();
const mockSetDerivedMessages = jest.fn();
const mockSetValue = jest.fn();
// How the stream tells the hook of a frame, as the real stream hook does.
let mockHearFrame: ((frame: any) => void) | undefined;

jest.mock('@/components/ui/message', () => ({
  __esModule: true,
  default: { error: jest.fn(), warning: jest.fn(), success: jest.fn() },
}));

jest.mock('@/hooks/use-send-message', () => ({
  // Mirrors the real MessageEventType enum; the real module cannot be
  // requireActual'd here because it pulls in eventsource-parser's
  // TransformStream, which jsdom does not provide.
  MessageEventType: {
    WorkflowStarted: 'workflow_started',
    NodeStarted: 'node_started',
    NodeFinished: 'node_finished',
    Message: 'message',
    MessageEnd: 'message_end',
    WorkflowFinished: 'workflow_finished',
    UserInputs: 'user_inputs',
    WaitingForUser: 'waiting_for_user',
    NodeLogs: 'node_logs',
  },
  useSendMessageBySSE: (
    _url: string,
    options?: { onFrame?: (frame: any) => void },
  ) => {
    mockHearFrame = options?.onFrame;
    return {
      send: mockSend,
      answerList: mockAnswerList,
      done: mockDone,
      setDone: jest.fn(),
      resetAnswerList: jest.fn(),
      stopOutputMessage: jest.fn(),
    };
  },
}));

jest.mock('@/hooks/logic-hooks', () => ({
  // Fully mocked: the real module imports eventsource-parser, which needs
  // TransformStream (unavailable in jsdom).
  useHandleMessageInputChange: () => ({
    handleInputChange: jest.fn(),
    value: mockInputValue,
    setValue: mockSetValue,
  }),
  useSelectDerivedMessages: () => ({
    derivedMessages: mockDerivedMessages,
    setDerivedMessages: mockSetDerivedMessages,
    virtualizer: {},
    messageContainerRef: { current: null },
    removeLatestMessage: jest.fn(),
    removeMessageById: jest.fn(),
    addNewestOneQuestion: mockAddNewestOneQuestion,
    addNewestOneAnswer: mockAddNewestOneAnswer,
    removeAllMessages: jest.fn(),
    removeAllMessagesExceptFirst: jest.fn(),
    scrollToBottom: jest.fn(),
    addPrologue: jest.fn(),
  }),
}));

jest.mock('react-router', () => ({
  useParams: () => ({}),
  useSearchParams: () => [new URLSearchParams(), jest.fn()],
}));

jest.mock('../hooks/use-get-begin-query', () => ({
  useIsTaskMode: () => false,
  useSelectBeginNodeDataInputs: () => [],
}));

const messageFrame = (sessionId: string, content: string) => ({
  event: MessageEventType.Message,
  data: { content, session_id: sessionId },
  message_id: 'message-1',
  session_id: sessionId,
});

const renderSendAgentMessage = (activeSessionId: string | undefined) =>
  renderHook(
    (props: { activeSessionId: string | undefined }) =>
      useSendAgentMessage({ activeSessionId: props.activeSessionId }),
    { initialProps: { activeSessionId } },
  );

describe('useSendAgentMessage session-scoped stream gating', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    mockAnswerList = [];
    mockDone = true;
  });

  it('does not apply frames whose session_id differs from activeSessionId', () => {
    const { rerender } = renderSendAgentMessage('session-b');
    mockAnswerList = [messageFrame('session-a', 'hello')];
    rerender({ activeSessionId: 'session-b' });
    expect(mockAddNewestOneAnswer).not.toHaveBeenCalled();
  });

  it('applies frames whose session_id matches activeSessionId', () => {
    const { rerender } = renderSendAgentMessage('session-a');
    mockAnswerList = [messageFrame('session-a', 'hello')];
    rerender({ activeSessionId: 'session-a' });
    expect(mockAddNewestOneAnswer).toHaveBeenCalledTimes(1);
    expect(mockAddNewestOneAnswer).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'message-1', answer: 'hello' }),
    );
  });

  it('keeps applying frames that carry no session id', () => {
    const { rerender } = renderSendAgentMessage('');
    mockAnswerList = [
      {
        event: MessageEventType.Message,
        data: { content: 'legacy frame' },
        message_id: 'message-2',
      },
    ];
    rerender({ activeSessionId: '' });
    expect(mockAddNewestOneAnswer).toHaveBeenCalledTimes(1);
    expect(mockAddNewestOneAnswer).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'message-2', answer: 'legacy frame' }),
    );
  });

  it('replays the streamed answer when switching back to the stream session', () => {
    const { rerender } = renderSendAgentMessage('session-b');
    mockAnswerList = [messageFrame('session-a', 'hello')];
    rerender({ activeSessionId: 'session-b' });
    expect(mockAddNewestOneAnswer).not.toHaveBeenCalled();

    // A -> B -> A: the accumulated answer is re-applied without a new frame.
    rerender({ activeSessionId: 'session-a' });
    expect(mockAddNewestOneAnswer).toHaveBeenCalledTimes(1);
  });

  it('re-applies the streamed answer after external hydration replaced the list', async () => {
    const { result, rerender } = renderSendAgentMessage('session-a');
    mockAnswerList = [messageFrame('session-a', 'hello')];
    rerender({ activeSessionId: 'session-a' });
    expect(mockAddNewestOneAnswer).toHaveBeenCalledTimes(1);

    // SessionChat hydrates persisted messages and asks for a re-apply.
    await act(async () => {
      result.current.reapplyStreamedAnswer();
    });
    expect(mockAddNewestOneAnswer).toHaveBeenCalledTimes(2);
  });

  it('still applies frames when no activeSessionId is provided', () => {
    const { rerender } = renderSendAgentMessage(undefined);
    mockAnswerList = [messageFrame('session-a', 'hello')];
    rerender({ activeSessionId: undefined });
    expect(mockAddNewestOneAnswer).toHaveBeenCalledTimes(1);
  });

  it.each(['stop', 'finish'])(
    'removes only attachments sent by the turn on %s',
    async (action) => {
      const { result } = renderSendAgentMessage('session-a');
      const first = new File(['first'], 'file.txt');
      const later = new File(['second'], 'file.txt');
      act(() => {
        result.current.appendUploadResponseList([{ id: 'sent' }] as any, [
          first,
        ]);
      });
      let finish!: () => void;
      mockSend.mockReturnValueOnce(
        new Promise((resolve) => {
          finish = () =>
            resolve({ response: { ok: true, status: 200 }, data: { code: 0 } });
        }),
      );
      let pending!: Promise<unknown>;
      act(() => {
        pending = result.current.sendMessage({
          message: { id: 'sent', content: 'read file', role: MessageType.User },
          exploreSessionId: 'session-a',
        });
      });
      if (action === 'stop') act(() => result.current.stopOutputMessage());
      act(() => {
        result.current.appendUploadResponseList([{ id: 'later' }] as any, [
          later,
        ]);
      });
      await act(async () => {
        finish();
        await pending;
      });
      expect(result.current.uploadResponseList).toEqual([{ id: 'later' }]);
      expect(result.current.fileList[0]).toBe(later);
    },
  );

  it('does not restore a stopped question over a later send', async () => {
    let finish!: () => void;
    mockSend.mockReturnValueOnce(
      new Promise((resolve) => {
        finish = () => resolve(undefined);
      }),
    );
    mockSend.mockResolvedValueOnce({
      response: { ok: true, status: 200 },
      data: { code: 0 },
    });
    const { result } = renderSendAgentMessage('session-a');
    const ask = (id: string) =>
      result.current.sendMessage({
        message: { id, content: id, role: MessageType.User },
        exploreSessionId: 'session-a',
      });
    let first!: Promise<unknown>;
    act(() => {
      first = ask('stopped');
    });
    act(() => result.current.stopOutputMessage());
    await act(async () => {
      await ask('next');
    });
    mockSetValue.mockClear();
    mockSetDerivedMessages.mockClear();
    await act(async () => {
      finish();
      await first;
    });
    expect(mockSetValue).not.toHaveBeenCalled();
    expect(mockSetDerivedMessages).not.toHaveBeenCalled();
  });

  it('records the session a request is sent to before the first frame', async () => {
    mockSend.mockResolvedValue({
      response: { ok: true, status: 200 },
      data: { code: 0 },
    });
    const { result } = renderSendAgentMessage('session-new');
    await act(async () => {
      await result.current.sendMessage({
        message: { id: 'q1', content: 'hi', role: MessageType.User },
        exploreSessionId: 'session-new',
      });
    });
    expect(result.current.requestedSessionId).toBe('session-new');
  });

  it('sends the page-selected model and knowledge bases with the request', async () => {
    mockSend.mockResolvedValue({
      response: { ok: true, status: 200 },
      data: { code: 0 },
    });
    const { result } = renderHook(() =>
      useSendAgentMessage({ kbIds: ['kb-1'], llmId: 'qwen72b@OpenAI' }),
    );
    await act(async () => {
      await result.current.sendMessage({
        message: { id: 'q1', content: 'hi', role: MessageType.User },
        exploreSessionId: 'session-scope',
      });
    });

    expect(mockSend.mock.calls[0][0]).toMatchObject({
      kb_ids: ['kb-1'],
      llm_id: 'qwen72b@OpenAI',
    });
  });

  it('leaves the model to the canvas unless the page selected one', async () => {
    mockSend.mockResolvedValue({
      response: { ok: true, status: 200 },
      data: { code: 0 },
    });
    const { result } = renderHook(() =>
      useSendAgentMessage({ kbIds: [], llmId: '' }),
    );
    await act(async () => {
      await result.current.sendMessage({
        message: { id: 'q1', content: 'hi', role: MessageType.User },
        exploreSessionId: 'session-default',
      });
    });

    const body = mockSend.mock.calls[0][0];
    expect(body).not.toHaveProperty('kb_ids');
    expect(body).not.toHaveProperty('llm_id');
  });
});

describe('useSendAgentMessage request key', () => {
  const answered = {
    response: { ok: true, status: 200 },
    data: { code: 0 },
  };
  const question = (id: string, content: string) => ({
    message: { id, content, role: MessageType.User },
    exploreSessionId: 'session-a',
  });

  // A send whose connection dropped before anything was answered.
  const sendAndLoseTheConnection = async (result: any) => {
    mockSend.mockResolvedValueOnce(undefined);
    await act(async () => {
      await result.current.sendMessage(question('q1', 'the question'));
    });
  };

  beforeEach(() => {
    jest.clearAllMocks();
    mockAnswerList = [];
    mockDone = true;
    mockInputValue = '';
    mockSend.mockResolvedValue(answered);
  });

  it('names a request with the id of the question that asked it', async () => {
    const { result } = renderSendAgentMessage('session-a');
    await act(async () => {
      await result.current.sendMessage(question('q1', 'hi'));
    });
    expect(mockSend.mock.calls[0][0].request_key).toBe('q1');
  });

  it('keeps the key of a body only when one is given', () => {
    expect(buildRequestBody('the question', 'q1').id).toBe('q1');
    const made = buildRequestBody('the question').id;
    expect(made).not.toBe('q1');
    expect(made).toMatch(/^[0-9a-f-]{36}$/);
  });

  it('sends the same question again under the key of the send that failed', async () => {
    const { result, rerender } = renderSendAgentMessage('session-a');
    await sendAndLoseTheConnection(result);
    mockInputValue = ' the question ';
    rerender({ activeSessionId: 'session-a' });
    await act(async () => {
      result.current.handlePressEnter({ exploreSessionId: 'session-a' });
    });
    expect(mockSend.mock.calls[1][0]).toMatchObject({
      query: 'the question',
      request_key: 'q1',
    });
  });

  // A first send of a conversation: it names no session, and the server
  // opens one. Its frames are the first the client hears of it.
  const firstQuestion = {
    message: { id: 'q1', content: 'the question', role: MessageType.User },
  };
  const openAndLoseTheConnection = async (result: any) => {
    mockSend.mockImplementationOnce(async () => {
      mockHearFrame?.(messageFrame('session-opened', 'half an ans'));
      return undefined;
    });
    await act(async () => {
      await result.current.sendMessage(firstQuestion);
    });
  };

  it('keeps the key of a first send that named no session and heard no frame', async () => {
    const { result, rerender } = renderSendAgentMessage(undefined);
    mockSend.mockResolvedValueOnce(undefined);
    await act(async () => {
      await result.current.sendMessage(firstQuestion);
    });
    mockInputValue = 'the question';
    rerender({ activeSessionId: undefined });
    await act(async () => {
      result.current.handlePressEnter();
    });
    expect(mockSend.mock.calls[1][0]).toMatchObject({
      query: 'the question',
      request_key: 'q1',
    });
    expect(mockSend.mock.calls[1][0].session_id).toBeFalsy();
  });

  it('keeps the key of a first send whose frames said which session it opened', async () => {
    const { result, rerender } = renderSendAgentMessage(undefined);
    await openAndLoseTheConnection(result);
    // The frames made the session the send opened the one later sends go to.
    mockAnswerList = [messageFrame('session-opened', 'half an ans')];
    mockInputValue = 'the question';
    rerender({ activeSessionId: undefined });
    rerender({ activeSessionId: undefined });
    await act(async () => {
      result.current.handlePressEnter();
    });
    expect(mockSend.mock.calls[1][0]).toMatchObject({
      session_id: 'session-opened',
      query: 'the question',
      request_key: 'q1',
    });
  });

  it('gives the question back to the session a failed first send opened when the page shows it', async () => {
    const { result } = renderHook(() =>
      useSendAgentMessage({ activeSessionId: 'session-opened' }),
    );
    await openAndLoseTheConnection(result);
    expect(mockSetValue).toHaveBeenCalledTimes(1);
    const [restore] = mockSetValue.mock.calls[0];
    expect(restore('')).toBe('the question');
  });

  it('names the session a failed first send opened to the page when the user is elsewhere', async () => {
    const onForeignFailure = jest.fn();
    const { result } = renderHook(() =>
      useSendAgentMessage({ activeSessionId: 'session-b', onForeignFailure }),
    );
    await openAndLoseTheConnection(result);
    expect(onForeignFailure).toHaveBeenCalledWith(
      'session-opened',
      'the question',
    );
  });

  it('lends the session an earlier stream said to no send that heard no frame', async () => {
    const onForeignFailure = jest.fn();
    const { result } = renderHook(() =>
      useSendAgentMessage({ activeSessionId: 'session-b', onForeignFailure }),
    );
    await openAndLoseTheConnection(result);
    mockSend.mockResolvedValueOnce(undefined);
    await act(async () => {
      await result.current.sendMessage({
        message: {
          id: 'q2',
          content: 'another question',
          role: MessageType.User,
        },
      });
    });
    expect(onForeignFailure).toHaveBeenCalledTimes(1);
    expect(mockSend.mock.calls[1][0].session_id).toBeFalsy();
  });

  it.each([
    [403, 403],
    [200, 401],
    [200, 404],
    [200, 102],
  ])(
    'drops the shared session and key on HTTP %d code %d',
    async (status, code) => {
      const onSharedUnavailable = jest.fn();
      const { result, rerender } = renderHook(() =>
        useSendAgentMessage({
          isShared: true,
          onSharedUnavailable,
          url: '/api/v1/agentbots/one/completions',
        }),
      );
      mockSend.mockImplementationOnce(async () => {
        mockHearFrame?.(messageFrame('session-opened', 'partial'));
        return answered;
      });
      await act(async () => {
        await result.current.sendMessage(firstQuestion);
      });
      mockSend.mockResolvedValueOnce({
        response: { status },
        data: {
          code,
          message: code === 102 ? 'agent: not found or access denied' : 'Unavailable',
        },
      });
      await act(async () => {
        await result.current.sendMessage(firstQuestion);
      });
      expect(onSharedUnavailable).toHaveBeenCalledTimes(1);
      expect(mockSend.mock.calls[1][0].session_id).toBe('session-opened');
      mockInputValue = 'the question';
      rerender();
      await act(async () => {
        result.current.handlePressEnter();
      });
      expect(mockSend.mock.calls[2][0].session_id).toBeFalsy();
      expect(mockSend.mock.calls[2][0].request_key).not.toBe('q1');
    },
  );

  it('does not clear a shared session for an ordinary legacy data error', async () => {
    const onSharedUnavailable = jest.fn();
    const { result } = renderHook(() =>
      useSendAgentMessage({
        isShared: true,
        onSharedUnavailable,
        url: '/api/v1/agentbots/one/completions',
      }),
    );
    mockSend.mockImplementationOnce(async () => {
      mockHearFrame?.(messageFrame('session-opened', 'partial'));
      return answered;
    });
    await act(async () => {
      await result.current.sendMessage(firstQuestion);
    });
    mockSend.mockResolvedValueOnce({
      response: { status: 200 },
      data: { code: 102, message: 'Invalid question' },
    });
    await act(async () => {
      await result.current.sendMessage(firstQuestion);
    });
    expect(onSharedUnavailable).not.toHaveBeenCalled();
    await act(async () => {
      await result.current.sendMessage(firstQuestion);
    });
    expect(mockSend.mock.calls[2][0].session_id).toBe('session-opened');
  });

  it('does not replay the previous attachment after the user removes it', async () => {
    const { result, rerender } = renderSendAgentMessage('session-a');
    const file = new File(['text'], 'brief.txt');
    act(() => {
      result.current.appendUploadResponseList([{ id: 'file-a' }] as any, [
        file,
      ]);
    });
    await sendAndLoseTheConnection(result);
    expect(mockSend.mock.calls[0][0].files).toHaveLength(1);
    act(() => {
      result.current.removeFile(file);
    });
    mockInputValue = 'the question';
    rerender({ activeSessionId: 'session-a' });
    await act(async () => {
      result.current.handlePressEnter({ exploreSessionId: 'session-a' });
    });
    expect(mockSend.mock.calls[1][0].request_key).not.toBe('q1');
    expect(mockSend.mock.calls[1][0].files).toEqual([]);
  });

  it('gives another question a key of its own', async () => {
    const { result, rerender } = renderSendAgentMessage('session-a');
    await sendAndLoseTheConnection(result);
    mockInputValue = 'another question';
    rerender({ activeSessionId: 'session-a' });
    await act(async () => {
      result.current.handlePressEnter({ exploreSessionId: 'session-a' });
    });
    expect(mockSend.mock.calls[1][0].request_key).not.toBe('q1');
  });

  it('does not lend the key to the same question sent to another session', async () => {
    const { result, rerender } = renderSendAgentMessage('session-a');
    await sendAndLoseTheConnection(result);
    mockInputValue = 'the question';
    rerender({ activeSessionId: 'session-a' });
    await act(async () => {
      result.current.handlePressEnter({ exploreSessionId: 'session-b' });
    });
    expect(mockSend.mock.calls[1][0].request_key).not.toBe('q1');
  });

  // A message built without an id names no turn. Its failed send still hands
  // the question back, but there is no key to send it again under: the next
  // sending is an asking of its own, named with a key made for it, never an
  // empty one.
  it('gives the same question a key of its own when the send that failed carried none', async () => {
    const { result, rerender } = renderSendAgentMessage('session-a');
    mockSend.mockResolvedValueOnce(undefined);
    await act(async () => {
      await result.current.sendMessage({
        message: { content: 'the question', role: MessageType.User },
        exploreSessionId: 'session-a',
      });
    });
    // The question is handed back as for any failed send.
    expect(mockSetValue).toHaveBeenCalledTimes(1);
    mockInputValue = 'the question';
    rerender({ activeSessionId: 'session-a' });
    await act(async () => {
      result.current.handlePressEnter({ exploreSessionId: 'session-a' });
    });
    expect(mockSend.mock.calls[1][0]).toMatchObject({ query: 'the question' });
    expect(mockSend.mock.calls[1][0].request_key).toMatch(/^[0-9a-f-]{36}$/);
  });

  it('forgets the key once a send is answered', async () => {
    const { result, rerender } = renderSendAgentMessage('session-a');
    await sendAndLoseTheConnection(result);
    await act(async () => {
      await result.current.sendMessage(question('q2', 'something else'));
    });
    mockInputValue = 'the question';
    rerender({ activeSessionId: 'session-a' });
    await act(async () => {
      result.current.handlePressEnter({ exploreSessionId: 'session-a' });
    });
    expect(mockSend.mock.calls[2][0].request_key).not.toBe('q1');
  });

  it('forgets the key when the session is reset', async () => {
    const { result, rerender } = renderSendAgentMessage('session-a');
    await sendAndLoseTheConnection(result);
    await act(async () => {
      result.current.resetSession();
    });
    mockInputValue = 'the question';
    rerender({ activeSessionId: 'session-a' });
    await act(async () => {
      result.current.handlePressEnter({ exploreSessionId: 'session-a' });
    });
    expect(mockSend.mock.calls[1][0].request_key).not.toBe('q1');
  });
});

describe('useSendAgentMessage continues an unanswered question', () => {
  const answered = {
    response: { ok: true, status: 200 },
    data: { code: 0 },
  };
  // What the history of a conversation ends with once the page was reloaded
  // or the user signed in again: the question, under the key it was sent
  // with, and no answer. Nothing of the send that failed is in the browser.
  const key = '4f0c9d2e-8b17-4a6e-9f3d-2c5b7a8e1d90';
  const unanswered = {
    id: key,
    content: 'the question',
    role: MessageType.User,
  };

  // Opens the conversation again on its unanswered question.
  const reopen = () => {
    mockDerivedMessages = [unanswered];
    return renderSendAgentMessage('session-a');
  };

  // Sends what the input holds to the conversation.
  const sendFromInput = async (
    view: { result: any; rerender: any },
    text: string,
    exploreSessionId = 'session-a',
  ) => {
    mockInputValue = text;
    view.rerender({ activeSessionId: 'session-a' });
    await act(async () => {
      await view.result.current.handlePressEnter({ exploreSessionId });
    });
  };

  beforeEach(() => {
    jest.clearAllMocks();
    mockAnswerList = [];
    mockDone = true;
    mockInputValue = '';
    mockDerivedMessages = [];
    mockSend.mockResolvedValue(answered);
  });

  it('clears only the failed answer on retry and restores its status on another failed end', async () => {
    const failed = { id: key, role: MessageType.Assistant, content: 'incomplete', status: 'failed' };
    mockDerivedMessages = [unanswered, failed];
    const { result } = renderSendAgentMessage('session-a');
    mockSend.mockImplementationOnce(async () => {
      mockHearFrame?.({ session_id: 'session-a', event: 'message_end', message_id: key, data: { status: 'failed' } });
      return undefined;
    });
    await act(async () => {
      result.current.resumeQuestion(unanswered);
    });
    const updates = mockSetDerivedMessages.mock.calls.map(([change]) => change);
    expect(updates).toHaveLength(2);
    expect(updates[0](mockDerivedMessages)).toEqual([unanswered]);
    expect(updates[1]([unanswered, { ...failed, status: undefined }])).toEqual([
      unanswered, expect.objectContaining({ id: key, role: MessageType.Assistant, status: 'failed' }),
    ]);
    const elsewhere = [{ ...unanswered, id: 'other' }];
    expect(updates[1](elsewhere)).toEqual(elsewhere);
    expect(mockSetValue).not.toHaveBeenCalled();
  });

  it('sends the same question again under the key the conversation kept for it', async () => {
    const view = reopen();
    await sendFromInput(view, ' the question ');

    expect(mockSend).toHaveBeenCalledTimes(1);
    expect(mockSend.mock.calls[0][0]).toMatchObject({
      query: 'the question',
      request_key: key,
      session_id: 'session-a',
    });
    // The question is already the last message of the conversation.
    expect(mockAddNewestOneQuestion).not.toHaveBeenCalled();
  });

  it('continues, where it stands, the question the page says the conversation ends with', async () => {
    const { result } = reopen();
    let continued: boolean | undefined;
    await act(async () => {
      continued = result.current.resumeQuestion(unanswered);
    });

    expect(continued).toBe(true);
    expect(mockSend).toHaveBeenCalledTimes(1);
    expect(mockSend.mock.calls[0][0]).toMatchObject({
      query: 'the question',
      request_key: key,
      session_id: 'session-a',
    });
    expect(mockAddNewestOneQuestion).not.toHaveBeenCalled();
    // Nothing was typed, so the input is left as it is.
    expect(mockSetValue).not.toHaveBeenCalled();
  });

  it('gives another question a key of its own, and asks it anew', async () => {
    const view = reopen();
    await sendFromInput(view, 'another question');

    expect(mockSend.mock.calls[0][0]).toMatchObject({
      query: 'another question',
    });
    expect(mockSend.mock.calls[0][0].request_key).not.toBe(key);
    expect(mockAddNewestOneQuestion).toHaveBeenCalledTimes(1);
  });

  it('does not lend the key to the same question sent to another conversation', async () => {
    const view = reopen();
    await sendFromInput(view, 'the question', 'session-b');

    expect(mockSend.mock.calls[0][0]).toMatchObject({
      session_id: 'session-b',
      query: 'the question',
    });
    expect(mockSend.mock.calls[0][0].request_key).not.toBe(key);
    expect(mockAddNewestOneQuestion).toHaveBeenCalledTimes(1);
  });

  // Sent again under an id of another kind, the server would know no turn by
  // it: the question would be a new asking, and its document a second one.
  it('asks anew, under a key of its own, a question whose id is no key', async () => {
    mockDerivedMessages = [{ ...unanswered, id: 'has spaces in it' }];
    const view = renderSendAgentMessage('session-a');
    await sendFromInput(view, 'the question');

    expect(mockSend.mock.calls[0][0].request_key).toMatch(/^[0-9a-f-]{36}$/);
    expect(mockAddNewestOneQuestion).toHaveBeenCalledTimes(1);
  });

  it('asks nothing while a stream is in flight', async () => {
    const view = reopen();
    mockDone = false;
    view.rerender({ activeSessionId: 'session-a' });
    let continued: boolean | undefined;
    await act(async () => {
      continued = view.result.current.resumeQuestion(unanswered);
    });

    expect(continued).toBe(false);
    expect(
      view.result.current.handlePressEnter({ exploreSessionId: 'session-a' }),
    ).toBe(false);
    expect(mockSend).not.toHaveBeenCalled();
  });

  it('asks nothing of a conversation while none is shown', () => {
    const { result } = renderHook(() => useSendAgentMessage({}));

    expect(result.current.resumeQuestion(unanswered)).toBe(false);
    expect(mockSend).not.toHaveBeenCalled();
  });

  it('keeps the question in the conversation, and its key, when the continuation fails', async () => {
    const { result, rerender } = reopen();
    mockSend.mockResolvedValueOnce(undefined);
    await act(async () => {
      result.current.resumeQuestion(unanswered);
    });

    // The question was the conversation's before, and is not taken from it;
    // nothing is typed into the input for it.
    expect(mockSetDerivedMessages).not.toHaveBeenCalled();
    expect(mockSetValue).not.toHaveBeenCalled();
    expect(mockAddNewestOneQuestion).not.toHaveBeenCalled();

    // Sent again as it was, the question keeps the key it was continued under.
    mockInputValue = 'the question';
    rerender({ activeSessionId: 'session-a' });
    await act(async () => {
      result.current.handlePressEnter({ exploreSessionId: 'session-a' });
    });
    expect(mockSend.mock.calls[1][0]).toMatchObject({
      query: 'the question',
      request_key: key,
    });
    expect(mockAddNewestOneQuestion).toHaveBeenCalledTimes(1);
  });

  it('keeps nothing of the question in the browser', async () => {
    const { result } = reopen();
    mockSend.mockResolvedValueOnce(undefined);
    await act(async () => {
      await result.current.sendMessage({
        message: unanswered,
        exploreSessionId: 'session-a',
      });
    });
    await act(async () => {
      result.current.resumeQuestion(unanswered);
    });

    expect(mockSend).toHaveBeenCalledTimes(2);
    const stored = [window.localStorage, window.sessionStorage]
      .map((storage) => JSON.stringify({ ...storage }))
      .join();
    expect(stored).not.toContain('the question');
    expect(stored).not.toContain(key);
  });

  // A question continued was not typed in the conversation's input: when the
  // user is elsewhere as it settles, no draft is cleared for it, and on a
  // failure it is not handed back, for it is that conversation's last message.
  it('leaves the drafts of a conversation alone when a continued question settles elsewhere', async () => {
    const onForeignSettled = jest.fn();
    const onForeignFailure = jest.fn();
    const { result, rerender } = renderHook(
      (props: { activeSessionId: string }) =>
        useSendAgentMessage({
          activeSessionId: props.activeSessionId,
          onForeignSettled,
          onForeignFailure,
        }),
      { initialProps: { activeSessionId: 'session-a' } },
    );
    let finish: (value: unknown) => void = () => {};
    const hold = () =>
      new Promise((resolve) => {
        finish = resolve;
      });

    mockSend.mockImplementationOnce(hold);
    await act(async () => {
      result.current.resumeQuestion(unanswered);
    });
    rerender({ activeSessionId: 'session-b' });
    await act(async () => {
      finish(answered);
    });
    expect(onForeignSettled).not.toHaveBeenCalled();

    // Back on that conversation, and away again before this one settles.
    rerender({ activeSessionId: 'session-a' });
    mockSend.mockImplementationOnce(hold);
    await act(async () => {
      result.current.resumeQuestion(unanswered);
    });
    rerender({ activeSessionId: 'session-b' });
    await act(async () => {
      finish(undefined);
    });
    expect(onForeignFailure).not.toHaveBeenCalled();
    expect(mockSetValue).not.toHaveBeenCalled();
    expect(mockSetDerivedMessages).not.toHaveBeenCalled();
  });

  // What is attached in the input is meant for what is typed there: a
  // question continued from where it stands takes nothing of it, and clears
  // nothing of it, whether the continuation fails or goes well.
  it('takes nothing from the input, and clears nothing of it', async () => {
    const { result } = reopen();
    const attached = [{ id: 'upload-1', name: 'plan.docx' }];
    act(() => {
      result.current.appendUploadResponseList(attached as any, [
        new File(['plan'], 'plan.docx'),
      ]);
    });

    mockSend.mockResolvedValueOnce(undefined);
    await act(async () => {
      result.current.resumeQuestion(unanswered);
    });
    expect(mockSend.mock.calls[0][0].files).toEqual([]);
    expect(result.current.uploadResponseList.map((x: any) => x.id)).toEqual([
      'upload-1',
    ]);

    await act(async () => {
      result.current.resumeQuestion(unanswered);
    });
    expect(mockSend.mock.calls[1][0].files).toEqual([]);
    expect(result.current.uploadResponseList.map((x: any) => x.id)).toEqual([
      'upload-1',
    ]);
  });

  // A new attachment changes the request. The previous turn may already
  // have been answered with the original files by the time this is sent.
  it('sends what is attached in the input when the question is typed again', async () => {
    const view = reopen();
    act(() => {
      view.result.current.appendUploadResponseList(
        [{ id: 'upload-1', name: 'plan.docx' }] as any,
        [new File(['plan'], 'plan.docx')],
      );
    });
    await sendFromInput(view, 'the question');

    expect(mockSend.mock.calls[0][0]).toMatchObject({
      request_key: expect.stringMatching(/^[0-9a-f-]{36}$/),
      files: [{ id: 'upload-1', name: 'plan.docx' }],
    });
    expect(mockSend.mock.calls[0][0].request_key).not.toBe(key);
  });
});

describe('findMessageFromList memory errors', () => {
  it.each([
    [
      MessageEventType.NodeFinished,
      { outputs: { memory_error: 'failed' } },
      'failed',
    ],
    [
      MessageEventType.Message,
      { content: 'hello', memory_error: 'failed' },
      'failed',
    ],
    [MessageEventType.Message, { content: 'hello' }, undefined],
  ])('extracts memory_error from %s with data %j', (event, data, expected) => {
    mockAnswerList = [{ ...messageFrame('session-a', 'hello'), event, data }];
    expect(findMessageFromList(mockAnswerList).memory_error).toBe(expected);
  });
});

describe('findMessageFromList file metadata', () => {
  it('keeps message downloads when the final output is empty', () => {
    const deck = { doc_id: 'deck-1', filename: 'report.pptx' };
    expect(
      findMessageFromList([
        { event: 'message_end', data: { downloads: [deck] } },
        { event: 'workflow_finished', data: { outputs: { downloads: [] } } },
      ] as any).downloads,
    ).toEqual([deck]);
  });

  it('keeps one entry per file across stream frames and preserves namesakes', () => {
    const deck = { doc_id: 'deck-1', filename: 'report.pptx' };
    const next = { ...deck, doc_id: 'deck-2' };
    const events = [
      { event: 'message_end', data: { downloads: [deck, next] } },
      { event: 'workflow_finished', data: { outputs: { downloads: [deck, deck] } } },
    ] as any;
    expect(findMessageFromList(events).downloads).toEqual([deck, next]);
  });

  it('does not attach a ghost file to plain text', () => {
    const events = [
      { event: 'message', data: { content: 'Hello' } },
      { event: 'message_end', data: { attachment: {} } },
      { event: 'workflow_finished', data: { outputs: {} } },
    ] as any;
    expect(findMessageFromList(events).attachment).toBeUndefined();
  });

  it('retains a valid message-end attachment even if workflow metadata is empty', () => {
    const real = {
      doc_id: 'document-1',
      file_name: 'report.docx',
      format: 'docx',
    };
    const events = [
      { event: 'message_end', data: { attachment: real } },
      { event: 'workflow_finished', data: { outputs: { attachment: {} } } },
    ] as any;
    expect(findMessageFromList(events).attachment).toEqual(real);
  });
});

describe('chat upload queue', () => {
  it('keeps a flat send list and removes only the file object selected, even for the same name', () => {
    const first = new File(['remove'], 'same.txt');
    const second = new File(['keep'], 'same.txt');
    const { result } = renderHook(() => useSetUploadResponseData());
    act(() => {
      result.current.appendUploadResponseList(
        [
          { id: 'remove-id', name: 'same.txt' },
          { id: 'keep-id', name: 'same.txt' },
        ] as any,
        [first, second],
      );
    });
    expect(result.current.uploadResponseList.map((x) => x.id)).toEqual([
      'remove-id',
      'keep-id',
    ]);
    act(() => {
      result.current.removeFile(first);
    });
    expect(result.current.uploadResponseList.map((x) => x.id)).toEqual([
      'keep-id',
    ]);
    expect(result.current.fileList).toEqual([second]);
  });

  it('does not send an incomplete or malformed batch', () => {
    const first = new File(['x'], 'first.txt');
    const second = new File(['y'], 'second.txt');
    const { result } = renderHook(() => useSetUploadResponseData());
    act(() => {
      result.current.appendUploadResponseList([{ id: 'first' }] as any, [
        first,
        second,
      ]);
      result.current.appendUploadResponseList([{ id: '' }] as any, [first]);
    });
    expect(result.current.uploadResponseList).toEqual([]);
    expect(result.current.fileList).toEqual([]);
  });
});
