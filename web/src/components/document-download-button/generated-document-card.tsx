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

import { Collapse } from '@/components/collapse';
import { TruncatedText } from '@/components/truncated-text';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import message from '@/components/ui/message';
import { useFetchDatasetsByIds } from '@/hooks/use-knowledge-request';
import {
  useDownloadGeneratedDocument,
  useFetchGeneratedDocument,
  useFetchGeneratedDocumentVersions,
  useGeneratedDocumentPolling,
  useRemakeGeneratedDocument,
  useReviseGeneratedDocument,
} from '@/hooks/use-generated-document-request';
import {
  GeneratedDocument,
  GeneratedDocumentStatus,
  isGeneratedDocumentMaking,
} from '@/interfaces/database/generated-document';
import { IReviseGeneratedDocumentRequest } from '@/interfaces/request/generated-document';
import { cn } from '@/lib/utils';
import { Routes } from '@/routes';
import { formatFileSize } from '@/utils/common-util';
import { formatDate } from '@/utils/date';
import {
  getGeneratedDocumentErrorMessage,
  getGeneratedDocumentFailureText,
  isDocumentAccessLost,
  toGeneratedDocumentError,
} from '@/utils/generated-document-error';
import {
  ChevronLeft,
  ChevronRight,
  CircleAlert,
  CopyPlus,
  Download,
  FileText,
  FolderCheck,
  LoaderCircle,
  PenLine,
  RefreshCw,
} from 'lucide-react';
import { ReactNode, useCallback, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useShownDocuments } from './conversation-documents';
import {
  GeneratedDocumentMaking,
  GeneratedDocumentStoppedAt,
  GeneratedDocumentSteps,
} from './generated-document-making';
import { GeneratedDocumentPages } from './generated-document-pages';
import {
  canRemakeGeneratedDocument,
  canReviseGeneratedDocument,
  getGeneratedDocumentMaking,
  getGeneratedDocumentPageCount,
  getGeneratedDocumentStatusName,
  isGeneratedDocumentInterrupted,
  isGeneratedDocumentTimeSet,
  parseGeneratedDocumentSavedTo,
} from './generated-document-utils';
import { ReviseGeneratedDocumentDialog } from './revise-generated-document-dialog';
import { SaveGeneratedDocumentDialog } from './save-generated-document-dialog';

interface GeneratedDocumentCardProps {
  documentId: string;
  /** What the message carried about the document. It is shown at once, until
   *  the document is read back. */
  snapshot?: GeneratedDocument;
  className?: string;
  /** A page shared with others shows the document and offers nothing that
   *  would change it. */
  readOnly?: boolean;
  /** The question that asked for the document is the conversation's last and
   *  has no answer yet. A making of its turn that did not end well is then
   *  tried again by continuing that turn, under the key the question was
   *  first sent with: made again from the card, it would be a second document
   *  for one question. `busy` while the turn cannot be continued now. */
  openTurn?: { resume: () => void; busy: boolean };
  /** The Word of a chat reply. Asked for another on purpose, the reply's next
   *  Word is made from the same reply and shown here as a version of this
   *  one, which is left as it was. `busy` while that asking is on its way. */
  anotherWord?: { again: () => Promise<GeneratedDocument>; busy: boolean };
}

// The text of a button may be a sentence (an answer the model asks the user to
// choose): it wraps instead of running out of the card.
const WrappingButtonClassName =
  'h-auto min-h-7 max-w-full shrink whitespace-normal py-1 text-left break-words';

type Translate = ReturnType<typeof useTranslation>['t'];

/** Says how long the file is kept: for good once it is saved, else until it
 *  expires. Nothing is said of a file that is already gone. */
function getDocumentKeptText(
  document: GeneratedDocument,
  t: Translate,
): string {
  if (document.status !== GeneratedDocumentStatus.Ready) {
    return '';
  }
  if (document.saved) {
    return t('generatedDocument.savedTip');
  }
  return isGeneratedDocumentTimeSet(document.expires_at)
    ? t('generatedDocument.keptUntil', {
        time: formatDate(document.expires_at),
      })
    : '';
}

