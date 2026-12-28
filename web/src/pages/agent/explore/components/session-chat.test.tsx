import { act, fireEvent, render, screen } from '@testing-library/react';
import { Fragment } from 'react';
import { useShownDocuments } from '@/components/document-download-button/conversation-documents';
import { AgentCategory, AgentSessionSource } from '@/constants/agent';
import {
  getBuiltinAppCanvasIdsSnapshot,
  parseBuiltinAppCanvasIds,
  rememberBuiltinHomeCanvasId,
} from '@/layouts/components/app-sidebar/navigation';
import {
  conversationKbIdsKey,
  readConversationKbIds,
  rememberConversationKbIds,
} from '@/utils/conversation-kb-ids';
import { SessionChat } from './session-chat';

// Keep imported bindings out of type positions in this jest.mock file.
const mockNextMessageInput = jest.fn<null, [props: Record<string, unknown>]>(
  () => null,
);
const mockUseExploreUrlParams = jest.fn();
const mockShouldShowParameterDialog = jest.fn();
const mockHandlePressEnter = jest.fn();
const mockResumeQuestion = jest.fn();
const mockSetDerivedMessages = jest.fn();
const mockUseSendSessionMessage = jest.fn();
const mockMessageItem = jest.fn<React.ReactNode, [props: Record<string, any>]>(
  () => null,
);
const mockVirtualMessageList = jest.fn<
  React.ReactNode,
  [props: Record<string, any>]
>(() => null);
const mockSetSessionId = jest.fn();

