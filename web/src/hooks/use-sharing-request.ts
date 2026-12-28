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

import {
  IResourceAccessReview,
  ISharingApplicationPage,
  ResourceListQueryAction,
} from '@/interfaces/database/sharing';
import sharingService from '@/services/sharing-service';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';

export const SharingKeys = {
  resource: (kind: string, resourceId: string) =>
    ['sharing', 'resource', kind, resourceId] as const,
  applicationsToReview: (scope?: string) =>
    ['sharing', 'applications-to-review', scope ?? ''] as const,
  myApplications: () => ['sharing', 'my-applications'] as const,
};

type SharingBody<T> = { code?: number; data?: T; message?: string };
type SharingResponse<T> = { data?: SharingBody<T> };

// Non-zero codes are surfaced by the request layer's global notification;
// callers still read `code` to decide whether to follow up.
function readBody<T>(response: SharingResponse<T>): SharingBody<T> {
  return response.data ?? {};
}

function readData<T>(response: SharingResponse<T>): T {
  const body = readBody(response);
  if (body.code !== 0) {
    // Throwing keeps an error payload out of the cache; the notification has
    // already told the user what went wrong.
    throw new Error(body.message);
  }
  return body.data as T;
}

export type GrantParams = {
  kind: string;
  resourceId: string;
  granteeType: string;
  granteeId: string;
  permission: string;
};

export type PublicationMutationParams = {
  kind: string;
  resourceId: string;
};

// A status change is visible from four places: the resource's own review, the
// applicant's "my requests" list, the reviewers' inbox and the resource list.
async function invalidatePublicationState(
  queryClient: ReturnType<typeof useQueryClient>,
  { kind, resourceId }: PublicationMutationParams,
) {
  await Promise.all([
    queryClient.invalidateQueries({
      queryKey: SharingKeys.resource(kind, resourceId),
    }),
    queryClient.invalidateQueries({ queryKey: SharingKeys.myApplications() }),
    queryClient.invalidateQueries({
      queryKey: SharingKeys.applicationsToReview(),
    }),
    queryClient.invalidateQueries({
      queryKey: [ResourceListQueryAction[kind] ?? kind],
    }),
  ]);
}

export const useResourceAccess = (
  kind: string,
  resourceId: string,
  enabled = true,
) =>
  useQuery<IResourceAccessReview>({
    queryKey: SharingKeys.resource(kind, resourceId),
    enabled: enabled && !!resourceId,
    gcTime: 0,
    queryFn: async () =>
      readData(await sharingService.getResourceAccess({ kind, resourceId })),
  });

export const useSetGrant = () => {
  const queryClient = useQueryClient();
  const { isPending: loading, mutateAsync } = useMutation({
    mutationFn: async (params: GrantParams) => {
      const body = readBody(await sharingService.setGrant(params));
      if (body.code === 0 && body.data) {
        queryClient.setQueryData(
          SharingKeys.resource(params.kind, params.resourceId),
          body.data,
        );
      }
      return body;
    },
  });
  return { setGrant: mutateAsync, loading };
};

export const useRemoveGrant = () => {
  const queryClient = useQueryClient();
  const { isPending: loading, mutateAsync } = useMutation({
    mutationFn: async (params: Omit<GrantParams, 'permission'>) => {
      const body = readBody(await sharingService.removeGrant(params));
      if (body.code === 0 && body.data) {
        queryClient.setQueryData(
          SharingKeys.resource(params.kind, params.resourceId),
          body.data,
        );
      }
      return body;
    },
  });
  return { removeGrant: mutateAsync, loading };
};

export const useApplyPublication = () => {
  const queryClient = useQueryClient();
  const { isPending: loading, mutateAsync } = useMutation({
    mutationFn: async (
      params: PublicationMutationParams & { scope: string; comment: string },
    ) => {
      const body = readBody(await sharingService.applyPublication(params));
      if (body.code === 0) {
        await invalidatePublicationState(queryClient, params);
      }
      return body;
    },
  });
  return { applyPublication: mutateAsync, loading };
};

// P0-3: 移交负责人。成功后共享面板与列表都要刷新。
// 工单 F01: 受限协作者候选（负责人无须团队管理权限即可查询）。
export const useEligibleEditors = (
  resourceId: string | undefined,
  teamId: string | undefined,
  userId: string | undefined,
  q: string,
) =>
  useQuery({
    queryKey: ['eligibleEditors', teamId, userId, resourceId, q],
    enabled: !!resourceId && !!userId && !!teamId,
    gcTime: 0,
    retry: false,
    queryFn: async () =>
      readData<{
        items: { user_id: string; display_name: string; contact?: string }[];
      }>(
        await sharingService.listEligibleEditors({
          kind: 'dataset',
          resourceId: resourceId ?? '',
          q,
        }),
      ),
  });

export const useTransferDataset = () => {
  const queryClient = useQueryClient();
  const { isPending: loading, mutateAsync } = useMutation({
    mutationFn: async (params: {
      kind: string;
      resourceId: string;
      userId: string;
    }) => {
      const body = readBody(await sharingService.transferDataset(params));
      if (body.code === 0) {
        queryClient.removeQueries({
          queryKey: SharingKeys.resource(params.kind, params.resourceId),
        });
        await queryClient.invalidateQueries({
          queryKey: [ResourceListQueryAction[params.kind] ?? params.kind],
        });
      }
      return body;
    },
  });
  return { transferDataset: mutateAsync, loading };
};

export const useWithdrawPublication = () => {
  const queryClient = useQueryClient();
  const { isPending: loading, mutateAsync } = useMutation({
    mutationFn: async (params: PublicationMutationParams) => {
      const body = readBody(await sharingService.withdrawPublication(params));
      if (body.code === 0) {
        await invalidatePublicationState(queryClient, params);
      }
      return body;
    },
  });
  return { withdrawPublication: mutateAsync, loading };
};

export const useApplicationsToReview = (scope?: string) =>
  useQuery<ISharingApplicationPage>({
    queryKey: SharingKeys.applicationsToReview(scope),
    gcTime: 0,
    queryFn: async () =>
      readData(await sharingService.listApplicationsToReview({ scope })),
  });

export const useMyApplications = () =>
  useQuery<ISharingApplicationPage>({
    queryKey: SharingKeys.myApplications(),
    gcTime: 0,
    queryFn: async () => readData(await sharingService.listMyApplications()),
  });

export const useReviewApplication = () => {
  const queryClient = useQueryClient();
  const { isPending: loading, mutateAsync } = useMutation({
    mutationFn: async (params: {
      applicationId: string;
      approve: boolean;
      comment: string;
      resourceKind: string;
      resourceId: string;
    }) => {
      const body = readBody(
        await sharingService.reviewApplication({
          applicationId: params.applicationId,
          approve: params.approve,
          comment: params.comment,
        }),
      );
      if (body.code === 0) {
        await invalidatePublicationState(queryClient, {
          kind: params.resourceKind,
          resourceId: params.resourceId,
        });
      }
      return body;
    },
  });
  return { reviewApplication: mutateAsync, loading };
};