/** Where a saved document was saved to, in words. */
function SavedDestination({ document }: { document: GeneratedDocument }) {
  const { t } = useTranslation();
  const { datasetIds } = useMemo(
    () => parseGeneratedDocumentSavedTo(document.saved_to),
    [document.saved_to],
  );
  const { data: datasets } = useFetchDatasetsByIds(datasetIds);

  if (datasetIds.length === 0) {
    return (
      <Button variant="link" asLink to={Routes.Files} className="h-auto p-0">
        {t('generatedDocument.savedToFiles')}
      </Button>
    );
  }
  const names = (datasets ?? []).map((dataset) => dataset.name);
  return (
    <span className="break-words">
      {names.length > 0
        ? t('generatedDocument.savedToDataset', {
            names: names.join(t('generatedDocument.nameSeparator')),
          })
        : t('generatedDocument.savedToDatasetCount', {
            count: datasetIds.length,
          })}
    </span>
  );
}

/** A line the server wrote (a change, an issue): it may be as long as a
 *  sentence, so it wraps. */
function ServerText({ children }: { children: ReactNode }) {
  return (
    <div className="break-words text-sm text-text-primary">{children}</div>
  );
}

/** The card of one document the document pipeline made: its pages, what is
 *  wrong with them, what a revision changed, and what the user can do next.
 *  A revision and a remake are each a document of their own; the card shows
 *  the newest of them and steps back to the ones before, unless another card
 *  of the conversation shows that version as its own: then this one stays on
 *  the version it was given with. A message's export is such a document too,
 *  and has the same card. */
