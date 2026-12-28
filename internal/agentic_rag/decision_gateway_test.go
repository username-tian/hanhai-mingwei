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

package agentic_rag

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/gateway/gatewaytest"
)

// The judge asks its model through the model gateway: a model the operator
// saved as the run's own caller, and the model the environment gives as one
// given inline. The judge tests run against the real gateway over a test
// store, with the judge's provider behind it.

// judgeGateway is the model gateway the judge is asked through, over the
// store a test seeds its models in, with the judge's provider behind it.
type judgeGateway struct {
	db      *gorm.DB
	vendor  *gatewaytest.Vendor
	gateway *gatewaytest.Gateway
}

// judgeGateways holds the gateway started for a test, so that a test which
// builds its judge more than once still asks the one gateway.
var judgeGateways sync.Map

// providerCatalog is the provider catalog, read once for the process's tests.
// It is the same for every store a test opens, and reading it is the slowest
// part of opening one.
var providerCatalog struct {
	sync.Once
	err error
}

// judgeGatewayFor starts the model gateway for the test, once: the store with
// the tables the gateway and a model's rows need, which this process's dao.DB
// is pointed at, and a vendor for the judge's provider.
func judgeGatewayFor(t *testing.T) *judgeGateway {
	t.Helper()
	if started, ok := judgeGateways.Load(t); ok {
		return started.(*judgeGateway)
	}
	providerCatalog.Do(func() { providerCatalog.err = models.InitProviderManager("../../conf/models") })
	if providerCatalog.err != nil {
		t.Fatalf("load model providers: %v", providerCatalog.err)
	}
	t.Setenv(common.EnvAllowAnyHost, "true")
	// A unique name per test: a bare ":memory:" is shared across gorm.Open calls
	// in this driver, so rows from one test would collide with the next.
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(append([]any{
		&entity.Tenant{},
		&entity.UserTenant{},
		&entity.Chat{},
		&entity.TenantModelProvider{},
		&entity.TenantModelInstance{},
		&entity.TenantModel{},
	}, gatewaytest.Tables...)...); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })
	started := &judgeGateway{db: db, vendor: gatewaytest.NewVendor(t), gateway: gatewaytest.Start(t, db)}
	judgeGateways.Store(t, started)
	t.Cleanup(func() { judgeGateways.Delete(t) })
	return started
}

// judgeAnswer is the judge's provider answering a decision request: every
// question of the request with the noul value of its phrasing, or with status
// and nothing else. What the request was is kept in seen, with the scheme its
// credential was sent under.
func judgeAnswer(nouls []float64, status int, seen *map[string]any) gatewaytest.Script {
	return func(w http.ResponseWriter, r *http.Request, body map[string]any) {
		if seen != nil {
			request := make(map[string]any, len(body)+2)
			for key, value := range body {
				request[key] = value
			}
			scheme, _, _ := strings.Cut(r.Header.Get("Authorization"), " ")
			request["_auth"], request["_path"] = scheme, r.URL.Path
			*seen = request
		}
		if status != http.StatusOK {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"error":{"message":"nope"}}`))
			return
		}
		// Answer whatever keys the request asked for: a batch carries one key per
		// (passage, phrasing), so an answer to a fixed t0..t3 would look like
		// "every passage came back unanswered" to the batched caller.
		answers := map[string]any{}
		if questions, ok := body["questions"].(map[string]any); ok {
			for key := range questions {
				var i, j int
				if _, err := fmt.Sscanf(key, "p%d_t%d", &i, &j); err != nil {
					continue
				}
				if j < 0 || j >= len(nouls) {
					continue
				}
				answers[key] = map[string]any{"type": "noul", "noul": nouls[j]}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"answers": answers,
			"usage":   map[string]any{"input_tokens": 618},
		})
	}
}

// seedDecisionModel saves a decision model for a team, served by an instance
// of its provider at the vendor's address under /v1, and names the rows. The
// instance holds the credential the gateway sends the vendor; no test reads it.
func (g *judgeGateway) seedDecisionModel(t *testing.T, tenantID, modelName string, modelType int) (providerID, instanceID, modelID string) {
	t.Helper()
	tag := strings.ReplaceAll(t.Name(), "/", "-")
	providerID = fmt.Sprintf("prov-%s-%s", tag, tenantID)
	instanceID = fmt.Sprintf("inst-%s-%s", tag, modelName)
	modelID = fmt.Sprintf("model-%s-%s", tag, modelName)
	provider := entity.TenantModelProvider{ID: providerID, ProviderName: "SystemOne", TenantID: tenantID, UserID: tenantID}
	if err := g.db.Where("tenant_id = ? AND provider_name = ?", tenantID, "SystemOne").FirstOrCreate(&provider).Error; err != nil {
		t.Fatalf("seed provider: %v", err)
	}
	providerID = provider.ID
	for _, row := range []any{
		&entity.TenantModelInstance{ID: instanceID, InstanceName: "qwen", ProviderID: providerID, APIKey: "key-" + modelName, Status: "active",
			Extra: `{"base_url":"` + g.vendor.URL() + `/v1"}`},
		&entity.TenantModel{ID: modelID, ModelName: modelName, ProviderID: providerID, InstanceID: instanceID, ModelType: modelType, Status: "active"},
	} {
		if err := g.db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}
	return providerID, instanceID, modelID
}
