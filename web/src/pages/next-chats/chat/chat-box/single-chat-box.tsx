import { ChatWordDocuments, prepareReplyWordText } from './reply-word-action';
import { NextMessageInput } from '@/components/message-input/next';
import { useChatSessionAccess } from '@/ee/pages/next-chats/chat-session-access';
import MessageItem from '@/components/message-item';
import PdfSheet from '@/components/pdf-drawer';
import { useClickDrawer } from '@/components/pdf-drawer/hooks';
import { SettingsFormContainer } from '@/components/settings-form-container';
import { VirtualMessageList } from '@/components/virtual-message-list';
import {
  MessageDocumentsProvider,
  useCarriedDocuments,
  useMessageDocuments,
} from '@/components/document-download-button/conversation-documents';
import { ChatSessionSource, MessageType } from '@/constants/chat';
import { useFetchChat, useGetChatSearchParams } from '@/hooks/use-chat-request';
import { useFetchUserInfo } from '@/hooks/use-user-setting-request';
import { IClientConversation } from '@/interfaces/database/chat';
import { useEffect } from 'react';
import { useParams } from 'react-router';
import {
  useGetSendButtonDisabled,
  useSendButtonDisabled,
} from '../../hooks/use-button-disabled';
import { useCreateConversationBeforeUploadDocument } from '../../hooks/use-create-conversation';
import { useChatDeepThinking } from '../../hooks/use-chat-deep-thinking';
import { useSendMessage } from '../../hooks/use-send-chat-message';
import { useMessageReferences } from '../../hooks/use-message-references';
import { EmptyReference } from '../../utils';
import { useShowInternet } from '../use-show-internet';

interface IProps {
  conversation: IClientConversation;
}

