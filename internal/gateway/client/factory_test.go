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

package client_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/gateway"
	"hanhai-mingwei/internal/gateway/client"
	"hanhai-mingwei/internal/gateway/gatewaytest"
	"hanhai-mingwei/internal/gateway/protocol"
	"hanhai-mingwei/internal/modelconfig"
	"hanhai-mingwei/internal/permission"
)

// The model factory is the main service's one way into a model. These tests
// are a call site's view of it: the real gateway over a store, a provider's
// endpoint behind it, and what reaches each of them.

const (
	team      = "team-factory"
	owner     = "owner-factory"
	member    = "member-factory"
	storedKey = "sk-testfixture-3a616648ee5bc6d80"
)

// bench is a store with a team, a provider behind a vendor's endpoint and a
// model per case, the model gateway served over it, and the process's client
// pointed at that gateway.
type bench struct {
	db      *gorm.DB
	vendor  *gatewaytest.Vendor
	gateway *gatewaytest.Gateway
}

func newBench(t *testing.T) *bench {
	t.Helper()
	// The endpoint is this test's own server on 127.0.0.1, which the strict
	// guard against private addresses refuses.
	t.Setenv(common.EnvAllowAnyHost, "true")
	vendor := gatewaytest.NewVendor(t)
	db := openStore(t)
	seed(t, db, vendor.URL())
	original := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = original })
	return &bench{db: db, vendor: vendor, gateway: gatewaytest.Start(t, db)}
}

