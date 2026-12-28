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

package docgen

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/docgen/clientsvc"
	"hanhai-mingwei/internal/docgen/clientsvc/clientsvctest"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/gateway/gatewaytest"
	"hanhai-mingwei/internal/permission"
)

// The whole pipeline with nothing of the model side faked in this process:
// the model gateway is the real one over a test store, and a vendor is behind
// it. What the test reads is what reached the vendor.

// gatewayModel is the team's chat model, saved as one that reads images, and
// plainModel is another of the team's that is not.
const (
	gatewayModel = "923456789abcdef0123456789abcdef"
	plainModel   = "923456789abcdef0123456789abcdee"
)

var providerCatalog struct {
	sync.Once
	err error
}

// startModelGateway opens a store with gatewayModel saved for the team
// teamContext names, and points this process's model gateway client at the
// gateway over it. Both are put back when the test ends.
func startModelGateway(t *testing.T, vendor *gatewaytest.Vendor) {
	t.Helper()
	t.Setenv(common.EnvAllowAnyHost, "true")
	providerCatalog.Do(func() { providerCatalog.err = models.InitProviderManager("../../conf/models") })
	if providerCatalog.err != nil {
		t.Fatalf("InitProviderManager: %v", providerCatalog.err)
	}
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{TranslateError: true, Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("acquire sql.DB: %v", err)
	}
	// One pinned connection keeps every query, the gateway's included, on the
	// one in-memory database.
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&entity.UserTenant{}, &entity.TenantModelProvider{}, &entity.TenantModelInstance{}, &entity.TenantModel{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	gatewaytest.Migrate(t, db)
	joined := entity.TenantMembershipStatusJoined
	for _, row := range []any{
		&entity.UserTenant{ID: "membership-owner", UserID: "owner-gateway", TenantID: "tenant-1", Role: string(permission.RoleOwner), Status: &joined},
		&entity.UserTenant{ID: "membership-caller", UserID: "user-1", TenantID: "tenant-1", Role: string(permission.RoleNormal), Status: &joined},
		&entity.TenantModelProvider{ID: "provider-gateway", UserID: "owner-gateway", TenantID: "tenant-1", ProviderName: "OpenAI-API-Compatible"},
		&entity.TenantModelInstance{ID: "instance-gateway", ProviderID: "provider-gateway", InstanceName: "default", APIKey: "stored-key", Status: "active",
			Extra: `{"base_url":"` + vendor.URL() + `"}`},
		// A capability tag is a string or a number, as the model form saves it.
		&entity.TenantModel{ID: gatewayModel, ProviderID: "provider-gateway", InstanceID: "instance-gateway", ModelName: "writer",
			ModelType: int(entity.ModelTypeChat), Status: "active", Extra: `{"max_tokens":128000,"vision":"true"}`},
		&entity.TenantModel{ID: plainModel, ProviderID: "provider-gateway", InstanceID: "instance-gateway", ModelName: "writer",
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

// TestARequestWithoutATeamResolvesTheUsersOwnModels verifies the HTTP route's
// case: a logged-in user's token names the user alone, and the model the
// gateway resolves is the one of the user's own team — the team the document
// is accounted to. A request that names a team keeps it.
func TestARequestWithoutATeamResolvesTheUsersOwnModels(t *testing.T) {
	vendor := gatewaytest.NewVendor(t)
	vendor.Script(func(w http.ResponseWriter, r *http.Request, body map[string]any) {
		model, _ := body["model"].(string)
		answer(w, model, `{"theme":"navy","slides":[{"title":"A","bullets":["x"]}]}`, 20)
	})
	startModelGateway(t, vendor)
	joined := entity.TenantMembershipStatusJoined
	// The caller's own team: user-1 owns it, its configuration is user-1's, and
	// a default chat model is set.
	if err := dao.DB.Create(&entity.UserTenant{ID: "membership-personal", UserID: "user-1", TenantID: "user-1", Role: string(permission.RoleOwner), Status: &joined}).Error; err != nil {
		t.Fatalf("seed personal membership: %v", err)
	}
	if err := dao.DB.Create(&entity.TenantModelProvider{ID: "provider-personal", UserID: "user-1", TenantID: "user-1", ProviderName: "OpenAI-API-Compatible"}).Error; err != nil {
		t.Fatalf("seed the personal provider: %v", err)
	}
	if err := dao.DB.Create(&entity.TenantModelInstance{ID: "instance-personal", ProviderID: "provider-personal", InstanceName: "default", APIKey: "stored-key", Status: "active",
		Extra: `{"base_url":"` + vendor.URL() + `"}`}).Error; err != nil {
		t.Fatalf("seed the personal instance: %v", err)
	}
	modelDefault := entity.TenantModel{ID: "personal-default", ProviderID: "provider-personal", InstanceID: "instance-personal", ModelName: "writer",
		ModelType: int(entity.ModelTypeChat), Status: "active", Extra: `{"max_tokens":128000}`}
	if err := dao.DB.Create(&modelDefault).Error; err != nil {
		t.Fatalf("seed personal default model: %v", err)
	}
	ref := "personal-default"
	if err := dao.DB.Model(&entity.UserTenant{}).Where("user_id = ? AND tenant_id = ?", "user-1", "user-1").
		Updates(map[string]any{"tenant_llm_id": &ref, "llm_id": "writer@instance-gateway@OpenAI-API-Compatible"}).Error; err != nil {
		t.Fatalf("set the personal default: %v", err)
	}
	userOnly := permission.WithIdentity(context.Background(), "user-1", "")
	writer, err := (Gateway{}).Writer(userOnly, "")
	if err != nil {
		t.Fatalf("a request without a team opens the user's own default model: %v", err)
	}
	if writer.Info() == nil || writer.Info().ID != "personal-default" {
		t.Fatalf("the model opened = %+v, want the personal default", writer.Info())
	}
	// A request that names a team is resolved in that team, not the user's own.
	if _, err := (Gateway{}).Writer(permission.WithIdentity(context.Background(), "user-1", "tenant-1"), gatewayModel); err != nil {
		t.Fatalf("a request that names a team opens its model: %v", err)
	}
}

// answer is one completion as the OpenAI-compatible vendor writes it.
func answer(w http.ResponseWriter, model string, content string, completionTokens int) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"id": "chatcmpl-vendor", "object": "chat.completion", "model": model,
		"choices": []any{map[string]any{"index": 0, "finish_reason": "stop", "message": map[string]any{"role": "assistant", "content": content}}},
		"usage":   map[string]any{"prompt_tokens": 11, "completion_tokens": completionTokens, "total_tokens": 11 + completionTokens},
	})
}

// vendorPlan is the plan the vendor gives of a deck asked for ten pages: a
// cover and nine content pages.
var vendorPlan = func() string {
	pages := make([]string, 0, 10)
	for i := 1; i <= 10; i++ {
		title, layout := "第 "+strconv.Itoa(i)+" 页", "bullets"
		if i == 1 {
			title, layout = "封面", "cover"
		}
		pages = append(pages, `{"title":"`+title+`","layout":"`+layout+`","point":"这一页讲什么"}`)
	}
	return `{"pages":[` + strings.Join(pages, ",") + `]}`
}()

func TestThePipelineRunsThroughTheModelGateway(t *testing.T) {
	service := clientsvctest.Start(t)
	service.Report(tooDense())
	vendor := gatewaytest.NewVendor(t)
	// What the vendor is asked, and what it answers. The first answer to the
	// writing is cut off: it used up everything the model was allowed to write.
	var asked []map[string]any
	vendor.Script(func(w http.ResponseWriter, r *http.Request, body map[string]any) {
		asked = append(asked, body)
		messages, _ := body["messages"].([]any)
		model, _ := body["model"].(string)
		first, _ := messages[0].(map[string]any)
		switch said, _ := first["content"].(string); {
		case said == "":
			// Pages are shown to the model: the message is text and images.
			answer(w, model, fixture(t, "revise-critique.json"), 300)
		case strings.HasPrefix(said, deckPlannerOpening):
			// The deck was asked for ten pages or so: it is planned first.
			answer(w, model, vendorPlan, 300)
		case strings.Contains(said, changesRule):
			answer(w, model, fixture(t, "revise-wrong-closer.txt"), 2000)
		case len(messages) > 2:
			answer(w, model, fixture(t, "deck-fenced.txt"), 900)
		default:
			answer(w, model, `{"theme":"navy","slides":[{"title":"A","bullets":["x"`, contentTokens)
		}
	})
	startModelGateway(t, vendor)
	g := &Generator{Service: clientsvc.Default(), Models: Gateway{Vision: func(context.Context) ([]string, error) {
		return []string{gatewayModel}, nil
	}}}
	result, err := g.Generate(teamContext(t), Request{Text: whatWasAsked, Model: gatewayModel})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	// Five calls reached the vendor: the plan, the cut-off answer, the answer
	// to the retry, the critique of the pages, and the revision.
	if len(asked) != 5 {
		t.Fatalf("the vendor was asked %d times; notes %v", len(asked), result.Notes)
	}
	if asked[0]["max_tokens"] != float64(planTokens) {
		t.Fatalf("what the model was allowed to write of the plan: max_tokens %v", asked[0]["max_tokens"])
	}
	retry := asked[2]["messages"].([]any)
	if len(retry) != 4 || !strings.Contains(retry[3].(map[string]any)["content"].(string), "被截断") {
		t.Fatalf("the retry does not say the answer was cut off: %+v", retry)
	}
	if asked[2]["max_tokens"] != float64(contentTokens) {
		t.Fatalf("what the model was allowed to write: max_tokens %v", asked[2]["max_tokens"])
	}
	shown := asked[3]["messages"].([]any)[0].(map[string]any)["content"].([]any)
	if len(shown) != 4 {
		t.Fatalf("the model was shown %d parts, want a text and three pages: %+v", len(shown), shown)
	}
	for _, part := range shown[1:] {
		image := part.(map[string]any)["image_url"].(map[string]any)["url"].(string)
		if !strings.HasPrefix(image, "data:image/png;base64,") {
			t.Fatalf("a page did not reach the vendor as an image: %s", image)
		}
	}
	if result.Content.Theme != "fresh" || result.Rounds != 1 || !result.Checkup.OK || len(result.Changes) != 6 || string(result.File) != "the pptx file" {
		t.Fatalf("theme %q, rounds %d, checkup %+v, changes %+v, file %q", result.Content.Theme, result.Rounds, result.Checkup, result.Changes, result.File)
	}
	if vendor.Authorizations()[0] != "Bearer stored-key" {
		t.Fatalf("the vendor was not reached with the instance's key: %v", vendor.Authorizations())
	}
	// A team with no model that reads images has no critic: the gateway says
	// of each model whether it reads images, whatever it is called.
	g.Models = Gateway{Vision: func(context.Context) ([]string, error) { return nil, nil }}
	if critic, err := g.Models.Critic(teamContext(t)); err != nil || critic != nil {
		t.Fatalf("a critic was found where none was offered: %v, %v", critic, err)
	}
	g.Models = Gateway{Vision: func(context.Context) ([]string, error) { return []string{"no-such-model"}, nil }}
	if critic, err := g.Models.Critic(teamContext(t)); err != nil || critic != nil {
		t.Fatalf("a model that is not there was made the critic: %v, %v", critic, err)
	}
	// Of two models of the team, the one without the tag is passed over.
	g.Models = Gateway{Vision: func(context.Context) ([]string, error) { return []string{plainModel}, nil }}
	if critic, err := g.Models.Critic(teamContext(t)); err != nil || critic != nil {
		t.Fatalf("a model that reads no images was made the critic: %v, %v", critic, err)
	}
	g.Models = Gateway{Vision: func(context.Context) ([]string, error) { return []string{plainModel, gatewayModel}, nil }}
	critic, err := g.Models.Critic(teamContext(t))
	if err != nil || critic == nil || critic.Info().ID != gatewayModel {
		t.Fatalf("the critic is not the model that reads images: %v, %v", critic, err)
	}
	// The thinking switch is passed on as the request asked for it.
	vendor.Script(func(w http.ResponseWriter, r *http.Request, body map[string]any) {
		asked = append(asked, body)
		messages, _ := body["messages"].([]any)
		model, _ := body["model"].(string)
		first, _ := messages[0].(map[string]any)
		said, _ := first["content"].(string)
		if said == "" {
			answer(w, model, fixture(t, "revise-critique.json"), 300)
			return
		}
		if strings.HasPrefix(said, deckPlannerOpening) {
			answer(w, model, vendorPlan, 300)
			return
		}
		answer(w, model, fixture(t, "deck-fenced.txt"), 900)
	})
	if _, err := g.Generate(teamContext(t), Request{Text: whatWasAsked, Model: gatewayModel, Thinking: true}); err != nil {
		t.Fatalf("Generate with thinking: %v", err)
	}
	// The gateway writes the switch in the provider's own dialect.
	last := asked[len(asked)-1]
	if thinking, _ := last["thinking"].(map[string]any); thinking["type"] != "enabled" {
		t.Fatalf("the thinking switch did not reach the vendor switched on: %v", last["thinking"])
	}
	if thinking, _ := asked[0]["thinking"].(map[string]any); thinking["type"] != "disabled" {
		t.Fatalf("thinking was not told to be off where it was switched off: %v", asked[0]["thinking"])
	}
}
