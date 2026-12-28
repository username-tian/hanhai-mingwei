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
import { tasksOfTurns } from '@/components/document-download-button/generated-document-utils';
import {
  GeneratedDocument,
  isGeneratedDocumentMaking,
} from '@/interfaces/database/generated-document';
import {
  IGeneratedDocumentListParams,
  IReviseGeneratedDocumentRequest,
  ISaveGeneratedDocumentRequest,
  ISaveGeneratedDocumentResponse,
  IStartReplyWordDocumentRequest,
} from '@/interfaces/request/generated-document';
import {
  downloadGeneratedDocument,
  fetchGeneratedDocument,
  fetchGeneratedDocumentVersions,
  listGeneratedDocuments,
  regenerateGeneratedDocument,
  reviseGeneratedDocument,
  saveGeneratedDocument,
  startReplyWordDocument,
} from '@/services/generated-document-service';
import { isAgentRequestKey } from '@/utils/agent-request-key';
import { downloadFileFromBlob } from '@/utils/file-util';
import {
  GeneratedDocumentError,
  GeneratedDocumentErrorCode,
  getGeneratedDocumentErrorMessage,
  getDocumentDownloadError,
  isDocumentAccessLost,
  toGeneratedDocumentError,
} from '@/utils/generated-document-error';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { v4 as uuid } from 'uuid';

export const GeneratedDocumentKeys = {
  all: ['generated-document'] as const,
  lists: () => ['generated-document', 'list'] as const,
  list: (params: IGeneratedDocumentListParams) =>
    ['generated-document', 'list', params] as const,
  // The pages after the first of a conversation's documents, for one user.
  older: (params: IGeneratedDocumentListParams, scope: string) =>
    ['generated-document', 'list', params, scope, 'older'] as const,
  details: () => ['generated-document', 'detail'] as const,
  detail: (documentId: string) =>
    ['generated-document', 'detail', documentId] as const,
  allVersions: () => ['generated-document', 'versions'] as const,
  versions: (documentId: string) =>
    ['generated-document', 'versions', documentId] as const,
};

type GeneratedDocumentBody<T> = {
  code?: number;
  data?: T;
  message?: string;
  total?: number;
};

type GeneratedDocumentResponse<T> = { data?: GeneratedDocumentBody<T> };

export interface IGeneratedDocumentListResult {
  documents: GeneratedDocument[];
  total: number;
}

/**
 * Reads the body a call answered. A body that says it did not go well is
 * thrown, as is a request that failed on the way, so that nothing but a
 * result ever reaches a cache.
 */
async function readBody<T>(
  call: Promise<GeneratedDocumentResponse<T>>,
): Promise<GeneratedDocumentBody<T>> {
  try {
    const body = (await call).data;
    if (typeof body?.code === 'number' && body.code !== 0) {
      throw new GeneratedDocumentError({
        code: body.code,
        message: body.message ?? '',
      });
    }
    return body ?? {};
  } catch (error) {
    throw toGeneratedDocumentError(error);
  }
}

function readAnswer<T>(
  call: Promise<GeneratedDocumentResponse<T>>,
): Promise<T> {
  return readBody(call).then((body) => body.data as T);
}

/** How often the documents of a conversation are read again while one of its
 *  turns is being answered. No event tells of the document a tool of the turn
 *  is making: the page knows of it once the server lists it. */
export const GeneratedDocumentWatching = { intervalMs: 4000 } as const;

/** The documents of a conversation come a page at a time, newest first. What
 *  a turn makes is the newest, so while a turn is answered only the first page
 *  is read again; the pages after it hold the tasks of older turns, and are
 *  read when nothing is answered. */
export const GeneratedDocumentPages = {
  // The most one page holds.
  size: 100,
  // The most pages read of one conversation.
  most: 20,
} as const;

export type GeneratedDocumentListOptions = {
  enabled?: boolean;
  /** Read again and again while a turn of the conversation is answered. */
  watching?: boolean;
};

/** My documents, newest first. `cacheScope` is who is asking, so that the
 *  documents of one user are never read as another's. */