export function GeneratedDocumentCard({
  documentId,
  snapshot,
  className,
  readOnly = false,
  openTurn,
  anotherWord,
}: GeneratedDocumentCardProps) {
  const { t } = useTranslation();
  const { carried, madeBy, made } = useShownDocuments();
  const [chain, setChain] = useState({
    root: documentId,
    pending: [] as string[],
    // Set once a version was chosen, by a step or by a revision made.
    current: undefined as string | undefined,
  });
  const {
    data: versions,
    error: versionsError,
    refetch: retryVersions,
  } = useFetchGeneratedDocumentVersions(documentId, {
    enabled: !readOnly,
  });
  // What the server keeps counts only as the chain of this very document.
  const keptIds = useMemo(() => {
    if (readOnly) return [];
    const kept = (versions ?? []).map((version) => version.id);
    return kept.includes(documentId) ? kept : [];
  }, [documentId, readOnly, versions]);
  // Only newly created versions need a local bridge until the first
  // server acknowledgement. Never keep a copy of browsed history: it can
  // shrink when permissions change.
  if (chain.root !== documentId || (readOnly && (chain.pending.length || chain.current))) {
    setChain({ root: documentId, pending: [], current: undefined });
  } else if (chain.pending.some((id) => keptIds.includes(id))) {
    setChain({
      ...chain,
      pending: chain.pending.filter((id) => !keptIds.includes(id)),
    });
  }
  // The card may be reused for another document; then the chain starts over.
  const ids = useMemo(
    () => [
      ...new Set([
        ...keptIds,
        documentId,
        ...(!readOnly && chain.root === documentId ? chain.pending : []),
      ]),
    ],
    [chain, documentId, keptIds, readOnly],
  );
  // Until a version is chosen, the newest is shown. Not when another card of
  // the conversation shows that version as its own: its card has it, and this
  // one stays on the version it was given with, so that no file shows twice.
  const current =
    !readOnly && chain.root === documentId ? chain.current : undefined;
  const newestId = ids[ids.length - 1];
  // After reopening a conversation, an edit made from a card has no new
  // message of its own. Only the closest message in its parent chain should
  // advance to it. Otherwise every older card switches to the same file.
  const shownByAnotherCard = useMemo(() => {
    if (readOnly || newestId === documentId) return false;
    if (carried.has(newestId)) return true;
    const originalCard = madeBy.get(newestId);
    if (originalCard) return originalCard !== documentId;
    if (!versions || carried.size < 2) return false;
    const parents = new Map(versions.map((v) => [v.id, v.parent_id]));
    let parent = parents.get(newestId);
    while (parent && parents.has(parent)) {
      if (carried.has(parent)) return parent !== documentId;
      const next = parents.get(parent);
      parents.delete(parent);
      parent = next;
    }
    // Older records may have an incomplete parent chain.
    const last = [...keptIds].reverse().find((id) => carried.has(id));
    return !!last && last !== documentId;
  }, [carried, documentId, keptIds, madeBy, newestId, readOnly, versions]);
  const position = current
    ? ids.indexOf(ids.includes(current) ? current : documentId)
    : shownByAnotherCard
      ? Math.max(0, ids.indexOf(documentId))
      : ids.length - 1;
  const currentId = ids[position];
  // The version a revision started, if that is what was started last: a
  // remake makes a version of its own too, which names its document as its
  // parent, and is no revision.
  const [revision, setRevision] = useState<string>();

  const {
    data: fetchedDocument,
    error: readError,
    refetch: retryRead,
  } = useFetchGeneratedDocument(currentId, {
    enabled: !readOnly,
    initialData: !readOnly && currentId === documentId ? snapshot : undefined,
  });
  // A read-only message may only show the snapshot granted by its own response.
  // Disabling a query alone still exposes its cached result.
  const document = readOnly ? snapshot : fetchedDocument;
  const accessLost =
    isDocumentAccessLost(readError) || isDocumentAccessLost(versionsError);
  const making = isGeneratedDocumentMaking(document?.status);
  const { failure, retry } = useGeneratedDocumentPolling(
    currentId,
    !readOnly && making && !accessLost,
  );

  const { mutateAsync: revise, isPending: revising } =
    useReviseGeneratedDocument();
  const { mutateAsync: remake, isPending: remaking } =
    useRemakeGeneratedDocument();
  const { download, loading: downloading } = useDownloadGeneratedDocument();
  const [saveOpen, setSaveOpen] = useState(false);
  const [reviseOpen, setReviseOpen] = useState(false);
  // Nothing is started while a version is being made: the server refuses to
  // revise a document that is not finished. Nor while another Word of the
  // reply is asked for.
  const working = making || revising || remaking || Boolean(anotherWord?.busy);

  const showNewest = useCallback(
    (id: string) => {
      made(id, documentId);
      setChain((old) => ({
        root: documentId,
        pending: [...(old.root === documentId ? old.pending : []), id],
        current: id,
      }));
    },
    [documentId, made],
  );
  const stepVersion = useCallback(
    (step: number) => {
      const next = Math.min(ids.length - 1, Math.max(0, position + step));
      setChain((old) => ({ ...old, current: ids[next] }));
    },
    [ids, position],
  );

  const sayError = useCallback(
    (error: unknown) =>
      message.error(
        getGeneratedDocumentErrorMessage(toGeneratedDocumentError(error), t),
      ),
    [t],
  );

  const revisionTarget =
    document?.status === GeneratedDocumentStatus.Clarify
      ? document.parent_id
      : currentId;
  const handleRevise = useCallback(
    async (data: IReviseGeneratedDocumentRequest) => {
      try {
        if (!revisionTarget) return;
        const next = await revise({ documentId: revisionTarget, ...data });
        setRevision(next.id);
        showNewest(next.id);
      } catch (error) {
        sayError(error);
      }
    },
    [revisionTarget, revise, sayError, showNewest],
  );
  const handleTag = useCallback(
    (label: string) => handleRevise({ tags: [label] }),
    [handleRevise],
  );
  const handleAnswer = useCallback(
    (answer: string) => handleRevise({ feedback: answer }),
    [handleRevise],
  );

  const handleRemake = useCallback(async () => {
    if (!document) {
      return;
    }
    try {
      const next = await remake(document);
      setRevision(undefined);
      showNewest(next.id);
    } catch (error) {
      sayError(error);
    }
  }, [document, remake, sayError, showNewest]);

  const handleAnotherWord = useCallback(async () => {
    if (!anotherWord) {
      return;
    }
    try {
      const next = await anotherWord.again();
      setRevision(undefined);
      showNewest(next.id);
    } catch (error) {
      sayError(error);
    }
  }, [anotherWord, sayError, showNewest]);

  // A Word export starts with just its id. A failed first read has no
  // snapshot to poll, so retry the read without creating another export.
  const refusal = isDocumentAccessLost(versionsError)
    ? versionsError
    : isDocumentAccessLost(failure)
      ? failure
      : readError;
  if (
    !readOnly &&
    (accessLost || isDocumentAccessLost(failure) || (!document && readError))
  ) {
    return (
      <div
        className={cn(
          'flex items-center gap-2 text-sm text-state-error',
          className,
        )}
        role="alert"
        data-testid={making ? 'generated-document-polling-failure' : undefined}
      >
        <CircleAlert className="size-4 shrink-0" />
        <span className="min-w-0 break-words">
          {getGeneratedDocumentErrorMessage(
            toGeneratedDocumentError(refusal),
            t,
          )}
        </span>
        <Button
          variant="ghost"
          size="sm"
          onClick={() => {
            if (failure) retry();
            if (versionsError) void retryVersions();
            void retryRead();
          }}
        >
          {t('generatedDocument.retry')}
        </Button>
      </div>
    );
  }

  if (!document) {
    return (
      <div
        className={cn(
          'flex items-center gap-3 rounded-lg border bg-background-card p-4',
          className,
        )}
        role="status"
        data-testid="generated-document-loading"
      >
        <LoaderCircle className="size-5 animate-spin text-text-secondary" />
      </div>
    );
  }

  const { question, tags } = document;
  const changes = document.changes ?? [];
  const issues = document.issues ?? [];
  const notes = document.notes ?? [];
  const isReady = document.status === GeneratedDocumentStatus.Ready;
  const isFailed = document.status === GeneratedDocumentStatus.Failed;
  const isExpired = document.status === GeneratedDocumentStatus.Expired;
  const interrupted = isGeneratedDocumentInterrupted(document);
  // What the server takes of this document: text that was only written to a
  // file is not revised.
  const canRevise = canReviseGeneratedDocument(document);
  const canRemake = canRemakeGeneratedDocument(document);
  const title =
    document.filename || document.request || t('generatedDocument.untitled');
  const pageCount = getGeneratedDocumentPageCount(document.pages);
  const meta = [
    t(`generatedDocument.format.${document.format ?? 'unknown'}`),
    pageCount > 0 && t('generatedDocument.pageCount', { count: pageCount }),
    document.size > 0 && formatFileSize(document.size),
    getDocumentKeptText(document, t),
  ].filter(Boolean);

  return (
    <div
      className={cn(
        'space-y-3 rounded-lg border bg-background-card p-4',
        className,
      )}
      data-testid="generated-document-card"
      data-status={document.status}
    >
      <div className="flex items-start gap-3">
        <div className="shrink-0 rounded-lg bg-accent-primary/10 p-2">
          <FileText className="size-6 text-accent-primary" />
        </div>
        <div className="min-w-0 flex-1">
          <TruncatedText
            className="break-words font-medium text-sm"
            tooltip={title}
            testId="generated-document-title"
          >
            {title}
          </TruncatedText>
          {meta.length > 0 && (
            <div className="break-words text-xs text-text-secondary">
              {meta.join(' · ')}
            </div>
          )}
          <div className="mt-1 flex flex-wrap items-center gap-1.5">
            <Badge variant="secondary">
              {t(
                `generatedDocument.status.${getGeneratedDocumentStatusName(document)}`,
              )}
            </Badge>
            {!readOnly && document.saved && (
              <Badge variant="success">
                <FolderCheck className="mr-1 size-3" />
                {t('generatedDocument.status.saved')}
              </Badge>
            )}
          </div>
        </div>
      </div>

      {making && (
        <GeneratedDocumentMaking
          document={document}
          untold={
            document.parent_id && revision === currentId
              ? t('generatedDocument.revising')
              : t('generatedDocument.generating')
          }
        />
      )}

      {failure && (
        <div
          className="flex items-center gap-2 text-sm text-state-error"
          role="alert"
          data-testid="generated-document-polling-failure"
        >
          <CircleAlert className="size-4 shrink-0" />
          <span className="min-w-0 break-words">
            {getGeneratedDocumentErrorMessage(failure, t)}
          </span>
          <Button variant="ghost" size="sm" onClick={retry}>
            {t('generatedDocument.retry')}
          </Button>
        </div>
      )}

      {isFailed && (
        <div className="space-y-2" data-testid="generated-document-failed">
          {interrupted ? (
            // Said of what the server keeps of the failure, and not of its
            // reason: that is in the server's own words and does not say why
            // the making stopped.
            <div
              role="alert"
              className="flex items-start gap-2 text-sm text-state-error"
              data-testid="generated-document-interrupted"
            >
              <CircleAlert className="mt-0.5 size-4 shrink-0" />
              <span className="min-w-0 break-words">
                {t('generatedDocument.interrupted')}
              </span>
            </div>
          ) : (
            <div
              role="alert"
              className="flex items-start gap-2 text-sm text-state-error"
            >
              <CircleAlert className="mt-0.5 size-4 shrink-0" />
              <span className="min-w-0 break-words">
                {getGeneratedDocumentFailureText(document.error, t)}
              </span>
            </div>
          )}
          {/* Where the making stopped, and the steps it had entered, stay. */}
          <GeneratedDocumentStoppedAt document={document} />
          {interrupted && (
            <GeneratedDocumentSteps
              steps={getGeneratedDocumentMaking(document).steps}
            />
          )}
          {/* The failed try is tried again: by the turn of the question where
              that is still open, else made again by the server from what was
              asked for it, as a version of its own. */}
          {!readOnly && (openTurn || canRemake) && (
            <Button
              variant="secondary"
              size="sm"
              disabled={working || Boolean(openTurn?.busy)}
              loading={!openTurn && remaking}
              onClick={openTurn ? openTurn.resume : handleRemake}
            >
              <RefreshCw />
              {openTurn || interrupted
                ? t('generatedDocument.retry')
                : t('generatedDocument.remake')}
            </Button>
          )}
        </div>
      )}

      {isExpired && (
        <div className="space-y-2" data-testid="generated-document-expired">
          <div className="text-sm text-text-secondary">
            {t('generatedDocument.expiredTip')}
          </div>
          {!readOnly && (openTurn || canRemake) && (
            <Button
              variant="secondary"
              size="sm"
              disabled={working || Boolean(openTurn?.busy)}
              loading={!openTurn && remaking}
              onClick={openTurn ? openTurn.resume : handleRemake}
            >
              <RefreshCw />
              {openTurn
                ? t('generatedDocument.retry')
                : t('generatedDocument.remake')}
            </Button>
          )}
        </div>
      )}

      {(isReady || document.status === GeneratedDocumentStatus.Clarify) && (
        <>
          <GeneratedDocumentPages
            pages={document.pages ?? []}
            kind={document.kind}
            compact
          />
          {notes.length > 0 && (
            <ul className="space-y-1 text-xs text-text-secondary">
              {notes.map((note, index) => (
                <li key={index} className="break-words">
                  {note}
                </li>
              ))}
            </ul>
          )}
          {issues.length > 0 && (
            <Collapse
              title={t('generatedDocument.issues', { count: issues.length })}
            >
              <ul className="space-y-1.5">
                {issues.map((issue, index) => (
                  <li key={index}>
                    <ServerText>{issue}</ServerText>
                  </li>
                ))}
              </ul>
            </Collapse>
          )}
          {changes.length > 0 && (
            <section data-testid="generated-document-changes">
              <div className="text-xs text-text-secondary">
                {t('generatedDocument.changes')}
              </div>
              <ul className="mt-1.5 space-y-2">
                {changes.map((change, index) => (
                  <li key={index}>
                    <ServerText>{change.what}</ServerText>
                    {change.why && (
                      <div className="break-words text-xs text-text-secondary">
                        {t('generatedDocument.changeWhy')}
                        {change.why}
                      </div>
                    )}
                  </li>
                ))}
              </ul>
            </section>
          )}
          {tags && tags.length > 0 && !readOnly && canRevise && (
            <div
              className="flex flex-wrap items-center gap-2"
              data-testid="generated-document-tags"
            >
              <span className="text-xs text-text-secondary">
                {t('generatedDocument.tags')}
              </span>
              {tags.map((tag) => (
                <Button
                  key={tag.label}
                  variant="secondary"
                  size="sm"
                  className={WrappingButtonClassName}
                  disabled={working}
                  onClick={() => handleTag(tag.label)}
                >
                  {tag.label}
                </Button>
              ))}
            </div>
          )}
          {question &&
            !readOnly &&
            (canRevise ||
              (document.status === GeneratedDocumentStatus.Clarify &&
                revisionTarget)) && (
              <section
                className="space-y-2 rounded-md border border-border-normal p-3"
                data-testid="generated-document-question"
              >
                <div className="text-sm text-text-primary">
                  {t('generatedDocument.question')}
                </div>
                {question.why && (
                  <div className="break-words text-xs text-text-secondary">
                    {question.why}
                  </div>
                )}
                <div className="flex flex-wrap gap-2">
                  <Button
                    variant="outline"
                    size="sm"
                    className={WrappingButtonClassName}
                    onClick={() => handleAnswer(question.a)}
                  >
                    {t('generatedDocument.answerA', { answer: question.a })}
                  </Button>
                  <Button
                    variant="outline"
                    size="sm"
                    className={WrappingButtonClassName}
                    onClick={() => handleAnswer(question.b)}
                  >
                    {t('generatedDocument.answerB', { answer: question.b })}
                  </Button>
                </div>
              </section>
            )}
          {!readOnly && document.saved && (
            <div
              className="flex items-start gap-2 text-sm text-text-secondary"
              data-testid="generated-document-saved"
            >
              <FolderCheck className="mt-0.5 size-4 shrink-0" />
              <div className="min-w-0 break-words">
                {t('generatedDocument.savedTo')}
                <SavedDestination document={document} />
              </div>
            </div>
          )}
        </>
      )}

      {isReady && (
        <div className="flex flex-wrap items-center gap-2">
          <Button
            size="sm"
            loading={downloading}
            onClick={() => download(document)}
          >
            <Download />
            {t('generatedDocument.download')}
          </Button>
          {!readOnly && !document.saved && (
            <Button
              size="sm"
              variant="secondary"
              onClick={() => setSaveOpen(true)}
            >
              <FolderCheck />
              {t('generatedDocument.save')}
            </Button>
          )}
          {!readOnly && canRevise && (
            <Button
              size="sm"
              variant="secondary"
              disabled={working}
              onClick={() => setReviseOpen(true)}
            >
              <PenLine />
              {t('generatedDocument.revise')}
            </Button>
          )}
          {!readOnly && anotherWord && (
            <Button
              size="sm"
              variant="secondary"
              disabled={working}
              loading={anotherWord.busy}
              onClick={handleAnotherWord}
            >
              <CopyPlus />
              {t('generatedDocument.anotherWord')}
            </Button>
          )}
        </div>
      )}

      {ids.length > 1 && (
        <div
          className="flex items-center justify-between text-xs text-text-secondary"
          data-testid="generated-document-versions"
        >
          <Button
            variant="ghost"
            size="sm"
            disabled={position === 0}
            onClick={() => stepVersion(-1)}
          >
            <ChevronLeft />
            {t('generatedDocument.previousVersion')}
          </Button>
          <span>
            {t('generatedDocument.version', {
              current: position + 1,
              total: ids.length,
            })}
          </span>
          <Button
            variant="ghost"
            size="sm"
            disabled={position === ids.length - 1}
            onClick={() => stepVersion(1)}
          >
            {t('generatedDocument.nextVersion')}
            <ChevronRight />
          </Button>
        </div>
      )}

      {saveOpen && (
        <SaveGeneratedDocumentDialog
          document={document}
          open={saveOpen}
          onOpenChange={setSaveOpen}
        />
      )}
      {reviseOpen && (
        <ReviseGeneratedDocumentDialog
          document={document}
          open={reviseOpen}
          onOpenChange={setReviseOpen}
          onRevised={(next) => showNewest(next.id)}
        />
      )}
    </div>
  );
}
