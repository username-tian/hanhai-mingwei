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

import { IModuleAccessRules } from '@/interfaces/database/sharing';

// The six modules a team owner can switch off per role. The values are the
// module names the server gates its routes by. The agent module is not listed:
// it is always open, and stored rules that still carry an "agent" key are
// ignored on read and dropped on save.
export enum AccessModule {
  Chat = 'chat',
  Dataset = 'dataset',
  Search = 'search',
  File = 'file',
  Memory = 'memory',
  Model = 'model',
}

export const AccessModules: AccessModule[] = [
  AccessModule.Chat,
  AccessModule.Dataset,
  AccessModule.Search,
  AccessModule.File,
  AccessModule.Memory,
  AccessModule.Model,
];

// Roles that appear as matrix columns. The owner is never a column: it always
// has every module and the server ignores it in the stored rules.
export enum TeamAccessRole {
  Admin = 'admin',
  Normal = 'normal',
}

export const MatrixRoles: TeamAccessRole[] = [
  TeamAccessRole.Admin,
  TeamAccessRole.Normal,
];

export enum TeamRole {
  Owner = 'owner',
  Admin = 'admin',
  Normal = 'normal',
}

// Any role the matrix does not know (invited, functional, missing) is
// treated as a regular member, mirroring the server-side gate.
export function resolveTeamRole(role?: string | null): TeamRole {
  if (role === TeamRole.Owner) {
    return TeamRole.Owner;
  }
  return role === TeamRole.Admin ? TeamRole.Admin : TeamRole.Normal;
}

// A module without an entry, or with an empty entry, is open to everyone.
export function isModuleAllowed(
  rules: IModuleAccessRules | null | undefined,
  role: string | null | undefined,
  module: AccessModule | string,
): boolean {
  const teamRole = resolveTeamRole(role);
  if (teamRole === TeamRole.Owner) {
    return true;
  }
  const allowed = rules?.[module] ?? [];
  return allowed.length === 0 || allowed.includes(teamRole);
}

export type ModuleMatrixCell = {
  [TeamAccessRole.Admin]: boolean;
  [TeamAccessRole.Normal]: boolean;
};

export type ModuleMatrix = Record<AccessModule, ModuleMatrixCell>;

export function buildModuleMatrix(
  rules: IModuleAccessRules | null | undefined,
): ModuleMatrix {
  return AccessModules.reduce((matrix, module) => {
    const allowed = rules?.[module] ?? [];
    matrix[module] = {
      [TeamAccessRole.Admin]:
        allowed.length === 0 || allowed.includes(TeamAccessRole.Admin),
      [TeamAccessRole.Normal]:
        allowed.length === 0 || allowed.includes(TeamAccessRole.Normal),
    };
    return matrix;
  }, {} as ModuleMatrix);
}

// Fully open modules are left out so the stored rules stay minimal and keep
// the server default ("no entry means open") for them.
export function matrixToRules(matrix: ModuleMatrix): IModuleAccessRules {
  return AccessModules.reduce((rules, module) => {
    const cell = matrix[module];
    if (cell[TeamAccessRole.Admin] && cell[TeamAccessRole.Normal]) {
      return rules;
    }
    const allowed: string[] = [];
    if (cell[TeamAccessRole.Admin]) {
      allowed.push(TeamAccessRole.Admin);
    }
    if (cell[TeamAccessRole.Normal]) {
      allowed.push(TeamAccessRole.Normal);
    }
    rules[module] = allowed;
    return rules;
  }, {} as IModuleAccessRules);
}

// Path prefixes that belong to each module. Matching happens on path-segment
// boundaries (`/chat/1` matches, `/chats` does not), and pages matching no
// prefix — such as the agent pages — are never gated.
const ModulePathPrefixes: Array<[AccessModule, string[]]> = [
  [AccessModule.Memory, ['/memories', '/memory']],
  [AccessModule.Dataset, ['/datasets', '/dataset']],
  [AccessModule.Chat, ['/chats', '/chat']],
  [AccessModule.Search, ['/searches', '/search']],
  [AccessModule.Model, ['/integrations/model']],
  [AccessModule.File, ['/files']],
];

export function getModuleForPath(pathname: string): AccessModule | undefined {
  const normalized = pathname.split(/[?#]/)[0];
  const match = ModulePathPrefixes.find(([, prefixes]) =>
    prefixes.some(
      (prefix) => normalized === prefix || normalized.startsWith(`${prefix}/`),
    ),
  );
  return match?.[0];
}
