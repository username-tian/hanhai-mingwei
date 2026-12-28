import { act, fireEvent, render, renderHook, screen } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import {
  MessageDocumentsProvider,
  useMessageDocuments,
  useShownDocuments,
} from '@/components/document-download-button/conversation-documents';
import { startReplyWordDocument } from '@/services/generated-document-service';
import {
  useAnotherReplyWord,
  useFetchGeneratedDocuments,
} from '@/hooks/use-generated-document-request';
import { ChatWordDocuments, ConversationWordDrafts, createWordFromReply, ReplyWordAction, useWordDraftAction } from './reply-word-action';

jest.mock('@/services/generated-document-service', () => ({
  startReplyWordDocument: jest.fn(),
}));
jest.mock('@/hooks/use-generated-document-request', () => ({
  GeneratedDocumentKeys: { list: (params: object) => ['generated-document', 'list', params] },
  useAnotherReplyWord: jest.fn(),
  useFetchGeneratedDocuments: jest.fn(),
}));
// A card says whether it offers another Word of the reply.
jest.mock('@/components/document-download-button', () => ({
  GeneratedDocumentCard: ({
    documentId,
    anotherWord,
  }: {
    documentId: string;
    anotherWord?: { again: () => Promise<unknown> };
  }) => (
    <div>
      Document {documentId}
      {anotherWord ? (
        <button onClick={() => void anotherWord.again()}>another-word</button>
      ) : null}
    </div>
  ),
}));
jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

// What the block under a reply asks the server with for another Word of it.
const asking = { mutateAsync: jest.fn(), isPending: false };

beforeEach(() => {
  jest.resetAllMocks();
  jest.mocked(useAnotherReplyWord).mockReturnValue(asking as never);
});

// A conversation whose messages carry the given documents.
function CarriedDocuments({ documents, children }: { documents: string[]; children?: React.ReactNode }) {
  const messageDocuments = useMessageDocuments(new Set(documents));
  return <MessageDocumentsProvider documents={messageDocuments}>{children}</MessageDocumentsProvider>;
}

// Says, as a card of the conversation does when a version is made from it,
// that it made this version.
function MadeVersion({ id }: { id: string }) {
  const { made } = useShownDocuments();
  return <button onClick={() => made(id)}>made</button>;
}

const pending = { data: { code: 0, data: { id: 'job_1', status: 'pending' } } };
const source = { chat_id: 'chat_1', session_id: 'session_1', message_id: 'reply_1' };

it('sends only persistent source IDs; no local material, format or model', async () => {
  const start = jest.fn().mockResolvedValue(pending);
  await expect(createWordFromReply(source, start)).resolves.toBe('job_1');
  expect(start).toHaveBeenCalledWith(source);
});

it('does not send malformed source IDs', async () => {
  const start = jest.fn();
  await expect(createWordFromReply({ ...source, message_id: '' }, start)).rejects.toThrow();
  await expect(createWordFromReply({ ...source, session_id: 'two words' }, start)).rejects.toThrow();
  expect(start).not.toHaveBeenCalled();
});

it('coalesces simultaneous clicks before the next render', async () => {
  const create = jest.fn().mockResolvedValue('job_1');
  const { result } = renderHook(() => useWordDraftAction(create));
  await act(async () => {
    const first = result.current.run(source);
    const second = result.current.run(source);
    expect(first).toBe(second);
    await first;
  });
  expect(create).toHaveBeenCalledTimes(1);
  expect(result.current.documentId).toBe('job_1');
});

it('recovers from a generic submission error and opens the document card', async () => {
  jest.mocked(startReplyWordDocument)
    .mockRejectedValueOnce(new Error('private body'))
    .mockResolvedValueOnce(pending as never);
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ReplyWordAction source={source} actorId="user_1" />
    </QueryClientProvider>,
  );
  const button = screen.getByRole('button', { name: 'generatedDocument.createWordFromReply' });
  fireEvent.click(button);
  expect(await screen.findByRole('alert')).not.toHaveTextContent('private body');
  fireEvent.click(button);
  expect(await screen.findByText('Document job_1')).toBeInTheDocument();
});

it('uses a session and actor scoped query to restore past files', () => {
  jest.mocked(useFetchGeneratedDocuments).mockReturnValue({
    documents: [{ id: 'job_previous' }],
  } as never);
  render(<ConversationWordDrafts conversationId="session_1" actorId="user_1" />);
  expect(useFetchGeneratedDocuments).toHaveBeenCalledWith(
    { session_id: 'session_1', page_size: 8 }, 'user_1',
  );
  expect(screen.getByText('Document job_previous')).toBeInTheDocument();
});

