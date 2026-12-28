//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

package sharing

import (
	"context"
	"errors"
	"testing"

	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/permission"
)

// TestReviewNamesTheTeamOfTheResource verifies that the access review tells
// which team a resource belongs to. Sharing works by that team, not by the
// team the caller happens to be working in.
func TestReviewNamesTheTeamOfTheResource(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	review, err := f.service.Review(as(ctx, "creator-1"), "dataset", "kb")
	if err != nil {
		t.Fatalf("review as the creator: %v", err)
	}
	if review.TenantID != "tenant-1" {
		t.Fatalf("the review names team %q, want tenant-1", review.TenantID)
	}

	// P0-2: 历史旧 global 行不能再批准，也不能再用新增 global 构造历史。
	// 预置一条历史 pending_global 行：批准被拒，退回后数据集回到私有。
	legacy := entity.ResourcePublication{
		ResourceKind: "dataset", ResourceID: "kb", TenantID: "tenant-1",
		Scope:     entity.PublicationScopeGlobal,
		Status:    entity.PublicationPendingGlobal,
		AppliedBy: "creator-1",
	}
	legacy.ID = "legacy-global-review"
	if err := f.db.Create(&legacy).Error; err != nil {
		t.Fatalf("preset the legacy global row: %v", err)
	}
	if _, err := f.service.Decide(as(ctx, "owner-1"), legacy.ID, true, ""); !errors.Is(err, ErrLegacyApproval) {
		t.Fatalf("approve a legacy global row: error = %v, want %v", err, ErrLegacyApproval)
	}
	// 退回（驳回同样可行）：数据集保持私有，别的团队读不到也 Review 不到。
	if _, err := f.service.Decide(as(ctx, "owner-1"), legacy.ID, false, "legacy"); err != nil {
		t.Fatalf("reject a legacy global row: %v", err)
	}
	if f.may(ctx, "outsider-1", permission.OperationRead) {
		t.Fatalf("a rejected legacy global row must leave the dataset private")
	}
	if _, err := f.service.Review(as(ctx, "outsider-1"), "dataset", "kb"); !errors.Is(err, permission.ErrPermissionDenied) {
		t.Fatalf("review by an outsider on a private dataset: error = %v, want permission denied", err)
	}
	// 创建人的 Review 仍然归属其团队。
	review, err = f.service.Review(as(ctx, "creator-1"), "dataset", "kb")
	if err != nil {
		t.Fatalf("review as the creator: %v", err)
	}
	if review.TenantID != "tenant-1" {
		t.Fatalf("creator's review = (team %q), want tenant-1", review.TenantID)
	}
}
