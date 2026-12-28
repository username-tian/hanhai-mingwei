import { NextMessageInputOnPressEnterParameter } from '@/components/message-input/next';
import { MessageType, SharedFrom } from '@/constants/chat';
import {
  useHandleMessageInputChange,
  useSelectDerivedMessages,
  useSendMessageWithSse,
} from '@/hooks/logic-hooks';
import { useFetchExternalChatInfo } from '@/hooks/use-chat-request';
import { Message } from '@/interfaces/database/chat';
import { get } from 'lodash';
import trim from 'lodash/trim';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useSearchParams } from 'react-router';
import { v4 as uuid } from 'uuid';

const isCompletionError = (res: any) =>
  res && (res?.response?.status !== 200 || res?.data?.code !== 0);

export const useSendButtonDisabled = (value: string) => {
  return trim(value) === '';
};

export const useGetSharedChatSearchParams = () => {
  const [searchParams] = useSearchParams();
  const data_prefix = 'data_';
  const data = useMemo(
    () =>
      Object.fromEntries(
        Array.from(searchParams.entries())
          .filter(([key]) => key.startsWith(data_prefix))
          .map(([key, value]) => [key.replace(data_prefix, ''), value]),
      ),
    [searchParams],
  );
  return {
    from: searchParams.get('from') as SharedFrom,
    sharedId: searchParams.get('shared_id'),
    locale: searchParams.get('locale'),
    theme: searchParams.get('theme'),
    data,
    visibleAvatar: searchParams.get('visible_avatar')
      ? searchParams.get('visible_avatar') !== '1'
      : true,
  };
};

export const useSendSharedMessage = () => {
  const {
    from,
    sharedId: conversationId,
    data,
  } = useGetSharedChatSearchParams();
  const { handleInputChange, value, setValue } = useHandleMessageInputChange();
  const isAgent = from === SharedFrom.Agent;
  const completionUrl = `/api/v1/${isAgent ? 'agentbots' : 'chatbots'}/${conversationId}/completions`;
  const { data: chatInfo } = useFetchExternalChatInfo();
  const { send, answer, done, stopOutputMessage } = useSendMessageWithSse();
  const {
    derivedMessages,
    removeLatestMessage,
    addNewestAnswer,
    addNewestQuestion,
    virtualizer,
    messageContainerRef,
    removeAllMessages,
  } = useSelectDerivedMessages();
  const session = useRef<string>();
  const sending = useRef(false);
  const [hasError, setHasError] = useState(false);
  // A sending that was not answered as a good one leaves its question named
  // with its key. Sent again as it was, to the conversation it was sent to,
  // the question keeps that key: the backend takes it as the turn it was
  // already asked for, and makes it once. The key is kept here for as long as
  // the page lives, and nowhere else.
  const unsentQuestion = useRef<{
    content: string;
    key: string;
    sessionId?: string;
  } | null>(null);

  const sendMessage = useCallback(
    async (
      message: Message,
      id?: string,
      enableThinking?: string,
      enableInternet?: boolean,
    ) => {
      const sessionId = session.current ?? get(derivedMessages, '0.session_id');
      const res = await send(completionUrl, {
        conversation_id: id ?? conversationId,
        quote: true,
        question: message.content,
        session_id: sessionId,
        reasoning: Number(enableThinking),
        internet: enableInternet,
        ...(chatInfo?.llm_id ? { model_name: chatInfo.llm_id } : {}),
        // An agent completion is told by the key; a chat completion takes none.
        ...(isAgent && message.id ? { request_key: message.id } : {}),
      });
      if (
        res &&
        ([401, 403, 404].includes(res.response?.status) ||
          [401, 403, 404].includes(res.data?.code))
      ) {
        session.current = undefined;
        unsentQuestion.current = null;
        setHasError(true);
        removeAllMessages();
        setValue((draft) => draft || message.content);
        return;
      }
      unsentQuestion.current =
        isAgent && message.id && (!res || isCompletionError(res))
          ? { content: message.content, key: message.id, sessionId }
          : null;

      if (!res || isCompletionError(res)) {
        setValue((draft) => draft || message.content);
        removeLatestMessage();
      } else if (res.data?.data?.session_id) {
        session.current = res.data.data.session_id;
      }
    },
    [
      send,
      completionUrl,
      conversationId,
      derivedMessages,
      setValue,
      removeLatestMessage,
      removeAllMessages,
      chatInfo,
      isAgent,
    ],
  );

  const fetchSessionId = useCallback(async () => {
    if (!conversationId || isAgent) return;
    // Embed parameters may supply form inputs, never a previous session,
    // a user question or an instruction to run a tool on page load.
    const ret = await send(completionUrl, { inputs: data, question: '' });
    if (!ret) return;
    setHasError(Boolean(isCompletionError(ret)));
    if (!isCompletionError(ret)) session.current = ret.data?.data?.session_id;
  }, [send, completionUrl, conversationId, isAgent, data]);

  useEffect(() => {
    let current = true;
    // Strict Mode mounts twice in development. Only the mounted page may
    // request an opening session.
    queueMicrotask(() => {
      if (current) void fetchSessionId();
    });
    return () => {
      current = false;
    };
  }, [fetchSessionId]);

  const reset = useCallback(() => {
    session.current = undefined;
    unsentQuestion.current = null;
    setValue('');
    removeAllMessages();
    void fetchSessionId();
  }, [fetchSessionId, removeAllMessages, setValue]);

  useEffect(() => {
    if (!hasError && answer.answer) {
      addNewestAnswer(answer);
    }
  }, [answer, addNewestAnswer, hasError]);

  const handlePressEnter = useCallback(
    ({
      enableThinking,
      enableInternet,
    }: NextMessageInputOnPressEnterParameter) => {
      if (
        trim(value) === '' ||
        !done ||
        sending.current ||
        hasError ||
        !conversationId
      )
        return;
      const unsent = unsentQuestion.current;
      // A question is named with an id made at random, never one made of what
      // the question says; an agent completion is told by it. Only a question
      // a failed send handed back keeps the id of that send, and only while it
      // is sent as it was and the conversation has not said another id since.
      const id =
        unsent &&
        unsent.content === value.trim() &&
        unsent.sessionId ===
          (session.current ?? get(derivedMessages, '0.session_id'))
          ? unsent.key
          : uuid();
      if (done) {
        setValue('');
        addNewestQuestion({
          content: value,
          doc_ids: [],
          id,
          role: MessageType.User,
        });
        sending.current = true;
        void sendMessage(
          {
            content: value.trim(),
            id,
            role: MessageType.User,
          },
          undefined,
          enableThinking,
          enableInternet,
        ).finally(() => {
          sending.current = false;
        });
      }
    },
    [
      addNewestQuestion,
      derivedMessages,
      done,
      sendMessage,
      hasError,
      conversationId,
      setValue,
      value,
    ],
  );

  return {
    handlePressEnter,
    handleInputChange,
    value,
    sendLoading: !done,
    loading: false,
    derivedMessages,
    hasError,
    stopOutputMessage,
    virtualizer,
    messageContainerRef,
    removeAllMessages,
    removeAllMessagesExceptFirst: reset,
  };
};
