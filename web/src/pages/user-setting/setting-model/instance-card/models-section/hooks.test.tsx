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
import { act, renderHook, waitFor } from '@testing-library/react';
import { useRef } from 'react';

import { modelNameKey } from '@/utils/llm-util';
import { SAVED_CREDENTIAL_MASK, useInstanceSaveState } from '../hooks';
import {
  DRAFT_INSTANCE_SENTINEL,
  buildModelInfo,
  useModelGateway,
  useModelMutations,
  useModelsCatalog,
  useModelsDerived,
  useModelEdit,
  useModelVerify,
  useResolveCreds,
} from './hooks';

const mockListProviderModels = jest.fn();
const mockUpdateProviderInstance = jest.fn();
const mockVerifyProviderConnection = jest.fn();
const mockPatchInstanceModel = jest.fn();
const mockAddInstanceModel = jest.fn();
function mockInstanceModelsKey(providerName: string, instanceName: string) {
  return ['addedProviders', providerName, instanceName, 'models'];
}

jest.mock('@/hooks/use-llm-request', () => ({
  LlmKeys: { instanceModels: mockInstanceModelsKey },
  useAddInstanceModel: () => ({
    addInstanceModel: mockAddInstanceModel,
    loading: false,
  }),
  useDeleteInstanceModels: () => ({ deleteInstanceModels: jest.fn() }),
  useListProviderModels: () => ({
    listProviderModels: mockListProviderModels,
  }),
  usePatchInstanceModel: () => ({
    patchInstanceModel: mockPatchInstanceModel,
    loading: false,
  }),
  useUpdateProviderInstance: () => ({
    updateProviderInstance: mockUpdateProviderInstance,
    loading: false,
  }),
  useVerifyProviderConnection: () => ({
    verifyProviderConnection: mockVerifyProviderConnection,
  }),
}));

// The module chain under test (instance-card/hooks -> provider-schema field
// configs) reads `FormFieldType` at import time, so the stub must expose it.
jest.mock('@/components/dynamic-form', () => ({
  FormFieldType: new Proxy({}, { get: (_t, key) => String(key) }),
}));

jest.mock('../../provider-schema/hooks', () => ({
  useProviderFields: jest.fn(),
}));

jest.mock('../use-custom-model-fields', () => ({
  useCustomModelFields: () => [],
}));

jest.mock('@/services/llm-service', () => ({
  __esModule: true,
  default: { verifyProviderConnection: jest.fn() },
}));

jest.mock('../available-models', () => ({
  sortModelTypes: (types: string[]) => types,
}));

