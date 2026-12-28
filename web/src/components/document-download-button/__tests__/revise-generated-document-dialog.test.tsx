import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { ReviseGeneratedDocumentDialog } from '../revise-generated-document-dialog';
import {
  answer,
  readyDocument,
  refused,
  revised,
} from '../test-support/documents';

jest.mock(
  'react-i18next',
  () => require('../test-support/translate').zhTranslation,
);

jest.mock('@/services/generated-document-service', () => ({
  listGeneratedDocuments: jest.fn(),
  fetchGeneratedDocument: jest.fn(),
  reviseGeneratedDocument: jest.fn(),
  regenerateGeneratedDocument: jest.fn(),
  saveGeneratedDocument: jest.fn(),
  downloadGeneratedDocument: jest.fn(),
}));

jest.mock('@/components/ui/message', () => ({
  __esModule: true,
  default: { error: jest.fn(), success: jest.fn() },
}));

const service = jest.requireMock('@/services/generated-document-service');

const input = () => screen.getByTestId('revise-generated-document-input');
const submit = () => screen.getByRole('button', { name: '提交' });

function renderDialog() {
  const onOpenChange = jest.fn();
  const onRevised = jest.fn();
  const client = new QueryClient({
    defaultOptions: { mutations: { retry: false } },
  });
  render(
    <QueryClientProvider client={client}>
      <ReviseGeneratedDocumentDialog
        document={readyDocument}
        open
        onOpenChange={onOpenChange}
        onRevised={onRevised}
      />
    </QueryClientProvider>,
  );
  return { onOpenChange, onRevised };
}

beforeAll(() => {
  global.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
  Element.prototype.scrollIntoView = () => {};
});

beforeEach(() => {
  jest.clearAllMocks();
  service.reviseGeneratedDocument.mockResolvedValue(answer(revised));
});

describe('ReviseGeneratedDocumentDialog', () => {
  it('names the document it is about', () => {
    renderDialog();

    expect(
      screen.getByTestId('revise-generated-document-dialog'),
    ).toHaveTextContent('修改文档');
    expect(
      screen.getByTestId('revise-generated-document-dialog'),
    ).toHaveTextContent('季度总结.pptx');
  });

  it('sends nothing while nothing is said', () => {
    renderDialog();

    expect(submit()).toBeDisabled();

    fireEvent.change(input(), { target: { value: '   ' } });

    expect(submit()).toBeDisabled();
  });

  it('sends what was said against the document, and hands on the new version', async () => {
    const { onOpenChange, onRevised } = renderDialog();

    fireEvent.change(input(), { target: { value: '  第 2 页再详细一些 ' } });
    fireEvent.click(submit());

    await waitFor(() =>
      expect(service.reviseGeneratedDocument).toHaveBeenCalledWith('doc-1', {
        feedback: '第 2 页再详细一些',
        request_key: expect.any(String),
      }),
    );
    await waitFor(() => expect(onOpenChange).toHaveBeenCalledWith(false));
    expect(onRevised).toHaveBeenCalledWith(revised);
  });

  it('keeps the dialog open and says what the server refused', async () => {
    service.reviseGeneratedDocument.mockRejectedValue(
      refused(409, 'this generated document is not finished'),
    );
    const { onOpenChange, onRevised } = renderDialog();

    fireEvent.change(input(), { target: { value: '再短一些' } });
    fireEvent.click(submit());

    expect(await screen.findByRole('alert')).toHaveTextContent(
      '文档还在生成中，请稍候。',
    );
    expect(input()).toHaveValue('再短一些');
    expect(onOpenChange).not.toHaveBeenCalled();
    expect(onRevised).not.toHaveBeenCalled();
  });

  it('quotes what the model gateway refused', async () => {
    service.reviseGeneratedDocument.mockRejectedValue(
      refused(403, 'the model gateway is unavailable'),
    );
    renderDialog();

    fireEvent.change(input(), { target: { value: '再短一些' } });
    fireEvent.click(submit());

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'the model gateway is unavailable',
    );
  });
});
