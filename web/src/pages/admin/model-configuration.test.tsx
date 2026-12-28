import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react';

import { TooltipProvider } from '@/components/ui/tooltip';
import {
  getAdminModelScope,
  teamModelApi,
  selectTeamChatModel,
  listAdminCustomModels,
  saveAdminCustomModel,
} from '@/services/admin-service';

import AdminModelConfiguration from './model-configuration';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));
jest.mock('@/services/admin-service', () => ({
  getAdminModelScope: jest.fn(),
  teamModelApi: { scope: jest.fn(), list: jest.fn(), save: jest.fn() },
  selectTeamChatModel: jest.fn(),
  listAdminCustomModels: jest.fn(),
  saveAdminCustomModel: jest.fn(),
}));

type CustomModel = {
  id: string;
  model_name: string;
  base_url: string;
  has_api_key: boolean;
  editable: boolean;
};

const prefix = 'admin.modelConfiguration.';
const mockScope = jest.mocked(getAdminModelScope);
const mockList = jest.mocked(listAdminCustomModels);
const mockSave = jest.mocked(saveAdminCustomModel);

const modelA: CustomModel = {
  id: 'model-a',
  model_name: 'glm-4.5',
  base_url: 'https://old.example.test/v1',
  has_api_key: true,
  editable: true,
};
const managed: CustomModel = {
  id: 'model-managed',
  model_name: 'managed-model',
  base_url: 'https://managed.example.test',
  has_api_key: false,
  editable: false,
};

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

function renderConfiguration(team = false) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  render(
    <QueryClientProvider client={client}>
      <TooltipProvider>
        <AdminModelConfiguration team={team} />
      </TooltipProvider>
    </QueryClientProvider>,
  );
  return client;
}

const dialog = () => screen.getByRole('dialog');
const dialogButton = (name: string) =>
  within(dialog()).getByRole('button', { name });
const dialogField = (name: string) =>
  within(dialog()).getByLabelText(prefix + name);

async function openAdd() {
  fireEvent.click(
    await screen.findByRole('button', { name: prefix + 'addButton' }),
  );
  return dialog();
}

async function openEdit(model: CustomModel = modelA) {
  fireEvent.click(
    await screen.findByRole('button', {
      name: `${prefix}edit ${model.model_name}`,
    }),
  );
  return dialog();
}

function fill(draft: Record<string, string>) {
  for (const [field, value] of Object.entries(draft)) {
    fireEvent.change(dialogField(field), { target: { value } });
  }
}

function expectDraft(draft: Record<string, string>) {
  for (const [field, value] of Object.entries(draft)) {
    expect(dialogField(field)).toHaveValue(value);
  }
}

beforeEach(() => {
  jest.resetAllMocks();
  mockScope.mockResolvedValue({ id: 'workspace-a', name: 'Finance' });
  mockList.mockResolvedValue([modelA, managed]);
  mockSave.mockResolvedValue(modelA);
});

it('lists models with masked key state and no configuration fields on the page', async () => {
  renderConfiguration();
  expect(await screen.findByText('glm-4.5')).toBeInTheDocument();
  expect(screen.getByText(modelA.base_url)).toBeInTheDocument();
  expect(screen.getByText(prefix + 'keyStored')).toBeInTheDocument();
  expect(screen.getAllByRole('button', { name: prefix + 'addButton' })).toHaveLength(
    1,
  );
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  expect(screen.queryByRole('link')).not.toBeInTheDocument();
  expect(screen.queryByRole('combobox')).not.toBeInTheDocument();
  expect(mockSave).not.toHaveBeenCalled();
});

it('offers Edit only for editable models', async () => {
  renderConfiguration();
  expect(
    await screen.findByRole('button', { name: `${prefix}edit glm-4.5` }),
  ).toBeInTheDocument();
  expect(
    screen.queryByRole('button', { name: `${prefix}edit managed-model` }),
  ).not.toBeInTheDocument();
  expect(screen.getByText(prefix + 'notEditable')).toBeInTheDocument();
  expect(screen.getByText(prefix + 'keyMissing')).toBeInTheDocument();
});

it('shows loading, then an empty state', async () => {
  const pending = deferred<CustomModel[]>();
  mockList.mockReturnValue(pending.promise);
  renderConfiguration();
  expect(await screen.findByRole('status')).toHaveTextContent(prefix + 'loading');
  pending.resolve([]);
  expect(await screen.findByText(prefix + 'empty')).toBeInTheDocument();
});

