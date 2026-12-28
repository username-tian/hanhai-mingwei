import { render, waitFor } from '@testing-library/react';

import { useShownDocuments } from '@/components/document-download-button/conversation-documents';
import { ChatSessionSource, MessageType } from '@/constants/chat';
import { SingleChatBox } from './single-chat-box';

const mockHydrateFromServer = jest.fn();
const mockUseGetChatSearchParams = jest.fn();
const mockChatWordDocuments = jest.fn<null, [props: Record<string, unknown>]>(() => null);
let mockRouteChatId: string | undefined;
const mockNextMessageInput = jest.fn<null, [props: Record<string, unknown>]>(
  () => null,
);
const mockMessageItem = jest.fn<null, [props: Record<string, unknown>]>(
  () => null,
);
let mockDialog: Record<string, unknown> = { icon: '' };
let mockThinkingSupport = 'supported';
let mockMessages: {
  id: string;
  role: string;
  content: string;
  downloads?: { doc_id: string; filename: string }[];
  attachment?: { doc_id: string };
}[] = [{ id: 'message-id', role: MessageType.User, content: 'Message' }];

jest.mock('react-router', () => ({
  ...jest.requireActual('react-router'),
  useParams: () => ({ id: mockRouteChatId }),
}));
jest.mock('./reply-word-action', () => ({
  ChatWordDocuments: (props: Record<string, unknown>) => mockChatWordDocuments(props),
  prepareReplyWordText: (text: string) => text.trim(),
}));

jest.mock('@/components/message-input/next', () => ({
  NextMessageInput: (props: Record<string, unknown>) =>
    mockNextMessageInput(props),
}));
jest.mock(
  '@/components/message-item',
  () => (props: Record<string, unknown>) => mockMessageItem(props),
);
jest.mock('@/components/virtual-message-list', () => ({
  VirtualMessageList: ({
    items,
    renderItem,
  }: {
    items: unknown[];
    renderItem: (item: unknown, index: number) => null;
  }) =>
    items.map((item, index) => (
      <div key={index}>{renderItem(item, index)}</div>
    )),
}));
jest.mock('@/components/pdf-drawer', () => () => null);
jest.mock('@/components/pdf-drawer/hooks', () => ({
  useClickDrawer: () => ({
    visible: false,
    hideModal: jest.fn(),
    documentId: '',
    selectedChunk: undefined,
    clickDocumentButton: jest.fn(),
  }),
}));
jest.mock('@/hooks/use-chat-request', () => ({
  useFetchChat: () => ({ data: mockDialog, loading: false }),
  useGetChatSearchParams: () => mockUseGetChatSearchParams(),
}));
// The chat box only asks the model list whether the chat's model can think.
jest.mock('@/hooks/use-llm-request', () => ({
  useModelThinkingSupport: () => mockThinkingSupport,
}));
jest.mock('@/hooks/use-user-setting-request', () => ({
  useFetchUserInfo: () => ({ data: { id: 'test-user', nickname: '', avatar: '' } }),
}));
jest.mock('@/utils/chat', () => ({
  buildMessageUuidWithRole: () => 'message-key',
}));
jest.mock('../../hooks/use-button-disabled', () => ({
  useGetSendButtonDisabled: () => false,
  useSendButtonDisabled: () => false,
}));
jest.mock('../../hooks/use-create-conversation', () => ({
  useCreateConversationBeforeUploadDocument: () => ({
    createConversationBeforeUploadDocument: jest.fn(),
  }),
}));
jest.mock('../../hooks/use-send-chat-message', () => ({
  useSendMessage: () => ({
    value: '',
    scrollRef: { current: null },
    messageContainerRef: { current: null },
    sendLoading: false,
    messages: mockMessages,
    isUploading: false,
    handleInputChange: jest.fn(),
    handlePressEnter: jest.fn(),
    regenerateMessage: jest.fn(),
    removeMessageById: jest.fn(),
    handleUploadFile: jest.fn(),
    removeFile: jest.fn(),
    hydrateFromServer: mockHydrateFromServer,
    stopOutputMessage: jest.fn(),
  }),
}));
jest.mock('../../utils', () => ({
  buildMessageItemReference: () => undefined,
}));
jest.mock('../use-show-internet', () => ({
  useShowInternet: () => false,
}));

