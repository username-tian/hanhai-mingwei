import { completeUpload } from '@/utils/agent-upload';
import { Button } from '@/components/ui/button';
import { FileUploadProps } from '@/components/file-upload';
import { NextMessageInput } from '@/components/message-input/next';
import MarkdownContent from '@/components/next-markdown-content';
import MessageItem from '@/components/next-message-item';
import PdfSheet from '@/components/pdf-drawer';
import { useClickDrawer } from '@/components/pdf-drawer/hooks';
import { VirtualMessageList } from '@/components/virtual-message-list';
import {
  MessageDocumentsProvider,
  useCarriedDocuments,
  useMessageDocuments,
} from '@/components/document-download-button/conversation-documents';
import { GeneratedDocumentCard } from '@/components/document-download-button';
import { AgentCategory, AgentSessionSource } from '@/constants/agent';
import { MessageType } from '@/constants/chat';
import { useUploadAgentFileWithProgress } from '@/hooks/use-agent-request';
import { useTurnDocumentTasks } from '@/hooks/use-generated-document-request';
import {
  useFetchTenantInfo,
  useFetchUserInfo,
} from '@/hooks/use-user-setting-request';
import { IAgentLogResponse } from '@/interfaces/database/agent';
import {
  GeneratedDocumentStatus,
  isGeneratedDocumentMaking,
} from '@/interfaces/database/generated-document';
import {
  IMessage,
  IReference,
  IReferenceObject,
} from '@/interfaces/database/chat';
import {
  getBuiltinHomeCanvasIdSnapshot,
  rememberBuiltinAppCanvasId,
  rememberBuiltinHomeCanvasId,
  subscribeBuiltinCanvasIds,
} from '@/layouts/components/app-sidebar/navigation';
import { cn } from '@/lib/utils';
import DebugContent from '@/pages/agent/debug-content';
import { useAwaitComponentData } from '@/pages/agent/hooks/use-chat-logic';
import { BeginQuery } from '@/pages/agent/interface';
import { ParameterDialog } from '@/pages/agent/share/parameter-dialog';
import { unansweredQuestion } from '@/pages/agent/utils/unanswered-question';
import { buildReferenceObject } from '@/utils/chat';
import {
  conversationKbIdsKey,
  readConversationKbIds,
  rememberConversationKbIds,
} from '@/utils/conversation-kb-ids';
import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
} from 'react';
import { useTranslation } from 'react-i18next';
import { HomeKnowledgePicker } from './home-knowledge-picker';
import { HomeModelPicker, HomeModelSetupHint } from './home-model-picker';
import { SessionProgress } from './session-progress';
import { HomeWelcome } from './home-welcome';
import { useExploreUrlParams } from '../hooks/use-explore-url-params';
import { useSendSessionMessage } from '../hooks/use-send-session-message';
import {
  NewSessionDraftKey,
  pairUploads,
  SessionDraft,
  swapSessionDraft,
} from '../utils/session-drafts';

// The reference of an answer that cites nothing.
const EMPTY_REFERENCE: IReferenceObject = { chunks: {}, doc_aggs: {} };

interface SessionChatProps {
  session?: IAgentLogResponse;
  sessionLoadFailed?: boolean;
  onRetrySession?: () => void;
}

interface SessionInputState {
  session?: IAgentLogResponse;
  sessionId?: string;
  isNew: boolean;
  isWaiting: boolean;
}

// A conversation reached from another site, or one a chat channel holds, is
// not the user's own to ask in.
function isReadOnlyConversation({
  session,
  sessionId,
}: Pick<SessionInputState, 'session' | 'sessionId'>) {
  return Boolean(
    session?.id === sessionId &&
      (session?.source === AgentSessionSource.ChatChannel ||
        session?.source === AgentSessionSource.EmbedWeb),
  );
}

function isSessionInputDisabled({
  session,
  sessionId,
  isNew,
  isWaiting,
}: SessionInputState) {
  const isSessionDetailPending = Boolean(
    sessionId && !isNew && session?.id !== sessionId,
  );
  return (
    isWaiting ||
    isReadOnlyConversation({ session, sessionId }) ||
    isSessionDetailPending
  );
}