export const useFetchGeneratedDocuments = (
  params: IGeneratedDocumentListParams,
  cacheScope?: string,
  { enabled = true, watching = false }: GeneratedDocumentListOptions = {},
) => {
  const {
    data,
    isPending: loading,
    isError,
    error,
    refetch,
  } = useQuery<IGeneratedDocumentListResult, GeneratedDocumentError>({
    queryKey: cacheScope
      ? [...GeneratedDocumentKeys.list(params), cacheScope]
      : GeneratedDocumentKeys.list(params),
    gcTime: 0,
    retry: false,
    enabled,
    refetchInterval: watching ? GeneratedDocumentWatching.intervalMs : false,
    queryFn: async (): Promise<IGeneratedDocumentListResult> => {
      const body = await readBody<GeneratedDocument[]>(
        listGeneratedDocuments(params),
      );
      return { documents: body.data ?? [], total: body.total ?? 0 };
    },
  });

  // The last read while watching may be older than the turn's end: read once
  // more then, so that a document the turn made at its end is not left out
  // until the conversation is opened again.
  const wasWatching = useRef(watching);
  useEffect(() => {
    if (wasWatching.current && !watching && enabled) {
      void refetch();
    }
    wasWatching.current = watching;
  }, [enabled, refetch, watching]);

  // `loading` is only the first read: reading the list again because a
  // document finished must not blank the table.
  return {
    documents:
      enabled && !isDocumentAccessLost(error) ? data?.documents : undefined,
    total: enabled && !isDocumentAccessLost(error) ? data?.total : undefined,
    loading,
    isError,
    error,
    refetch,
  };
};

/** The pages after the first of a conversation's documents, newest first.
 *  `read` is how many the first page held. They are read until the list is
 *  spent, a page comes back empty, a page cannot be read or the most pages
 *  were read; what was read before a page failed is kept. */
async function readOlderDocuments(
  params: IGeneratedDocumentListParams,
  read: number,
): Promise<GeneratedDocument[]> {
  const older: GeneratedDocument[] = [];
  for (let page = 2; page <= GeneratedDocumentPages.most; page++) {
    const body = await readBody<GeneratedDocument[]>(
      listGeneratedDocuments({ ...params, page }),
    ).catch(() => undefined);
    if (!body) break;
    older.push(...(body.data ?? []));
    if (!body.data?.length || read + older.length >= (body.total ?? 0)) {
      break;
    }
  }
  return older;
}

/** The documents of the first page and of the pages after it, each once. The
 *  later pages are read after the first, and can hold its last document again
 *  when one was made in between. */
function withOlderDocuments(
  first: GeneratedDocument[],
  older: GeneratedDocument[],
) {
  const seen = new Set(first.map((document) => document.id));
  return [
    ...first,
    ...older.filter((document) => {
      if (seen.has(document.id)) return false;
      seen.add(document.id);
      return true;
    }),
  ];
}

/** The documents that are the tasks of a conversation's own turns and that no
 *  message of it shows, each turn's newest first. They are the signed-in
 *  user's own documents of that conversation, so a page that was reloaded or a
 *  user who signed in again finds the task a turn asked for, and a turn whose
 *  sending had to be tried again finds the same task and not another. While a
 *  turn is being answered the conversation is read again and again, since that
 *  is the only way to learn of a document a tool of the turn is making. What
 *  is found is followed by its own card, which asks about the document until
 *  it is finished. The pages after the first are read while nothing is
 *  answered, so that the tasks of a long conversation's older turns are found
 *  too, as far as its most pages reach. */
export function useTurnDocumentTasks({
  sessionId,
  actor,
  turns,
  shown,
  watching,
  enabled = true,
}: {
  sessionId?: string;
  /** Who is asking. Without one nothing is read: the list would not be
   *  one user's own. */
  actor?: string;
  /** The ids of the questions asked in the conversation. */
  turns: ReadonlySet<string>;
  /** The documents the messages of the conversation carry. */
  shown: ReadonlySet<string>;
  watching: boolean;
  /** False where the conversation is not the user's own to ask about. */
  enabled?: boolean;
}) {
  const params = useMemo(
    () => ({
      session_id: sessionId ?? '',
      page: 1,
      page_size: GeneratedDocumentPages.size,
    }),
    [sessionId],
  );
  // Without a conversation the list would be every document of the user, and
  // without who is asking it would not be one user's own.
  const mine = enabled && Boolean(sessionId) && Boolean(actor);
  const { documents, total } = useFetchGeneratedDocuments(params, actor, {
    enabled: mine,
    watching,
  });
  const read = documents?.length ?? 0;
  // Disabled queries may still hold a previous result. Do not merge it
  // after access changes or when the first page now contains every file.
  const more = mine && (total ?? 0) > read;
  const { data: older } = useQuery<GeneratedDocument[], GeneratedDocumentError>(
    {
      queryKey: [...GeneratedDocumentKeys.older(params, actor ?? ''), total],
      enabled: more && !watching,
      gcTime: 0,
      retry: false,
      queryFn: () => readOlderDocuments(params, read),
    },
  );
  return useMemo(
    () =>
      tasksOfTurns(
        more && older
          ? withOlderDocuments(documents ?? [], older)
          : (documents ?? []),
        { sessionId, turns, shown },
      ),
    [documents, more, older, sessionId, shown, turns],
  );
}

