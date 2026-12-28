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

import { fireEvent, render, screen, waitFor } from '@testing-library/react';

import { TooltipProvider } from '@/components/ui/tooltip';

import { ModelGatewayDialog } from './model-gateway-dialog';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

// A translation names its namespace, so a test can tell keys apart.
jest.mock('@/hooks/common-hooks', () => ({
  useTranslate: (prefix: string) => ({
    t: (key: string, options?: Record<string, unknown>) =>
      options
        ? `${prefix}:${key}:${JSON.stringify(options)}`
        : `${prefix}:${key}`,
  }),
  useCommonTranslation: () => ({
    t: (key: string) => `common:${key}`,
  }),
}));

let mockTenantId: string | undefined = 'team-1';
let mockTenantUsers: { user_id: string; nickname: string; email: string }[] =
  [];

jest.mock('@/hooks/use-module-access', () => ({
  useModuleAccess: () => ({ tenantId: mockTenantId }),
}));

jest.mock('@/hooks/use-user-setting-request', () => ({
  useListTenantUser: () => ({ data: mockTenantUsers }),
}));

// jsdom does not provide ResizeObserver or scrollIntoView, which the
// selectors' option lists rely on.
beforeAll(() => {
  global.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
  Element.prototype.scrollIntoView = () => {};
});

const Capabilities = {
  context_length: 128000,
  vision: true,
  tools: false,
  local: false,
  thinking: { supported: true, dialect: 'qwen' },
};

// A saved model row, as the instance's model list returns it, or a model of
// the catalog that is not added yet.
type GatewayModel = {
  name: string;
  model_types: string[];
  max_tokens: number;
  features: string[] | null;
  extra?: Record<string, unknown>;
  thinking?: string;
  capabilities?: typeof Capabilities;
  thinking_default?: boolean;
  allow_users?: string[];
};

type GatewayChanges = {
  extra?: Record<string, unknown>;
  allowUsers?: string[];
};

const Model = (overrides: Partial<GatewayModel> = {}): GatewayModel => ({
  name: 'gpt-4o',
  model_types: ['chat'],
  max_tokens: 8192,
  features: null,
  extra: { vision: true },
  capabilities: Capabilities,
  allow_users: [],
  ...overrides,
});

// The dialog, and the save it reports to.
const renderDialog = (model: GatewayModel, creating = false) => {
  const onSubmit = jest.fn<void, [GatewayChanges]>();
  render(
    <TooltipProvider>
      <ModelGatewayDialog
        model={model}
        creating={creating}
        loading={false}
        onSubmit={onSubmit}
        onOpenChange={jest.fn()}
      />
    </TooltipProvider>,
  );
  return onSubmit;
};

const switchIsOn = (name: string) =>
  screen.getByTestId(`gateway-switch-${name}`).getAttribute('aria-checked') ===
  'true';

const submitForm = () => fireEvent.submit(document.querySelector('form')!);

const pickOption = async (label: string) => {
  const option = await screen.findByRole('option', { name: label });
  fireEvent.click(option);
};

beforeEach(() => {
  mockTenantId = 'team-1';
  mockTenantUsers = [];
});

it('opens on the model as the gateway resolves it, with nothing to save', async () => {
  renderDialog(Model());

  expect(await screen.findByTestId('gateway-dialog-title')).toHaveTextContent(
    'setting:gatewayTitle:{"model":"gpt-4o"}',
  );
  expect(switchIsOn('vision')).toBe(true);
  expect(switchIsOn('tools')).toBe(false);
  expect(screen.getByTestId('gateway-context-length')).toHaveValue('128000');
  expect(screen.getByTestId('gateway-allow-list-everyone')).toHaveTextContent(
    'setting:gatewayAllowListEveryone',
  );
  // The dialect's explanation is the picked dialect's.
  expect(
    screen.getByText('setting:gatewayThinkingDialectHints.qwen'),
  ).toBeInTheDocument();
  expect(screen.getByTestId('gateway-save')).toBeDisabled();
});