// The inline card shows the draft's family by its newest version, so the
// file list leaves the family out, the revision included.
it('keeps a revision of the inline draft out of the file list, and lists the family once later', async () => {
  jest.mocked(startReplyWordDocument).mockResolvedValue(pending as never);
  // The server lists a conversation's documents newest first.
  jest.mocked(useFetchGeneratedDocuments).mockReturnValue({
    documents: [{ id: 'revision_2', parent_id: 'job_1' }, { id: 'job_1' }],
  } as never);
  const client = new QueryClient();
  const view = (key: string) => (
    <QueryClientProvider client={client}>
      <ChatWordDocuments key={key} source={source} actorId="user_1" conversationId="session_1" />
    </QueryClientProvider>
  );
  const { rerender } = render(view('reply_1'));
  fireEvent.click(screen.getByRole('button', { name: 'generatedDocument.createWordFromReply' }));
  await act(async () => {});
  expect(screen.getAllByText('Document job_1')).toHaveLength(1);
  expect(screen.getByText('Document job_1').closest('details')).toBeNull();
  expect(screen.queryByText('Document revision_2')).not.toBeInTheDocument();

  rerender(view('reply_2'));

  // With the inline card gone, the family is listed once, by its newest.
  expect(screen.queryByText('Document job_1')).not.toBeInTheDocument();
  expect(screen.getByText('Document revision_2').closest('details')).not.toBeNull();
});

// Each revision is a document of its own to the server; the card of one
// already steps through the versions, so the family gets one card.
it('lists each family of versions once, by its newest version', () => {
  jest.mocked(useFetchGeneratedDocuments).mockReturnValue({
    documents: [
      { id: 'v3', parent_id: 'v2' },
      { id: 'deck' },
      { id: 'v2', parent_id: 'v1' },
      { id: 'v1' },
    ],
  } as never);
  render(<ConversationWordDrafts conversationId="session_1" actorId="user_1" />);
  expect(screen.getByText('Document v3')).toBeInTheDocument();
  expect(screen.getByText('Document deck')).toBeInTheDocument();
  expect(screen.queryByText('Document v2')).not.toBeInTheDocument();
  expect(screen.queryByText('Document v1')).not.toBeInTheDocument();
});

// The list reads one page of the conversation. The server names the family of
// each row, so a family whose first version is on another page is still one
// card, by its newest version.
it('lists a family once when its first version is on another page', () => {
  jest.mocked(useFetchGeneratedDocuments).mockReturnValue({
    documents: [
      { id: 'v3', parent_id: 'v2', family_id: 'v1' },
      { id: 'deck', family_id: 'deck' },
      { id: 'v2', parent_id: 'v1', family_id: 'v1' },
    ],
  } as never);
  render(<ConversationWordDrafts conversationId="session_1" actorId="user_1" />);
  expect(screen.getByText('Document v3')).toBeInTheDocument();
  expect(screen.getByText('Document deck')).toBeInTheDocument();
  expect(screen.queryByText('Document v2')).not.toBeInTheDocument();
  expect(screen.queryByText('Document v1')).not.toBeInTheDocument();
});

// What was asked for apart names no parent: another format of the same
// subject, or another proposal, stays its own document.
it('keeps documents that were asked for apart', () => {
  jest.mocked(useFetchGeneratedDocuments).mockReturnValue({
    documents: [
      { id: 'deck', request: '年度总结', format: 'pptx' },
      { id: 'pdf', request: '年度总结', format: 'pdf' },
    ],
  } as never);
  render(<ConversationWordDrafts conversationId="session_1" actorId="user_1" />);
  expect(screen.getByText('Document deck')).toBeInTheDocument();
  expect(screen.getByText('Document pdf')).toBeInTheDocument();
});

// A document a message carries is shown by the card of that message: its
// family stays out of the file list, the versions it does not carry too.
it('leaves out a family a message of the conversation carries', () => {
  jest.mocked(useFetchGeneratedDocuments).mockReturnValue({
    documents: [{ id: 'v2', parent_id: 'v1' }, { id: 'v1' }, { id: 'apart' }],
  } as never);
  render(
    <CarriedDocuments documents={['v1']}>
      <ConversationWordDrafts conversationId="session_1" actorId="user_1" />
    </CarriedDocuments>,
  );
  expect(screen.getByText('Document apart')).toBeInTheDocument();
  expect(screen.queryByText('Document v2')).not.toBeInTheDocument();
  expect(screen.queryByText('Document v1')).not.toBeInTheDocument();
});

