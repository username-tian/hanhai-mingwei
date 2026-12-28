import { useCreateSession, useGetChatSearchParams } from '@/hooks/use-chat-request';
import { useCallback, useLayoutEffect, useRef } from 'react';
import { useParams } from 'react-router';

export const useSetConversation = () => {
  const { id: chatId } = useParams();
  const { createSession } = useCreateSession();
  const { conversationId, isNew } = useGetChatSearchParams();
  const visit = useRef(0);

  useLayoutEffect(
    () => () => {
      visit.current++;
    },
    [chatId, conversationId, isNew],
  );

  const setConversation = useCallback(
    async (name: string) => {
      const started = visit.current;
      const data = await createSession({ chatId: chatId!, name });
      // A late create must not navigate away from the selected conversation.
      return visit.current === started ? data : undefined;
    },
    [createSession, chatId],
  );

  return { setConversation };
};