function buildConversation(id: string, source = ChatSessionSource.Normal) {
  return {
    id,
    chat_id: 'chat-id',
    name: 'Conversation',
    source,
    avatar: '',
    create_date: '',
    create_time: 0,
    update_date: '',
    update_time: 0,
    is_new: true as const,
    messages: [
      {
        id: 'old-message',
        role: MessageType.User,
        content: 'Old conversation message',
      },
    ],
  };
}

// A conversation saved before. The client type only knows new ones, so its
// shape is asserted here rather than checked.
type IClientConversation =
  import('@/interfaces/database/chat').IClientConversation;

function savedConversation(id: string) {
  return {
    ...buildConversation(id),
    is_new: false,
  } as unknown as IClientConversation;
}

describe('SingleChatBox conversation hydration', () => {
  beforeEach(() => {
    mockHydrateFromServer.mockClear();
    mockUseGetChatSearchParams.mockReset();
    mockChatWordDocuments.mockClear();
    mockRouteChatId = undefined;
    mockMessages = [{ id: 'message-id', role: MessageType.User, content: 'Message' }];
    mockNextMessageInput.mockClear();
    mockMessageItem.mockClear();
    mockDialog = { icon: '' };
    mockThinkingSupport = 'supported';
  });

  describe('deep-thinking toggle', () => {
    beforeEach(() => {
      mockUseGetChatSearchParams.mockReturnValue({
        conversationId: 'current-conversation',
      });
    });

    it('shows the toggle with the chat setting as its default', () => {
      mockDialog = { icon: '', llm_setting: { thinking: 'enabled' } };

      render(
        <SingleChatBox
          conversation={buildConversation('current-conversation')}
        />,
      );

      expect(mockNextMessageInput.mock.calls.at(-1)?.[0]).toMatchObject({
        showDeepThinking: true,
        defaultDeepThinking: true,
        thinkingSupport: 'supported',
      });
    });

    it('reads an older boolean setting as the default', () => {
      mockDialog = { icon: '', llm_setting: { thinking: true } };

      render(
        <SingleChatBox
          conversation={buildConversation('current-conversation')}
        />,
      );

      expect(mockNextMessageInput.mock.calls.at(-1)?.[0]).toMatchObject({
        defaultDeepThinking: true,
      });
    });

    it.each([
      ['a chat that left the choice to "default"', { thinking: 'default' }],
      ['a chat that saved no setting', {}],
    ])(
      'starts the toggle off for %s, whatever the model does by default',
      (_name, llmSetting) => {
        mockDialog = { icon: '', llm_setting: llmSetting };

        render(
          <SingleChatBox
            conversation={buildConversation('current-conversation')}
          />,
        );

        expect(mockNextMessageInput.mock.calls.at(-1)?.[0]).toMatchObject({
          showDeepThinking: true,
          defaultDeepThinking: false,
        });
      },
    );

    it('hides the toggle for a model the list says cannot think', () => {
      mockThinkingSupport = 'unsupported';

      render(
        <SingleChatBox
          conversation={buildConversation('current-conversation')}
        />,
      );

      expect(mockNextMessageInput.mock.calls.at(-1)?.[0]).toMatchObject({
        showDeepThinking: false,
        defaultDeepThinking: false,
      });
    });

    it('keeps the toggle for a model the list says nothing about', () => {
      mockThinkingSupport = 'unknown';

      render(
        <SingleChatBox
          conversation={buildConversation('current-conversation')}
        />,
      );

      expect(mockNextMessageInput.mock.calls.at(-1)?.[0]).toMatchObject({
        showDeepThinking: true,
        thinkingSupport: 'unknown',
      });
    });
  });

  it('ignores stale messages while the URL points to a new conversation', () => {
    mockUseGetChatSearchParams.mockReturnValue({
      conversationId: 'new-conversation',
    });

    render(
      <SingleChatBox conversation={buildConversation('old-conversation')} />,
    );

    expect(mockHydrateFromServer).not.toHaveBeenCalled();
  });

  it('hydrates messages when the conversation matches the URL', async () => {
    const conversation = buildConversation('current-conversation');
    mockUseGetChatSearchParams.mockReturnValue({
      conversationId: conversation.id,
    });

    render(<SingleChatBox conversation={conversation} />);

    await waitFor(() => {
      expect(mockHydrateFromServer).toHaveBeenCalledWith(
        conversation.id,
        conversation.messages,
      );
    });
  });

  it.each([
    { source: ChatSessionSource.Normal, expectedDisabled: false },
    { source: ChatSessionSource.ChatChannel, expectedDisabled: true },
    { source: ChatSessionSource.EmbedWeb, expectedDisabled: true },
  ])(
    'sets the message input disabled state for $source conversations',
    ({ source, expectedDisabled }) => {
      const conversation = buildConversation('current-conversation', source);
      mockUseGetChatSearchParams.mockReturnValue({
        conversationId: conversation.id,
      });

      render(<SingleChatBox conversation={conversation} />);

      const inputProps = mockNextMessageInput.mock.calls.at(-1)?.[0];
      expect(inputProps).toMatchObject({
        disabled: expectedDisabled,
        sendDisabled: expectedDisabled,
      });
    },
  );

  it.each([
    { source: ChatSessionSource.Normal, expectedActions: true },
    { source: ChatSessionSource.ChatChannel, expectedActions: false },
    { source: ChatSessionSource.EmbedWeb, expectedActions: false },
  ])(
    'sets message actions for $source conversations',
    ({ source, expectedActions }) => {
      const conversation = buildConversation('current-conversation', source);
      mockUseGetChatSearchParams.mockReturnValue({
        conversationId: conversation.id,
      });

      render(<SingleChatBox conversation={conversation} />);

      const messageItemProps = mockMessageItem.mock.calls.at(-1)?.[0];
      const expectedAction = expectedActions ? expect.any(Function) : undefined;
      expect(messageItemProps).toMatchObject({
        regenerateMessage: expectedAction,
        removeMessageById: expectedAction,
        showLikeButton: expectedActions,
      });
    },
  );
});