func openStore(t *testing.T) *gorm.DB {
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
	// pinned connection keeps every query, the gateway's included, on the
	// migrated schema.
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(
		&entity.User{}, &entity.UserTenant{}, &entity.TenantModelProvider{}, &entity.TenantModelInstance{},
		&entity.TenantModel{}, &entity.Knowledgebase{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	gatewaytest.Migrate(t, db)
	return db
}

// seed gives the team a provider behind the endpoint. The instance holds a key,
// which must stay with the gateway. One chat model is for the users on its
// allow list, and the list names nobody of the team but its owner.
func seed(t *testing.T, db *gorm.DB, endpoint string) {
	t.Helper()
	joined := entity.TenantMembershipStatusJoined
	provider := "OpenAI-API-Compatible"
	model := func(id, name string, modelType entity.ModelType) {
		row := &entity.TenantModel{
			ID: id, ProviderID: "provider-compat", InstanceID: "instance-compat",
			ModelName: name, ModelType: int(modelType), Status: "active",
		}
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}
	rows := []any{
		&entity.UserTenant{ID: "ut-owner", UserID: owner, TenantID: team, Role: string(permission.RoleOwner), Status: &joined},
		&entity.UserTenant{ID: "ut-member", UserID: member, TenantID: team, Role: string(permission.RoleNormal), Status: &joined},
		&entity.TenantModelProvider{ID: "provider-compat", UserID: owner, TenantID: team, ProviderName: provider},
		&entity.TenantModelInstance{ID: "instance-compat", ProviderID: "provider-compat", InstanceName: "default", APIKey: storedKey, Status: "active",
			Extra: `{"base_url":"` + endpoint + `"}`},
		&entity.ModelAllowedUser{ID: "allow-1", ModelID: "model-listed", UserID: owner},
	}
	for _, row := range rows {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}
	model("model-chat", "vendor-chat", entity.ModelTypeChat)
	model("model-listed", "vendor-chat", entity.ModelTypeChat)
	// The member's default chat model, for the calls that name none.
	if err := db.Model(&entity.UserTenant{}).Where("id = ?", "ut-member").Update("tenant_llm_id", "model-chat").Error; err != nil {
		t.Fatalf("set the member's default chat model: %v", err)
	}
}

func as(user string) context.Context {
	return permission.WithIdentity(context.Background(), user, team)
}

func hello() []models.Message {
	return []models.Message{{Role: "user", Content: "hello"}}
}

func (b *bench) usageRows(t *testing.T) []entity.ModelUsage {
	t.Helper()
	var rows []entity.ModelUsage
	if err := b.db.Order("model_id, user_id").Find(&rows).Error; err != nil {
		t.Fatalf("read the usage: %v", err)
	}
	return rows
}

// counted is a usage row without what differs from call to call.
func counted(row entity.ModelUsage) entity.ModelUsage {
	row.ID, row.Hour, row.ElapsedMS, row.BaseModel = "", time.Time{}, 0, entity.BaseModel{}
	return row
}

func TestFactoryCallIsCountedForTheCaller(t *testing.T) {
	b := newBench(t)
	factory := client.NewFactory()
	ctx := as(member)

	model, err := factory.NewChatModel(ctx, "model-chat")
	if err != nil {
		t.Fatalf("NewChatModel: %v", err)
	}
	// The model is built on the gateway's driver, and with nothing that opens
	// the provider: the key the instance holds stays with the gateway.
	if _, onTheWire := model.ModelDriver.(*client.Driver); !onTheWire {
		t.Fatalf("the model was built on %T, want the gateway's driver", model.ModelDriver)
	}
	if model.ModelName == nil || *model.ModelName != "vendor-chat" || model.ModelID != "model-chat" || model.APIConfig != nil {
		t.Fatalf("the model = name %v, id %q, config %+v; want vendor-chat as model-chat with no endpoint configuration", model.ModelName, model.ModelID, model.APIConfig)
	}

	usage := &common.ModelUsage{}
	answer, err := model.ChatWithMessages(ctx, hello(), nil, usage)
	if err != nil {
		t.Fatalf("a completion through the factory: %v", err)
	}
	if answer == nil || answer.Answer == nil || *answer.Answer != "Hello from the vendor" {
		t.Fatalf("the answer = %+v, want the vendor's", answer)
	}
	// The caller's usage says what the call used, as a driver in its own
	// process would have left it.
	if usage.InputTokens != 11 || usage.OutputTokens != 7 || usage.TotalTokens != 18 {
		t.Errorf("the usage counts %d, %d and %d tokens, want 11, 7 and 18", usage.InputTokens, usage.OutputTokens, usage.TotalTokens)
	}

	// A call that names no model is a call to the caller's default one.
	defaultModel, err := factory.NewDefaultChatModel(ctx)
	if err != nil {
		t.Fatalf("NewDefaultChatModel: %v", err)
	}
	if _, err := defaultModel.ChatWithMessages(ctx, hello(), nil, nil); err != nil {
		t.Fatalf("a completion on the default model: %v", err)
	}

	if paths := b.gateway.Paths(); len(paths) != 4 || paths[0] != "POST /v1/resolve" || paths[1] != "POST /v1/call/chat" || paths[3] != "POST /v1/call/chat" {
		t.Errorf("the gateway was asked for %v, want each model resolved and then called", paths)
	}
	if b.vendor.Hits() != 2 {
		t.Errorf("the vendor was asked %d times, want once per call", b.vendor.Hits())
	}
	if authorizations := b.vendor.Authorizations(); authorizations[0] != "Bearer "+storedKey {
		t.Errorf("the vendor was asked as %q, want the stored key", authorizations[0])
	}
	want := entity.ModelUsage{
		TenantID: team, UserID: member, ModelID: "model-chat", ModelName: "vendor-chat",
		ProviderName: "OpenAI-API-Compatible", ModelType: "chat", Succeeded: true,
		Calls: 2, PromptTokens: 22, CompletionTokens: 14, TotalTokens: 36,
	}
	if rows := b.usageRows(t); len(rows) != 1 || !reflect.DeepEqual(counted(rows[0]), want) {
		t.Fatalf("the usage rows = %+v, want %+v", rows, want)
	}
}

func TestFactoryRefusesAUserNotOnTheAllowList(t *testing.T) {
	b := newBench(t)
	ctx := as(member)

	model, err := client.NewFactory().NewChatModel(ctx, "model-listed")
	if err != nil {
		t.Fatalf("NewChatModel: %v", err)
	}
	_, err = model.ChatWithMessages(ctx, hello(), nil, nil)
	if !errors.Is(err, gateway.ErrModelNotAllowed) {
		t.Fatalf("a completion by a user off the allow list got %v, want ErrModelNotAllowed", err)
	}
	if refusal := client.AsError(err); refusal == nil || !strings.Contains(refusal.Message, "user "+member+" is not on the allow list") {
		t.Errorf("the refusal = %v, want it to name the user", err)
	}

	// The team's owner manages its models, and is not held by the list.
	managed, err := client.NewFactory().NewChatModel(as(owner), "model-listed")
	if err != nil {
		t.Fatalf("NewChatModel for the owner: %v", err)
	}
	if answer, err := managed.ChatWithMessages(as(owner), hello(), nil, nil); err != nil || answer == nil {
		t.Fatalf("the owner's completion = (%+v, %v), want the vendor's answer", answer, err)
	}

	// The refused call reached nothing and was counted nowhere.
	if b.vendor.Hits() != 1 {
		t.Errorf("the vendor was asked %d times, want only the owner's call", b.vendor.Hits())
	}
	if rows := b.usageRows(t); len(rows) != 1 || rows[0].UserID != owner {
		t.Errorf("the usage rows = %+v, want the owner's call only", rows)
	}
}

func TestFactoryReportsASpentQuota(t *testing.T) {
	b := newBench(t)
	ctx := as(member)
	// One call a day for the whole team, on every model.
	if err := gateway.New(b.db).SetQuota(ctx, &entity.ModelQuota{TenantID: team, Period: entity.QuotaPeriodDay, MaxCalls: 1}); err != nil {
		t.Fatalf("set a quota: %v", err)
	}
	factory := client.NewFactory()

	model, err := factory.NewChatModel(ctx, "model-chat")
	if err != nil {
		t.Fatalf("NewChatModel: %v", err)
	}
	if _, err := model.ChatWithMessages(ctx, hello(), nil, nil); err != nil {
		t.Fatalf("the first completion of the day: %v", err)
	}
	_, err = model.ChatWithMessages(ctx, hello(), nil, nil)
	if !errors.Is(err, gateway.ErrQuotaExceeded) {
		t.Fatalf("the second completion of the day got %v, want ErrQuotaExceeded", err)
	}
	refusal := client.AsError(err)
	want := gateway.QuotaExceeded{Scope: "team", TenantID: team, Period: "day", Metric: "calls", Used: 1, Limit: 1}
	if refusal == nil || refusal.Code != protocol.CodeQuotaExceeded || refusal.Quota == nil || *refusal.Quota != want {
		t.Fatalf("the refusal = %+v, want the quota %+v", refusal, want)
	}
	if b.vendor.Hits() != 1 {
		t.Errorf("the vendor was asked %d times, want the one call the quota allowed", b.vendor.Hits())
	}
}

func TestFactoryWithoutAGatewayAsksTheProviderNothing(t *testing.T) {
	b := newBench(t)
	closed := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	closed.Close()

	for name, lose := range map[string]func(){
		"a gateway that cannot be reached": func() { client.Configure(closed.URL, "a-token") },
		"a process told no gateway":        client.Reset,
	} {
		t.Run(name, func(t *testing.T) {
			lose()
			ctx := as(member)
			if model, err := client.NewFactory().NewChatModel(ctx, "model-chat"); !errors.Is(err, gateway.ErrGatewayUnavailable) || model != nil {
				t.Fatalf("NewChatModel = (%v, %v), want ErrGatewayUnavailable and no model", model, err)
			}
			if answer, _, err := client.Default().Chat(ctx, modelconfig.Caller{UserID: member, TenantID: team},
				protocol.RefTarget("model-chat", ""), nil, hello()); !errors.Is(err, gateway.ErrGatewayUnavailable) || answer != nil {
				t.Fatalf("a completion = (%v, %v), want ErrGatewayUnavailable and nothing", answer, err)
			}
		})
	}
	if b.vendor.Hits() != 0 {
		t.Errorf("the vendor was asked %d times, want none: a model was never resolved to call", b.vendor.Hits())
	}
	if rows := b.usageRows(t); len(rows) != 0 {
		t.Errorf("the usage rows = %+v, want none", rows)
	}
}

// A model that runs in the main service's own process is described by the
// gateway and built there. The gateway's call routes are asked nothing.
func TestFactoryBuildsALocalModelInProcess(t *testing.T) {
	b := newBench(t)
	factory := client.NewFactory()
	ctx := as(member)
	builtin := "BAAI/bge-small-en-v1.5@Builtin"

	model, err := factory.NewEmbeddingModel(ctx, builtin)
	if err != nil {
		t.Fatalf("NewEmbeddingModel(a built-in embedding model): %v", err)
	}
	if _, onTheWire := model.ModelDriver.(*client.Driver); onTheWire {
		t.Fatal("a built-in embedding model was built on the gateway's driver, want its own")
	}
	if model.ModelName == nil || *model.ModelName != "BAAI/bge-small-en-v1.5" {
		t.Fatalf("the model = %v, want the built-in one", model.ModelName)
	}
	if info := model.Info(); info == nil || info.ProviderName != "Builtin" || info.ModelTypes[0] != "embedding" {
		t.Fatalf("the model's metadata = %+v, want the built-in embedding model", info)
	}

	// The built-in document parser runs in this process too, and has no model
	// to call: it is described, and no model is built for it.
	info, err := factory.ResolveInfo(ctx, entity.ModelTypeOCR, modelconfig.DeepDocModelRef)
	if err != nil {
		t.Fatalf("ResolveInfo(the document parser): %v", err)
	}
	if info == nil || info.Name != "deepdoc" || info.ProviderName != "infiniflow" || info.ModelTypes[0] != "ocr" {
		t.Fatalf("the document parser = %+v, want the built-in one", info)
	}
	if parser, err := factory.NewOCRModel(ctx, modelconfig.DeepDocModelRef); !errors.Is(err, modelconfig.ErrConfigUnavailable) || parser != nil {
		t.Errorf("NewOCRModel(the document parser) = (%v, %v), want ErrConfigUnavailable and no model", parser, err)
	}
	if driver, err := factory.Driver(ctx, entity.ModelTypeOCR, modelconfig.DeepDocModelRef); !errors.Is(err, modelconfig.ErrConfigUnavailable) || driver != nil {
		t.Errorf("Driver(the document parser) = (%v, %v), want ErrConfigUnavailable and no driver", driver, err)
	}
	if types, err := factory.ResolveModelType(ctx, modelconfig.DeepDocModelRef); err != nil || len(types) != 1 || types[0] != entity.ModelTypeOCR {
		t.Errorf("the document parser's types = (%v, %v), want OCR", types, err)
	}

	// Only resolves reached the gateway, and nothing reached the provider.
	for _, path := range b.gateway.Paths() {
		if path != "POST /v1/resolve" {
			t.Errorf("the gateway was asked for %s, want resolves only", path)
		}
	}
	if b.vendor.Hits() != 0 {
		t.Errorf("the vendor was asked %d times, want none", b.vendor.Hits())
	}
	if rows := b.usageRows(t); len(rows) != 0 {
		t.Errorf("the usage rows = %+v, want none", rows)
	}
}
