package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"hanhai-mingwei/internal/audit"
	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	modelModule "hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/gateway/gatewaytest"
	"hanhai-mingwei/internal/permission"
	"hanhai-mingwei/internal/permission/testsupport"
	"hanhai-mingwei/internal/service"
)

func TestDropProviderInstanceRequestRequiresNonEmptyInstances(t *testing.T) {
	tests := []struct {
		name    string
		payload string
		valid   bool
	}{
		{name: "missing", payload: `{}`, valid: false},
		{name: "empty", payload: `{"instances":[]}`, valid: false},
		{name: "empty element", payload: `{"instances":[""]}`, valid: false},
		{name: "instance", payload: `{"instances":["instance-a"]}`, valid: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var req service.DropProviderInstanceRequest
			if err := json.Unmarshal([]byte(tt.payload), &req); err != nil {
				t.Fatal(err)
			}
			err := binding.Validator.ValidateStruct(&req)
			if (err == nil) != tt.valid {
				t.Fatalf("validation error = %v, valid = %v", err, tt.valid)
			}
		})
	}
}

func setupProviderHandlerTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	if err := db.AutoMigrate(
		&entity.User{},
		&entity.UserTenant{},
		&entity.TenantModelProvider{},
		&entity.TenantModelInstance{},
		&entity.TenantModel{},
		&entity.ModelAllowedUser{},
	); err != nil {
		t.Fatalf("failed to migrate provider handler tables: %v", err)
	}
	gatewaytest.Migrate(t, db)
	return db
}

func useProviderHandlerTestDB(t *testing.T, db *gorm.DB) {
	t.Helper()
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })
	// A provider's models are listed through the model gateway.
	gatewaytest.Start(t, db)
}

func seedProviderHandlerModel(t *testing.T, db *gorm.DB) {
	t.Helper()
	activeStatus := "1"
	rows := []interface{}{
		// The enterprise policy resolves the tenant role through the user row.
		&entity.User{ID: "user-1", Nickname: "user", Email: "user-1@test.local", IsAuthenticated: "1", IsActive: "1", IsAnonymous: "0"},
		&entity.UserTenant{ID: "user-tenant-1", UserID: "user-1", TenantID: "tenant-1", Role: "owner", InvitedBy: "user-1", Status: &activeStatus},
		&entity.TenantModelProvider{ID: "provider-1", UserID: "user-1", TenantID: "tenant-1", ProviderName: "OpenAI"},
		&entity.TenantModelInstance{ID: "instance-1", ProviderID: "provider-1", InstanceName: "default", APIKey: "sk-test", Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "model-1", ProviderID: "provider-1", InstanceID: "instance-1", ModelName: "gpt-test", ModelType: int(entity.ModelTypeChat), Status: "active"},
	}
	for _, row := range rows {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("failed to seed %T: %v", row, err)
		}
	}
}

func newProviderHandlerRequest(t *testing.T, body map[string]interface{}, params ...gin.Param) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	payload, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	req := httptest.NewRequest(http.MethodPatch, "/providers/OpenAI/instances/default/models/gpt-test", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = req
	ctx.Params = params
	ctx.Set("user_id", "user-1")
	ctx.Request = ctx.Request.WithContext(permission.WithIdentity(ctx.Request.Context(),
		"user-1", "tenant-1",
	))
	return ctx, recorder
}

func decodeProviderHandlerResponse(t *testing.T, recorder *httptest.ResponseRecorder) map[string]interface{} {
	t.Helper()
	var body map[string]interface{}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response %q: %v", recorder.Body.String(), err)
	}
	return body
}

func TestFilterUnsupportedProviders(t *testing.T) {
	providers := []map[string]interface{}{
		{"name": "OpenAI"},
		{"name": "MinerU.Net"},
		{"name": "MinerU"},
	}

	got := filterUnsupportedProviders(providers)

	names := make([]string, 0, len(got))
	for _, provider := range got {
		name, ok := provider["name"].(string)
		if !ok {
			t.Fatalf("provider without name: %v", provider)
		}
		names = append(names, name)
	}
	want := []string{"OpenAI", "MinerU"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("names = %v, want %v", names, want)
	}
}

// indexProviderModels keys a merged list by its normalized name.
func indexProviderModels(t *testing.T, list []map[string]interface{}) map[string]map[string]interface{} {
	t.Helper()
	indexed := make(map[string]map[string]interface{}, len(list))
	for _, m := range list {
		name, ok := m["name"].(string)
		if !ok {
			t.Fatalf("model without name: %v", m)
		}
		key := providerModelKey(name)
		if _, dup := indexed[key]; dup {
			t.Fatalf("duplicate model %q in merged list", name)
		}
		indexed[key] = m
	}
	return indexed
}