it('shows a load error for the list without a dialog', async () => {
  mockList.mockRejectedValue(new Error('upstream detail'));
  renderConfiguration();
  expect(await screen.findByRole('alert')).toHaveTextContent(prefix + 'loadError');
  expect(screen.queryByText('upstream detail')).not.toBeInTheDocument();
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
});

it('does not request the list if scope is forbidden', async () => {
  mockScope.mockRejectedValue(
    Object.assign(new Error('forbidden'), { kind: 'forbidden' }),
  );
  renderConfiguration();
  expect(await screen.findByRole('alert')).toHaveTextContent(prefix + 'scopeError');
  expect(mockList).not.toHaveBeenCalled();
  expect(screen.queryByRole('button', { name: prefix + 'addButton' })).not.toBeInTheDocument();
});

it('shows a load error, not a permission error, when the scope request fails', async () => {
  mockScope.mockRejectedValue(new Error('network unavailable'));
  renderConfiguration();
  expect(await screen.findByRole('alert')).toHaveTextContent(prefix + 'loadError');
  expect(mockList).not.toHaveBeenCalled();
});

it('requires the API key when adding and saves exactly three fields', async () => {
  mockList.mockResolvedValueOnce([modelA]).mockResolvedValue([
    modelA,
    { ...modelA, id: 'model-b', model_name: 'glm-4.6', base_url: 'https://new.example.test' },
  ]);
  renderConfiguration();
  await screen.findByText('glm-4.5');
  await openAdd();
  const draft = {
    serviceAddress: 'https://new.example.test',
    modelName: 'glm-4.6',
  };
  fill(draft);
  fireEvent.submit(dialog());
  expect(dialogField('apiKey')).toHaveAttribute('aria-invalid', 'true');
  expect(screen.getByText(prefix + 'apiKeyRequired')).toBeInTheDocument();
  expect(mockSave).not.toHaveBeenCalled();
  expect(dialogButton(prefix + 'save')).toBeDisabled();

  fireEvent.change(dialogField('apiKey'), { target: { value: 'test-only-key' } });
  expect(dialogField('apiKey')).toHaveAttribute('type', 'password');
  expect(screen.queryByText('test-only-key')).not.toBeInTheDocument();
  fireEvent.click(dialogButton(prefix + 'save'));

  await waitFor(() =>
    expect(mockSave).toHaveBeenCalledWith('workspace-a', null, {
      base_url: 'https://new.example.test',
      api_key: 'test-only-key',
      model_name: 'glm-4.6',
    }),
  );
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
  expect(await screen.findByText('glm-4.6')).toBeInTheDocument();
  expect(screen.getByText(prefix + 'saved')).toBeInTheDocument();
  expect(screen.queryByText('test-only-key')).not.toBeInTheDocument();
});

it('rejects an invalid service address and an empty model name without saving', async () => {
  renderConfiguration();
  await screen.findByText('glm-4.5');
  await openAdd();
  fill({
    serviceAddress: 'not a url',
    apiKey: 'test-only-key',
    modelName: '   ',
  });
  const save = dialogButton(prefix + 'save');
  expect(save).toBeDisabled();
  fireEvent.submit(dialog());
  expect(screen.getByText(prefix + 'serviceAddressInvalid')).toBeInTheDocument();
  expect(screen.getByText(prefix + 'modelNameRequired')).toBeInTheDocument();
  expect(mockSave).not.toHaveBeenCalled();
  fill({ serviceAddress: 'https://new.example.test', modelName: 'glm-4.6' });
  expect(screen.queryByText(prefix + 'serviceAddressInvalid')).not.toBeInTheDocument();
  expect(dialogField('apiKey')).toHaveValue('');
  expect(save).toBeDisabled();
  fill({ apiKey: 'test-new-address' });
  expect(save).toBeEnabled();
});

it('keeps the stored key when the address is unchanged and the field is left blank', async () => {
  renderConfiguration();
  await screen.findByText('glm-4.5');
  await openEdit();
  expect(dialogField('serviceAddress')).toHaveValue(modelA.base_url);
  expect(dialogField('apiKey')).toHaveValue('');
  expect(dialogButton(prefix + 'save')).toBeEnabled();
  fill({ modelName: 'glm-4.6', serviceAddress: `  ${modelA.base_url}  ` });
  fireEvent.click(dialogButton(prefix + 'save'));
  await waitFor(() =>
    expect(mockSave).toHaveBeenCalledWith('workspace-a', 'model-a', {
      base_url: modelA.base_url,
      model_name: 'glm-4.6',
    }),
  );
  expect(mockSave.mock.calls[0][2]).not.toHaveProperty('api_key');
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
});

