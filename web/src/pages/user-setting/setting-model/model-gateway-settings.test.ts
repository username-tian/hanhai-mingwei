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

import {
  MaxContextLength,
  buildAllowListPayload,
  buildCapabilityTagsPayload,
  callsTools,
  canSetGatewaySettings,
  formatContextLength,
  hasToolFeature,
  parseContextLength,
  sameUsers,
  toGatewayTagForm,
  toGatewayTagFormOfCatalogItem,
} from './model-gateway-settings';

const Untouched = {
  vision: false,
  tools: false,
  local: false,
  thinking: false,
  contextLength: '',
  thinkingDialect: '',
};

const Capabilities = {
  context_length: 128000,
  vision: false,
  tools: true,
  local: false,
  thinking: { supported: true, dialect: 'qwen' },
};

describe('the form a model opens with', () => {
  it("shows what was tagged on the model, and the catalog's answer for the rest", () => {
    expect(
      toGatewayTagForm({
        extra: { vision: true, thinking: 'false', context_length: 32768 },
        capabilities: Capabilities,
      }),
    ).toEqual({
      vision: true,
      tools: true,
      local: false,
      thinking: false,
      contextLength: '32768',
      thinkingDialect: 'qwen',
    });
  });

  it('shows whether the model thinks by default as the server lists it, a tag first', () => {
    const formThinking = (thinking_default?: boolean) =>
      toGatewayTagForm({ capabilities: Capabilities, thinking_default })
        .thinking;

    expect(formThinking(true)).toBe(true);
    expect(formThinking(false)).toBe(false);
    // A member is not told the default, and nothing else says the model
    // thinks by default.
    expect(formThinking(undefined)).toBe(false);
    // The tag the team set stands over what the server would resolve.
    expect(
      toGatewayTagForm({
        extra: { thinking: false },
        capabilities: Capabilities,
        thinking_default: true,
      }).thinking,
    ).toBe(false);
  });

  it('reads a tag the way the gateway does: true, "true" and 1 are on', () => {
    const form = toGatewayTagForm({
      extra: { vision: 'True', tools: 1, local: 'false', thinking: true },
    });

    expect(form).toMatchObject({
      vision: true,
      tools: true,
      local: false,
      thinking: true,
    });
  });

  it('takes the dialect for what it is, and an unknown one for none', () => {
    expect(
      toGatewayTagForm({ extra: { thinking_dialect: ' Qwen ' } })
        .thinkingDialect,
    ).toBe('qwen');
    expect(
      toGatewayTagForm({ extra: { thinking_dialect: 'anthropic' } })
        .thinkingDialect,
    ).toBe('');
    expect(
      toGatewayTagForm({ extra: { thinking_dialect: 7 } }).thinkingDialect,
    ).toBe('');
  });

  it('takes the dialect the gateway resolved the model to when the tag is missing', () => {
    expect(
      toGatewayTagForm({
        capabilities: {
          context_length: 0,
          vision: false,
          tools: false,
          local: false,
          thinking: { supported: true, dialect: 'openrouter' },
        },
      }).thinkingDialect,
    ).toBe('openrouter');
  });

  it('opens on nothing when the model says nothing', () => {
    expect(toGatewayTagForm({})).toEqual(Untouched);
    expect(toGatewayTagForm({ extra: { context_length: -5 } })).toEqual(
      Untouched,
    );
  });
});

