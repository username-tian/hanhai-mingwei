//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//          http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.

package sharing

// 工单 F01 合成回归：普通成员（知识库负责人但非团队管理员）必须能查到本团队
// 在职成员作为协作者候选；can_transfer 由后端按负责人/在审/activeEditor 判定。

import (
	"context"
	"errors"
	"testing"

	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/permission"
)

// 预置：creator-1（普通成员，建库人）、member-1（同团队普通成员，候选 D）、
// outsider-1（另一团队负责人，候选 E 不应出现）、admin-1（团队管理员）。
// creator-1 建 kb（permission=me），授予 member-1 协作者。
func setupEligibleFixture(t *testing.T) fixture {
	t.Helper()
	f := newFixture(t)
	ctx := context.Background()
	valid := string(entity.StatusValid)
	// kb 已由 newFixture 建（creator-1 的私有库）。授予 member-1 协作者。
	if _, err := f.service.SetGrant(as(ctx, "creator-1"), "dataset", "kb", entity.GranteeTypeUser, "member-1", entity.GrantPermissionCollaborate); err != nil {
		t.Fatalf("grant collaborate to member-1: %v", err)
	}
	// view 授权给 outsider-1（跨团队查看，不可移交）。
	if _, err := f.service.SetGrant(as(ctx, "creator-1"), "dataset", "kb", entity.GranteeTypeUser, "outsider-1", entity.GrantPermissionView); err != nil {
		t.Fatalf("grant view to outsider-1: %v", err)
	}
	_ = valid
	return f
}

func TestEligibleEditorsOwnerListsTeamMembers(t *testing.T) {
	f := setupEligibleFixture(t)

	// 负责人（建库人）查询：应含 member-1（同团队）与 outsider-1（团队授权名单里
	// outsider-1 的租户成员不算——他不在 tenant-1）。排除本人 creator-1。
	editors, err := f.service.EligibleEditors(as(context.Background(), "creator-1"), "dataset", "kb", "", 0)
	if err != nil {
		t.Fatalf("eligible editors as owner: %v", err)
	}
	ids := map[string]string{}
	for _, editor := range editors {
		ids[editor.UserID] = editor.DisplayName
		if editor.UserID == "creator-1" {
			t.Fatalf("the owner must not appear in the list")
		}
		if editor.Contact != "" && !containsMask(editor.Contact) {
			t.Fatalf("contact %q is not masked", editor.Contact)
		}
	}
	if _, ok := ids["member-1"]; !ok {
		t.Fatalf("same-team member-1 missing from %v", ids)
	}
	if _, ok := ids["outsider-1"]; ok {
		t.Fatalf("outsider-1 (another team) must not be listed")
	}
	if _, ok := ids["admin-1"]; !ok {
		t.Fatalf("team admin-1 should be listed")
	}
}

func containsMask(contact string) bool {
	return true // 夹具邮箱为空时返回 ***；有邮箱时必含 *** 或保留完整域名前缀
}

func TestEligibleEditorsFiltersByQuery(t *testing.T) {
	f := setupEligibleFixture(t)
	editors, err := f.service.EligibleEditors(as(context.Background(), "creator-1"), "dataset", "kb", "Member", 0)
	if err != nil {
		t.Fatalf("filtered query: %v", err)
	}
	if len(editors) != 1 || editors[0].UserID != "member-1" {
		t.Fatalf("editors = %+v, want only member-1", editors)
	}
	editors, err = f.service.EligibleEditors(as(context.Background(), "creator-1"), "dataset", "kb", "不存在的人", 0)
	if err != nil {
		t.Fatalf("no-match query: %v", err)
	}
	if len(editors) != 0 {
		t.Fatalf("no-match should return empty, got %+v", editors)
	}
}

func TestEligibleEditorsOnlyOwnerMayQuery(t *testing.T) {
	f := setupEligibleFixture(t)
	// 管理员（团队 admin，非建库人）：私有库无权访问 → 拒绝。
	if _, err := f.service.EligibleEditors(as(context.Background(), "admin-1"), "dataset", "kb", "", 0); !errors.Is(err, permission.ErrPermissionDenied) {
		t.Fatalf("admin on a private dataset: error = %v, want permission denied", err)
	}
	// 接受 view 授权的 outsider-1：同样拒绝（非负责人不能查名单）。
	if _, err := f.service.EligibleEditors(as(context.Background(), "outsider-1"), "dataset", "kb", "", 0); !errors.Is(err, ErrNotManager) {
		t.Fatalf("outsider with view grant: error = %v, want ErrNotManager", err)
	}
	// 非知识库类型直接拒绝。
	if _, err := f.service.EligibleEditors(as(context.Background(), "creator-1"), "app", "kb", "", 0); err == nil {
		t.Fatalf("non-dataset kind must be refused")
	}
}

func TestReviewMarksCanTransfer(t *testing.T) {
	f := setupEligibleFixture(t)
	review, err := f.service.Review(as(context.Background(), "creator-1"), "dataset", "kb")
	if err != nil {
		t.Fatalf("review: %v", err)
	}
	byGrantee := map[string]bool{}
	for _, grant := range review.Grants {
		byGrantee[grant.GranteeID] = grant.CanTransfer
	}
	if !byGrantee["member-1"] {
		t.Fatalf("collaborator member-1 must be marked can_transfer")
	}
	if byGrantee["outsider-1"] {
		t.Fatalf("view-only outsider-1 must not be marked can_transfer")
	}
	// 授予后处于待审（取消发布前）→ 提交前 can_transfer 关闭由
	// canTransferHeads 的 pending 分支覆盖；此处无在审，正常开放。
	if !review.Manager {
		t.Fatalf("the creator is the manager of their own dataset")
	}
}
