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

export enum SharingResourceKind {
  Dataset = 'dataset',
  Canvas = 'canvas',
  Chat = 'chat',
  SearchApp = 'search_app',
}

export enum PublicationStatus {
  Private = 'private',
  PendingTeam = 'pending_team',
  PendingGlobal = 'pending_global',
  PendingPublic = 'pending_public',
  PublishedTeam = 'published_team',
  PublishedGlobal = 'published_global',
  PublishedPublic = 'published_public',
  Rejected = 'rejected',
}

export enum PublicationScope {
  Team = 'team',
  Global = 'global',
  Public = 'public',
}

export enum GranteeType {
  User = 'user',
  Tenant = 'tenant',
}

export enum GrantPermission {
  View = 'view',
  Use = 'use',
  Edit = 'edit',
  Collaborate = 'collaborate',
}

export enum AccessSource {
  Owner = 'owner',
  TenantAdmin = 'tenant_admin',
  Grant = 'grant',
  Publication = 'publication',
  Tenant = 'tenant',
  Creator = 'creator',
  Shared = 'shared',
}

export interface IResourcePublication {
  id: string;
  resource_kind: SharingResourceKind | string;
  resource_id: string;
  tenant_id: string;
  status: PublicationStatus | string;
  scope?: PublicationScope | string;
  applied_by?: string;
  applied_by_name?: string;
  approved_by?: string;
  approved_by_name?: string;
  comment?: string;
  review_comment?: string;
  update_date?: string;
}

export interface IResourceGrant {
  grantee_type: GranteeType | string;
  grantee_id: string;
  grantee_name: string;
  permission: GrantPermission | string;
  granted_by?: string;
  granted_by_name?: string;
  update_date?: string;
  // 工单 F01: 后端按当前负责人/在审状态/activeEditor 判定该行是否可移交。
  can_transfer?: boolean;
}

export interface IMyAccess {
  source: AccessSource | string;
  operations: string[];
}

export interface IResourceAccessReview {
  kind: string;
  id: string;
  title: string;
  // The team the resource belongs to, which is not necessarily the team the
  // caller is working in.
  tenant_id?: string;
  legacy_team?: boolean;
  publication: IResourcePublication | null;
  grants: IResourceGrant[];
  manager: boolean;
  my_access: IMyAccess;
}

export interface ISharingApplication extends IResourcePublication {
  resource_title: string;
}

export interface ISharingApplicationPage {
  items: ISharingApplication[];
  total: number;
}

export type IModuleAccessRules = Record<string, string[]>;

export interface ITenantModuleAccess {
  tenant_id: string;
  rules: IModuleAccessRules;
}

// Query key head of each resource's list page, so a sharing change can
// refresh the resource lists that show the publication status.
export const ResourceListQueryAction: Record<string, string> = {
  [SharingResourceKind.Dataset]: 'fetchKnowledgeListByPage',
  [SharingResourceKind.Canvas]: 'fetchAgentList',
  [SharingResourceKind.Chat]: 'fetchChatList',
  [SharingResourceKind.SearchApp]: 'searchList',
};