// A version made from a card of the list is no news to the list: the family
// stays in it, by that version. A family leaves the list only when a message
// carries one of its documents.
it('keeps a family in the list after a version of it was made from a card', () => {
  jest.mocked(useFetchGeneratedDocuments).mockReturnValue({
    documents: [{ id: 'v1' }],
  } as never);
  const view = () => (
    <CarriedDocuments documents={[]}>
      <MadeVersion id="v2" />
      <ConversationWordDrafts conversationId="session_1" actorId="user_1" />
    </CarriedDocuments>
  );
  const { rerender } = render(view());
  expect(screen.getByText('Document v1')).toBeInTheDocument();

  fireEvent.click(screen.getByRole('button', { name: 'made' }));
  // The list is read again, and now knows the version as of the family.
  jest.mocked(useFetchGeneratedDocuments).mockReturnValue({
    documents: [{ id: 'v2', parent_id: 'v1' }, { id: 'v1' }],
  } as never);
  rerender(view());

  expect(screen.getByText('Document v2')).toBeInTheDocument();
  expect(screen.queryByText('Document v1')).not.toBeInTheDocument();
});

it('omits an empty file history after removing only the inline duplicate', () => {
  jest.mocked(useFetchGeneratedDocuments).mockReturnValue({
    documents: [{ id: 'job_1' }],
  } as never);
  const { container } = render(
    <ConversationWordDrafts conversationId="session_1" actorId="user_1" activeDocumentId="job_1" />,
  );
  expect(container.querySelector('details')).toBeNull();
});

// Another Word of a reply is asked for from the card of the Word the reply
// has, wherever that card shows. Each asking is the same one to the server,
// under the reply and in the list alike. `listed` is what the server lists of
// the conversation's documents.
function renderUnderReply(
  reply: typeof source | undefined,
  listed: object[] = [],
) {
  jest.mocked(useFetchGeneratedDocuments).mockReturnValue({
    documents: listed,
  } as never);
  return render(
    <QueryClientProvider client={new QueryClient()}>
      <ChatWordDocuments
        actorId="user_1"
        conversationId="session_1"
        source={reply}
      />
    </QueryClientProvider>,
  );
}

it('offers no other Word while the reply has none', () => {
  jest.mocked(startReplyWordDocument).mockResolvedValue(pending as never);
  renderUnderReply(source);

  expect(screen.queryByText(/^Document /)).not.toBeInTheDocument();
  expect(
    screen.queryByRole('button', { name: 'another-word' }),
  ).not.toBeInTheDocument();
});

it('offers another Word of the reply on the card made under it, and asks the server with the reply', async () => {
  jest.mocked(startReplyWordDocument).mockResolvedValue(pending as never);
  renderUnderReply(source);

  fireEvent.click(screen.getByRole('button', { name: 'generatedDocument.createWordFromReply' }));
  expect(await screen.findByText('Document job_1')).toBeInTheDocument();
  // The family is shown once: under the reply, and not in the files too.
  expect(screen.getByText('Document job_1').closest('details')).toBeNull();
  expect(
    screen.getByText('Document job_1'),
  ).toContainElement(screen.getByRole('button', { name: 'another-word' }));

  fireEvent.click(screen.getByRole('button', { name: 'another-word' }));

  expect(asking.mutateAsync).toHaveBeenCalledTimes(1);
  expect(asking.mutateAsync).toHaveBeenCalledWith(source);
  // Generating the Word itself named no key: asking for another is what does.
  expect(jest.mocked(startReplyWordDocument).mock.calls[0][0]).not.toHaveProperty(
    'request_key',
  );
});

// After a reload the reply's Word is in the list of the conversation's files.
it('offers another Word of the reply on the card of its family in the list, and on no other', () => {
  // The server lists a conversation's documents newest first, and names the
  // family of each.
  renderUnderReply(source, [
    { id: 'another_1', parent_id: 'job_1', family_id: 'job_1', message_id: 'reply_1' },
    { id: 'job_1', family_id: 'job_1', message_id: 'reply_1' },
    { id: 'deck', family_id: 'deck' },
  ]);

  // One card for the family, by its newest version, and it offers another Word.
  expect(screen.getByText('Document another_1')).toContainElement(
    screen.getByRole('button', { name: 'another-word' }),
  );
  expect(screen.queryByText('Document job_1')).not.toBeInTheDocument();
  // A family of another reply, or of a document no reply asked for, does not.
  expect(screen.getByText('Document deck')).not.toContainElement(
    screen.queryByRole('button', { name: 'another-word' }),
  );
});

it('offers no other Word from the list where no reply is under the block', () => {
  renderUnderReply(undefined, [
    { id: 'job_1', family_id: 'job_1', message_id: 'reply_1' },
  ]);

  expect(screen.getByText('Document job_1')).toBeInTheDocument();
  expect(
    screen.queryByRole('button', { name: 'another-word' }),
  ).not.toBeInTheDocument();
});
