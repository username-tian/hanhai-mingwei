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

import { history } from '@/utils/simple-history-util';
import axios from 'axios';

import message from '@/components/ui/message';
import { Authorization } from '@/constants/authorization';
import i18n from '@/locales/config';
import { Routes } from '@/routes';
import api from '@/utils/api';
import { adminStorage, getAdminSessionAuthorization } from '@/utils/authorization-util';
import { announceAdminConsoleRefused } from '@/utils/admin-console';
import { convertTheKeysOfTheObjectToSnake } from '@/utils/common-util';
import { parseAttachmentFilename } from '@/utils/file-util';
import { ResultCode, RetcodeMessage } from '@/utils/request';
import {
  adaptServiceDetail,
  adaptServiceList,
  GoServiceStatus,
} from './admin-service-adapter';

const request = axios.create({
  timeout: 300000,
});

request.interceptors.request.use((config) => {
  const data = convertTheKeysOfTheObjectToSnake(config.data);
  const params = convertTheKeysOfTheObjectToSnake(config.params) as any;

  const newConfig = { ...config, data, params };

  // @ts-ignore
  if (!newConfig.skipToken) {
    newConfig.headers.set(Authorization, getAdminSessionAuthorization());
  }

  return newConfig;
});

request.interceptors.response.use(
  (response) => {
    if (response.config.responseType === 'blob') {
      return response;
    }

    const { data } = response ?? {};

    if (data?.code === 100) {
      message.error(data?.message, { position: 'top-right' });
    } else if (data?.code === 401) {
      message.error(data?.message, {
        description: data?.message,
        position: 'top-right',
      });

      adminStorage.removeAll();
      history.push(Routes.Login);
      window.location.reload();
    } else if (data?.code && data.code !== 0) {
      message.error(`${i18n.t('message.hint')}: ${data?.code}`, {
        description: data?.message,
        position: 'top-right',
      });
    }

    return response;
  },
  (error) => {
    const { response } = error;
    const { data } = response ?? {};

    if (response?.status === 403) {
      announceAdminConsoleRefused();
    }

    if (error.message === 'Failed to fetch') {
      message.error({
        description: i18n.t('message.networkAnomalyDescription'),
        message: i18n.t('message.networkAnomaly'),
      });
    } else if (data?.code === 100) {
      message.error(data?.message);
    } else if (response?.status === 401 || data?.code === 401) {
      message.error({
        message: data?.message || response?.statusText,
        description:
          data?.message || RetcodeMessage[response?.status as ResultCode],
        duration: 3,
      });

      adminStorage.removeAll();
      history.push(Routes.Login);
      window.location.reload();
    } else if (data?.code && data.code !== 0) {
      message.error({
        message: `${i18n.t('message.hint')}: ${data?.code}`,
        description: data?.message,
        duration: 3,
      });
    } else if (response?.status) {
      message.error({
        message: `${i18n.t('message.requestError')} ${response.status}: ${response.config.url}`,
        description:
          RetcodeMessage[response.status as ResultCode] || response.statusText,
      });
    } else if (response?.status === 413 || response?.status === 504) {
      message.error(RetcodeMessage[response?.status as ResultCode]);
    }

    throw error;
  },
);

const {
  adminLogin,
  adminLogout,
  adminListUsers,
  adminCreateUser,
  adminGetUserDetails,
  adminUpdateUserStatus,
  adminUpdateUserPassword,
  adminDeleteUser,
  adminListUserDatasets,
  adminListUserAgents,

  adminListServices,
  adminShowServiceDetails,

  adminListRoles,
  adminListRolesWithPermission,
  adminCreateRole,
  adminDeleteRole,
  adminUpdateRoleDescription,
  adminGetRolePermissions,
  adminAssignRolePermissions,
  adminRevokeRolePermissions,

  adminGetUserPermissions,

  adminListResources,

  adminListWhitelist,
  adminCreateWhitelistEntry,
  adminUpdateWhitelistEntry,
  adminDeleteWhitelistEntry,
  adminImportWhitelist,

  adminGetSystemVersion,

  adminListAuditEvents,
  adminShowAuditEvent,
  adminAuditChainStatus,
  adminExportAuditEvents,
  adminListAuditArchives,

  adminListSandboxProviders,
  adminGetSandboxProviderSchema,
  adminGetSandboxConfig,
  adminSetSandboxConfig,
  adminTestSandboxConnection,

  adminModelUsage,
  adminModelQuotas,
  adminModelQuota,
} = api;

