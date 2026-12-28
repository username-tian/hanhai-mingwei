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

import type {
  IInstanceModel,
  IModelCapabilities,
} from '@/interfaces/database/llm';
import type { IProviderModelItem } from '@/interfaces/request/llm';

/**
 * A model's gateway settings as the team's owner and admins set them: the
 * capability tags stored with the model, and the members allowed to use it.
 *
 * Every tag is optional on a model. One that is unset takes what the
 * provider catalog says, so the form shows the resolved model, and a save
 * sends only what was changed: a value the form merely shows is not written
 * as a tag.
 */

/** The request dialects that switch a model's thinking on. */
export const ThinkingDialects = ['zhipu', 'qwen', 'openrouter'] as const;

/** The dialect that leaves thinking to the provider's own mapping. */
export const DefaultThinkingDialect = '';

/** The switches of a model. `thinking` says whether it thinks by default. */
export const CapabilitySwitches = [
  'vision',
  'tools',
  'local',
  'thinking',
] as const;

export type CapabilitySwitch = (typeof CapabilitySwitches)[number];

/** The most tokens a context length tag may name. */
export const MaxContextLength = 2147483647;

/** The feature names that mark a model as able to call tools. */
const ToolFeatureKeys = ['is_tools', 'tool_call', 'tools', 'function_call'];

/** True when a model's `features` carry a name that marks tool calling. */
export const hasToolFeature = (
  features: string[] | null | undefined,
): boolean =>
  Array.isArray(features) && features.some((f) => ToolFeatureKeys.includes(f));

/**
 * Whether adding a model says it calls tools: a feature name of the item says
 * so, or the provider catalog does. A catalog item carries no features; what
 * it carries is `tools: "supported"`.
 */
export const callsTools = (
  model: Pick<IProviderModelItem, 'features' | 'tools'>,
): boolean => hasToolFeature(model.features) || model.tools === 'supported';

/** The model types the gateway reads as a model that reads images. */
const ImageModelTypes = ['vlm', 'vision', 'image2text'];

/** The tag values a save sends, under the names the server stores them by. */
export type GatewayTags = Record<string, boolean | number | string>;

export type GatewayTagForm = Record<CapabilitySwitch, boolean> & {
  /** Tokens as typed. Empty leaves the length to the provider catalog. */
  contextLength: string;
  thinkingDialect: string;
};

type TaggedModel = Pick<
  IInstanceModel,
  'extra' | 'capabilities' | 'thinking_default'
>;

// The gateway reads a switch as true or false, and also as a settings form
// may send it: the strings "true" and "false", or a number.
function readSwitch(
  extra: Record<string, unknown> | undefined,
  name: CapabilitySwitch,
): boolean | undefined {
  const value = extra?.[name];
  if (typeof value === 'boolean') {
    return value;
  }
  if (typeof value === 'number') {
    return value !== 0;
  }
  if (typeof value === 'string') {
    const text = value.trim().toLowerCase();
    if (text === 'true') {
      return true;
    }
    if (text === 'false') {
      return false;
    }
  }
  return undefined;
}

function readContextLength(
  extra: Record<string, unknown> | undefined,
): number | undefined {
  const value = extra?.context_length;
  if (typeof value === 'number') {
    return Number.isInteger(value) && value >= 0 && value <= MaxContextLength
      ? value
      : undefined;
  }
  return typeof value === 'string' ? parseContextLength(value) : undefined;
}

// A dialect as the gateway stores it: one of the request dialects, in lower
// case. Anything else names none.
function normalizeDialect(value: unknown): string {
  if (typeof value !== 'string') {
    return DefaultThinkingDialect;
  }
  const dialect = value.trim().toLowerCase();
  return (ThinkingDialects as readonly string[]).includes(dialect)
    ? dialect
    : DefaultThinkingDialect;
}

function readContextLengthOf(capabilities?: IModelCapabilities): string {
  return capabilities?.context_length
    ? String(capabilities.context_length)
    : '';
}

/**
 * The form a model opens with: what was tagged on it, and for every tag it
 * lacks what the gateway resolves the model to.
 */
export function toGatewayTagForm(model: TaggedModel): GatewayTagForm {
  const { extra, capabilities } = model;
  const contextLength = readContextLength(extra);
  return {
    vision: readSwitch(extra, 'vision') ?? capabilities?.vision ?? false,
    tools: readSwitch(extra, 'tools') ?? capabilities?.tools ?? false,
    local: readSwitch(extra, 'local') ?? capabilities?.local ?? false,
    // A model without the tag thinks by default where the catalog says so,
    // which is what the server lists for it.
    thinking: readSwitch(extra, 'thinking') ?? model.thinking_default ?? false,
    contextLength:
      contextLength !== undefined
        ? String(contextLength)
        : readContextLengthOf(capabilities),
    thinkingDialect:
      normalizeDialect(extra?.thinking_dialect) ||
      normalizeDialect(capabilities?.thinking.dialect),
  };
}

