import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { TooltipProvider } from '@/components/ui/tooltip';
import { ChatSessionSource } from '@/constants/chat';
import { useCallback, useEffect } from 'react';
import { useFormContext } from 'react-hook-form';
import { MultipleChatBox } from './next-multiple-chat-box';

const mockUpdateChat = jest.fn();
const mockHandlePressEnter = jest.fn();
const mockFindLlmByUuid = jest.fn();
let mockModelFormValues: Record<string, unknown> = {};
// What the deep-thinking hook answers, and the state the toggle sends with a
// message; undefined when the input has no toggle to send it from.
let mockDeepThinking = {
  showDeepThinking: true,
  thinkingSupport: 'supported',
  defaultDeepThinking: false,
};
let mockToggleState: boolean | undefined = undefined;

function MockLargeModelFormFieldWithoutFilter() {
  const form = useFormContext();

  useEffect(() => {
    Object.entries(mockModelFormValues).forEach(([name, value]) => {
      form.setValue(name, value);
    });
  }, [form]);

  return null;
}

type MockNextMessageInputProps = {
  disabled: boolean;
  sendDisabled: boolean;
  showDeepThinking?: boolean;
  defaultDeepThinking?: boolean;
  thinkingSupport?: string;
  onPressEnter(params: {
    enableInternet: boolean;
    enableThinking: boolean;
    deepThinking?: boolean;
  }): void;
};

function MockNextMessageInput({
  onPressEnter,
  disabled,
  sendDisabled,
  showDeepThinking,
  defaultDeepThinking,
  thinkingSupport,
}: MockNextMessageInputProps) {
  const handleClick = useCallback(() => {
    onPressEnter({
      enableInternet: false,
      enableThinking: false,
      ...(mockToggleState === undefined
        ? {}
        : { deepThinking: mockToggleState }),
    });
  }, [onPressEnter]);

  return (
    <button
      data-testid="mock-send-message"
      data-show-deep-thinking={String(showDeepThinking)}
      data-default-deep-thinking={String(defaultDeepThinking)}
      data-thinking-support={thinkingSupport}
      disabled={disabled || sendDisabled}
      onClick={handleClick}
    />
  );
}

