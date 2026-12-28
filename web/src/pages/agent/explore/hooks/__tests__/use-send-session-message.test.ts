import { act, renderHook } from '@testing-library/react';
import { MessageType } from '@/constants/chat';
import { MessageEventType } from '@/hooks/use-send-message';
import { ReadableStream, TextDecoderStream } from 'node:stream/web';
import { useSendSessionMessage } from '../use-send-session-message';

// jsdom has no web streams beyond the TransformStream the setup provides.
Object.assign(globalThis, { TextDecoderStream });

const mockUseExploreUrlParams = jest.fn();

jest.mock('react-router', () => ({
  useParams: () => ({ id: 'canvas-home' }),
  useSearchParams: () => [new URLSearchParams(), jest.fn()],
}));

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('@/components/ui/message', () => ({
  __esModule: true,
  default: { error: jest.fn(), warning: jest.fn() },
}));

jest.mock('@/locales/config', () => ({
  __esModule: true,
  default: { t: (key: string) => key },
}));

const mockCreateSession = jest.fn();
let mockCanvas: unknown;
jest.mock('@/hooks/use-agent-request', () => ({
  useFetchAgent: () => ({ data: mockCanvas }),
  useCreateAgentSession: () => ({ createAgentSession: mockCreateSession }),
}));

jest.mock('@/pages/agent/hooks/use-get-begin-query', () => ({
  useIsTaskMode: () => false,
  useSelectBeginNodeDataInputs: () => [],
}));

jest.mock('../use-explore-url-params', () => ({
  useExploreUrlParams: () => mockUseExploreUrlParams(),
}));

type AnswerStream = { push(frame: string): void; close(): void };
const useTestSession = () => useSendSessionMessage();
type SessionHook = { current: ReturnType<typeof useTestSession> };

// One answer stream per request, in the order the requests were sent.
const streams: AnswerStream[] = [];

// Aborting a request fails its body, as it does in a browser.
const mockFetch = jest.fn((_url: string, init?: RequestInit) => {
  const encoder = new TextEncoder();
  let push: AnswerStream['push'] = () => {
    throw new Error('The answer stream did not open');
  };
  let close = () => {};
  const body = new ReadableStream<Uint8Array>({
    start(controller) {
      close = () => controller.close();
      push = (frame) => controller.enqueue(encoder.encode(frame));
      init?.signal?.addEventListener('abort', () => {
        controller.error(new DOMException('Aborted', 'AbortError'));
      });
    },
  });
  streams.push({ push: (frame) => push(frame), close: () => close() });
  // A stream body is not JSON: reading it as a whole fails.
  const json = () => Promise.reject(new SyntaxError('Unexpected token d'));
  const response = {
    ok: true,
    status: 200,
    statusText: 'OK',
    body,
    clone: () => ({ json }),
  };
  return Promise.resolve(response as unknown as Response);
});

function frame(sessionId: string, messageId: string, content: string) {
  const data = JSON.stringify({
    event: MessageEventType.Message,
    message_id: messageId,
    session_id: sessionId,
    created_at: 1,
    task_id: 'task-1',
    data: { content },
  });
  return `data: ${data}\n\n`;
}

const pause = (ms: number) =>
  new Promise<void>((resolve) => setTimeout(resolve, ms));

// The session the latest request was sent to and the id its answer has.
const latestRequest = () => {
  const request = mockFetch.mock.calls.at(-1)?.[1];
  const { session_id } = JSON.parse(request?.body as string);
  return { sessionId: session_id, messageId: `message-${streams.length}` };
};

// Types a question and sends it, as pressing Enter does.
async function ask(hook: SessionHook, question: string) {
  act(() => {
    hook.current.setValue(question);
  });
  await act(async () => {
    await hook.current.handlePressEnter();
    // The request is out and its answer stream is open.
    await pause(0);
  });
}

// Clicking Stop; the abort and what follows it settle in microtasks.
async function stop(hook: SessionHook) {
  await act(async () => {
    hook.current.stopOutputMessage();
    await pause(0);
  });
}

// The server says this much more of the answer to the latest request.
async function answerWith(content: string) {
  const { sessionId, messageId } = latestRequest();
  await act(async () => {
    streams.at(-1)?.push(frame(sessionId, messageId, content));
    await pause(0);
  });
}

// Selecting a conversation in the list changes the one the page shows.
function showConversation(view: { rerender: () => void }, sessionId: string) {
  mockUseExploreUrlParams.mockReturnValue({
    sessionId,
    isNew: 'false',
    setSessionId: jest.fn(),
  });
  view.rerender();
}

const questions = (hook: SessionHook) =>
  hook.current.derivedMessages
    .filter((message) => message.role === MessageType.User)
    .map((message) => message.content);

const answers = (hook: SessionHook) =>
  hook.current.derivedMessages
    .filter((message) => message.role === MessageType.Assistant)
    .map((message) => message.content);

// A question and its answer, which the backend files under the same id.
const savedMessages = [
  { id: 'message-saved', role: MessageType.User, content: '之前的问题' },
  { id: 'message-saved', role: MessageType.Assistant, content: '之前的回答' },
];