func TestMergeProviderModelsMatchesNamesCaseInsensitively(t *testing.T) {
	static := []map[string]interface{}{
		{"name": "gpt-4o", "model_types": []string{"chat"}, "max_tokens": 4096},
		{"name": "text-embedding", "model_types": []string{"embedding"}},
	}
	remote := []map[string]interface{}{
		{"name": "GPT-4o", "model_types": []string{"chat"}, "max_tokens": 128000},
		{"name": "gpt-4o-mini ", "model_types": []string{"chat"}, "max_tokens": 16384},
	}

	got := indexProviderModels(t, mergeProviderModels(static, remote))
	if len(got) != 3 {
		t.Fatalf("merged %d models, want 3: %v", len(got), got)
	}

	merged := got["gpt-4o"]
	if name := merged["name"]; name != "gpt-4o" {
		t.Errorf("name = %v, want the catalog spelling gpt-4o", name)
	}
	if maxTokens := merged["max_tokens"]; maxTokens != 4096 {
		t.Errorf("max_tokens = %v, want the catalog value 4096", maxTokens)
	}

	trimmed, ok := got["gpt-4o-mini"]
	if !ok {
		t.Fatalf("remote-only model not kept: %v", got)
	}
	if name := trimmed["name"]; name != "gpt-4o-mini" {
		t.Errorf("name = %v, want trimmed gpt-4o-mini", name)
	}
}

func TestMergeProviderModelsDoesNotUseMaxOutputAsContextWindow(t *testing.T) {
	static := []map[string]interface{}{
		{"name": "chat-model", "model_types": []string{"chat"}, "context_length": 128000, "max_output": 4096},
	}
	remote := []map[string]interface{}{
		{"name": "CHAT-MODEL", "model_types": []string{"chat"}, "context_length": 256000, "max_output": 8192},
	}

	got := indexProviderModels(t, mergeProviderModels(static, remote))
	model := got["chat-model"]
	if model["max_tokens"] != 128000 {
		t.Fatalf("legacy max_tokens = %v, want catalog context length 128000", model["max_tokens"])
	}
	if model["max_output"] != 8192 {
		t.Fatalf("max_output = %v, want remote output ceiling 8192", model["max_output"])
	}
}

func TestMergeProviderModelsInheritsCatalogTypesOnConflict(t *testing.T) {
	static := []map[string]interface{}{
		{"name": "rerank-1", "model_types": []string{"rerank"}, "max_tokens": 1024},
	}
	remote := []map[string]interface{}{{"name": "Rerank-1"}}

	got := indexProviderModels(t, mergeProviderModels(static, remote))
	merged, ok := got["rerank-1"]
	if !ok {
		t.Fatalf("merged = %v, want a single rerank-1 entry", got)
	}
	if types := providerModelMapTypes(merged); !reflect.DeepEqual(types, []string{"rerank"}) {
		t.Errorf("model_types = %v, want [rerank]", types)
	}
	if maxTokens := merged["max_tokens"]; maxTokens != 1024 {
		t.Errorf("max_tokens = %v, want 1024", maxTokens)
	}
}

func TestMergeProviderModelsKeepsCatalogTypesOverInferredTypes(t *testing.T) {
	static := []map[string]interface{}{
		{"name": "vision-chat", "model_types": []string{"chat", "vision"}},
		{"name": "plain-chat", "model_types": []string{"chat"}},
	}
	remote := []map[string]interface{}{
		{"name": "vision-chat", "model_types": []string{"chat"}, "model_types_inferred": true},
		{"name": "plain-chat", "model_types": []string{"chat"}, "model_types_inferred": true},
		{"name": "remote-only", "model_types": []string{"chat"}, "model_types_inferred": true},
	}

	got := indexProviderModels(t, mergeProviderModels(static, remote))
	if types := providerModelMapTypes(got["vision-chat"]); !reflect.DeepEqual(types, []string{"chat", "vision"}) {
		t.Errorf("vision-chat model_types = %v, want catalog [chat vision]", types)
	}
	if types := providerModelMapTypes(got["plain-chat"]); !reflect.DeepEqual(types, []string{"chat"}) {
		t.Errorf("plain-chat model_types = %v, want [chat]", types)
	}
	if types := providerModelMapTypes(got["remote-only"]); !reflect.DeepEqual(types, []string{"chat"}) {
		t.Errorf("remote-only model_types = %v, want [chat]", types)
	}
	for name, m := range got {
		if _, ok := m["model_types_inferred"]; ok {
			t.Errorf("%s still carries the internal model_types_inferred hint", name)
		}
	}
}

