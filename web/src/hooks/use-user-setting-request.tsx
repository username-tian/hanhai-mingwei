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
import { TenantRole } from '@/ee/constants/team';
import { ResponseGetType } from '@/interfaces/database/base';
import { IToken } from '@/interfaces/database/chat';
import { ILangfuseConfig } from '@/interfaces/database/system';
import {
  ITenant,
  ITenantUser,
  IUserInfo,
} from '@/interfaces/database/user-setting';
import { ISetLangfuseConfigRequestBody } from '@/interfaces/request/system';
import { DEFAULT_LANGUAGE_CODE, supportedLanguages } from '@/locales/config';
import kbService from '@/services/knowledge-service';
import userService, {
  addTenantUser,
  agreeTenant,
  createTenant,
  deleteTenantUser,
  listTenant,
  listTenantUser,
} from '@/services/user-service';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useMemo } from 'react';
import { useTranslation } from 'react-i18next';

export const enum UserSettingApiAction {
  UserInfo = 'userInfo',
  TenantInfo = 'tenantInfo',
  SaveSetting = 'saveSetting',
  FetchManualSystemTokenList = 'fetchManualSystemTokenList',
  FetchSystemTokenList = 'fetchSystemTokenList',
  RemoveSystemToken = 'removeSystemToken',
  CreateSystemToken = 'createSystemToken',
  ListTenantUser = 'listTenantUser',
  AddTenantUser = 'addTenantUser',
  DeleteTenantUser = 'deleteTenantUser',
  ListTenant = 'listTenant',
  CreateTenant = 'createTenant',
  AgreeTenant = 'agreeTenant',
  SetLangfuseConfig = 'setLangfuseConfig',
  DeleteLangfuseConfig = 'deleteLangfuseConfig',
  ListPipelines = 'listPipelines',
  FetchLangfuseConfig = 'fetchLangfuseConfig',
}

export const UserSettingKeys = {
  userInfo: () => [UserSettingApiAction.UserInfo] as const,
  tenantInfo: () => [UserSettingApiAction.TenantInfo] as const,
  tenants: (tenantId?: string) =>
    [UserSettingApiAction.ListTenant, tenantId] as const,
  // Every list of the user's teams, whichever team it is read in.
  tenantLists: () => [UserSettingApiAction.ListTenant] as const,
};

export const useFetchUserInfo = (
  enabled = true,
): ResponseGetType<IUserInfo> => {
  const { data, isFetching: loading } = useQuery({
    queryKey: UserSettingKeys.userInfo(),
    initialData: {},
    gcTime: 0,
    enabled,
    // The team role and the administrator flag come from here, and both can
    // be changed while the page stays open.
    refetchOnWindowFocus: true,
    queryFn: async () => {
      const { data } = await userService.userInfo();

      if (data.code === 0) {
        const targetLng =
          supportedLanguages.find((lang) => lang.code === data.data.language)
            ?.code ?? DEFAULT_LANGUAGE_CODE;

        return Object.assign({}, data.data, {
          language: targetLng,
        });
      }

      return data.data ?? {};
    },
  });

  return { data, loading };
};

/**
 * @param enabled Set to `false` where the tenant endpoint is not part of the
 *   page's contract (e.g. the admin gateway, which serves every tenant and
 *   has no `/users/me/models`). Defaults to `true`, so existing callers are
 *   unchanged.
 */
export const useFetchTenantData = (enabled: boolean = true) => {
  const {
    data,
    isFetching: loading,
    isFetched,
    isError,
    refetch,
  } = useQuery({
    queryKey: UserSettingKeys.tenantInfo(),
    initialData: {},
    gcTime: 0,
    enabled,
    refetchOnWindowFocus: true,
    queryFn: async () => {
      const { data: res } = await userService.getTenantInfo();
      if (res.code === 0) {
        return res.data ?? {};
      }

      return res ?? {};
    },
  });
  return { data, loading, isFetched, isError, refetch };
};

export const useFetchTenantInfo = useFetchTenantData;

