/**
 * Module-level SSE driver. Deliberately not a hook: it must keep running (and
 * keep writing into the store) after the chat page unmounts, so that navigating
 * away mid-answer and back shows the stream still in progress.
 */
import { IMessage, Variable } from '@/interfaces/database/chat';
import {
  CompletionChunk,
  parseCompletionEventStream,
  readJsonSafely,
  requestChatCompletionStream,
} from '@/services/chat-completion-stream';
import { mergeAnswerChunk } from '@/utils/chat';
import {
  getServerErrorMessage,
  isStreamError,
  readResponseErrorFrame,
  type StreamErrorFrame,
} from '@/utils/server-error';
import { AnswerFlushIntervalMs } from './constants';
import { useChatStreamStore } from './store';

export type RunChatCompletionStreamParams = {
  conversationId: string;
  chatId?: string;
  question: string;
  files?: IMessage['files'];
  enableThinking?: string;
  enableInternet?: boolean;
  llmSetting?: Variable;
};

export type RunChatCompletionStreamResult = {
  ok: boolean;
  aborted: boolean;
  /**
   * The error the request failed on, in the server's words. A refusal of the
   * model gateway says what was refused, and for a used-up quota which limit
   * and how much of it.
   */
  error?: StreamErrorFrame;
};

export async function runChatCompletionStream({
  conversationId,
  chatId,
  question,
  files,
  enableThinking,
  enableInternet,
  llmSetting,
}: RunChatCompletionStreamParams): Promise<RunChatCompletionStreamResult> {
  const { beginStream, applyAnswer, endStream } = useChatStreamStore.getState();

  const controller = new AbortController();
  if (!beginStream(conversationId, controller)) {
    // No stream was acquired. The caller must not roll back an active turn.
    return { ok: false, aborted: true };
  }

  // Kept local rather than read back from the store: it must stay immune to
  // concurrent mutations of the message list, and mergeAnswerChunk's
  // `startsWith` / think-marker behaviour depends on the raw accumulated text
  // rather than on the rendered message content.
  let accumulatedAnswer = '';
  let aborted = false;
  let ok = true;
  // The error the request failed on, once the server has named one.
  let failure: StreamErrorFrame | undefined;

  // Chunks arrive faster than the UI can use them, so they're coalesced into a
  // single store write per AnswerFlushIntervalMs. Fields are merged rather than
  // replaced so a `reference` or `prompt` that arrived on a skipped chunk isn't
  // lost; the buffer resets on each flush, matching the legacy "newest chunk
  // wins" semantics across flush windows.
  let pendingChunk: CompletionChunk | undefined;
  let lastFlushAt = 0;

  const flushAnswer = () => {
    if (!pendingChunk) return;
    applyAnswer(conversationId, {
      ...pendingChunk,
      answer: accumulatedAnswer,
      conversationId,
    });
    pendingChunk = undefined;
    lastFlushAt = Date.now();
  };

  const ownsStream = () =>
    useChatStreamStore.getState().sessions[conversationId]?.abortController ===
    controller;
  const finish = () => {
    if (!ownsStream()) return;
    flushAnswer();
    if (ownsStream()) endStream(conversationId);
  };
  // Stop synchronously, including any text buffered before the click.
  // The transport can still finish after another turn has started.
  controller.signal.addEventListener('abort', finish, { once: true });

  try {
    const response = await requestChatCompletionStream(
      {
        chatId,
        sessionId: conversationId,
        question,
        files,
        enableThinking,
        enableInternet,
        llmSetting,
      },
      controller.signal,
    );

    if (!ownsStream()) return { ok: false, aborted: true };

    // Clone before the body is consumed: an error response carries a JSON
    // body, which is how a failed completion is detected. On a successful SSE
    // response this parse simply fails and yields undefined.
    const errorBodyPromise = readJsonSafely(response.clone());

    try {
      for await (const chunk of parseCompletionEventStream(response)) {
        if (!ownsStream()) return { ok: false, aborted: true };
        accumulatedAnswer = mergeAnswerChunk(accumulatedAnswer, chunk);
        pendingChunk = pendingChunk ? { ...pendingChunk, ...chunk } : chunk;

        // The first chunk flushes immediately (lastFlushAt is 0), so the empty
        // placeholder is replaced without waiting out an interval.
        if (chunk.final || Date.now() - lastFlushAt >= AnswerFlushIntervalMs) {
          flushAnswer();
        }
      }
    } catch (error) {
      if (error instanceof DOMException && error.name === 'AbortError') {
        aborted = true;
      } else if (isStreamError(error)) {
        // The stream ended on its error frame: the gateway refused the call,
        // and said why.
        ok = false;
        failure = error.frame;
      } else {
        throw error;
      }
    }

    // A healthy stream body isn't valid JSON, so errorBody stays undefined and
    // a 200 counts as successful. Another status is a failure whatever its
    // body says, and a 200 whose body is an error envelope is one too.
    const errorBody = await errorBodyPromise;
    const failed =
      !aborted &&
      (response.status !== 200 ||
        (errorBody !== undefined && errorBody.code !== 0));
    if (failed) {
      ok = false;
      failure ??= readResponseErrorFrame(errorBody, response.status) ?? {
        code: response.status,
        message: getServerErrorMessage(errorBody) ?? '',
      };
    }
  } catch (error) {
    if (error instanceof DOMException && error.name === 'AbortError') {
      aborted = true;
    } else {
      ok = false;
    }
  } finally {
    controller.signal.removeEventListener('abort', finish);
    if (!ownsStream() || controller.signal.aborted) aborted = true;
    finish();
  }

  if (aborted) return { ok: false, aborted: true };
  return { ok, aborted, error: failure };
}