func TestMergeProviderModelsKeepsDeclaredRemoteChat(t *testing.T) {
	// Bedrock-style drivers declare ["chat"] for text-only models; the catalog's
	// vision must not be copied onto them.
	static := []map[string]interface{}{
		{"name": "amazon.nova-pro-v1:0", "model_types": []string{"chat", "vision"}},
	}
	remote := []map[string]interface{}{
		{"name": "amazon.nova-pro-v1:0", "model_types": []string{"chat"}, "model_types_inferred": false},
	}

	got := indexProviderModels(t, mergeProviderModels(static, remote))
	if types := providerModelMapTypes(got["amazon.nova-pro-v1:0"]); !reflect.DeepEqual(types, []string{"chat"}) {
		t.Errorf("model_types = %v, want declared remote [chat]", types)
	}
}

func TestMergeProviderModelsKeepsWhatTheCatalogSaysOfTheModel(t *testing.T) {
	// An upstream listing says nothing of whether a model thinks, whether it
	// does so by default, or calls tools, and adding the model goes by the
	// catalog: the catalog's word stays with the entry the listing replaces.
	static := []map[string]interface{}{
		{"name": "deepseek-chat", "model_types": []string{"chat"}, "thinking": "supported", "thinking_default": true, "tools": "supported"},
		{"name": "deepseek-coder", "model_types": []string{"chat"}, "thinking": "supported", "thinking_default": false, "tools": "supported"},
		{"name": "plain-chat", "model_types": []string{"chat"}},
	}
	remote := []map[string]interface{}{
		{"name": "DeepSeek-Chat", "model_types": []string{"chat"}},
		{"name": "deepseek-coder", "model_types": []string{"chat"}},
		{"name": "plain-chat", "model_types": []string{"chat"}},
		{"name": "remote-only", "model_types": []string{"chat"}},
	}

	got := indexProviderModels(t, mergeProviderModels(static, remote))
	if got["deepseek-chat"]["thinking"] != "supported" || got["deepseek-chat"]["thinking_default"] != true || got["deepseek-chat"]["tools"] != "supported" {
		t.Errorf("deepseek-chat = %v, want the catalog's thinking, its default and its tools kept", got["deepseek-chat"])
	}
	// A model that thinks only on request keeps that: the form that adds the
	// model shows what the add will store.
	if got["deepseek-coder"]["thinking"] != "supported" || got["deepseek-coder"]["thinking_default"] != false {
		t.Errorf("deepseek-coder = %v, want the catalog's thinking kept with its default off", got["deepseek-coder"])
	}
	if got["deepseek-coder"]["tools"] != "supported" {
		t.Errorf("deepseek-coder = %v, want the catalog's tools verdict kept", got["deepseek-coder"])
	}
	for _, name := range []string{"plain-chat", "remote-only"} {
		for _, fact := range []string{"thinking", "thinking_default", "tools"} {
			if _, said := got[name][fact]; said {
				t.Errorf("%s carries a %s verdict neither the catalog nor the listing gave", name, fact)
			}
		}
	}
}

func TestMergeProviderModelsKeepsExplicitRemoteTypes(t *testing.T) {
	static := []map[string]interface{}{
		{"name": "multi", "model_types": []string{"chat"}},
	}
	remote := []map[string]interface{}{
		{"name": "multi", "model_types": []string{"chat", "vision"}},
	}

	got := indexProviderModels(t, mergeProviderModels(static, remote))
	if types := providerModelMapTypes(got["multi"]); !reflect.DeepEqual(types, []string{"chat", "vision"}) {
		t.Errorf("multi model_types = %v, want remote [chat vision]", types)
	}
}

func TestValidateInstanceName(t *testing.T) {
	tests := []struct {
		name  string
		valid bool
	}{
		{name: "my_instance", valid: true},
		{name: "Instance123", valid: true},
		{name: "_123", valid: true},
		{name: "my-instance", valid: true},
		{name: "-my-instance-1", valid: true},
		{name: "", valid: false},
		{name: "my instance", valid: false},
		{name: "实例", valid: true},
		{name: "实例_name123", valid: true},
		{name: "glm5.3flash", valid: true},
		{name: "GLM-5.3-Flash.内网", valid: true},
		{name: ".hidden", valid: false},
		{name: "trailing.", valid: false},
		{name: "a..b", valid: false},
		{name: "instância", valid: false},
		{name: "instance!", valid: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := service.ValidateProviderInstanceName(tt.name); (err == nil) != tt.valid {
				t.Fatalf("ValidateProviderInstanceName(%q) error = %v, valid = %v", tt.name, err, tt.valid)
			}
		})
	}
	// The column holds 128 characters; one more is refused before the database is asked.
	if err := service.ValidateProviderInstanceName(strings.Repeat("a", 129)); err == nil {
		t.Fatal("ValidateProviderInstanceName(129 characters) error = nil, want a refusal")
	}
	if err := service.ValidateProviderInstanceName(strings.Repeat("a", 128)); err != nil {
		t.Fatalf("ValidateProviderInstanceName(128 characters) error = %v, want none", err)
	}
}

