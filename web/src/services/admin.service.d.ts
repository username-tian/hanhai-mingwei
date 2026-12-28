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

declare namespace AdminService {
  export type LoginData = {
    access_token: string;
    avatar: unknown;
    color_schema: 'Bright' | 'Dark';
    create_date: string;
    create_time: number;
    email: string;
    id: string;
    is_active: '0' | '1';
    is_anonymous: '0' | '1';
    is_authenticated: '0' | '1';
    is_superuser: boolean;
    language: string;
    last_login_time: string;
    login_channel: unknown;
    nickname: string;
    password: string;
    status: '0' | '1';
    timezone: string;
    update_date: [string];
    update_time: [number];
  };

  export type ListUsersItem = {
    create_date: number;
    email: string;
    is_active: '0' | '1';
    is_superuser: boolean;
    nickname: string;
    ldap_server?: string;
    last_login_time?: string;
    plan?: string;
  };

  export type UserDetail = {
    avatar?: string;
    create_date: string;
    email: string;
    is_active: '0' | '1';
    is_anonymous: '0' | '1';
    is_superuser: boolean;
    language: string;
    last_login_time: string;
    login_channel: unknown;
    status: '0' | '1';
    update_date: string;
  };

  export type ListUserDatasetItem = {
    avatar?: string;
    chunk_num: number;
    create_date: string;
    doc_num: number;
    language: string;
    name: string;
    permission: string;
    status: '0' | '1';
    token_num: number;
    update_date: string;
  };

  export type ListUserAgentItem = {
    avatar?: string;
    canvas_category: 'agent';
    permission: 'string';
    title: string;
  };

  export type TaskExecutorHeartbeatItem = {
    name: string;
    boot_at: string;
    now: string;
    ip_address: string;
    current: Record<string, object>;
    done: number;
    failed: number;
    lag: number;
    pending: number;
    pid: number;
  };

  export type TaskExecutorInfo = Record<string, TaskExecutorHeartbeatItem[]>;

  export type ListServicesItem = {
    extra: Record<string, unknown>;
    host: string;
    id: number | string;
    name: string;
    port: number | string;
    service_type: string;
    status: string;
  };

  export type ServiceDetail =
    | {
        service_name: string;
        status: string;
        message: string | Record<string, any> | Record<string, any>[];
      }
    | {
        service_name: 'task_executor';
        status: 'alive' | 'timeout';
        message: AdminService.TaskExecutorInfo;
      };

  export type PermissionData = {
    enable: boolean;
    read: boolean;
    write: boolean;
    share: boolean;
  };

  export type ListRoleItem = {
    id: string;
    role_name: string;
    description: string;
    create_date: string;
    update_date: string;
  };

  export type ListRoleItemWithPermission = ListRoleItem & {
    permissions: Record<string, PermissionData>;
  };

  export type RoleDetailWithPermission = {
    role: {
      id: string;
      name: string;
      description: string;
    };
    permissions: Record<string, PermissionData>;
  };

  export type RoleDetail = {
    id: string;
    name: string;
    description: string;
    create_date: string;
    update_date: string;
  };

  export type AssignRolePermissionsInput = Record<
    string,
    Partial<PermissionData>
  >;
  export type RevokeRolePermissionInput = AssignRolePermissionsInput;

  export type UserDetailWithPermission = {
    user: {
      id: string;
      username: string;
    };
    role_permissions: Record<string, PermissionData>;
  };

  export type ResourceType = {
    resource_types: string[];
  };

  export type ListWhitelistItem = {
    id: number;
    email: string;
    create_date: string;
    create_time: number;
    update_date: string;
    update_time: number;
  };

  // Sandbox settings types
  export type SandboxProvider = {
    id: string;
    name: string;
    description: string;
    tags: string[];
  };

  export type SandboxConfigFieldBase = {
    required?: boolean;
    label?: string;
    placeholder?: string;
    description?: string;
    multiline?: boolean;
    readonly?: boolean;
    scope?: 'runtime' | 'deployment';
  };

  export type SandboxConfigStringField = SandboxConfigFieldBase & {
    type: 'string';
    default?: string;
    secret?: boolean;
  };