export const useSelectParserList = (): Array<{
  value: string;
  label: string;
}> => {
  const { t } = useTranslation();

  // Fetch the pipeline catalog dynamically.
  const { data: pipelineListData } = useQuery({
    queryKey: [UserSettingApiAction.ListPipelines],
    queryFn: async () => {
      const { data } = await kbService.listPipelines();
      return data;
    },
    staleTime: Infinity,
  });
  const defaultParsers = useMemo(
    () => [
      { value: 'naive', label: t('knowledgeConfiguration.parserLabel.naive') },
      { value: 'qa', label: t('knowledgeConfiguration.parserLabel.qa') },
      {
        value: 'resume',
        label: t('knowledgeConfiguration.parserLabel.resume'),
      },
      {
        value: 'manual',
        label: t('knowledgeConfiguration.parserLabel.manual'),
      },
      { value: 'table', label: t('knowledgeConfiguration.parserLabel.table') },
      { value: 'paper', label: t('knowledgeConfiguration.parserLabel.paper') },
      { value: 'book', label: t('knowledgeConfiguration.parserLabel.book') },
      { value: 'laws', label: t('knowledgeConfiguration.parserLabel.laws') },
      {
        value: 'presentation',
        label: t('knowledgeConfiguration.parserLabel.presentation'),
      },
      {
        value: 'picture',
        label: t('knowledgeConfiguration.parserLabel.picture'),
      },
      { value: 'one', label: t('knowledgeConfiguration.parserLabel.one') },
      { value: 'audio', label: t('knowledgeConfiguration.parserLabel.audio') },
      { value: 'email', label: t('knowledgeConfiguration.parserLabel.email') },
      { value: 'tag', label: t('knowledgeConfiguration.parserLabel.tag') },
    ],
    [t],
  );

  const parserList = useMemo(() => {
    // Prefer the dynamic pipeline catalog from the API.
    // GET /api/v1/pipelines?type=builtin responds with
    // { code, data: { canvas: [{ id, title, description, filename }], total } }.
    const pipelineList: Array<{
      id: string;
      title: string;
      description?: string;
      filename?: string;
    }> = pipelineListData?.data?.canvas ?? [];
    if (pipelineList.length > 0) {
      const labelFromAPI = (parserId: string, title: string) => {
        const key = `knowledgeConfiguration.parserLabel.${parserId}`;
        const translated = t(key);
        return translated !== key ? translated : title;
      };
      return pipelineList.map((item) => ({
        value: item.id,
        label: labelFromAPI(item.id, item.title),
      }));
    }

    // Fallback: the hardcoded default parsers.
    return defaultParsers;
  }, [defaultParsers, pipelineListData, t]);

  return parserList;
};

export const useSaveSetting = (silent = false) => {
  const queryClient = useQueryClient();
  const { t } = useTranslation();
  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [UserSettingApiAction.SaveSetting],
    mutationFn: async (
      userInfo: { new_password: string } | Partial<IUserInfo>,
    ) => {
      const { data } = await userService.setting(userInfo);
      if (data.code === 0) {
        if (!silent) {
          message.success(t('message.modified'));
        }
        queryClient.invalidateQueries({ queryKey: ['userInfo'] });
      }
      return data?.code;
    },
  });

  return { data, loading, saveSetting: mutateAsync };
};

export const useFetchManualSystemTokenList = () => {
  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [UserSettingApiAction.FetchManualSystemTokenList],
    mutationFn: async () => {
      const { data } = await userService.listToken();

      return data?.data ?? [];
    },
  });

  return { data, loading, fetchSystemTokenList: mutateAsync };
};

export const useFetchSystemTokenList = () => {
  const {
    data,
    isFetching: loading,
    refetch,
  } = useQuery<IToken[]>({
    queryKey: [UserSettingApiAction.FetchSystemTokenList],
    initialData: [],
    gcTime: 0,
    queryFn: async () => {
      const { data } = await userService.listToken();

      return data?.data ?? [];
    },
  });

  return { data, loading, refetch };
};

export const useRemoveSystemToken = () => {
  const queryClient = useQueryClient();
  const { t } = useTranslation();

  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [UserSettingApiAction.RemoveSystemToken],
    mutationFn: async (token: string) => {
      const { data } = await userService.removeToken({}, token);
      if (data.code === 0) {
        message.success(t('message.deleted'));
        queryClient.invalidateQueries({
          queryKey: [UserSettingApiAction.FetchSystemTokenList],
        });
      }
      return data?.code;
    },
  });

  return { data, loading, removeToken: mutateAsync };
};

export const useCreateSystemToken = () => {
  const queryClient = useQueryClient();

  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [UserSettingApiAction.CreateSystemToken],
    mutationFn: async (params: Record<string, any>) => {
      const { data } = await userService.createToken(params);
      if (data.code === 0) {
        queryClient.invalidateQueries({
          queryKey: [UserSettingApiAction.FetchSystemTokenList],
        });
      }
      return data?.data ?? [];
    },
  });

  return { data, loading, createToken: mutateAsync };
};

export const useListTenantUser = (
  tenantId: string,
  excludePendingInvitations = false,
) => {
  const {
    data,
    isFetching: loading,
    refetch,
  } = useQuery<ITenantUser[]>({
    queryKey: [UserSettingApiAction.ListTenantUser, tenantId],
    initialData: [],
    gcTime: 0,
    enabled: !!tenantId,
    select: (data) =>
      excludePendingInvitations
        ? data.filter((x) => x.role !== TenantRole.Invite)
        : data,
    queryFn: async () => {
      const { data } = await listTenantUser(tenantId);

      return data?.data ?? [];
    },
  });

  return { data, loading, refetch };
};

export const useAddTenantUser = () => {
  const { data: tenantInfo } = useFetchTenantInfo();
  const queryClient = useQueryClient();
  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [UserSettingApiAction.AddTenantUser],
    mutationFn: async (email: string) => {
      const { data } = await addTenantUser(tenantInfo.tenant_id, email);
      if (data.code === 0) {
        queryClient.invalidateQueries({
          queryKey: [UserSettingApiAction.ListTenantUser],
        });
      }
      return data?.code;
    },
  });

  return { data, loading, addTenantUser: mutateAsync };
};