it('sends a switch that was turned, and nothing else', async () => {
  const onSubmit = renderDialog(Model());
  await screen.findByTestId('gateway-dialog-title');

  fireEvent.click(screen.getByTestId('gateway-switch-tools'));

  expect(switchIsOn('tools')).toBe(true);
  submitForm();

  await waitFor(() => expect(onSubmit).toHaveBeenCalledTimes(1));
  expect(onSubmit.mock.calls[0][0]).toEqual({ extra: { tools: true } });
});

it('sends a context length that was changed as a number', async () => {
  const onSubmit = renderDialog(Model());
  await screen.findByTestId('gateway-dialog-title');

  fireEvent.change(screen.getByTestId('gateway-context-length'), {
    target: { value: ' 200000 ' },
  });
  submitForm();

  await waitFor(() => expect(onSubmit).toHaveBeenCalledTimes(1));
  expect(onSubmit.mock.calls[0][0]).toEqual({
    extra: { context_length: 200000 },
  });
});

it('refuses a context length that cannot be read, and says so', async () => {
  const onSubmit = renderDialog(Model());
  await screen.findByTestId('gateway-dialog-title');

  fireEvent.change(screen.getByTestId('gateway-context-length'), {
    target: { value: '12.5' },
  });
  submitForm();

  expect(
    await screen.findByText(
      'setting:gatewayContextLengthInvalid:{"max":2147483647}',
    ),
  ).toBeInTheDocument();
  expect(onSubmit).not.toHaveBeenCalled();
});

it('sends the dialect that was picked, with its explanation', async () => {
  const onSubmit = renderDialog(Model());
  await screen.findByTestId('gateway-dialog-title');

  fireEvent.click(
    screen.getByRole('combobox', { name: 'setting:gatewayThinkingDialect' }),
  );
  await pickOption('setting:gatewayThinkingDialects.zhipu');

  expect(
    screen.getByText('setting:gatewayThinkingDialectHints.zhipu'),
  ).toBeInTheDocument();
  submitForm();

  await waitFor(() => expect(onSubmit).toHaveBeenCalledTimes(1));
  expect(onSubmit.mock.calls[0][0]).toEqual({
    extra: { thinking_dialect: 'zhipu' },
  });
});