function renderMessageItems(props: Record<string, any>) {
  return (
    <>
      {props.items.map((item: { id?: string }, index: number) => (
        <Fragment key={item.id ?? index}>
          {props.renderItem(item, index)}
        </Fragment>
      ))}
    </>
  );
}

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));
jest.mock('@/components/message-input/next', () => ({
  NextMessageInput: (props: Record<string, unknown>) =>
    mockNextMessageInput(props),
}));
jest.mock('@/components/next-markdown-content', () => () => null);
jest.mock('@/components/next-message-item', () => ({
  __esModule: true,
  default: (props: Record<string, unknown>) => mockMessageItem(props),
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
jest.mock('@/components/virtual-message-list', () => ({
  VirtualMessageList: (props: Record<string, any>) =>
    mockVirtualMessageList(props),
}));
// What the picker reports next; a test sets it before clicking.
let nextPick = ['kb-shared'];
const mockHomeKnowledgePicker = jest.fn<
  React.ReactNode,
  [{ value: string[]; onChange: (ids: string[]) => void; disabled?: boolean }]
>((props) => (
  <button
    type="button"
    data-testid="home-knowledge-picker"
    disabled={props.disabled}
    onClick={() => props.onChange(nextPick)}
  >
    {props.value.join(' ')}
  </button>
));
jest.mock('./home-knowledge-picker', () => ({
  HomeKnowledgePicker: (props: {
    value: string[];
    onChange: (ids: string[]) => void;
    disabled?: boolean;
  }) => mockHomeKnowledgePicker(props),
}));
jest.mock('./home-model-picker', () => ({
  HomeModelSetupHint: () => null,
  HomeModelPicker: (props: {
    value: string;
    onChange: (value: string) => void;
  }) => (
    <button
      type="button"
      data-testid="home-model-picker"
      onClick={() => props.onChange('picked-model@OpenAI')}
    >
      {props.value}
    </button>
  ),
}));
const mockUploadFile = jest.fn();
jest.mock('@/hooks/use-agent-request', () => ({
  useUploadAgentFileWithProgress: () => ({
    uploadAgentFile: mockUploadFile,
    loading: false,
  }),
}));
const mockUserInfo = jest.fn();
const mockTenantInfo = jest.fn();
jest.mock('@/hooks/use-user-setting-request', () => ({
  useFetchUserInfo: () => mockUserInfo(),
  useFetchTenantInfo: () => mockTenantInfo(),
}));
// The documents a turn asked for are found by this hook; a test says what it
// found.
jest.mock('@/hooks/use-generated-document-request', () => ({
  useTurnDocumentTasks: (options: unknown) => mockTurnDocumentTasks(options),
}));
jest.mock('@/components/document-download-button', () => ({
  // Of an open turn the card tells only through what it offers: the retry,
  // and only of a making that did not end well, as the card does.
  GeneratedDocumentCard: ({
    documentId,
    snapshot,
    openTurn,
  }: {
    documentId: string;
    snapshot?: { status?: string };
    openTurn?: { resume: () => void; busy: boolean };
  }) => (
    <div>
      Document {documentId}
      {openTurn &&
        (snapshot?.status === 'failed' || snapshot?.status === 'expired') && (
          <button
            type="button"
            data-testid="retry-in-turn"
            disabled={openTurn.busy}
            onClick={openTurn.resume}
          >
            retry
          </button>
        )}
    </div>
  ),
}));
const mockTurnDocumentTasks = jest.fn<
  Map<string, unknown[]>,
  [options: unknown]
>(() => new Map());
// Before their requests answered: no user and no team yet.
mockUserInfo.mockReturnValue({ data: { nickname: '', avatar: '' } });
mockTenantInfo.mockReturnValue({ data: {} });
jest.mock('@/pages/agent/debug-content', () => () => null);
jest.mock('@/pages/agent/hooks/use-chat-logic', () => ({
  useAwaitComponentData: () => ({
    buildInputList: () => [],
    handleOk: jest.fn(),
    isWaiting: false,
  }),
}));
jest.mock('@/pages/agent/share/parameter-dialog', () => ({
  ParameterDialog: () => null,
}));
jest.mock('../hooks/use-explore-url-params', () => ({
  useExploreUrlParams: () => mockUseExploreUrlParams(),
}));
jest.mock('../hooks/use-send-session-message', () => ({
  useSendSessionMessage: (...args: unknown[]) => ({
    value: 'Hello',
    derivedMessages: [],
    setValue: jest.fn(),
    fileList: [],
    uploadResponseList: [],
    clearUploadResponseList: jest.fn(),
    virtualizer: {},
    messageContainerRef: { current: null },
    sendLoading: false,
    handleInputChange: jest.fn(),
    handlePressEnter: async (onCreated?: (id: string) => void) => {
      const sent = await mockHandlePressEnter();
      if (sent) onCreated?.('session-created');
      return sent;
    },
    resumeQuestion: mockResumeQuestion,
    stopOutputMessage: jest.fn(),
    sendFormMessage: jest.fn(),
    canvasInfo: {},
    findReferenceByMessageId: jest.fn(),
    appendUploadResponseList: jest.fn(),
    removeFile: jest.fn(),
    parameterDialogVisible: false,
    handleParametersOk: jest.fn(),
    beginInputs: [],
    shouldShowParameterDialog: mockShouldShowParameterDialog,
    setDerivedMessages: mockSetDerivedMessages,
    streamSessionId: undefined,
    requestedSessionId: undefined,
    reapplyStreamedAnswer: jest.fn(),
    ...mockUseSendSessionMessage(...args),
  }),
}));

type SessionDetail = {
  id: string;
  source: string | null;
  message: unknown[];
};

type InputProps = Record<
  string,
  (props: Record<string, unknown>) => Promise<unknown>
>;

function renderSessionChat(options: {
  sessionId?: string;
  isNew?: string;
  session?: SessionDetail;
}) {
  const {
    sessionId = 'session-1',
    isNew = 'false',
    session = {
      id: sessionId,
      source: AgentSessionSource.Agent,
      message: [],
    },
  } = options;
  mockUseExploreUrlParams.mockReturnValue({ sessionId, isNew });

  const view = render(<SessionChat session={session as never} />);

  return {
    inputProps: mockNextMessageInput.mock.calls.at(-1)?.[0] as InputProps,
    view,
  };
}

describe('SessionChat message input source', () => {
  beforeEach(() => {
    mockNextMessageInput.mockClear();
    mockUseExploreUrlParams.mockReset();
    mockShouldShowParameterDialog.mockClear();
    mockUseSendSessionMessage.mockReset();
  });

  it.each([
    { source: AgentSessionSource.Agent, expectedDisabled: false },
    { source: AgentSessionSource.Workflow, expectedDisabled: false },
    { source: null, expectedDisabled: false },
    { source: AgentSessionSource.ChatChannel, expectedDisabled: true },
    { source: AgentSessionSource.EmbedWeb, expectedDisabled: true },
  ])(
    'sets input disabled state for source $source',
    ({ source, expectedDisabled }) => {
      const { inputProps } = renderSessionChat({
        session: { id: 'session-1', source, message: [] },
      });

      expect(inputProps).toMatchObject({
        disabled: expectedDisabled,
        sendDisabled: expectedDisabled,
      });
    },
  );

  it('prefills an editable example without sending, and leaves a draft alone', () => {
    const setValue = jest.fn();
    mockHandlePressEnter.mockClear();
    const home = {
      canvasInfo: {
        canvas_category: AgentCategory.BuiltinAgent,
        home_model: { state: 'configured' },
      },
      setValue,
    };
    mockUseSendSessionMessage.mockReturnValue({ ...home, value: '' });
    const { view } = renderSessionChat({ sessionId: '', isNew: 'true' });
    fireEvent.click(screen.getByText('explore.home.report'));
    expect(setValue).toHaveBeenCalledWith('explore.home.reportPrompt');
    expect(mockHandlePressEnter).not.toHaveBeenCalled();
    mockUseSendSessionMessage.mockReturnValue({ ...home, value: 'draft' });
    view.rerender(<SessionChat />);
    expect(screen.queryByText('explore.home.report')).not.toBeInTheDocument();
  });

  it('uses observed stages only and keeps node payloads private', () => {
    mockUseSendSessionMessage.mockReturnValue({
      canvasInfo: { canvas_category: AgentCategory.BuiltinAgent },
      sendLoading: true,
      streamSessionId: 'session-1',
      progressEvents: [
        { event: 'workflow_started' },
        { event: 'message', data: { start_to_think: true } },
        { event: 'message', data: { content: 'private-text' } },
        { event: 'message', data: { end_to_think: true } },
        {
          event: 'node_started',
          data: { component_type: 'Retrieval', inputs: 'private-text' },
        },
        { event: 'node_logs', data: { logs: 'private-text' } },
        {
          event: 'message',
          session_id: 'other',
          data: { content: 'private-text' },
        },
      ],
    });
    renderSessionChat({});
    expect(screen.getByRole('status')).toHaveTextContent(
      'explore.progress.searching',
    );
    fireEvent.click(screen.getByText('explore.progress.details'));
    expect(screen.getByText('explore.progress.working')).toBeVisible();
    expect(document.body.textContent).not.toMatch(
      /private-text|replying|document/,
    );
  });

  // What the document tools of a turn did is told once the node that ran
  // them is over, by their receipts: a document was made, or that failed.
  it('says a document was made in the turn from the receipts of its tools', () => {
    mockUseSendSessionMessage.mockReturnValue({
      canvasInfo: { canvas_category: AgentCategory.BuiltinAgent },
      sendLoading: true,
      progressEvents: [
        { event: 'workflow_started' },
        { event: 'node_started', data: { component_type: 'Agent' } },
        {
          event: 'node_finished',
          data: {
            component_type: 'Agent',
            outputs: {
              content: 'private-answer',
              tool_invocations: [
                {
                  tool_name: 'generate_document',
                  status: 'success',
                  arguments: { request: 'private-args' },
                  result: 'private-result',
                },
              ],
            },
          },
        },
      ],
    });

    renderSessionChat({});

    expect(screen.getByRole('status')).toHaveTextContent(
      'explore.progress.document',
    );
    fireEvent.click(screen.getByText('explore.progress.details'));
    expect(screen.getByText('explore.progress.working')).toBeVisible();
    expect(document.body.textContent).not.toMatch(/private-/);
  });

  it('says that a document failed from the receipt of its tool', () => {
    mockUseSendSessionMessage.mockReturnValue({
      canvasInfo: { canvas_category: AgentCategory.BuiltinAgent },
      sendLoading: true,
      progressEvents: [
        { event: 'workflow_started' },
        {
          event: 'node_finished',
          data: {
            component_type: 'Agent',
            outputs: {
              tool_invocations: [
                {
                  tool_name: 'revise_document',
                  status: 'error',
                  error: 'private-error',
                },
              ],
            },
          },
        },
      ],
    });

    renderSessionChat({});

    expect(screen.getByRole('status')).toHaveTextContent(
      'explore.progress.documentFailed',
    );
    expect(document.body.textContent).not.toMatch(/private-/);
  });

  // No event tells of a tool while it runs, so nothing is said of one then.
  it('says nothing of a document while its tool may still be running', () => {
    mockUseSendSessionMessage.mockReturnValue({
      canvasInfo: { canvas_category: AgentCategory.BuiltinAgent },
      sendLoading: true,
      progressEvents: [
        { event: 'workflow_started' },
        { event: 'node_started', data: { component_type: 'Agent' } },
        { event: 'message', data: { content: 'private-text' } },
      ],
    });

    renderSessionChat({});

    expect(screen.getByRole('status')).toHaveTextContent(
      'explore.progress.replying',
    );
    expect(document.body.textContent).not.toMatch(/document/);
  });

  it('offers to return to a busy chat without showing its stop control here', () => {
    mockUseSendSessionMessage.mockReturnValue({
      canvasInfo: { canvas_category: AgentCategory.BuiltinAgent },
      sendLoading: true,
      requestedSessionId: 'owner',
    });
    mockUseExploreUrlParams.mockReturnValue({
      sessionId: 'other',
      setSessionId: mockSetSessionId,
    });
    render(<SessionChat />);
    expect(mockNextMessageInput.mock.calls.at(-1)?.[0]).toMatchObject({
      sendLoading: false,
      sendDisabled: true,
    });
    fireEvent.click(screen.getByText('explore.progress.back'));
    expect(mockSetSessionId).toHaveBeenCalledWith('owner');
  });

  it('lets the home assistant page pick the model for the next message', () => {
    const seenOptions: unknown[] = [];
    mockUseSendSessionMessage.mockImplementation((_session, options) => {
      seenOptions.push(options);
      return {
        canvasInfo: { canvas_category: AgentCategory.BuiltinAgent },
        defaultLlmId: 'canvas-model@OpenAI',
      };
    });

    renderSessionChat({});

    const picker = screen.getByTestId('home-model-picker');
    expect(picker).toHaveTextContent('canvas-model@OpenAI');
    expect(seenOptions[seenOptions.length - 1]).toEqual({
      draftOwner: null,
      kbIds: [],
      llmId: '',
      onForeignSettled: expect.any(Function),
      onForeignFailure: expect.any(Function),
    });

    fireEvent.click(picker);

    expect(picker).toHaveTextContent('picked-model@OpenAI');
    expect(seenOptions[seenOptions.length - 1]).toEqual({
      draftOwner: null,
      kbIds: [],
      llmId: 'picked-model@OpenAI',
      onForeignSettled: expect.any(Function),
      onForeignFailure: expect.any(Function),
    });
  });

  it('disables input while the selected session detail is pending', () => {
    const { inputProps } = renderSessionChat({
      sessionId: 'session-2',
      session: {
        id: 'session-1',
        source: AgentSessionSource.Agent,
        message: [],
      },
    });

    expect(inputProps).toMatchObject({ disabled: true, sendDisabled: true });
  });

  it('does not carry a previous channel source into a new session', () => {
    const { inputProps } = renderSessionChat({
      sessionId: undefined,
      isNew: 'true',
      session: {
        id: 'session-channel',
        source: AgentSessionSource.ChatChannel,
        message: [],
      },
    });

    expect(inputProps).toMatchObject({ disabled: false, sendDisabled: false });
  });
});

describe('SessionChat message hydration', () => {
  const sessionDetail = (id: string, message: unknown[]): SessionDetail => ({
    id,
    source: AgentSessionSource.Agent,
    message,
  });

  // The backend files the question and its answer under the same message id.
  const persistedQuestion = [
    { id: 'message-1', role: 'user', content: '你好' },
  ];

  function renderNewConversation(value = '你好') {
    mockUseSendSessionMessage.mockReturnValue({ value });
    return renderSessionChat({
      sessionId: undefined,
      isNew: 'true',
      session: sessionDetail('session-old', []),
    });
  }

  function selectSession(view: unknown, session: SessionDetail) {
    mockUseExploreUrlParams.mockReturnValue({
      sessionId: session.id,
      isNew: 'false',
    });
    (view as { rerender: (ui: unknown) => void }).rerender(
      <SessionChat session={session as never} />,
    );
  }

  beforeEach(() => {
    mockNextMessageInput.mockClear();
    mockUseExploreUrlParams.mockReset();
    mockShouldShowParameterDialog.mockClear();
    mockUseSendSessionMessage.mockReset();
    mockHandlePressEnter.mockReset();
    mockSetDerivedMessages.mockReset();
  });

  it.each([
    { detail: [], name: 'no messages yet' },
    {
      detail: persistedQuestion,
      name: 'only the persisted question',
    },
  ])(
    'keeps the sent question when the created session detail holds $name',
    async ({ detail }) => {
      mockHandlePressEnter.mockResolvedValue(true);
      const { inputProps, view } = renderNewConversation();

      await act(async () => {
        await inputProps.onPressEnter({});
      });
      mockSetDerivedMessages.mockClear();

      const created = sessionDetail('session-created', []);
      selectSession(view, created);
      selectSession(view, sessionDetail('session-created', detail));

      expect(mockSetDerivedMessages).not.toHaveBeenCalled();
    },
  );

  it('replaces the list with the detail of a session the user selects', async () => {
    mockHandlePressEnter.mockResolvedValue(true);
    const { inputProps, view } = renderNewConversation();

    await act(async () => {
      await inputProps.onPressEnter({});
    });
    selectSession(view, sessionDetail('session-created', []));
    mockSetDerivedMessages.mockClear();

    const history = [
      ...persistedQuestion,
      { id: 'message-1', role: 'assistant', content: '你好！' },
    ];
    selectSession(view, sessionDetail('session-other', history));

    expect(mockSetDerivedMessages).toHaveBeenLastCalledWith(history);
  });

  it('hydrates the selected session when the question was not sent', async () => {
    mockHandlePressEnter.mockResolvedValue(false);
    const { inputProps, view } = renderNewConversation();

    await act(async () => {
      await inputProps.onPressEnter({});
    });
    mockSetDerivedMessages.mockClear();

    selectSession(view, sessionDetail('session-1', persistedQuestion));

    expect(mockSetDerivedMessages).toHaveBeenLastCalledWith(persistedQuestion);
  });

  it('hydrates the selected session when the input is empty', async () => {
    mockHandlePressEnter.mockResolvedValue(true);
    const { inputProps, view } = renderNewConversation('   ');

    await act(async () => {
      await inputProps.onPressEnter({});
    });
    mockSetDerivedMessages.mockClear();

    selectSession(view, sessionDetail('session-1', persistedQuestion));

    expect(mockSetDerivedMessages).toHaveBeenLastCalledWith(persistedQuestion);
  });
});

describe('SessionChat drafts', () => {
  const detail = (id: string): SessionDetail => ({
    id,
    source: AgentSessionSource.Agent,
    message: [],
  });
  const lastInputValue = () =>
    (mockNextMessageInput.mock.calls.at(-1)?.[0] as InputProps).value;

  // The input follows what the page sets, as the real hook does.
  function renderWithInput(startingText: string, messages: unknown[]) {
    let typed = startingText;
    mockUseSendSessionMessage.mockImplementation(() => ({
      value: typed,
      setValue: (next: string) => {
        typed = next;
      },
      derivedMessages: messages,
      fileList: [],
      uploadResponseList: [],
      clearUploadResponseList: jest.fn(),
    }));
    const params = { sessionId: 'session-1', isNew: 'false' };
    mockUseExploreUrlParams.mockReturnValue({
      ...params,
      setSessionId: mockSetSessionId,
    });
    return render(<SessionChat session={detail('session-1') as never} />);
  }

  function showSession(
    view: { rerender: (element: React.ReactElement) => void },
    params: { sessionId?: string; isNew: string },
  ) {
    mockUseExploreUrlParams.mockReturnValue({
      ...params,
      setSessionId: mockSetSessionId,
    });
    view.rerender(<SessionChat session={detail('session-1') as never} />);
  }

  beforeEach(() => {
    mockUseExploreUrlParams.mockReset();
    mockUseSendSessionMessage.mockReset();
    mockSetSessionId.mockReset();
  });

  afterEach(() => {
    mockMessageItem.mockImplementation(() => null);
    mockVirtualMessageList.mockImplementation(() => null);
  });

  // 工单 GLM复核-1223 P0-3: attachments leave with their session even while
  // its send is in flight, and coming back hands them — with the same file
  // ids — to the input again.
  it('returns late uploads to their own draft and ignores a removed same-name file', async () => {
    let uploads: { id: string }[] = [],
      files: File[] = [];
    let finish: (value: unknown) => void = () => {};
    const first = new File(['first'], 'plan.docx');
    const second = new File(['second'], 'plan.docx');
    mockUploadFile.mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          finish = resolve;
        }),
    );
    mockUseSendSessionMessage.mockImplementation(() => ({
      value: '',
      fileList: files,
      uploadResponseList: uploads,
      appendUploadResponseList: (records: { id: string }[], batch: File[]) => {
        uploads = records;
        files = batch;
      },
      clearUploadResponseList: () => {
        uploads = [];
        files = [];
      },
    }));
    mockUseExploreUrlParams.mockReturnValue({
      sessionId: 'session-1',
      isNew: 'false',
    });
    const view = render(<SessionChat session={detail('session-1') as never} />);
    const input = mockNextMessageInput.mock.calls.at(-1)?.[0] as {
      onUpload: (f: File[], opts: object) => Promise<void>;
      removeFile: (file: File) => void;
    };
    const pending = input.onUpload([first, second], {});
    input.removeFile(first);
    showSession(view, { sessionId: 'session-2', isNew: 'false' });
    await act(async () => {
      finish({ code: 0, data: [{ id: 'first' }, { id: 'second' }] });
      await pending;
    });
    expect(uploads).toEqual([]);
    showSession(view, { sessionId: 'session-1', isNew: 'false' });
    expect(uploads).toEqual([{ id: 'second' }]);
    expect(files[0]).toBe(second);
  });

  it('keeps the attachments of a sending session with their file ids', () => {
    const file = new File(['x'], 'plan.docx');
    const uploaded = { id: 'doc-1' };
    const appended: [unknown[], File[]][] = [];
    let typed = '';
    const state = { sendLoading: true, uploads: [uploaded], files: [file] };
    mockUseExploreUrlParams.mockReturnValue({
      sessionId: 'session-1',
      isNew: 'false',
      setSessionId: mockSetSessionId,
    });
    mockUseSendSessionMessage.mockImplementation(() => ({
      value: typed,
      setValue: (next: string) => {
        typed = next;
      },
      derivedMessages: [],
      sendLoading: state.sendLoading,
      streamSessionId: 'session-1',
      requestedSessionId: 'session-1',
      uploadResponseList: state.uploads,
      fileList: state.files,
      appendUploadResponseList: (u: unknown[], f: File[]) => {
        appended.push([u, f]);
      },
      clearUploadResponseList: jest.fn(),
    }));
    const view = render(<SessionChat session={detail('session-1') as never} />);
    // Leaving: the shared upload list still holds the sending session's
    // attachments at the moment of the switch; the swap effect clears it.
    showSession(view, { sessionId: 'session-2', isNew: 'false' });
    state.sendLoading = false;
    state.uploads = [];
    state.files = [];
    showSession(view, { sessionId: 'session-1', isNew: 'false' });
    const pair = appended.find(([u]) => (u as unknown[]).length === 1);
    expect(pair).toBeDefined();
    expect((pair?.[0] as unknown[])[0]).toBe(uploaded);
    expect((pair?.[1] as File[])[0]).toBe(file);
  });
  it('does not treat switching existing sessions after sending as creating one', async () => {
    const view = renderWithInput('session one', []);
    mockHandlePressEnter.mockResolvedValueOnce(true);
    const input = mockNextMessageInput.mock.calls.at(-1)?.[0] as InputProps;
    await act(async () => {
      await input.onPressEnter({});
    });
    showSession(view, { sessionId: 'session-2', isNew: 'false' });
    expect(lastInputValue()).toBe('');
  });

  it('keeps what was typed with the session it was typed in', () => {
    const view = renderWithInput('draft for session 1', []);

    showSession(view, { sessionId: 'session-2', isNew: 'false' });
    expect(lastInputValue()).toBe('');

    showSession(view, { sessionId: 'session-1', isNew: 'false' });
    expect(lastInputValue()).toBe('draft for session 1');
  });

  it('types an edited question into a new conversation and keeps the old draft', () => {
    const question = '去年的培训计划是什么？';
    mockVirtualMessageList.mockImplementation(renderMessageItems);
    mockMessageItem.mockImplementation((props) => (
      <button
        type="button"
        data-testid="edit-question"
        onClick={() =>
          (props.editMessage as (item: unknown) => void)(props.item)
        }
      >
        edit
      </button>
    ));
    const view = renderWithInput('unsent text in session 1', [
      { id: 'message-1', role: 'user', content: question },
    ]);

    fireEvent.click(screen.getByTestId('edit-question'));
    expect(mockSetSessionId).toHaveBeenCalledWith('', true);

    showSession(view, { sessionId: undefined, isNew: 'true' });
    expect(lastInputValue()).toBe(question);

    showSession(view, { sessionId: 'session-1', isNew: 'false' });
    expect(lastInputValue()).toBe('unsent text in session 1');
  });
});