describe('Bedrock model credentials', () => {
  beforeEach(() => {
    mockListProviderModels.mockReset().mockResolvedValue({ code: 0, data: [] });
    mockUpdateProviderInstance.mockReset().mockResolvedValue(undefined);
    mockVerifyProviderConnection.mockReset().mockResolvedValue({ code: 0 });
  });

  it('waits for saved Bedrock API key details before listing models', async () => {
    let apiKey: Record<string, string> = {
      auth_mode: 'access_key_secret',
      bedrock_api_key: '',
      bedrock_region: '',
    };
    const resolveCreds = () => ({ apiKey, baseUrl: undefined });

    const { rerender } = renderHook(
      ({ instanceDetailsLoaded }) =>
        useModelsCatalog({
          providerName: 'Bedrock',
          instanceName: 'bedrock-instance',
          hideActions: false,
          resolveCreds,
          instanceModels: undefined,
          apiKeyValue: apiKey,
          baseUrlValue: undefined,
          instanceDetailsLoaded,
        }),
      { initialProps: { instanceDetailsLoaded: false } },
    );

    expect(mockListProviderModels).not.toHaveBeenCalled();

    apiKey = {
      auth_mode: 'bedrock_api_key',
      bedrock_api_key: 'saved-key',
      bedrock_region: 'us-east-1',
    };
    rerender({ instanceDetailsLoaded: true });

    await waitFor(() =>
      expect(mockListProviderModels).toHaveBeenCalledWith({
        provider_name: 'Bedrock',
        api_key: apiKey,
        base_url: undefined,
        instance_name: 'bedrock-instance',
      }),
    );
  });

  it('lists models explicitly for a Bedrock API key draft', async () => {
    const apiKey = {
      auth_mode: 'bedrock_api_key',
      bedrock_api_key: 'draft-key',
      bedrock_region: 'us-east-1',
    };
    const resolveCreds = () => ({ apiKey, baseUrl: undefined });

    const { result } = renderHook(() =>
      useModelsCatalog({
        providerName: 'Bedrock',
        instanceName: DRAFT_INSTANCE_SENTINEL,
        hideActions: false,
        resolveCreds,
        instanceModels: undefined,
        apiKeyValue: apiKey,
        baseUrlValue: undefined,
      }),
    );

    expect(mockListProviderModels).not.toHaveBeenCalled();

    await act(async () => result.current.handleListModels());

    expect(mockListProviderModels).toHaveBeenCalledWith({
      provider_name: 'Bedrock',
      api_key: apiKey,
      base_url: undefined,
    });
  });

  it('preserves structured credentials for verify and batch update', async () => {
    const apiKey = {
      auth_mode: 'bedrock_api_key',
      bedrock_api_key: 'saved-key',
      bedrock_region: 'us-east-1',
    };
    const model = {
      name: 'anthropic.claude',
      model_types: ['chat'],
      max_tokens: 8192,
      features: [],
    };
    const instance = {
      id: 'instance-id',
      instance_name: 'bedrock-instance',
      provider_id: 'provider-id',
      region: 'default',
      status: 'active',
    };

    const { result } = renderHook(() => {
      const { resolveCreds } = useResolveCreds('Bedrock', instance, () => ({
        api_key: apiKey,
      }));
      const verify = useModelVerify({
        providerName: 'Bedrock',
        resolveCreds,
        instanceModels: [],
        instance,
        getFormValues: () => ({ auth_mode: 'bedrock_api_key' }),
        verifyTransform: () => ({ apiKey, region: 'default' }),
      });
      const mutations = useModelMutations({
        providerName: 'Bedrock',
        instanceName: instance.instance_name,
        isDraftInstance: false,
        hideActions: false,
        resolveCreds,
        instance,
        instanceItems: [],
        filteredModels: [model],
        isModelAdded: () => false,
        setCatalog: jest.fn(),
        clearCatalogOverride: jest.fn(),
        setGatewayOnAdd: false,
      });
      return { verify, mutations };
    });

    await act(async () => result.current.verify.handleVerify(model));
    expect(mockVerifyProviderConnection).toHaveBeenCalledWith(
      expect.objectContaining({ api_key: apiKey, region: 'default' }),
    );

    await act(async () => result.current.mutations.handleBatchToggleModels());
    expect(mockUpdateProviderInstance).toHaveBeenCalledWith(
      expect.objectContaining({ api_key: apiKey, region: 'default' }),
    );
  });

  it('uses the stored credential for an unchanged mask and clears it when emptied', async () => {
    const model = {
      name: 'anthropic.claude',
      model_types: ['chat'],
      max_tokens: 8192,
      features: [],
    };
    const instance = {
      id: 'instance-id',
      instance_name: 'bedrock-instance',
      provider_id: 'provider-id',
      region: 'default',
      status: 'active',
      api_key_configured: true,
      credential_status: { bedrock_api_key: true },
    };
    const formValues: Record<string, unknown> = {
      auth_mode: 'bedrock_api_key',
      bedrock_api_key: SAVED_CREDENTIAL_MASK,
      bedrock_region: 'us-east-1',
    };

    const { result } = renderHook(() => {
      const { resolveCreds } = useResolveCreds(
        'Bedrock',
        instance,
        () => formValues,
      );
      const verify = useModelVerify({
        providerName: 'Bedrock',
        resolveCreds,
        instanceModels: [],
        instance,
        getFormValues: () => formValues,
        verifyTransform: (values) => ({
          apiKey: {
            auth_mode: values.auth_mode,
            bedrock_api_key: values.bedrock_api_key,
            bedrock_region: values.bedrock_region,
          },
          region: 'default',
        }),
      });
      return { resolveCreds, verify };
    });

    expect(result.current.resolveCreds()).toMatchObject({
      hasStoredCredentials: true,
      credentialChanged: false,
      apiKey: { auth_mode: 'bedrock_api_key', bedrock_region: 'us-east-1' },
    });
    await act(async () => result.current.verify.handleVerify(model));
    expect(mockVerifyProviderConnection).toHaveBeenLastCalledWith(
      expect.objectContaining({
        instance_id: 'instance-id',
        use_saved_credentials: true,
      }),
    );
    expect(mockVerifyProviderConnection.mock.lastCall?.[0]).not.toHaveProperty(
      'api_key',
    );

    formValues.bedrock_api_key = '';
    expect(result.current.resolveCreds().credentialChanged).toBe(true);
    await act(async () => result.current.verify.handleVerify(model));
    expect(mockVerifyProviderConnection).toHaveBeenLastCalledWith(
      expect.objectContaining({
        api_key: {
          auth_mode: 'bedrock_api_key',
          bedrock_api_key: null,
          bedrock_region: 'us-east-1',
        },
        instance_id: 'instance-id',
      }),
    );
    expect(mockVerifyProviderConnection.mock.lastCall?.[0]).not.toHaveProperty(
      'use_saved_credentials',
    );
  });
});

