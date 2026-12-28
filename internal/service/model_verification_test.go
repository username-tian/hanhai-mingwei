package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"gorm.io/gorm"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/entity"
	modelModule "hanhai-mingwei/internal/entity/models"
)

// chatProbeDriver stands in for a provider's chat endpoint during a
// verification: it counts the models it is asked about, answers each one, and
// fails the ones named in failing.
type chatProbeDriver struct {
	*modelModule.DummyModel
	chatCalls int
	failing   map[string]bool
}

func (d *chatProbeDriver) ChatWithMessages(_ context.Context, modelName string, _ []modelModule.Message, _ *modelModule.APIConfig, _ *modelModule.ChatConfig, _ *common.ModelUsage) (*modelModule.ChatResponse, error) {
	d.chatCalls++
	if d.failing[modelName] {
		return nil, errors.New("endpoint answered 503 for " + modelName)
	}
	answer := "OK"
	return &modelModule.ChatResponse{Answer: &answer}, nil
}

func modelExtra(t *testing.T, db *gorm.DB, id string) map[string]interface{} {
	t.Helper()
	var model entity.TenantModel
	if err := db.Where("id = ?", id).Take(&model).Error; err != nil {
		t.Fatalf("reload model %s: %v", id, err)
	}
	extra := map[string]interface{}{}
	if err := json.Unmarshal([]byte(model.Extra), &extra); err != nil {
		t.Fatalf("decode model extra %q: %v", model.Extra, err)
	}
	return extra
}

// Every model is tried for itself. One chat model answering used to count as
// the chat kind verified, and the next chat model was recorded as failed
// without being asked.
func TestVerifyProviderModelsTriesEveryModelItself(t *testing.T) {
	serveProviderTestDB(t)
	driver := &chatProbeDriver{DummyModel: modelModule.NewDummyModel(nil, modelModule.URLSuffix{}), failing: map[string]bool{"chat-b": true}}
	useCatalogDriver(t, "OpenAI", driver)

	result, err := verifyProviderModels(serviceTestContext(t, "user-1", "tenant-1"), openAI(""), nil,
		[]CheckConnectionModelInfo{
			{ModelName: "chat-a", ModelTypes: []string{"chat"}},
			{ModelName: "chat-b", ModelTypes: []string{"chat"}},
			{ModelName: "chat-c", ModelTypes: []string{"chat"}},
		})
	if err != nil {
		t.Fatalf("verifyProviderModels: %v", err)
	}
	for name, want := range map[string]string{
		"chat-a": entity.ModelVerifySuccess,
		"chat-b": entity.ModelVerifyFail,
		"chat-c": entity.ModelVerifySuccess,
	} {
		if result[name] != want {
			t.Errorf("verification result = %#v, want %s %s", result, name, want)
		}
	}
	if driver.chatCalls != 3 {
		t.Fatalf("chat probes = %d, want one per model", driver.chatCalls)
	}
}

// A verification was made with the credential and the endpoint as they were
// saved. Saving another one makes every model of the instance unverified
// again, even when the request echoes the old result back; saving the same
// configuration again keeps it.
func TestAlterProviderInstanceDropsVerificationMadeWithThePreviousConfiguration(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	ctx := serviceTestContext(t, "user-1", "user-1")
	service := NewModelProviderService()
	// The form sends the saved models back with what it read off them.
	models := []CreateInstanceModelInfo{{ModelName: "gpt-test", ModelTypes: []string{"chat"}, Extra: map[string]interface{}{"verify": entity.ModelVerifySuccess}}}
	markVerified := func(t *testing.T) {
		t.Helper()
		if err := db.Model(&entity.TenantModel{}).Where("id = ?", "model-1").Update("extra", `{"verify":"success","is_tools":true}`).Error; err != nil {
			t.Fatalf("mark the model verified: %v", err)
		}
	}

	markVerified(t)
	if code, err := service.AlterProviderInstance(ctx, "provider-1", "default", "", json.RawMessage(`"sk-test"`), false, "", "default", models); err != nil || code != common.CodeSuccess {
		t.Fatalf("AlterProviderInstance(same configuration) = (%v, %v), want success", code, err)
	}
	if extra := modelExtra(t, db, "model-1"); extra["verify"] != entity.ModelVerifySuccess {
		t.Fatalf("the same configuration left verify = %v, want the verification kept", extra["verify"])
	}

	if code, err := service.AlterProviderInstance(ctx, "provider-1", "default", "", json.RawMessage(`"sk-rotated"`), false, "", "default", models); err != nil || code != common.CodeSuccess {
		t.Fatalf("AlterProviderInstance(another key) = (%v, %v), want success", code, err)
	}
	extra := modelExtra(t, db, "model-1")
	if _, stale := extra["verify"]; stale {
		t.Fatalf("another key kept the verification made with the old one: %v", extra)
	}
	if extra["is_tools"] != true {
		t.Fatalf("the model's other settings were lost: %v", extra)
	}

	markVerified(t)
	if code, err := service.AlterProviderInstance(ctx, "provider-1", "default", "", nil, false, "https://new-endpoint.example", "", models); err != nil || code != common.CodeSuccess {
		t.Fatalf("AlterProviderInstance(another endpoint) = (%v, %v), want success", code, err)
	}
	extra = modelExtra(t, db, "model-1")
	if _, stale := extra["verify"]; stale {
		t.Fatalf("another endpoint kept the verification made with the old one: %v", extra)
	}

	// A model added together with the new configuration carries no verification either.
	added := append([]CreateInstanceModelInfo(nil), models...)
	added = append(added, CreateInstanceModelInfo{ModelName: "gpt-new", ModelTypes: []string{"chat"}, Extra: map[string]interface{}{"verify": entity.ModelVerifySuccess}})
	if code, err := service.AlterProviderInstance(ctx, "provider-1", "default", "", nil, false, "https://newest-endpoint.example", "", added); err != nil || code != common.CodeSuccess {
		t.Fatalf("AlterProviderInstance(another endpoint, a new model) = (%v, %v), want success", code, err)
	}
	var newModel entity.TenantModel
	if err := db.Where("model_name = ?", "gpt-new").Take(&newModel).Error; err != nil {
		t.Fatalf("load the added model: %v", err)
	}
	extra = modelExtra(t, db, newModel.ID)
	if _, stale := extra["verify"]; stale {
		t.Fatalf("a model added with a new configuration was stored as verified: %v", extra)
	}
}