func TestProviderHandlerCreateProviderInstanceRejectsInvalidInstanceName(t *testing.T) {
	ctx, recorder := newProviderHandlerRequest(
		t,
		map[string]interface{}{"instance_name": "my instance!"},
		gin.Param{Key: "provider_id_or_name", Value: "OpenAI"},
	)

	NewProviderHandler(nil, service.NewModelProviderService(), service.NewModelCallService()).CreateProviderInstance(ctx)

	body := decodeProviderHandlerResponse(t, recorder)
	if common.ErrorCode(body["code"].(float64)) != common.CodeBadRequest {
		t.Fatalf("code = %v, want %v", body["code"], common.CodeBadRequest)
	}
}

func TestProviderHandlerAlterModelRejectsMissingModelSelector(t *testing.T) {
	ctx, recorder := newProviderHandlerRequest(
		t,
		map[string]interface{}{"status": "active"},
		gin.Param{Key: "provider_id_or_name", Value: "OpenAI"},
		gin.Param{Key: "instance_id_or_name", Value: "default"},
	)

	NewProviderHandler(nil, service.NewModelProviderService(), service.NewModelCallService()).AlterModel(ctx)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body=%s", recorder.Code, http.StatusBadRequest, recorder.Body.String())
	}
	body := decodeProviderHandlerResponse(t, recorder)
	if common.ErrorCode(body["code"].(float64)) != common.CodeBadRequest {
		t.Fatalf("code = %v, want %v", body["code"], common.CodeBadRequest)
	}
}

type providerModelListProbe struct {
	*modelModule.DummyModel
	apiKey string
	region string
	calls  int
}

func (p *providerModelListProbe) ListModels(_ context.Context, config *modelModule.APIConfig) ([]modelModule.ListModelResponse, error) {
	p.calls++
	if config.ApiKey != nil {
		p.apiKey = *config.ApiKey
	}
	if config.Region != nil {
		p.region = *config.Region
	}
	return []modelModule.ListModelResponse{{Name: "gpt-live-test", ModelTypes: []string{"chat"}}}, nil
}

func (p *providerModelListProbe) NewInstance(map[string]string) modelModule.ModelDriver {
	return p
}

func TestListModelsSavedCredentialsUsesProviderCatalogMerge(t *testing.T) {
	db := setupProviderHandlerTestDB(t)
	useProviderHandlerTestDB(t, db)
	seedProviderHandlerModel(t, db)
	// The enterprise policy also reads group, role and grant tables; the
	// fixture migrates and seeds them, and is a no-op in the community build.
	if err := testsupport.PrepareEnterprisePermissionFixture(db, "tenant-1", "user-1"); err != nil {
		t.Fatalf("prepare provider permission fixture: %v", err)
	}

	provider := dao.GetModelProviderManager().FindProvider("OpenAI")
	if provider == nil {
		t.Fatal("OpenAI provider is not configured")
	}
	probe := &providerModelListProbe{DummyModel: modelModule.NewDummyModel(nil, modelModule.URLSuffix{})}
	originalDriver := provider.ModelDriver
	provider.ModelDriver = probe
	t.Cleanup(func() { provider.ModelDriver = originalDriver })

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/providers/OpenAI/models?use_saved_credentials=true&instance_name=default", nil)
	ctx.Params = gin.Params{{Key: "provider_id_or_name", Value: "OpenAI"}}
	ctx.Set("user_id", "user-1")
	ctx.Request = ctx.Request.WithContext(permission.WithIdentity(ctx.Request.Context(),
		"user-1", "tenant-1",
	))

	NewProviderHandler(nil, service.NewModelProviderService(), service.NewModelCallService()).ListModels(ctx)
	body := decodeProviderHandlerResponse(t, recorder)
	if common.ErrorCode(body["code"].(float64)) != common.CodeSuccess {
		t.Fatalf("ListModels() response = %v, want success", body)
	}
	if probe.calls != 1 || probe.apiKey != "sk-test" || probe.region != "default" {
		t.Fatalf("provider list calls=%d region=%q, want one call with saved key and default region", probe.calls, probe.region)
	}

	models, ok := body["data"].([]interface{})
	if !ok {
		t.Fatalf("ListModels() data = %T, want model list", body["data"])
	}
	modelNames := make(map[string]bool, len(models))
	for _, item := range models {
		model, ok := item.(map[string]interface{})
		if !ok {
			t.Fatalf("model entry = %T, want object", item)
		}
		name, _ := model["name"].(string)
		modelNames[name] = true
	}
	if !modelNames["gpt-live-test"] || !modelNames["gpt-5.6"] {
		t.Fatalf("ListModels() names = %v, want live model and catalog model", modelNames)
	}
}