describe('Word files on the ordinary chat route', () => {
  beforeEach(() => {
    mockChatWordDocuments.mockClear();
    mockRouteChatId = 'route-chat';
    mockUseGetChatSearchParams.mockReturnValue({
      conversationId: 'session-1',
      dialogId: 'stale-query-chat',
    });
    mockMessages = [
      {
        id: 'server-reply',
        role: MessageType.Assistant,
        content: 'Ready',
      },
    ];
  });

  it('uses the path chat id for a saved assistant reply', () => {
    render(<SingleChatBox conversation={savedConversation('session-1')} />);
    expect(mockChatWordDocuments).toHaveBeenCalledWith(
      expect.objectContaining({
        source: {
          chat_id: 'route-chat',
          session_id: 'session-1',
          message_id: 'server-reply',
        },
      }),
    );
  });

  it('does not show Word files from a stale conversation snapshot', () => {
    render(<SingleChatBox conversation={savedConversation('old-session')} />);
    expect(mockChatWordDocuments).not.toHaveBeenCalled();
  });
});

// Read where the document card of a message stands.
const mockCarriedDocuments = jest.fn();

describe('documents the messages carry', () => {
  beforeEach(() => {
    mockCarriedDocuments.mockReset();
    mockUseGetChatSearchParams.mockReturnValue({
      conversationId: 'current-conversation',
    });
    mockMessageItem.mockImplementation(() => {
      mockCarriedDocuments([...useShownDocuments().carried].sort());
      return null;
    });
  });

  afterEach(() => {
    mockMessageItem.mockImplementation(() => null);
  });

  it('are told to the cards of the conversation, each once', () => {
    mockMessages = [
      {
        id: 'first',
        role: MessageType.Assistant,
        content: '',
        downloads: [{ doc_id: 'doc-1', filename: '季度总结.pptx' }],
      },
      {
        id: 'second',
        role: MessageType.Assistant,
        content: '',
        downloads: [{ doc_id: 'doc-1', filename: '季度总结.pptx' }],
        attachment: { doc_id: 'doc-7' },
      },
    ];

    render(
      <SingleChatBox conversation={buildConversation('current-conversation')} />,
    );

    // Each message's card is told the same documents, the shared one once.
    const toldEach = mockCarriedDocuments.mock.calls.map(([ids]) => ids);
    expect(toldEach).toEqual([
      ['doc-1', 'doc-7'],
      ['doc-1', 'doc-7'],
    ]);
  });
});