describe('SessionChat knowledge bases', () => {
  const Team = 'team-a';
  const Me = 'user-1';
  const keyOf = (sessionId: string) =>
    conversationKbIdsKey({ tenantId: Team, userId: Me }, sessionId);
  const detail = (id: string) => ({
    id,
    source: AgentSessionSource.Agent,
    message: [],
  });
  const picker = () => screen.getByTestId('home-knowledge-picker');
  const lastKbIds = () =>
    (
      mockUseSendSessionMessage.mock.calls.at(-1)?.[1] as {
        kbIds: string[];
      }
    ).kbIds;
  const knownUser = () => {
    mockUserInfo.mockReturnValue({
      data: { id: Me, nickname: '', avatar: '' },
    });
    mockTenantInfo.mockReturnValue({ data: { tenant_id: Team } });
  };

  const unknownUser = () => {
    mockUserInfo.mockReturnValue({ data: { nickname: '', avatar: '' } });
    mockTenantInfo.mockReturnValue({ data: {} });
  };

  // The home assistant page, the one that picks knowledge bases.
  function renderAssistant(options: { sessionId?: string; isNew?: string }) {
    mockUseSendSessionMessage.mockImplementation(() => ({
      canvasInfo: { canvas_category: AgentCategory.BuiltinAgent },
      defaultLlmId: 'canvas-model@OpenAI',
    }));
    return renderSessionChat(options);
  }

  function showConversation(
    view: { rerender: (element: React.ReactElement) => void },
    sessionId: string,
    isNew = 'false',
  ) {
    mockUseExploreUrlParams.mockReturnValue({ sessionId, isNew });
    view.rerender(<SessionChat session={detail(sessionId) as never} />);
  }

  beforeEach(() => {
    localStorage.clear();
    nextPick = ['kb-shared'];
    mockUseSendSessionMessage.mockReset();
    mockHandlePressEnter.mockReset();
    knownUser();
  });

  afterEach(unknownUser);

  it('restores the knowledge bases of a reopened conversation', () => {
    rememberConversationKbIds(keyOf('session-1'), ['kb-shared']);

    renderAssistant({ sessionId: 'session-1' });

    expect(picker()).toHaveTextContent('kb-shared');
    expect(lastKbIds()).toEqual(['kb-shared']);
  });

  it('keeps each conversation its own selection', () => {
    const { view } = renderAssistant({ sessionId: 'session-1' });

    fireEvent.click(picker());
    showConversation(view, 'session-2');
    expect(lastKbIds()).toEqual([]);

    nextPick = ['kb-other'];
    fireEvent.click(picker());
    showConversation(view, 'session-1');
    expect(lastKbIds()).toEqual(['kb-shared']);

    showConversation(view, 'session-2');
    expect(lastKbIds()).toEqual(['kb-other']);
  });

  it('reads no selection of another user or another team', () => {
    rememberConversationKbIds(
      conversationKbIdsKey({ tenantId: Team, userId: 'user-2' }, 'session-1'),
      ['kb-theirs'],
    );
    rememberConversationKbIds(
      conversationKbIdsKey({ tenantId: 'team-b', userId: Me }, 'session-1'),
      ['kb-theirs'],
    );

    renderAssistant({ sessionId: 'session-1' });

    expect(lastKbIds()).toEqual([]);
  });

  it.each([false, true])(
    'keeps the saved selection when leaving a new conversation (creating: %s)',
    async (creating) => {
      rememberConversationKbIds(keyOf('existing'), ['kb-existing']);
      const { inputProps, view } = renderAssistant({
        sessionId: '',
        isNew: 'true',
      });
      fireEvent.click(picker());
      let finish!: () => void;
      let pending: Promise<unknown> | undefined;
      if (creating) {
        mockHandlePressEnter.mockReturnValueOnce(
          new Promise((resolve) => {
            finish = () => resolve(false);
          }),
        );
        act(() => {
          pending = inputProps.onPressEnter({});
        });
      }
      showConversation(view, 'existing');
      if (creating) {
        await act(async () => {
          finish();
          await pending;
        });
      }
      const shown = lastKbIds();
      view.unmount();
      renderAssistant({ sessionId: 'existing' });
      expect(lastKbIds()).toEqual(['kb-existing']);
      expect(shown).toEqual(['kb-existing']);
    },
  );

  it('lets a first question take the picked knowledge bases into the conversation it creates', async () => {
    const { inputProps, view } = renderAssistant({
      sessionId: undefined,
      isNew: 'true',
    });
    fireEvent.click(picker());
    mockHandlePressEnter.mockResolvedValue(true);

    await act(async () => {
      await inputProps.onPressEnter({});
    });
    showConversation(view, 'session-created');

    // The page is opened again on that conversation.
    view.unmount();
    renderAssistant({ sessionId: 'session-created' });

    expect(picker()).toHaveTextContent('kb-shared');
    expect(lastKbIds()).toEqual(['kb-shared']);
  });

  it('keeps nothing for a conversation that has not started', () => {
    const { view } = renderAssistant({ sessionId: undefined, isNew: 'true' });

    fireEvent.click(picker());
    view.unmount();
    renderAssistant({ sessionId: undefined, isNew: 'true' });

    expect(lastKbIds()).toEqual([]);
  });

  it('forgets a withdrawn knowledge base so it is not restored again', () => {
    rememberConversationKbIds(keyOf('session-1'), ['kb-shared']);
    const { view } = renderAssistant({ sessionId: 'session-1' });

    // The picker drops what the lookup no longer returns.
    nextPick = [];
    fireEvent.click(picker());
    view.unmount();

    renderAssistant({ sessionId: 'session-1' });

    expect(lastKbIds()).toEqual([]);
    expect(readConversationKbIds(keyOf('session-1'))).toEqual([]);
  });

  it('restores the selection once the user and team are known', () => {
    rememberConversationKbIds(keyOf('session-1'), ['kb-shared']);
    unknownUser();
    const { view } = renderAssistant({ sessionId: 'session-1' });
    expect(lastKbIds()).toEqual([]);

    knownUser();
    showConversation(view, 'session-1');

    expect(lastKbIds()).toEqual(['kb-shared']);
  });

  it('remembers what was picked before the user and team were known', () => {
    unknownUser();
    const { view } = renderAssistant({ sessionId: 'session-1' });
    fireEvent.click(picker());

    knownUser();
    showConversation(view, 'session-1');
    view.unmount();
    renderAssistant({ sessionId: 'session-1' });

    expect(lastKbIds()).toEqual(['kb-shared']);
  });
});

