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

import message from '@/components/ui/message';
import { Button, ButtonLoading } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from '@/components/ui/dialog';
import { Checkbox } from '@/components/ui/checkbox';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import {
  useModuleAccess,
  useSaveModuleAccess,
} from '@/hooks/use-module-access';
import {
  AccessModule,
  AccessModules,
  buildModuleMatrix,
  matrixToRules,
  MatrixRoles,
  ModuleMatrix,
  ModuleMatrixCell,
  TeamAccessRole,
} from '@/utils/module-access';
import type { IModuleAccessRules } from '@/interfaces/database/sharing';
import { ShieldCheck } from 'lucide-react';
import { useCallback, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';

const ModuleLabelKey: Record<AccessModule, string> = {
  [AccessModule.Chat]: 'moduleAccess.module.chat',
  [AccessModule.Dataset]: 'moduleAccess.module.dataset',
  [AccessModule.Search]: 'moduleAccess.module.search',
  [AccessModule.File]: 'moduleAccess.module.file',
  [AccessModule.Memory]: 'moduleAccess.module.memory',
  [AccessModule.Model]: 'moduleAccess.module.model',
};

const RoleLabelKey: Record<TeamAccessRole, string> = {
  [TeamAccessRole.Admin]: 'moduleAccess.admin',
  [TeamAccessRole.Normal]: 'moduleAccess.normal',
};

export function ModuleAccessSettings() {
  const { tenantId, rules, isOwner } = useModuleAccess();
  if (!isOwner || !tenantId || !rules) return null;

  return <ModuleAccessDialog key={tenantId} tenantId={tenantId} rules={rules} />;
}

function ModuleAccessDialog({
  tenantId,
  rules,
}: {
  tenantId: string;
  rules: IModuleAccessRules;
}) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const { saveModuleAccess, loading } = useSaveModuleAccess();
  const serverMatrix = useMemo(() => buildModuleMatrix(rules), [rules]);
  // The server copy is the source of truth. A draft only exists between the
  // first edit and a successful save, after which the server copy takes over.
  const [draft, setDraft] = useState<ModuleMatrix | null>(null);
  const matrix = draft ?? serverMatrix;

  const handleToggle = useCallback(
    (module: AccessModule, role: TeamAccessRole, checked: boolean) => {
      setDraft((previous) => {
        const base = previous ?? buildModuleMatrix(rules);
        return {
          ...base,
          [module]: { ...base[module], [role]: checked },
        };
      });
    },
    [rules],
  );

  const handleSave = useCallback(async () => {

    const data = await saveModuleAccess({
      tenantId,
      rules: matrixToRules(matrix),
    });
    if (data?.code === 0) {
      setDraft(null);
      message.success(t('moduleAccess.saved'));
    }
  }, [matrix, saveModuleAccess, t, tenantId]);

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (loading) return;
        if (!next) setDraft(null);
        setOpen(next);
      }}
    >
      <DialogTrigger asChild>
        <Button variant="ghost" data-testid="team-module-access-trigger">
          <ShieldCheck aria-hidden="true" className="size-4" />
          {t('moduleAccess.title')}
        </Button>
      </DialogTrigger>
      <DialogContent
        className="max-h-[90dvh] w-[calc(100%-2rem)] max-w-3xl overflow-y-auto"
        data-testid="module-access-matrix"
        closeDisabled={loading}
      >
        <DialogHeader className="pr-14">
          <DialogTitle>{t('moduleAccess.title')}</DialogTitle>
          <DialogDescription>{t('moduleAccess.description')}</DialogDescription>
        </DialogHeader>

          <div className="overflow-x-auto">
            <Table className="min-w-[32rem]">
              <TableHeader>
                <TableRow className="hover:bg-bg-title">
                  <TableHead className="h-12 w-48 px-4" scope="col">
                    <span className="block truncate">
                      {t('moduleAccess.feature', { defaultValue: 'Feature' })}
                    </span>
                  </TableHead>
                  <TableHead className="h-12 px-4" scope="col">
                    {t('moduleAccess.owner')}
                  </TableHead>
                  {MatrixRoles.map((role) => (
                    <TableHead key={role} className="h-12 px-4" scope="col">
                      {t(RoleLabelKey[role])}
                    </TableHead>
                  ))}
                </TableRow>
              </TableHeader>
              <TableBody>
                {AccessModules.map((module) => (
                  <MatrixModuleRow
                    key={module}
                    module={module}
                    cell={matrix[module]}
                    editable
                    onToggle={handleToggle}
                  />
                ))}
              </TableBody>
            </Table>
          </div>

        <div className="flex justify-end">
          <ButtonLoading onClick={handleSave} loading={loading} disabled={!draft}>
            {t('moduleAccess.save')}
          </ButtonLoading>
        </div>
      </DialogContent>
    </Dialog>
  );
}

function MatrixModuleRow({
  module,
  cell,
  editable,
  onToggle,
}: {
  module: AccessModule;
  cell: ModuleMatrixCell;
  editable: boolean;
  onToggle(module: AccessModule, role: TeamAccessRole, checked: boolean): void;
}) {
  const { t } = useTranslation();
  const moduleLabel = t(ModuleLabelKey[module]);

  return (
    <TableRow className="hover:bg-bg-card">
      <TableHead
        scope="row"
        className="h-auto max-w-48 px-4 font-normal text-text-primary"
      >
        <span className="block truncate">{moduleLabel}</span>
      </TableHead>
      <TableCell className="px-4">
        <Checkbox
          checked
          disabled
          aria-label={t('moduleAccess.cellLabel', {
            module: moduleLabel,
            role: t('moduleAccess.owner'),
          })}
        />
      </TableCell>
      {MatrixRoles.map((role) => (
        <TableCell key={role} className="px-4">
          <Checkbox
            checked={cell[role]}
            disabled={!editable}
            onCheckedChange={(checked) =>
              onToggle(module, role, checked === true)
            }
            aria-label={t('moduleAccess.cellLabel', {
              module: moduleLabel,
              role: t(RoleLabelKey[role]),
            })}
          />
        </TableCell>
      ))}
    </TableRow>
  );
}
