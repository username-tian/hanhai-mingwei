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
import { CircleAlert } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import type { UnswitchedTeam } from './hooks';

// A team that was made but could not be switched into, with the one thing left
// to do: try the switch again. The team is not made a second time.
const SwitchFailureNotice = ({
  team,
  switching,
  onRetry,
}: {
  team: UnswitchedTeam;
  switching: boolean;
  onRetry: () => void;
}) => {
  const { t } = useTranslation();

  return (
    <div
      className="flex items-center gap-2 text-sm text-state-error"
      role="alert"
      data-testid="team-switch-failure"
    >
      <CircleAlert className="size-4 shrink-0" />
      {/* The name is the user's to choose, and may be long: it is what gives
          way in the row, so that the button keeps its size. */}
      <span className="min-w-0 break-all">
        {t('setting.teamMadeNotSwitched', { name: team.name })}
      </span>
      <Button
        variant="secondary"
        size="sm"
        className="shrink-0"
        loading={switching}
        onClick={onRetry}
      >
        {t('setting.retrySwitchTeam')}
      </Button>
    </div>
  );
};

export default SwitchFailureNotice;
