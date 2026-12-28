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

package canvas

import (
	"sync"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/gateway/gatewaytest"
	"hanhai-mingwei/internal/permission"
)

// A node asks the model gateway what it may do with its model before it asks
// the chat invoker, which is the seam a test of the canvas stubs. A test that
// stubs the invoker still names a model the gateway has, as a run of the team
// the model is saved for.

const (
	// gatewayTeam is the team whose model a test's canvas names.
	gatewayTeam = "tenant-gateway"
	// gatewayModel is the chat model a test's canvas names.
	gatewayModel = "9123456789abcdef0123456789abcdef"
)

// providerCatalog is the provider catalog, read once for the process's tests.
// It is the same for every store a test opens, and reading it is the slowest
// part of opening one.
var providerCatalog struct {
	sync.Once
	err error
}

// startModelGateway opens a store with gatewayModel saved for gatewayTeam, and
// points this process's dao.DB and model gateway client at the gateway over
// it. Both are put back when the test ends. Nothing is behind the model: a
// test that reaches a provider starts a vendor of its own and saves a model at
// it.
func startModelGateway(t *testing.T) {
	t.Helper()
	t.Setenv(common.EnvAllowAnyHost, "true")
	providerCatalog.Do(func() { providerCatalog.err = models.InitProviderManager("../../../conf/models") })
	if providerCatalog.err != nil {
		t.Fatalf("InitProviderManager: %v", providerCatalog.err)
	}
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("acquire sql.DB: %v", err)
	}
	// An in-memory SQLite database is a separate database per connection; one
	// pinned connection keeps every query, the gateway's included, on the
	// migrated schema.
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&entity.UserTenant{}, &entity.TenantModelProvider{}, &entity.TenantModelInstance{}, &entity.TenantModel{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	gatewaytest.Migrate(t, db)
	joined := entity.TenantMembershipStatusJoined
	for _, row := range []any{
		&entity.UserTenant{ID: "membership-owner", UserID: "owner-gateway", TenantID: gatewayTeam, Role: string(permission.RoleOwner), Status: &joined},
		&entity.TenantModelProvider{ID: "provider-gateway", UserID: "owner-gateway", TenantID: gatewayTeam, ProviderName: "OpenAI-API-Compatible"},
		&entity.TenantModelInstance{ID: "instance-gateway", ProviderID: "provider-gateway", InstanceName: "default", APIKey: "stored-key", Status: "active",
			Extra: `{"base_url":"http://127.0.0.1:9/v1"}`},
		&entity.TenantModel{ID: gatewayModel, ProviderID: "provider-gateway", InstanceID: "instance-gateway", ModelName: "echo",
			ModelType: int(entity.ModelTypeChat), Status: "active", Extra: `{"max_tokens":128000}`},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}
	previous := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = previous })
	gatewaytest.Start(t, db)
}