export type GeneratedDocumentQueryOptions = {
  enabled?: boolean;
  /** What a message carried about the document. It is shown at once, but was
   *  written when the message was, so the document is read back all the same. */
  initialData?: GeneratedDocument;
};

/** A document as it stands. */
export const useFetchGeneratedDocument = (
  documentId: string | undefined,
  { enabled = true, initialData }: GeneratedDocumentQueryOptions = {},
) =>
  useQuery<GeneratedDocument>({
    queryKey: GeneratedDocumentKeys.detail(documentId ?? ''),
    enabled: !!documentId && enabled,
    initialData,
    gcTime: 0,
    // Always stale, so that what a message carried is never mistaken for the
    // document's state of now.
    initialDataUpdatedAt: 0,
    retry: false,
    refetchOnWindowFocus: true,
    queryFn: () => readAnswer(fetchGeneratedDocument(documentId!)),
  });

/** A document's versions as the server keeps them, oldest first. */
export const useFetchGeneratedDocumentVersions = (
  documentId: string | undefined,
  { enabled = true }: Pick<GeneratedDocumentQueryOptions, 'enabled'> = {},
) => {
  const queryClient = useQueryClient();
  return useQuery<GeneratedDocument[]>({
    queryKey: GeneratedDocumentKeys.versions(documentId ?? ''),
    gcTime: 0,
    enabled: !!documentId && enabled,
    retry: false,
    refetchOnWindowFocus: true,
    queryFn: async () => {
      const body = await readBody<GeneratedDocument[]>(
        fetchGeneratedDocumentVersions(documentId!),
      );
      // A version is answered as it stands, which is what its card reads: it
      // is kept for the card, but what the card read since is not written over.
      const { detail } = GeneratedDocumentKeys;
      body.data?.forEach((version) => {
        if (!queryClient.getQueryData(detail(version.id))) {
          queryClient.setQueryData(detail(version.id), version);
        }
      });
      return body.data ?? [];
    },
  });
};

/** How often a document being made is asked about: the wait starts short and
 *  grows, so that a long generation is not asked about more than it needs. */
export const GeneratedDocumentPolling = {
  firstDelayMs: 1500,
  factor: 1.5,
  maxDelayMs: 10000,
  // A request that is not answered is asked again this many times; after
  // that the user is told and decides.
  maxUnanswered: 3,
} as const;

/**
 * Asks about a document while it is being made and keeps its cache entry what
 * the server says. It stops on its own when the document is ready or failed,
 * when the server answers with an error, or when the caller goes away.
 */
export function useGeneratedDocumentPolling(
  documentId: string | undefined,
  making: boolean,
) {
  const queryClient = useQueryClient();
  // A failure belongs to the document it happened to: the same caller may
  // ask about another document afterwards, which is not the one that failed.
  const [failure, setFailure] = useState<{
    documentId?: string;
    error?: GeneratedDocumentError;
  }>({});
  // Changed to ask again after polling gave up.
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    if (!documentId || !making) return;
    const id = documentId;

    let timer: ReturnType<typeof setTimeout> | undefined;
    let cancelled = false;
    let unanswered = 0;
    let delay: number = GeneratedDocumentPolling.firstDelayMs;

    // Each asks for the other, so both are declared rather than assigned.
    function schedule() {
      timer = setTimeout(poll, Math.round(delay));
      delay = Math.min(
        delay * GeneratedDocumentPolling.factor,
        GeneratedDocumentPolling.maxDelayMs,
      );
    }

    async function poll() {
      let document: GeneratedDocument;
      try {
        document = await readAnswer(fetchGeneratedDocument(id));
      } catch (error) {
        if (cancelled) return;
        const failure = toGeneratedDocumentError(error);
        // An error the server answered with does not change by asking again.
        if (failure.code !== GeneratedDocumentErrorCode.None) {
          setFailure({ documentId: id, error: failure });
          return;
        }
        if (++unanswered >= GeneratedDocumentPolling.maxUnanswered) {
          setFailure({ documentId: id, error: failure });
          return;
        }
        schedule();
        return;
      }
      if (cancelled) return;
      unanswered = 0;
      queryClient.setQueryData(GeneratedDocumentKeys.detail(id), document);
      if (isGeneratedDocumentMaking(document.status)) {
        schedule();
      }
    }

    schedule();
    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, [attempt, documentId, making, queryClient]);

  /** Reads the document now and asks about it again. */
  const retry = useCallback(() => {
    setFailure({});
    setAttempt((current) => current + 1);
  }, []);

  return {
    failure: failure.documentId === documentId ? failure.error : undefined,
    retry,
  };
}

