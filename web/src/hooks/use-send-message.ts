/*
 *  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
 *
 *  Licensed under the Apache License, Version 2.0 (the "License");
 *  you may not use this file except in compliance with the License.
 *  You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 *  Unless required by applicable law or agreed to in writing, software
 *  distributed under the License is distributed on an "AS IS" BASIS,
 *  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 *  See the License for the specific language governing permissions and
 *  limitations under the License.
 */

import message from '@/components/ui/message';
import { Authorization } from '@/constants/authorization';
import { ResponseType } from '@/interfaces/database/base';
import {
  IDocumentDownloadInfo,
  IReferenceObject,
} from '@/interfaces/database/chat';
import { GeneratedDocumentTold } from '@/interfaces/database/generated-document';
import { BeginQuery } from '@/pages/agent/interface';
import { getAuthorization } from '@/utils/authorization-util';
import { EventSourceParserStream } from 'eventsource-parser/stream';
import { useCallback, useEffect, useRef, useState } from 'react';

export enum MessageEventType {
  WorkflowStarted = 'workflow_started',
  NodeStarted = 'node_started',
  NodeFinished = 'node_finished',
  Message = 'message',
  MessageEnd = 'message_end',
  WorkflowFinished = 'workflow_finished',
  UserInputs = 'user_inputs',
  WaitingForUser = 'waiting_for_user',
  NodeLogs = 'node_logs',
}

export interface IAnswerEvent<T> {
  event: MessageEventType;
  message_id: string;
  session_id: string;
  created_at: number;
  task_id: string;
  data: T;
}

export interface INodeData {
  inputs: Record<string, any>;
  outputs: Record<string, any>;
  component_id: string;
  component_name: string;
  component_type: string;
  error: null | string;
  elapsed_time: number;
  created_at: number;
  thoughts: string;
}

export interface IInputData {
  content: string;
  inputs: Record<string, BeginQuery>;
  tips: string;
}
/** A message's export: the document the message was kept as, as the Message
 *  node tells of it. It is told about itself as a generated document's
 *  download entry is, and says its format, which the file's name and type
 *  cannot: a deck of page pictures is named like any other deck. */
export interface IAttachment extends GeneratedDocumentTold {
  doc_id: string;
  format: string;
  file_name: string;
  filename?: string;
  download_url?: string;
  preview_url?: string;
}
export interface IMessageData {
  content: string;
  audio_binary: string;
  outputs: any;
  memory_error?: string;
  start_to_think?: boolean;
  end_to_think?: boolean;
}

export interface IMessageEndData {
  status?: string;
  reference?: IReferenceObject;
  attachment?: IAttachment;
  downloads?: IDocumentDownloadInfo[];
}

export interface ILogData extends INodeData {
  logs: {
    name: string;
    result: string;
    args: {
      query: string;
      topic: string;
    };
  };
}

export type INodeEvent = IAnswerEvent<INodeData>;

export type IMessageEvent = IAnswerEvent<IMessageData>;

export type IMessageEndEvent = IAnswerEvent<IMessageEndData>;

export type IInputEvent = IAnswerEvent<IInputData>;

export type ILogEvent = IAnswerEvent<ILogData>;

export type IChatEvent = INodeEvent | IMessageEvent | IMessageEndEvent;

export type IEventList = Array<IChatEvent>;

function hasDeliveredFile(data?: IMessageEndData) {
  const attachment = data?.attachment;
  const nonBlank = (value: unknown) =>
    typeof value === 'string' && !!value.trim();
  return Boolean(
    (nonBlank(attachment?.doc_id) &&
      (nonBlank(attachment?.filename) || nonBlank(attachment?.file_name))) ||
      (Array.isArray(data?.downloads) &&
        data.downloads.some(
          (file) => nonBlank(file?.doc_id) && nonBlank(file?.filename),
        )),
  );
}

const parseAgentEventData = (data: any) => {
  if (typeof data !== 'string') return data;

  try {
    return JSON.parse(data);
  } catch {
    return data;
  }
};

const normalizeAgentEvent = (value: any) => {
  if (value?.event === MessageEventType.WaitingForUser) {
    return {
      ...value,
      event: MessageEventType.UserInputs,
      data: parseAgentEventData(value.data),
    };
  }

  return value;
};

