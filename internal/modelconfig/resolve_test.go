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
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	modelModule "hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/permission"
)

// openTestDB opens an in-memory store with the model configuration tables.
func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("acquire sql.DB: %v", err)
	}
	// An in-memory SQLite database is a separate database per connection; one
	// pinned connection keeps every query on the migrated schema.
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(
		&entity.User{},
		&entity.UserTenant{},
		&entity.Tenant{},
		&entity.TenantModelProvider{},
		&entity.TenantModelInstance{},
		&entity.TenantModel{},
		&entity.ModelAllowedUser{},
	); err != nil {
		t.Fatalf("migrate model configuration tables: %v", err)
	}
	return db
}

func createRows(t *testing.T, db *gorm.DB, rows ...interface{}) {
	t.Helper()
	for _, row := range rows {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}
}

// seedPersonalTeam gives user-1 a personal team with an OpenAI provider whose
// default instance serves the chat model gpt-test as tenant model model-1.
func seedPersonalTeam(t *testing.T, db *gorm.DB) {
	t.Helper()
	joined := entity.TenantMembershipStatusJoined
	createRows(t, db,
		&entity.UserTenant{ID: "user-tenant-1", UserID: "user-1", TenantID: "user-1", Role: "owner", InvitedBy: "user-1", Status: &joined},
		&entity.TenantModelProvider{ID: "provider-1", UserID: "user-1", TenantID: "user-1", ProviderName: "OpenAI"},
		&entity.TenantModelInstance{ID: "instance-1", ProviderID: "provider-1", InstanceName: "default", APIKey: "sk-test", Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "model-1", ProviderID: "provider-1", InstanceID: "instance-1", ModelName: "gpt-test", ModelType: int(entity.ModelTypeChat), Status: "active"},
	)
}

var personalOwner = Caller{UserID: "user-1", TenantID: "user-1"}

// dropAllowListTable leaves a store without the allow list table, which is
// the shape of a deployment whose store has not been migrated to it.
func dropAllowListTable(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := db.Migrator().DropTable(&entity.ModelAllowedUser{}); err != nil {
		t.Fatalf("drop the allow list table: %v", err)
	}
}

func TestResolveBySavedID(t *testing.T) {
	db := openTestDB(t)
	seedPersonalTeam(t, db)

	target, err := Resolve(t.Context(), db, personalOwner, entity.ModelTypeChat, "model-1")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if target.ModelID != "model-1" || target.ModelName != "gpt-test" {
		t.Errorf("model = %q/%q, want model-1/gpt-test", target.ModelID, target.ModelName)
	}
	if target.ProviderName != "OpenAI" || target.InstanceID != "instance-1" || target.InstanceName != "default" {
		t.Errorf("provider/instance = %q/%q/%q", target.ProviderName, target.InstanceID, target.InstanceName)
	}
	if target.TenantID != "user-1" {
		t.Errorf("owning team = %q, want user-1", target.TenantID)
	}
	if target.ModelType != entity.ModelTypeChat {
		t.Errorf("model type = %s, want chat", target.ModelType)
	}
	if target.Driver == nil || target.Driver.Name() != "openai" {
		t.Errorf("driver = %v, want the openai driver", target.Driver)
	}
	if target.APIConfig == nil || target.APIConfig.ApiKey == nil || *target.APIConfig.ApiKey != "sk-test" {
		t.Errorf("api config = %+v, want the stored key", target.APIConfig)
	}
}

func TestResolveReadsSavedInstanceEndpoint(t *testing.T) {
	db := openTestDB(t)
	seedPersonalTeam(t, db)
	if err := db.Model(&entity.TenantModelInstance{}).Where("id = ?", "instance-1").
		Update("extra", `{"region":"us-east-1","base_url":"https://models.example.com","enabled":true}`).Error; err != nil {
		t.Fatalf("update instance extra: %v", err)
	}

	target, err := Resolve(t.Context(), db, personalOwner, entity.ModelTypeChat, "gpt-test@default@OpenAI")
	if err != nil {
		t.Fatalf("Resolve by composite name: %v", err)
	}
	if target.ModelID != "model-1" {
		t.Errorf("composite name resolved model %q, want model-1", target.ModelID)
	}
	config := target.APIConfig
	if config == nil || config.Region == nil || *config.Region != "us-east-1" || config.BaseURL == nil || *config.BaseURL != "https://models.example.com" {
		t.Errorf("api config = %+v, want the saved region and base URL", config)
	}
}