it.each(['https://other.example.test/v1', ''])(
  'clears a typed key and blocks saving when the address changes to %s',
  async (address) => {
    renderConfiguration();
    await screen.findByText('glm-4.5');
    await openEdit();
    fill({ apiKey: 'test-only-replacement' });
    const save = dialogButton(prefix + 'save');
    fireEvent.change(dialogField('serviceAddress'), { target: { value: address } });
    expect(dialogField('apiKey')).toHaveValue('');
    expect(screen.getByText(prefix + 'endpointChangedKey')).toBeInTheDocument();
    expect(save).toBeDisabled();
    fireEvent.submit(dialog());
    expect(mockSave).not.toHaveBeenCalled();

    fill({ apiKey: 'test-only-replacement' });
    expect(screen.queryByText(prefix + 'endpointChangedKey')).not.toBeInTheDocument();
    if (!address) {
      expect(save).toBeDisabled();
      fireEvent.submit(dialog());
      expect(mockSave).not.toHaveBeenCalled();
      expect(screen.getByText(prefix + 'serviceAddressRequired')).toBeInTheDocument();
      return;
    }
    expect(save).toBeEnabled();
    fireEvent.click(save);
    await waitFor(() =>
      expect(mockSave).toHaveBeenCalledWith('workspace-a', 'model-a', {
        base_url: address,
        api_key: 'test-only-replacement',
        model_name: 'glm-4.5',
      }),
    );
  },
);

it('sends a newly typed key together with the unchanged address', async () => {
  renderConfiguration();
  await screen.findByText('glm-4.5');
  await openEdit();
  fill({ apiKey: 'test-only-rotated' });
  fireEvent.click(dialogButton(prefix + 'save'));
  await waitFor(() =>
    expect(mockSave).toHaveBeenCalledWith('workspace-a', 'model-a', {
      base_url: modelA.base_url,
      api_key: 'test-only-rotated',
      model_name: 'glm-4.5',
    }),
  );
});

it('discards the draft when the dialog is cancelled or closed', async () => {
  renderConfiguration();
  await screen.findByText('glm-4.5');
  await openAdd();
  fill({
    serviceAddress: 'https://new.example.test',
    apiKey: 'test-only-key',
    modelName: 'glm-4.6',
  });
  fireEvent.click(dialogButton(prefix + 'cancel'));
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  expect(screen.queryByRole('textbox', { name: prefix + 'modelName' })).not.toBeInTheDocument();

  await openAdd();
  expect(dialogField('serviceAddress')).toHaveValue('');
  expect(dialogField('apiKey')).toHaveValue('');
  expect(dialogField('modelName')).toHaveValue('');

  fill({ apiKey: 'test-only-key' });
  fireEvent.keyDown(window, { key: 'Escape' });
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument();

  await openEdit();
  fill({ apiKey: 'test-only-key' });
  fireEvent.click(dialogButton(prefix + 'close'));
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument();

  await openEdit();
  expect(dialogField('apiKey')).toHaveValue('');
  expect(dialogField('modelName')).toHaveValue('glm-4.5');
  expect(mockSave).not.toHaveBeenCalled();
});

it('retains the draft on failure, maps the error and allows a retry', async () => {
  mockSave
    .mockRejectedValueOnce(
      Object.assign(new Error('secret upstream detail'), { result: 'unrecognised' }),
    )
    .mockResolvedValueOnce(modelA);
  renderConfiguration();
  await screen.findByText('glm-4.5');
  await openAdd();
  const draft = {
    serviceAddress: 'https://new.example.test',
    apiKey: 'test-only-key',
    modelName: 'glm-4.6',
  };
  fill(draft);
  fireEvent.click(dialogButton(prefix + 'save'));

  expect(await within(dialog()).findByRole('alert')).toHaveTextContent(
    prefix + 'saveError',
  );
  expect(screen.queryByText('secret upstream detail')).not.toBeInTheDocument();
  expect(screen.queryByText('unrecognised')).not.toBeInTheDocument();
  expect(screen.queryByText(prefix + 'saved')).not.toBeInTheDocument();
  expectDraft(draft);

  fireEvent.click(dialogButton(prefix + 'save'));
  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument(),
  );
  expect(mockSave).toHaveBeenCalledTimes(2);
  expect(screen.getByText(prefix + 'saved')).toBeInTheDocument();
});

