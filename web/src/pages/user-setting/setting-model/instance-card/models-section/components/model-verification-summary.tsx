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

import { Button } from '@/components/ui/button';
import { ShieldCheck } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import { VerifyStatus } from '../interface';

interface ModelVerificationSummaryProps {
  /** The verify status of each model added to the instance. */
  statuses: VerifyStatus[];
  /** True while a verification is running; the button waits for it. */
  verifying?: boolean;
  /** Verifies every added model. Absent for a viewer who may not: the counts are still said. */
  onVerifyAll?: () => void;
}

/**
 * What the verifications of an instance's models add up to, in words: a saved
 * model is not a verified one, and the difference is said here and not left
 * to the color of an icon.
 */
export function ModelVerificationSummary({
  statuses,
  verifying = false,
  onVerifyAll,
}: ModelVerificationSummaryProps) {
  const { t } = useTranslation();
  const countOf = (status: VerifyStatus) =>
    statuses.filter((item) => item === status).length;
  const parts: { key: string; count: number; className: string; testId: string }[] = [
    {
      key: 'setting.modelVerificationVerified',
      count: countOf('success'),
      className: 'text-state-success',
      testId: 'models-verification-verified',
    },
    {
      key: 'setting.modelVerificationFailed',
      count: countOf('error'),
      className: 'text-state-error',
      testId: 'models-verification-failed',
    },
    {
      key: 'setting.modelVerificationChecking',
      count: countOf('loading'),
      className: 'text-text-secondary',
      testId: 'models-verification-checking',
    },
    {
      key: 'setting.modelVerificationUnverified',
      count: countOf('idle'),
      className: 'text-text-secondary',
      testId: 'models-verification-unverified',
    },
  ];

  return (
    <div
      className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs"
      role="status"
      data-testid="models-verification-summary"
    >
      {statuses.length === 0 ? (
        <span className="text-text-secondary">
          {t('setting.modelVerificationNone')}
        </span>
      ) : (
        <>
          {parts.map((part) => (
            <span
              key={part.key}
              className={part.className}
              data-testid={part.testId}
            >
              {t(part.key, { count: part.count })}
            </span>
          ))}
          {onVerifyAll && (
            <Button
              variant="outline"
              size="sm"
              onClick={onVerifyAll}
              disabled={verifying}
              data-testid="models-verify-added"
            >
              <ShieldCheck aria-hidden="true" />
              {t('setting.verifyAddedModels')}
            </Button>
          )}
        </>
      )}
    </div>
  );
}