func TestResolveDefaultSlot(t *testing.T) {
	db := openTestDB(t)
	seedPersonalTeam(t, db)
	ctx := t.Context()

	if _, err := Resolve(ctx, db, personalOwner, entity.ModelTypeChat, ""); !errors.Is(err, ErrNoDefaultModel) {
		t.Fatalf("Resolve without a default: error = %v, want ErrNoDefaultModel", err)
	}

	slot := func(updates map[string]interface{}) {
		t.Helper()
		if err := db.Model(&entity.UserTenant{}).Where("id = ?", "user-tenant-1").Updates(updates).Error; err != nil {
			t.Fatalf("set the default slot: %v", err)
		}
	}
	slot(map[string]interface{}{"llm_id": "gpt-test@default@OpenAI"})
	target, err := Resolve(ctx, db, personalOwner, entity.ModelTypeChat, "")
	if err != nil {
		t.Fatalf("Resolve the legacy default: %v", err)
	}
	if target.ModelID != "model-1" {
		t.Fatalf("legacy default resolved model %q, want model-1", target.ModelID)
	}

	slot(map[string]interface{}{"tenant_llm_id": "model-1"})
	target, err = Resolve(ctx, db, personalOwner, entity.ModelTypeChat, "   ")
	if err != nil {
		t.Fatalf("Resolve the saved default: %v", err)
	}
	if target.ModelID != "model-1" {
		t.Fatalf("saved default resolved model %q, want model-1", target.ModelID)
	}

	joined := entity.TenantMembershipStatusJoined
	createRows(t, db, &entity.UserTenant{ID: "joined-member", UserID: "member", TenantID: "user-1", Role: "normal", InvitedBy: "user-1", Status: &joined})
	member := Caller{TenantID: "user-1", UserID: "member"}
	if visible, err := Resolve(ctx, db, member, entity.ModelTypeChat, ""); err != nil || visible.ModelID != "model-1" {
		t.Fatalf("joined member did not inherit the team default: %v", err)
	}
	if err := db.Model(&entity.UserTenant{}).Where("id = ?", "joined-member").UpdateColumn("status", "0").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(ctx, db, member, entity.ModelTypeChat, ""); err == nil {
		t.Fatal("removed member retained the team default")
	}
	// A caller without a user reads the team owner's slots.
	target, err = Resolve(ctx, db, Caller{TenantID: "user-1"}, entity.ModelTypeChat, "")
	if err != nil || target.ModelID != "model-1" {
		t.Fatalf("team default = (%v, %v), want model-1", target, err)
	}

	if _, err := Resolve(ctx, db, personalOwner, 0, ""); !errors.Is(err, ErrConfigUnavailable) {
		t.Fatalf("Resolve a default without a model type: error = %v, want ErrConfigUnavailable", err)
	}
}

func TestDefaultReferenceKeepsGroupAndReportsMissingDefault(t *testing.T) {
	db := openTestDB(t)
	seedPersonalTeam(t, db)

	if ref, err := DefaultReference(t.Context(), db, personalOwner, entity.ModelTypeChat); !errors.Is(err, ErrNoDefaultModel) || ref != "" {
		t.Fatalf("DefaultReference without a default = (%q, %v), want ErrNoDefaultModel", ref, err)
	}

	groupRef := "gp-" + testGroupID
	if err := db.Model(&entity.UserTenant{}).Where("id = ?", "user-tenant-1").Update("tenant_llm_id", groupRef).Error; err != nil {
		t.Fatalf("store a group reference: %v", err)
	}
	// The reference comes back un-picked, so a stream can still fail over.
	if ref, err := DefaultReference(t.Context(), db, personalOwner, entity.ModelTypeChat); err != nil || ref != groupRef {
		t.Fatalf("DefaultReference = (%q, %v), want the group reference", ref, err)
	}
	// Picking from it is the group picker's job, which this edition does not have.
	if _, err := Resolve(t.Context(), db, personalOwner, entity.ModelTypeChat, ""); !errors.Is(err, ErrConfigUnavailable) || !strings.Contains(err.Error(), "model group references are not supported") {
		t.Fatalf("Resolve a group default: error = %v, want the unsupported-group error", err)
	}
}

// testGroupID has the 32-character hex shape of a saved group id, which is
// what tells a gp- reference apart from an ordinary saved id.
const testGroupID = "6f1c1a2c3d4e5f6a8b9c0d1e2f3a4b5c"

