import { IAddedModel } from '@/interfaces/database/llm';
import {
  findModelByReference,
  getThinkingSupport,
  ThinkingSupport,
} from '../model-capability';

const capabilities = (thinking: { supported: boolean; dialect: string }) => ({
  context_length: 128000,
  vision: false,
  tools: true,
  local: false,
  thinking,
});

const model = (overrides: Partial<IAddedModel> = {}): IAddedModel => ({
  model_id: 'model-1',
  model_type: ['chat'],
  name: 'GLM-5',
  provider_id: 'provider-1',
  provider_name: 'ZHIPU',
  instance_id: 'instance-1',
  instance_name: 'default',
  ...overrides,
});

describe('getThinkingSupport', () => {
  it('reads the verdict the model list carries', () => {
    expect(
      getThinkingSupport(
        model({
          capabilities: capabilities({ supported: true, dialect: 'zhipu' }),
        }),
      ),
    ).toBe(ThinkingSupport.Supported);
    expect(
      getThinkingSupport(
        model({
          capabilities: capabilities({ supported: false, dialect: '' }),
        }),
      ),
    ).toBe(ThinkingSupport.Unsupported);
  });

  it.each([
    ['a model the list describes without a verdict', model({})],
    [
      'a verdict the list leaves out',
      model({
        capabilities: { context_length: 0 } as IAddedModel['capabilities'],
      }),
    ],
    ['no model at all', undefined],
  ])('leaves the decision to the model for %s', (_name, item) => {
    expect(getThinkingSupport(item)).toBe(ThinkingSupport.Unknown);
  });
});

describe('findModelByReference', () => {
  const models = [
    model({ model_id: 'model-1', name: 'GLM-5' }),
    model({
      model_id: 'model-2',
      name: 'Qwen3',
      provider_name: 'Tongyi-Qianwen',
      instance_name: 'main',
    }),
  ];

  it('finds a model by the id a setting refers to it with', () => {
    expect(findModelByReference(models, 'model-2')).toEqual(models[1]);
  });

  it('finds a model by an older name@instance@provider value', () => {
    expect(findModelByReference(models, 'Qwen3@main@Tongyi-Qianwen')).toEqual(
      models[1],
    );
  });

  it.each([
    ['an id no model has', 'model-9'],
    ['a value no model matches', 'Qwen3@other@Tongyi-Qianwen'],
    ['nothing', undefined],
    ['an empty string', ''],
  ])('finds nothing for %s', (_name, reference) => {
    expect(findModelByReference(models, reference)).toBeUndefined();
  });
});