/** What a revision asks for: the document, and what is said against it. */
const reviseAsking = ({
  documentId,
  ...data
}: IReviseGeneratedDocumentRequest & { documentId: string }) =>
  JSON.stringify([documentId, data.feedback ?? '', data.tags ?? []]);

/** What a remake asks for: the document. */
const remakeAsking = (document: Pick<GeneratedDocument, 'id'>) => document.id;

// Only opaque reply identifiers and a random retry key belong in tab
// storage. Never persist revision text, uploads or a response body here.
const retryWindow = 15 * 60 * 1000;

function replyRetryKey(slot: string, fallback: string) {
  try {
    const item = JSON.parse(sessionStorage.getItem(slot) ?? 'null');
    if (isAgentRequestKey(item?.key) && item.expires > Date.now()) {
      return item.key as string;
    }
    sessionStorage.setItem(
      slot,
      JSON.stringify({ key: fallback, expires: Date.now() + retryWindow }),
    );
  } catch {
    // Storage may be disabled. The mounted hook can still deduplicate.
  }
  return fallback;
}

function forgetReplyKey(slot: string, key: string) {
  try {
    if (JSON.parse(sessionStorage.getItem(slot) ?? 'null')?.key === key) {
      sessionStorage.removeItem(slot);
    }
  } catch {
    // Storage is optional.
  }
}

/** Puts a document a call answered where its card reads it, and has the lists
 *  read again: a new version belongs at the top of them. A request is named
 *  with a key the server answers the document it already asked for by. The key
 *  is kept while the same asking, as askingOf tells it, is sent again, after
 *  it failed or while it is still on its way, and forgotten once the asking is
 *  answered, so that asking for the same thing again on purpose is an asking
 *  of its own. A key the server already knows an asking by, where the asking
 *  is one, comes before the key made here. */
function useDocumentMutation<Variables extends object>(
  operation: (
    variables: Variables,
    requestKey: string,
  ) => Promise<GeneratedDocument>,
  askingOf: (variables: Variables) => string,
  knownAs?: (variables: Variables) => string | undefined,
  replyActor?: string,
) {
  const queryClient = useQueryClient();
  const asking = useRef(new Map<string, string>());
  return useMutation({
    mutationFn: async (variables: Variables) => {
      const of = askingOf(variables);
      const slot = replyActor
        ? 'reply-word-retry:' + JSON.stringify([replyActor, of])
        : '';
      const identity = slot || of;
      const fallback =
        knownAs?.(variables) ?? asking.current.get(identity) ?? uuid();
      const key = slot ? replyRetryKey(slot, fallback) : fallback;
      asking.current.set(identity, key);
      const forget = () => {
        if (asking.current.get(identity) === key)
          asking.current.delete(identity);
        if (slot) forgetReplyKey(slot, key);
      };
      let document: GeneratedDocument;
      try {
        document = await operation(variables, key);
        if (!document?.id)
          throw new GeneratedDocumentError({ code: 0, message: '' });
      } catch (error) {
        if (
          error instanceof GeneratedDocumentError &&
          [400, 401, 403, 404, 422].includes(error.code)
        ) {
          forget();
        }
        throw error;
      }
      forget();
      queryClient.setQueryData(
        GeneratedDocumentKeys.detail(document.id),
        document,
      );
      return document;
    },
    onSuccess: () => {
      // Not waited for: the version the call answered is shown at once.
      queryClient.invalidateQueries({
        queryKey: GeneratedDocumentKeys.allVersions(),
      });
    },
    onSettled: () =>
      queryClient.invalidateQueries({
        queryKey: GeneratedDocumentKeys.lists(),
      }),
  });
}

/** Makes a new version of a document from what the user said against it. The
 *  version is answered pending and made in the background. */
export const useReviseGeneratedDocument = () =>
  useDocumentMutation(
    async (
      {
        documentId,
        ...data
      }: IReviseGeneratedDocumentRequest & {
        documentId: string;
      },
      requestKey: string,
    ) =>
      readAnswer(
        reviseGeneratedDocument(documentId, {
          ...data,
          request_key: requestKey,
        }),
      ),
    reviseAsking,
  );

