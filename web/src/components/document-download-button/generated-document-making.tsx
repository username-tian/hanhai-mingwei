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
  GeneratedDocument,
  GeneratedDocumentStep,
} from '@/interfaces/database/generated-document';
import { formatTime } from '@/utils/date';
import {
  ChevronDown,
  CircleDashed,
  Clock,
  LoaderCircle,
} from 'lucide-react';
import { useTranslation } from 'react-i18next';
import {
  getGeneratedDocumentMaking,
  getGeneratedDocumentProgress,
} from './generated-document-utils';

/** The steps a making entered, oldest first, each with when it began. They
 *  are listed when there is more than one, and read when asked for. */
export function GeneratedDocumentSteps({
  steps,
}: {
  steps: GeneratedDocumentStep[];
}) {
  const { t } = useTranslation();
  if (steps.length < 2) {
    return null;
  }
  return (
    <details className="group pl-6" data-testid="generated-document-steps">
      <summary className="inline-flex cursor-pointer list-none items-center gap-1 text-xs hover:text-text-primary">
        {t('generatedDocument.steps')}
        <ChevronDown aria-hidden className="size-3.5 group-open:rotate-180" />
      </summary>
      <ol className="mt-1 max-h-40 list-decimal overflow-y-auto pl-5 text-xs leading-5">
        {steps.map((step, index) => (
          <li
            key={index}
            aria-current={index === steps.length - 1 ? 'step' : undefined}
            className="flex justify-between gap-3"
          >
            <span>{t(`generatedDocument.stage.${step.stage}`)}</span>
            <span className="tabular-nums text-text-disabled">
              {formatTime(step.at)}
            </span>
          </li>
        ))}
      </ol>
    </details>
  );
}

/** What is told of a document while it is being made: the step it is in, and
 *  under it the steps entered so far, each with when it began. A step is
 *  named only once the pipeline told of it, so nothing stands in for one that
 *  did not begin; and no share of the work is said, because the server keeps
 *  none and a clock would only guess. A waiting document is said to be
 *  queued, and a running one whose maker says nothing is not said to be being
 *  made: the server cannot say so. While no step was told of yet, what
 *  `untold` says is shown instead. */
export function GeneratedDocumentMaking({
  document,
  untold,
}: {
  document: GeneratedDocument;
  untold: string;
}) {
  const { t } = useTranslation();
  const progress = getGeneratedDocumentProgress(document);
  const { steps } = getGeneratedDocumentMaking(document);
  const said =
    progress?.state === 'step'
      ? t(`generatedDocument.making.${progress.stage}`)
      : progress?.state === 'queued'
        ? t('generatedDocument.queued')
        : progress?.state === 'unconfirmed'
          ? t('generatedDocument.unconfirmed')
          : untold;
  return (
    <div className="space-y-1 text-sm text-text-secondary">
      <div
        className="flex items-center gap-2"
        role="status"
        data-testid="generated-document-progress"
      >
        {progress?.state === 'queued' ? (
          <Clock className="size-4" />
        ) : progress?.state === 'unconfirmed' ? (
          <CircleDashed className="size-4" />
        ) : (
          <LoaderCircle className="size-4 animate-spin" />
        )}
        {said}
      </div>
      <GeneratedDocumentSteps steps={steps} />
    </div>
  );
}

/** The step a failed making stopped in, where the server tells of one. */
export function GeneratedDocumentStoppedAt({
  document,
}: {
  document: GeneratedDocument;
}) {
  const { t } = useTranslation();
  const { stage } = getGeneratedDocumentMaking(document);
  if (!stage) {
    return null;
  }
  return (
    <div
      className="text-xs text-text-secondary"
      data-testid="generated-document-stopped-at"
    >
      {t('generatedDocument.stoppedAt', {
        stage: t(`generatedDocument.stage.${stage}`),
      })}
    </div>
  );
}