  export type SandboxConfigIntegerField = SandboxConfigFieldBase & {
    type: 'integer';
    default?: number;
    min?: number;
    max?: number;
  };

  export type SandboxConfigBooleanField = SandboxConfigFieldBase & {
    type: 'boolean';
    default?: boolean;
  };

  export type SandboxConfigJsonField = SandboxConfigFieldBase & {
    type: 'json';
    default?: unknown;
  };

  export type SandboxConfigField =
    | SandboxConfigStringField
    | SandboxConfigIntegerField
    | SandboxConfigBooleanField
    | SandboxConfigJsonField;

  export type SandboxConfig = {
    provider_type: string;
    config: Record<string, unknown>;
  };

  // Audit types
  export type AuditEvent = {
    event_id: string;
    time: string;
    seq: number;
    user_id: string;
    tenant_id: string;
    role: string;
    ip: string;
    user_agent: string;
    auth_via: string;
    category: string;
    operation: string;
    api_path: string;
    http_method: string;
    status_code: number;
    error: string;
    duration_ms: number;
    request_id: string;
    session_id: string;
    resource_kind: string;
    resource_id: string;
    detail: Record<string, unknown> | null;
    incomplete: boolean;
    prev_hash: string;
    hash: string;
  };

  export type AuditListParams = {
    from?: string;
    to?: string;
    user_id?: string;
    tenant_id?: string;
    category?: string;
    result?: string;
    keyword?: string;
    operation?: string;
    resource_kind?: string;
    resource_id?: string;
    page?: number;
    page_size?: number;
  };

  export type AuditChainStatus = {
    head_seq: number;
    head_hash: string;
    checked: number;
    whole: boolean;
    broken_seq: number;
    reason: string;
  };

  export type AuditArchive = {
    month: string;
    object_key: string;
    first_seq: number;
    last_seq: number;
    event_count: number;
    content_sha256: string;
    last_hash: string;
    archived_at: string;
  };

  // Model usage and quota types. A day is YYYY-MM-DD on the server's own
  // calendar; the usage report names the days it covers.
  export type ModelUsageGrouping =
    | 'day'
    | 'team'
    | 'user'
    | 'model'
    | 'provider'
    | 'type';

  export type ModelUsageTotals = {
    calls: number;
    succeeded_calls: number;
    /** Readings of a relay's result, which are requests to the provider and
     * no calls. */
    polls: number;
    prompt_tokens: number;
    completion_tokens: number;
    total_tokens: number;
    elapsed_ms: number;
  };

  /** The usage summed over one value of the report's grouping. */
  export type ModelUsageGroup = ModelUsageTotals & {
    day?: string;
    tenant_id?: string;
    user_id?: string;
    model_id?: string;
    model_name?: string;
    provider_name?: string;
    model_type?: string;
  };

  export type ModelUsageReport = {
    group_by: ModelUsageGrouping;
    from: string;
    to: string;
    rows: ModelUsageGroup[];
    total: ModelUsageTotals;
  };

  export type ModelUsageParams = {
    tenant_id?: string;
    user_id?: string;
    model_id?: string;
    from?: string;
    to?: string;
    group_by?: ModelUsageGrouping;
  };

  export type ModelQuotaPeriod = 'day' | 'month';

  export type ModelQuota = {
    id: string;
    /** Empty matches every team. */
    tenant_id: string;
    /** Empty matches the whole team. */
    user_id: string;
    /** Empty matches every model. */
    model_id: string;
    period: ModelQuotaPeriod;
    /** Zero means unlimited; at least one limit is above zero. */
    max_tokens: number;
    max_calls: number;
    update_date?: string;
    /**
     * What the quota's scope has used since its current period began, counted
     * as the quota check counts a call. Only a listed quota carries them.
     */
    used_tokens?: number;
    used_calls?: number;
    /**
     * When the quota's current period began, RFC 3339 on the server's
     * calendar. Null for a period the gateway cannot count.
     */
    period_start?: string | null;
  };

  /** What the set-quota call sends: the scope names the quota it replaces. */
  export type ModelQuotaInput = Omit<
    ModelQuota,
    'id' | 'update_date' | 'used_tokens' | 'used_calls' | 'period_start'
  >;
}
