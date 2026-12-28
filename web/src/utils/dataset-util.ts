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

import { DocumentParserType } from '@/constants/knowledge';
import { hasEditPermission } from '@/ee/utils/permission-util';
import { IDataset } from '@/interfaces/database/dataset';
import {
  isContentFrozen,
  PublicationStatusSource,
  resolvePublicationState,
} from './sharing';

// Keep in sync with internal/permission/types.go. A content grant does
// not authorize changing dataset settings or sharing the dataset.
const write = 2;
const manage = 4;
const owner = 8;

export function canManageDataset(mask = 0) {
  return Number.isInteger(mask) && mask > 0 && (mask & (manage | owner)) !== 0;
}

export function isKnowledgeGraphParser(parserId: DocumentParserType) {
  return parserId === DocumentParserType.KnowledgeGraph;
}

export function isNaiveParser(parserId: DocumentParserType) {
  return parserId === DocumentParserType.Naive;
}

/**
 * Dataset ids are 32-char hex strings (uuid with dashes stripped, on both
 * the Python and Go backends). Anything else found in a `dataset_ids` list
 * is a variable reference (e.g. `begin@x`, `sys.query`, `node@output`) that
 * no dataset endpoint can resolve.
 */
export function isDatasetId(value: string) {
  return /^[0-9a-f]{32}$/i.test(value);
}

/**
 * Whether a new document may be put in the dataset: the user may edit it, and
 * nobody may change its content while a review or a publication is in force.
 */
export function isDatasetWritable(
  dataset: Pick<IDataset, 'operator_permission'> & PublicationStatusSource,
) {
  return (
    Number.isInteger(dataset.operator_permission) &&
    dataset.operator_permission > 0 &&
    (dataset.operator_permission & (write | manage | owner)) !== 0 &&
    hasEditPermission(dataset.operator_permission) &&
    !isContentFrozen(resolvePublicationState(dataset))
  );
}
