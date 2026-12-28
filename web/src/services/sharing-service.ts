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

import api from '@/utils/api';
import request from '@/utils/next-request';

const sharingService = {
  getResourceAccess: (params: { kind: string; resourceId: string }) =>
    request.get(api.resourceAccess(params.kind, params.resourceId)),
  setGrant: (params: {
    kind: string;
    resourceId: string;
    granteeType: string;
    granteeId: string;
    permission: string;
  }) =>
    request.put(
      api.resourceGrant(
        params.kind,
        params.resourceId,
        params.granteeType,
        params.granteeId,
      ),
      { data: { permission: params.permission } },
    ),
  removeGrant: (params: {
    kind: string;
    resourceId: string;
    granteeType: string;
    granteeId: string;
  }) =>
    request.delete(
      api.resourceGrant(
        params.kind,
        params.resourceId,
        params.granteeType,
        params.granteeId,
      ),
    ),
  applyPublication: (params: {
    kind: string;
    resourceId: string;
    scope: string;
    comment: string;
  }) =>
    request.post(api.resourcePublication(params.kind, params.resourceId), {
      data: { scope: params.scope, comment: params.comment },
    }),
  withdrawPublication: (params: { kind: string; resourceId: string }) =>
    request.delete(api.resourcePublication(params.kind, params.resourceId)),
  // P0-3: 移交负责人——仅资源所属团队的具名协作者可接手
  transferDataset: (params: {
    kind: string;
    resourceId: string;
    userId: string;
  }) =>
    request.post(
      api.datasetTransfer(params.kind, params.resourceId, params.userId),
    ),
  // 工单 F01: 受限协作者候选查询（负责人无须团队管理权限）
  listEligibleEditors: (params: { kind: string; resourceId: string; q?: string }) =>
    request.get(api.eligibleEditors(params.kind, params.resourceId), { params: { q: params.q ?? '' } }),

  listApplicationsToReview: (params: { scope?: string }) =>
    request.get(api.applicationsToReview, { params }),
  listMyApplications: () => request.get(api.myApplications),
  reviewApplication: (params: {
    applicationId: string;
    approve: boolean;
    comment: string;
  }) =>
    request.post(api.reviewApplication(params.applicationId), {
      data: { approve: params.approve, comment: params.comment },
    }),
  getModuleAccess: (tenantId: string) =>
    request.get(api.getTenantModuleAccess(tenantId)),
  setModuleAccess: (tenantId: string, rules: Record<string, string[]>) =>
    request.put(api.setTenantModuleAccess(tenantId), { data: { rules } }),
};

export default sharingService;