func TestResolveRejectsUnknownReferences(t *testing.T) {
	db := openTestDB(t)
	seedPersonalTeam(t, db)
	ctx := t.Context()

	for _, tc := range []struct {
		name, ref, want string
		notFound        bool
	}{
		{name: "unknown saved id", ref: "missing-model", want: "has no saved model row or valid composite name"},
		{name: "unknown composite", ref: "unknown@default@OpenAI", want: "is disabled or unavailable"},
		{name: "unknown provider", ref: "unknown@default@ZHIPU-AI", want: `provider "ZHIPU-AI" lookup failed: record not found`, notFound: true},
		{name: "bare name", ref: "gpt-test", want: "has no saved model row or valid composite name"},
		{name: "group reference", ref: "gp-" + testGroupID, want: "model group references are not supported"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target, err := Resolve(ctx, db, personalOwner, entity.ModelTypeChat, tc.ref)
			if !errors.Is(err, ErrConfigUnavailable) {
				t.Fatalf("Resolve(%q): error = %v, want ErrConfigUnavailable", tc.ref, err)
			}
			if tc.notFound && !errors.Is(err, gorm.ErrRecordNotFound) {
				t.Fatalf("Resolve(%q): error = %v, want the record-not-found cause kept", tc.ref, err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Resolve(%q): error = %q, want it to contain %q", tc.ref, err, tc.want)
			}
			if target != nil {
				t.Fatalf("Resolve(%q) returned a target with an error", tc.ref)
			}
		})
	}
}

func TestResolveRejectsDisabledAndForeignConfiguration(t *testing.T) {
	db := openTestDB(t)
	seedPersonalTeam(t, db)
	joined := entity.TenantMembershipStatusJoined
	createRows(t, db,
		&entity.UserTenant{ID: "user-tenant-2", UserID: "owner-2", TenantID: "team-2", Role: "owner", InvitedBy: "owner-2", Status: &joined},
		&entity.TenantModelProvider{ID: "provider-2", UserID: "owner-2", TenantID: "team-2", ProviderName: "OpenAI"},
		&entity.TenantModelInstance{ID: "instance-2", ProviderID: "provider-2", InstanceName: "default", APIKey: "sk-other", Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "model-2", ProviderID: "provider-2", InstanceID: "instance-2", ModelName: "gpt-foreign", ModelType: int(entity.ModelTypeChat), Status: "active"},
	)
	ctx := t.Context()

	if _, err := Resolve(ctx, db, personalOwner, entity.ModelTypeChat, "model-2"); !strings.Contains(err.Error(), "can use only its owner's model configuration") {
		t.Fatalf("another team's model: error = %v, want the owner-configuration rule", err)
	}

	// The same model type asked of a row that does not carry it.
	embed := &entity.TenantModel{ID: "model-emb", ProviderID: "provider-1", InstanceID: "instance-1", ModelName: "text-embedding-test", ModelType: int(entity.ModelTypeEmbedding), Status: "active"}
	createRows(t, db, embed)
	if _, err := Resolve(ctx, db, personalOwner, entity.ModelTypeChat, "model-emb"); !strings.Contains(err.Error(), "cannot be used as chat model") {
		t.Fatalf("wrong model type: error = %v, want the type rule", err)
	}

	if err := db.Model(&entity.TenantModel{}).Where("id = ?", "model-1").Update("status", "inactive").Error; err != nil {
		t.Fatalf("disable the model: %v", err)
	}
	if _, err := Resolve(ctx, db, personalOwner, entity.ModelTypeChat, "model-1"); !strings.Contains(err.Error(), "is disabled") {
		t.Fatalf("disabled model: error = %v, want the status rule", err)
	}
}

func TestTargetInfoCarriesNoCredentialsOrAllowList(t *testing.T) {
	db := openTestDB(t)
	seedPersonalTeam(t, db)
	createRows(t, db, &entity.ModelAllowedUser{ID: "allow-1", ModelID: "model-1", UserID: "user-9"})

	target, err := Resolve(t.Context(), db, personalOwner, entity.ModelTypeChat, "model-1")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if want := []string{"user-9"}; !reflect.DeepEqual(target.AllowUsers, want) {
		t.Fatalf("allow list = %v, want %v", target.AllowUsers, want)
	}

	// The target holds the credential and the allow list; its metadata holds neither.
	info := target.Info()
	encoded, err := json.Marshal(info)
	if err != nil {
		t.Fatalf("marshal info: %v", err)
	}
	for _, secret := range []string{"sk-test", "user-9", "allow_users"} {
		if strings.Contains(string(encoded), secret) {
			t.Errorf("model metadata exposes %q: %s", secret, encoded)
		}
	}
	infoType := reflect.TypeOf(modelModule.ModelInfo{})
	for _, forbidden := range []reflect.Type{reflect.TypeOf((*modelModule.APIConfig)(nil)), reflect.TypeOf((*modelModule.ModelDriver)(nil)).Elem()} {
		for i := 0; i < infoType.NumField(); i++ {
			if infoType.Field(i).Type == forbidden {
				t.Errorf("model metadata has a %s field", forbidden)
			}
		}
	}
}

