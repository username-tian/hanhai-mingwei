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

package modelconfig

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"gorm.io/gorm"

	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/publicteam"
)

// seedPublicTeam makes the public team: the administrator owns it, and a
// provider of that team serves a chat model and an embedding model, both set
// as the team's defaults. The administrator's own team configures nothing.
func seedPublicTeam(t *testing.T, db *gorm.DB) {
	t.Helper()
	superuser, active, joined := true, "1", entity.TenantMembershipStatusJoined
	name := publicteam.Name
	createRows(t, db, &entity.User{ID: "admin-1", Email: "admin@example.com", Nickname: "admin", Status: &active, IsSuperuser: &superuser})
	createRows(t, db,
		&entity.Tenant{ID: publicteam.TeamID, Name: &name},
		&entity.UserTenant{ID: "admin-owner", UserID: "admin-1", TenantID: "admin-1", Role: "owner", InvitedBy: "admin-1", Status: &joined},
		&entity.UserTenant{ID: "admin-public", UserID: "admin-1", TenantID: publicteam.TeamID, Role: "owner", InvitedBy: "admin-1", Status: &joined,
			LLMID: publicChatRef, EmbdID: publicEmbedRef},
		&entity.TenantModelProvider{ID: "public-provider", UserID: "admin-1", TenantID: publicteam.TeamID, ProviderName: "OpenAI"},
		&entity.TenantModelInstance{ID: "public-instance", ProviderID: "public-provider", InstanceName: "default", APIKey: "sk-public", Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "public-chat", ProviderID: "public-provider", InstanceID: "public-instance", ModelName: "gpt-public", ModelType: int(entity.ModelTypeChat), Status: "active"},
		&entity.TenantModel{ID: "public-embed", ProviderID: "public-provider", InstanceID: "public-instance", ModelName: "text-embedding-public", ModelType: int(entity.ModelTypeEmbedding), Status: "active"},
	)
}

const (
	// The team's defaults name the models as a composite reference does: by
	// the model's name, not by the id of its saved row.
	publicChatRef  = "gpt-public@default@OpenAI"
	publicEmbedRef = "text-embedding-public@default@OpenAI"
)

