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
import { useNavigatePage } from '@/hooks/logic-hooks/navigate-hooks';
import {
  useModuleAccess,
  usePermissionRefresh,
} from '@/hooks/use-module-access';
import { AccessModule, getModuleForPath } from '@/utils/module-access';
import { ShieldAlert } from 'lucide-react';
import { PropsWithChildren, useCallback } from 'react';
import { useLocation } from 'react-router';
import { useTranslation } from 'react-i18next';
import {
  useActiveTeamGuard,
} from './components/app-sidebar/use-workspace-scope';

const ModuleLabelKey: Record<AccessModule, string> = {
  [AccessModule.Chat]: 'moduleAccess.module.chat',
  [AccessModule.Dataset]: 'moduleAccess.module.dataset',
  [AccessModule.Search]: 'moduleAccess.module.search',
  [AccessModule.File]: 'moduleAccess.module.file',
  [AccessModule.Memory]: 'moduleAccess.module.memory',
  [AccessModule.Model]: 'moduleAccess.module.model',
};

// Mirrors the server-side gate: a page whose module is switched off for the
// caller's role is replaced by an explanation instead of a page of failed
// requests. Pages that belong to no module pass through untouched.
export function ModuleRouteGate({ children }: PropsWithChildren) {
  const { pathname } = useLocation();
  usePermissionRefresh();
  useActiveTeamGuard();
  const { canUse } = useModuleAccess();
  const module = getModuleForPath(pathname);

  if (module && !canUse(module)) {
    return <ModuleAccessDenied module={module} />;
  }
  return children;
}

function ModuleAccessDenied({ module }: { module: AccessModule }) {
  const { t } = useTranslation();
  const { pathname } = useLocation();
  const { navigateToDefaultPage } = useNavigatePage();
  const moduleLabel = t(ModuleLabelKey[module]);

  const handleBack = useCallback(() => {
    navigateToDefaultPage(pathname)();
  }, [navigateToDefaultPage, pathname]);

  return (
    <div
      className="flex size-full min-w-0 flex-col items-center justify-center gap-3 p-8 text-center"
      data-testid="module-access-denied"
    >
      <ShieldAlert className="size-10 text-text-secondary" />
      <h2 className="text-xl font-semibold text-text-primary">
        {t('moduleAccess.deniedTitle')}
      </h2>
      <p className="max-w-md text-sm text-text-secondary break-words">
        {t('moduleAccess.deniedDescription', { module: moduleLabel })}
      </p>
      <Button variant="secondary" onClick={handleBack}>
        {t('moduleAccess.back')}
      </Button>
    </div>
  );
}