describe('useSendSessionMessage Stop and the next question', () => {
  beforeEach(() => {
    mockCanvas = undefined;
    streams.length = 0;
    mockFetch.mockClear();
    mockUseExploreUrlParams.mockReset();
    mockUseExploreUrlParams.mockReturnValue({
      sessionId: 'session-1',
      isNew: 'false',
      setSessionId: jest.fn(),
    });
    Object.assign(globalThis, { fetch: mockFetch });
    // The hook narrates every frame and every abort to the console.
    jest.spyOn(console, 'log').mockImplementation(() => {});
  });

  afterEach(() => {
    jest.restoreAllMocks();
  });

  it('associates a first send with precisely the created session', async () => {
    const setSessionId = jest.fn();
    const created = jest.fn();
    mockUseExploreUrlParams.mockReturnValue({
      sessionId: undefined,
      isNew: 'true',
      setSessionId,
    });
    mockCreateSession.mockResolvedValueOnce({ id: 'fresh' });
    const { result } = renderHook(useTestSession);
    act(() => result.current.setValue('first question'));
    await act(async () => {
      await result.current.handlePressEnter(created);
    });
    expect(created).toHaveBeenCalledWith('fresh');
    expect(setSessionId).toHaveBeenCalledWith('fresh', false);
    expect(latestRequest().sessionId).toBe('fresh');
  });

  it('drops pending creation on account or team change', async () => {
    const setSessionId = jest.fn();
    mockUseExploreUrlParams.mockReturnValue({
      sessionId: undefined,
      isNew: 'true',
      setSessionId,
    });
    let finish!: () => void;
    mockCreateSession.mockReturnValueOnce(
      new Promise((resolve) => {
        finish = () => resolve({ id: 'old-owner' });
      }),
    );
    const { result, rerender } = renderHook(
      (draftOwner: string) => useSendSessionMessage(undefined, { draftOwner }),
      { initialProps: 'account-a/team-a' },
    );
    act(() => result.current.setValue('old team question'));
    let pending!: Promise<boolean>;
    act(() => {
      pending = result.current.handlePressEnter();
    });
    rerender('account-a/team-b');
    await act(async () => {
      finish();
      await pending;
    });
    expect(setSessionId).not.toHaveBeenCalled();
    expect(mockFetch).not.toHaveBeenCalled();
  });

  it('does not navigate or send when creation outlives the selected conversation', async () => {
    const setSessionId = jest.fn();
    mockUseExploreUrlParams.mockReturnValue({
      sessionId: undefined,
      isNew: 'true',
      setSessionId,
    });
    let finish!: () => void;
    mockCreateSession.mockReturnValueOnce(
      new Promise((resolve) => {
        finish = () => resolve({ id: 'created' });
      }),
    );
    const { result, rerender } = renderHook(useTestSession);
    act(() => result.current.setValue('old question'));
    let pending!: Promise<boolean>;
    act(() => {
      pending = result.current.handlePressEnter();
    });
    showConversation({ rerender }, 'existing');
    act(() => result.current.setValue('current draft'));
    await act(async () => {
      finish();
      await pending;
    });

    expect(setSessionId).not.toHaveBeenCalled();
    expect(mockFetch).not.toHaveBeenCalled();
    expect(result.current.value).toBe('current draft');
    expect(await pending).toBe(false);
  });

  it('keeps the preceding answer and a retryable question after HTTP failure', async () => {
    const { result } = renderHook(useTestSession);
    act(() => result.current.setDerivedMessages(savedMessages));
    mockFetch.mockResolvedValueOnce({
      ok: false,
      status: 503,
      statusText: 'Unavailable',
      clone: () => ({ json: async () => ({ message: 'Unavailable' }) }),
    } as unknown as Response);
    await ask(result, '暂时无法发送');
    expect(answers(result)).toEqual(['之前的回答']);
    expect(questions(result)).toEqual(['之前的问题']);
    expect(result.current.value).toBe('暂时无法发送');
  });

  it('recovers the input after connection failure before the first frame', async () => {
    const { result } = renderHook(useTestSession);
    mockFetch.mockRejectedValueOnce(new TypeError('offline'));
    await ask(result, '重新发送');
    expect(result.current.value).toBe('重新发送');
    expect(questions(result)).toEqual([]);
  });

  it('leaves the new session alone when an earlier request fails', async () => {
    const { result, rerender } = renderHook(useTestSession);
    let rejectRequest: (err: Error) => void = () => {};
    mockFetch.mockImplementationOnce(
      () =>
        new Promise<Response>((_, reject) => {
          rejectRequest = reject;
        }),
    );
    await ask(result, '旧问题');
    showConversation({ rerender }, 'session-2');
    act(() => {
      result.current.setValue('新草稿');
      result.current.setDerivedMessages(savedMessages);
    });
    await act(async () => {
      rejectRequest(Error('offline'));
      await pause(0);
    });
    expect(result.current.value).toBe('新草稿');
    expect(answers(result)).toEqual(['之前的回答']);
  });

  it('updates the home default without clearing the current draft', () => {
    mockCanvas = {
      home_model: { state: 'configured', reference: 'team-chat' },
    };
    const { result, rerender } = renderHook(useTestSession);
    expect(result.current.defaultLlmId).toBe('team-chat');
    act(() => result.current.setValue('保留草稿'));
    mockCanvas = { home_model: { state: 'unavailable' } };
    rerender();
    expect(result.current.defaultLlmId).toBe('');
    expect(result.current.value).toBe('保留草稿');
  });
  it.each([{}, true, { status: 'accepted' }])(
    'preserves a draft on an acknowledgement without an answer %p',
    async (data) => {
      mockFetch.mockResolvedValueOnce({
        ok: true,
        status: 200,
        headers: { get: () => 'application/json' },
        json: async () => ({ code: 0, data }),
      } as unknown as Response);
      const { result } = renderHook(useTestSession);
      await ask(result, '保留问题');
      await act(async () => {
        await pause(0);
      });
      expect(result.current.value).toBe('保留问题');
      expect(questions(result)).toEqual([]);
    },
  );

  it.each([
    ['empty', [], false],
    ['partial', [{ event: 'message', data: { content: 'half' } }], false],
    [
      'error followed by finish',
      [{ code: 503, message: 'failed' }, { event: 'workflow_finished' }],
      false,
    ],
    [
      'no content',
      [{ event: 'workflow_finished', data: { outputs: { attachment: {} } } }],
      false,
    ],
    [
      'completed',
      [
        { event: 'message', data: { content: 'ok' } },
        { event: 'workflow_finished' },
      ],
      true,
    ],
    [
      'file only',
      [
        {
          event: 'workflow_finished',
          data: {
            outputs: { attachment: { doc_id: 'doc-1', filename: 'a.docx' } },
          },
        },
      ],
      true,
    ],
    ['user input', [{ event: 'waiting_for_user', data: { inputs: {} } }], true],
    [
      'thought only',
      [
        { event: 'message', data: { start_to_think: true } },
        { event: 'message', data: { content: 'thought' } },
        { event: 'workflow_finished' },
      ],
      false,
    ],
  ] as const)(
    'settles a background turn correctly: %s',
    async (_name, events, success) => {
      const onForeignFailure = jest.fn(),
        onForeignSettled = jest.fn();
      const { result, rerender } = renderHook(() =>
        useSendSessionMessage(undefined, {
          onForeignFailure,
          onForeignSettled,
        }),
      );
      await ask(result, 'question in A');
      showConversation({ rerender }, 'session-2');
      act(() => result.current.setValue('draft in B'));
      await act(async () => {
        for (const item of events)
          streams[0].push(
            'data: ' +
              JSON.stringify({
                session_id: 'session-1',
                message_id: 'm1',
                ...item,
              }) +
              '\n\n',
          );
        streams[0].close();
        await pause(0);
      });
      expect(result.current.value).toBe('draft in B');
      if (success) {
        expect(onForeignSettled).toHaveBeenCalledWith('session-1');
        expect(onForeignFailure).not.toHaveBeenCalled();
      } else {
        expect(onForeignFailure).toHaveBeenCalledWith(
          'session-1',
          'question in A',
        );
        expect(onForeignSettled).not.toHaveBeenCalled();
      }
    },
  );

  it('ends the reply at once when stopped and keeps what was received', async () => {
    const { result } = renderHook(useTestSession);

    await ask(result, '你好');
    await answerWith('你好！');
    expect(result.current.sendLoading).toBe(true);

    await stop(result);

    expect(result.current.sendLoading).toBe(false);
    expect(answers(result)).toEqual(['你好！']);
  });

  it('gives a question sent right after Stop its own answer', async () => {
    const { result } = renderHook(useTestSession);

    await ask(result, '你好');
    await answerWith('你好！');
    await stop(result);

    await ask(result, '第二个问题');
    await answerWith('第二个');

    expect(questions(result)).toEqual(['你好', '第二个问题']);
    expect(answers(result)).toEqual(['你好！', '第二个']);

    // Outlasts the second the hook keeps an ended stream's frames for.
    await act(async () => {
      await pause(1100);
    });
    await answerWith('回答');

    expect(answers(result)).toEqual(['你好！', '第二个回答']);
  });

  it('keeps a stopped conversation out of the question asked in another one', async () => {
    const { result, rerender } = renderHook(useTestSession);

    await ask(result, '你好');
    await answerWith('你好！');
    await stop(result);

    // Opening a conversation shows the messages saved in it.
    showConversation({ rerender }, 'session-2');
    act(() => {
      result.current.setDerivedMessages(savedMessages);
    });

    await ask(result, '第二个问题');
    await answerWith('第二个');

    expect(latestRequest().sessionId).toBe('session-2');
    expect(questions(result)).toEqual(['之前的问题', '第二个问题']);
    expect(answers(result)).toEqual(['之前的回答', '第二个']);

    // Outlasts the second the hook keeps an ended stream's frames for.
    await act(async () => {
      await pause(1100);
    });
    await answerWith('回答');

    expect(answers(result)).toEqual(['之前的回答', '第二个回答']);
  });
});