func TestResolveReadsTheAllowList(t *testing.T) {
	db := openTestDB(t)
	seedPersonalTeam(t, db)
	ctx := t.Context()

	// No list written: the model is everyone's.
	target, err := Resolve(ctx, db, personalOwner, entity.ModelTypeChat, "model-1")
	if err != nil || target.AllowUsers != nil {
		t.Fatalf("without an allow list: (%v, %v), want none", target.AllowUsers, err)
	}

	// A store with no table for the list cannot say who may use the model. The
	// call does not resolve: the list is never read as "everyone". The
	// metadata needs no list and still reads.
	dropAllowListTable(t, db)
	if target, err = Resolve(ctx, db, personalOwner, entity.ModelTypeChat, "model-1"); !errors.Is(err, ErrConfigUnavailable) || !strings.Contains(err.Error(), "read the allow list of model model-1") || target != nil {
		t.Fatalf("Resolve on a store without the table = (%v, %v), want the configuration error and no target", target, err)
	}
	if info, err := ResolveInfo(ctx, db, personalOwner, entity.ModelTypeChat, "model-1"); err != nil || info.ID != "model-1" {
		t.Fatalf("ResolveInfo on a store without the table = (%v, %v), want the metadata", info, err)
	}
	if err := db.AutoMigrate(&entity.ModelAllowedUser{}); err != nil {
		t.Fatalf("migrate the allow list table back: %v", err)
	}
	if target, err = Resolve(ctx, db, personalOwner, entity.ModelTypeChat, "model-1"); err != nil || target.AllowUsers != nil {
		t.Fatalf("with the table and no rows: (%v, %v), want no allow list", target.AllowUsers, err)
	}

	// The rows name the users allowed, in a stable order, and only those of the
	// model asked for.
	createRows(t, db,
		&entity.ModelAllowedUser{ID: "allow-2", ModelID: "model-1", UserID: "user-9"},
		&entity.ModelAllowedUser{ID: "allow-1", ModelID: "model-1", UserID: "user-7"},
		&entity.ModelAllowedUser{ID: "allow-3", ModelID: "model-other", UserID: "user-8"},
	)
	if target, err = Resolve(ctx, db, personalOwner, entity.ModelTypeChat, "model-1"); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if want := []string{"user-7", "user-9"}; !reflect.DeepEqual(target.AllowUsers, want) {
		t.Fatalf("allow list = %v, want %v", target.AllowUsers, want)
	}

	// With the table there, a list that cannot be read is not read as
	// "everyone": the call does not resolve. The metadata needs no list and
	// still reads.
	const failAllowList = "test:fail_allow_list"
	if err := db.Callback().Query().Before("gorm:query").Register(failAllowList, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "model_allowed_user" {
			_ = tx.AddError(errors.New("the allow list store is down"))
		}
	}); err != nil {
		t.Fatalf("register the failing read: %v", err)
	}
	t.Cleanup(func() { _ = db.Callback().Query().Remove(failAllowList) })
	if target, err = Resolve(ctx, db, personalOwner, entity.ModelTypeChat, "model-1"); !errors.Is(err, ErrConfigUnavailable) || !strings.Contains(err.Error(), "read the allow list of model model-1") || target != nil {
		t.Fatalf("Resolve with an unreadable allow list = (%v, %v), want the configuration error and no target", target, err)
	}
	if info, err := ResolveInfo(ctx, db, personalOwner, entity.ModelTypeChat, "model-1"); err != nil || info.ID != "model-1" {
		t.Fatalf("ResolveInfo with an unreadable allow list = (%v, %v), want the metadata", info, err)
	}
}

func TestTargetInfoContent(t *testing.T) {
	db := openTestDB(t)
	seedPersonalTeam(t, db)
	target, err := Resolve(t.Context(), db, personalOwner, entity.ModelTypeChat, "model-1")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	info := target.Info()
	if info.ID != "model-1" || info.Name != "gpt-test" || info.ProviderName != "OpenAI" {
		t.Errorf("identity = %q/%q/%q", info.ID, info.Name, info.ProviderName)
	}
	if info.InstanceID != "instance-1" || info.InstanceName != "default" || info.GroupID != "" {
		t.Errorf("instance/group = %q/%q/%q", info.InstanceID, info.InstanceName, info.GroupID)
	}
	if !reflect.DeepEqual(info.ModelTypes, []string{"chat"}) {
		t.Errorf("model types = %v, want [chat]", info.ModelTypes)
	}
	if info.Catalog != target.Catalog || info.Catalog == nil || info.Catalog.Name != "gpt-test" {
		t.Errorf("catalog = %+v, want the target's merged entry", info.Catalog)
	}
}