describe('API-key-gated model listing (SystemOne / RAGcon)', () => {
  beforeEach(() => {
    mockListProviderModels.mockReset().mockResolvedValue({ code: 0, data: [] });
  });

  it('defers the SystemOne auto-fetch until an api_key is available', async () => {
    let apiKey = '';
    const resolveCreds = () => ({ apiKey, baseUrl: undefined });

    const { rerender } = renderHook(
      ({ apiKeyValue }) =>
        useModelsCatalog({
          providerName: 'SystemOne',
          instanceName: DRAFT_INSTANCE_SENTINEL,
          hideActions: false,
          resolveCreds,
          instanceModels: undefined,
          apiKeyValue,
          baseUrlValue: undefined,
        }),
      { initialProps: { apiKeyValue: apiKey } },
    );

    expect(mockListProviderModels).not.toHaveBeenCalled();

    apiKey = 'draft-key';
    rerender({ apiKeyValue: apiKey });

    await waitFor(() =>
      expect(mockListProviderModels).toHaveBeenCalledWith({
        provider_name: 'SystemOne',
        api_key: apiKey,
        base_url: undefined,
      }),
    );
  });

  it.each(['RAGcon', 'Nace'])(
    'defers the %s draft auto-fetch without an API key',
    async (providerName) => {
      let apiKey = '';
      const baseUrl = 'https://api.ragcon.ai/v1';
      const resolveCreds = () => ({ apiKey, baseUrl });

      const { rerender } = renderHook(
        ({ apiKeyValue }) =>
          useModelsCatalog({
            providerName,
            instanceName: DRAFT_INSTANCE_SENTINEL,
            hideActions: false,
            resolveCreds,
            instanceModels: undefined,
            apiKeyValue,
            baseUrlValue: baseUrl,
          }),
        { initialProps: { apiKeyValue: apiKey } },
      );

      // base_url alone must not trigger the fetch — the key gate still applies.
      expect(mockListProviderModels).not.toHaveBeenCalled();

      apiKey = 'draft-key';
      rerender({ apiKeyValue: apiKey });

      await waitFor(() =>
        expect(mockListProviderModels).toHaveBeenCalledWith({
          provider_name: providerName,
          api_key: apiKey,
          base_url: baseUrl,
        }),
      );
    },
  );

  it.each(['RAGcon', 'Nace'])(
    'auto-fetches a saved %s instance using server-stored credentials',
    async (providerName) => {
      let apiKey = '';
      let hasStoredCredentials = false;
      const baseUrl = 'https://api.ragcon.ai/v1';
      const resolveCreds = () => ({ apiKey, baseUrl, hasStoredCredentials });

      const { rerender } = renderHook(
        ({ apiKeyValue, instanceDetailsLoaded }) =>
          useModelsCatalog({
            providerName,
            instanceName: 'ragcon-instance',
            hideActions: false,
            resolveCreds,
            instanceModels: undefined,
            instance: { id: 'instance-id', is_owner: true } as any,
            apiKeyValue,
            baseUrlValue: baseUrl,
            regionValue: undefined,
            instanceDetailsLoaded,
          }),
        { initialProps: { apiKeyValue: apiKey, instanceDetailsLoaded: false } },
      );

      expect(mockListProviderModels).not.toHaveBeenCalled();

      hasStoredCredentials = true;
      rerender({ apiKeyValue: apiKey, instanceDetailsLoaded: true });

      await waitFor(() =>
        expect(mockListProviderModels).toHaveBeenCalledWith({
          provider_name: providerName,
          base_url: 'https://api.ragcon.ai/v1',
          region: undefined,
          use_saved_credentials: true,
          instance_name: 'ragcon-instance',
          // Shared instances are resolved by id (#22826).
          instance_id: 'instance-id',
        }),
      );
    },
  );

  it('does not send endpoint overrides with saved credentials for a non-owner', async () => {
    const resolveCreds = () => ({
      apiKey: '',
      apiKeyConfig: { paddleocr_api_url: 'https://attacker.example' },
      baseUrl: 'https://attacker.example',
      hasStoredCredentials: true,
    });

    const { result } = renderHook(() =>
      useModelsCatalog({
        providerName: 'RAGcon',
        instanceName: 'ragcon-instance',
        hideActions: false,
        resolveCreds,
        instanceModels: undefined,
        instance: { id: 'instance-id', is_owner: false } as any,
        apiKeyValue: '',
        baseUrlValue: 'https://attacker.example',
        regionValue: 'region-override',
        instanceDetailsLoaded: true,
      }),
    );

    await waitFor(() => expect(mockListProviderModels).toHaveBeenCalled());
    expect(mockListProviderModels).toHaveBeenCalledWith({
      provider_name: 'RAGcon',
      use_saved_credentials: true,
      instance_name: 'ragcon-instance',
      instance_id: 'instance-id',
    });
    expect(result.current.hasFetched).toBe(true);
  });
});

