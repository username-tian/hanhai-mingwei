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

package dao

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"hanhai-mingwei/internal/entity"
)

// openModelAllowedUserTestDB opens a store with the given tables, and only
// those. One without model_allowed_user is what a store that was not migrated
// to it looks like.
func openModelAllowedUserTestDB(t *testing.T, tables ...any) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("failed to acquire sql.DB: %v", err)
	}
	// An in-memory SQLite database is a separate database per connection; one
	// pinned connection keeps every statement on the migrated schema.
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(tables...); err != nil {
		t.Fatalf("failed to migrate: %v", err)
	}
	return db
}

// allowedUsersOf lists the users on a model's allow list, in order. A model
// with no rows has no list.
func allowedUsersOf(t *testing.T, db *gorm.DB, modelID string) []string {
	t.Helper()
	var users []string
	if err := db.Model(&entity.ModelAllowedUser{}).Where("model_id = ?", modelID).Order("user_id").Pluck("user_id", &users).Error; err != nil {
		t.Fatalf("read the allow list of %s: %v", modelID, err)
	}
	if len(users) == 0 {
		return nil
	}
	return users
}

// countModels counts the tenant model rows.
func countModels(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var count int64
	if err := db.Model(&entity.TenantModel{}).Count(&count).Error; err != nil {
		t.Fatalf("count the tenant models: %v", err)
	}
	return count
}

func TestModelAllowedUserDAOReplaceForModel(t *testing.T) {
	db := openModelAllowedUserTestDB(t, &entity.ModelAllowedUser{})
	ctx := t.Context()
	allowDAO := NewModelAllowedUserDAO()

	// Replacing the list of a model that has none writes a row per user.
	if err := allowDAO.ReplaceForModel(ctx, db, "model-1", []string{"member-2", "member-1"}); err != nil {
		t.Fatalf("ReplaceForModel: %v", err)
	}
	if want := []string{"member-1", "member-2"}; !reflect.DeepEqual(allowedUsersOf(t, db, "model-1"), want) {
		t.Fatalf("allow list = %v, want %v", allowedUsersOf(t, db, "model-1"), want)
	}
	var rows []entity.ModelAllowedUser
	if err := db.Where("model_id = ?", "model-1").Order("user_id").Find(&rows).Error; err != nil {
		t.Fatalf("read the rows: %v", err)
	}
	for _, row := range rows {
		if len(row.ID) != 32 || row.CreateTime == nil || row.UpdateTime == nil {
			t.Errorf("row = %+v, want a generated id and timestamps", row)
		}
	}

	// Another model's list is its own.
	if err := allowDAO.ReplaceForModel(ctx, db, "model-2", []string{"member-9"}); err != nil {
		t.Fatalf("ReplaceForModel of model-2: %v", err)
	}
	// A list replaces the model's whole: a user no longer on it loses the row.
	if err := allowDAO.ReplaceForModel(ctx, db, "model-1", []string{"member-3"}); err != nil {
		t.Fatalf("ReplaceForModel again: %v", err)
	}
	if want := []string{"member-3"}; !reflect.DeepEqual(allowedUsersOf(t, db, "model-1"), want) {
		t.Errorf("allow list = %v, want %v: the list it was replaced with", allowedUsersOf(t, db, "model-1"), want)
	}
	if want := []string{"member-9"}; !reflect.DeepEqual(allowedUsersOf(t, db, "model-2"), want) {
		t.Errorf("allow list of model-2 = %v, want %v untouched", allowedUsersOf(t, db, "model-2"), want)
	}

	// An empty list removes the model's rows: the model is everyone's.
	if err := allowDAO.ReplaceForModel(ctx, db, "model-1", nil); err != nil {
		t.Fatalf("ReplaceForModel with no users: %v", err)
	}
	if users := allowedUsersOf(t, db, "model-1"); users != nil {
		t.Errorf("allow list = %v, want no rows", users)
	}

	// The read lists what it was asked for, per model, in a stable order.
	if err := allowDAO.ReplaceForModel(ctx, db, "model-1", []string{"member-3", "member-1"}); err != nil {
		t.Fatalf("ReplaceForModel: %v", err)
	}
	lists, err := allowDAO.UserIDsByModelIDs(ctx, db, []string{"model-1", "model-none"})
	if err != nil || !reflect.DeepEqual(lists, map[string][]string{"model-1": {"member-1", "member-3"}}) {
		t.Fatalf("UserIDsByModelIDs = (%v, %v), want the list of model-1 and nothing of model-none", lists, err)
	}
	if lists, err = allowDAO.UserIDsByModelIDs(ctx, db, nil); err != nil || lists == nil || len(lists) != 0 {
		t.Fatalf("UserIDsByModelIDs without models = (%#v, %v), want no lists and no error", lists, err)
	}
}