// A user whose own team configures nothing uses the public team's models as
// its member: the defaults of every model type the administrator set, and a
// model of that team named by reference.
func TestAMemberUsesThePublicTeamsModels(t *testing.T) {
	db := openTestDB(t)
	seedPublicTeam(t, db)
	ctx := t.Context()
	member := Caller{UserID: "member", TenantID: "member"}
	joined := entity.TenantMembershipStatusJoined
	// The member's own team, which configures nothing.
	createRows(t, db, &entity.UserTenant{ID: "member-owner", UserID: "member", TenantID: "member", Role: "owner", InvitedBy: "member", Status: &joined})

	// Not a member yet: nothing of the public team is theirs.
	if _, err := Resolve(ctx, db, member, entity.ModelTypeChat, ""); !errors.Is(err, ErrNoDefaultModel) {
		t.Fatalf("default before joining: error = %v, want ErrNoDefaultModel", err)
	}
	if _, err := Resolve(ctx, db, member, entity.ModelTypeChat, "public-chat"); !strings.Contains(err.Error(), "can use only its owner's model configuration") {
		t.Fatalf("public model before joining: error = %v, want the owner-configuration rule", err)
	}

	createRows(t, db, &entity.UserTenant{ID: "member-public", UserID: "member", TenantID: publicteam.TeamID, Role: "normal", InvitedBy: publicteam.TeamID, Status: &joined})

	if scope, err := ChatDefaultScope(ctx, db, member); err != nil || scope != "public" {
		t.Fatalf("expected inherited public model, got %q %v", scope, err)
	}
	for modelType, want := range map[entity.ModelType]string{entity.ModelTypeChat: "public-chat", entity.ModelTypeEmbedding: "public-embed"} {
		target, err := Resolve(ctx, db, member, modelType, "")
		if err != nil || target.ModelID != want {
			t.Fatalf("%s default of a member = (%v, %v), want %s", modelType, target, err, want)
		}
		wantRef := map[entity.ModelType]string{entity.ModelTypeChat: publicChatRef, entity.ModelTypeEmbedding: publicEmbedRef}[modelType]
		if ref, err := DefaultReference(ctx, db, member, modelType); err != nil || ref != wantRef {
			t.Fatalf("%s default reference of a member = (%q, %v), want %q", modelType, ref, err, wantRef)
		}
	}
	// A model type the administrator set nothing for still has no default.
	if _, err := Resolve(ctx, db, member, entity.ModelTypeRerank, ""); !errors.Is(err, ErrNoDefaultModel) {
		t.Fatalf("rerank default: error = %v, want ErrNoDefaultModel", err)
	}

	// A model of the public team is reached by its reference too, and with the
	// public team's own configuration.
	target, err := Resolve(ctx, db, member, entity.ModelTypeChat, "public-chat")
	if err != nil || target.ModelID != "public-chat" || target.TenantID != publicteam.TeamID {
		t.Fatalf("public model by reference = (%+v, %v), want public-chat of the public team", target, err)
	}
	if target.APIConfig == nil || target.APIConfig.ApiKey == nil || *target.APIConfig.ApiKey != "sk-public" {
		t.Fatalf("public model is called with %+v, want the public team's credential", target.APIConfig)
	}
	info, err := ResolveInfo(ctx, db, member, entity.ModelTypeChat, "public-chat")
	if err != nil || info.Name != "gpt-public" {
		t.Fatalf("public model read = (%+v, %v), want gpt-public", info, err)
	}
	if types, err := ResolveTypes(ctx, db, member, "public-chat"); err != nil || !slices.Equal(types, []entity.ModelType{entity.ModelTypeChat}) {
		t.Fatalf("public model types = (%v, %v), want chat", types, err)
	}
	// A model that is nobody's is still not found.
	if _, err := Resolve(ctx, db, member, entity.ModelTypeChat, "missing-model"); !errors.Is(err, ErrConfigUnavailable) {
		t.Fatalf("unknown model: error = %v, want ErrConfigUnavailable", err)
	}
	refs, ok := PublicDefaults(ctx, db, member)
	if !ok || refs[entity.ModelTypeChat] != publicChatRef || refs[entity.ModelTypeEmbedding] != publicEmbedRef {
		t.Fatalf("public defaults = (%v, %v), want the chat and the embedding model", refs, ok)
	}

	// What the member configured for themselves comes first, for the type they
	// set; the others still come from the public team.
	createRows(t, db,
		&entity.TenantModelProvider{ID: "own-provider", UserID: "member", TenantID: "member", ProviderName: "OpenAI"},
		&entity.TenantModelInstance{ID: "own-instance", ProviderID: "own-provider", InstanceName: "default", APIKey: "sk-own", Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "own-chat", ProviderID: "own-provider", InstanceID: "own-instance", ModelName: "gpt-own", ModelType: int(entity.ModelTypeChat), Status: "active"},
	)
	if err := db.Model(&entity.UserTenant{}).Where("id = ?", "member-owner").UpdateColumn("llm_id", "gpt-own@default@OpenAI").Error; err != nil {
		t.Fatalf("set the member's own chat model: %v", err)
	}
	if scope, err := ChatDefaultScope(ctx, db, member); err != nil || scope != "personal" {
		t.Fatalf("expected personal override, got %q %v", scope, err)
	}
	if target, err := Resolve(ctx, db, member, entity.ModelTypeChat, ""); err != nil || target.ModelID != "own-chat" {
		t.Fatalf("chat default of a member with a model of their own = (%v, %v), want own-chat", target, err)
	}
	if target, err := Resolve(ctx, db, member, entity.ModelTypeEmbedding, ""); err != nil || target.ModelID != "public-embed" {
		t.Fatalf("embedding default of a member with a chat model of their own = (%v, %v), want public-embed", target, err)
	}

	// Removed from the public team, the member keeps nothing of it.
	if err := db.Model(&entity.UserTenant{}).Where("id = ?", "member-public").UpdateColumn("status", "0").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(ctx, db, member, entity.ModelTypeEmbedding, ""); !errors.Is(err, ErrNoDefaultModel) {
		t.Fatalf("default after removal: error = %v, want ErrNoDefaultModel", err)
	}
	if _, err := Resolve(ctx, db, member, entity.ModelTypeChat, "public-chat"); !strings.Contains(err.Error(), "can use only its owner's model configuration") {
		t.Fatalf("public model after removal: error = %v, want the owner-configuration rule", err)
	}
	if _, ok := PublicDefaults(ctx, db, member); ok {
		t.Fatal("a removed member is still served by the public team")
	}
}