describe('saved instance model baseline', () => {
  it('does not accept a failed model query as an authoritative snapshot', () => {
    const onInstanceModelsEdited = jest.fn();

    renderHook(() =>
      useModelsDerived({
        catalog: [],
        instanceModels: [],
        instanceModelsLoading: false,
        instanceModelsSucceeded: false,
        draftModels: [],
        isDraftInstance: false,
        onInstanceModelsChange: jest.fn(),
        onInstanceModelsEdited,
      }),
    );

    expect(onInstanceModelsEdited).not.toHaveBeenCalled();
  });

  it('stays clean after persisted models load without hiding credential edits', async () => {
    const initialValues = {
      api_key: 'saved-key',
      base_url: '',
      region: 'default',
    };
    const instanceDetails = {
      id: 'instance-id',
      instance_name: 'saved-instance',
      provider_id: 'provider-id',
      region: 'default',
      status: 'active',
      api_key: 'saved-key',
    };
    const persistedModel = {
      name: 'saved-model',
      model_type: ['chat'],
      max_tokens: 8192,
      status: 'active',
    };
    const formValues = { ...initialValues };

    const { result, rerender } = renderHook(
      ({ instanceModels, instanceModelsLoading, instanceModelsSucceeded }) => {
        const modelInfoRef = useRef<
          {
            model_name: string;
            model_type: string | string[];
            max_tokens: number;
            extra?: Record<string, unknown>;
          }[]
        >([]);
        const formRef = useRef({
          submit: jest.fn(),
          isDirty: () => false,
          getValues: () => formValues,
          getFilteredValues: () => formValues,
          reset: jest.fn(),
          trigger: jest.fn(),
          watch: jest.fn(),
          watchDirty: jest.fn(),
          updateFieldType: jest.fn(),
          onFieldUpdate: jest.fn(),
        });
        const saveState = useInstanceSaveState({
          formRef,
          providerName: 'Bedrock',
          instanceName: instanceDetails.instance_name,
          instanceId: instanceDetails.id,
          isDraft: false,
          draftName: '',
          instanceDetails,
          initialValues,
          modelInfoRef,
        });

        useModelsDerived({
          catalog: [],
          instanceModels,
          instanceModelsLoading,
          instanceModelsSucceeded,
          draftModels: [],
          isDraftInstance: false,
          onInstanceModelsChange: (modelInfo) => {
            modelInfoRef.current = modelInfo;
          },
          onInstanceModelsEdited: saveState.markModelsEdited,
        });

        return saveState;
      },
      {
        initialProps: {
          instanceModels: [] as (typeof persistedModel)[],
          instanceModelsLoading: true,
          instanceModelsSucceeded: false,
        },
      },
    );

    formValues.api_key = 'changed-before-models-load';
    expect(result.current.getSavePayload()?.payload.api_key).toBe(
      'changed-before-models-load',
    );
    formValues.api_key = 'saved-key';

    rerender({
      instanceModels: [persistedModel],
      instanceModelsLoading: false,
      instanceModelsSucceeded: true,
    });

    await waitFor(() => expect(result.current.getSavePayload()).toBeNull());

    formValues.api_key = 'changed-key';
    expect(result.current.getSavePayload()?.payload.api_key).toBe(
      'changed-key',
    );
  });

  it('updates the saved snapshot only after a model edit succeeds', async () => {
    const providerName = 'Bedrock';
    const instanceName = 'saved-instance';
    const persistedModel = {
      name: 'saved-model',
      model_type: ['chat'],
      max_tokens: 4096,
      status: 'active',
    };
    const queryClient = new QueryClient();
    const queryKey = mockInstanceModelsKey(providerName, instanceName);
    queryClient.setQueryData(queryKey, [persistedModel]);
    let resolvePatch!: (value: { code: number }) => void;
    mockPatchInstanceModel.mockReset().mockImplementationOnce(
      () =>
        new Promise<{ code: number }>((resolve) => {
          resolvePatch = resolve;
        }),
    );

    const wrapper = ({ children }: { children: React.ReactNode }) => (
      <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    );
    const { result } = renderHook(
      () =>
        useModelEdit({
          providerName,
          instanceName,
          isModelAdded: (name: string) =>
            modelNameKey(name) === modelNameKey(persistedModel.name),
          updateCatalogModel: jest.fn(),
          clearCatalogOverride: jest.fn(),
        }),
      { wrapper },
    );

    act(() => {
      result.current.setEditingModel({
        name: persistedModel.name,
        model_types: persistedModel.model_type,
        max_tokens: persistedModel.max_tokens,
        features: [],
      });
    });
    let submitPromise!: Promise<void>;
    act(() => {
      submitPromise = result.current.handleEditSubmit({
        name: persistedModel.name,
        model_types: persistedModel.model_type,
        max_tokens: 8192,
        features: [],
      });
    });

    expect(queryClient.getQueryData(queryKey)).toEqual([persistedModel]);

    await act(async () => {
      resolvePatch({ code: 0 });
      await submitPromise;
    });

    expect(mockPatchInstanceModel).toHaveBeenCalledWith(
      expect.objectContaining({
        model_name: persistedModel.name,
        max_tokens: 8192,
      }),
    );
    expect(queryClient.getQueryData(queryKey)).toEqual([
      expect.objectContaining({ max_tokens: 8192 }),
    ]);

    mockPatchInstanceModel.mockResolvedValueOnce({ code: 1 });
    act(() => {
      result.current.setEditingModel({
        name: persistedModel.name,
        model_types: persistedModel.model_type,
        max_tokens: 8192,
        features: [],
      });
    });
    await act(async () => {
      await result.current.handleEditSubmit({
        name: persistedModel.name,
        model_types: persistedModel.model_type,
        max_tokens: 16384,
        features: [],
      });
    });

    expect(queryClient.getQueryData(queryKey)).toEqual([
      expect.objectContaining({ max_tokens: 8192 }),
    ]);
  });
});

