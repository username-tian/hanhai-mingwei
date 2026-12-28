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

import { IAddedModel } from '@/interfaces/database/llm';
import { parseModelValue } from './llm-util';

/** What the model list says about whether a model can think deeply. */
export const ThinkingSupport = {
  Supported: 'supported',
  Unsupported: 'unsupported',
  /** The list carries no verdict for the model, so the model decides. */
  Unknown: 'unknown',
} as const;

export type ThinkingSupport =
  (typeof ThinkingSupport)[keyof typeof ThinkingSupport];

/**
 * Reads whether a model can think deeply. The model list carries the verdict
 * as `capabilities.thinking.supported`; a model the list says nothing about
 * leaves the decision to the model.
 */
export function getThinkingSupport(
  model: Pick<IAddedModel, 'capabilities'> | undefined,
): ThinkingSupport {
  const supported = model?.capabilities?.thinking?.supported;
  if (typeof supported !== 'boolean') {
    return ThinkingSupport.Unknown;
  }
  return supported ? ThinkingSupport.Supported : ThinkingSupport.Unsupported;
}

/**
 * Finds a model in the model list by the id a setting refers to it with: its
 * `model_id`, or the older "name@instance@provider" value.
 */
export function findModelByReference(
  models: IAddedModel[],
  reference: string | undefined,
): IAddedModel | undefined {
  if (!reference) {
    return undefined;
  }
  const byId = models.find((model) => model.model_id === reference);
  if (byId) {
    return byId;
  }
  const parsed = parseModelValue(reference);
  return parsed
    ? models.find(
        (model) =>
          model.name === parsed.model_name &&
          model.instance_name === parsed.model_instance &&
          model.provider_name === parsed.model_provider,
      )
    : undefined;
}
