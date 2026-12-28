import { TextDecoderStream, ReadableStream } from 'node:stream/web';
import { runChatCompletionStream } from '../run-stream';
import { useChatStreamStore } from '../store';

// jsdom has no web streams beyond the TransformStream the setup provides.
Object.assign(globalThis, { TextDecoderStream, ReadableStream });

const mockRequest = jest.fn();

jest.mock('@/services/chat-completion-stream', () => ({
  ...jest.requireActual('@/services/chat-completion-stream'),
  requestChatCompletionStream: (...args: unknown[]) => mockRequest(...args),
}));

const QuotaMessage =
  'the day tokens quota for team t1 on model m1 is exceeded: 1000 of 1000 tokens used';

const ConversationId = 'conversation-1';

function streamResponse(frames: string[]) {
  const encoder = new TextEncoder();
  const body = new ReadableStream<Uint8Array>({
    start(controller) {
      frames.forEach((frame) => controller.enqueue(encoder.encode(frame)));
      controller.close();
    },
  });
  // A stream body is not JSON, so reading it as an error envelope fails.
  const json = () => Promise.reject(new SyntaxError('not JSON'));
  return { status: 200, body, clone: () => ({ json }) } as unknown as Response;
}

function errorResponse(status: number, body: unknown) {
  const json = () =>
    body === undefined
      ? Promise.reject(new SyntaxError('not JSON'))
      : Promise.resolve(body);
  return { status, body: null, clone: () => ({ json }) } as unknown as Response;
}

const RunParams = {
  conversationId: ConversationId,
  question: 'What is the quota?',
  llmSetting: { thinking: 'enabled' as const },
};

describe('runChatCompletionStream', () => {
  beforeEach(() => {
    mockRequest.mockReset();
    useChatStreamStore.setState({ sessions: {} });
  });

  afterEach(() => {
    useChatStreamStore.setState({ sessions: {} });
  });

  it('releases a stopped conversation without waiting for the network', async () => {
    let finish!: (response: Response) => void;
    mockRequest.mockReturnValueOnce(
      new Promise((resolve) => (finish = resolve)),
    );
    const pending = runChatCompletionStream(RunParams);
    const store = useChatStreamStore.getState;
    store().stopStream(ConversationId);
    const stopped = store().sessions[ConversationId];
    finish(errorResponse(503, { code: 503, message: 'late failure' }));
    const result = await pending;
    expect(stopped.isStreaming).toBe(false);
    expect(stopped.abortController).toBeUndefined();
    expect(result.aborted).toBe(true);
  });

  it('does not finish or write into a new stream after deleting the old session', async () => {
    let finish!: (response: Response) => void;
    mockRequest.mockReturnValueOnce(
      new Promise((resolve) => (finish = resolve)),
    );
    const pending = runChatCompletionStream(RunParams);
    const store = useChatStreamStore.getState;
    store().removeSessions([ConversationId]);
    const next = new AbortController();
    expect(store().beginStream(ConversationId, next)).toBe(true);
    finish(
      streamResponse(['data: {"data":{"answer":"late","final":true}}\n\n']),
    );
    const result = await pending;
    expect(store().sessions[ConversationId].messages).toEqual([]);
    expect(store().sessions[ConversationId].abortController).toBe(next);
    expect(result.aborted).toBe(true);
  });

  it('ignores an old failure after an immediate restart', async () => {
    let finish!: (response: Response) => void;
    mockRequest.mockReturnValueOnce(
      new Promise((resolve) => (finish = resolve)),
    );
    const first = runChatCompletionStream(RunParams);
    const store = useChatStreamStore.getState;
    store().stopStream(ConversationId);
    const next = new AbortController();
    expect(store().beginStream(ConversationId, next)).toBe(true);
    finish(errorResponse(503, { code: 503 }));
    expect((await first).aborted).toBe(true);
    expect(store().sessions[ConversationId].abortController).toBe(next);
    expect(store().sessions[ConversationId].isStreaming).toBe(true);
  });

  it('flushes buffered text on stop but ignores later chunks', async () => {
    const encoder = new TextEncoder();
    let push!: (answer: string) => void;
    let close!: () => void;
    const body = new ReadableStream<Uint8Array>({
      start(controller) {
        push = (answer) =>
          controller.enqueue(
            encoder.encode(
              'data: ' +
                JSON.stringify({ data: { id: 'turn', answer } }) +
                '\n\n',
            ),
          );
        close = () => controller.close();
      },
    });
    mockRequest.mockResolvedValue({ ...streamResponse([]), body });
    const clock = jest.spyOn(Date, 'now').mockReturnValue(1000);
    try {
      const store = useChatStreamStore.getState;
      const pending = runChatCompletionStream(RunParams);
      push('first');
      push(' second');
      await new Promise((resolve) => setTimeout(resolve, 0));
      const answer = () =>
        store().sessions[ConversationId].messages.at(-1)?.content;
      expect(answer()).toBe('first');
      store().stopStream(ConversationId);
      expect(answer()).toBe('first second');
      push(' late');
      close();
      expect((await pending).aborted).toBe(true);
      expect(answer()).toBe('first second');
    } finally {
      clock.mockRestore();
    }
  });

  it('counts a stream that answers as successful', async () => {
    mockRequest.mockResolvedValue(
      streamResponse(['data: {"data":{"answer":"Fine","final":true}}\n\n']),
    );

    const result = await runChatCompletionStream(RunParams);

    expect(result).toEqual({ ok: true, aborted: false, error: undefined });
    expect(mockRequest.mock.calls[0][0]).toMatchObject({
      llmSetting: { thinking: 'enabled' },
    });
  });

  it('returns the 429 frame the stream ends on, with its message', async () => {
    mockRequest.mockResolvedValue(
      streamResponse([
        'data: {"data":{"answer":"Partial "}}\n\n',
        `data: {"code":429,"message":${JSON.stringify(QuotaMessage)},"data":false,"error_code":"quota_exceeded"}\n\n`,
        'data:[DONE]\n\n',
      ]),
    );

    const result = await runChatCompletionStream(RunParams);

    expect(result).toEqual({
      ok: false,
      aborted: false,
      error: {
        code: 429,
        message: QuotaMessage,
        errorCode: 'quota_exceeded',
      },
    });
    // The refusal is not a cancellation: whatever was said still lands.
    expect(
      useChatStreamStore.getState().sessions[ConversationId],
    ).toMatchObject({ isStreaming: false, abortController: undefined });
  });

  it.each([
    [403, 'you are not allowed to use this model'],
    [503, '模型网关不可用，请稍后重试'],
  ])(
    'returns the message of a %s answered before any frame',
    async (status, message) => {
      mockRequest.mockResolvedValue(
        errorResponse(status, { code: status, message, data: null }),
      );

      const result = await runChatCompletionStream(RunParams);

      expect(result).toEqual({
        ok: false,
        aborted: false,
        error: { code: status, message, errorCode: undefined },
      });
    },
  );

  it('reports a failed request the server left unexplained', async () => {
    mockRequest.mockResolvedValue(errorResponse(502, undefined));

    const result = await runChatCompletionStream(RunParams);

    expect(result).toMatchObject({ ok: false, error: { code: 502 } });
  });
});