type ResponseData<D = NonNullable<unknown>> = {
  code: number;
  message: string;
  data: D;
};

export const login = (params: { email: string; password: string }) =>
  request.post<ResponseData<AdminService.LoginData>>(adminLogin, params);
export const logout = () => request.post<ResponseData<void>>(adminLogout);
export const listUsers = () =>
  request.get<ResponseData<AdminService.ListUsersItem[]>>(adminListUsers, {});

export const createUser = (
  email: string,
  password: string,
  nickname?: string,
) =>
  request.post<ResponseData<Record<string, unknown>>>(adminCreateUser, {
    username: email,
    password,
    nickname,
  });

export const grantSuperuser = (email: string) =>
  request.put<ResponseData<void>>(api.adminSetSuperuser(email));

export const revokeSuperuser = (email: string) =>
  request.delete<ResponseData<void>>(api.adminSetSuperuser(email));

export const getUserDetails = (email: string) =>
  request.get<ResponseData<[AdminService.UserDetail]>>(
    adminGetUserDetails(email),
  );
export const listUserDatasets = (email: string) =>
  request.get<ResponseData<AdminService.ListUserDatasetItem[]>>(
    adminListUserDatasets(email),
  );
export const listUserAgents = (email: string) =>
  request.get<ResponseData<AdminService.ListUserAgentItem[]>>(
    adminListUserAgents(email),
  );
export const updateUserStatus = (email: string, status: 'on' | 'off') =>
  request.put(adminUpdateUserStatus(email), { activate_status: status });
export const updateUserPassword = (email: string, password: string) =>
  request.put(adminUpdateUserPassword(email), { new_password: password });
export const deleteUser = (email: string) =>
  request.delete(adminDeleteUser(email));

export const listServices = async () => {
  const { data } =
    await request.get<ResponseData<GoServiceStatus[]>>(adminListServices);
  return data.code === 0 ? adaptServiceList(data.data) : [];
};
export const showServiceDetails = async (serviceId: number | string) => {
  const { data } = await request.get<ResponseData<GoServiceStatus>>(
    adminShowServiceDetails(encodeURIComponent(String(serviceId))),
  );
  return data.code === 0 ? adaptServiceDetail(data.data) : undefined;
};

export const createRole = (params: {
  roleName: string;
  description?: string;
}) =>
  request.post<ResponseData<AdminService.RoleDetail>>(adminCreateRole, params);
export const updateRoleDescription = (role: string, description: string) =>
  request.put<ResponseData<AdminService.RoleDetail>>(
    adminUpdateRoleDescription(role),
    { description },
  );
export const deleteRole = (role: string) =>
  request.delete<ResponseData<ResponseData<never>>>(adminDeleteRole(role));
export const listRoles = () =>
  request.get<
    ResponseData<{ roles: AdminService.ListRoleItem[]; total: number }>
  >(adminListRoles);
export const listRolesWithPermission = () =>
  request.get<
    ResponseData<{
      roles: AdminService.ListRoleItemWithPermission[];
      total: number;
    }>
  >(adminListRolesWithPermission);
export const getRolePermissions = (role: string) =>
  request.get<ResponseData<AdminService.RoleDetailWithPermission>>(
    adminGetRolePermissions(role),
  );
export const assignRolePermissions = (
  role: string,
  permissions: Partial<AdminService.AssignRolePermissionsInput>,
) =>
  request.post<ResponseData<never>>(adminAssignRolePermissions(role), {
    new_permissions: permissions,
  });
export const revokeRolePermissions = (
  role: string,
  permissions: Partial<AdminService.RevokeRolePermissionInput>,
) =>
  request.delete<ResponseData<never>>(adminRevokeRolePermissions(role), {
    data: { revoke_permissions: permissions },
  });

export const getUserPermissions = (username: string) =>
  request.get<ResponseData<AdminService.UserDetailWithPermission>>(
    adminGetUserPermissions(username),
  );
export const listResources = () =>
  request.get<ResponseData<AdminService.ResourceType>>(adminListResources);

export const listWhitelist = () =>
  request.get<
    ResponseData<{
      total: number;
      white_list: AdminService.ListWhitelistItem[];
    }>
  >(adminListWhitelist);

export const createWhitelistEntry = (email: string) =>
  request.post<ResponseData<never>>(adminCreateWhitelistEntry, { email });

