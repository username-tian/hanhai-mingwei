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

import { ITenant } from '@/interfaces/database/user-setting';

// How a team is named to the user: by its owner, the way the team list names
// it, and by its id when the list does not carry it.
export const teamDisplayName = (
  team: Pick<ITenant, 'nickname' | 'email' | 'tenant_id'>,
) => team.nickname || team.email || team.tenant_id;