export const useDeleteTenantUser = () => {
  const { data: tenantInfo } = useFetchTenantInfo();
  const queryClient = useQueryClient();
  const { t } = useTranslation();

  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [UserSettingApiAction.DeleteTenantUser],
    mutationFn: async ({
      userId,
      tenantId,
    }: {
      userId: string;
      tenantId?: string;
    }) => {
      const { data } = await deleteTenantUser({
        tenantId: tenantId ?? tenantInfo.tenant_id,
        userId,
      });
      if (data.code === 0) {
        message.success(t('message.deleted'));
        // Refresh the member table; the tenant list also changes when the
        // deleted user is the current user quitting a team.
        queryClient.invalidateQueries({
          queryKey: [UserSettingApiAction.ListTenantUser],
        });
        queryClient.invalidateQueries({
          queryKey: [UserSettingApiAction.ListTenant],
        });
      }
      return data?.code;
    },
  });

  return { data, loading, deleteTenantUser: mutateAsync };
};

export const useListTenant = () => {
  // Memberships belong to the signed-in user. Loading the team's model
  // settings must not be a prerequisite for switching out of it.
  const { data: user } = useFetchUserInfo();
  const { data: tenantInfo } = useFetchTenantInfo();
  const tenantId = tenantInfo.tenant_id;
  const {
    data,
    isFetching: loading,
    refetch,
    isError,
  } = useQuery<ITenant[]>({
    queryKey: [...UserSettingKeys.tenants(tenantId), user.id],
    initialData: [],
    gcTime: 0,
    enabled: !!user.id,
    // The list carries the caller's role in the active team.
    refetchOnWindowFocus: true,
    queryFn: async () => {
      const { data } = await listTenant();

      if (data?.code !== 0 || !Array.isArray(data.data))
        throw new Error('Team list unavailable');
      return data.data;
    },
  });

  return { data, loading, refetch, isError };
};

export const useAgreeTenant = () => {
  const queryClient = useQueryClient();
  const { t } = useTranslation();

  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [UserSettingApiAction.AgreeTenant],
    mutationFn: async (tenantId: string) => {
      const { data } = await agreeTenant(tenantId);
      if (data.code === 0) {
        message.success(t('message.operated'));
        queryClient.invalidateQueries({
          queryKey: [UserSettingApiAction.ListTenant],
        });
      }
      return data?.code;
    },
  });

  return { data, loading, agreeTenant: mutateAsync };
};

// What making a team came to. Where the server was not reached (answered is
// false) nobody knows whether the team was made: the lists are read again, and
// the form is not sent a second time before they are.
export type MadeTeam =
  | { made: true; team: ITenant }
  | { made: false; answered: boolean };

// The code the request layer answers with when the server was not reached.
const NoAnswerCode = 1999;

// Makes a team the caller owns next to the one every user has. The team shows
// in the lists at once, whichever team they are read in.
export const useCreateTenant = () => {
  const queryClient = useQueryClient();
  const { t } = useTranslation();

  const { isPending: loading, mutateAsync } = useMutation({
    mutationKey: [UserSettingApiAction.CreateTenant],
    mutationFn: async (name: string): Promise<MadeTeam> => {
      const { data } = await createTenant(name);
      if (data?.code === 0 && data.data?.tenant_id) {
        message.success(t('message.created'));
        queryClient.invalidateQueries({
          queryKey: UserSettingKeys.tenantLists(),
        });
        return { made: true, team: data.data };
      }
      const answered = data?.code !== undefined && data.code !== NoAnswerCode;
      if (!answered) {
        // The team may have been made all the same: the lists say so.
        message.error(t('setting.createTeamUnanswered'));
        queryClient.invalidateQueries({
          queryKey: UserSettingKeys.tenantLists(),
        });
      }
      return { made: false, answered };
    },
  });

  return { loading, createTenant: mutateAsync };
};

export const useSetLangfuseConfig = () => {
  const { t } = useTranslation();
  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [UserSettingApiAction.SetLangfuseConfig],
    mutationFn: async (params: ISetLangfuseConfigRequestBody) => {
      const { data } = await userService.setLangfuseConfig(params);
      if (data.code === 0) {
        message.success(t('message.operated'));
      }
      return data?.code;
    },
  });

  return { data, loading, setLangfuseConfig: mutateAsync };
};

export const useDeleteLangfuseConfig = () => {
  const { t } = useTranslation();
  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [UserSettingApiAction.DeleteLangfuseConfig],
    mutationFn: async () => {
      const { data } = await userService.deleteLangfuseConfig();
      if (data.code === 0) {
        message.success(t('message.deleted'));
      }
      return data?.code;
    },
  });

  return { data, loading, deleteLangfuseConfig: mutateAsync };
};

export const useFetchLangfuseConfig = () => {
  const { data, isFetching: loading } = useQuery<ILangfuseConfig>({
    queryKey: [UserSettingApiAction.FetchLangfuseConfig],
    gcTime: 0,
    queryFn: async () => {
      const { data } = await userService.getLangfuseConfig();

      return data?.data;
    },
  });

  return { data, loading };
};