export function SessionChat({
  session,
  sessionLoadFailed,
  onRetrySession,
}: SessionChatProps) {
  const { t } = useTranslation();
  const { data: userInfo } = useFetchUserInfo();
  const { data: tenantInfo } = useFetchTenantInfo();
  const { sessionId, isNew, setSessionId } = useExploreUrlParams();
  const isEmbedSession =
    session?.id === sessionId &&
    session?.source === AgentSessionSource.EmbedWeb;
  // The list holds a question typed in this view rather than messages loaded
  // from the session detail.
  const hasLocalQuestionRef = useRef(false);
  // Only the exact destination returned by creation inherits the first turn.
  const createdSessionRef = useRef<string>();

  // The conversation the input belongs to.
  const draftKey =
    isNew === 'true' || !sessionId ? NewSessionDraftKey : sessionId;

  // Knowledge bases the home assistant retrieves from. The page holds the
  // selection for the conversation, never the shared canvas, and a
  // conversation that has started remembers it in the browser for the user
  // and team that made it, so reopening it restores the selection.
  const tenantId = tenantInfo?.tenant_id;
  const userId = userInfo?.id;
  const kbStorageKey = useMemo(
    () =>
      tenantId && userId && draftKey !== NewSessionDraftKey
        ? conversationKbIdsKey({ tenantId, userId }, draftKey)
        : null,
    [draftKey, tenantId, userId],
  );
  const [kbIds, setKbIds] = useState<string[]>(() =>
    kbStorageKey ? readConversationKbIds(kbStorageKey) : [],
  );
  const handleKbIdsChange = useCallback(
    (next: string[]) => {
      setKbIds(next);
      if (kbStorageKey) {
        rememberConversationKbIds(kbStorageKey, next);
      }
    },
    [kbStorageKey],
  );

  // Model the home assistant answers with. An empty value keeps the canvas
  // default.
  const [llmId, setLlmId] = useState('');
  const sessionDraftsRef = useRef(new Map<string, SessionDraft>());
  const pendingUploads = useRef(new Map<File, symbol>());
  const owner = userId && tenantId ? JSON.stringify([userId, tenantId]) : null;
  const activeOwner = useRef(owner);

  const {
    value,
    derivedMessages,
    virtualizer,
    messageContainerRef,
    sendLoading,
    progressEvents,
    handleInputChange,
    handlePressEnter,
    stopOutputMessage,
    sendFormMessage,
    canvasInfo,
    findReferenceByMessageId,
    appendUploadResponseList,
    removeFile,
    parameterDialogVisible,
    handleParametersOk,
    beginInputs,
    shouldShowParameterDialog,
    setDerivedMessages,
    streamSessionId,
    requestedSessionId,
    reapplyStreamedAnswer,
    defaultLlmId,
    refreshHomeModel,
    checkingHomeModel,
    setValue,
    fileList,
    uploadResponseList,
    clearUploadResponseList,
    resumeQuestion,
  } = useSendSessionMessage(session, {
    draftOwner: owner,
    kbIds,
    llmId,
    // 工单 GLM复核-1223 P0-3: a send that settles while its session is in
    // the background keeps the drafts honest — success clears them,
    // failure hands the question back for a retry on return.
    onForeignSettled: (settledSessionId) => {
      if (activeOwner.current === owner && settledSessionId)
        sessionDraftsRef.current.delete(settledSessionId);
    },
    onForeignFailure: (failedSessionId, question) => {
      if (!failedSessionId || activeOwner.current !== owner) return;
      const draft = sessionDraftsRef.current.get(failedSessionId);
      sessionDraftsRef.current.set(failedSessionId, {
        text: draft?.text || question,
        uploads: draft?.uploads ?? [],
      });
    },
  });

  const { buildInputList, handleOk, isWaiting } = useAwaitComponentData({
    derivedMessages,
    sendFormMessage,
  });
  // The reference of an answer is made once and kept. Made in the render, a
  // new object of it reached the answer with every render of the page, which
  // took it for new documents to look up and rendered the page again, without
  // end: the answer was rebuilt dozens of times a second, and a citation in it
  // could not be hovered.
  const referenceCache = useRef(new WeakMap<object, IReferenceObject>());
  const referenceOf = useCallback((reference?: IReference) => {
    if (!reference || typeof reference !== 'object') {
      return EMPTY_REFERENCE;
    }
    let built = referenceCache.current.get(reference);
    if (!built) {
      built = buildReferenceObject(reference);
      referenceCache.current.set(reference, built);
    }
    return built;
  }, []);
  const inputDisabled = isSessionInputDisabled({
    session,
    sessionId,
    isNew: isNew === 'true',
    isWaiting,
  });
  // An in-flight stream only renders a loading state on the session it
  // belongs to, not on whichever session the user switched to. Before the
  // first SSE frame arrives the frame-carried session id is unknown, so
  // fall back to the session the request was sent to; only when neither
  // is known is the stream treated as belonging to the displayed session.
  const streamOwnerSessionId = streamSessionId ?? requestedSessionId;
  const isStreamingActiveSession =
    sendLoading &&
    (streamOwnerSessionId ? streamOwnerSessionId === sessionId : true);
  const historyPending =
    !!sessionId &&
    isNew !== 'true' &&
    session?.id !== sessionId &&
    !isStreamingActiveSession;
  const hasActiveSession = Boolean(
    sessionId || isNew || hasLocalQuestionRef.current,
  );
  // Which documents the messages carry, for their cards: no file shows twice.
  const messageDocuments = useMessageDocuments(
    useCarriedDocuments(derivedMessages),
  );
  // The questions asked in this conversation. The server binds each document
  // a turn asked for to the question that asked, and the history of the
  // conversation tells the id of each: the request key the page sent.
  const turnKey = useMemo(
    () =>
      derivedMessages
        .filter((message) => message.role === MessageType.User)
        .map((message) => message.id)
        .join('\n'),
    [derivedMessages],
  );
  const turns = useMemo(() => new Set(turnKey.split('\n')), [turnKey]);
  const newestTurn = useMemo(() => [...turns].at(-1), [turns]);
  // The documents those turns asked for that no message shows: one a tool is
  // still making, or one whose answer was cut off. They are found again after
  // the page was reloaded or the user signed in again, from the user's own
  // documents of this conversation.
  const turnTasks = useTurnDocumentTasks({
    sessionId,
    actor: owner ?? undefined,
    turns,
    shown: messageDocuments.carried,
    watching: isStreamingActiveSession,
    // A conversation reached from another site is not the user's own.
    enabled: !isEmbedSession,
  });
  const isHomeMode = canvasInfo?.canvas_category === AgentCategory.BuiltinAgent;
  const canvasId = canvasInfo?.id;
  // The home assistant is known by either sign the server or the sidebar gave:
  // the server attaches the home model to its canvas alone, and the sidebar
  // keeps its id from the last time it was opened. Every other built-in canvas
  // is one of the apps. The apps have no entry of their own, so a canvas
  // reached through an old link is told apart here, not by having been listed
  // in this browser before.
  const knownHomeCanvasId = useSyncExternalStore(
    subscribeBuiltinCanvasIds,
    getBuiltinHomeCanvasIdSnapshot,
  );
  const isHomeCanvas =
    isHomeMode &&
    Boolean(
      canvasInfo?.home_model || (canvasId && canvasId === knownHomeCanvasId),
    );
  const isAppCanvas = isHomeMode && !isHomeCanvas;
  const homeNeedsModel = Boolean(isHomeMode && !llmId && !defaultLlmId);
  // The conversation, as the server keeps it, ends with a question nothing
  // answered: its turn was cut off or failed. It is continued where it
  // stopped, under the key it was first sent with.
  const keptQuestion =
    session && session.id === sessionId
      ? unansweredQuestion(session.message)
      : undefined;
  const canContinue = Boolean(
    keptQuestion && !inputDisabled && !sendLoading && !homeNeedsModel,
  );
  // The list shows that question last too.
  const listEndsWithIt =
    keptQuestion?.id === unansweredQuestion(derivedMessages)?.id;
  const handleContinue = useCallback(
    () => (keptQuestion ? resumeQuestion(keptQuestion) : false),
    [keptQuestion, resumeQuestion],
  );
  const readOnlyConversation = isReadOnlyConversation({ session, sessionId });
  // The home assistant opens on a welcome screen and shows the
  // conversation once one is started.
  const builtinWelcome =
    isHomeMode && !sessionId && derivedMessages.length === 0;
  const inputAreaRef = useRef<HTMLDivElement>(null);

  // Keeps the sidebar on the assistant entry while the home canvas is open,
  // even when the canvas was reached by a direct link or a reload, and keeps
  // an app canvas off both that entry and the studio.
  useEffect(() => {
    if (!canvasId) {
      return;
    }
    if (isHomeCanvas) {
      rememberBuiltinHomeCanvasId(canvasId);
    } else if (isAppCanvas) {
      rememberBuiltinAppCanvasId(canvasId);
    }
  }, [canvasId, isAppCanvas, isHomeCanvas]);

  const { visible, hideModal, documentId, selectedChunk, clickDocumentButton } =
    useClickDrawer();

  // File upload
  const { uploadAgentFile, loading: isUploading } =
    useUploadAgentFileWithProgress();

  useEffect(() => {
    shouldShowParameterDialog();
  }, [shouldShowParameterDialog]);

  const shownDraftKeyRef = useRef(draftKey);
  // A question moved to a new conversation is typed into that conversation.
  const prefillRef = useRef<string | null>(null);

  // Which conversation the selection on screen belongs to, and where it can
  // be remembered (null until its user and team are known).
  const kbOwnerRef = useRef({ draftKey, storageKey: kbStorageKey });

  useLayoutEffect(() => {
    if (activeOwner.current === owner) return;
    const leavingAccount = activeOwner.current !== null;
    activeOwner.current = owner;
    pendingUploads.current.clear();
    sessionDraftsRef.current.clear();
    if (leavingAccount) {
      shownDraftKeyRef.current = draftKey;
      createdSessionRef.current = undefined;
      hasLocalQuestionRef.current = false;
      prefillRef.current = null;
      clearUploadResponseList();
      setValue('');
      setLlmId('');
      setKbIds(kbStorageKey ? readConversationKbIds(kbStorageKey) : []);
    }
  }, [owner, draftKey, clearUploadResponseList, setValue, kbStorageKey]);

  // The selection follows the conversation. One opened from the list brings
  // its own along; the conversation a first question creates takes what was
  // picked before it, as it takes the question. What was picked while the
  // user and team were still unknown is remembered once they are. This reads
  // the flag the draft swap below clears, so it has to run first.
  useLayoutEffect(() => {
    const owner = kbOwnerRef.current;
    if (owner.draftKey === draftKey && owner.storageKey === kbStorageKey) {
      return;
    }
    kbOwnerRef.current = { draftKey, storageKey: kbStorageKey };
    const keepsPicked =
      kbIds.length > 0 &&
      (createdSessionRef.current === draftKey ||
        (owner.draftKey === draftKey && owner.storageKey === null));
    if (keepsPicked) {
      if (kbStorageKey) {
        rememberConversationKbIds(kbStorageKey, kbIds);
      }
      return;
    }
    setKbIds(kbStorageKey ? readConversationKbIds(kbStorageKey) : []);
  }, [draftKey, kbIds, kbStorageKey]);

  // Selecting another session replaces the list with that session's detail,
  // and keeps what was typed and attached with the session it belongs to.
  useLayoutEffect(() => {
    if (shownDraftKeyRef.current !== draftKey) {
      const leftKey = shownDraftKeyRef.current;
      shownDraftKeyRef.current = draftKey;
      if (createdSessionRef.current === draftKey) {
        // The question left the input for the conversation just created.
        sessionDraftsRef.current.delete(leftKey);
      } else {
        const entered = swapSessionDraft(
          sessionDraftsRef.current,
          leftKey,
          draftKey,
          {
            text: value,
            // 工单 GLM复核-1223 P0-3: the attachments leave with their
            // session even while its send is in flight — a failed send
            // behind us must not lose them. A send that settles well clears
            // the draft through onForeignSettled.
            uploads: pairUploads(uploadResponseList, fileList),
          },
        );
        const prefill = prefillRef.current;
        prefillRef.current = null;
        setValue(prefill ?? entered?.text ?? '');
        clearUploadResponseList();
        if (entered?.uploads.length) {
          appendUploadResponseList(
            entered.uploads.map((x) => x.uploaded),
            entered.uploads.map((x) => x.file),
          );
        }
      }
    }
    const enteredCreated = createdSessionRef.current === draftKey;
    createdSessionRef.current = undefined;
    if (!enteredCreated) hasLocalQuestionRef.current = false;
  }, [sessionId, isNew]);

  const handleUploadFile: NonNullable<FileUploadProps['onUpload']> =
    useCallback(
      async (files, options) => {
        const token = Symbol();
        const pending = pendingUploads.current;
        for (const file of files) pending.set(file, token);
        try {
          const isCurrent = (file: File) =>
            activeOwner.current === owner && pending.get(file) === token;
          const ret = await uploadAgentFile({
            files,
            options,
            isCurrent,
            isVisible: () =>
              shownDraftKeyRef.current === draftKey &&
              activeOwner.current === owner,
          });
          if (ret?.code !== 0 || activeOwner.current !== owner) return;
          const records = completeUpload(ret.data, files.length);
          if (!records) {
            for (const file of files.filter(isCurrent))
              options.onError?.(file, new Error(t('chat.uploadFailed')));
            return;
          }
          // Match by File identity, not by name. A removed or superseded
          // upload must not reappear on completion.
          const pairs = pairUploads(records, files).filter(
            ({ file }) => pending.get(file) === token,
          );
          if (!pairs.length) return;
          if (shownDraftKeyRef.current === draftKey) {
            appendUploadResponseList(
              pairs.map((p) => p.uploaded),
              pairs.map((p) => p.file),
            );
          } else {
            const draft = sessionDraftsRef.current.get(draftKey);
            if (draft)
              sessionDraftsRef.current.set(draftKey, {
                ...draft,
                uploads: [...draft.uploads, ...pairs],
              });
          }
        } finally {
          for (const file of files)
            if (pending.get(file) === token) pending.delete(file);
        }
      },
      [appendUploadResponseList, uploadAgentFile, draftKey, owner, t],
    );

  // An edited question starts a conversation of its own, so the one it came
  // from keeps its answer.
  const canEditQuestion = !isEmbedSession && !isStreamingActiveSession;
  const handleEditQuestion = useCallback(
    (message: IMessage) => {
      prefillRef.current = message.content;
      setSessionId('', true);
    },
    [setSessionId],
  );

  // The session detail is fetched as soon as the created session is
  // selected, while its first turn is still running, so it cannot contain
  // the question and answer being streamed.
  useEffect(() => {
    if (hasLocalQuestionRef.current) {
      return;
    }
    if (sessionId && session?.id === sessionId && session?.message) {
      const messages = session.message;
      setDerivedMessages(messages as IMessage[]);
    }
  }, [session?.id, session?.message, sessionId, setDerivedMessages]);

  // Hydrating persisted messages replaces the streamed view, and the
  // persisted list cannot contain the answer that is still being
  // generated. When a stream owned by this session is in flight, ask the
  // send-message hook to re-apply the streamed answer on top of the
  // hydrated history — its replay effect only re-runs when a new frame
  // arrives, which can take a long time or never happen (the stream may
  // have finished while another session was displayed).
  useEffect(() => {
    if (isStreamingActiveSession) {
      reapplyStreamedAnswer();
    }
  }, [
    session?.message,
    sessionId,
    isStreamingActiveSession,
    reapplyStreamedAnswer,
  ]);

  useEffect(() => {
    if (!sessionId && !isNew && !hasLocalQuestionRef.current && !sendLoading) {
      setDerivedMessages([]);
    }
  }, [sessionId, isNew, sendLoading, setDerivedMessages]);

  const handleSessionPressEnter = useCallback(async () => {
    if (homeNeedsModel || sendLoading) {
      return false;
    }
    if (!value.trim()) {
      return handlePressEnter();
    }
    hasLocalQuestionRef.current = true;
    return handlePressEnter((createdId) => {
      createdSessionRef.current = createdId;
    });
  }, [handlePressEnter, value, homeNeedsModel, sendLoading]);

  return (
    <MessageDocumentsProvider documents={messageDocuments}>
      <section
        className={cn(
          'flex h-full min-h-0 flex-col gap-4',
          builtinWelcome &&
            'overflow-y-auto p-5 [&>*:first-child]:mt-auto [&>*:last-child]:mb-auto',
        )}
      >
        {builtinWelcome && (
          <HomeWelcome
            title={isAppCanvas ? canvasInfo?.title : undefined}
            description={
              isAppCanvas ? (canvasInfo?.description ?? undefined) : undefined
            }
          />
        )}

        {!builtinWelcome && !hasActiveSession && (
          <div className="flex-1 flex items-center justify-center text-text-secondary">
            {t('explore.noSessionSelected')}
          </div>
        )}

        {!builtinWelcome && hasActiveSession && (
          <div
            ref={messageContainerRef}
            className="scrollbar-auto min-h-0 flex-1 overflow-auto p-5"
          >
            {historyPending ? (
              <div
                role={sessionLoadFailed ? 'alert' : 'status'}
                className="flex h-full flex-col items-center justify-center gap-3 text-text-secondary"
                data-testid="agent-history-load-state"
              >
                {sessionLoadFailed ? (
                  <>
                    <span>{t('explore.historyLoadFailed')}</span>
                    <Button variant="outline" onClick={onRetrySession}>
                      {t('explore.home.retry')}
                    </Button>
                  </>
                ) : (
                  <span>{t('explore.historyLoading')}</span>
                )}
              </div>
            ) : derivedMessages.length === 0 ? (
              <div className="flex items-center justify-center h-full text-text-secondary">
                No messages in this session
              </div>
            ) : (
              <VirtualMessageList
                className="w-full pr-5"
                items={derivedMessages}
                virtualizer={virtualizer}
                renderItem={(message, i) => {
                  if (
                    message.role === MessageType.Assistant &&
                    (message.status === 'failed' ||
                      (!message.status &&
                        message.content?.startsWith('**ERROR**: ') &&
                        message.content.includes('Agent.Invoke: [GraphRunError]') &&
                        message.content.includes('network is unreachable') &&
                        !/[\r\n]/.test(message.content)))
                  ) {
                    return (
                      <p role="alert" className="py-2 text-state-error">
                        {t('explore.progress.interrupted')}
                      </p>
                    );
                  }
                  const inputList = buildInputList(message);
                  const hasUserFillUpInputs =
                    message.role === MessageType.Assistant &&
                    inputList.length > 0;
                  const canSubmitInputs =
                    !isEmbedSession && derivedMessages.length - 1 === i;

                  // Until the first word arrives, the conversation ends with the
                  // question or with an empty answer whose only sign of life is
                  // three dots: with a model on local hardware that is minutes
                  // of a screen that looks stuck. Say what is going on. It goes
                  // beside the message rather than inside it: an answer that
                  // has not started carries no data yet, and the message item
                  // shows children only for one that does.
                  const isLast = derivedMessages.length - 1 === i;
                  const waitingForAnswer =
                    isStreamingActiveSession &&
                    isLast &&
                    (message.role === MessageType.User || !message.content);
                  // A document the turn asked for that no message shows yet
                  // stands under its own question, and asks about itself.
                  const tasks =
                    message.role === MessageType.User
                      ? turnTasks.get(message.id)
                      : undefined;
                  // The conversation's last question is the one the server's
                  // record ends with, unanswered. A making of its turn that
                  // did not end well is tried again by continuing the turn,
                  // from its card: made again from the card, it would be a
                  // second document for one question.
                  const isOpenTurn =
                    message.role === MessageType.User &&
                    message.id === newestTurn &&
                    keptQuestion?.id === message.id;
                  const making = tasks?.some((task) =>
                    isGeneratedDocumentMaking(task.status),
                  );
                  const offersRetry = tasks?.some(
                    (task) =>
                      task.status === GeneratedDocumentStatus.Failed ||
                      task.status === GeneratedDocumentStatus.Expired,
                  );
                  // The question is continued from under itself only where
                  // nothing is making its document and no card offers that.
                  const continuing =
                    (isLast ||
                      (i === derivedMessages.length - 2 &&
                        derivedMessages[i + 1]?.status === 'failed')) &&
                    isOpenTurn &&
                    canContinue &&
                    listEndsWithIt &&
                    !making &&
                    !offersRetry;
                  return (
                    <>
                      <MessageItem
                        loading={
                          message.role === MessageType.Assistant &&
                          isStreamingActiveSession &&
                          derivedMessages.length - 1 === i
                        }
                        item={message}
                        nickname={userInfo.nickname}
                        avatar={userInfo.avatar}
                        avatarDialog={canvasInfo?.avatar || ''}
                        reference={
                          findReferenceByMessageId(message.id) ||
                          referenceOf(message.reference)
                        }
                        clickDocumentButton={clickDocumentButton}
                        index={i}
                        showLikeButton={false}
                        sendLoading={isStreamingActiveSession}
                        editMessage={
                          canEditQuestion ? handleEditQuestion : undefined
                        }
                        showLog={false}
                      >
                        {hasUserFillUpInputs && canSubmitInputs && (
                          <DebugContent
                            parameters={inputList}
                            message={message}
                            ok={handleOk(message)}
                            isNext={false}
                            btnText={t('common.submit')}
                          ></DebugContent>
                        )}
                        {hasUserFillUpInputs && !canSubmitInputs && (
                          <div>
                            <MarkdownContent
                              content={message?.data?.tips}
                              loading={false}
                            ></MarkdownContent>
                            <div>
                              {inputList.map((item) => (
                                <div key={item.key}>{item.value}</div>
                              ))}
                            </div>
                          </div>
                        )}
                      </MessageItem>
                      {tasks && tasks.length > 0 && (
                        <div className="space-y-3 py-2 pr-5 md:pl-[5.5rem]">
                          {tasks.map((task) => (
                            <GeneratedDocumentCard
                              key={task.id}
                              documentId={task.id}
                              snapshot={task}
                              openTurn={
                                isOpenTurn && !readOnlyConversation
                                  ? { resume: handleContinue, busy: !canContinue }
                                  : undefined
                              }
                            />
                          ))}
                        </div>
                      )}
                      {continuing && keptQuestion && (
                        <UnansweredQuestion
                          question={keptQuestion}
                          onResume={resumeQuestion}
                        />
                      )}
                      {waitingForAnswer && !isHomeMode && <AnswerWaiting />}
                    </>
                  );
                }}
              />
            )}
          </div>
        )}
        <div
          ref={inputAreaRef}
          className={cn(
            'w-full',
            builtinWelcome ? 'mx-auto max-w-3xl' : 'px-5 pb-5',
          )}
        >
          {isHomeMode && sendLoading && (
            <SessionProgress
              events={isStreamingActiveSession ? progressEvents : undefined}
              owner={streamOwnerSessionId}
              tasks={
                isStreamingActiveSession && newestTurn
                  ? turnTasks.get(newestTurn)
                  : undefined
              }
              onReturn={
                streamOwnerSessionId && !isStreamingActiveSession
                  ? () => setSessionId(streamOwnerSessionId)
                  : undefined
              }
            />
          )}
          {isHomeMode && (
            <div
              className="mb-4 flex flex-wrap items-start gap-2"
              data-testid="home-chat-tools"
            >
              <HomeKnowledgePicker
                value={kbIds}
                onChange={handleKbIdsChange}
                disabled={inputDisabled || sendLoading}
              />
              <div className="flex min-w-0 flex-col items-start gap-1">
                <HomeModelPicker
                  value={llmId || defaultLlmId}
                  onChange={setLlmId}
                  disabled={inputDisabled || sendLoading}
                />
                <HomeModelSetupHint
                  visible={homeNeedsModel}
                  unavailable={canvasInfo?.home_model?.state === 'unavailable'}
                  refresh={refreshHomeModel}
                  checking={checkingHomeModel}
                  source={
                    !llmId && !homeNeedsModel
                      ? canvasInfo?.home_model?.source
                      : undefined
                  }
                />
              </div>
            </div>
          )}
          {/* The SSE stream and its message state are shared by every
              session of this canvas, so the input stays disabled while any
              session is streaming: a second concurrent stream would
              interleave its frames into the same answer list. */}
          <NextMessageInput
            key={JSON.stringify([owner, draftKey])}
            uploadedFiles={fileList}
            value={value}
            sendLoading={isHomeMode ? isStreamingActiveSession : sendLoading}
            disabled={
              inputDisabled ||
              (isHomeMode && sendLoading && !isStreamingActiveSession)
            }
            sendDisabled={sendLoading || inputDisabled || homeNeedsModel}
            isUploading={isUploading || isWaiting}
            onPressEnter={handleSessionPressEnter}
            onInputChange={handleInputChange}
            stopOutputMessage={stopOutputMessage}
            onUpload={handleUploadFile}
            removeFile={(file) => {
              pendingUploads.current.delete(file);
              removeFile(file);
            }}
            conversationId={sessionId ?? ''}
          />
          {builtinWelcome &&
            !isAppCanvas &&
            !inputDisabled &&
            !sendLoading &&
            !isUploading &&
            !value.trim() &&
            !fileList.length && (
              <div className="mt-4 flex flex-wrap justify-center gap-2">
                {(['policy', 'summary', 'report'] as const).map((kind) => (
                  <button
                    key={kind}
                    type="button"
                    className="rounded-full border border-border-button px-3 py-1.5 text-sm text-text-secondary hover:bg-bg-card hover:text-text-primary"
                    onClick={() => {
                      setValue(t(`explore.home.${kind}Prompt`));
                      inputAreaRef.current?.querySelector('textarea')?.focus();
                    }}
                  >
                    {t(`explore.home.${kind}`)}
                  </button>
                ))}
              </div>
            )}
        </div>
      </section>

      {!isEmbedSession && parameterDialogVisible && beginInputs.length > 0 && (
        <ParameterDialog
          ok={handleParametersOk}
          data={beginInputs.reduce(
            (acc, item) => {
              const { key, ...rest } = item;
              acc[key] = rest;
              return acc;
            },
            {} as Record<string, Omit<BeginQuery, 'key'>>,
          )}
        />
      )}

      {visible && (
        <PdfSheet
          visible={visible}
          hideModal={hideModal}
          documentId={documentId}
          chunk={selectedChunk}
        />
      )}
    </MessageDocumentsProvider>
  );
}