func TestProviderHandlerAlterModelRejectsInvalidStatus(t *testing.T) {
	ctx, recorder := newProviderHandlerRequest(
		t,
		map[string]interface{}{"status": "disabled"},
		gin.Param{Key: "provider_id_or_name", Value: "OpenAI"},
		gin.Param{Key: "instance_id_or_name", Value: "default"},
		gin.Param{Key: "model_name", Value: "gpt-test"},
	)

	NewProviderHandler(nil, service.NewModelProviderService(), service.NewModelCallService()).AlterModel(ctx)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body=%s", recorder.Code, http.StatusBadRequest, recorder.Body.String())
	}
	body := decodeProviderHandlerResponse(t, recorder)
	if common.ErrorCode(body["code"].(float64)) != common.CodeBadRequest {
		t.Fatalf("code = %v, want %v", body["code"], common.CodeBadRequest)
	}
}

func TestProviderHandlerAlterModelUpdatesStatus(t *testing.T) {
	db := setupProviderHandlerTestDB(t)
	useProviderHandlerTestDB(t, db)
	seedProviderHandlerModel(t, db)
	if err := testsupport.PrepareEnterprisePermissionFixture(db, "tenant-1", "user-1"); err != nil {
		t.Fatalf("prepare provider permission fixture: %v", err)
	}

	ctx, recorder := newProviderHandlerRequest(
		t,
		map[string]interface{}{"status": "inactive"},
		gin.Param{Key: "provider_id_or_name", Value: "OpenAI"},
		gin.Param{Key: "instance_id_or_name", Value: "default"},
		gin.Param{Key: "model_name", Value: "gpt-test"},
	)

	NewProviderHandler(nil, service.NewModelProviderService(), service.NewModelCallService()).AlterModel(ctx)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	body := decodeProviderHandlerResponse(t, recorder)
	if common.ErrorCode(body["code"].(float64)) != common.CodeSuccess {
		t.Fatalf("code = %v, want %v", body["code"], common.CodeSuccess)
	}

	var got entity.TenantModel
	if err := db.Where("id = ?", "model-1").First(&got).Error; err != nil {
		t.Fatalf("failed to reload model: %v", err)
	}
	if got.Status != "inactive" {
		t.Fatalf("status = %q, want inactive", got.Status)
	}
}

func TestProviderHandlerAlterModelSetsTheAllowList(t *testing.T) {
	db := setupProviderHandlerTestDB(t)
	useProviderHandlerTestDB(t, db)
	seedProviderHandlerModel(t, db)
	if err := testsupport.PrepareEnterprisePermissionFixture(db, "tenant-1", "user-1"); err != nil {
		t.Fatalf("prepare provider permission fixture: %v", err)
	}

	alter := func(body map[string]interface{}) *httptest.ResponseRecorder {
		t.Helper()
		ctx, recorder := newProviderHandlerRequest(
			t,
			body,
			gin.Param{Key: "provider_id_or_name", Value: "OpenAI"},
			gin.Param{Key: "instance_id_or_name", Value: "default"},
			gin.Param{Key: "model_name", Value: "gpt-test"},
		)
		NewProviderHandler(nil, service.NewModelProviderService(), service.NewModelCallService()).AlterModel(ctx)
		return recorder
	}
	allowList := func() []string {
		t.Helper()
		lists, err := dao.NewModelAllowedUserDAO().UserIDsByModelIDs(t.Context(), db, []string{"model-1"})
		if err != nil {
			t.Fatalf("read the allow list: %v", err)
		}
		return lists["model-1"]
	}

	// A list that is sent replaces the model's.
	recorder := alter(map[string]interface{}{"allow_users": []interface{}{"member-1", "member-2"}})
	if body := decodeProviderHandlerResponse(t, recorder); recorder.Code != http.StatusOK || common.ErrorCode(body["code"].(float64)) != common.CodeSuccess {
		t.Fatalf("AlterModel() status = %d, body = %v, want success", recorder.Code, body)
	}
	if want := []string{"member-1", "member-2"}; !reflect.DeepEqual(allowList(), want) {
		t.Fatalf("allow list = %v, want %v", allowList(), want)
	}

	// An empty list is an update of its own, and opens the model to everyone.
	recorder = alter(map[string]interface{}{"allow_users": []interface{}{}})
	if body := decodeProviderHandlerResponse(t, recorder); recorder.Code != http.StatusOK || common.ErrorCode(body["code"].(float64)) != common.CodeSuccess {
		t.Fatalf("AlterModel() with an empty list: status = %d, body = %v, want success", recorder.Code, body)
	}
	if users := allowList(); users != nil {
		t.Fatalf("allow list = %v, want none: the model is everyone's", users)
	}

	// A list that is not a list of user IDs, and a tag the resolver cannot
	// read back, are refused before anything is stored.
	var before entity.TenantModel
	if err := db.Where("id = ?", "model-1").Take(&before).Error; err != nil {
		t.Fatalf("failed to read the model: %v", err)
	}
	for name, body := range map[string]map[string]interface{}{
		"a user who is not named": map[string]interface{}{"allow_users": []interface{}{"member-1", 7}},
		"an unknown dialect":      map[string]interface{}{"extra": map[string]interface{}{"thinking_dialect": "anthropic"}},
	} {
		recorder := alter(body)
		if response := decodeProviderHandlerResponse(t, recorder); common.ErrorCode(response["code"].(float64)) != common.CodeBadRequest {
			t.Errorf("AlterModel() with %s: status = %d, body = %v, want the bad request", name, recorder.Code, response)
		}
	}
	var got entity.TenantModel
	if err := db.Where("id = ?", "model-1").Take(&got).Error; err != nil {
		t.Fatalf("failed to reload model: %v", err)
	}
	if got.Extra != before.Extra {
		t.Errorf("extra = %q, want it as it was (%q): the refused tag is not stored", got.Extra, before.Extra)
	}
	if users := allowList(); users != nil {
		t.Errorf("allow list = %v, want none after the refusals", users)
	}
}