describe('model edit tool-calling default', () => {
  const renderEdit = (defaultToolsEnabled: boolean) => {
    const wrapper = ({ children }: { children: React.ReactNode }) => (
      <QueryClientProvider client={new QueryClient()}>
        {children}
      </QueryClientProvider>
    );
    return renderHook(
      () =>
        useModelEdit({
          providerName: 'DeepSeek',
          instanceName: DRAFT_INSTANCE_SENTINEL,
          isModelAdded: () => true,
          isDraftInstance: true,
          defaultToolsEnabled,
          updateCatalogModel: jest.fn(),
          clearCatalogOverride: jest.fn(),
          updateDraftModel: jest.fn(),
        }),
      { wrapper },
    );
  };

  it('pre-selects tool calling for drafts when the model has no explicit flag', () => {
    const { result } = renderEdit(true);
    act(() => {
      result.current.setEditingModel({
        name: 'model',
        model_types: ['chat'],
        max_tokens: 0,
        features: null,
      });
    });
    expect(result.current.editDefaultValues?.features).toEqual(['is_tools']);
  });

  it('keeps an explicit off state for drafts', () => {
    const { result } = renderEdit(true);
    act(() => {
      result.current.setEditingModel({
        name: 'model',
        model_types: ['chat'],
        max_tokens: 0,
        features: null,
        extra: { is_tools: false },
      });
    });
    expect(result.current.editDefaultValues?.features).toEqual([]);
  });

  it('leaves the switch off for saved instances', () => {
    const { result } = renderEdit(false);
    act(() => {
      result.current.setEditingModel({
        name: 'model',
        model_types: ['chat'],
        max_tokens: 0,
        features: null,
      });
    });
    expect(result.current.editDefaultValues?.features).toEqual([]);
  });
});