describe('SessionChat waiting for an answer', () => {
  type Message = { id: string; role: string; content: string };
  const question: Message = { id: 'q1', role: 'user', content: '你好' };
  const answer: Message = {
    id: 'a1',
    role: 'assistant',
    content: '你好，有什么可以帮你？',
  };

  // The list itself is mocked away; its items are rendered the way it renders them.
  function renderItems() {
    const listProps = mockVirtualMessageList.mock.calls.at(-1)?.[0] as {
      items: Message[];
      renderItem: (item: Message, index: number) => React.ReactNode;
    };
    return render(
      <>
        {listProps.items.map((item, index) => (
          <Fragment key={item.id}>{listProps.renderItem(item, index)}</Fragment>
        ))}
      </>,
    );
  }

  function chatWith(messages: Message[], sendLoading: boolean) {
    mockUseExploreUrlParams.mockReset();
    mockUseSendSessionMessage.mockReset();
    mockUseSendSessionMessage.mockReturnValue({
      derivedMessages: messages,
      sendLoading,
    });
    renderSessionChat({ isNew: 'true' });
    renderItems();
  }

  // Until the first word arrives the conversation ends with the question
  // itself, and nothing on screen said an answer was on its way.
  it('says an answer is on its way while the question is the last message', () => {
    chatWith([question], true);

    expect(screen.getByTestId('answer-waiting')).toHaveTextContent(
      'explore.answering',
    );
    expect(screen.getByTestId('answer-waiting')).toHaveTextContent(
      'explore.answeringSlowHint',
    );
  });

  it('drops the hint once the answer has started', () => {
    chatWith([question, answer], true);

    expect(screen.queryByTestId('answer-waiting')).not.toBeInTheDocument();
  });

  // A question is answered by an empty message first, whose dots are all that
  // shows: the hint stands beside them until the first word arrives.
  it('keeps the hint beside the dots of an answer that has not started', () => {
    chatWith([question, { ...answer, content: '' }], true);

    expect(screen.getByTestId('answer-waiting')).toHaveTextContent(
      'explore.answering',
    );
  });

  it('shows no hint when nothing is running', () => {
    chatWith([question], false);

    expect(screen.queryByTestId('answer-waiting')).not.toBeInTheDocument();
  });
});