describe('the form a model opens with as it is added', () => {
  it('shows what an add that tags nothing ends with', () => {
    expect(
      toGatewayTagFormOfCatalogItem({
        name: 'qwen-vl',
        model_types: ['chat', 'vlm'],
        max_tokens: 128000,
        features: ['tools'],
        thinking: 'supported',
      }),
    ).toEqual({
      vision: true,
      tools: true,
      local: false,
      thinking: true,
      contextLength: '128000',
      thinkingDialect: '',
    });
  });

  it('leaves off what neither the catalog nor its listing says', () => {
    // A model only the provider's own listing knows: it says nothing of
    // thinking, and names no context length.
    expect(
      toGatewayTagFormOfCatalogItem({
        name: 'my-model',
        model_types: ['chat'],
        max_tokens: 0,
        features: null,
      }),
    ).toEqual(Untouched);
  });

  it('says the model calls tools where only the catalog says so', () => {
    // A catalog item carries no features; the catalog's own word on tools is
    // what the form opens on, and what an add then stores.
    expect(
      toGatewayTagFormOfCatalogItem({
        name: 'gpt-test',
        model_types: ['chat'],
        max_tokens: 8192,
        features: null,
        tools: 'supported',
      }).tools,
    ).toBe(true);
    // A tag on the item still stands over it.
    expect(
      toGatewayTagFormOfCatalogItem({
        name: 'gpt-test',
        model_types: ['chat'],
        max_tokens: 8192,
        features: null,
        tools: 'supported',
        extra: { tools: false },
      }).tools,
    ).toBe(false);
  });

  it.each([
    ['by default', true, true],
    ['only on request', false, false],
    // An entry from a listing that gives no default is shown as it was.
    ['by default where only "supported" is said', undefined, true],
  ])(
    'shows a model the catalog says can think as thinking %s',
    (_name, thinkingDefault, want) => {
      expect(
        toGatewayTagFormOfCatalogItem({
          name: 'deepseek-v3.2',
          model_types: ['chat'],
          max_tokens: 8192,
          features: null,
          thinking: 'supported',
          ...(thinkingDefault === undefined
            ? {}
            : { thinking_default: thinkingDefault }),
        }).thinking,
      ).toBe(want);
    },
  );

  it('takes what was tagged on the item over what the add would make of it', () => {
    expect(
      toGatewayTagFormOfCatalogItem({
        name: 'qwen-vl',
        model_types: ['chat', 'vlm'],
        max_tokens: 128000,
        features: ['tools'],
        thinking: 'supported',
        extra: {
          vision: false,
          thinking: false,
          context_length: 32768,
          thinking_dialect: 'qwen',
        },
      }),
    ).toEqual({
      vision: false,
      tools: true,
      local: false,
      thinking: false,
      contextLength: '32768',
      thinkingDialect: 'qwen',
    });
  });
});

describe('callsTools', () => {
  it('reads the word of the item or of the catalog, whichever says tools', () => {
    // A catalog item carries no features and says it with "supported".
    expect(callsTools({ features: null, tools: 'supported' })).toBe(true);
    expect(callsTools({ features: ['is_tools'] })).toBe(true);
    expect(callsTools({ features: ['tools', 'vision'] })).toBe(true);
    // Neither says so.
    expect(callsTools({ features: null })).toBe(false);
    expect(callsTools({ features: ['vision'], tools: undefined })).toBe(false);
    // Another word from the catalog is not "supported".
    expect(callsTools({ features: [], tools: 'unknown' })).toBe(false);
  });
});

describe('hasToolFeature', () => {
  it('reads the feature names that mark tool calling', () => {
    expect(hasToolFeature(['is_tools'])).toBe(true);
    expect(hasToolFeature(['tool_call', 'vision'])).toBe(true);
    expect(hasToolFeature(['tools'])).toBe(true);
    expect(hasToolFeature(['function_call'])).toBe(true);
    expect(hasToolFeature(['vision'])).toBe(false);
    expect(hasToolFeature([])).toBe(false);
    expect(hasToolFeature(null)).toBe(false);
    expect(hasToolFeature(undefined)).toBe(false);
  });
});