/**
 * The form a model opens with as it is being added, when the server has no
 * saved row to describe yet. It shows what an add that tags nothing ends with:
 * what the item carries, and else what the server makes of the item, which is
 * tools from what the item or the catalog says of them, vision from its model
 * types, and whether it thinks by default as the catalog says of it.
 */
export function toGatewayTagFormOfCatalogItem(
  model: IProviderModelItem,
): GatewayTagForm {
  const { extra } = model;
  const contextLength = readContextLength(extra);
  return {
    vision: readSwitch(extra, 'vision') ?? readsImages(model.model_types),
    tools: readSwitch(extra, 'tools') ?? callsTools(model),
    local: readSwitch(extra, 'local') ?? false,
    thinking: readSwitch(extra, 'thinking') ?? thinksByDefaultWhenAdded(model),
    // Empty leaves the length to what the server keeps for a model that
    // names none.
    contextLength:
      contextLength !== undefined
        ? String(contextLength)
        : String(model.max_tokens > 0 ? model.max_tokens : ''),
    thinkingDialect: normalizeDialect(extra?.thinking_dialect),
  };
}

/**
 * Whether adding a model says it thinks by default: what the catalog entry
 * says of it, which is what the add stores. An entry that only says the model
 * can think, as a listing from before the default was given does, is shown
 * thinking by default.
 */
function thinksByDefaultWhenAdded(model: IProviderModelItem): boolean {
  if (typeof model.thinking_default === 'boolean') {
    return model.thinking_default;
  }
  return model.thinking === 'supported';
}

function readsImages(modelTypes: string[] | undefined): boolean {
  return (
    Array.isArray(modelTypes) &&
    modelTypes.some((modelType) => ImageModelTypes.includes(modelType))
  );
}

/**
 * A context length as typed. Empty is 0, which leaves the length to the
 * provider catalog. The answer is undefined when it is not a whole number of
 * tokens within what a tag may name.
 */
export function parseContextLength(value: string): number | undefined {
  const text = value.trim();
  if (!text) {
    return 0;
  }
  if (!/^\d+$/.test(text)) {
    return undefined;
  }
  const length = Number(text);
  return Number.isSafeInteger(length) && length <= MaxContextLength
    ? length
    : undefined;
}

/**
 * The tags a save sends: the ones the form changed, and no other. A length
 * that was cleared goes as 0, which hands it back to the provider catalog.
 */
export function buildCapabilityTagsPayload(
  initial: GatewayTagForm,
  current: GatewayTagForm,
): GatewayTags | undefined {
  const tags: GatewayTags = {};
  CapabilitySwitches.forEach((name) => {
    if (current[name] !== initial[name]) {
      tags[name] = current[name];
    }
  });
  const length = parseContextLength(current.contextLength);
  if (
    length !== undefined &&
    length !== parseContextLength(initial.contextLength)
  ) {
    tags.context_length = length;
  }
  if (current.thinkingDialect !== initial.thinkingDialect) {
    tags.thinking_dialect = current.thinkingDialect;
  }
  return Object.keys(tags).length > 0 ? tags : undefined;
}

/** What saving a model's gateway settings changes. */
export type ModelGatewayChanges = {
  /** The capability tags that were changed, under their stored names. */
  extra?: GatewayTags;
  /** The allow list that replaces the stored one. */
  allowUsers?: string[];
};

/** Whether two lists name the same users, whatever their order or repeats. */
export function sameUsers(left: string[], right: string[]): boolean {
  const a = new Set(left);
  const b = new Set(right);
  return a.size === b.size && [...a].every((user) => b.has(user));
}

/**
 * The allow list a save sends. A list the form did not touch is left out,
 * which keeps the stored one; one that was emptied is sent empty, which
 * opens the model to everyone.
 */
export function buildAllowListPayload(
  stored: string[] | undefined,
  selected: string[] | undefined,
): string[] | undefined {
  if (selected === undefined || sameUsers(selected, stored ?? [])) {
    return undefined;
  }
  return [...new Set(selected)];
}

/**
 * Whether the viewer may set a model's gateway settings. The server sends a
 * model's allow list to the team's owner and admins only, so whether it came
 * says who is asking.
 */
export function canSetGatewaySettings(
  model: Pick<IProviderModelItem, 'allow_users'>,
): boolean {
  return Array.isArray(model.allow_users);
}

/** A context length as people compare them: 128000 tokens is 128K. */
export function formatContextLength(tokens: number | undefined): string {
  if (!tokens) {
    return '';
  }
  if (tokens % 1000000 === 0) {
    return `${tokens / 1000000}M`;
  }
  return tokens % 1000 === 0 ? `${tokens / 1000}K` : tokens.toLocaleString();
}