describe('SessionChat built-in canvases', () => {
  const builtin = { canvas_category: AgentCategory.BuiltinAgent };
  const welcome = () => renderSessionChat({ sessionId: '', isNew: 'true' });

  beforeEach(() => {
    localStorage.clear();
    mockUseExploreUrlParams.mockReset();
    mockUseSendSessionMessage.mockReset();
  });

  afterEach(() => {
    localStorage.clear();
  });

  // The apps have no entry of their own, so one is reached through an old
  // link, in a browser that never listed it.
  it('does not take an app canvas for the home assistant', () => {
    mockUseSendSessionMessage.mockReturnValue({
      value: '',
      canvasInfo: { ...builtin, id: 'app-1', title: '制度问答' },
    });

    welcome();

    expect(localStorage.getItem('builtin-home-canvas-id')).toBeNull();
    const knownApps = parseBuiltinAppCanvasIds(getBuiltinAppCanvasIdsSnapshot());
    expect(knownApps).toEqual(['app-1']);
    // It opens on the app's own welcome screen, with nothing typed, and
    // without the assistant's examples.
    expect(screen.getByText('制度问答')).toBeInTheDocument();
    expect(screen.queryByText('explore.home.report')).not.toBeInTheDocument();
  });

  it('keeps the home assistant on its own entry', () => {
    mockUseSendSessionMessage.mockReturnValue({
      value: '',
      canvasInfo: {
        ...builtin,
        id: 'home-1',
        home_model: { state: 'configured' },
      },
    });

    welcome();

    expect(localStorage.getItem('builtin-home-canvas-id')).toBe('home-1');
    expect(localStorage.getItem('builtin-app-canvas-ids')).toBeNull();
    expect(screen.getByText('explore.home.report')).toBeInTheDocument();
  });

  // The entry page names the home assistant before it opens the canvas.
  it('still knows the home assistant the sidebar opened before', () => {
    rememberBuiltinHomeCanvasId('home-1');
    mockUseSendSessionMessage.mockReturnValue({
      value: '',
      canvasInfo: { ...builtin, id: 'home-1' },
    });

    welcome();

    expect(screen.getByText('explore.home.report')).toBeInTheDocument();
    expect(localStorage.getItem('builtin-app-canvas-ids')).toBeNull();
  });
});