/** Makes a document again. An expired or a failed one is made again by the
 *  server from what was asked for it, as a version of its own that names it
 *  as its parent. A document a question asked for is asked again under that
 *  question's key: however many times it is sent, even from a page that was
 *  reloaded, the one remake the question asked for is answered, and no other
 *  is made. The version is answered pending and made in the background. */
export const useRemakeGeneratedDocument = () =>
  useDocumentMutation(
    (
      document: Pick<GeneratedDocument, 'id' | 'message_id'>,
      requestKey: string,
    ) =>
      readAnswer(
        regenerateGeneratedDocument(document.id, { request_key: requestKey }),
      ),
    remakeAsking,
    (document) =>
      isAgentRequestKey(document.message_id) ? document.message_id : undefined,
  );

/** What asking for another Word of a reply asks: the reply. */
const anotherWordAsking = ({
  chat_id,
  session_id,
  message_id,
}: IStartReplyWordDocumentRequest) =>
  JSON.stringify([chat_id, session_id, message_id]);

/** Asks for another Word of a chat reply, on purpose: the next version of the
 *  reply's Word, made from the same reply and shown on its card, with the one
 *  made before left as it was. The version is answered pending and made in the
 *  background. Each asking is named with a key of its own, so that however
 *  many times it is sent the one version it asked for is answered. The answer
 *  names no family, so the lists are read again: a conversation's documents
 *  then group the new version with the Word the reply had. */
export const useAnotherReplyWord = (actorId?: string) =>
  useDocumentMutation(
    (source: IStartReplyWordDocumentRequest, requestKey: string) =>
      readAnswer(
        startReplyWordDocument({ ...source, request_key: requestKey }),
      ),
    anotherWordAsking,
    undefined,
    actorId,
  );

/** Reads a document again now and says what the server tells of it. */
export const useReadGeneratedDocumentAgain = () => {
  const queryClient = useQueryClient();
  return useCallback(
    async (documentId: string) => {
      await queryClient.invalidateQueries({
        queryKey: GeneratedDocumentKeys.detail(documentId),
      });
      return queryClient.getQueryData<GeneratedDocument>(
        GeneratedDocumentKeys.detail(documentId),
      );
    },
    [queryClient],
  );
};

/** Saves a finished document to my files and, when datasets are named, makes
 *  it a document of each of them. A document is saved once whatever may be
 *  asked at once: refused because another saving has the first of it, or had
 *  it, this one put nothing anywhere. Whether the document is saved is then
 *  for the server to say, so it is read again and never written from here. */
export const useSaveGeneratedDocument = () => {
  const queryClient = useQueryClient();
  const readAgain = useReadGeneratedDocumentAgain();
  return useMutation<
    ISaveGeneratedDocumentResponse,
    GeneratedDocumentError,
    ISaveGeneratedDocumentRequest & { documentId: string }
  >({
    mutationFn: async ({ documentId, ...data }) => {
      const answer = await readAnswer<ISaveGeneratedDocumentResponse>(
        saveGeneratedDocument(documentId, data),
      );
      queryClient.setQueryData(
        GeneratedDocumentKeys.detail(documentId),
        answer.document,
      );
      return answer;
    },
    onError: (error, { documentId }) =>
      error.code === GeneratedDocumentErrorCode.Conflict
        ? readAgain(documentId)
        : undefined,
    onSettled: () =>
      queryClient.invalidateQueries({
        queryKey: GeneratedDocumentKeys.lists(),
      }),
  });
};

/** Downloads a document's file; what goes wrong is said in a message. */
export const useDownloadGeneratedDocument = () => {
  const { t } = useTranslation();
  const { mutateAsync, isPending: loading } = useMutation({
    mutationFn: async (
      document: Pick<GeneratedDocument, 'id' | 'filename' | 'mime_type'> & { size?: number },
    ) => {
      try {
        const { data: blob } = await downloadGeneratedDocument(document.id);
        // The file is asked for as a blob, so an error comes back as one too.
        const failure = await getDocumentDownloadError(
          blob,
          document.filename,
          t,
          document.size,
        );
        if (failure) {
          message.error(failure);
          return;
        }
        downloadFileFromBlob(
          new Blob([blob], { type: document.mime_type || blob.type }),
          document.filename,
        );
      } catch (error) {
        message.error(
          getGeneratedDocumentErrorMessage(toGeneratedDocumentError(error), t),
        );
      }
    },
  });

  return { download: mutateAsync, loading };
};