func TestModelAllowedUserIsUniquePerModelAndUser(t *testing.T) {
	db := openModelAllowedUserTestDB(t, &entity.ModelAllowedUser{})
	if err := db.Create(&entity.ModelAllowedUser{ID: "allow-1", ModelID: "model-1", UserID: "member-1"}).Error; err != nil {
		t.Fatalf("seed the allow list: %v", err)
	}
	if err := db.Create(&entity.ModelAllowedUser{ID: "allow-2", ModelID: "model-1", UserID: "member-1"}).Error; err == nil {
		t.Error("a second row for the same model and user was stored, want the pair unique")
	}
	// The same user is on the lists of other models.
	if err := db.Create(&entity.ModelAllowedUser{ID: "allow-3", ModelID: "model-2", UserID: "member-1"}).Error; err != nil {
		t.Errorf("a user on the list of another model: %v", err)
	}
}

func TestStartupMigrationsCreateTheAllowListTable(t *testing.T) {
	// The allow list is read whenever a model is resolved for a call, like the
	// usage and the quota. A server whose store never ran the data-model
	// migration creates the table itself at startup.
	db := openModelAllowedUserTestDB(t)
	if db.Migrator().HasTable(&entity.ModelAllowedUser{}) {
		t.Fatal("the allow list table exists before any migration")
	}
	if err := autoMigrateRuntimeModels(t.Context(), db); err != nil {
		t.Fatalf("autoMigrateRuntimeModels: %v", err)
	}
	if !db.Migrator().HasTable(&entity.ModelAllowedUser{}) {
		t.Fatal("the startup migration did not create the allow list table")
	}

	// The data-model migration lists it too.
	want := reflect.TypeOf(&entity.ModelAllowedUser{})
	for _, model := range autoMigrateModels() {
		if reflect.TypeOf(model) == want {
			return
		}
	}
	t.Error("the data-model migration does not list the allow list table")
}

func TestModelAllowedUserDAOOnAStoreWithoutTheTable(t *testing.T) {
	// A store that was not migrated to the table cannot say who may use a
	// model. The list is reported as unreadable, never as empty, and a model
	// is kept rather than deleted behind a list that may restrict it.
	db := openModelAllowedUserTestDB(t, &entity.TenantModel{})
	ctx := t.Context()
	allowDAO := NewModelAllowedUserDAO()

	if lists, err := allowDAO.UserIDsByModelIDs(ctx, db, []string{"model-1"}); err == nil || lists != nil {
		t.Fatalf("UserIDsByModelIDs = (%v, %v), want the read's failure and no lists", lists, err)
	}
	if err := allowDAO.DeleteByModelIDs(ctx, db, []string{"model-1"}); err == nil {
		t.Fatal("DeleteByModelIDs without the table: error = nil, want the failure")
	}
	seedTenantModel(t, db, &entity.TenantModel{ID: "model-1", ModelName: "m", ModelType: int(entity.ModelTypeChat), ProviderID: "provider-1", InstanceID: "instance-1", Status: "active"})
	if rows, err := NewTenantModelDAO().DeleteByIDs(ctx, db, []string{"model-1"}); err == nil || rows != 0 {
		t.Fatalf("DeleteByIDs without the table = (%d, %v), want the model kept and the failure", rows, err)
	}
	if count := countModels(t, db); count != 1 {
		t.Errorf("tenant models = %d, want the model kept", count)
	}
}

func TestModelAllowedUserDAOReportsAReadThatFails(t *testing.T) {
	// With the table there, a read that fails is not an answer of "no allow
	// list".
	db := openModelAllowedUserTestDB(t, &entity.ModelAllowedUser{})
	const failAllowList = "test:fail_allow_list_read"
	if err := db.Callback().Query().Before("gorm:query").Register(failAllowList, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "model_allowed_user" {
			_ = tx.AddError(errors.New("the allow list store is down"))
		}
	}); err != nil {
		t.Fatalf("register the failing read: %v", err)
	}
	t.Cleanup(func() { _ = db.Callback().Query().Remove(failAllowList) })

	lists, err := NewModelAllowedUserDAO().UserIDsByModelIDs(t.Context(), db, []string{"model-1"})
	if err == nil || lists != nil || !strings.Contains(err.Error(), "the allow list store is down") {
		t.Fatalf("UserIDsByModelIDs = (%v, %v), want the read's failure and no lists", lists, err)
	}
}