// Read where the document card of a message stands.
const mockCarriedDocuments = jest.fn();

describe('SessionChat documents the messages carry', () => {
  afterEach(() => {
    mockMessageItem.mockImplementation(() => null);
    mockVirtualMessageList.mockImplementation(() => null);
    mockCarriedDocuments.mockReset();
  });

  // A revision is a message of its own, carrying the new version: the cards
  // are told of both, and each shows the version its message carries.
  it('tells the cards of the conversation the documents of its messages', () => {
    mockVirtualMessageList.mockImplementation(renderMessageItems);
    mockMessageItem.mockImplementation(() => {
      mockCarriedDocuments([...useShownDocuments().carried].sort());
      return null;
    });
    mockUseSendSessionMessage.mockReset();
    mockUseSendSessionMessage.mockReturnValue({
      derivedMessages: [
        { id: 'question', role: 'user', content: '做一份季度总结' },
        {
          id: 'made',
          role: 'assistant',
          content: '',
          downloads: [{ doc_id: 'doc-1', filename: '季度总结.pptx' }],
        },
        {
          id: 'revised',
          role: 'assistant',
          content: '',
          downloads: [
            { doc_id: 'doc-2', filename: '季度总结（第二版）.pptx' },
          ],
        },
        {
          id: 'exported',
          role: 'assistant',
          content: '',
          attachment: { doc_id: 'doc-7' },
        },
      ],
    });

    renderSessionChat({});

    // Each message's card is told the same documents.
    const toldEach = mockCarriedDocuments.mock.calls.map(([ids]) => ids);
    expect(toldEach).toEqual([
      ['doc-1', 'doc-2', 'doc-7'],
      ['doc-1', 'doc-2', 'doc-7'],
      ['doc-1', 'doc-2', 'doc-7'],
      ['doc-1', 'doc-2', 'doc-7'],
    ]);
  });
});