func TestResolveInfoDoesNotReadInstanceEndpoint(t *testing.T) {
	db := openTestDB(t)
	seedPersonalTeam(t, db)
	ctx := t.Context()

	info, err := ResolveInfo(ctx, db, personalOwner, entity.ModelTypeChat, "model-1")
	if err != nil || info.ID != "model-1" {
		t.Fatalf("ResolveInfo = (%v, %v)", info, err)
	}

	// An endpoint configuration that cannot be read stops a call, not the metadata.
	if err := db.Model(&entity.TenantModelInstance{}).Where("id = ?", "instance-1").Update("extra", "invalid JSON").Error; err != nil {
		t.Fatalf("break the instance endpoint: %v", err)
	}
	if info, err := ResolveInfo(ctx, db, personalOwner, entity.ModelTypeChat, "gpt-test@default@OpenAI"); err != nil || info.ID != "model-1" {
		t.Fatalf("ResolveInfo with a broken endpoint = (%v, %v), want the metadata", info, err)
	}
	if _, err := Resolve(ctx, db, personalOwner, entity.ModelTypeChat, "model-1"); !errors.Is(err, ErrConfigUnavailable) || !strings.Contains(err.Error(), "decode model instance configuration") {
		t.Fatalf("Resolve with a broken endpoint: error = %v, want the configuration error", err)
	}
}

func TestResolveForOwningTeamUsesProviderTeam(t *testing.T) {
	db := openTestDB(t)
	joined := entity.TenantMembershipStatusJoined
	createRows(t, db,
		&entity.UserTenant{ID: "user-tenant-a", UserID: "owner-a", TenantID: "team-a", Role: "owner", InvitedBy: "owner-a", Status: &joined},
		&entity.TenantModelProvider{ID: "provider-a", UserID: "owner-a", TenantID: "team-a", ProviderName: "OpenAI"},
		&entity.TenantModelInstance{ID: "instance-a", ProviderID: "provider-a", InstanceName: "default", APIKey: "sk-a", Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "model-a", ProviderID: "provider-a", InstanceID: "instance-a", ModelName: "bge-test", ModelType: int(entity.ModelTypeEmbedding), Status: "active"},
	)

	// The request belongs to someone outside the team; the lookup does not.
	ctx := permission.WithIdentity(t.Context(), "outsider", "team-b")
	target, err := ResolveForOwningTeam(ctx, db, "model-a", entity.ModelTypeEmbedding)
	if err != nil {
		t.Fatalf("ResolveForOwningTeam: %v", err)
	}
	if target.ModelID != "model-a" || target.TenantID != "team-a" || target.ModelName != "bge-test" {
		t.Errorf("target = %q/%q/%q, want model-a of team-a", target.ModelID, target.TenantID, target.ModelName)
	}
	if target.APIConfig == nil || target.APIConfig.ApiKey == nil || *target.APIConfig.ApiKey != "sk-a" {
		t.Errorf("api config = %+v, want the team's key", target.APIConfig)
	}

	// The saved row is still held to every rule: a disabled one is not resolved.
	if err := db.Model(&entity.TenantModel{}).Where("id = ?", "model-a").Update("status", "inactive").Error; err != nil {
		t.Fatalf("disable the model: %v", err)
	}
	if _, err := ResolveForOwningTeam(ctx, db, "model-a", entity.ModelTypeEmbedding); !errors.Is(err, ErrConfigUnavailable) {
		t.Fatalf("disabled model: error = %v, want ErrConfigUnavailable", err)
	}
	if _, err := ResolveForOwningTeam(ctx, db, "missing", entity.ModelTypeEmbedding); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("missing model: error = %v, want the lookup failure", err)
	}
}

func TestResolveForOwningTeamReadsTheAllowList(t *testing.T) {
	// The target a resource's team resolves for it is called like any other, so
	// it carries the model's allow list too.
	db := openTestDB(t)
	joined := entity.TenantMembershipStatusJoined
	createRows(t, db,
		&entity.UserTenant{ID: "user-tenant-a", UserID: "owner-a", TenantID: "team-a", Role: "owner", InvitedBy: "owner-a", Status: &joined},
		&entity.TenantModelProvider{ID: "provider-a", UserID: "owner-a", TenantID: "team-a", ProviderName: "OpenAI"},
		&entity.TenantModelInstance{ID: "instance-a", ProviderID: "provider-a", InstanceName: "default", APIKey: "sk-a", Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "model-a", ProviderID: "provider-a", InstanceID: "instance-a", ModelName: "bge-test", ModelType: int(entity.ModelTypeEmbedding), Status: "active"},
		&entity.ModelAllowedUser{ID: "allow-a", ModelID: "model-a", UserID: "user-a"},
	)

	target, err := ResolveForOwningTeam(t.Context(), db, "model-a", entity.ModelTypeEmbedding)
	if err != nil {
		t.Fatalf("ResolveForOwningTeam: %v", err)
	}
	if want := []string{"user-a"}; !reflect.DeepEqual(target.AllowUsers, want) {
		t.Fatalf("allow list = %v, want %v", target.AllowUsers, want)
	}
}