func TestTenantModelDAODeletesTakeTheAllowListsAlong(t *testing.T) {
	db := openModelAllowedUserTestDB(t, &entity.TenantModel{}, &entity.ModelAllowedUser{})
	ctx := t.Context()
	// Each model has a user on its allow list.
	seed := func(id, instanceID string) {
		t.Helper()
		seedTenantModel(t, db, &entity.TenantModel{ID: id, ModelName: "m", ModelType: int(entity.ModelTypeChat), ProviderID: "provider-1", InstanceID: instanceID, Status: "active"})
		if err := NewModelAllowedUserDAO().ReplaceForModel(ctx, db, id, []string{"member-1"}); err != nil {
			t.Fatalf("seed the allow list of %s: %v", id, err)
		}
	}
	seed("model-1", "instance-1")
	seed("model-2", "instance-1")
	seed("model-3", "instance-2")
	modelDAO := NewTenantModelDAO()

	if rows, err := modelDAO.DeleteByModelIDAndProviderIDAndInstanceID(ctx, db, "model-1", "provider-1", "instance-1"); err != nil || rows != 1 {
		t.Fatalf("DeleteByModelIDAndProviderIDAndInstanceID = (%d, %v), want the one row deleted", rows, err)
	}
	if users := allowedUsersOf(t, db, "model-1"); users != nil {
		t.Errorf("allow list of the deleted model-1 = %v, want its rows gone", users)
	}
	if want := []string{"member-1"}; !reflect.DeepEqual(allowedUsersOf(t, db, "model-2"), want) {
		t.Errorf("allow list of model-2 = %v, want %v: the model is still there", allowedUsersOf(t, db, "model-2"), want)
	}

	if rows, err := modelDAO.DeleteByIDs(ctx, db, []string{"model-2", "missing"}); err != nil || rows != 1 {
		t.Fatalf("DeleteByIDs = (%d, %v), want the one existing row deleted", rows, err)
	}
	if users := allowedUsersOf(t, db, "model-2"); users != nil {
		t.Errorf("allow list of the deleted model-2 = %v, want its rows gone", users)
	}

	if rows, err := modelDAO.DeleteByInstanceIDs(ctx, db, []string{"instance-2"}); err != nil || rows != 1 {
		t.Fatalf("DeleteByInstanceIDs = (%d, %v), want the one row deleted", rows, err)
	}
	if users := allowedUsersOf(t, db, "model-3"); users != nil {
		t.Errorf("allow list of the deleted model-3 = %v, want its rows gone", users)
	}
	var left int64
	if err := db.Model(&entity.ModelAllowedUser{}).Count(&left).Error; err != nil || left != 0 {
		t.Errorf("allow list rows left = %d (%v), want none behind deleted models", left, err)
	}
}

func TestTenantModelDAOStaysWhenItsAllowListCannotBeRemoved(t *testing.T) {
	db := openModelAllowedUserTestDB(t, &entity.TenantModel{}, &entity.ModelAllowedUser{})
	ctx := t.Context()
	seedTenantModel(t, db, &entity.TenantModel{ID: "model-1", ModelName: "m", ModelType: int(entity.ModelTypeChat), ProviderID: "provider-1", InstanceID: "instance-1", Status: "active"})
	if err := NewModelAllowedUserDAO().ReplaceForModel(ctx, db, "model-1", []string{"member-1"}); err != nil {
		t.Fatalf("seed the allow list: %v", err)
	}

	cause := errors.New("the allow list store is down")
	const failAllowList = "test:fail_allow_list_delete"
	if err := db.Callback().Delete().Before("gorm:delete").Register(failAllowList, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "model_allowed_user" {
			_ = tx.AddError(cause)
		}
	}); err != nil {
		t.Fatalf("register the failing delete: %v", err)
	}
	t.Cleanup(func() { _ = db.Callback().Delete().Remove(failAllowList) })

	if _, err := NewTenantModelDAO().DeleteByIDs(ctx, db, []string{"model-1"}); !errors.Is(err, cause) {
		t.Fatalf("DeleteByIDs: error = %v, want the failure of the allow list's removal", err)
	}
	// A model is not left without the list that restricts it.
	if count := countModels(t, db); count != 1 {
		t.Errorf("tenant models = %d, want the model kept", count)
	}
	if want := []string{"member-1"}; !reflect.DeepEqual(allowedUsersOf(t, db, "model-1"), want) {
		t.Errorf("allow list = %v, want %v kept", allowedUsersOf(t, db, "model-1"), want)
	}
}
