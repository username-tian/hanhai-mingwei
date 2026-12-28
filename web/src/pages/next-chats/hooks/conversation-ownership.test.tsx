import { act, renderHook } from '@testing-library/react';
import { useCreateConversationBeforeSendMessage } from './use-chat-url';
import { useUploadFile } from './use-upload-file';

let mockRoute = { conversationId: 'a', isNew: '' };
const mockNavigate = jest.fn();
const mockCreate = jest.fn();
const mockUpload = jest.fn();
const mockCancel = jest.fn();

jest.mock('react-router', () => ({
  useParams: () => ({ id: 'chat' }),
  useSearchParams: () => [new URLSearchParams(), mockNavigate],
}));

jest.mock('@/hooks/use-chat-request', () => ({
  useGetChatSearchParams: () => mockRoute,
  useCreateSession: () => ({ createSession: mockCreate }),
  useUploadAndParseFile: () => ({
    uploadAndParseFile: mockUpload,
    loading: false,
    cancel: mockCancel,
  }),
}));

const file = new File(['test'], 'example.txt');
const uploaded = { code: 0, data: { id: 'file-a' } };
const created = { code: 0, data: { id: 'created', messages: [] } };

function delayed(mock: jest.Mock, result: unknown) {
  let finish!: () => void;
  mock.mockReturnValueOnce(
    new Promise((resolve) => {
      finish = () => resolve(result);
    }),
  );
  return finish;
}

function select(view: { rerender: () => void }, conversationId: string) {
  mockRoute = { conversationId, isNew: '' };
  view.rerender();
}

describe('ordinary chat conversation ownership', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    mockRoute = { conversationId: 'a', isNew: '' };
    mockUpload.mockResolvedValue(uploaded);
    mockCreate.mockResolvedValue(created);
  });

  it('ignores creation if the user selected an existing chat meanwhile', async () => {
    mockRoute.isNew = 'true';
    const finish = delayed(mockCreate, created);
    const view = renderHook(useCreateConversationBeforeSendMessage);
    const pending =
      view.result.current.createConversationBeforeSendMessage('first');
    select(view, 'existing');
    finish();
    expect(await pending).toBeUndefined();
    expect(mockNavigate).not.toHaveBeenCalled();
  });

  it('does not move to a late upload destination or upload into it', async () => {
    mockRoute.isNew = 'true';
    const finish = delayed(mockCreate, created);
    const view = renderHook(useUploadFile);
    const pending = view.result.current.handleUploadFile([file], {} as never);
    select(view, 'existing');
    await act(async () => {
      finish();
      await pending;
    });
    expect(mockNavigate).not.toHaveBeenCalled();
    expect(mockUpload).not.toHaveBeenCalled();
  });

  it('does not send completed attachments in a different conversation', async () => {
    const view = renderHook(useUploadFile);
    await act(async () => {
      await view.result.current.handleUploadFile([file], {} as never);
    });
    expect(view.result.current.files).toEqual([uploaded.data]);
    select(view, 'b');
    expect(view.result.current.files).toEqual([]);
  });

  it('drops a late result and stops the remaining batch after a switch', async () => {
    const finish = delayed(mockUpload, uploaded);
    const view = renderHook(useUploadFile);
    const pending = view.result.current.handleUploadFile(
      [file, new File(['second'], 'other.txt')],
      {} as never,
    );
    select(view, 'b');
    await act(async () => {
      finish();
      await pending;
    });
    expect(view.result.current.files).toEqual([]);
    expect(mockUpload).toHaveBeenCalledTimes(1);
  });

  it('keeps the first attachment through temporary ID replacement', async () => {
    mockRoute.isNew = 'true';
    const finish = delayed(mockUpload, uploaded);
    const view = renderHook(useUploadFile);
    const pending = view.result.current.handleUploadFile([file], {} as never);
    await act(async () => {
      await Promise.resolve();
    });
    expect(mockNavigate).toHaveBeenCalledTimes(1);
    select(view, 'created');
    await act(async () => {
      finish();
      await pending;
    });
    expect(mockUpload).toHaveBeenCalledWith(
      expect.objectContaining({ conversationId: 'created' }),
    );
    expect(view.result.current.files).toEqual([uploaded.data]);
  });
});