func TestCheckCaller(t *testing.T) {
	db := openTestDB(t)
	seedPersonalTeam(t, db)
	ctx := t.Context()

	for _, tc := range []struct {
		name   string
		caller Caller
		want   string
	}{
		{name: "owner", caller: personalOwner},
		{name: "service caller of the team", caller: Caller{TenantID: "user-1"}},
		{name: "no team", caller: Caller{UserID: "user-1"}, want: "tenant id is required"},
		{name: "user outside the team", caller: Caller{UserID: "outsider", TenantID: "user-1"}, want: "user outsider has no access to tenant user-1"},
		{name: "other team", caller: Caller{UserID: "owner-2", TenantID: "team-2"}, want: "user owner-2 has no access to tenant team-2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckCaller(ctx, db, tc.caller)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("CheckCaller: %v", err)
				}
				return
			}
			if !errors.Is(err, ErrConfigUnavailable) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("CheckCaller: error = %v, want ErrConfigUnavailable containing %q", err, tc.want)
			}
		})
	}
}

func TestResolveBuiltinEmbeddingModel(t *testing.T) {
	db := openTestDB(t)
	seedPersonalTeam(t, db)

	target, err := Resolve(t.Context(), db, personalOwner, entity.ModelTypeEmbedding, "BAAI/bge-small-en-v1.5@Builtin")
	if err != nil {
		t.Fatalf("Resolve builtin: %v", err)
	}
	if target.ProviderName != "Builtin" || target.ModelName != "BAAI/bge-small-en-v1.5" || target.ModelID != "" || target.TenantID != "" {
		t.Errorf("builtin target = %+v", target)
	}
	if target.Driver == nil || target.APIConfig == nil || target.APIConfig.BaseURL != nil {
		t.Errorf("builtin driver/config = %v/%+v, want a driver without an endpoint override", target.Driver, target.APIConfig)
	}

	// The server's own TEI model is built in under its bare name and is
	// served from the deployment's TEI endpoint.
	t.Setenv(common.EnvComposeProfiles, "tei-x")
	t.Setenv(common.EnvTEIModel, "bge-m3")
	t.Setenv(common.EnvTEIBaseURL, "http://tei:80")
	target, err = Resolve(t.Context(), db, personalOwner, entity.ModelTypeEmbedding, "bge-m3")
	if err != nil {
		t.Fatalf("Resolve the TEI model: %v", err)
	}
	if target.APIConfig.BaseURL == nil || *target.APIConfig.BaseURL != "http://tei:80" {
		t.Errorf("TEI base URL = %+v, want the deployment endpoint", target.APIConfig)
	}

	// A built-in embedding model is not a chat model.
	if _, err := Resolve(t.Context(), db, personalOwner, entity.ModelTypeChat, "BAAI/bge-small-en-v1.5@Builtin"); !errors.Is(err, ErrConfigUnavailable) {
		t.Fatalf("builtin as chat: error = %v, want ErrConfigUnavailable", err)
	}
}

func TestResolveTypes(t *testing.T) {
	db := openTestDB(t)
	seedPersonalTeam(t, db)
	createRows(t, db, &entity.TenantModel{
		ID: "model-vision", ProviderID: "provider-1", InstanceID: "instance-1", ModelName: "gpt-test", ModelType: int(entity.ModelTypeEmbedding), Status: "active",
	})
	ctx := t.Context()

	// A composite name collects the types of every row that carries the name.
	types, err := ResolveTypes(ctx, db, personalOwner, "gpt-test@default@OpenAI")
	if err != nil {
		t.Fatalf("ResolveTypes: %v", err)
	}
	if !reflect.DeepEqual(types, []entity.ModelType{entity.ModelTypeChat, entity.ModelTypeEmbedding}) {
		t.Fatalf("types = %v, want [chat embedding]", types)
	}
	types, err = ResolveTypes(ctx, db, personalOwner, "model-vision")
	if err != nil || !reflect.DeepEqual(types, []entity.ModelType{entity.ModelTypeEmbedding}) {
		t.Fatalf("types by id = (%v, %v), want [embedding]", types, err)
	}
	types, err = ResolveTypes(ctx, db, personalOwner, "BAAI/bge-small-en-v1.5@Builtin")
	if err != nil || !reflect.DeepEqual(types, []entity.ModelType{entity.ModelTypeEmbedding}) {
		t.Fatalf("builtin types = (%v, %v), want [embedding]", types, err)
	}
	if _, err := ResolveTypes(ctx, db, Caller{}, "model-1"); !errors.Is(err, ErrConfigUnavailable) {
		t.Fatalf("ResolveTypes without a team: error = %v, want ErrConfigUnavailable", err)
	}
}