describe('the tags a save sends', () => {
  it('sends nothing when nothing was changed', () => {
    expect(buildCapabilityTagsPayload(Untouched, Untouched)).toBeUndefined();
  });

  it('sends the switches that were changed, and only those', () => {
    expect(
      buildCapabilityTagsPayload(Untouched, {
        ...Untouched,
        vision: true,
        thinking: true,
      }),
    ).toEqual({ vision: true, thinking: true });

    // Turning one off is a change too.
    expect(
      buildCapabilityTagsPayload(
        { ...Untouched, tools: true },
        { ...Untouched, tools: false },
      ),
    ).toEqual({ tools: false });
  });

  it('sends a context length as a number, and a cleared one as 0', () => {
    expect(
      buildCapabilityTagsPayload(Untouched, {
        ...Untouched,
        contextLength: ' 128000 ',
      }),
    ).toEqual({ context_length: 128000 });
    expect(
      buildCapabilityTagsPayload(
        { ...Untouched, contextLength: '65536' },
        { ...Untouched, contextLength: '' },
      ),
    ).toEqual({ context_length: 0 });
  });

  it('does not send a length that was only typed differently', () => {
    expect(
      buildCapabilityTagsPayload(
        { ...Untouched, contextLength: '4096' },
        { ...Untouched, contextLength: ' 4096 ' },
      ),
    ).toBeUndefined();
  });

  it('sends the dialect that was picked, and the empty one when it was cleared', () => {
    expect(
      buildCapabilityTagsPayload(Untouched, {
        ...Untouched,
        thinkingDialect: 'zhipu',
      }),
    ).toEqual({ thinking_dialect: 'zhipu' });
    expect(
      buildCapabilityTagsPayload(
        { ...Untouched, thinkingDialect: 'openrouter' },
        { ...Untouched, thinkingDialect: '' },
      ),
    ).toEqual({ thinking_dialect: '' });
  });

  it('keeps a tag the form only shows from the catalog unset', () => {
    // The form shows the catalog's tools and length; the user only turned
    // vision on.
    const shown = {
      ...Untouched,
      tools: true,
      contextLength: '128000',
      thinkingDialect: 'qwen',
    };

    expect(
      buildCapabilityTagsPayload(shown, { ...shown, vision: true }),
    ).toEqual({ vision: true });
  });

  it('leaves a length that cannot be read out of what is sent', () => {
    expect(
      buildCapabilityTagsPayload(Untouched, {
        ...Untouched,
        contextLength: '12.5',
        vision: true,
      }),
    ).toEqual({ vision: true });
  });
});

describe('context length as typed', () => {
  it('reads empty as 0, which hands the length to the catalog', () => {
    expect(parseContextLength('')).toBe(0);
    expect(parseContextLength('  ')).toBe(0);
  });

  it('reads a whole number of tokens', () => {
    expect(parseContextLength('128000')).toBe(128000);
    expect(parseContextLength(String(MaxContextLength))).toBe(MaxContextLength);
  });

  it('refuses anything else', () => {
    for (const value of [
      '-1',
      '1.5',
      'abc',
      '1e5',
      '12,000',
      String(MaxContextLength + 1),
    ]) {
      expect(parseContextLength(value)).toBeUndefined();
    }
  });
});

describe('the allow list a save sends', () => {
  it('sends nothing while the list was not touched', () => {
    expect(buildAllowListPayload(['user-1'], undefined)).toBeUndefined();
    expect(buildAllowListPayload([], undefined)).toBeUndefined();
  });

  it('sends nothing when the list came back as it was', () => {
    expect(
      buildAllowListPayload(['user-1', 'user-2'], ['user-2', 'user-1']),
    ).toBeUndefined();
    expect(
      buildAllowListPayload(['user-1'], ['user-1', 'user-1']),
    ).toBeUndefined();
  });

  it('sends an emptied list, which opens the model to everyone', () => {
    expect(buildAllowListPayload(['user-1'], [])).toEqual([]);
  });

  it('sends the members that were picked', () => {
    expect(buildAllowListPayload([], ['user-1'])).toEqual(['user-1']);
    expect(buildAllowListPayload(['user-1'], ['user-1', 'user-2'])).toEqual([
      'user-1',
      'user-2',
    ]);
  });
});

describe('who may set the gateway settings', () => {
  it("is whoever the server sent the model's allow list to", () => {
    expect(canSetGatewaySettings({ allow_users: [] })).toBe(true);
    expect(canSetGatewaySettings({ allow_users: ['user-1'] })).toBe(true);
    // A member is not sent it; neither is a model that is not saved yet.
    expect(canSetGatewaySettings({})).toBe(false);
    expect(canSetGatewaySettings({ allow_users: undefined })).toBe(false);
  });
});

describe('sameUsers', () => {
  it('ignores order and repeats', () => {
    expect(sameUsers(['a', 'b'], ['b', 'a', 'a'])).toBe(true);
    expect(sameUsers(['a'], ['a', 'b'])).toBe(false);
    expect(sameUsers([], [])).toBe(true);
  });
});

describe('formatContextLength', () => {
  it('reads lengths as people compare them', () => {
    expect(formatContextLength(undefined)).toBe('');
    expect(formatContextLength(0)).toBe('');
    expect(formatContextLength(128000)).toBe('128K');
    expect(formatContextLength(2000000)).toBe('2M');
    // A length between the round ones is written with its thousands apart.
    expect(formatContextLength(131072)).toBe((131072).toLocaleString());
  });
});
