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

package component

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"sync"
	"testing"

	"gorm.io/gorm"

	"hanhai-mingwei/internal/agent/canvas"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/gateway/gatewaytest"
	"hanhai-mingwei/internal/permission"
)

// The model gateway a test runs a canvas node against. It is the real gateway
// over the test's store, with a vendor behind it: the node resolves its model
// through the gateway, the gateway calls the vendor with the instance's
// credential, and the test reads what reached the vendor.

// gatewayTeam is the team whose models a test seeds, and the team a canvas
// run of the test belongs to. gatewayOwner is the team's owner, whose model
// configuration the team's models are.
const (
	gatewayTeam  = "tenant-1"
	gatewayOwner = "owner-1"
	// gatewayKey is the key a seeded instance holds. The gateway sends it to
	// the vendor; no node reads it.
	gatewayKey = "stored-key"
)

type modelGateway struct {
	vendor  *gatewaytest.Vendor
	gateway *gatewaytest.Gateway
	db      *gorm.DB
	// providers and instances are the rows saved so far, by name: a provider
	// is saved once for the team's owner, and an instance once per name.
	providers map[string]string
	instances map[string]string
}

// providerCatalog is the provider catalog, read once for the process's tests.
// It is the same for every store a test opens, and reading it is the slowest
// part of opening one.
var providerCatalog struct {
	sync.Once
	err error
}