// POST /providers/{p}/instances/{i}/models takes the allow list with the model
// it adds, as PATCH takes it for a model that exists: a list that is sent is
// the added model's from the moment it exists, and one the request leaves out
// or sends null leaves the model everyone's. A list that is not a list of user
// IDs is refused, and no model is stored behind it.
func TestProviderHandlerAddModelTakesTheAllowList(t *testing.T) {
	db := setupProviderHandlerTestDB(t)
	useProviderHandlerTestDB(t, db)
	seedProviderHandlerModel(t, db)
	if err := testsupport.PrepareEnterprisePermissionFixture(db, "tenant-1", "user-1"); err != nil {
		t.Fatalf("prepare provider permission fixture: %v", err)
	}

	add := func(name string, body map[string]interface{}) *httptest.ResponseRecorder {
		t.Helper()
		body["model_name"] = name
		ctx, recorder := newProviderHandlerRequest(
			t,
			body,
			gin.Param{Key: "provider_id_or_name", Value: "OpenAI"},
			gin.Param{Key: "instance_id_or_name", Value: "default"},
		)
		NewProviderHandler(nil, service.NewModelProviderService(), service.NewModelCallService()).AddModel(ctx)
		return recorder
	}
	modelNamed := func(t *testing.T, name string) entity.TenantModel {
		t.Helper()
		var model entity.TenantModel
		if err := db.Where("model_name = ?", name).Take(&model).Error; err != nil {
			t.Fatalf("read the model named %s: %v", name, err)
		}
		return model
	}
	allowListOf := func(t *testing.T, modelID string) []string {
		t.Helper()
		lists, err := dao.NewModelAllowedUserDAO().UserIDsByModelIDs(t.Context(), db, []string{modelID})
		if err != nil {
			t.Fatalf("read the allow list: %v", err)
		}
		return lists[modelID]
	}

	// A list that is sent is the added model's, and the tags sent with it are
	// the model's too.
	recorder := add("gpt-listed", map[string]interface{}{
		"model_type":  []string{"chat"},
		"max_tokens":  4096,
		"extra":       map[string]interface{}{"vision": true, "thinking": false},
		"allow_users": []string{"member-1", "member-2"},
	})
	if response := decodeProviderHandlerResponse(t, recorder); recorder.Code != http.StatusOK || common.ErrorCode(response["code"].(float64)) != common.CodeSuccess {
		t.Fatalf("AddModel() with a list: status = %d, body = %v, want success", recorder.Code, response)
	}
	listed := modelNamed(t, "gpt-listed")
	if want := []string{"member-1", "member-2"}; !reflect.DeepEqual(allowListOf(t, listed.ID), want) {
		t.Fatalf("allow list = %v, want %v", allowListOf(t, listed.ID), want)
	}
	if listed.Extra != `{"max_tokens":4096,"thinking":false,"vision":true}` {
		t.Errorf("stored tags = %s, want the two given and the window", listed.Extra)
	}

	// A request that leaves the list out, and one that sends it null, add a
	// model that is everyone's.
	for name, body := range map[string]map[string]interface{}{
		"gpt-unlisted": {"model_type": []string{"chat"}, "max_tokens": 4096},
		"gpt-null":     {"model_type": []string{"chat"}, "max_tokens": 4096, "allow_users": nil},
	} {
		recorder := add(name, body)
		if response := decodeProviderHandlerResponse(t, recorder); recorder.Code != http.StatusOK || common.ErrorCode(response["code"].(float64)) != common.CodeSuccess {
			t.Fatalf("AddModel(%s) status = %d, body = %v, want success", name, recorder.Code, response)
		}
		if users := allowListOf(t, modelNamed(t, name).ID); users != nil {
			t.Errorf("the allow list of %s = %v, want none: the model is everyone's", name, users)
		}
	}

	// A list that is not a list of user IDs, and one with a blank user ID, are
	// refused, and no model is stored without the list it was to come with.
	for name, body := range map[string]map[string]interface{}{
		"gpt-unnamed": {"model_type": []string{"chat"}, "max_tokens": 4096, "allow_users": []interface{}{"member-1", 7}},
		"gpt-blank":   {"model_type": []string{"chat"}, "max_tokens": 4096, "allow_users": []string{" "}},
	} {
		recorder := add(name, body)
		if response := decodeProviderHandlerResponse(t, recorder); common.ErrorCode(response["code"].(float64)) != common.CodeBadRequest {
			t.Errorf("AddModel(%s) status = %d, body = %v, want the bad request", name, recorder.Code, response)
		}
		var count int64
		if err := db.Model(&entity.TenantModel{}).Where("model_name = ?", name).Count(&count).Error; err != nil {
			t.Fatalf("count the models named %s: %v", name, err)
		}
		if count != 0 {
			t.Errorf("models named %s = %d, want none stored", name, count)
		}
	}
}