it.each([
  ['kind', 'forbidden', 'scopeError'],
  ['kind', 'stale-workspace', 'workspaceChanged'],
  ['kind', 'network', 'saveNetworkError'],
  ['result', 'invalid', 'saveInvalid'],
  ['result', 'conflict', 'saveConflict'],
  ['result', 'unreachable', 'saveUnreachable'],
] as const)('maps %s %s to %s without rendering the raw message', async (prop, code, message) => {
  mockSave.mockRejectedValue(
    Object.assign(new Error('secret upstream detail'), { [prop]: code }),
  );
  renderConfiguration();
  await screen.findByText('glm-4.5');
  await openAdd();
  fill({
    serviceAddress: 'https://new.example.test',
    apiKey: 'test-only-key',
    modelName: 'glm-4.6',
  });
  fireEvent.click(dialogButton(prefix + 'save'));
  expect(await within(dialog()).findByRole('alert')).toHaveTextContent(
    prefix + message,
  );
  expect(screen.queryByText('secret upstream detail')).not.toBeInTheDocument();
});

it('locks duplicate submission and ignores close while saving', async () => {
  const pending = deferred<CustomModel>();
  mockSave.mockReturnValue(pending.promise);
  renderConfiguration();
  await screen.findByText('glm-4.5');
  await openAdd();
  fill({
    serviceAddress: 'https://new.example.test',
    apiKey: 'test-only-key',
    modelName: 'glm-4.6',
  });
  const save = dialogButton(prefix + 'save');
  fireEvent.click(save);
  fireEvent.click(save);
  fireEvent.submit(dialog());
  await waitFor(() => expect(mockSave).toHaveBeenCalledTimes(1));
  expect(dialogButton(prefix + 'loading')).toBeDisabled();
  expect(dialogButton(prefix + 'cancel')).toBeDisabled();
  expect(dialogField('apiKey')).toBeDisabled();
  fireEvent.keyDown(window, { key: 'Escape' });
  expect(dialog()).toBeInTheDocument();
  expect(screen.queryByText(prefix + 'saved')).not.toBeInTheDocument();

  await act(async () => {
    pending.resolve(modelA);
  });
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
  expect(screen.getByText(prefix + 'saved')).toBeInTheDocument();
});

it('does not carry an open draft into another workspace', async () => {
  const client = renderConfiguration();
  await screen.findByText('glm-4.5');
  await openEdit();
  fill({ apiKey: 'test-only-key', modelName: 'renamed' });
  mockScope.mockResolvedValue({ id: 'workspace-b', name: 'Engineering' });
  mockList.mockResolvedValue([
    { ...modelA, id: 'model-b', model_name: 'glm-4.6' },
  ]);
  await act(async () => {
    await client.invalidateQueries({
      queryKey: ['admin', 'model-configuration', 'scope'],
    });
  });
  expect(await screen.findByText('Engineering')).toBeInTheDocument();
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  await openEdit({ ...modelA, model_name: 'glm-4.6' });
  expect(dialogField('apiKey')).toHaveValue('');
  expect(dialogField('modelName')).toHaveValue('glm-4.6');
  expect(mockSave).not.toHaveBeenCalled();
});

it('uses the active team endpoint and only offers verified models as defaults', async () => {
  jest.mocked(teamModelApi.scope).mockResolvedValue({ id: 'team-b', name: 'Team B' });
  jest.mocked(teamModelApi.list).mockResolvedValue([
    { ...modelA, verified: true },
    { ...managed, verified: false, editable: true },
  ]);
  jest.mocked(selectTeamChatModel).mockResolvedValue(true);
  renderConfiguration(true);
  const change = await screen.findByRole('button', { name: prefix + 'makeDefault' });
  fireEvent.click(change);
  await waitFor(() => expect(selectTeamChatModel).toHaveBeenCalledWith('team-b', modelA.id, true));
  expect(mockScope).not.toHaveBeenCalled();
  expect(mockList).not.toHaveBeenCalled();
});

it('identifies the active default and does not offer to set it twice', async () => {
  mockList.mockResolvedValue([{ ...modelA, verified: true, is_default: true }]);
  renderConfiguration();
  expect(await screen.findByText(prefix + 'teamDefault')).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: prefix + 'makeDefault' })).toBeNull();
});

it('names the kind of each saved model, so the default it may become is clear', async () => {
  mockList.mockResolvedValue([
    { ...modelA, model_type: 'chat', verified: true },
    { ...managed, model_name: 'local-embedding', model_type: 'embedding' },
  ]);
  renderConfiguration();
  expect(await screen.findByText('local-embedding')).toBeInTheDocument();
  expect(
    screen.getByText(prefix + 'kindChat · ' + prefix + 'keyStored'),
  ).toBeInTheDocument();
  expect(
    screen.getByText(prefix + 'kindEmbedding · ' + prefix + 'keyMissing'),
  ).toBeInTheDocument();
});