describe('the allow list', () => {
  it('offers the members of the team, pending invitations left out', async () => {
    mockTenantUsers = [
      { user_id: 'user-1', nickname: 'Alice', email: 'alice@example.com' },
      { user_id: 'user-2', nickname: '', email: 'bob@example.com' },
    ];
    renderDialog(Model());
    await screen.findByTestId('gateway-dialog-title');

    fireEvent.click(
      screen.getByRole('button', { name: 'setting:gatewayAllowList' }),
    );

    expect(
      await screen.findByRole('option', { name: 'Alice' }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('option', { name: 'bob@example.com' }),
    ).toBeInTheDocument();
  });

  it('holds the model to the members that were picked', async () => {
    mockTenantUsers = [
      { user_id: 'user-1', nickname: 'Alice', email: 'alice@example.com' },
      { user_id: 'user-2', nickname: 'Bob', email: 'bob@example.com' },
    ];
    const onSubmit = renderDialog(Model());
    await screen.findByTestId('gateway-dialog-title');

    fireEvent.click(
      screen.getByRole('button', { name: 'setting:gatewayAllowList' }),
    );
    await pickOption('Alice');

    expect(
      screen.getByTestId('gateway-allow-list-restricted'),
    ).toHaveTextContent('setting:gatewayAllowListRestricted');
    submitForm();

    await waitFor(() => expect(onSubmit).toHaveBeenCalledTimes(1));
    expect(onSubmit.mock.calls[0][0]).toEqual({ allowUsers: ['user-1'] });
  });

  it('opens the model to everyone when the last member is removed', async () => {
    mockTenantUsers = [
      { user_id: 'user-1', nickname: 'Alice', email: 'alice@example.com' },
    ];
    const onSubmit = renderDialog(Model({ allow_users: ['user-1'] }));
    await screen.findByTestId('gateway-allow-list-restricted');

    // The cross on the member's badge removes them.
    fireEvent.click(document.querySelector('svg.lucide-x')!);

    expect(
      screen.getByTestId('gateway-allow-list-everyone'),
    ).toBeInTheDocument();
    submitForm();

    await waitFor(() => expect(onSubmit).toHaveBeenCalledTimes(1));
    expect(onSubmit.mock.calls[0][0]).toEqual({ allowUsers: [] });
  });

  it('leaves the stored list alone while it was not touched', async () => {
    const onSubmit = renderDialog(Model({ allow_users: ['user-1'] }));
    await screen.findByTestId('gateway-allow-list-restricted');

    fireEvent.click(screen.getByTestId('gateway-switch-tools'));
    submitForm();

    await waitFor(() => expect(onSubmit).toHaveBeenCalledTimes(1));
    expect(onSubmit.mock.calls[0][0]).toEqual({ extra: { tools: true } });
    expect(onSubmit.mock.calls[0][0]).not.toHaveProperty('allowUsers');
  });

  it('names a listed member who has left the team', async () => {
    renderDialog(Model({ allow_users: ['gone-user'] }));

    expect(
      await screen.findByText('setting:gatewayAllowListUnknown'),
    ).toBeInTheDocument();
  });
});

describe('a model being added', () => {
  const CatalogModel = (): GatewayModel => ({
    name: 'qwen-vl',
    model_types: ['chat', 'vlm'],
    max_tokens: 128000,
    features: ['tools'],
    thinking: 'supported',
  });

  it('opens on what an add that tags nothing ends with, with something to confirm', async () => {
    const onSubmit = renderDialog(CatalogModel(), true);

    expect(await screen.findByTestId('gateway-dialog-title')).toHaveTextContent(
      'setting:gatewayCreateTitle:{"model":"qwen-vl"}',
    );
    expect(screen.getByTestId('gateway-dialog-description')).toHaveTextContent(
      'setting:gatewayCreateDescription',
    );
    expect(switchIsOn('vision')).toBe(true);
    expect(switchIsOn('tools')).toBe(true);
    expect(switchIsOn('thinking')).toBe(true);
    expect(screen.getByTestId('gateway-context-length')).toHaveValue('128000');
    expect(screen.getByTestId('gateway-allow-list-everyone')).toHaveTextContent(
      'setting:gatewayAllowListEveryone',
    );
    expect(screen.getByTestId('gateway-save')).toBeEnabled();

    submitForm();

    await waitFor(() => expect(onSubmit).toHaveBeenCalledTimes(1));
    // Nothing was changed: nothing is tagged, and no allow list goes with the
    // model, which leaves it everyone's.
    expect(onSubmit.mock.calls[0][0]).toEqual({});
  });

  it('opens a model the catalog says thinks only on request with the switch off', async () => {
    // What the form shows is what the add stores: the catalog's own default.
    renderDialog({ ...CatalogModel(), thinking_default: false }, true);

    expect(await screen.findByTestId('gateway-dialog-title')).toHaveTextContent(
      'setting:gatewayCreateTitle:{"model":"qwen-vl"}',
    );
    expect(switchIsOn('thinking')).toBe(false);
  });

  it('sends what was changed, as the model is added', async () => {
    mockTenantUsers = [
      { user_id: 'user-1', nickname: 'Alice', email: 'alice@example.com' },
    ];
    const onSubmit = renderDialog(CatalogModel(), true);
    await screen.findByTestId('gateway-dialog-title');

    fireEvent.click(screen.getByTestId('gateway-switch-thinking'));
    fireEvent.click(
      screen.getByRole('button', { name: 'setting:gatewayAllowList' }),
    );
    await pickOption('Alice');
    submitForm();

    await waitFor(() => expect(onSubmit).toHaveBeenCalledTimes(1));
    expect(onSubmit.mock.calls[0][0]).toEqual({
      extra: { thinking: false },
      allowUsers: ['user-1'],
    });
  });
});
