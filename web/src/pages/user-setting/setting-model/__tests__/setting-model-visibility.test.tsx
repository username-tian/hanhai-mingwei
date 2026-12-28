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

import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';

import SettingModel from '../index';
import { MemberUsableModels } from '../member-usable-models';
import { ModelRow } from '../instance-card/models-section/components/model-row';

// What the page reads in place of the server.
let mockRole: string | undefined = 'normal';
let mockSettled = true;
type InstanceRow = {
  id: string;
  instance_name: string;
  is_owner?: boolean;
  operator_permission?: number;
};
let mockInstances: InstanceRow[] = [];
type UsableModel = {
  model_id: string;
  name: string;
  provider_name: string;
  instance_name: string;
  model_type: string[];
  capabilities?: {
    context_length: number;
    vision: boolean;
    tools: boolean;
    local: boolean;
    thinking: { supported: boolean; dialect: string };
  };
};
let mockUsableModels: UsableModel[] = [];

const Providers = [
  { name: 'OpenAI', has_instance: true },
  { name: 'Anthropic', has_instance: true },
];

jest.mock('@/hooks/use-module-access', () => ({
  useModuleAccess: () => ({ role: mockRole, settled: mockSettled }),
}));

jest.mock('@/hooks/use-llm-request', () => ({
  useFetchAddedProviders: () => ({ data: Providers, loading: false }),
  useFetchAvailableProviders: () => ({ data: Providers, loading: false }),
  useFetchProviderInstances: (providerName: string) => ({
    data: providerName === 'OpenAI' ? mockInstances : [],
    loading: false,
  }),
  useFetchAllAddedModels: () => ({
    data: mockUsableModels,
    isFetched: true,
    loading: false,
  }),
}));

jest.mock('@/hooks/common-hooks', () => ({
  useTranslate: (prefix: string) => ({
    t: (key: string) => `${prefix}:${key}`,
  }),
  useCommonTranslation: () => ({ t: (key: string) => `common:${key}` }),
}));

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('@/components/spotlight', () => ({
  __esModule: true,
  default: () => null,
}));

jest.mock('../layout/system-setting', () => ({
  __esModule: true,
  default: () => <div>system setting</div>,
}));

jest.mock('../layout/provider-header-bar', () => ({
  ProviderHeaderBar: ({ providerName }: { providerName: string }) => (
    <div data-testid="provider-header">{providerName}</div>
  ),
}));

// The cards stand in for the real ones, which carry whole credential forms.
// They only report what the page asked of them. They are made inside their
// factory: the page imports them before anything below the imports has run.
jest.mock(
  '@/ee/pages/user-setting/setting-model/provider-instance-card-with-privilege',
  () => {
    const MockSavedCard = ({
      instance,
      defaultOpen,
    }: {
      instance: { instance_name: string };
      defaultOpen?: boolean;
    }) => (
      <div
        data-testid={`instance-card-${instance.instance_name}`}
        data-open={String(defaultOpen)}
      />
    );
    return { ProviderInstanceCardWithPrivilege: MockSavedCard };
  },
);

jest.mock('../instance-card/provider-instance-card', () => {
  const MockDraftCard = ({
    isDraft,
    onSaved,
  }: {
    isDraft?: boolean;
    onSaved?: (payload: object) => void;
  }) => (
    <div data-testid="draft-card" data-draft={String(!!isDraft)}>
      <button
        type="button"
        data-testid="draft-save"
        onClick={() =>
          onSaved?.({
            payload: {},
            instanceName: 'brand-new',
            isDraft: true,
            apiKind: 'add',
          })
        }
      >
        save
      </button>
    </div>
  );
  return { ProviderInstanceCard: MockDraftCard };
});

const renderPage = () => {
  // One client for the page's whole life, so a rerender keeps its state.
  const client = new QueryClient();
  const wrapper = ({ children }: { children?: React.ReactNode }) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  );
  return render(<SettingModel />, { wrapper });
};

const pickOpenAI = async () => {
  fireEvent.click(await screen.findByTestId('sidebar-provider-OpenAI'));
};

/** The cards of the provider's saved instances. */
const savedCards = () => screen.queryAllByTestId(/^instance-card-/);

beforeEach(() => {
  mockRole = 'normal';
  mockSettled = true;
  mockInstances = [
    { id: 'instance-1', instance_name: 'first' },
    { id: 'instance-2', instance_name: 'second' },
  ];
  mockUsableModels = [
    {
      model_id: 'model-1',
      name: 'gpt-4o',
      provider_name: 'OpenAI',
      instance_name: 'first',
      model_type: ['chat'],
    },
  ];
});

describe('a member of the team', () => {
  it('is shown the providers behind the models they can use, and no other', async () => {
    renderPage();

    expect(
      await screen.findByTestId('sidebar-provider-OpenAI'),
    ).toBeInTheDocument();
    expect(screen.queryByTestId('sidebar-provider-Anthropic')).toBeNull();
  });

  it('sees the models they can use, and no way to add or manage a provider', async () => {
    renderPage();
    await pickOpenAI();

    expect(
      await screen.findByTestId('member-usable-models'),
    ).toBeInTheDocument();
    expect(screen.getByTestId('provider-header')).toHaveTextContent('OpenAI');
    expect(savedCards()).toHaveLength(0);
    expect(screen.queryByTestId('add-instance-bottom')).toBeNull();
  });

  it('is not shown a draft for a provider without instances', async () => {
    mockInstances = [];
    renderPage();
    await pickOpenAI();

    await screen.findByTestId('member-usable-models');
    expect(screen.queryByTestId('draft-card')).toBeNull();
  });
});

