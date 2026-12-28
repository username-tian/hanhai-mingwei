import { GeneratedDocumentCard } from '@/components/document-download-button';
import { useShownDocuments } from '@/components/document-download-button/conversation-documents';
import { groupGeneratedDocumentFamilies } from '@/components/document-download-button/generated-document-utils';
import { Button } from '@/components/ui/button';
import {
  GeneratedDocumentKeys,
  useAnotherReplyWord,
  useFetchGeneratedDocuments,
} from '@/hooks/use-generated-document-request';
import { useQueryClient } from '@tanstack/react-query';
import type { IStartReplyWordDocumentRequest } from '@/interfaces/request/generated-document';
import { startReplyWordDocument } from '@/services/generated-document-service';
import { removeThinkSection } from '@/utils/chat';
import { useCallback, useMemo, useRef, useState, type ComponentProps } from 'react';
import { useTranslation } from 'react-i18next';

const resumableStatuses = new Set(['pending', 'running', 'ready', 'failed']);
const opaqueID = /^[A-Za-z0-9_-]{1,128}$/;
const historyParams = (session_id: string) => ({ session_id, page_size: 8 });

type AnotherWord = NonNullable<
  ComponentProps<typeof GeneratedDocumentCard>['anotherWord']
>;

type StartWord = (
  input: IStartReplyWordDocumentRequest,
) => Promise<{ data: { code: number; data?: { id?: unknown; status?: unknown } } }>;

export function prepareReplyWordText(reply: string) {
  return removeThinkSection(reply)
    .replace(/<retrieving>[\s\S]*?(?:<\/retrieving>|$)/g, '')
    .trim();
}

export async function createWordFromReply(
  { chat_id, session_id, message_id }: IStartReplyWordDocumentRequest,
  start: StartWord = startReplyWordDocument,
): Promise<string> {
  if (![chat_id, session_id, message_id].every((id) => opaqueID.test(id))) {
    throw new Error('The reply cannot be used to create a Word draft.');
  }

  try {
    const response = await start({ chat_id, session_id, message_id });
    const result = response.data.data;
    if (
      response.data.code === 0 &&
      typeof result?.id === 'string' &&
      /^[A-Za-z0-9_-]{1,128}$/.test(result.id) &&
      typeof result.status === 'string' &&
      resumableStatuses.has(result.status)
    ) {
      return result.id;
    }
  } catch {
    // Never retain or surface the request body from a transport error.
  }
  throw new Error('The Word draft could not be submitted.');
}

export function useWordDraftAction(
  create: (source: IStartReplyWordDocumentRequest) => Promise<string> = createWordFromReply,
) {
  const [status, setStatus] = useState<'idle' | 'working' | 'failed'>('idle');
  const [documentId, setDocumentId] = useState<string>();
  const lock = useRef<Promise<string | null> | null>(null);
  const run = useCallback(
    (source: IStartReplyWordDocumentRequest): Promise<string | null> => {
      if (lock.current) return lock.current;
      setStatus('working');
      const task = Promise.resolve()
        .then(() => create(source))
        .then((id) => {
          setDocumentId(id);
          setStatus('idle');
          return id;
        })
        .catch(() => {
          setStatus('failed');
          return null;
        })
        .finally(() => {
          lock.current = null;
        });
      lock.current = task;
      return task;
    },
    [create],
  );
  return { documentId, run, status };
}