export const updateWhitelistEntry = (id: number, email: string) =>
  request.put<ResponseData<never>>(adminUpdateWhitelistEntry(id), { email });

export const deleteWhitelistEntry = (email: string) =>
  request.delete<ResponseData<never>>(adminDeleteWhitelistEntry(email));

export const importWhitelistFromExcel = (file: File) => {
  const fd = new FormData();

  fd.append('file', file);

  return request.post<ResponseData<never>>(adminImportWhitelist, fd);
};

export const getSystemVersion = () =>
  request.get<ResponseData<{ version: string }>>(adminGetSystemVersion);

// Audit APIs
export const listAuditEvents = (params: AdminService.AuditListParams) =>
  request.get<
    ResponseData<{ items: AdminService.AuditEvent[]; total: number }>
  >(adminListAuditEvents, { params });

export const showAuditEvent = (seq: number | string) =>
  request.get<ResponseData<AdminService.AuditEvent>>(adminShowAuditEvent(seq));

export const getAuditChainStatus = () =>
  request.get<ResponseData<AdminService.AuditChainStatus>>(
    adminAuditChainStatus,
  );

// The export is a raw attachment stream, so the response interceptor hands
// back the whole axios response and the filename comes from the headers.
export const exportAuditEvents = async (
  params: AdminService.AuditListParams,
) => {
  const { data, headers } = await request.get<Blob>(adminExportAuditEvents, {
    params,
    responseType: 'blob',
  });
  return {
    blob: data,
    filename: parseAttachmentFilename(
      headers?.['content-disposition'],
      'audit-events.jsonl',
    ),
  };
};

export const listAuditArchives = () =>
  request.get<
    ResponseData<{ items: AdminService.AuditArchive[]; total: number }>
  >(adminListAuditArchives);

// Sandbox settings APIs
export const listSandboxProviders = () =>
  request.get<ResponseData<AdminService.SandboxProvider[]>>(
    adminListSandboxProviders,
  );

export const getSandboxProviderSchema = (providerId: string) =>
  request.get<ResponseData<Record<string, AdminService.SandboxConfigField>>>(
    adminGetSandboxProviderSchema(providerId),
  );

export const getSandboxConfig = (providerType?: string) =>
  request.get<ResponseData<AdminService.SandboxConfig>>(adminGetSandboxConfig, {
    params: { provider_type: providerType },
  });

export const setSandboxConfig = (params: {
  providerType: string;
  config: Record<string, unknown>;
}) =>
  request.post<ResponseData<AdminService.SandboxConfig>>(
    adminSetSandboxConfig,
    {
      provider_type: params.providerType,
      config: params.config,
    },
  );

export const testSandboxConnection = (params: {
  providerType: string;
  config: Record<string, unknown>;
}) =>
  request.post<
    ResponseData<{
      success: boolean;
      message: string;
      details?: {
        exit_code: number;
        execution_time: number;
        stdout: string;
        stderr: string;
      };
    }>
  >(adminTestSandboxConnection, {
    provider_type: params.providerType,
    config: params.config,
  });

// Model usage and quota APIs. A quota is told by the scope it names, so the
// set call replaces the one already on that scope and carries no id.
export const showModelUsage = (params: AdminService.ModelUsageParams) =>
  request.get<ResponseData<AdminService.ModelUsageReport>>(adminModelUsage, {
    params,
  });

export const listModelQuotas = () =>
  request.get<
    ResponseData<{ items: AdminService.ModelQuota[]; total: number }>
  >(adminModelQuotas);

export const setModelQuota = (quota: AdminService.ModelQuotaInput) =>
  request.put<ResponseData<AdminService.ModelQuota>>(adminModelQuotas, quota);

export const deleteModelQuota = (id: string) =>
  request.delete<ResponseData<void>>(adminModelQuota(encodeURIComponent(id)));

type AdminModelScope = { id: string; name: string | null };
type AdminProviderOption = { name: string };
type AdminProviderInstance = {
  id: string;
  instance_name: string;
  status?: string;
};

const adminModelConfigUrl = api.adminModelConfiguration;
const teamModelConfigUrl = '/api/v1/models/configuration';