describe("the team's owner and admins", () => {
  it.each(['owner', 'admin'])(
    'manages every provider as the %s',
    async (role) => {
      mockRole = role;
      renderPage();

      // Every provider can be picked, including one with no model yet.
      expect(
        await screen.findByTestId('sidebar-provider-Anthropic'),
      ).toBeInTheDocument();
      await pickOpenAI();

      await waitFor(() => expect(savedCards()).toHaveLength(2));
      expect(screen.getByTestId('add-instance-bottom')).toBeInTheDocument();
      expect(screen.queryByTestId('member-usable-models')).toBeNull();
    },
  );

  it('is taken for management until their role is known', async () => {
    mockSettled = false;
    mockRole = undefined;
    renderPage();
    await pickOpenAI();

    await waitFor(() => expect(savedCards()).toHaveLength(2));
  });

  it('opens the instance an admin just saved on a provider they do not own', async () => {
    mockRole = 'admin';
    const { rerender } = renderPage();
    await pickOpenAI();
    await waitFor(() => expect(savedCards()).toHaveLength(2));

    fireEvent.click(screen.getByTestId('add-instance-bottom'));
    fireEvent.click(await screen.findByTestId('draft-save'));
    // The saved instance is not the admin's own, but they may change it.
    mockInstances = [
      ...mockInstances,
      {
        id: 'instance-3',
        instance_name: 'brand-new',
        is_owner: false,
        operator_permission: 2,
      },
    ];
    rerender(<SettingModel />);

    const saved = await screen.findByTestId('instance-card-brand-new');
    expect(saved).toHaveAttribute('data-open', 'true');
    // The other saved cards stay as they were.
    expect(screen.getByTestId('instance-card-second')).toHaveAttribute(
      'data-open',
      'false',
    );
    // The draft is gone: the saved card replaced it.
    expect(screen.queryByTestId('draft-card')).toBeNull();
  });

  it('keeps a saved instance closed to whoever may only read it', async () => {
    mockRole = 'admin';
    const { rerender } = renderPage();
    await pickOpenAI();
    await waitFor(() => expect(savedCards()).toHaveLength(2));

    fireEvent.click(screen.getByTestId('add-instance-bottom'));
    fireEvent.click(await screen.findByTestId('draft-save'));
    mockInstances = [
      ...mockInstances,
      {
        id: 'instance-3',
        instance_name: 'brand-new',
        is_owner: false,
        operator_permission: 1,
      },
    ];
    rerender(<SettingModel />);

    const saved = await screen.findByTestId('instance-card-brand-new');
    await waitFor(() => expect(saved).toHaveAttribute('data-open', 'false'));
  });
});

describe('the usable models of a member', () => {
  it('lists the models of the provider the member picked, with what they can do', async () => {
    mockUsableModels = [
      {
        model_id: 'model-1',
        name: 'gpt-4o',
        provider_name: 'OpenAI',
        instance_name: 'first',
        model_type: ['chat'],
        capabilities: {
          context_length: 128000,
          vision: true,
          tools: true,
          local: false,
          thinking: { supported: true, dialect: 'qwen' },
        },
      },
      {
        model_id: 'model-2',
        name: 'claude',
        provider_name: 'Anthropic',
        instance_name: 'first',
        model_type: ['chat'],
      },
    ];
    render(<MemberUsableModels providerName="OpenAI" />);

    expect(
      await screen.findByTestId('usable-model-gpt-4o'),
    ).toBeInTheDocument();
    expect(screen.queryByTestId('usable-model-claude')).toBeNull();
    expect(screen.getByTestId('usable-capability-vision')).toHaveTextContent(
      'setting:memberCapability.vision',
    );
    expect(screen.getByTestId('usable-capability-tools')).toHaveTextContent(
      'setting:memberCapability.tools',
    );
    expect(screen.getByTestId('usable-capability-thinking')).toHaveTextContent(
      'setting:memberCapability.thinking',
    );
    // The model is not local: that is not said of it.
    expect(screen.queryByTestId('usable-capability-local')).toBeNull();
    expect(screen.getByTestId('usable-capability-context')).toHaveTextContent(
      'setting:memberContextLength',
    );
  });

  it('says so when the member can use no model of the provider', async () => {
    render(<MemberUsableModels providerName="Anthropic" />);

    expect(
      await screen.findByText('setting:memberNoUsableModels'),
    ).toBeInTheDocument();
  });
});

describe('the gateway settings of one model', () => {
  const rowProps = {
    // A saved model row, as the instance's model list returns it.
    model: {
      name: 'gpt-4o',
      model_types: ['chat'],
      max_tokens: 2048,
      features: null,
    },
    isAdded: true,
    verifyStatus: 'idle' as const,
    hideActions: false,
    onVerify: jest.fn(),
    onAdd: jest.fn(),
    onRemove: jest.fn(),
    onEdit: jest.fn(),
    editLabel: 'Edit',
    gatewayLabel: 'Gateway settings',
  };

  it('open from a button on the row, wherever the row was given them', () => {
    const onGateway = jest.fn();
    render(<ModelRow {...rowProps} onGateway={onGateway} />);

    fireEvent.click(screen.getByTestId('models-gateway-gpt-4o'));
    expect(onGateway).toHaveBeenCalledTimes(1);
  });

  it('have no button on a row that was given none', () => {
    render(<ModelRow {...rowProps} />);

    expect(screen.getByTestId('models-row-gpt-4o')).toBeInTheDocument();
    expect(screen.queryByTestId('models-gateway-gpt-4o')).toBeNull();
  });
});
