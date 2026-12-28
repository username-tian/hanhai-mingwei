import sonnerMessage from '@/components/ui/message';
import { MessageType } from '@/constants/chat';
import {
  useHandleMessageInputChange,
  useSelectDerivedMessages,
} from '@/hooks/logic-hooks';
import {
  IAttachment,
  IEventList,
  IMessageEndData,
  IMessageEndEvent,
  IMessageEvent,
  MessageEventType,
  useSendMessageBySSE,
} from '@/hooks/use-send-message';
import { Message } from '@/interfaces/database/chat';
import i18n from '@/locales/config';
import api from '@/utils/api';
import { get } from 'lodash';
import trim from 'lodash/trim';
import {
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { useParams, useSearchParams } from 'react-router';
import { v4 as uuid } from 'uuid';
import { isSharedAgentUnavailable } from '@/utils/shared-agent-access';
import { mergeMessageDownloads } from '@/utils/message-downloads';
import { BeginId } from '../constant';
import { MessageWaitSuffix } from '../constant/chat';
import { AgentChatLogContext } from '../context';
import { transferInputsArrayToObject } from '../form/begin-form/use-watch-change';
import {
  useIsTaskMode,
  useSelectBeginNodeDataInputs,
} from '../hooks/use-get-begin-query';
import { BeginQuery } from '../interface';
import useGraphStore from '../store';
import { receiveMessageError } from '../utils';
import { unansweredQuestion } from '../utils/unanswered-question';
import { forgetSharedTurn, nameSharedTurn } from './shared-retry';
import { shouldSplitMessage } from '../utils/chat';

export function findMessageFromList(eventList: IEventList) {
  const messageEventList = eventList.filter(
    (x) => x.event === MessageEventType.Message,
  ) as IMessageEvent[];

  let nextContent = '';

  let startIndex = -1;
  let endIndex = -1;
  let audioBinary = undefined;
  // memory_error is surfaced by the backend in the Message component's
  // output, which lands in a node_finished frame's `outputs` (and possibly
  // on a message frame). Scan every event so the toast fires regardless of
  // which frame carries it.
  const memoryErrorHit = (eventList as any[]).find(
    (x) => x.data?.memory_error || x.data?.outputs?.memory_error,
  )?.data;
  const memoryError = memoryErrorHit
    ? ((memoryErrorHit.memory_error || memoryErrorHit.outputs?.memory_error) as
        | string
        | undefined)
    : undefined;
  messageEventList.forEach((x, idx) => {
    const { data } = x;
    const { content, start_to_think, end_to_think, audio_binary } = data;
    if (audio_binary) {
      audioBinary = audio_binary;
    }
    if (start_to_think === true) {
      nextContent += '<think>' + content;
      startIndex = idx;
      return;
    }

    if (end_to_think === true) {
      endIndex = idx;
      nextContent += content + '</think>';
      return;
    }

    nextContent += content;
  });

  const currentIdx = messageEventList.length - 1;

  // Make sure that after start_to_think === true and before end_to_think === true, add a </think> tag at the end.
  if (startIndex >= 0 && startIndex <= currentIdx && endIndex === -1) {
    nextContent += '</think>';
  }

  const workflowFinished = eventList.find(
    (x) => x.event === MessageEventType.WorkflowFinished,
  ) as IMessageEvent;
  const messageEndEvent = [...eventList]
    .reverse()
    .find((x) => x.event === MessageEventType.MessageEnd) as IMessageEndEvent;
  return {
    id: eventList[0]?.message_id,
    content: nextContent,
    audio_binary: audioBinary,
    memory_error: memoryError,
    attachment: [
      workflowFinished?.data?.outputs?.attachment,
      messageEndEvent?.data?.attachment,
    ].find(
      (candidate) =>
        !!candidate &&
        typeof candidate === 'object' &&
        typeof candidate.doc_id === 'string' &&
        candidate.doc_id.trim() !== '' &&
        ((typeof candidate.filename === 'string' &&
          candidate.filename.trim() !== '') ||
          (typeof candidate.file_name === 'string' &&
            candidate.file_name.trim() !== '')),
    ),
    downloads: mergeMessageDownloads(
      workflowFinished?.data?.outputs?.downloads,
      messageEndEvent?.data?.downloads,
    ),
  };
}

export function findInputFromList(eventList: IEventList) {
  const inputEvent = eventList.find(
    (x) => x.event === MessageEventType.UserInputs,
  );

  if (!inputEvent) {
    return {};
  }

  return {
    id: inputEvent?.message_id,
    data: inputEvent?.data,
  };
}

export function getLatestError(eventList: IEventList) {
  const latest = eventList.at(-1) as
    | { code?: number; message?: string }
    | undefined;
  return (
    get(latest, 'data.outputs._ERROR') ||
    (latest?.code && latest.code !== 0 ? latest?.message : undefined)
  );
}

export const useGetBeginNodePrologue = () => {
  const getNode = useGraphStore((state) => state.getNode);
  const formData = get(getNode(BeginId), 'data.form', {});

  return useMemo(() => {
    if (formData?.enablePrologue) {
      return formData?.prologue;
    }
  }, [formData?.enablePrologue, formData?.prologue]);
};

export function useFindMessageReference(answerList: IEventList) {
  const [messageEndEventList, setMessageEndEventList] = useState<
    IMessageEndEvent[]
  >([]);

  const findReferenceByMessageId = useCallback(
    (messageId: string) => {
      const event = messageEndEventList.find(
        (item) => item.message_id === messageId,
      );
      if (event) {
        return (event?.data as IMessageEndData)?.reference;
      }
    },
    [messageEndEventList],
  );

  useEffect(() => {
    const messageEndEvent = answerList.find(
      (x) => x.event === MessageEventType.MessageEnd,
    );
    if (messageEndEvent) {
      setMessageEndEventList((list) => {
        const nextList = [...list];
        if (
          nextList.every((x) => x.message_id !== messageEndEvent.message_id)
        ) {
          nextList.push(messageEndEvent as IMessageEndEvent);
        }
        return nextList;
      });
    }
  }, [answerList]);

  return { findReferenceByMessageId };
}

interface UploadResponseDataType {
  created_at: number;
  created_by: string;
  extension: string;
  id: string;
  mime_type: string;
  name: string;
  preview_url: null;
  size: number;
}

type UploadedFilePair = { file: File; uploaded: UploadResponseDataType };

export function useSetUploadResponseData() {
  const [uploadResponseList, setUploadResponseList] = useState<
    UploadedFilePair[]
  >([]);

  const fileList = useMemo(
    () => uploadResponseList.map((x) => x.file),
    [uploadResponseList],
  );

  const appendUploadResponseList = useCallback(
    (
      response:
        | UploadResponseDataType
        | UploadResponseDataType[]
        | null
        | undefined,
      files: File[],
    ) => {
      const list = Array.isArray(response)
        ? response
        : response
          ? [response]
          : [];
      if (
        !files ||
        files.length !== list.length ||
        list.some((x) => typeof x?.id !== 'string' || !x.id.trim())
      ) {
        return false;
      }
      setUploadResponseList((prev) => [
        ...prev,
        ...list.map((uploaded, i) => ({ file: files[i], uploaded })),
      ]);
      return true;
    },
    [],
  );

  const clearUploadResponseList = useCallback(() => {
    setUploadResponseList([]);
  }, []);

  const removeFile = useCallback((file: File) => {
    setUploadResponseList((prev) => prev.filter((x) => x.file !== file));
  }, []);

  return {
    uploadResponseList: uploadResponseList.map((pair) => pair.uploaded),
    fileList,
    appendUploadResponseList,
    clearUploadResponseList,
    removeFile,
  };
}

export const buildRequestBody = (value: string = '', key?: string) => {
  const id = key ?? uuid();
  const msgBody = {
    id,
    content: value.trim(),
    role: MessageType.User,
  };

  return msgBody;
};

export const useSendAgentMessage = ({
  url,
  addEventList,
  beginParams,
  isShared,
  onSharedUnavailable,
  refetch,
  isTaskMode: isTask,
  releaseMode,
  activeSessionId,
  kbIds,
  llmId,
  onForeignSettled,
  onForeignFailure,
}: {
  url?: string;
  addEventList?: (data: IEventList, messageId: string) => void;
  beginParams?: BeginQuery[];
  isShared?: boolean;
  onSharedUnavailable?: () => void;
  refetch?: () => void;
  isTaskMode?: boolean;
  releaseMode?: boolean | null;
  /**
   * Session the page is currently displaying. When provided, streamed
   * frames that belong to another session are not written into the
   * displayed message list (the user may switch sessions in Explore
   * while an answer is still streaming).
   */
  activeSessionId?: string;
  /**
   * Knowledge bases the built-in home assistant retrieves from. Only the
   * built-in canvas honours them; the backend ignores them otherwise.
   */
  kbIds?: string[];
  /**
   * Model the built-in home assistant answers with, overriding the canvas
   * default for this request only. Only the built-in canvas honours it.
   */
  llmId?: string;
  /**
   * 工单 GLM复核-1223 P0-3: a send settled successfully while the user was
   * viewing another session. The session it belongs to can clear its draft
   * so the attachments are not offered again.
   */
  onForeignSettled?: (sessionId: string) => void;
  /**
   * A send failed while the user was viewing another session. The question
   * is handed back so returning to that session restores it for a retry.
   */
  onForeignFailure?: (sessionId: string, question: string) => void;
}) => {
  const { id: agentId } = useParams();
  const { handleInputChange, value, setValue } = useHandleMessageInputChange();
  const inputs = useSelectBeginNodeDataInputs();
  const [openedSession, setSessionId] = useState<string | null>(null);
  // Only an uncontrolled conversation (such as an embed) can inherit a
  // session implicitly. A selected chat must never inherit a foreign frame.
  const sessionId =
    activeSessionId === undefined || activeSessionId === openedSession
      ? openedSession
      : null;
  // Session the stream in flight said it belongs to, as soon as its first
  // frame arrived. A send that named no session opened one, and its question
  // is handed back there when the send fails.
  const streamSessionIdRef = useRef<string | undefined>(undefined);
  const failedReply = useRef(false);
  const noteFrame = useCallback((frame: IEventList[number]) => {
    if (
      frame?.event === MessageEventType.MessageEnd &&
      (frame.data as IMessageEndData)?.status === 'failed'
    ) {
      failedReply.current = true;
    }
    if (streamSessionIdRef.current === undefined && frame?.session_id) {
      streamSessionIdRef.current = frame.session_id;
      setSessionId(frame.session_id);
    }
  }, []);
  const { send, answerList, done, stopOutputMessage, resetAnswerList } =
    useSendMessageBySSE(url || api.agentChatCompletion, {
      onFrame: noteFrame,
    });
  const firstAnswer = answerList[0];
  // Session that owns the in-flight stream; every SSE frame carries the
  // session_id it belongs to.
  const streamSessionId = firstAnswer?.session_id;
  // Session the pending request was sent to. It is known before the first
  // SSE frame arrives, so the stream can already be attributed to its
  // session during connection setup.
  const [requestedSessionId, setRequestedSessionId] = useState<
    string | null | undefined
  >();
  // Bumped when derivedMessages is replaced externally (Explore hydrates
  // persisted messages when a session is re-selected) while a stream
  // owned by the displayed session is in flight, so the streamed answer
  // is re-applied on top of the hydrated history — the effect below
  // otherwise only re-runs when a new frame arrives.
  const [streamReplayToken, setStreamReplayToken] = useState(0);
  const reapplyStreamedAnswer = useCallback(
    () => setStreamReplayToken((token) => token + 1),
    [],
  );
  const messageId = useMemo(() => {
    return firstAnswer?.message_id;
  }, [firstAnswer]);
  // Guards the memory-save-failure toast so it fires once per (message, error)
  // instead of repeatedly on every SSE append.
  const memoryErrorShownRef = useRef<string | undefined>(undefined);

  const isTaskMode = useIsTaskMode(isTask);

  const { findReferenceByMessageId } = useFindMessageReference(answerList);
  const prologue = useGetBeginNodePrologue();
  const {
    derivedMessages,
    virtualizer,
    messageContainerRef,
    removeMessageById,
    addNewestOneQuestion,
    addNewestOneAnswer,
    removeAllMessages,
    removeAllMessagesExceptFirst,
    scrollToBottom,
    addPrologue,
    setDerivedMessages,
  } = useSelectDerivedMessages(activeSessionId);
  const { addEventList: addEventListFun } = useContext(AgentChatLogContext);
  const {
    appendUploadResponseList,
    clearUploadResponseList,
    uploadResponseList,
    fileList,
    removeFile,
  } = useSetUploadResponseData();

  const [searchParams] = useSearchParams();

  const userId = searchParams.get('userId');

  const visibleSession = useRef(activeSessionId);
  useLayoutEffect(() => {
    visibleSession.current = activeSessionId;
  }, [activeSessionId]);
  const sentFiles = useRef<File[]>([]);
  const sharedTicket = useRef<string>();
  const preparing = useRef(false);
  const generation = useRef(0);
  const canResume = useRef(
    isShared &&
      typeof performance.getEntriesByType === 'function' &&
      (
        performance.getEntriesByType('navigation')[0] as
          | PerformanceNavigationTiming
          | undefined
      )?.type === 'reload',
  );
  useLayoutEffect(
    () => () => {
      generation.current++;
    },
    [],
  );
  const requestScope = JSON.stringify([
    url,
    releaseMode,
    userId,
    llmId,
    kbIds,
    beginParams,
    uploadResponseList.map((file) => file.id),
  ]);
  const stopConversation = useCallback(() => {
    generation.current++;
    preparing.current = false;
    if (isShared) {
      canResume.current = false;
      forgetSharedTurn(sharedTicket.current);
    }
    // Preserve files picked for the next question, even with the same name.
    sentFiles.current.forEach(removeFile);
    sentFiles.current = [];
    stopOutputMessage();
  }, [stopOutputMessage, isShared, removeFile]);
  // A send that failed before anything streamed hands its question back. The
  // same question sent again to the same session keeps the key of that send:
  // the backend takes it as the turn it already asked for, and makes it once.
  const unsentQuestion = useRef<{
    session?: string;
    scope: string;
    content: string;
    key: string;
  } | null>(null);

  const sendMessage = useCallback(
    async ({
      message,
      beginInputs,
      exploreSessionId,
      resuming = false,
      leavesInput = false,
    }: {
      message: Message;
      messages?: Message[];
      beginInputs?: BeginQuery[];
      exploreSessionId?: string;
      /** The question is already the last message of the conversation: this
       *  sending continues its turn, and did not add it. */
      resuming?: boolean;
      /** Nothing is taken from the input, and nothing of it is cleared: for
       *  a question continued from where it stands while the input holds what
       *  is typed and attached for another asking. */
      leavesInput?: boolean;
    }) => {
      const params: Record<string, unknown> = {
        agent_id: agentId,
        stream: true,
      };

      params.running_hint_text = i18n.t('flow.runningHintText', {
        defaultValue: 'is running...🕞',
      });
      params['openai-compatible'] = false;
      if (typeof message.content === 'string') {
        const query = inputs;

        params.query = message.content;
        // The key names the request across the sends a dropped connection
        // makes necessary: the backend makes the turn once.
        params.request_key = message.id;
        params.inputs = transferInputsArrayToObject(
          beginInputs || beginParams || query,
        ); // begin operator inputs

        // A question continued from where it stands takes nothing from the
        // input: what is attached there is meant for what is typed.
        params.files = leavesInput ? [] : uploadResponseList;

        // Prefer the session selected by the outer page state.
        // The hook keeps its own session cache for streamed replies, but that cache
        // can lag behind when the user switches sessions in Explore.
        params.session_id = exploreSessionId || sessionId;
        // Remember the owner before the first frame arrives so
        // connection-setup loading states are attributed to the right
        // session.
        setRequestedSessionId((exploreSessionId || sessionId) ?? null);
        if (releaseMode) {
          params.release = releaseMode;
        }

        if (userId) {
          params.user_id = userId;
        }

        if (kbIds?.length) {
          params.kb_ids = kbIds;
        }

        if (llmId) {
          params.llm_id = llmId;
        }
      }

      streamSessionIdRef.current = undefined;
      memoryErrorShownRef.current = undefined;
      const turn = generation.current;
      if (isShared && url) {
        if (preparing.current) return;
        preparing.current = true;
        const ticket = await nameSharedTurn(
          url,
          params,
          Boolean(canResume.current),
          () => generation.current === turn,
        );
        if (generation.current !== turn) return;
        canResume.current = false;
        sharedTicket.current = ticket?.key;
        if (ticket) {
          params.request_key = ticket.key;
          if (ticket.session) params.session_id = ticket.session;
        }
      }
      const submittedFiles = leavesInput ? [] : fileList;
      sentFiles.current = submittedFiles;
      const prior = derivedMessages.at(-1);
      if (
        resuming && prior?.role === MessageType.Assistant &&
        prior.status === 'failed' && prior.id === message.id
      ) {
        // Streaming updates merge fields. Do not carry the old failure into a retry.
        setDerivedMessages((list) =>
          list.at(-1) === prior ? list.slice(0, -1) : list,
        );
      }
      failedReply.current = false;
      const res = await send(params).catch(() => undefined);
      // A stopped turn can settle after the next question, including on
      // authenticated chats. It no longer owns the draft or attachments.
      if (generation.current !== turn) return;
      sentFiles.current = [];
      if (isShared) {
        preparing.current = false;
        const unavailable =
          res && isSharedAgentUnavailable(res.response.status, res.data);
        if (res && (unavailable || !receiveMessageError(res))) {
          forgetSharedTurn(sharedTicket.current);
          sharedTicket.current = undefined;
        }
        if (unavailable) {
          // Never attach a retry to a session the server no longer permits.
          // Only the user's current draft can go into a new conversation.
          unsentQuestion.current = null;
          streamSessionIdRef.current = undefined;
          setRequestedSessionId(null);
          setSessionId(null);
          clearUploadResponseList();
          removeAllMessages();
          if (!resuming) setValue((draft) => draft || message.content);
          onSharedUnavailable?.();
          if (res.response.status !== 200 && res.data?.message) {
            sonnerMessage.error(res.data.message);
          }
          return;
        }
      }
      const here = visibleSession.current;
      // The session the send belongs to: the one it named, or the one its
      // frames said it opened.
      const streamOwnerSessionId =
        (params.session_id as string) || streamSessionIdRef.current;
      // A first send can create its own session before navigation commits.
      const ownsInput =
        here === undefined ||
        here === params.session_id ||
        here === streamOwnerSessionId ||
        (here === '' && activeSessionId === '');
      if (!res || receiveMessageError(res)) {
        // A question keeps its key for a retry only when it was sent with
        // one: sent again without, it is an asking of its own.
        unsentQuestion.current = message.id
          ? {
              session: streamOwnerSessionId,
              content: message.content,
              key: (params.request_key as string) || message.id,
              scope: requestScope,
            }
          : null;
        if (!res) {
          sonnerMessage.error(i18n.t('explore.progress.interrupted'));
        } else if (res.response.status !== 200 && res.data?.message) {
          sonnerMessage.error(res.data.message);
        }
        if (resuming && ownsInput && failedReply.current && message.id) {
          const id = message.id;
          unsentQuestion.current = null;
          setDerivedMessages((list) => {
            const last = list.at(-1);
            const base = last?.role === MessageType.Assistant && last.id === id
              ? list.slice(0, -1) : list;
            const question = base.at(-1);
            if (question?.role !== MessageType.User || question.id !== id) return list;
            return [...base, { id, role: MessageType.Assistant, status: 'failed',
              content: i18n.t('explore.progress.interrupted') }];
          });
        }
        // Explore adds only the user question. On a pre-stream failure the
        // previous message is a real answer, not an empty assistant slot.
        // The id guard makes this a no-op when another session owns the
        // list, so rolling back runs wherever the user is. A question
        // continued was the conversation's before this sending, and stays.
        if (!resuming) {
          setDerivedMessages((messages) => {
            const last = messages.at(-1);
            const previous = messages.at(-2);
            if (
              message.id &&
              last?.role === MessageType.Assistant &&
              last.id === params.request_key &&
              previous?.role === MessageType.User &&
              previous.id === message.id
            )
              return messages.slice(0, -2);
            if (
              !message.id ||
              last?.id !== message.id ||
              last.role !== MessageType.User
            )
              return messages;
            return messages.slice(0, -1);
          });
        }
        if (!ownsInput) {
          // 工单 GLM复核-1223 P0-3: the user is elsewhere. Hand the failed
          // question back to the session it belongs to so returning there
          // restores it for a retry, without touching what they typed since.
          // A question continued is that session's last message already.
          if (streamOwnerSessionId && !resuming) {
            onForeignFailure?.(streamOwnerSessionId, message.content);
          }
          return;
        }
        // What a continued question has to say is still where it was asked.
        if (!resuming) {
          setValue((draft) => draft || message.content);
        }
        return;
      }
      unsentQuestion.current = null;
      if (ownsInput && !leavesInput) submittedFiles.forEach(removeFile);
      // A question continued was not typed in that conversation's input, so
      // what is typed there is not answered for.
      else if (params.session_id && !resuming) {
        onForeignSettled?.(params.session_id as string);
      }
      refetch?.();
    },
    [
      agentId,
      isShared,
      onSharedUnavailable,
      url,
      requestScope,
      inputs,
      onForeignSettled,
      onForeignFailure,
      beginParams,
      uploadResponseList,
      fileList,
      removeFile,
      sessionId,
      releaseMode,
      userId,
      kbIds,
      llmId,
      derivedMessages,
      send,
      clearUploadResponseList,
      setValue,
      setDerivedMessages,
      removeAllMessages,
      activeSessionId,
      refetch,
    ],
  );

  const sendFormMessage = useCallback(
    async (body: { inputs: Record<string, BeginQuery> }) => {
      addNewestOneQuestion({
        content: Object.entries(body.inputs)
          .map(([, val]) => `${val.name}: ${val.value}`)
          .join('<br/>'),
        role: MessageType.User,
      });
      setRequestedSessionId(sessionId ?? null);
      memoryErrorShownRef.current = undefined;
      await send({
        ...body,
        ...(isShared ? {} : { agent_id: agentId }),
        stream: true,
        session_id: sessionId,
        ...(releaseMode ? { release: releaseMode } : {}),
      });
      refetch?.();
    },
    [
      addNewestOneQuestion,
      agentId,
      isShared,
      refetch,
      releaseMode,
      send,
      sessionId,
    ],
  );

  // reset session
  const resetSession = useCallback(() => {
    stopConversation();
    resetAnswerList();
    streamSessionIdRef.current = undefined;
    setRequestedSessionId(null);
    setSessionId(null);
    clearUploadResponseList();
    setValue('');
    unsentQuestion.current = null;
    if (isTaskMode) {
      removeAllMessages();
    } else {
      removeAllMessagesExceptFirst();
    }
  }, [
    stopConversation,
    clearUploadResponseList,
    setValue,
    resetAnswerList,
    isTaskMode,
    removeAllMessages,
    removeAllMessagesExceptFirst,
  ]);

  // The key of the question the conversation ends with and nothing answered,
  // when what is sent is that question again, to the conversation it was
  // asked in. After a reload or a new sign-in nothing of a failed send is
  // kept in the browser: the conversation's own messages tell the key, for
  // the server keeps each question under the key it was sent with, and makes
  // that turn again into the place it reserved.
  const keyOfUnanswered = useCallback(
    (to: string | undefined, content: string) => {
      const question =
        to && to === activeSessionId
          ? unansweredQuestion(derivedMessages)
          : undefined;
      return question?.content === content ? question.id : undefined;
    },
    [activeSessionId, derivedMessages],
  );

  // Resolves to false when nothing was sent, e.g. while a stream is in
  // flight, so the caller can tell whether its question reached the list.
  const handlePressEnter = useCallback(
    ({ exploreSessionId }: { exploreSessionId?: string } = {}) => {
      if (trim(value) === '' || !done || preparing.current) return false;
      const unsent = unsentQuestion.current;
      // A question a failed send handed back keeps its key only when it is
      // sent again as it was, to the session it was sent to.
      const kept =
        unsent &&
        unsent.scope === requestScope &&
        unsent.session === (exploreSessionId || sessionId || undefined) &&
        unsent.content === value.trim()
          ? unsent.key
          : undefined;
      const again =
        kept || fileList.length || (unsent && unsent.scope !== requestScope)
          ? undefined
          : keyOfUnanswered(
              exploreSessionId || sessionId || undefined,
              value.trim(),
            );
      const msgBody = buildRequestBody(value, kept ?? again);
      if (done) {
        setValue('');
        sendMessage({
          message: msgBody,
          exploreSessionId,
          resuming: Boolean(again),
        });
      }
      // A question sent again is already the last message of the conversation.
      if (!again) {
        addNewestOneQuestion({ ...msgBody, files: fileList });
      }
      setTimeout(() => {
        scrollToBottom();
      }, 100);
      return true;
    },
    [
      value,
      done,
      sessionId,
      requestScope,
      keyOfUnanswered,
      addNewestOneQuestion,
      fileList,
      setValue,
      sendMessage,
      scrollToBottom,
    ],
  );

  // Continues, under the key it was first sent with, a question the caller
  // knows the conversation it shows to end with. The server makes that turn
  // into the place its question reserved, or gives back the answer it kept,
  // so a document is not made twice. Nothing is taken from the input: what is
  // attached there was not attached to that question.
  const resumeQuestion = useCallback(
    (question: Pick<Message, 'content' | 'id'>) => {
      if (!done || !activeSessionId) {
        return false;
      }
      sendMessage({
        message: {
          id: question.id,
          content: question.content,
          role: MessageType.User,
        },
        exploreSessionId: activeSessionId,
        resuming: true,
        leavesInput: true,
      });
      return true;
    },
    [activeSessionId, done, sendMessage],
  );

  const sendedTaskMessage = useRef(false);

  const sendMessageInTaskMode = useCallback(() => {
    if (isShared || !isTaskMode || sendedTaskMessage.current) {
      return;
    }
    const msgBody = buildRequestBody('');

    sendMessage({
      message: msgBody,
    });
    sendedTaskMessage.current = true;
  }, [isShared, isTaskMode, sendMessage]);

  useEffect(() => {
    sendMessageInTaskMode();
  }, [sendMessageInTaskMode]);

  useEffect(() => {
    // The stream belongs to the session it was started in. If the user has
    // switched to a different session while the answer is streaming, do not
    // write the incoming frames into the message list being displayed.
    if (
      activeSessionId !== undefined &&
      streamSessionId !== undefined &&
      streamSessionId !== activeSessionId
    ) {
      return;
    }
    if (failedReply.current) return;
    const { content, id, attachment, audio_binary, memory_error, downloads } =
      findMessageFromList(answerList);
    // Surface memory-save failure (e.g. unavailable embedding model) as a
    // toast, mirroring the prompt style used for LLM-unavailable errors.
    if (
      memory_error &&
      memoryErrorShownRef.current !== `${id}:${memory_error}`
    ) {
      sonnerMessage.warning(memory_error);
      memoryErrorShownRef.current = `${id}:${memory_error}`;
    }
    const inputAnswer = findInputFromList(answerList);
    const answer = content || getLatestError(answerList);

    if (answerList.length > 0) {
      const shouldSplit = shouldSplitMessage(answerList, content);

      if (shouldSplit) {
        addNewestOneAnswer({
          answer: answer ?? '',
          audio_binary: audio_binary,
          attachment: attachment as IAttachment,
          downloads,
          id,
        });
        addNewestOneAnswer({
          answer: '',
          ...inputAnswer,
          id: `${id}${MessageWaitSuffix}`,
        });
      } else {
        addNewestOneAnswer({
          answer: answer ?? '',
          audio_binary: audio_binary,
          attachment: attachment as IAttachment,
          downloads,
          id,
          ...inputAnswer,
        });
      }
    }
  }, [
    activeSessionId,
    answerList,
    addNewestOneAnswer,
    streamSessionId,
    streamReplayToken,
  ]);

  useEffect(() => {
    if (isTaskMode) {
      return;
    }
    if (prologue) {
      addPrologue(prologue);
    }
  }, [
    addNewestOneAnswer,
    addPrologue,
    agentId,
    isTaskMode,
    prologue,
    send,
    sendFormMessage,
  ]);

  useEffect(() => {
    if (typeof addEventList === 'function') {
      addEventList(answerList, messageId);
    } else if (typeof addEventListFun === 'function') {
      addEventListFun(answerList, messageId);
    }
  }, [addEventList, answerList, addEventListFun, messageId]);

  return {
    value,
    sendLoading: !done,
    progressEvents: answerList,
    derivedMessages,
    virtualizer,
    messageContainerRef,
    handlePressEnter,
    handleInputChange,
    setValue,
    removeMessageById,
    stopOutputMessage: stopConversation,
    send,
    sendFormMessage,
    resetSession,
    findReferenceByMessageId,
    appendUploadResponseList,
    addNewestOneAnswer,
    sendMessage,
    resumeQuestion,
    removeFile,
    setDerivedMessages,
    addPrologue,
    streamSessionId,
    requestedSessionId,
    reapplyStreamedAnswer,
    fileList,
    uploadResponseList,
    clearUploadResponseList,
  };
};
