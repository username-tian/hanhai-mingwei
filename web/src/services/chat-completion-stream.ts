/**
 * Chat completion SSE streaming.
 *
 * NOTE on the network layering convention (see web/AGENTS.md): this file
 * deliberately uses the native `fetch` API instead of the shared axios instance
 * in `@/utils/next-request`. Streaming requires access to the raw
 * `Response.body` `ReadableStream`, which axios cannot expose in the browser.
 * This mirrors the pre-existing SSE approach in `useSendMessageWithSse`
 * (`src/hooks/logic-hooks.ts`), but keeps `api.completionUrl` and the parsing
 * loop out of the hook layer.
 */
import { Authorization } from '@/constants/authorization';
import { ResponseType } from '@/interfaces/database/base';
import { IMessage, Variable } from '@/interfaces/database/chat';
import api from '@/utils/api';
import { getAuthorization } from '@/utils/authorization-util';
import { readStreamErrorFrame, StreamError } from '@/utils/server-error';
import { EventSourceParserStream } from 'eventsource-parser/stream';

export type ChatCompletionStreamParams = {
  chatId?: string;
  sessionId: string;
  question: string;
  files?: IMessage['files'];
  enableThinking?: string;
  enableInternet?: boolean;
  llmSetting?: Variable;
};

export type CompletionChunk = {
  answer?: string;
  final?: boolean;
  start_to_think?: boolean;
  end_to_think?: boolean;
  [key: string]: any;
};

/**
 * A chat's saved deep-thinking setting: "enabled", "disabled" or "default".
 * The server also stores a boolean, which older chats keep.
 */
type ThinkingSetting = Variable['thinking'] | boolean;

/**
 * The deep thinking a setting decides: "enabled", "disabled", or nothing when
 * it was left to "default". The server also stores a boolean, which older
 * chats keep.
 */
export function thinkingChoice(
  thinking?: ThinkingSetting,
): 'enabled' | 'disabled' | undefined {
  if (thinking === true || thinking === 'enabled') return 'enabled';
  if (thinking === false || thinking === 'disabled') return 'disabled';
  return undefined;
}

/**
 * The chat's LLM setting with deep thinking decided for one request. Without
 * an override it is the setting as saved, so a chat answers with its own
 * default; with one, `llm_setting.thinking` says whether the model thinks.
 */
export function withThinkingOverride(
  llmSetting: Variable | undefined,
  deepThinking?: boolean,
): Variable | undefined {
  if (deepThinking === undefined) {
    return llmSetting;
  }
  return { ...llmSetting, thinking: deepThinking ? 'enabled' : 'disabled' };
}

export function requestChatCompletionStream(
  {
    chatId,
    sessionId,
    question,
    files,
    enableThinking,
    enableInternet,
    llmSetting,
  }: ChatCompletionStreamParams,
  signal: AbortSignal,
) {
  const {
    temperature,
    top_p,
    frequency_penalty,
    presence_penalty,
    max_tokens,
    thinking,
  } = llmSetting ?? {};
  const requestThinking = thinkingChoice(thinking);

  return fetch(api.completionUrl, {
    method: 'POST',
    headers: {
      [Authorization]: getAuthorization(),
      'Content-Type': 'application/json',
    },
    body: JSON.stringify({
      chat_id: chatId,
      session_id: sessionId,
      question,
      files,
      reasoning: Number(enableThinking),
      internet: enableInternet,
      ...(temperature === undefined ? {} : { temperature }),
      ...(top_p === undefined ? {} : { top_p }),
      ...(frequency_penalty === undefined ? {} : { frequency_penalty }),
      ...(presence_penalty === undefined ? {} : { presence_penalty }),
      ...(max_tokens === undefined ? {} : { max_tokens }),
      ...(requestThinking === undefined ? {} : { thinking: requestThinking }),
    }),
    signal,
  });
}

/**
 * Yields each parsed SSE payload's `data` field. Terminates on stream end and
 * on any reader error; an AbortError is rethrown so the caller can distinguish
 * user cancellation from a genuine failure. A stream that ends on its error
 * frame throws a StreamError carrying that frame, so no caller can read the
 * end of a refused stream as a complete answer.
 */
export async function* parseCompletionEventStream(
  response: Response,
): AsyncGenerator<CompletionChunk> {
  const reader = response.body
    ?.pipeThrough(new TextDecoderStream())
    .pipeThrough(new EventSourceParserStream())
    .getReader();

  if (!reader) return;

  // oxlint-disable-next-line no-constant-condition
  while (true) {
    let chunk: Awaited<ReturnType<typeof reader.read>>;
    try {
      chunk = await reader.read();
    } catch (error) {
      if (error instanceof DOMException && error.name === 'AbortError') {
        throw error;
      }
      // Any other reader failure means the stream is unusable. Unlike the
      // legacy loop in logic-hooks.ts, break out instead of spinning forever.
      break;
    }

    if (chunk.done) break;

    let payload: any;
    try {
      payload = JSON.parse(chunk.value?.data || '');
    } catch {
      // Swallow malformed SSE payloads, matching existing behaviour.
      continue;
    }

    // The error frame a refused stream ends on carries the refusal instead of
    // an answer: the gateway's words under `message`.
    const errorFrame = readStreamErrorFrame(payload);
    if (errorFrame) {
      throw new StreamError(errorFrame);
    }

    const data = payload?.data;
    // The backend signals termination with a boolean `data` field.
    if (typeof data === 'boolean') continue;

    yield data as CompletionChunk;
  }
}

/** Reads the response body as JSON without throwing on a non-JSON body. */
export async function readJsonSafely(
  response: Response,
): Promise<ResponseType | undefined> {
  try {
    return await response.json();
  } catch {
    return undefined;
  }
}
