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

import { IResourceAccessReview } from '@/interfaces/database/sharing';

// Lives outside the spec file because that file calls `jest.mock`, which in
// this repo routes it through a transform that rejects type annotations. The
// name starts with "mock" so the jest.mock factory may reference it.
export const mockReviewState: {
  review: IResourceAccessReview | undefined;
  error: boolean;
  refetch: jest.Mock;
} = {
  review: {
    kind: 'dataset',
    id: 'kb-1',
    title: 'Quarterly reports',
    publication: null,
    grants: [],
    manager: true,
    my_access: { source: 'owner', operations: [] },
  },
  error: false,
  refetch: jest.fn(),
};