// PUT /providers is for the team's owner and admins, and what either of them
// adds is stored under the team owner. An ordinary member is answered with the
// refusal that says who adds a provider, and nothing is stored for them.
func TestProviderHandlerAddProviderIsForTeamManagement(t *testing.T) {
	activeStatus := "1"
	for _, actor := range []struct {
		name   string
		userID string
		role   permission.TenantRole
		adds   bool
	}{
		{"the owner", "user-1", permission.RoleOwner, true},
		{"an admin", "admin-1", permission.RoleAdmin, true},
		{"an ordinary member", "member-1", permission.RoleNormal, false},
	} {
		t.Run(actor.name, func(t *testing.T) {
			db := setupProviderHandlerTestDB(t)
			useProviderHandlerTestDB(t, db)
			// The team of tenant-1 is user-1's, whoever of it adds a provider.
			memberships := map[string]*entity.UserTenant{
				"user-1": {ID: "user-tenant-user-1", UserID: "user-1", TenantID: "tenant-1", Role: string(permission.RoleOwner), InvitedBy: "user-1", Status: &activeStatus},
			}
			memberships[actor.userID] = &entity.UserTenant{ID: "user-tenant-" + actor.userID, UserID: actor.userID, TenantID: "tenant-1", Role: string(actor.role), InvitedBy: "user-1", Status: &activeStatus}
			for _, membership := range memberships {
				if err := db.Create(membership).Error; err != nil {
					t.Fatalf("failed to seed %T: %v", membership, err)
				}
			}

			gin.SetMode(gin.TestMode)
			req := httptest.NewRequest(http.MethodPut, "/providers", bytes.NewReader([]byte(`{"provider_name":"Anthropic"}`)))
			req.Header.Set("Content-Type", "application/json")
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Request = req.WithContext(permission.WithIdentity(req.Context(), actor.userID, "tenant-1"))
			ctx.Set("user_id", actor.userID)
			NewProviderHandler(nil, service.NewModelProviderService(), nil).AddProvider(ctx)

			var stored int64
			if err := db.Model(&entity.TenantModelProvider{}).Where("provider_name = ?", "Anthropic").Count(&stored).Error; err != nil {
				t.Fatalf("count the added providers: %v", err)
			}
			body := decodeProviderHandlerResponse(t, recorder)
			code := common.ErrorCode(body["code"].(float64))
			if recorder.Code != http.StatusOK {
				t.Fatalf("PUT /providers as %s = %d %s, want HTTP 200", actor.name, recorder.Code, recorder.Body.String())
			}
			if !actor.adds {
				// What the settings page is told: a refusal that names who may
				// add a provider.
				if code != common.CodeForbidden || body["message"] != "adding a model provider is for the team's owner and admins" {
					t.Errorf("PUT /providers as %s = code %d %q, want 403 and the refusal that names who adds a provider", actor.name, code, body["message"])
				}
				if stored != 0 {
					t.Errorf("providers stored for %s = %d, want none", actor.name, stored)
				}
				return
			}
			if code != common.CodeSuccess {
				t.Errorf("PUT /providers as %s = code %d %q, want success", actor.name, code, body["message"])
			}
			var provider entity.TenantModelProvider
			if err := db.Where("provider_name = ?", "Anthropic").First(&provider).Error; err != nil {
				t.Fatalf("the provider %s added is not stored: %v", actor.name, err)
			}
			if provider.UserID != "user-1" || provider.TenantID != "tenant-1" {
				t.Errorf("the provider %s added belongs to user %q of team %q, want the team owner user-1 of tenant-1", actor.name, provider.UserID, provider.TenantID)
			}
		})
	}
}