describe('SessionChat documents a turn asked for', () => {
  const question = { id: 'question-1', role: 'user', content: '做一份季度总结' };
  // The answer of that turn: it carries the question's id, as the stream tells it.
  const answerOf = (told: Record<string, unknown> = {}) => ({
    id: 'question-1',
    role: 'assistant',
    content: '已生成。',
    ...told,
  });
  // A document bound to the question that asked for it, as the server keeps it.
  const task = { id: 'doc-1', session_id: 'session-1', message_id: 'question-1' };

  // The list itself is mocked away; its items are rendered the way it renders
  // them, each in a place of its own: a turn's question and its answer share
  // an id.
  const renderEachItem = (props: Record<string, any>) => (
    <>
      {props.items.map((item: unknown, index: number) => (
        <div key={index}>{props.renderItem(item, index)}</div>
      ))}
    </>
  );

  // The home assistant while its turn is answered, or after.
  function chatWith(
    messages: unknown[],
    told: { answered?: boolean; source?: string } = {},
  ) {
    mockUseExploreUrlParams.mockReset();
    mockUseSendSessionMessage.mockReset();
    mockUseSendSessionMessage.mockReturnValue({
      derivedMessages: messages,
      sendLoading: Boolean(told.answered),
      canvasInfo: { canvas_category: AgentCategory.BuiltinAgent },
    });
    renderSessionChat({
      session: { id: 'session-1', source: told.source ?? null, message: [] },
    });
  }

  beforeEach(() => {
    mockUserInfo.mockReturnValue({
      data: { id: 'user-1', nickname: '', avatar: '' },
    });
    mockTenantInfo.mockReturnValue({ data: { tenant_id: 'team-1' } });
  });

  afterEach(() => {
    mockVirtualMessageList.mockImplementation(() => null);
    mockTurnDocumentTasks.mockImplementation(() => new Map());
    mockTurnDocumentTasks.mockClear();
    mockUserInfo.mockReturnValue({ data: { nickname: '', avatar: '' } });
    mockTenantInfo.mockReturnValue({ data: {} });
  });

  // A tool of the turn makes a document before any message carries it, and a
  // turn whose answer was cut off carries none after the page was reloaded:
  // its card stands under the question that asked for it, once.
  it('shows under its question a document a turn asked for that no message shows', () => {
    mockVirtualMessageList.mockImplementation(renderEachItem);
    mockMessageItem.mockImplementation((props) => <div>{props.item.role}</div>);
    mockTurnDocumentTasks.mockReturnValue(new Map([['question-1', [task]]]));

    chatWith([question, answerOf({ content: '' })], { answered: true });

    const card = screen.getByText('Document doc-1');
    expect(screen.getAllByText('Document doc-1')).toHaveLength(1);
    expect(card.parentElement?.previousElementSibling).toHaveTextContent('user');
  });

  it('shows no card under a question that asked for nothing', () => {
    mockVirtualMessageList.mockImplementation(renderEachItem);
    mockTurnDocumentTasks.mockReturnValue(new Map([['question-9', [task]]]));

    chatWith([question, answerOf({ content: '' })], { answered: true });

    expect(screen.queryByText('Document doc-1')).not.toBeInTheDocument();
  });

  // What is asked of the server is this conversation, by this user, for the
  // questions in it, leaving out what its messages show.
  it('tells of the turns of this conversation, of who is asking, and of what its messages show', () => {
    mockVirtualMessageList.mockImplementation(renderEachItem);
    chatWith([
      question,
      answerOf({ downloads: [{ doc_id: 'doc-2', filename: '季度总结.pptx' }] }),
    ]);

    expect(mockTurnDocumentTasks).toHaveBeenLastCalledWith({
      sessionId: 'session-1',
      actor: '["user-1","team-1"]',
      turns: new Set(['question-1']),
      shown: new Set(['doc-2']),
      watching: false,
      enabled: true,
    });
  });

  // While the turn is answered the conversation is read again and again: a
  // turn that had to be sent again meets the task it already asked for.
  it('watches the tasks while the turn is answered', () => {
    chatWith([question, answerOf({ content: '' })], { answered: true });

    expect(mockTurnDocumentTasks).toHaveBeenLastCalledWith(
      expect.objectContaining({ watching: true }),
    );
  });

  // A conversation reached from another site is not the user's own.
  it('asks nothing about the documents of a conversation reached from another site', () => {
    chatWith([question], { source: AgentSessionSource.EmbedWeb });

    expect(mockTurnDocumentTasks).toHaveBeenLastCalledWith(
      expect.objectContaining({ enabled: false }),
    );
  });

  // No event tells of a document while a tool makes it: the strip says the
  // step the server told of, and of no other.
  // A making of a version that keeps a heartbeat: the server can say it is
  // being made, and in which step.
  const beating = '2026-12-26T08:00:30Z';

  it('says in the strip the step the server tells of', () => {
    mockTurnDocumentTasks.mockReturnValue(
      new Map([
        [
          'question-1',
          [{ ...task, status: 'running', stage: 'writing', heartbeat_at: beating }],
        ],
      ]),
    );
    chatWith([question, answerOf({ content: '' })], { answered: true });

    expect(screen.getByRole('status')).toHaveTextContent(
      'generatedDocument.making.writing',
    );
    fireEvent.click(screen.getByText('explore.progress.details'));
    expect(
      screen.getByRole('listitem', { current: 'step' }),
    ).toHaveTextContent('generatedDocument.making.writing');
    expect(document.body.textContent).not.toMatch(/planning|layout|saving|%/);
  });

  it('says in the strip only that a document is made while no step was told of', () => {
    mockTurnDocumentTasks.mockReturnValue(
      new Map([
        ['question-1', [{ ...task, status: 'running', heartbeat_at: beating }]],
      ]),
    );
    chatWith([question, answerOf({ content: '' })], { answered: true });

    expect(screen.getByRole('status')).toHaveTextContent(
      'explore.progress.document',
    );
  });

  // The maker of the document reports nothing: the server cannot say it is
  // still being made, and neither does the strip.
  it('says in the strip that it cannot be confirmed while the maker reports nothing', () => {
    mockTurnDocumentTasks.mockReturnValue(
      new Map([
        ['question-1', [{ ...task, status: 'running', stage: 'writing' }]],
      ]),
    );
    chatWith([question, answerOf({ content: '' })], { answered: true });

    expect(screen.getByRole('status')).toHaveTextContent(
      'generatedDocument.unconfirmed',
    );
    expect(document.body.textContent).not.toMatch(/making|progress\.document/);
  });

  it('says in the strip that the document is queued while it waits to be made', () => {
    mockTurnDocumentTasks.mockReturnValue(
      new Map([['question-1', [{ ...task, status: 'pending' }]]]),
    );
    chatWith([question, answerOf({ content: '' })], { answered: true });

    expect(screen.getByRole('status')).toHaveTextContent(
      'generatedDocument.queued',
    );
  });

  it('leaves the strip to the events while the turn makes no document', () => {
    chatWith([question, answerOf({ content: '' })], { answered: true });

    expect(screen.getByRole('status')).toHaveTextContent(
      'explore.progress.waiting',
    );
  });
});

