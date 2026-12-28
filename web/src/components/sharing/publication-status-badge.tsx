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

import { TruncatedText } from '@/components/truncated-text';
import { Badge } from '@/components/ui/badge';
import { cn } from '@/lib/utils';
import {
  getPublicationBadgeVariant,
  PublicationState,
  PublicationStateLabelKey,
} from '@/utils/sharing';
import { useTranslation } from 'react-i18next';

export function PublicationStatusBadge({
  state,
  className,
}: {
  state: PublicationState;
  className?: string;
}) {
  const { t } = useTranslation();
  const label = t(
    PublicationStateLabelKey[state] ??
      PublicationStateLabelKey[PublicationState.Private],
  );

  return (
    <Badge
      variant={getPublicationBadgeVariant(state)}
      className={cn('max-w-full', className)}
      data-testid="publication-status-badge"
    >
      <TruncatedText as="span" className="truncate" tooltip={label}>
        {label}
      </TruncatedText>
    </Badge>
  );
}