export function ReplyWordAction({
  source,
  actorId,
  onCreated,
  anotherWord,
}: {
  source: IStartReplyWordDocumentRequest;
  actorId: string;
  onCreated?: (id: string) => void;
  anotherWord?: AnotherWord;
}) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const { documentId, run, status } = useWordDraftAction();

  const submit = async () => {
    const id = await run(source);
    if (id) {
      onCreated?.(id);
      void client.invalidateQueries({
        queryKey: [...GeneratedDocumentKeys.list(historyParams(source.session_id)), actorId],
      });
    }
  };

  if (documentId) {
    return (
      <GeneratedDocumentCard documentId={documentId} anotherWord={anotherWord} />
    );
  }
  return (
    <div className="space-y-1">
      <Button
        type="button"
        variant="outline"
        size="sm"
        disabled={status === 'working'}
        onClick={() => void submit()}
      >
        {t(
          status === 'working'
            ? 'generatedDocument.creatingWordFromReply'
            : 'generatedDocument.createWordFromReply',
        )}
      </Button>
      {status === 'failed' && (
        <p className="text-sm text-text-secondary" role="alert">
          {t('generatedDocument.createWordFromReplyFailed')}
        </p>
      )}
    </div>
  );
}

/** Files remain reachable even after the latest answer changes or the page reloads. */
export function ConversationWordDrafts({
  conversationId,
  actorId,
  activeDocumentId,
  replyWord,
}: {
  conversationId: string;
  actorId: string;
  activeDocumentId?: string;
  /** The Word of the reply this block is under, where the list shows its
   *  family: the card there offers another Word of the reply too. */
  replyWord?: { message_id: string; anotherWord: AnotherWord };
}) {
  const { t } = useTranslation();
  const { carried: messageDocuments } = useShownDocuments();
  const { documents, isError, refetch } = useFetchGeneratedDocuments(
    historyParams(conversationId),
    actorId,
  );
  if (isError) {
    return (
      <Button type="button" variant="outline" size="sm" onClick={() => void refetch()}>
        {t('generatedDocument.retryConversationFiles')}
      </Button>
    );
  }
  // One card for each family of versions, by its newest. None for a family a
  // message carries: its card in that message shows the family. The draft made
  // from the reply above is left out too, while its own card shows it. A
  // version made from a card of this list takes nothing out of it.
  const history = groupGeneratedDocumentFamilies(documents ?? [])
    .filter(
      (family) =>
        !family.some(
          (doc) => doc.id === activeDocumentId || messageDocuments.has(doc.id),
        ),
    )
    .map((family) => ({
      newest: family[0],
      ofReply:
        replyWord !== undefined &&
        family.some((doc) => doc.message_id === replyWord.message_id),
    }));
  if (!history.length) return null;
  return (
    <details className="max-h-64 overflow-auto">
      <summary className="cursor-pointer">{t('generatedDocument.conversationFiles')}</summary>
      <div className="space-y-2 pt-2">
        {history.map(({ newest, ofReply }) => (
          <GeneratedDocumentCard
            key={newest.id}
            documentId={newest.id}
            snapshot={newest}
            anotherWord={ofReply ? replyWord?.anotherWord : undefined}
          />
        ))}
      </div>
    </details>
  );
}

/** An inline card only suppresses its own duplicate for this mounted reply. */
export function ChatWordDocuments({
  actorId,
  conversationId,
  source,
}: {
  actorId: string;
  conversationId: string;
  source?: IStartReplyWordDocumentRequest;
}) {
  const [activeDocumentId, setActiveDocumentId] = useState<string>();
  const { mutateAsync: askAnother, isPending: asking } = useAnotherReplyWord(actorId);
  // One asking for another Word of the reply, wherever its card is shown:
  // under the reply, or in the list of the conversation's files.
  const anotherWord = useMemo(
    () => (source ? { again: () => askAnother(source), busy: asking } : undefined),
    [askAnother, asking, source],
  );
  return (
    <>
      {source && (
        <div className="px-5">
          <ReplyWordAction
            actorId={actorId}
            source={source}
            onCreated={setActiveDocumentId}
            anotherWord={anotherWord}
          />
        </div>
      )}
      <div className="px-5">
        <ConversationWordDrafts
          actorId={actorId}
          conversationId={conversationId}
          activeDocumentId={activeDocumentId}
          replyWord={
            source && anotherWord
              ? { message_id: source.message_id, anotherWord }
              : undefined
          }
        />
      </div>
    </>
  );
}