describe('SessionChat continues an unanswered question', () => {
  // What the history of a conversation ends with once a page was reloaded or
  // a connection was lost: the question, under the key it was sent with, and
  // no answer.
  const key = '4f0c9d2e-8b17-4a6e-9f3d-2c5b7a8e1d90';
  const question = { id: key, role: 'user', content: '做一份季度总结' };
  const answer = { id: key, role: 'assistant', content: '已生成。' };
  // A document bound to the question that asked for it, as the server keeps it.
  const task = { id: 'doc-1', session_id: 'session-1', message_id: key };
  it('hides only the known legacy network diagnostic, leaving ordinary Markdown visible', () => {
    openConversation([question, { ...answer, content: '**ERROR**: component: Agent.Invoke: [GraphRunError] network is unreachable' },
      { ...answer, id: 'later', content: '**ERROR**: an example log level' }]);
    expect(screen.getByRole('alert')).toHaveTextContent('explore.progress.interrupted');
    expect(screen.getAllByText('assistant')).toHaveLength(1);
  });

  it('keeps a failed turn retryable after reopening, without showing it as an answer', () => {
    openConversation([question, { ...question, role: 'assistant', content: 'partial', status: 'failed' }]);
    expect(screen.getByRole('alert')).toHaveTextContent('explore.progress.interrupted');
    expect(screen.queryByText('assistant')).not.toBeInTheDocument();
    expect(resume()).toBeInTheDocument();
  });

  const resume = () => screen.queryByTestId('unanswered-resume');

  // The list itself is mocked away; its items are rendered the way it renders
  // them, each in a place of its own: a turn's question and its answer share
  // an id.
  const renderItemInPlace = (props: Record<string, any>) => (
    <>
      {props.items.map((item: unknown, index: number) => (
        <div key={index}>{props.renderItem(item, index)}</div>
      ))}
    </>
  );

  // Opens a conversation the server keeps as `kept` and whose list shows
  // `shown`: by default both end with the question and nothing answered.
  function openConversation(
    kept: unknown[],
    shown: unknown[] = kept,
    told: { sendLoading?: boolean; source?: string; canvasInfo?: unknown } = {},
  ) {
    mockUseExploreUrlParams.mockReset();
    mockUseSendSessionMessage.mockReset();
    mockUseSendSessionMessage.mockReturnValue({
      derivedMessages: shown,
      sendLoading: Boolean(told.sendLoading),
      canvasInfo: told.canvasInfo,
    });
    renderSessionChat({
      session: {
        id: 'session-1',
        source: told.source ?? null,
        message: kept,
      },
    });
  }

  beforeEach(() => {
    mockVirtualMessageList.mockImplementation(renderItemInPlace);
    mockMessageItem.mockImplementation((props) => <div>{props.item.role}</div>);
    mockResumeQuestion.mockReset();
    mockHandlePressEnter.mockReset();
  });

  afterEach(() => {
    mockVirtualMessageList.mockImplementation(() => null);
    mockMessageItem.mockImplementation(() => null);
    mockTurnDocumentTasks.mockReset();
    mockTurnDocumentTasks.mockImplementation(() => new Map());
  });

  it('offers to continue the question the conversation ends with, and only it', () => {
    openConversation([
      { id: 'question-before', role: 'user', content: '上一问' },
      { id: 'answer-before', role: 'assistant', content: '上一答' },
      question,
    ]);

    expect(screen.getByText('explore.unansweredTip')).toBeInTheDocument();
    expect(resume()).toHaveTextContent('explore.unansweredResume');
    // It stands under the question it continues, once in the conversation.
    expect(resume()?.parentElement?.previousElementSibling).toHaveTextContent(
      'user',
    );
    expect(screen.getAllByText('explore.unansweredTip')).toHaveLength(1);
    expect(mockResumeQuestion).not.toHaveBeenCalled();

    fireEvent.click(resume() as HTMLElement);

    // Continued as the server keeps it: the question with the key it carries.
    expect(mockResumeQuestion).toHaveBeenCalledTimes(1);
    expect(mockResumeQuestion).toHaveBeenCalledWith(question);
    // The question is not asked a second time from the input.
    expect(mockHandlePressEnter).not.toHaveBeenCalled();
  });

  it('offers nothing once the last question has its answer', () => {
    openConversation([question, answer]);

    expect(resume()).not.toBeInTheDocument();
  });

  // Another question was asked since the record was read: the list knows of
  // it, the record does not yet.
  it("offers nothing from a list that does not end with the record's last question", () => {
    openConversation([question], [
      question,
      { id: 'asked-since', role: 'user', content: '另一问' },
    ]);

    expect(resume()).not.toBeInTheDocument();
  });

  // The record of another conversation is not asked in this one, whatever
  // the list shows.
  it("offers nothing of a record that is not the shown conversation's", () => {
    mockUseExploreUrlParams.mockReturnValue({
      sessionId: 'session-2',
      isNew: 'false',
    });
    mockUseSendSessionMessage.mockReturnValue({ derivedMessages: [question] });
    render(
      <SessionChat
        session={{ id: 'session-1', source: null, message: [question] } as never}
      />,
    );

    expect(resume()).not.toBeInTheDocument();
  });

  it('offers nothing while a turn is answered, and says an answer is on its way', () => {
    openConversation([question], undefined, { sendLoading: true });

    expect(resume()).not.toBeInTheDocument();
    expect(screen.getByTestId('answer-waiting')).toBeInTheDocument();
  });

  // The card of a document still being made tells of the turn already.
  it('offers nothing while the document of that turn is still being made', () => {
    mockTurnDocumentTasks.mockReturnValue(
      new Map([[key, [{ ...task, status: 'running' }]]]),
    );
    openConversation([question]);

    expect(screen.getByText('Document doc-1')).toBeInTheDocument();
    expect(resume()).not.toBeInTheDocument();
  });

  // A document that did not end well is tried again from its card, by
  // continuing the turn: made again from the card, it would be a second
  // document for one question. The question is not offered twice.
  it.each([
    { name: 'failed', told: { status: 'failed' } },
    { name: 'was cut off', told: { status: 'failed', interrupted: true } },
    { name: 'expired', told: { status: 'expired', expired: true } },
  ])(
    'offers to continue the turn from the card once its document $name',
    ({ told }) => {
      mockTurnDocumentTasks.mockReturnValue(
        new Map([[key, [{ ...task, ...told }]]]),
      );
      openConversation([question]);

      const retry = screen.getByTestId('retry-in-turn');
      expect(retry).toBeEnabled();
      expect(resume()).not.toBeInTheDocument();
      expect(mockResumeQuestion).not.toHaveBeenCalled();

      fireEvent.click(retry);

      // Continued as the server keeps it: under the key the question carries.
      expect(mockResumeQuestion).toHaveBeenCalledTimes(1);
      expect(mockResumeQuestion).toHaveBeenCalledWith(question);
      expect(mockHandlePressEnter).not.toHaveBeenCalled();
    },
  );

  it('tells the card to wait while the turn is answered', () => {
    mockTurnDocumentTasks.mockReturnValue(
      new Map([[key, [{ ...task, status: 'failed' }]]]),
    );
    openConversation([question], undefined, { sendLoading: true });

    expect(screen.getByTestId('retry-in-turn')).toBeDisabled();
    expect(resume()).not.toBeInTheDocument();
  });

  it('tells the card to wait while the home assistant has no model to answer with', () => {
    mockTurnDocumentTasks.mockReturnValue(
      new Map([[key, [{ ...task, status: 'failed' }]]]),
    );
    openConversation([question], undefined, {
      canvasInfo: { canvas_category: AgentCategory.BuiltinAgent },
    });

    expect(screen.getByTestId('retry-in-turn')).toBeDisabled();
  });

  // A document that came out well has nothing to try again: the question is
  // continued from under itself.
  it('leaves the question to be continued under itself where its document came out well', () => {
    mockTurnDocumentTasks.mockReturnValue(
      new Map([[key, [{ ...task, status: 'ready' }]]]),
    );
    openConversation([question]);

    expect(screen.getByText('Document doc-1')).toBeInTheDocument();
    expect(screen.queryByTestId('retry-in-turn')).not.toBeInTheDocument();
    expect(resume()).toBeInTheDocument();
  });

  // The turn of a question that is not the last one is over for the page.
  it('tells the card nothing of a turn that is not the last question', () => {
    const earlier = { id: 'question-earlier', role: 'user', content: '更早的一问' };
    const itsTask = {
      ...task,
      id: 'doc-9',
      message_id: 'question-earlier',
      status: 'failed',
    };
    mockTurnDocumentTasks.mockReturnValue(
      new Map([['question-earlier', [itsTask]]]),
    );
    openConversation([
      earlier,
      { id: 'answer-earlier', role: 'assistant', content: '已回答。' },
      question,
    ]);

    expect(screen.getByText('Document doc-9')).toBeInTheDocument();
    expect(screen.queryByTestId('retry-in-turn')).not.toBeInTheDocument();
    expect(resume()).toBeInTheDocument();
  });

  it('tells the card nothing of the turn in a conversation the user cannot ask in', () => {
    mockTurnDocumentTasks.mockReturnValue(
      new Map([[key, [{ ...task, status: 'failed' }]]]),
    );
    openConversation([question], undefined, {
      source: AgentSessionSource.ChatChannel,
    });

    expect(screen.getByText('Document doc-1')).toBeInTheDocument();
    expect(screen.queryByTestId('retry-in-turn')).not.toBeInTheDocument();
    expect(resume()).not.toBeInTheDocument();
  });

  // A conversation reached from another site, or one a chat channel holds,
  // is not the user's own to ask in.
  it.each([AgentSessionSource.EmbedWeb, AgentSessionSource.ChatChannel])(
    'offers nothing in a conversation from %s',
    (source) => {
      openConversation([question], undefined, { source });

      expect(resume()).not.toBeInTheDocument();
    },
  );

  // A question whose id is of a kind the server takes no turn by would be
  // asked anew under it, and its document made a second time.
  it.each(['q1', 'has spaces in it'])(
    'offers nothing for a question whose id "%s" is no key',
    (id) => {
      openConversation([{ ...question, id }]);

      expect(resume()).not.toBeInTheDocument();
    },
  );

  it('offers nothing while the home assistant has no model to answer with', () => {
    openConversation([question], undefined, {
      canvasInfo: { canvas_category: AgentCategory.BuiltinAgent },
    });

    expect(resume()).not.toBeInTheDocument();
  });
});
