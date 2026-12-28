//
// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//

package dataset

import (
	"context"
	"errors"

	"hanhai-mingwei/internal/permission"
	"hanhai-mingwei/internal/service/sharing"

	"gorm.io/gorm"
)

// errPublicationRequired answers a request to flag a dataset as team-visible
// directly. Reaching the team is a publication, and a publication is approved.
var errPublicationRequired = errors.New("a dataset is created private; to make it visible to the team, apply to publish it")

// publicationAudience returns, for each listed dataset, the visibility its
// publication record gives it and that record's status. A dataset without a
// record keeps the visibility of its own row.
func publicationAudience(ctx context.Context, db *gorm.DB, datasetIDs []string) (map[string]string, map[string]string, error) {
	statuses, err := sharing.PublicationStatuses(ctx, db, permission.ResourceKindDataset, datasetIDs)
	if err != nil {
		return nil, nil, err
	}
	audience := make(map[string]string, len(statuses))
	for datasetID, status := range statuses {
		// Pending, withdrawn and rejected are private, whatever the row says.
		audience[datasetID] = sharing.AudienceOf(status)
	}
	return audience, statuses, nil
}