async function unwrapAdminModel<T>(result: Promise<{ data: ResponseData<T> }>) {
  let kind = 'load';
  try {
    const { data } = await result;
    if (data?.code === 0) return data.data;
    const issue = (data?.data as { issue?: unknown } | undefined)?.issue;
    if (typeof issue === 'string' && /^[a-z-]{1,32}$/.test(issue)) kind = issue;
    if (data?.code === 401 || data?.code === 403) kind = 'forbidden';
  } catch (error) {
    const isAxios = axios.isAxiosError(error);
    const status = isAxios ? error.response?.status : undefined;
    if (status === 401 || status === 403) kind = 'forbidden';
    if (status === 409) kind = 'stale-workspace';
    // No response at all: dropped connection or timeout, not an HTTP error or a cancellation.
    if (
      isAxios &&
      !error.response &&
      (error.request != null || ['ERR_NETWORK', 'ECONNABORTED', 'ETIMEDOUT'].includes(error.code ?? '')) &&
      error.code !== 'ERR_CANCELED' &&
      !axios.isCancel(error)
    ) {
      kind = 'network';
    }
    // Do not retain an Axios error that may include credentials in request config.
  }
  throw Object.assign(new Error('Model configuration request failed'), { kind });
}

export const getAdminModelScope = () =>
  unwrapAdminModel(request.get<ResponseData<AdminModelScope>>(adminModelConfigUrl + '/scope'));

export const listAdminModelProviders = (available = false) =>
  unwrapAdminModel(request.get<ResponseData<AdminProviderOption[]>>(adminModelConfigUrl + '/providers', {
    params: available ? { available: true } : undefined,
  }));

const adminModelInstancesUrl = (provider: string) =>
  adminModelConfigUrl + '/providers/' + encodeURIComponent(provider) + '/instances';

export const listAdminModelInstances = (provider: string) =>
  unwrapAdminModel(request.get<ResponseData<AdminProviderInstance[]>>(adminModelInstancesUrl(provider)));

export const addAdminModelProvider = (workspace: string, provider: string) =>
  unwrapAdminModel(request.put<ResponseData<void>>(adminModelConfigUrl + '/providers', { provider_name: provider }, {
    headers: { 'X-Expected-Model-Workspace': workspace },
  }));

export const createAdminModelInstance = (
  workspace: string,
  provider: string,
  data: { instance_name: string; base_url?: string; api_key?: string },
) => unwrapAdminModel(request.post<ResponseData<void>>(adminModelInstancesUrl(provider) + '/credentials', data, {
  headers: { 'X-Expected-Model-Workspace': workspace },
}));

export interface AdminCustomModel {
  id: string;
  model_name: string;
  /** 'chat' or 'embedding'; absent from an older answer. */
  model_type?: string;
  base_url: string;
  has_api_key: boolean;
  editable: boolean;
  is_default?: boolean;
  verified?: boolean;
}

export const listAdminCustomModels = () =>
  unwrapAdminModel(
    request.get<ResponseData<AdminCustomModel[]>>(adminModelConfigUrl + '/models'),
  );

export async function saveAdminCustomModel(
  workspace: string,
  id: string | null,
  data: { base_url: string; api_key?: string; model_name: string },
  base = adminModelConfigUrl,
) {
  const suffix = id ? '/' + encodeURIComponent(id) + '/credentials' : '/credentials';
  const url = base + '/models' + suffix;
  const headers = { 'X-Expected-Model-Workspace': workspace };
  const result = id
    ? request.put<ResponseData<AdminCustomModel>>(url, data, { headers })
    : request.post<ResponseData<AdminCustomModel>>(url, data, { headers });
  return unwrapAdminModel(result);
}

export const teamModelApi = {
  scope: () => unwrapAdminModel(request.get<ResponseData<AdminModelScope>>(teamModelConfigUrl + '/scope')),
  list: () => unwrapAdminModel(request.get<ResponseData<AdminCustomModel[]>>(teamModelConfigUrl + '/models')),
  save: (workspace: string, id: string | null, draft: Parameters<typeof saveAdminCustomModel>[2]) =>
    saveAdminCustomModel(workspace, id, draft, teamModelConfigUrl),
};

export function selectTeamChatModel(workspace: string, id: string, team: boolean) {
  const base = team ? teamModelConfigUrl : adminModelConfigUrl;
  return unwrapAdminModel(request.put<ResponseData<boolean>>(
    base + '/models/' + encodeURIComponent(id) + '/default', {},
    { headers: { 'X-Expected-Model-Workspace': workspace } },
  ));
}
