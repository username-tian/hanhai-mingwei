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
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { Routes } from '@/routes';
import { LucideBookOpen, LucideCircleHelp, LucideInfo } from 'lucide-react';
import { useCallback } from 'react';
import { useTranslation } from 'react-i18next';
import { useNavigate } from 'react-router';

// The product is delivered as one fixed release line, so the help menu shows a
// fixed version instead of asking the backend for its build number.
const displayVersion = 'v1.0';

export function HelpMenu() {
  const { t } = useTranslation();
  const navigate = useNavigate();

  const openManual = useCallback(() => {
    navigate(Routes.Manual);
  }, [navigate]);

  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button
          variant="ghost"
          size="icon-sm"
          aria-label={t('header.help')}
          title={t('header.help')}
          className="shrink-0"
        >
          <LucideCircleHelp className="size-4" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent
        side="right"
        align="end"
        sideOffset={12}
        className="w-60 p-2"
      >
        <DropdownMenuItem className="px-3 py-2.5" onClick={openManual}>
          <span className="flex items-center gap-2">
            <LucideBookOpen />
            {t('sidebar.docs')}
          </span>
        </DropdownMenuItem>

        <DropdownMenuSeparator />
        <DropdownMenuLabel className="flex items-center justify-between gap-2 px-3 py-2.5 text-sm font-normal text-text-secondary">
          <span className="flex shrink-0 items-center gap-2">
            <LucideInfo />
          </span>
          <span className="min-w-0 truncate" title={displayVersion}>
            {displayVersion}
          </span>
        </DropdownMenuLabel>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