// startModelGateway opens the store, points the process's dao.DB and model
// gateway client at it, and starts the gateway over it with a vendor behind.
func startModelGateway(t *testing.T) *modelGateway {
	t.Helper()
	setupAllowAnyHost(t, true)
	providerCatalog.Do(func() { providerCatalog.err = models.InitProviderManager("../../../conf/models") })
	if providerCatalog.err != nil {
		t.Fatalf("InitProviderManager: %v", providerCatalog.err)
	}
	db := setupComponentTestDB(t)
	joined := entity.TenantMembershipStatusJoined
	// A model is resolved as the team's, through its owner's configuration.
	owner := &entity.UserTenant{ID: "membership-owner", UserID: gatewayOwner, TenantID: gatewayTeam, Role: string(permission.RoleOwner), Status: &joined}
	if err := db.Create(owner).Error; err != nil {
		t.Fatalf("seed %T: %v", owner, err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("acquire sql.DB: %v", err)
	}
	// An in-memory SQLite database is a separate database per connection; one
	// pinned connection keeps every query, the gateway's included, on the
	// migrated schema.
	sqlDB.SetMaxOpenConns(1)
	pushComponentDB(t, db)
	return &modelGateway{
		vendor: gatewaytest.NewVendor(t), db: db, gateway: gatewaytest.Start(t, db),
		providers: map[string]string{}, instances: map[string]string{},
	}
}

// seededModel is a model a test saves for the team.
type seededModel struct {
	// ID is the tenant model's id, which is the reference a canvas node uses.
	ID string
	// Provider is the provider as the catalog names it.
	Provider string
	// ModelName is the model as its provider knows it.
	ModelName string
	ModelType entity.ModelType
	// Extra is the model row's own settings, as JSON.
	Extra string
	// Instance names the provider instance serving the model. It is "default"
	// when empty.
	Instance string
	// BaseURL is the address of the instance, saved with the instance the
	// first time it is named. It is the vendor's when empty.
	BaseURL string
}

// seedModel saves a model of the team's, served by an instance of its
// provider. The instance holds gatewayKey, which stays with the gateway.
func (g *modelGateway) seedModel(t *testing.T, m seededModel) {
	t.Helper()
	if m.Instance == "" {
		m.Instance = "default"
	}
	providerID, instanceID := g.saveInstance(t, m.Provider, m.Instance, m.BaseURL)
	row := &entity.TenantModel{ID: m.ID, ProviderID: providerID, InstanceID: instanceID, ModelName: m.ModelName, ModelType: int(m.ModelType), Status: "active", Extra: m.Extra}
	if err := g.db.Create(row).Error; err != nil {
		t.Fatalf("seed %T: %v", row, err)
	}
}

// saveInstance makes sure the team's owner has the provider, and the provider
// an instance of that name at baseURL, and names both rows.
func (g *modelGateway) saveInstance(t *testing.T, provider, instance, baseURL string) (providerID, instanceID string) {
	t.Helper()
	providerID, saved := g.providers[provider]
	if !saved {
		providerID = fmt.Sprintf("provider-%d", len(g.providers)+1)
		row := &entity.TenantModelProvider{ID: providerID, UserID: gatewayOwner, TenantID: gatewayTeam, ProviderName: provider}
		if err := g.db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
		g.providers[provider] = providerID
	}
	instanceID, saved = g.instances[provider+"/"+instance]
	if !saved {
		if baseURL == "" {
			baseURL = g.vendor.URL()
		}
		instanceID = fmt.Sprintf("instance-%d", len(g.instances)+1)
		row := &entity.TenantModelInstance{ID: instanceID, ProviderID: providerID, InstanceName: instance, APIKey: gatewayKey, Status: "active",
			Extra: `{"base_url":"` + baseURL + `"}`}
		if err := g.db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
		g.instances[provider+"/"+instance] = instanceID
	}
	return providerID, instanceID
}

// seedMember makes user a member of the team.
func (g *modelGateway) seedMember(t *testing.T, userID string) {
	t.Helper()
	joined := entity.TenantMembershipStatusJoined
	member := &entity.UserTenant{ID: "membership-" + userID, UserID: userID, TenantID: gatewayTeam, Role: string(permission.RoleNormal), Status: &joined}
	if err := g.db.Create(member).Error; err != nil {
		t.Fatalf("seed %T: %v", member, err)
	}
}

// stubModelID is the model the tests that stub the chat invoker name. A node
// asks the model gateway what it may do with its model before it asks the
// invoker anything, so the model is a saved one the gateway answers for.
const stubModelID = "6123456789abcdef0123456789abcdef"

// stubModelGateway is the store of a test that stubs the chat invoker, with
// stubModelID saved in it and the model gateway serving it.
func stubModelGateway(t *testing.T) *modelGateway {
	t.Helper()
	g := startModelGateway(t)
	g.seedModel(t, seededModel{ID: stubModelID, Provider: "OpenAI-API-Compatible", ModelName: "echo", ModelType: entity.ModelTypeChat, Extra: `{"max_tokens":128000}`})
	return g
}

// stubRun is the context a test that stubs the chat invoker gives a node: a
// caller of the team, carrying no canvas state, as the bare context it
// replaces carried none. The gateway resolves a model for a team and for
// nobody else.
func stubRun(t *testing.T) context.Context {
	t.Helper()
	return permission.WithIdentity(t.Context(), "", gatewayTeam)
}

// gatewayRun is a canvas run of the team, by nobody in particular: its state
// names the team, as a canvas run's state does.
func gatewayRun() context.Context {
	return stateWithTenant(gatewayTeam)
}

// gatewayRunAs is a canvas run of the team by one of its users.
func gatewayRunAs(userID string) context.Context {
	state := canvas.NewCanvasState("run-1", "task-1")
	state.Sys["tenant_id"] = gatewayTeam
	state.Sys["user_id"] = userID
	return canvas.WithState(context.Background(), state)
}

// decisionAnswer is the vendor's answer to a decision request: one probability
// per question key, in the order the questions were asked.
func decisionAnswer(probabilities ...float64) gatewaytest.Script {
	return func(w http.ResponseWriter, _ *http.Request, body map[string]any) {
		questions, _ := body["questions"].(map[string]any)
		keys := make([]string, 0, len(questions))
		for key := range questions {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		answers := map[string]any{}
		for i, key := range keys {
			probability := 0.1
			if i < len(probabilities) {
				probability = probabilities[i]
			}
			answers[key] = map[string]any{"type": "noul", "noul": probability}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"answers": answers})
	}
}