// An instance name may carry dots. A rename may not take the name another
// instance of the provider already has, and may not be one the APIs reject.
func TestAlterProviderInstanceValidatesARename(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	ctx := serviceTestContext(t, "user-1", "user-1")
	service := NewModelProviderService()
	models := []CreateInstanceModelInfo{{ModelName: "gpt-test", ModelTypes: []string{"chat"}}}

	code, err := service.AlterProviderInstance(ctx, "provider-1", "default", "glm5.3flash", nil, false, "", "", models)
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("rename to glm5.3flash = (%v, %v), want success", code, err)
	}
	if instance := reloadTenantModelInstance(t, db, "instance-1"); instance.InstanceName != "glm5.3flash" {
		t.Fatalf("instance name = %q, want glm5.3flash", instance.InstanceName)
	}
	if code, err := service.AlterProviderInstance(ctx, "provider-1", "instance-1", "default", nil, false, "", "", models); err != nil || code != common.CodeSuccess {
		t.Fatalf("rename back to default = (%v, %v), want success", code, err)
	}

	for _, name := range []string{"bad name", ".leading", "trailing.", "a..b"} {
		if code, err := service.AlterProviderInstance(ctx, "provider-1", "default", name, nil, false, "", "", models); err == nil || code != common.CodeBadRequest {
			t.Errorf("rename to %q = (%v, %v), want a bad request", name, code, err)
		}
	}

	if code, err := service.CreateProviderInstance(ctx, "provider-1", "second", "sk-second", "", "", []CreateInstanceModelInfo{{ModelName: "gpt-second", ModelTypes: []string{"chat"}}}); err != nil || code != common.CodeSuccess {
		t.Fatalf("CreateProviderInstance(second) = (%v, %v), want success", code, err)
	}
	if code, err := service.AlterProviderInstance(ctx, "provider-1", "default", "second", nil, false, "", "", models); err == nil || code != common.CodeConflict {
		t.Fatalf("rename to a taken name = (%v, %v), want a conflict", code, err)
	}
	if instance := reloadTenantModelInstance(t, db, "instance-1"); instance.InstanceName != "default" {
		t.Fatalf("a refused rename changed the name to %q", instance.InstanceName)
	}
}

// A verification was made for the kind of model it was. Another setting keeps
// it; another kind leaves the model unverified until it is verified as that.
func TestAlterModelDropsVerificationWhenTheModelTypeChanges(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	if err := db.Model(&entity.TenantModel{}).Where("id = ?", "model-1").Update("extra", `{"verify":"success"}`).Error; err != nil {
		t.Fatalf("mark the model verified: %v", err)
	}
	ctx := serviceTestContext(t, "user-1", "user-1")
	service := NewModelProviderService()

	if code, err := service.AlterModel(ctx, "provider-1", "default", "gpt-test", "", map[string]interface{}{"max_tokens": 4096}); err != nil || code != common.CodeSuccess {
		t.Fatalf("AlterModel(max_tokens) = (%v, %v), want success", code, err)
	}
	if extra := modelExtra(t, db, "model-1"); extra["verify"] != entity.ModelVerifySuccess || extra["max_tokens"] != float64(4096) {
		t.Fatalf("a settings change left extra = %v, want the verification kept", extra)
	}

	if code, err := service.AlterModel(ctx, "provider-1", "default", "gpt-test", "", map[string]interface{}{"model_type": []interface{}{"chat", "vision"}}); err != nil || code != common.CodeSuccess {
		t.Fatalf("AlterModel(model_type) = (%v, %v), want success", code, err)
	}
	extra := modelExtra(t, db, "model-1")
	if _, stale := extra["verify"]; stale {
		t.Fatalf("another model type kept the verification made for the old one: %v", extra)
	}
	if extra["max_tokens"] != float64(4096) {
		t.Fatalf("the model's other settings were lost: %v", extra)
	}
}