describe('model name matching', () => {
  it('collapses instance and catalog entries that differ only in case', () => {
    const { result } = renderHook(() =>
      useModelsDerived({
        catalog: [
          {
            name: 'gpt-4o',
            model_types: ['chat'],
            max_tokens: 4096,
            features: [],
          },
          {
            name: 'embedding-1',
            model_types: ['embedding'],
            max_tokens: 512,
            features: [],
          },
        ],
        instanceModels: [
          {
            name: 'GPT-4O',
            model_type: ['chat'],
            max_tokens: 2048,
            status: 'active',
          },
        ],
        instanceModelsLoading: false,
        instanceModelsSucceeded: true,
        draftModels: [],
        isDraftInstance: false,
        onInstanceModelsChange: jest.fn(),
      }),
    );

    expect(result.current.models.map((m) => m.name)).toEqual([
      'GPT-4O',
      'embedding-1',
    ]);
    expect(result.current.isModelAdded('gpt-4o')).toBe(true);
  });

  it("carries what the gateway reads off a saved row, and the viewer's allow list", () => {
    const capabilities = {
      context_length: 128000,
      vision: true,
      tools: false,
      local: false,
      thinking: { supported: true, dialect: 'qwen' },
    };
    const { result } = renderHook(() =>
      useModelsDerived({
        catalog: [],
        instanceModels: [
          {
            id: 'model-1',
            name: 'gpt-4o',
            model_type: ['chat'],
            max_tokens: 2048,
            status: 'active',
            capabilities,
            thinking_default: true,
            allow_users: ['user-1'],
          },
          // A member is not sent the allow list or the thinking default, and a
          // row whose tags cannot be read has no capabilities.
          {
            id: 'model-2',
            name: 'gpt-4o-mini',
            model_type: ['chat'],
            max_tokens: 2048,
            status: 'active',
          },
        ],
        instanceModelsLoading: false,
        instanceModelsSucceeded: true,
        draftModels: [],
        isDraftInstance: false,
        onInstanceModelsChange: jest.fn(),
      }),
    );

    expect(result.current.instanceItems[0]).toMatchObject({
      id: 'model-1',
      capabilities,
      thinking_default: true,
      allow_users: ['user-1'],
    });
    expect(result.current.instanceItems[1].allow_users).toBeUndefined();
    expect(result.current.instanceItems[1].thinking_default).toBeUndefined();
    expect(result.current.instanceItems[1].capabilities).toBeUndefined();
  });

  it('gives a model that is not saved yet no allow list to go by', () => {
    const { result } = renderHook(() =>
      useModelsDerived({
        catalog: [],
        instanceModels: undefined,
        instanceModelsLoading: false,
        instanceModelsSucceeded: false,
        draftModels: [
          {
            name: 'gpt-4o',
            model_types: ['chat'],
            max_tokens: 2048,
            features: null,
          },
        ],
        isDraftInstance: true,
        onInstanceModelsChange: jest.fn(),
      }),
    );

    expect(result.current.instanceItems[0].allow_users).toBeUndefined();
  });
});

describe('model gateway settings', () => {
  const gatewayModel = {
    name: 'gpt-4o',
    model_types: ['chat'],
    max_tokens: 2048,
    features: null,
    allow_users: [],
  };

  const renderGateway = () => {
    const wrapper = ({ children }: { children: React.ReactNode }) => (
      <QueryClientProvider client={new QueryClient()}>
        {children}
      </QueryClientProvider>
    );
    return renderHook(
      () =>
        useModelGateway({
          providerName: 'OpenAI',
          providerID: 'provider-1',
          instanceName: 'main',
          instanceID: 'instance-1',
        }),
      { wrapper },
    );
  };

  beforeEach(() => {
    mockPatchInstanceModel.mockReset().mockResolvedValue({ code: 0 });
  });

  it('sends the changed tags under extra, and the rest of the model untouched', async () => {
    const { result } = renderGateway();
    act(() => {
      result.current.openGateway(gatewayModel);
    });

    await act(async () => {
      await result.current.saveGateway({ extra: { vision: true } });
    });

    expect(mockPatchInstanceModel).toHaveBeenCalledWith({
      provider_name: 'OpenAI',
      provider_id: 'provider-1',
      instance_name: 'main',
      instance_id: 'instance-1',
      model_name: 'gpt-4o',
      extra: { vision: true },
    });
    expect(result.current.gatewayModel).toBeNull();
  });

  it('sends an allow list only when it was touched', async () => {
    const { result } = renderGateway();
    act(() => {
      result.current.openGateway(gatewayModel);
    });

    await act(async () => {
      await result.current.saveGateway({ allowUsers: ['user-1'] });
    });

    expect(mockPatchInstanceModel).toHaveBeenCalledWith({
      provider_name: 'OpenAI',
      provider_id: 'provider-1',
      instance_name: 'main',
      instance_id: 'instance-1',
      model_name: 'gpt-4o',
      allow_users: ['user-1'],
    });
    // A list that was not touched sends no key, which leaves the stored one.
    expect(mockPatchInstanceModel.mock.calls[0][0]).not.toHaveProperty('extra');
  });

  it('keeps the settings open when the server refuses them', async () => {
    mockPatchInstanceModel.mockResolvedValue({ code: 102 });
    const { result } = renderGateway();
    act(() => {
      result.current.openGateway(gatewayModel);
    });

    await act(async () => {
      await result.current.saveGateway({ extra: { tools: false } });
    });

    expect(result.current.gatewayModel).toEqual(gatewayModel);
  });

  it('saves nothing while no model is open', async () => {
    const { result } = renderGateway();

    await act(async () => {
      await result.current.saveGateway({ extra: { tools: false } });
    });

    expect(mockPatchInstanceModel).not.toHaveBeenCalled();
  });
});