jest.mock('@/components/large-model-form-field', () => ({
  LargeModelFormFieldWithoutFilter: () =>
    MockLargeModelFormFieldWithoutFilter(),
}));
jest.mock('@/components/message-input/next', () => ({
  NextMessageInput: (props: MockNextMessageInputProps) =>
    MockNextMessageInput(props),
}));
jest.mock('@/components/message-item', () => () => null);
jest.mock('@/components/virtual-message-list', () => ({
  VirtualMessageList: () => null,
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
jest.mock('@/hooks/logic-hooks', () => ({
  useHandleMessageInputChange: () => ({
    handleInputChange: jest.fn(),
    value: 'Question',
    setValue: jest.fn(),
  }),
}));
jest.mock('@/hooks/use-chat-request', () => ({
  useFetchChat: () => ({
    data: {
      icon: '',
      llm_id: 'previous-model',
      llm_setting: {
        frequency_penalty: 0.8,
        max_tokens: 8192,
      },
      tenant_id: 'tenant-1',
    },
  }),
  useGetChatSearchParams: () => ({ conversationId: 'conversation-1' }),
  useUpdateChat: () => ({ updateChat: mockUpdateChat }),
}));
jest.mock('@/hooks/use-llm-request', () => ({
  ModelResourceAccessUserIdContext: jest
    .requireActual('react')
    .createContext(undefined),
  ModelResourceTenantIdContext: jest
    .requireActual('react')
    .createContext(undefined),
  useFindLlmByUuid: () => mockFindLlmByUuid,
}));
jest.mock('@/hooks/use-user-setting-request', () => ({
  useFetchUserInfo: () => ({ data: { nickname: '', avatar: '' } }),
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
jest.mock('../../hooks/use-send-single-message', () => ({
  useSendSingleMessage: () => ({
    derivedMessages: [],
    handlePressEnter: mockHandlePressEnter,
    sendLoading: false,
  }),
}));
jest.mock('../../hooks/use-upload-file', () => ({
  useUploadFile: () => ({
    handleUploadFile: jest.fn(),
    isUploading: false,
    files: [],
    clearFiles: jest.fn(),
    removeFile: jest.fn(),
  }),
}));
jest.mock('../../hooks/use-message-references', () => ({
  useMessageReferences: () => new Map(),
}));
jest.mock('../../utils', () => ({ EmptyReference: {} }));
jest.mock('../use-show-internet', () => ({
  useShowInternet: () => false,
}));
jest.mock('../../hooks/use-chat-deep-thinking', () => ({
  useChatDeepThinking: () => mockDeepThinking,
}));
jest.mock('react-router', () => ({
  useParams: () => ({ id: 'dialog-1' }),
}));

function renderMultipleChatBox(source = ChatSessionSource.Normal) {
  return render(
    <TooltipProvider>
      <MultipleChatBox
        controller={new AbortController()}
        chatBoxIds={['card-1']}
        removeChatBox={jest.fn()}
        addChatBox={jest.fn()}
        stopOutputMessage={jest.fn()}
        conversation={{ source } as never}
      />
    </TooltipProvider>,
  );
}

describe('MultipleChatBox model settings', () => {
  beforeEach(() => {
    mockUpdateChat.mockReset();
    mockHandlePressEnter.mockReset();
    mockFindLlmByUuid.mockReset();
    mockFindLlmByUuid.mockReturnValue({ model_type: 'chat' });
    mockDeepThinking = {
      showDeepThinking: true,
      thinkingSupport: 'supported',
      defaultDeepThinking: false,
    };
    mockToggleState = undefined;
    mockModelFormValues = {
      llm_id: 'model-1',
      parameter: 'Custom',
      temperature: 0.2,
      top_p: 0.75,
      presence_penalty: 0.5,
      frequency_penalty: 0.5,
      max_tokens: 4096,
      temperatureEnabled: true,
      topPEnabled: true,
      presencePenaltyEnabled: true,
      frequencyPenaltyEnabled: false,
      maxTokensEnabled: false,
      thinking: 'default',
    };
  });

  it('replaces the saved settings without disabled parameters or UI flags', async () => {
    renderMultipleChatBox();

    const applyButton = screen.getByTestId('chat-detail-multimodel-card-apply');
    await waitFor(() => expect(applyButton).toBeEnabled());
    fireEvent.click(applyButton);

    expect(mockUpdateChat).toHaveBeenCalledWith({
      chatId: 'dialog-1',
      params: {
        llm_id: 'model-1',
        tenant_llm_id: 'model-1',
        llm_setting: {
          temperature: 0.2,
          top_p: 0.75,
          presence_penalty: 0.5,
          thinking: 'default',
          model_type: 'chat',
        },
      },
    });
  });

  it('keeps an enabled preset frequency penalty but omits disabled max tokens', async () => {
    mockModelFormValues.parameter = 'Precise';
    mockModelFormValues.frequencyPenaltyEnabled = true;
    renderMultipleChatBox();

    const applyButton = screen.getByTestId('chat-detail-multimodel-card-apply');
    await waitFor(() => expect(applyButton).toBeEnabled());
    fireEvent.click(applyButton);

    const request = mockUpdateChat.mock.calls[0][0];
    expect(request.params.llm_setting).toMatchObject({
      frequency_penalty: 0.5,
    });
    expect(request.params.llm_setting).not.toHaveProperty('max_tokens');
    expect(request.params.llm_setting).not.toHaveProperty(
      'frequencyPenaltyEnabled',
    );
    expect(request.params.llm_setting).not.toHaveProperty('maxTokensEnabled');
    expect(request.params.llm_setting).not.toHaveProperty('parameter');
  });

  it.each([ChatSessionSource.ChatChannel, ChatSessionSource.EmbedWeb])(
    'disables the message input for %s conversations',
    (source) => {
      renderMultipleChatBox(source);

      expect(screen.getByTestId('mock-send-message')).toBeDisabled();
    },
  );

  it('omits disabled parameters and UI flags from multi-model messages', () => {
    renderMultipleChatBox();

    fireEvent.click(screen.getByTestId('mock-send-message'));

    expect(mockHandlePressEnter).toHaveBeenCalledWith({
      enableInternet: false,
      enableThinking: false,
      llm_id: 'model-1',
      temperature: 0.2,
      top_p: 0.75,
      presence_penalty: 0.5,
      thinking: 'default',
      storeHistoryMessages: false,
      omitSessionId: true,
    });
  });

  it('gives the input the deep-thinking toggle with the default the chat answers with', () => {
    mockDeepThinking = {
      showDeepThinking: true,
      thinkingSupport: 'supported',
      defaultDeepThinking: true,
    };
    renderMultipleChatBox();

    const input = screen.getByTestId('mock-send-message');
    expect(input).toHaveAttribute('data-show-deep-thinking', 'true');
    expect(input).toHaveAttribute('data-default-deep-thinking', 'true');
    expect(input).toHaveAttribute('data-thinking-support', 'supported');
  });

  it('leaves the toggle out where the hook says the model cannot think', () => {
    mockDeepThinking = {
      showDeepThinking: false,
      thinkingSupport: 'unsupported',
      defaultDeepThinking: false,
    };
    renderMultipleChatBox();

    expect(screen.getByTestId('mock-send-message')).toHaveAttribute(
      'data-show-deep-thinking',
      'false',
    );
  });

  it("sends the toggle's deep thinking along to every card", () => {
    mockToggleState = true;
    renderMultipleChatBox();

    fireEvent.click(screen.getByTestId('mock-send-message'));

    expect(mockHandlePressEnter).toHaveBeenCalledWith(
      expect.objectContaining({ deepThinking: true, llm_id: 'model-1' }),
    );
    expect(mockHandlePressEnter).toHaveBeenCalledTimes(1);
  });

  it('sends no deep thinking while the input has no toggle', () => {
    renderMultipleChatBox();

    fireEvent.click(screen.getByTestId('mock-send-message'));

    expect(mockHandlePressEnter).toHaveBeenCalledWith(
      expect.not.objectContaining({ deepThinking: expect.anything() }),
    );
  });
});