// onFrame hears each frame as soon as it is accepted, before React renders
// it: a send that fails is told of what its frames said.
export const useSendMessageBySSE = (
  url: string,
  { onFrame }: { onFrame?: (event: IChatEvent) => void } = {},
) => {
  const [answerList, setAnswerList] = useState<IEventList>([]);
  const [done, setDone] = useState(true);
  const timer = useRef<any>();
  const sseRef = useRef<AbortController>();

  useEffect(
    () => () => {
      clearTimeout(timer.current);
      sseRef.current?.abort();
      sseRef.current = undefined;
    },
    [],
  );

  const resetAnswerList = useCallback(() => {
    if (timer.current) {
      clearTimeout(timer.current);
    }
    timer.current = setTimeout(() => {
      setAnswerList([]);
      clearTimeout(timer.current);
    }, 1000);
  }, []);

  const send = useCallback(
    async (
      body: any,
      controller?: AbortController,
    ): Promise<{ response: Response; data: ResponseType } | undefined> => {
      const request = controller ?? new AbortController();
      sseRef.current = request;
      const isCurrent = () =>
        sseRef.current === request && !request.signal.aborted;
      // An ended or stopped stream leaves its frames listed for a second.
      clearTimeout(timer.current);
      setAnswerList([]);
      try {
        setDone(false);
        const response = await fetch(url, {
          method: 'POST',
          headers: {
            [Authorization]: getAuthorization(),
            'Content-Type': 'application/json',
          },
          body: JSON.stringify(body),
          signal: request.signal,
        });
        if (!isCurrent()) return undefined;
        if (!response.ok) {
          let errorMessage = response.statusText || 'Request failed';
          try {
            const errorBody = (await response
              .clone()
              .json()) as Partial<ResponseType>;
            if (typeof errorBody?.message === 'string' && errorBody.message) {
              errorMessage = errorBody.message;
            }
          } catch {
            // Non-JSON error body; fall back to the HTTP status text.
          }
          if (!isCurrent()) return undefined;
          return {
            response,
            data: {
              code: response.status,
              data: null,
              message: errorMessage,
              status: response.status,
            },
          };
        }

        // Never clone an open stream to buffer the entire turn as JSON.
        if (
          response.headers?.get('content-type')?.includes('application/json')
        ) {
          const data: ResponseType = await response.json();
          if (!isCurrent()) return undefined;
          if (data?.code !== 0 && data?.message) message.error(data.message);
          // This endpoint delivers answers through SSE only. A JSON
          // acknowledgement has no rendered turn and must preserve the draft.
          if (typeof data?.code !== 'number' || data.code === 0)
            return undefined;
          return { response, data };
        }
        const reader = response?.body
          ?.pipeThrough(new TextDecoderStream())
          .pipeThrough(new EventSourceParserStream())
          .getReader();
        let lastEventData: ResponseType | undefined;
        // An HTTP 200 and an EOF are not proof of a completed turn. Keep
        // failures even if the server subsequently sends a closing frame.
        let failure: ResponseType | undefined;
        let hasOutput = false;
        let thinking = false;
        let waiting = false;
        let finished = false;
        let messageEnded = false;
        let receivedDone = false;
        let invalidFrame = false;
        let owner = body.session_id;

        try {
          // oxlint-disable-next-line no-constant-condition
          while (true) {
            const x = await reader?.read();
            if (!isCurrent()) return undefined;
            if (!x) {
              break;
            }
            const { done, value } = x;
            if (done) {
              break;
            }

            try {
              const raw = (value?.data ?? '').trim();
              // SSE end-of-stream sentinel — no payload, skip without
              // surfacing a JSON.parse error to the console.
              if (!raw) {
                continue;
              }
              // Some upstreams double-wrap the body in a `data:` prefix;
              // strip one layer so JSON.parse sees a real object.
              const payload = raw.startsWith('data:')
                ? raw.slice(5).trimStart()
                : raw;
              // Check the sentinel after prefix stripping so a
              // `data: [DONE]` payload is caught and the stream
              // loop is terminated.
              if (payload === '[DONE]') {
                receivedDone = true;
                break;
              }
              const val = normalizeAgentEvent(JSON.parse(payload));

              if (typeof val?.code === 'number' && val.code !== 0) {
                if (!failure && val.message) message.error(val.message);
                failure ??= val as ResponseType;
                continue;
              }
              if (!val || typeof val !== 'object') {
                invalidFrame = true;
                continue;
              }
              const data = val.data;
              if (owner && val.session_id && val.session_id !== owner) {
                invalidFrame = true;
                continue;
              }
              owner ||= val.session_id;
              switch (val.event) {
                case MessageEventType.UserInputs:
                  waiting = true;
                  break;
                case MessageEventType.Message:
                  if (data?.start_to_think) thinking = true;
                  if (data?.end_to_think) thinking = false;
                  if (
                    !thinking &&
                    typeof data?.content === 'string' &&
                    data.content.trim()
                  )
                    hasOutput = true;
                  break;
                case MessageEventType.MessageEnd:
                  if (data?.status === 'failed' || data?.error) invalidFrame = true;
                  messageEnded = true;
                  hasOutput ||= hasDeliveredFile(data);
                  break;
                case MessageEventType.WorkflowFinished:
                  finished = true;
                  if (data?.error || data?.status === 'failed')
                    invalidFrame = true;
                  hasOutput ||= hasDeliveredFile(data?.outputs);
                  break;
                case 'error':
                  invalidFrame = true;
                  break;
              }
              lastEventData = val as ResponseType;

              onFrame?.(val);
              setAnswerList((list) => {
                const nextList = [...list];
                nextList.push(val);
                return nextList;
              });
            } catch {
              invalidFrame = true;
            }
          }
        } catch (e) {
          if (!(e instanceof DOMException && e.name === 'AbortError')) {
            throw e;
          }
        }

        if (!isCurrent()) return undefined;
        if (failure) return { response, data: failure };
        if (
          invalidFrame ||
          !lastEventData ||
          (!waiting &&
            (!hasOutput || !(finished || (messageEnded && receivedDone))))
        ) {
          return undefined;
        }
        return { response, data: lastEventData };
      } catch {
        return undefined;
      } finally {
        if (sseRef.current === request) {
          sseRef.current = undefined;
          setDone(true);
          resetAnswerList();
        }
      }
    },
    [url, resetAnswerList, onFrame],
  );

  const stopOutputMessage = useCallback(() => {
    const request = sseRef.current;
    if (!request) return;
    // Release the input now. A late fetch/read must not settle the next turn.
    sseRef.current = undefined;
    request.abort();
    setDone(true);
    resetAnswerList();
  }, [resetAnswerList]);

  return {
    send,
    answerList,
    done,
    setDone,
    resetAnswerList,
    stopOutputMessage,
  };
};