// What the conversation shows while an answer is on its way but has not
// started: three dots alone do not say whether to keep waiting or to give up.
function AnswerWaiting() {
  const { t } = useTranslation();
  return (
    <div
      role="status"
      data-testid="answer-waiting"
      className="flex flex-col items-start gap-1 py-2 pr-5 text-sm text-text-secondary md:pl-[5.5rem]"
    >
      <span>{t('explore.answering')}</span>
      <span className="text-xs">{t('explore.answeringSlowHint')}</span>
    </div>
  );
}

// What stands under a question the conversation ends with and nothing
// answered: its turn is continued where it stopped.
function UnansweredQuestion({
  question,
  onResume,
}: {
  question: { content: string; id: string };
  onResume: (question: { content: string; id: string }) => unknown;
}) {
  const { t } = useTranslation();
  const handleResume = useCallback(() => onResume(question), [onResume, question]);
  return (
    <div
      className="flex flex-wrap items-center gap-3 py-2 pr-5 text-sm text-text-secondary md:pl-[5.5rem]"
    >
      <span>{t('explore.unansweredTip')}</span>
      <Button
        variant="outline"
        size="sm"
        onClick={handleResume}
        data-testid="unanswered-resume"
      >
        {t('explore.unansweredResume')}
      </Button>
    </div>
  );
}