// catalogThinkingChatModel finds, in the provider catalog the server ships
// with, a chat model that calls tools, thinks and declares its context
// window. Among those it takes the one with the lowest provider name and
// model name, so that the choice stays put while the catalog grows.
func catalogThinkingChatModel(t *testing.T) (providerName string, entry *modelModule.Model) {
	t.Helper()
	for _, provider := range dao.GetModelProviderManager().Providers {
		for _, model := range provider.Models {
			if model.Tools == nil || !model.Tools.Support || model.Thinking == nil || model.ContextLength == nil ||
				*model.ContextLength <= 0 || !slices.Contains(model.ModelTypes, "chat") {
				continue
			}
			if entry == nil || provider.Name < providerName || (provider.Name == providerName && model.Name < entry.Name) {
				providerName, entry = provider.Name, model
			}
		}
	}
	if entry == nil {
		t.Fatal("the provider catalog has no chat model that calls tools, thinks and declares a context window")
	}
	return providerName, entry
}

func TestResolveFallsBackToTheCatalog(t *testing.T) {
	db := openTestDB(t)
	seedPersonalTeam(t, db)
	providerName, catalogModel := catalogThinkingChatModel(t)
	createRows(t, db,
		&entity.TenantModelProvider{ID: "provider-caps", UserID: "user-1", TenantID: "user-1", ProviderName: providerName},
		&entity.TenantModelInstance{ID: "instance-caps", ProviderID: "provider-caps", InstanceName: "default", APIKey: "sk-test", Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "model-caps", ProviderID: "provider-caps", InstanceID: "instance-caps", ModelName: catalogModel.Name,
			ModelType: int(entity.ModelTypeChat), Status: "active", Extra: "{}"},
	)
	ctx := t.Context()

	// A row written before the tags existed says nothing about the model, and
	// gets the catalog's answers. The row enrolls the model for chat, so it
	// does not read images although the catalog lists the type.
	target, err := Resolve(ctx, db, personalOwner, entity.ModelTypeChat, "model-caps")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	want := Capabilities{ContextLength: *catalogModel.ContextLength, Tools: true, Thinking: Thinking{Supported: true}}
	if !reflect.DeepEqual(target.Capabilities, want) {
		t.Fatalf("capabilities = %+v, want the catalog's %+v", target.Capabilities, want)
	}

	// The tags that predate the capability set still count: max_tokens was the
	// context window and is_tools the tool switch. A tag of the capability
	// set, such as vision, says what neither the row nor the catalog did, and
	// thinking_dialect says how to ask for thinking without touching the
	// catalog's entry.
	for extra, want := range map[string]Capabilities{
		`{"max_tokens":4096,"is_tools":false}`: {ContextLength: 4096, Thinking: Thinking{Supported: true}},
		`{"vision":true}`:                      {ContextLength: *catalogModel.ContextLength, Vision: true, Tools: true, Thinking: Thinking{Supported: true}},
		`{"thinking_dialect":" Qwen "}`:        {ContextLength: *catalogModel.ContextLength, Tools: true, Thinking: Thinking{Supported: true, Dialect: "qwen"}},
	} {
		if err := db.Model(&entity.TenantModel{}).Where("id = ?", "model-caps").Update("extra", extra).Error; err != nil {
			t.Fatalf("write the tags %s: %v", extra, err)
		}
		target, err = Resolve(ctx, db, personalOwner, entity.ModelTypeChat, "model-caps")
		if err != nil {
			t.Fatalf("Resolve with the tags %s: %v", extra, err)
		}
		if !reflect.DeepEqual(target.Capabilities, want) {
			t.Errorf("the tags %s gave %+v, want %+v", extra, target.Capabilities, want)
		}
	}
}