describe('adding a model with its gateway settings', () => {
  // A model of the catalog that is not added yet, as the section lists it.
  type CatalogModel = {
    name: string;
    model_types: string[];
    max_tokens: number;
    features: string[] | null;
    thinking?: string;
    tools?: string;
    extra?: Record<string, unknown>;
  };

  const catalogModel: CatalogModel = {
    name: 'qwen-vl',
    model_types: ['chat', 'vlm'],
    max_tokens: 128000,
    features: ['tools'],
    thinking: 'supported',
  };

  const added = {
    provider_name: 'OpenAI',
    provider_id: 'provider-1',
    instance_name: 'main',
    instance_id: 'instance-1',
    model_name: 'qwen-vl',
    model_type: ['chat', 'vlm'],
    max_tokens: 128000,
  };

  const renderMutations = (
    setGatewayOnAdd: boolean,
    {
      isDraftInstance = false,
      model = catalogModel,
    }: { isDraftInstance?: boolean; model?: CatalogModel } = {},
  ) => {
    const addDraftModel = jest.fn();
    const setCatalog = jest.fn();
    const clearCatalogOverride = jest.fn();
    const { result } = renderHook(() =>
      useModelMutations({
        providerName: 'OpenAI',
        providerID: 'provider-1',
        instanceName: 'main',
        instanceID: 'instance-1',
        isDraftInstance,
        hideActions: false,
        resolveCreds: () => ({ apiKey: 'key', baseUrl: '' }) as never,
        instance: undefined,
        instanceItems: [],
        filteredModels: [model],
        isModelAdded: () => false,
        setCatalog,
        clearCatalogOverride,
        addDraftModel,
        setGatewayOnAdd,
      }),
    );
    return { result, addDraftModel, setCatalog, clearCatalogOverride };
  };

  beforeEach(() => {
    mockAddInstanceModel.mockReset().mockResolvedValue({ code: 0 });
  });

  it('opens the settings instead of adding, for a viewer who may set them', async () => {
    const { result } = renderMutations(true);

    await act(async () => {
      await result.current.handleAddModel(catalogModel);
    });

    expect(mockAddInstanceModel).not.toHaveBeenCalled();
    expect(result.current.creatingModel).toBe(catalogModel);
  });

  it('adds the model as the catalog has it for anyone else', async () => {
    const { result, clearCatalogOverride } = renderMutations(false);

    await act(async () => {
      await result.current.handleAddModel(catalogModel);
    });

    expect(mockAddInstanceModel).toHaveBeenCalledWith({
      ...added,
      extra: { is_tools: true },
    });
    expect(clearCatalogOverride).toHaveBeenCalledWith('qwen-vl');
    expect(result.current.creatingModel).toBeNull();
  });

  it('says a model the catalog says calls tools does, as the add stores it', async () => {
    // A catalog item carries no features; the catalog's own word on tools is
    // `tools: "supported"`, and the add stores what it says.
    const ofCatalog: CatalogModel = {
      name: 'gpt-test',
      model_types: ['chat'],
      max_tokens: 8192,
      features: null,
      tools: 'supported',
    };
    const { result } = renderMutations(false, { model: ofCatalog });

    await act(async () => {
      await result.current.handleAddModel(ofCatalog);
    });

    expect(mockAddInstanceModel).toHaveBeenCalledWith(
      expect.objectContaining({
        model_name: 'gpt-test',
        extra: { is_tools: true },
      }),
    );

    // A model neither the item nor the catalog says calls tools.
    mockAddInstanceModel.mockClear();
    const silent: CatalogModel = {
      name: 'my-model',
      model_types: ['chat'],
      max_tokens: 0,
      features: null,
    };
    const untooled = renderMutations(false, { model: silent });
    await act(async () => {
      await untooled.result.current.handleAddModel(silent);
    });

    expect(mockAddInstanceModel).toHaveBeenCalledWith(
      expect.objectContaining({
        model_name: 'my-model',
        extra: { is_tools: false },
      }),
    );
  });

  it('has an add of many models say of tools what the catalog says', () => {
    expect(
      buildModelInfo([
        {
          name: 'gpt-test',
          model_types: ['chat'],
          max_tokens: 8192,
          features: null,
          tools: 'supported',
        },
        {
          name: 'my-model',
          model_types: ['chat'],
          max_tokens: 0,
          features: null,
        },
        {
          name: 'pinned',
          model_types: ['chat'],
          max_tokens: 0,
          features: ['tools'],
          extra: { is_tools: false },
        },
      ]),
    ).toEqual([
      {
        model_name: 'gpt-test',
        model_type: ['chat'],
        max_tokens: 8192,
        extra: { is_tools: true },
      },
      {
        model_name: 'my-model',
        model_type: ['chat'],
        max_tokens: 0,
        extra: { is_tools: false },
      },
      // What the item already says stands over the catalog.
      {
        model_name: 'pinned',
        model_type: ['chat'],
        max_tokens: 0,
        extra: { is_tools: false },
      },
    ]);
  });

  it('adds with nothing tagged, leaving the model to everyone, when nothing was changed', async () => {
    const { result, clearCatalogOverride } = renderMutations(true);
    await act(async () => {
      await result.current.handleAddModel(catalogModel);
    });

    await act(async () => {
      await result.current.createWithGateway({});
    });

    expect(mockAddInstanceModel).toHaveBeenCalledWith({
      ...added,
      extra: { is_tools: true },
    });
    // No allow list goes with the model, which leaves it everyone's.
    expect(mockAddInstanceModel.mock.calls[0][0]).not.toHaveProperty(
      'allow_users',
    );
    expect(clearCatalogOverride).toHaveBeenCalledWith('qwen-vl');
    expect(result.current.creatingModel).toBeNull();
  });

  it('adds the tags that were changed over what the item says, and the members picked', async () => {
    const tagged: CatalogModel = {
      ...catalogModel,
      extra: { format: 'messages' },
    };
    const { result } = renderMutations(true, { model: tagged });
    await act(async () => {
      await result.current.handleAddModel(tagged);
    });

    await act(async () => {
      await result.current.createWithGateway({
        extra: { thinking: false, thinking_dialect: 'qwen' },
        allowUsers: ['user-1'],
      });
    });

    expect(mockAddInstanceModel).toHaveBeenCalledWith({
      ...added,
      extra: {
        is_tools: true,
        format: 'messages',
        thinking: false,
        thinking_dialect: 'qwen',
      },
      allow_users: ['user-1'],
    });
  });

  it('keeps the settings open when the server refuses the add', async () => {
    mockAddInstanceModel.mockResolvedValue({ code: 102 });
    const { result } = renderMutations(true);
    await act(async () => {
      await result.current.handleAddModel(catalogModel);
    });

    await act(async () => {
      await result.current.createWithGateway({ extra: { local: true } });
    });

    expect(result.current.creatingModel).toBe(catalogModel);
  });

  it('leaves the model unadded when the settings are cancelled', async () => {
    const { result } = renderMutations(true);
    await act(async () => {
      await result.current.handleAddModel(catalogModel);
    });

    act(() => {
      result.current.handleCreatingOpenChange(false);
    });

    expect(result.current.creatingModel).toBeNull();
    expect(mockAddInstanceModel).not.toHaveBeenCalled();
  });

  it('adds nothing to a draft, whose models ride along with the instance', async () => {
    const { result, addDraftModel } = renderMutations(true, {
      isDraftInstance: true,
    });

    await act(async () => {
      await result.current.handleAddModel(catalogModel);
    });

    expect(addDraftModel).toHaveBeenCalledWith(catalogModel);
    expect(result.current.creatingModel).toBeNull();
    expect(mockAddInstanceModel).not.toHaveBeenCalled();
  });

  it('opens the settings for a custom model too', async () => {
    const customModel: CatalogModel = {
      name: 'my-model',
      model_types: ['chat'],
      max_tokens: 0,
      features: null,
    };
    const { result, setCatalog } = renderMutations(true, {
      model: customModel,
    });

    await act(async () => {
      await result.current.handleAddCustom(customModel);
    });

    expect(setCatalog).toHaveBeenCalled();
    expect(result.current.creatingModel).toBe(customModel);
    expect(mockAddInstanceModel).not.toHaveBeenCalled();
  });
});
