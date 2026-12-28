import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { render } from '@testing-library/react';
import { useMemo, type PropsWithChildren } from 'react';
import { MemoryRouter } from 'react-router';
import { TooltipProvider } from '@/components/ui/tooltip';
import { IDocumentDownloadInfo } from '@/interfaces/database/chat';
import { GeneratedDocument } from '@/interfaces/database/generated-document';
import {
  MessageDocumentsProvider,
  useMessageDocuments,
} from '../conversation-documents';
import { DocumentDownloadButton } from '../index';
import { GeneratedDocumentCard } from '../generated-document-card';

const NoDocuments: readonly string[] = [];

/** A conversation whose messages carry the given documents, around what is
 *  rendered in it. */
export function ConversationDocuments({
  documents = NoDocuments,
  children,
}: PropsWithChildren<{ documents?: readonly string[] }>) {
  const carried = useMemo(() => new Set(documents), [documents]);
  const messageDocuments = useMessageDocuments(carried);
  return (
    <MessageDocumentsProvider documents={messageDocuments}>
      {children}
    </MessageDocumentsProvider>
  );
}

export type CardOptions = {
  documentId?: string;
  snapshot?: GeneratedDocument;
  readOnly?: boolean;
  /** The documents the messages of the conversation carry. */
  messageDocuments?: readonly string[];
  /** The question that asked for the document is the conversation's last and
   *  has no answer yet. */
  openTurn?: { resume: () => void; busy: boolean };
  /** The Word of a chat reply, which another Word may be asked of. */
  anotherWord?: { again: () => Promise<GeneratedDocument>; busy: boolean };
};

/** A document's card as it stands in the interface: with a place to read
 *  documents from, a page to link from, and tooltips. */
export function renderCard({
  documentId = 'doc-1',
  snapshot,
  readOnly = false,
  messageDocuments,
  openTurn,
  anotherWord,
}: CardOptions = {}) {
  const client = new QueryClient({
    defaultOptions: {
      queries: { retry: false },
      mutations: { retry: false },
    },
  });
  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter>
        <TooltipProvider>
          <ConversationDocuments documents={messageDocuments}>
            <GeneratedDocumentCard
              documentId={documentId}
              snapshot={snapshot}
              readOnly={readOnly}
              openTurn={openTurn}
              anotherWord={anotherWord}
            />
          </ConversationDocuments>
        </TooltipProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

export type ButtonOptions = {
  downloadInfo: IDocumentDownloadInfo;
  readOnly?: boolean;
};

/** A message's download as it stands in the interface: with a place to read
 *  documents from, a page to link from, and tooltips. */
export function renderButton({
  downloadInfo,
  readOnly = false,
}: ButtonOptions) {
  const client = new QueryClient({
    defaultOptions: {
      queries: { retry: false },
      mutations: { retry: false },
    },
  });
  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter>
        <TooltipProvider>
          <DocumentDownloadButton
            downloadInfo={downloadInfo}
            readOnly={readOnly}
          />
        </TooltipProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}