func TestResolveReadsTheCatalogBehindAStoredProviderName(t *testing.T) {
	// A row stored under the "Mistral OCR" name is served by the Mistral
	// catalog.
	catalogModel, err := dao.GetModelProviderManager().GetModelByName("Mistral", "mistral-large-latest")
	if err != nil || catalogModel.Tools == nil || !catalogModel.Tools.Support {
		t.Fatalf("the Mistral catalog entry of mistral-large-latest = (%+v, %v), want a model that calls tools", catalogModel, err)
	}
	db := openTestDB(t)
	seedPersonalTeam(t, db)
	createRows(t, db,
		&entity.TenantModelProvider{ID: "provider-mistral-ocr", UserID: "user-1", TenantID: "user-1", ProviderName: "Mistral OCR"},
		&entity.TenantModelInstance{ID: "instance-mistral-ocr", ProviderID: "provider-mistral-ocr", InstanceName: "default", APIKey: "{}", Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "model-mistral", ProviderID: "provider-mistral-ocr", InstanceID: "instance-mistral-ocr", ModelName: "mistral-large-latest",
			ModelType: int(entity.ModelTypeChat), Status: "active"},
	)
	target, err := Resolve(t.Context(), db, personalOwner, entity.ModelTypeChat, "model-mistral")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if !target.Capabilities.Tools {
		t.Errorf("tools = false under the %q provider name, want the Mistral catalog's tool support", target.ProviderName)
	}

	// A provider the catalog does not know completes nothing.
	row := &entity.TenantModel{ModelName: "mistral-large-latest", ModelType: int(entity.ModelTypeChat)}
	if capabilities, err := CapabilitiesOf(row, "No Such Provider"); err != nil || !reflect.DeepEqual(capabilities, Capabilities{}) {
		t.Errorf("CapabilitiesOf for an unknown provider = (%+v, %v), want none", capabilities, err)
	}
}

func TestResolveTypesForCatalogOnlyComposite(t *testing.T) {
	db := openTestDB(t)
	joined := entity.TenantMembershipStatusJoined
	createRows(t, db,
		&entity.UserTenant{ID: "user-tenant-m", UserID: "user-1", TenantID: "user-1", Role: "owner", InvitedBy: "user-1", Status: &joined},
		&entity.TenantModelProvider{ID: "provider-mistral-ocr", UserID: "user-1", TenantID: "user-1", ProviderName: "Mistral OCR"},
		&entity.TenantModelInstance{ID: "instance-mistral-ocr", ProviderID: "provider-mistral-ocr", InstanceName: "default", APIKey: "{}", Status: "active", Extra: "{}"},
	)
	if dao.GetModelProviderManager().FindProvider("Mistral") == nil {
		t.Fatal("the provider catalog has no Mistral provider")
	}

	// mistral-ocr-2512 is not enrolled, so its types come from the catalog
	// the stored provider name maps to.
	types, err := ResolveTypes(t.Context(), db, personalOwner, "mistral-ocr-2512@default@Mistral OCR")
	if err != nil {
		t.Fatalf("ResolveTypes: %v", err)
	}
	if len(types) != 1 || types[0] != entity.ModelTypeOCR {
		t.Fatalf("types = %v, want [ocr]", types)
	}
}

func TestNewDriverForBaseURL(t *testing.T) {
	if _, err := NewDriverForBaseURL(nil, "OpenAI", "", "https://x"); err == nil {
		t.Fatal("NewDriverForBaseURL(nil, ...) = nil error, want a missing-driver error")
	}
	provider := dao.GetModelProviderManager().FindProvider("OpenAI")
	if provider == nil {
		t.Fatal("the provider catalog has no OpenAI provider")
	}
	if driver, err := NewDriverForBaseURL(provider.ModelDriver, "OpenAI", "", ""); err != nil || driver != provider.ModelDriver {
		t.Fatalf("NewDriverForBaseURL without endpoint = (%v, %v), want the catalog driver", driver, err)
	}
	driver, err := NewDriverForBaseURL(provider.ModelDriver, "OpenAI", "eu", "https://models.example.com")
	if err != nil {
		t.Fatalf("NewDriverForBaseURL: %v", err)
	}
	if driver == nil || driver == provider.ModelDriver || driver.Name() != provider.ModelDriver.Name() {
		t.Fatalf("NewDriverForBaseURL = %v, want a new instance of the catalog driver", driver)
	}
}

func TestResolveNeedsAStore(t *testing.T) {
	// A caller without a user needs no membership lookup, so the store is the next thing Resolve needs.
	if _, err := Resolve(t.Context(), nil, Caller{TenantID: "user-1"}, entity.ModelTypeChat, "model-1"); !errors.Is(err, ErrConfigUnavailable) {
		t.Fatalf("Resolve without a store: error = %v, want ErrConfigUnavailable", err)
	}
	// A user who is a member of the team is told about the team before the store is missed.
	if _, err := Resolve(t.Context(), nil, Caller{UserID: "user-1", TenantID: "team-1"}, entity.ModelTypeChat, "model-1"); !errors.Is(err, ErrConfigUnavailable) {
		t.Fatalf("Resolve without a store for a member: error = %v, want ErrConfigUnavailable", err)
	}
}
