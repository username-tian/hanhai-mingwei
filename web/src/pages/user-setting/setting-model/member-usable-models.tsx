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

import { useCommonTranslation, useTranslate } from '@/hooks/common-hooks';
import { useFetchAllAddedModels } from '@/hooks/use-llm-request';
import type {
  IAddedModel,
  IModelCapabilities,
} from '@/interfaces/database/llm';
import { useMemo } from 'react';

import { ModelTypeBadges } from './instance-card/models-section/components/model-type-badges';
import { formatContextLength } from './model-gateway-settings';

const BadgeClass =
  'px-1.5 py-0.5 text-[10px] bg-bg-card text-text-secondary rounded-md';

type CapabilityBadge = {
  key: 'vision' | 'tools' | 'local' | 'thinking';
  shownBy: (capabilities: IModelCapabilities) => boolean;
};

const CapabilityBadges: CapabilityBadge[] = [
  { key: 'vision', shownBy: (capabilities) => capabilities.vision },
  { key: 'tools', shownBy: (capabilities) => capabilities.tools },
  { key: 'local', shownBy: (capabilities) => capabilities.local },
  {
    key: 'thinking',
    shownBy: (capabilities) => capabilities.thinking.supported,
  },
];

// What a model can do, as the gateway reads it. Read-only: a member changes
// none of it.
function ModelCapabilityBadges({
  capabilities,
}: {
  capabilities?: IModelCapabilities;
}) {
  const { t } = useTranslate('setting');

  if (!capabilities) {
    return null;
  }
  return (
    <>
      {CapabilityBadges.filter(({ shownBy }) => shownBy(capabilities)).map(
        ({ key }) => (
          <span
            key={key}
            className={BadgeClass}
            data-testid={`usable-capability-${key}`}
          >
            {t(`memberCapability.${key}`)}
          </span>
        ),
      )}
      {capabilities.context_length > 0 && (
        <span className={BadgeClass} data-testid="usable-capability-context">
          {t('memberContextLength', {
            length: formatContextLength(capabilities.context_length),
          })}
        </span>
      )}
    </>
  );
}

/**
 * The models a member can use from one provider, as the server lists them for
 * that member. A member adds no provider and changes no model, so what is
 * listed here, and nothing else, is what the page offers them.
 */
export function MemberUsableModels({ providerName }: { providerName: string }) {
  const { t } = useTranslate('setting');
  const { t: tc } = useCommonTranslation();
  const { data: models, isFetched } = useFetchAllAddedModels();

  const usableModels = useMemo(
    () => models.filter((model) => model.provider_name === providerName),
    [models, providerName],
  );

  return (
    <div
      className="flex-1 overflow-auto scrollbar-auto p-4"
      data-testid="member-usable-models"
    >
      {usableModels.length === 0 ? (
        <div className="text-text-secondary text-sm py-6 text-center">
          {isFetched ? t('memberNoUsableModels') : tc('loading')}
        </div>
      ) : (
        <ul className="flex flex-col rounded-lg border border-border-button overflow-hidden">
          {usableModels.map((model: IAddedModel) => (
            <li
              key={model.model_id}
              className="flex flex-wrap items-center gap-2 px-4 py-3 border-b border-border-button last:border-b-0"
              data-testid={`usable-model-${model.name}`}
            >
              <span className="text-sm font-medium text-text-primary truncate">
                {model.name}
              </span>
              <ModelTypeBadges types={model.model_type} />
              <ModelCapabilityBadges capabilities={model.capabilities} />
              <span className="ml-auto min-w-0 max-w-48 truncate text-xs text-text-secondary">
                {model.instance_name}
              </span>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

export default MemberUsableModels;