// A caller without a user stands for a team. The team is served by the public
// team through its owner, and only while that owner is its member.
func TestATeamWithoutDefaultsIsServedThroughItsOwner(t *testing.T) {
	db := openTestDB(t)
	seedPublicTeam(t, db)
	ctx := t.Context()
	joined := entity.TenantMembershipStatusJoined
	createRows(t, db,
		&entity.UserTenant{ID: "owner-in-team", UserID: "owner-2", TenantID: "team-2", Role: "owner", InvitedBy: "owner-2", Status: &joined},
		&entity.UserTenant{ID: "owner-public", UserID: "owner-2", TenantID: publicteam.TeamID, Role: "normal", InvitedBy: publicteam.TeamID, Status: &joined},
	)
	team := Caller{TenantID: "team-2"}

	target, err := Resolve(ctx, db, team, entity.ModelTypeChat, "")
	if err != nil || target.ModelID != "public-chat" {
		t.Fatalf("default of a team without one = (%v, %v), want public-chat", target, err)
	}
	if ref, err := DefaultReference(ctx, db, team, entity.ModelTypeChat); err != nil || ref != publicChatRef {
		t.Fatalf("default reference of a team without one = (%q, %v), want %q", ref, err, publicChatRef)
	}
	if target, err := Resolve(ctx, db, team, entity.ModelTypeChat, "public-chat"); err != nil || target.ModelID != "public-chat" {
		t.Fatalf("public model by reference for a team = (%v, %v), want public-chat", target, err)
	}

	// The team's owner is no longer a member: the team is served no more.
	if err := db.Model(&entity.UserTenant{}).Where("id = ?", "owner-public").UpdateColumn("status", "0").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(ctx, db, team, entity.ModelTypeChat, ""); !errors.Is(err, ErrNoDefaultModel) {
		t.Fatalf("default after the owner left: error = %v, want ErrNoDefaultModel", err)
	}
	if _, err := Resolve(ctx, db, team, entity.ModelTypeChat, "public-chat"); !strings.Contains(err.Error(), "can use only its owner's model configuration") {
		t.Fatalf("public model after the owner left: error = %v, want the owner-configuration rule", err)
	}
}

// The administrator owns the public team next to their own team. Their own
// team, which configures nothing, is served by it like any member's; in the
// public team itself nothing changes.
func TestTheAdministratorIsServedByThePublicTeamTheyOwn(t *testing.T) {
	db := openTestDB(t)
	seedPublicTeam(t, db)
	ctx := t.Context()
	own := Caller{UserID: "admin-1", TenantID: "admin-1"}
	team := Caller{UserID: "admin-1", TenantID: publicteam.TeamID}

	if target, err := Resolve(ctx, db, own, entity.ModelTypeChat, ""); err != nil || target.ModelID != "public-chat" {
		t.Fatalf("the administrator's default in their own team = (%v, %v), want public-chat", target, err)
	}
	if target, err := Resolve(ctx, db, team, entity.ModelTypeChat, ""); err != nil || target.ModelID != "public-chat" {
		t.Fatalf("the administrator's default in the public team = (%v, %v), want public-chat", target, err)
	}
	if _, ok := PublicDefaults(ctx, db, team); ok {
		t.Fatal("the public team is served by itself")
	}
	// A model type nothing was set for has no default, in the public team as
	// anywhere else.
	if _, err := Resolve(ctx, db, team, entity.ModelTypeRerank, ""); !errors.Is(err, ErrNoDefaultModel) {
		t.Fatalf("rerank default in the public team: error = %v, want ErrNoDefaultModel", err)
	}
}
