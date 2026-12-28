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

import { cn } from '@/lib/utils';
import { Check, Loader2, RefreshCcw, TriangleAlert } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import { ModelVerifyButtonProps, VerifyStatus } from '../interface';

/** Icon and color for a single verify status. The words next to it say the same. */
const VERIFY_ICON: Record<
  VerifyStatus,
  { icon: React.ReactNode; className: string; text: string }
> = {
  idle: {
    icon: <RefreshCcw className="size-3" />,
    className: 'text-text-secondary hover:bg-bg-input hover:text-text-primary',
    text: 'text-text-secondary',
  },
  loading: {
    icon: <Loader2 className="size-4 animate-spin" />,
    className: 'text-text-secondary cursor-wait',
    text: 'text-text-secondary',
  },
  success: {
    icon: <Check className="size-4" />,
    className: 'text-state-success',
    text: 'text-state-success',
  },
  error: {
    icon: <TriangleAlert className="size-4" />,
    className: 'text-state-error hover:bg-bg-input',
    text: 'text-state-error',
  },
};

const VERIFY_TEXT: Record<VerifyStatus, string> = {
  idle: 'setting.modelUnverified',
  loading: 'setting.modelVerifying',
  success: 'setting.modelVerified',
  error: 'setting.modelVerifyFailed',
};

const VERIFY_ACTION: Record<VerifyStatus, string> = {
  idle: 'setting.verifyModelOf',
  loading: 'setting.modelVerifying',
  success: 'setting.reverifyModelOf',
  error: 'setting.reverifyModelOf',
};

/** Per-model verify control: the icon, the word for its state, and a name that says both. */
export function ModelVerifyButton({
  status,
  onVerify,
  modelName,
}: ModelVerifyButtonProps) {
  const { t } = useTranslation();
  const cfg = VERIFY_ICON[status];
  const label = t(VERIFY_ACTION[status], { modelName });
  return (
    <button
      type="button"
      className={cn(
        'flex items-center gap-1 rounded-md px-1.5 py-0.5 text-xs transition-colors',
        'focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent-primary',
        cfg.className,
      )}
      onClick={onVerify}
      disabled={status === 'loading'}
      title={label}
      aria-label={label}
      data-testid={`models-verify-${modelName}`}
      data-status={status}
    >
      {cfg.icon}
      <span className={cfg.text}>{t(VERIFY_TEXT[status])}</span>
    </button>
  );
}