export function SingleChatBox({ conversation }: IProps) {
  const {
    value,
    virtualizer,
    messageContainerRef,
    sendLoading,
    messages,
    isUploading,
    handleInputChange,
    handlePressEnter,
    regenerateMessage,
    removeMessageById,
    handleUploadFile,
    inputKey,
    removeFile,
    hydrateFromServer,
    stopOutputMessage,
  } = useSendMessage();
  const { data: userInfo } = useFetchUserInfo();
  const { data: currentDialog } = useFetchChat();
  // The current chat ID is a route segment, not a search parameter.
  const { id: dialogId = '' } = useParams();
  const { conversationId, isNew } = useGetChatSearchParams();
  const sessionAccess = useChatSessionAccess(
    currentDialog,
    userInfo.id,
    conversation.user_id,
    !conversationId || isNew === 'true' || conversation.is_new,
  );
  const { createConversationBeforeUploadDocument } =
    useCreateConversationBeforeUploadDocument();
  const disabled = useGetSendButtonDisabled();
  const sendDisabled = useSendButtonDisabled(value);
  const isReadOnlyConversation =
    conversation.source === ChatSessionSource.EmbedWeb ||
    conversation.source === ChatSessionSource.ChatChannel;
  const { visible, hideModal, documentId, selectedChunk, clickDocumentButton } =
    useClickDrawer();

  const showInternet = useShowInternet();
  const { showDeepThinking, thinkingSupport, defaultDeepThinking } =
    useChatDeepThinking();

  const messageReferences = useMessageReferences(messages);
  const lastMessage = messages?.[messages.length - 1];
  const showWordDocuments =
    Boolean(dialogId && conversationId && userInfo.id) &&
    conversation.id === conversationId &&
    isNew !== 'true' &&
    !conversation.is_new &&
    !isReadOnlyConversation &&
    sessionAccess.canSend;
  const offerWordDraft =
    showWordDocuments &&
    !sendLoading &&
    lastMessage?.role === MessageType.Assistant &&
    !lastMessage.awaitingServerId &&
    (!lastMessage.conversationId || lastMessage.conversationId === conversationId) &&
    Boolean(prepareReplyWordText(lastMessage.content));

  useEffect(() => {
    // Skip when the conversation prop is stale — its id doesn't match the
    // URL's current conversationId. This happens during a switch (e.g.
    // clicking "+" to create a new session): child effects fire before the
    // parent's clear/load effect, so for one render the prop still holds the
    // previous conversation's messages. Applying them here would leak the old
    // conversation's content into the newly switched (or new) conversation.
    if (conversation?.id && conversation.id !== conversationId) return;

    const messages = conversation?.messages;
    if (Array.isArray(messages)) {
      // hydrateFromServer is a no-op while a stream is in flight, and rejects a
      // server list shorter than the local one, so it can never truncate an
      // answer the server hasn't persisted yet.
      hydrateFromServer(conversationId, messages);
    }
  }, [
    conversation?.messages,
    conversation?.id,
    conversationId,
    hydrateFromServer,
  ]);

  // Which documents the messages carry, for their cards and for the list of
  // the conversation's files: no file shows twice.
  const messageDocuments = useMessageDocuments(
    useCarriedDocuments(messages ?? []),
  );

  return (
    <MessageDocumentsProvider documents={messageDocuments}>
      <SettingsFormContainer className="flex h-full flex-col gap-4">
        <div
          ref={messageContainerRef}
          className="p-5 flex-1 overflow-auto min-h-0 scrollbar-auto"
        >
          <VirtualMessageList
            className="w-full pr-5"
            items={messages ?? []}
            virtualizer={virtualizer}
            renderItem={(message, i) => (
              <MessageItem
                loading={
                  message.role === MessageType.Assistant &&
                  sendLoading &&
                  (messages?.length ?? 0) - 1 === i
                }
                nickname={userInfo.nickname}
                avatar={userInfo.avatar}
                avatarDialog={currentDialog.icon}
                item={message}
                reference={messageReferences.get(message) ?? EmptyReference}
                clickDocumentButton={clickDocumentButton}
                index={i}
                isLast={(messages?.length ?? 0) - 1 === i}
                removeMessageById={
                  isReadOnlyConversation || !sessionAccess.canDeleteMessages
                    ? undefined
                    : removeMessageById
                }
                showLikeButton={
                  !isReadOnlyConversation && sessionAccess.canFeedback
                }
                deleteDisabled={message.awaitingServerId}
                regenerateMessage={
                  isReadOnlyConversation || !sessionAccess.canSend
                    ? undefined
                    : regenerateMessage
                }
                sendLoading={sendLoading}
              />
            )}
          />
        </div>

        {showWordDocuments && (
          <ChatWordDocuments
            key={JSON.stringify([userInfo.id, dialogId, conversationId, offerWordDraft ? lastMessage?.id : null])}
            actorId={userInfo.id}
            conversationId={conversationId}
            source={
              offerWordDraft && lastMessage
                ? {
                    chat_id: dialogId,
                    session_id: conversationId,
                    message_id: lastMessage.id,
                  }
                : undefined
            }
          />
        )}

        <div className="p-5 pt-0">
          <NextMessageInput
            key={inputKey}
            disabled={
              disabled || isReadOnlyConversation || !sessionAccess.canSend
            }
            sendDisabled={
              sendDisabled || isReadOnlyConversation || !sessionAccess.canSend
            }
            sendLoading={sendLoading}
            value={value}
            resize="vertical"
            onInputChange={handleInputChange}
            onPressEnter={handlePressEnter}
            conversationId={conversationId}
            createConversationBeforeUploadDocument={
              createConversationBeforeUploadDocument
            }
            stopOutputMessage={stopOutputMessage}
            onUpload={handleUploadFile}
            isUploading={isUploading}
            removeFile={removeFile}
            showReasoning
            showInternet={showInternet}
            showDeepThinking={showDeepThinking}
            thinkingSupport={thinkingSupport}
            defaultDeepThinking={defaultDeepThinking}
          />
          {visible && (
            <PdfSheet
              visible={visible}
              hideModal={hideModal}
              documentId={documentId}
              chunk={selectedChunk}
            ></PdfSheet>
          )}
        </div>
      </SettingsFormContainer>
    </MessageDocumentsProvider>
  );
}
