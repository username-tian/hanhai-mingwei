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

import {
  createContext,
  useCallback,
  useContext,
  useMemo,
  useState,
  type PropsWithChildren,
} from 'react';
import {
  carriedGeneratedDocumentIds,
  type DocumentCarrier,
} from './generated-document-utils';

type MessageDocuments = {
  /** The documents the messages of the conversation carry. */
  carried: ReadonlySet<string>;
  /** Which card made each revision, even while that card is off screen. */
  madeBy: ReadonlyMap<string, string>;
  made: (documentId: string, cardId?: string) => void;
};

const NoDocuments: ReadonlySet<string> = new Set();
const NoneShown: MessageDocuments = {
  carried: NoDocuments,
  madeBy: new Map(),
  made: () => undefined,
};

const MessageDocumentsContext = createContext<MessageDocuments>(NoneShown);

function sameDocuments(
  left: ReadonlySet<string>,
  right: ReadonlySet<string>,
) {
  return left.size === right.size && [...left].every((id) => right.has(id));
}

/** The documents the messages of a conversation carry, as a set that stays
 *  the same object while they carry the same documents: an answer being
 *  streamed changes the messages word by word, which is no news to a card. */
export function useCarriedDocuments(messages: readonly DocumentCarrier[]) {
  const carried = carriedGeneratedDocumentIds(messages);
  const [kept, setKept] = useState(carried);
  if (!sameDocuments(kept, carried)) {
    setKept(carried);
  }
  return kept;
}

/** Keeps which documents the cards of a conversation show as their own: the
 *  ones its messages carry, and each one a card says it made. What it answers
 *  is given to MessageDocumentsProvider. */
export function useMessageDocuments(
  carried: ReadonlySet<string>,
): MessageDocuments {
  const [madeBy, setMadeBy] = useState<ReadonlyMap<string, string>>(
    () => new Map(),
  );
  const made = useCallback((id: string, cardId = id) => {
    setMadeBy((current) =>
      current.get(id) === cardId ? current : new Map(current).set(id, cardId),
    );
  }, []);
  return useMemo(() => ({ carried, madeBy, made }), [carried, madeBy, made]);
}

/** Tells the document cards of a conversation which documents are shown in
 *  it, so that none of them shows a document twice. */
export function MessageDocumentsProvider({
  documents,
  children,
}: PropsWithChildren<{ documents: MessageDocuments }>) {
  return (
    <MessageDocumentsContext.Provider value={documents}>
      {children}
    </MessageDocumentsContext.Provider>
  );
}

/** What the cards of the conversation show as their own, to a card in it. */
export function useShownDocuments() {
  return useContext(MessageDocumentsContext);
}