// A provider an admin adds is recorded as the admin's doing: the audit of the
// call names who made it, in which team and with what role there, although
// the provider is stored under the team owner.
func TestProviderHandlerAddProviderIsRecordedAsTheAdmins(t *testing.T) {
	db := setupProviderHandlerTestDB(t)
	useProviderHandlerTestDB(t, db)
	activeStatus := "1"
	for _, membership := range []*entity.UserTenant{
		{ID: "user-tenant-user-1", UserID: "user-1", TenantID: "tenant-1", Role: string(permission.RoleOwner), InvitedBy: "user-1", Status: &activeStatus},
		{ID: "user-tenant-admin-1", UserID: "admin-1", TenantID: "tenant-1", Role: string(permission.RoleAdmin), InvitedBy: "user-1", Status: &activeStatus},
	} {
		if err := db.Create(membership).Error; err != nil {
			t.Fatalf("failed to seed %T: %v", membership, err)
		}
	}
	events := &[]audit.Event{}
	original := audit.Record
	audit.Record = func(event audit.Event) { *events = append(*events, event) }
	t.Cleanup(func() { audit.Record = original })

	gin.SetMode(gin.TestMode)
	router := gin.New()
	// The authentication middleware has said who is calling by the time the
	// audit sees the request.
	router.Use(func(c *gin.Context) {
		c.Set("user_id", "admin-1")
		c.Set("tenant_id", "tenant-1")
		c.Next()
	}, audit.Middleware(audit.CategoryRequest))
	router.PUT("/api/v1/providers", NewProviderHandler(nil, service.NewModelProviderService(), nil).AddProvider)

	req := httptest.NewRequest(http.MethodPut, "/api/v1/providers", strings.NewReader(`{"provider_name":"Anthropic"}`))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(permission.WithIdentity(req.Context(), "admin-1", "tenant-1"))
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)

	body := decodeProviderHandlerResponse(t, recorder)
	if recorder.Code != http.StatusOK || common.ErrorCode(body["code"].(float64)) != common.CodeSuccess {
		t.Fatalf("PUT /providers as the admin = %d %s, want success", recorder.Code, recorder.Body.String())
	}
	var stored int64
	if err := db.Model(&entity.TenantModelProvider{}).Where("provider_name = ? AND user_id = ? AND tenant_id = ?", "Anthropic", "user-1", "tenant-1").Count(&stored).Error; err != nil {
		t.Fatalf("count the added providers: %v", err)
	}
	if stored != 1 {
		t.Errorf("providers named Anthropic under the team owner = %d, want the one added", stored)
	}
	if len(*events) != 1 {
		t.Fatalf("the call left %d audit events, want the one of the request", len(*events))
	}
	event := (*events)[0]
	for _, field := range []struct {
		name      string
		got, want any
	}{
		{"category", event.Category, audit.CategoryRequest},
		{"operation", event.Operation, "PUT /api/v1/providers"},
		{"user_id", event.UserID, "admin-1"},
		{"tenant_id", event.TenantID, "tenant-1"},
		{"role", event.Role, string(permission.RoleAdmin)},
		{"status_code", event.StatusCode, http.StatusOK},
	} {
		if field.got != field.want {
			t.Errorf("the audit event's %s = %v, want %v", field.name, field.got, field.want)
		}
	}
	// 工单 P0-1 / GLM复核-1223: 审计在源头不再采集请求体——加模型提供者的
	// 请求细节不入审计，事件只留路由、操作者、团队、状态等元数据。
	if len(bytes.TrimSpace(event.Detail)) > 0 && string(bytes.TrimSpace(event.Detail)) != "null" {
		t.Errorf("the audit event's detail = %s, want no captured request body", event.Detail)
	}
}