it('says nothing of the kind when the answer carries none', async () => {
  renderConfiguration();
  expect(await screen.findByText('glm-4.5')).toBeInTheDocument();
  expect(screen.getByText(prefix + 'keyStored')).toBeInTheDocument();
  expect(screen.queryByText(/kindChat|kindEmbedding/)).toBeNull();
});

describe('model settings during correction and refresh', () => {
  it('does not let an obsolete list overwrite an edit after a failed refresh', async () => {
    const changed = { ...modelA, model_name: 'glm5.3flash', verified: true };
    mockList
      .mockResolvedValueOnce([{ ...modelA, verified: true }])
      .mockRejectedValueOnce(new Error('unavailable'))
      .mockResolvedValue([changed]);
    mockSave.mockResolvedValueOnce(changed);
    const client = renderConfiguration();
    await openEdit();
    fill({ modelName: changed.model_name });
    fireEvent.click(dialogButton(prefix + 'save'));
    expect(await screen.findByText(prefix + 'loadError')).toBeInTheDocument();
    expect(
      screen.queryByRole('button', {
        name: prefix + 'edit ' + modelA.model_name,
      }),
    ).toBeNull();
    expect(
      screen.queryByRole('button', { name: prefix + 'makeDefault' }),
    ).toBeNull();
    await act(async () => {
      await client.invalidateQueries({
        queryKey: ['admin', 'model-configuration', 'workspace-a'],
      });
    });
    await openEdit(changed);
    expect(dialogField('modelName')).toHaveValue(changed.model_name);
    expect(mockSave).toHaveBeenCalledTimes(1);
  });

  it('does not reopen a stale edit while the updated list is loading', async () => {
    const list = deferred<CustomModel[]>();
    mockList.mockResolvedValueOnce([modelA]).mockReturnValueOnce(list.promise);
    renderConfiguration();
    await openEdit();
    fill({ modelName: 'glm5.3flash' });
    fireEvent.click(dialogButton(prefix + 'save'));
    await screen.findByText(prefix + 'saved');
    const oldButton = screen.queryByRole('button', {
      name: prefix + 'edit ' + modelA.model_name,
    });
    if (oldButton) fireEvent.click(oldButton);
    expect(screen.queryByRole('dialog')).toBeNull();
    await act(async () =>
      list.resolve([{ ...modelA, model_name: 'glm5.3flash' }]),
    );
    expect(await screen.findByText('glm5.3flash')).toBeInTheDocument();
  });

  it('clears a rejected key warning once a corrected key is entered', async () => {
    mockSave.mockRejectedValueOnce({ kind: 'invalid-key' });
    renderConfiguration();
    await openEdit();
    fill({ apiKey: 'first-test-value' });
    fireEvent.click(dialogButton(prefix + 'save'));
    await screen.findByText(prefix + 'invalidKey');
    fill({ apiKey: 'changed-test-value' });
    expect(screen.queryByText(prefix + 'invalidKey')).toBeNull();
    expect(dialogField('modelName')).toHaveValue(modelA.model_name);
    expect(dialogButton(prefix + 'save')).toBeEnabled();
  });

  it('does not show a failed default change beside a later successful edit', async () => {
    mockList.mockResolvedValue([{ ...modelA, verified: true }]);
    jest.mocked(selectTeamChatModel).mockRejectedValueOnce({ kind: 'load' });
    renderConfiguration();
    fireEvent.click(
      await screen.findByRole('button', { name: prefix + 'makeDefault' }),
    );
    await screen.findByText(prefix + 'defaultFailed');
    await openEdit();
    fireEvent.click(dialogButton(prefix + 'save'));
    await screen.findByText(prefix + 'saved');
    expect(screen.queryByText(prefix + 'defaultFailed')).toBeNull();
  });

  it('explains a missing key without submitting a disabled form', async () => {
    renderConfiguration();
    await openAdd();
    fill({
      serviceAddress: 'http://model.example.test/v1',
      modelName: 'glm5.3flash',
    });
    fireEvent.focus(dialogField('apiKey'));
    fireEvent.blur(dialogField('apiKey'));
    expect(dialogButton(prefix + 'save')).toBeDisabled();
    expect(dialogField('apiKey')).toHaveAttribute('aria-invalid', 'true');
    expect(screen.getByText(prefix + 'apiKeyRequired')).toBeInTheDocument();
    expect(mockSave).not.toHaveBeenCalled();
  });
});
