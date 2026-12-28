package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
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
	"hanhai-mingwei/internal/gateway"
	"hanhai-mingwei/internal/gateway/client"
	"hanhai-mingwei/internal/gateway/gatewaytest"
	"hanhai-mingwei/internal/gateway/protocol"
	"hanhai-mingwei/internal/modelconfig"
	"hanhai-mingwei/internal/permission"
)

type remoteModelProbeDriver struct {
	*modelModule.DummyModel
	remoteModels []modelModule.ListModelResponse
	listCalls    int
	listConfig   *modelModule.APIConfig
	baseURLs     map[string]string
	embedCalls   int
	checkCalls   int
	checkErr     error
	checkConfig  *modelModule.APIConfig
}

func (d *remoteModelProbeDriver) ListModels(_ context.Context, apiConfig *modelModule.APIConfig) ([]modelModule.ListModelResponse, error) {
	d.listCalls++
	d.listConfig = apiConfig
	return d.remoteModels, nil
}

func (d *remoteModelProbeDriver) NewInstance(baseURLs map[string]string) modelModule.ModelDriver {
	d.baseURLs = baseURLs
	return d
}

func (d *remoteModelProbeDriver) Embed(context.Context, *string, modelModule.EmbedRequest, *modelModule.APIConfig, *modelModule.EmbeddingConfig, *common.ModelUsage) ([]modelModule.EmbeddingData, error) {
	d.embedCalls++
	return nil, nil
}

func (d *remoteModelProbeDriver) CheckConnection(_ context.Context, apiConfig *modelModule.APIConfig) error {
	d.checkCalls++
	d.checkConfig = apiConfig
	return d.checkErr
}

type ocrVerificationProbeDriver struct {
	*modelModule.DummyModel
	verifyCalls int
	ocrCalls    int
}

func (d *ocrVerificationProbeDriver) VerifyOCRConnection(context.Context, *modelModule.APIConfig) error {
	d.verifyCalls++
	return nil
}

func (d *ocrVerificationProbeDriver) OCRFile(context.Context, *string, []byte, *string, *modelModule.APIConfig, *modelModule.OCRConfig, *common.ModelUsage) (*modelModule.OCRFileResponse, error) {
	d.ocrCalls++
	return nil, nil
}

// useCatalogDriver puts a probe in place of a provider's driver for the length
// of the test. A provider's operation is run by the model gateway, which calls
// the driver it finds in the catalog.
func useCatalogDriver(t *testing.T, providerName string, probe modelModule.ModelDriver) {
	t.Helper()
	provider := dao.GetModelProviderManager().FindProvider(providerName)
	if provider == nil {
		t.Fatalf("%s provider is not configured", providerName)
	}
	original := provider.ModelDriver
	provider.ModelDriver = probe
	t.Cleanup(func() { provider.ModelDriver = original })
}

// serveProviderTestDB is a store with the model gateway served over it, for a
// test that runs a provider's operation.
func serveProviderTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	return db
}

// openAI is the provider a verification is tried through when which one it is
// does not matter: its driver is replaced by the test's.
func openAI(apiKey string) protocol.ProviderTarget {
	return protocol.InlineProvider(protocol.Inline{Provider: "OpenAI", APIKey: apiKey})
}

// A driver with a connection check of its own is asked that for a model's
// verification, and nothing more.
func TestVerifyOCRModelUsesProviderConnectionVerifier(t *testing.T) {
	serveProviderTestDB(t)
	driver := &ocrVerificationProbeDriver{DummyModel: modelModule.NewDummyModel(nil, modelModule.URLSuffix{})}
	useCatalogDriver(t, "OpenAI", driver)

	result, err := verifyProviderModels(serviceTestContext(t, "user-1", "tenant-1"), openAI(""), nil,
		[]CheckConnectionModelInfo{{ModelName: "somark-model", ModelTypes: []string{"ocr"}}})
	if err != nil {
		t.Fatalf("verifyProviderModels: %v", err)
	}
	if result["somark-model"] != entity.ModelVerifySuccess {
		t.Fatalf("verification result = %#v, want success", result)
	}
	if driver.verifyCalls != 1 || driver.ocrCalls != 0 {
		t.Fatalf("verification/OCR calls = %d/%d, want 1/0", driver.verifyCalls, driver.ocrCalls)
	}
}

func TestMonkeyOCREnvConfig(t *testing.T) {
	t.Setenv(common.EnvMonkeyOCRAPIServer, "http://monkeyocr:7861")

	config := collectEnvConfig(monkeyOCREnvKeys, monkeyOCRDefaultConfig)
	if config == nil {
		t.Fatal("collectEnvConfig returned nil")
	}
	if config[common.EnvMonkeyOCRAPIServer] != "http://monkeyocr:7861" {
		t.Fatalf("API server = %#v", config[common.EnvMonkeyOCRAPIServer])
	}
	if config[common.EnvMonkeyOCRBackend] != "vlm-engine" {
		t.Fatalf("backend = %#v", config[common.EnvMonkeyOCRBackend])
	}
	if config[common.EnvMonkeyOCRDeleteOutput] != 1 {
		t.Fatalf("delete output = %#v", config[common.EnvMonkeyOCRDeleteOutput])
	}
}

func TestEnsureMonkeyOCRFromEnvSkipsBlankAPIServer(t *testing.T) {
	t.Setenv(common.EnvMonkeyOCRBackend, "vlm-engine")
	t.Setenv(common.EnvMonkeyOCRAPIServer, "")

	svc := &ModelProviderService{}
	if err := svc.ensureMonkeyOCRFromEnv(context.Background(), "tenant-id"); err != nil {
		t.Fatalf("ensureMonkeyOCRFromEnv: %v", err)
	}
}

func TestEnsureUnlimitedOCRFromEnvSkipsBlankServerURL(t *testing.T) {
	t.Setenv(common.EnvUnlimitedOCRTimeout, "1800")
	t.Setenv(common.EnvUnlimitedOCRServerURL, "")
	t.Setenv(common.EnvUnlimitedOCRAPIServer, "")

	svc := &ModelProviderService{}
	if err := svc.ensureUnlimitedOCRFromEnv(context.Background(), "tenant-id"); err != nil {
		t.Fatalf("ensureUnlimitedOCRFromEnv: %v", err)
	}
}

func TestEnsureUnlimitedOCRFromEnvMapsLowercaseKeys(t *testing.T) {
	t.Setenv(common.EnvUnlimitedOCRServerURL, "http://127.0.0.1:18000")
	t.Setenv(common.EnvUnlimitedOCRAPIServer, "http://127.0.0.1:18000")
	t.Setenv(common.EnvUnlimitedOCRTimeout, "900")

	config := collectEnvConfig(unlimitedOCREnvKeys, unlimitedOCRDefaultConfig)
	if config == nil {
		t.Fatal("expected config to be non-nil")
	}
	providerConfig := buildUnlimitedOCRProviderConfig(config)
	if providerConfig["unlimited_ocr_server_url"] != "http://127.0.0.1:18000" {
		t.Fatalf("unlimited_ocr_server_url = %v", providerConfig["unlimited_ocr_server_url"])
	}
	if providerConfig["unlimited_ocr_apiserver"] != "http://127.0.0.1:18000" {
		t.Fatalf("unlimited_ocr_apiserver = %v", providerConfig["unlimited_ocr_apiserver"])
	}
	if providerConfig["unlimited_ocr_timeout"] != "900" {
		t.Fatalf("unlimited_ocr_timeout = %v", providerConfig["unlimited_ocr_timeout"])
	}
}

func TestMonkeyOCRv2EnvConfig(t *testing.T) {
	t.Setenv(common.EnvMonkeyOCRv2ServerURL, "http://monkeyocrv2:8000")
	t.Setenv(common.EnvMonkeyOCRv2Timeout, "120")

	config := collectEnvConfig(monkeyOCRv2EnvKeys, monkeyOCRv2DefaultConfig)
	if config[common.EnvMonkeyOCRv2ServerURL] != "http://monkeyocrv2:8000" {
		t.Fatalf("server URL = %#v", config[common.EnvMonkeyOCRv2ServerURL])
	}
	if config[common.EnvMonkeyOCRv2Timeout] != "120" {
		t.Fatalf("timeout = %#v", config[common.EnvMonkeyOCRv2Timeout])
	}
}

func TestPaddleOCREnvConfig(t *testing.T) {
	t.Run("ignores deprecated PADDLEOCR_ALGORITHM when set alone", func(t *testing.T) {
		t.Setenv(common.EnvPaddleOCRBaseUrl, "")
		t.Setenv(common.EnvPaddleOCRAPIURL, "")
		t.Setenv(common.EnvPaddleOCRAccessToken, "")
		t.Setenv("PADDLEOCR_ALGORITHM", "PaddleOCR-VL")
		if config := collectEnvConfig(paddleOCREnvKeys, paddleOCRDefaultConfig); config != nil {
			t.Fatalf("collectEnvConfig = %#v, want nil", config)
		}
	})

	t.Run("collects API URL and token without PADDLEOCR_ALGORITHM", func(t *testing.T) {
		t.Setenv(common.EnvPaddleOCRAPIURL, "https://paddleocr.aistudio-app.com/api")
		t.Setenv(common.EnvPaddleOCRAccessToken, "tok-123")

		config := collectEnvConfig(paddleOCREnvKeys, paddleOCRDefaultConfig)
		if config == nil {
			t.Fatal("collectEnvConfig returned nil")
		}
		if config[common.EnvPaddleOCRAPIURL] != "https://paddleocr.aistudio-app.com/api" {
			t.Fatalf("API URL = %#v", config[common.EnvPaddleOCRAPIURL])
		}
		if config[common.EnvPaddleOCRAccessToken] != "tok-123" {
			t.Fatalf("access token = %#v", config[common.EnvPaddleOCRAccessToken])
		}
		if _, hasAlgo := config["PADDLEOCR_ALGORITHM"]; hasAlgo {
			t.Fatalf("unexpected PADDLEOCR_ALGORITHM in config: %#v", config["PADDLEOCR_ALGORITHM"])
		}
	})
}

func TestValidateEmbeddingModel(t *testing.T) {
	maxDimension := 2048
	maxBatchSize := 128

	tests := []struct {
		name               string
		model              *modelModule.Model
		requestedDimension int
		requestedBatchSize int
		wantErr            string
	}{
		{
			name:               "rejects nil model",
			requestedDimension: 1024,
			requestedBatchSize: 16,
			wantErr:            "embedding model is nil",
		},
		{
			name:               "rejects zero dimension",
			model:              &modelModule.Model{},
			requestedDimension: 0,
			requestedBatchSize: 1,
			wantErr:            "input dimension <= 0",
		},
		{
			name:               "rejects negative dimension",
			model:              &modelModule.Model{},
			requestedDimension: -1,
			requestedBatchSize: 1,
			wantErr:            "input dimension <= 0",
		},
		{
			name:               "rejects zero batch size",
			model:              &modelModule.Model{},
			requestedDimension: 1024,
			requestedBatchSize: 0,
			wantErr:            "input batch size <= 0",
		},
		{
			name:               "rejects negative batch size",
			model:              &modelModule.Model{},
			requestedDimension: 1024,
			requestedBatchSize: -1,
			wantErr:            "input batch size <= 0",
		},
		{
			name:               "rejects missing max dimension",
			model:              &modelModule.Model{MaxBatchSize: &maxBatchSize},
			requestedDimension: 1024,
			requestedBatchSize: 1,
			wantErr:            "max dimension is nil",
		},
		{
			name:               "rejects missing max batch size",
			model:              &modelModule.Model{MaxDimension: &maxDimension},
			requestedDimension: 1024,
			requestedBatchSize: 1,
			wantErr:            "max batch size is nil",
		},
		{
			name:               "allows dimension listed in explicit options",
			model:              &modelModule.Model{Name: "embedding-3", MaxDimension: &maxDimension, MaxBatchSize: &maxBatchSize, Dimensions: []int{256, 512, 1024, 2048}},
			requestedDimension: 1024,
			requestedBatchSize: 128,
		},
		{
			name:               "rejects dimension not listed in explicit options",
			model:              &modelModule.Model{Name: "embedding-3", MaxDimension: &maxDimension, MaxBatchSize: &maxBatchSize, Dimensions: []int{256, 512, 1024, 2048}},
			requestedDimension: 1536,
			requestedBatchSize: 128,
			wantErr:            "supported dimensions",
		},
		{
			name:               "allows custom dimension within max dimension",
			model:              &modelModule.Model{Name: "flex-embedding", MaxDimension: &maxDimension, MaxBatchSize: &maxBatchSize},
			requestedDimension: 1536,
			requestedBatchSize: 1,
		},
		{
			name:               "rejects custom dimension above max dimension",
			model:              &modelModule.Model{Name: "flex-embedding", MaxDimension: &maxDimension, MaxBatchSize: &maxBatchSize},
			requestedDimension: 4096,
			requestedBatchSize: 1,
			wantErr:            "max dimension",
		},
		{
			name:               "allows batch at model limit",
			model:              &modelModule.Model{Name: "embedding-3", MaxDimension: &maxDimension, MaxBatchSize: &maxBatchSize},
			requestedDimension: 1024,
			requestedBatchSize: 128,
		},
		{
			name:               "rejects batch above model limit",
			model:              &modelModule.Model{Name: "embedding-3", MaxDimension: &maxDimension, MaxBatchSize: &maxBatchSize},
			requestedDimension: 1024,
			requestedBatchSize: 129,
			wantErr:            "max batch size",
		},
		{
			name:               "rejects batch when model limit is unspecified",
			model:              &modelModule.Model{Name: "custom-embedding", MaxDimension: &maxDimension},
			requestedDimension: 1024,
			requestedBatchSize: 10000,
			wantErr:            "max batch size is nil",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateEmbeddingModel(tt.model, tt.requestedDimension, tt.requestedBatchSize)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("validateEmbeddingModel() error = %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("validateEmbeddingModel() expected error containing %q", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("validateEmbeddingModel() error = %v, want substring %q", err, tt.wantErr)
			}
		})
	}
}

func TestVerifyProviderModelsValidatesRemoteEmbeddingMetadata(t *testing.T) {
	serveProviderTestDB(t)
	maxDimension := 1024
	maxBatchSize := 0
	driver := &remoteModelProbeDriver{
		DummyModel: modelModule.NewDummyModel(nil, modelModule.URLSuffix{}),
		remoteModels: []modelModule.ListModelResponse{{
			Name:         "remote-embedding",
			ModelTypes:   []string{"embedding"},
			MaxDimension: &maxDimension,
			MaxBatchSize: &maxBatchSize,
		}},
	}
	useCatalogDriver(t, "OpenAI", driver)

	result, err := verifyProviderModels(serviceTestContext(t, "user-1", "tenant-1"), openAI(""), nil, nil)
	if err == nil {
		t.Fatal("verifyProviderModels() error = nil, want validation error")
	}
	if result["remote-embedding"] != entity.ModelVerifyFail {
		t.Fatalf("verification result = %#v, want remote model failure", result)
	}
	if driver.embedCalls != 0 {
		t.Fatalf("Embed calls = %d, want 0 after metadata validation failure", driver.embedCalls)
	}
}

// A decision model has no verification except the decision endpoint, so the
// type must be dispatched to Decide; falling through the switch leaves nothing
// passing and the model fails to add even though it works.
// decisionProbeDriver stands in for a driver whose decision endpoint is the only
// thing worth verifying. It records what Decide was asked, because the point of
// the decision case in verifyProviderModels is which call it dispatches to.
type decisionProbeDriver struct {
	*modelModule.DummyModel
	decideCalls  int
	decidedModel string
	decideErr    error
}

func (d *decisionProbeDriver) Decide(_ context.Context, modelName *string, _ *modelModule.DecideRequest, _ *modelModule.APIConfig, _ *common.ModelUsage) (*modelModule.DecideResponse, error) {
	d.decideCalls++
	if modelName != nil {
		d.decidedModel = *modelName
	}
	if d.decideErr != nil {
		return nil, d.decideErr
	}
	// "verification" is the one question a verification asks.
	return &modelModule.DecideResponse{Answers: map[string]modelModule.DecisionAnswer{"verification": {Type: "noul", Noul: new(0.5)}}}, nil
}

func TestVerifyProviderModelsVerifiesDecisionModels(t *testing.T) {
	serveProviderTestDB(t)
	driver := &decisionProbeDriver{DummyModel: modelModule.NewDummyModel(nil, modelModule.URLSuffix{})}
	useCatalogDriver(t, "OpenAI", driver)

	result, err := verifyProviderModels(serviceTestContext(t, "user-1", "tenant-1"), openAI(""), nil,
		[]CheckConnectionModelInfo{{ModelName: "decision-model-preview", ModelTypes: []string{entity.ModelTypeDecision.String()}}})
	if err != nil {
		t.Fatalf("verifyProviderModels() error = %v", err)
	}
	if driver.decideCalls != 1 {
		t.Fatalf("Decide calls = %d, want 1", driver.decideCalls)
	}
	if driver.decidedModel != "decision-model-preview" {
		t.Fatalf("Decide model = %q, want decision-model-preview", driver.decidedModel)
	}
	if result["decision-model-preview"] != entity.ModelVerifySuccess {
		t.Fatalf("verification result = %#v, want success", result)
	}
}

// A type falling through the switch collects no error, so the failure must name
// it: joining no errors returns nil, which %w renders as "%!w(<nil>)" — the
// message that hid this very case while decision had no verifier.
func TestVerifyProviderModelsNamesUnverifiableTypes(t *testing.T) {
	_, err := verifyProviderModels(serviceTestContext(t, "user-1", "tenant-1"), openAI(""),
		[]*modelModule.Model{{Name: "hypothetical-model", ModelTypes: []string{"quantum"}}}, nil)
	if err == nil {
		t.Fatal("verifyProviderModels() error = nil, want a failure")
	}
	if strings.Contains(err.Error(), "%!w") {
		t.Fatalf("verifyProviderModels() leaked a formatting error: %v", err)
	}
	if !strings.Contains(err.Error(), "quantum") {
		t.Fatalf("verifyProviderModels() error = %v, want it to name the unverifiable type", err)
	}
}

// Verification builds the request Decide sends, so it needs exercising against
// a real driver. The stand-in used above accepts any request — including one the
// endpoint would refuse — so it cannot catch verification asking for nothing.
func TestVerifyProviderModelsAsksSystemOneDecisionEndpoint(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "true")
	serveProviderTestDB(t)

	asked := false
	var request struct {
		Model     string            `json:"model"`
		State     map[string]string `json:"state"`
		Questions map[string]struct {
			Type         string `json:"type"`
			Instructions string `json:"instructions"`
		} `json:"questions"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = true
		if r.URL.Path != "/v1/systemone" {
			t.Errorf("path=%s, want /v1/systemone", r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("undecodable request body: %v", err)
		}
		_, _ = w.Write([]byte(`{"answers":{"verification":{"type":"noul","noul":0.5}}}`))
	}))
	defer srv.Close()
	useCatalogDriver(t, "OpenAI", modelModule.NewSystemOneModel(map[string]string{"default": srv.URL + "/v1"},
		modelModule.URLSuffix{Decision: "systemone", Models: "models"}))

	apiKey := "sk-test"
	result, err := verifyProviderModels(serviceTestContext(t, "user-1", "tenant-1"), openAI(apiKey), nil,
		[]CheckConnectionModelInfo{{ModelName: "decision-model-preview", ModelTypes: []string{entity.ModelTypeDecision.String()}}})
	if err != nil {
		t.Fatalf("verifyProviderModels() error = %v", err)
	}
	if !asked {
		t.Fatal("verification never reached the decision endpoint")
	}
	if result["decision-model-preview"] != entity.ModelVerifySuccess {
		t.Fatalf("verification result = %#v, want success", result)
	}
	question, ok := request.Questions["verification"]
	if !ok {
		t.Fatalf("request questions = %#v, want the verification question", request.Questions)
	}
	if question.Type != "noul" || question.Instructions == "" {
		t.Errorf("verification question = %+v, want a noul question with instructions", question)
	}
}

func TestVerifyProviderModelsReportsFailingDecisionModels(t *testing.T) {
	serveProviderTestDB(t)
	driver := &decisionProbeDriver{
		DummyModel: modelModule.NewDummyModel(nil, modelModule.URLSuffix{}),
		decideErr:  errors.New("endpoint answered 404"),
	}
	useCatalogDriver(t, "OpenAI", driver)

	result, err := verifyProviderModels(serviceTestContext(t, "user-1", "tenant-1"), openAI(""), nil,
		[]CheckConnectionModelInfo{{ModelName: "decision-model-preview", ModelTypes: []string{entity.ModelTypeDecision.String()}}})
	if err == nil {
		t.Fatal("verifyProviderModels() error = nil, want the endpoint failure")
	}
	if !strings.Contains(err.Error(), "endpoint answered 404") {
		t.Fatalf("verifyProviderModels() error = %v, want the endpoint failure", err)
	}
	if result["decision-model-preview"] != entity.ModelVerifyFail {
		t.Fatalf("verification result = %#v, want fail", result)
	}
}

func setupModelProviderServiceTestDB(t *testing.T) *gorm.DB {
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
		t.Fatalf("failed to migrate model service tables: %v", err)
	}
	gatewaytest.Migrate(t, db)
	return db
}

func useModelProviderServiceTestDB(t *testing.T, db *gorm.DB) {
	t.Helper()
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })
	// A model is had through the model gateway, which serves the same store.
	gatewaytest.Start(t, db)
}

func seedModelProviderServiceScope(t *testing.T, db *gorm.DB) {
	t.Helper()
	activeStatus := "1"
	rows := []interface{}{
		&entity.UserTenant{ID: "user-tenant-1", UserID: "user-1", TenantID: "user-1", Role: "owner", InvitedBy: "user-1", Status: &activeStatus},
		&entity.TenantModelProvider{ID: "provider-1", UserID: "user-1", TenantID: "user-1", ProviderName: "OpenAI"},
		&entity.TenantModelInstance{ID: "instance-1", ProviderID: "provider-1", InstanceName: "default", APIKey: "sk-test", Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "model-1", ProviderID: "provider-1", InstanceID: "instance-1", ModelName: "gpt-test", ModelType: int(entity.ModelTypeChat), Status: "active"},
	}
	for _, row := range rows {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("failed to seed %T: %v", row, err)
		}
	}
}

func TestBedrockAPIKeyInstancePersistsDiscoveredModelsWithoutRuntimeVerification(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	activeStatus := "1"
	for _, row := range []interface{}{
		&entity.UserTenant{ID: "user-tenant-bedrock", UserID: "user-1", TenantID: "tenant-bedrock", Role: "owner", InvitedBy: "user-1", Status: &activeStatus},
		&entity.TenantModelProvider{ID: "provider-bedrock", UserID: "user-1", TenantID: "tenant-bedrock", ProviderName: "Bedrock"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("failed to seed %T: %v", row, err)
		}
	}

	provider := dao.GetModelProviderManager().FindProvider("Bedrock")
	if provider == nil {
		t.Fatal("Bedrock provider is not configured")
	}
	probe := &remoteModelProbeDriver{
		DummyModel: modelModule.NewDummyModel(nil, modelModule.URLSuffix{}),
		checkErr:   errors.New("runtime verification must not run"),
	}
	originalDriver := provider.ModelDriver
	provider.ModelDriver = probe
	t.Cleanup(func() { provider.ModelDriver = originalDriver })

	apiKey := `{"auth_mode":"bedrock_api_key","bedrock_api_key":"test-key","bedrock_region":"us-east-1"}`
	code, err := NewModelProviderService().CreateProviderInstance(
		serviceTestContext(t, "user-1", "tenant-bedrock"),
		"Bedrock",
		"api-key-instance",
		apiKey,
		"",
		"default",
		[]CreateInstanceModelInfo{{
			ModelName:  "amazon.nova-lite-v1:0",
			ModelTypes: []string{"chat", "vision"},
			MaxTokens:  8192,
		}},
	)
	if err != nil {
		t.Fatalf("CreateProviderInstance() error = %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("code = %v, want %v", code, common.CodeSuccess)
	}
	if probe.checkCalls != 0 {
		t.Fatalf("CheckConnection calls = %d, want 0", probe.checkCalls)
	}

	var models []*entity.TenantModel
	if err = db.Find(&models).Error; err != nil {
		t.Fatalf("list models: %v", err)
	}
	if len(models) != 1 || models[0].ModelName != "amazon.nova-lite-v1:0" {
		t.Fatalf("models = %#v, want persisted Bedrock model", models)
	}
	code, err = NewModelProviderService().AlterProviderInstance(
		serviceTestContext(t, "user-1", "tenant-bedrock"),
		"Bedrock",
		"api-key-instance",
		"api-key-instance",
		json.RawMessage(apiKey),
		false,
		"",
		"default",
		[]CreateInstanceModelInfo{{
			ModelName:  "amazon.nova-lite-v1:0",
			ModelTypes: []string{"chat", "vision"},
			MaxTokens:  8192,
		}},
	)
	if err != nil {
		t.Fatalf("AlterProviderInstance() error = %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("alter code = %v, want %v", code, common.CodeSuccess)
	}
	if probe.checkCalls != 0 {
		t.Fatalf("CheckConnection calls after alter = %d, want 0", probe.checkCalls)
	}

}

func TestCreateProviderInstanceRollsBackInstanceWhenModelCreationFails(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)

	// Reject compensating DELETEs: failure must roll back the transaction,
	// including the first model, without issuing any cleanup statements.
	if err := db.Exec(`CREATE TRIGGER reject_instance_cleanup BEFORE DELETE ON tenant_model_instance
		BEGIN SELECT RAISE(ABORT, 'instance cleanup is forbidden'); END`).Error; err != nil {
		t.Fatal(err)
	}
	// The second entry duplicates the first, after its INSERT has succeeded.
	duplicated := CreateInstanceModelInfo{ModelName: "gpt-duplicate", ModelTypes: []string{"chat"}, MaxTokens: 8192}
	code, err := NewModelProviderService().CreateProviderInstance(
		serviceTestContext(t, "user-1", "user-1"),
		"OpenAI",
		"broken-instance",
		"sk-rollback",
		"",
		"default",
		[]CreateInstanceModelInfo{duplicated, duplicated},
	)
	if code != common.CodeServerError || err == nil {
		t.Fatalf("CreateProviderInstance() = (%v, %v), want server error", code, err)
	}

	var instanceCount int64
	if err := db.Model(&entity.TenantModelInstance{}).Where("instance_name = ?", "broken-instance").Count(&instanceCount).Error; err != nil {
		t.Fatalf("count instances: %v", err)
	}
	if instanceCount != 0 {
		t.Fatalf("instances = %d, want 0 after rollback", instanceCount)
	}

	var modelCount int64
	if err := db.Model(&entity.TenantModel{}).Where("model_name = ?", "gpt-duplicate").Count(&modelCount).Error; err != nil {
		t.Fatalf("count models: %v", err)
	}
	if modelCount != 0 {
		t.Fatalf("models = %d, want 0 after rollback", modelCount)
	}
	code, err = NewModelProviderService().CreateProviderInstance(
		serviceTestContext(t, "user-1", "user-1"), "OpenAI", "broken-instance", "sk-rollback", "", "default",
		[]CreateInstanceModelInfo{duplicated, {ModelName: "gpt-second", ModelTypes: []string{"chat"}}},
	)
	if code != common.CodeSuccess || err != nil {
		t.Fatalf("retry CreateProviderInstance() = (%v, %v)", code, err)
	}
	var instance entity.TenantModelInstance
	if err := db.Where("instance_name = ?", "broken-instance").Take(&instance).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&entity.TenantModel{}).Where("instance_id = ?", instance.ID).Count(&modelCount).Error; err != nil {
		t.Fatal(err)
	}
	if modelCount != 2 {
		t.Fatalf("retry models = %d, want 2", modelCount)
	}

}

func TestModelProviderServiceAlterModelStatusByID(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)

	ctx := serviceTestContext(t, "user-1", "user-1")
	code, err := NewModelProviderService().AlterModel(ctx, "OpenAI", "default", "", "model-1", map[string]interface{}{"status": "inactive"})
	if err != nil {
		t.Fatalf("AlterModel() error = %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("code = %v, want %v", code, common.CodeSuccess)
	}

	var got entity.TenantModel
	if err := db.Where("id = ?", "model-1").First(&got).Error; err != nil {
		t.Fatalf("failed to reload tenant model: %v", err)
	}
	if got.Status != "inactive" {
		t.Fatalf("status = %q, want inactive", got.Status)
	}
}

func TestModelProviderServiceAlterModelReplacesTheAllowList(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	seedListedModelTeam(t, db)
	ctx := serviceTestContext(t, "user-1", "user-1")
	service := NewModelProviderService()
	alter := func(update map[string]interface{}) {
		t.Helper()
		if code, err := service.AlterModel(ctx, "OpenAI", "default", "", "model-1", update); code != common.CodeSuccess || err != nil {
			t.Fatalf("AlterModel(%v) = (%v, %v), want success", update, code, err)
		}
	}
	allowList := func() []string {
		t.Helper()
		lists, err := dao.NewModelAllowedUserDAO().UserIDsByModelIDs(ctx, db, []string{"model-1"})
		if err != nil {
			t.Fatalf("read the allow list: %v", err)
		}
		return lists["model-1"]
	}

	// An update that leaves the list out keeps it as it is, which at first is
	// none: the model is everyone's.
	alter(map[string]interface{}{"status": "inactive"})
	if list := allowList(); list != nil {
		t.Fatalf("allow list = %v, want none", list)
	}

	// A list that is sent replaces the model's, whole: trimmed and without
	// duplicates. It reads back in the order the store lists it in.
	alter(map[string]interface{}{"allow_users": []interface{}{"member-2", " member-2 ", "member-1"}})
	if want := []string{"member-1", "member-2"}; !reflect.DeepEqual(allowList(), want) {
		t.Fatalf("allow list = %v, want %v", allowList(), want)
	}

	// An update about something else leaves the list alone.
	alter(map[string]interface{}{"status": "active"})
	if want := []string{"member-1", "member-2"}; !reflect.DeepEqual(allowList(), want) {
		t.Fatalf("allow list after a status update = %v, want %v", allowList(), want)
	}

	// The row's tags and its list change together.
	alter(map[string]interface{}{
		"extra":       map[string]interface{}{"thinking_dialect": "qwen", "context_length": 65536},
		"allow_users": []string{"member-1"},
	})
	var got entity.TenantModel
	if err := db.Where("id = ?", "model-1").Take(&got).Error; err != nil {
		t.Fatalf("failed to reload tenant model: %v", err)
	}
	var extra map[string]interface{}
	if err := json.Unmarshal([]byte(got.Extra), &extra); err != nil {
		t.Fatalf("decode the stored tags %q: %v", got.Extra, err)
	}
	if extra["thinking_dialect"] != "qwen" || extra["context_length"] != float64(65536) {
		t.Errorf("stored tags = %#v, want the dialect and the context window", extra)
	}
	if want := []string{"member-1"}; !reflect.DeepEqual(allowList(), want) {
		t.Fatalf("allow list = %v, want %v", allowList(), want)
	}

	// A list that is not a list of user IDs is refused, and changes nothing.
	for name, update := range map[string]map[string]interface{}{
		"a blank user ID":             {"allow_users": []string{" "}},
		"a user ID longer than an ID": {"allow_users": []string{strings.Repeat("x", 33)}},
		"a user who is not named":     {"allow_users": []interface{}{7}},
		"one user, not a list":        {"allow_users": "member-1"},
	} {
		t.Run(name, func(t *testing.T) {
			code, err := service.AlterModel(ctx, "OpenAI", "default", "", "model-1", update)
			if code != common.CodeBadRequest || !errors.Is(err, errAllowUsers) {
				t.Fatalf("AlterModel(%v) = (%v, %v), want the bad request that names the field", update, code, err)
			}
		})
	}
	if want := []string{"member-1"}; !reflect.DeepEqual(allowList(), want) {
		t.Fatalf("allow list after the refusals = %v, want %v", allowList(), want)
	}

	// An empty list opens the model to everyone.
	alter(map[string]interface{}{"allow_users": []string{}})
	if list := allowList(); list != nil {
		t.Fatalf("allow list = %v, want none: the model is everyone's again", list)
	}
}

func TestModelProviderServiceAlterModelKeepsTheRowWhenTheAllowListCannotBeWritten(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	seedListedModelTeam(t, db)
	if err := dao.NewModelAllowedUserDAO().ReplaceForModel(context.Background(), db, "model-1", []string{"member-1"}); err != nil {
		t.Fatalf("seed the allow list: %v", err)
	}

	// The row is written first. The allow list's write fails after it.
	cause := errors.New("the allow list store is down")
	const failAllowList = "test:fail_allow_list_write"
	if err := db.Callback().Create().Before("gorm:create").Register(failAllowList, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "model_allowed_user" {
			_ = tx.AddError(cause)
		}
	}); err != nil {
		t.Fatalf("register the failing write: %v", err)
	}
	t.Cleanup(func() { _ = db.Callback().Create().Remove(failAllowList) })

	code, err := NewModelProviderService().AlterModel(serviceTestContext(t, "user-1", "user-1"), "OpenAI", "default", "", "model-1",
		map[string]interface{}{"status": "inactive", "allow_users": []string{"member-2"}})
	if code != common.CodeServerError || !errors.Is(err, cause) {
		t.Fatalf("AlterModel() = (%v, %v), want the failure of the allow list's write", code, err)
	}

	// Neither change stands: the row is as it was, and so is the list.
	var got entity.TenantModel
	if err := db.Where("id = ?", "model-1").Take(&got).Error; err != nil {
		t.Fatalf("failed to reload tenant model: %v", err)
	}
	if got.Status != "active" {
		t.Errorf("status = %q, want the update rolled back", got.Status)
	}
	lists, err := dao.NewModelAllowedUserDAO().UserIDsByModelIDs(context.Background(), db, []string{"model-1"})
	if err != nil || !reflect.DeepEqual(lists["model-1"], []string{"member-1"}) {
		t.Errorf("allow list = (%v, %v), want the list as it was", lists["model-1"], err)
	}
}

func TestModelProviderServiceAlterModelValidatesTheTags(t *testing.T) {
	for name, extra := range map[string]map[string]interface{}{
		"a negative context window":             {"context_length": -1},
		"a fractional context window":           {"context_length": 4096.5},
		"a context window that is not a number": {"context_length": "big"},
		"an unknown request dialect":            {"thinking_dialect": "anthropic"},
		"a request dialect that is not text":    {"thinking_dialect": 7},
		"thinking as an object":                 {"thinking": map[string]interface{}{"supported": true}},
		"vision as text":                        {"vision": "true"},
		"the allow list among the tags":         {"allow_users": []interface{}{"member-1"}},
	} {
		t.Run(name, func(t *testing.T) {
			db := setupModelProviderServiceTestDB(t)
			useModelProviderServiceTestDB(t, db)
			seedModelProviderServiceScope(t, db)
			var before entity.TenantModel
			if err := db.Where("id = ?", "model-1").Take(&before).Error; err != nil {
				t.Fatalf("failed to read the model: %v", err)
			}

			code, err := NewModelProviderService().AlterModel(serviceTestContext(t, "user-1", "user-1"), "OpenAI", "default", "", "model-1",
				map[string]interface{}{"extra": extra, "status": "inactive"})
			if code != common.CodeBadRequest || err == nil {
				t.Fatalf("AlterModel(%v) = (%v, %v), want the bad request that names the tag", extra, code, err)
			}
			// Nothing of the update was stored.
			var got entity.TenantModel
			if err := db.Where("id = ?", "model-1").Take(&got).Error; err != nil {
				t.Fatalf("failed to reload tenant model: %v", err)
			}
			if got.Status != before.Status || got.Extra != before.Extra {
				t.Errorf("the model after the refusal = status %q, extra %q, want it as it was", got.Status, got.Extra)
			}
		})
	}

	// Tags the resolver reads back are stored, a dialect as it was given.
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	code, err := NewModelProviderService().AlterModel(serviceTestContext(t, "user-1", "user-1"), "OpenAI", "default", "", "model-1",
		map[string]interface{}{"extra": map[string]interface{}{
			"context_length": float64(65536), "thinking_dialect": " Qwen ", "vision": true, "thinking": false,
		}})
	if code != common.CodeSuccess || err != nil {
		t.Fatalf("AlterModel() = (%v, %v), want success", code, err)
	}
	var got entity.TenantModel
	if err := db.Where("id = ?", "model-1").Take(&got).Error; err != nil {
		t.Fatalf("failed to reload tenant model: %v", err)
	}
	var extra map[string]interface{}
	if err := json.Unmarshal([]byte(got.Extra), &extra); err != nil {
		t.Fatalf("decode the stored tags %q: %v", got.Extra, err)
	}
	if extra["thinking_dialect"] != " Qwen " || extra["context_length"] != float64(65536) || extra["vision"] != true || extra["thinking"] != false {
		t.Errorf("stored tags = %#v, want the four as they were given", extra)
	}
	// The boolean says the model thinks, off by default; the catalog is not
	// consulted about gpt-test.
	capabilities, err := modelconfig.CapabilitiesOf(&got, "OpenAI")
	if err != nil {
		t.Fatalf("CapabilitiesOf: %v", err)
	}
	if want := (modelconfig.Capabilities{ContextLength: 65536, Vision: true, Thinking: modelconfig.Thinking{Supported: true, Dialect: "qwen"}}); capabilities != want {
		t.Errorf("capabilities = %+v, want %+v", capabilities, want)
	}
}

func TestModelProviderServiceAddModelValidatesTheTags(t *testing.T) {
	for name, extra := range map[string]map[string]interface{}{
		"an unknown request dialect":    {"thinking_dialect": "anthropic"},
		"a negative context window":     {"context_length": -1},
		"thinking as an object":         {"thinking": map[string]interface{}{"supported": true}},
		"the allow list among the tags": {"allow_users": []interface{}{"member-1"}},
	} {
		t.Run(name, func(t *testing.T) {
			db := setupModelProviderServiceTestDB(t)
			useModelProviderServiceTestDB(t, db)
			seedModelProviderServiceScope(t, db)

			code, err := NewModelProviderService().AddModel(serviceTestContext(t, "user-1", "user-1"), &AddModelRequest{
				ProviderName: "OpenAI", InstanceName: "default", ModelName: "gpt-tagged", ModelTypes: []string{"chat"}, Extra: extra,
			})
			if code != common.CodeBadRequest || err == nil {
				t.Fatalf("AddModel(%v) = (%v, %v), want the bad request that names the tag", extra, code, err)
			}
			var count int64
			if err := db.Model(&entity.TenantModel{}).Where("model_name = ?", "gpt-tagged").Count(&count).Error; err != nil {
				t.Fatalf("count the models: %v", err)
			}
			if count != 0 {
				t.Errorf("models named gpt-tagged = %d, want none stored", count)
			}
		})
	}

	// Tags the resolver reads back are stored with the model.
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	code, err := NewModelProviderService().AddModel(serviceTestContext(t, "user-1", "user-1"), &AddModelRequest{
		ProviderName: "OpenAI", InstanceName: "default", ModelName: "gpt-tagged", ModelTypes: []string{"chat"},
		Extra: map[string]interface{}{"thinking_dialect": "qwen", "context_length": 4096, "local": true},
	})
	if code != common.CodeSuccess || err != nil {
		t.Fatalf("AddModel() = (%v, %v), want success", code, err)
	}
	var got entity.TenantModel
	if err := db.Where("model_name = ?", "gpt-tagged").Take(&got).Error; err != nil {
		t.Fatalf("failed to reload the added model: %v", err)
	}
	var extra map[string]interface{}
	if err := json.Unmarshal([]byte(got.Extra), &extra); err != nil {
		t.Fatalf("decode the stored tags %q: %v", got.Extra, err)
	}
	if extra["thinking_dialect"] != "qwen" || extra["context_length"] != float64(4096) || extra["local"] != true || extra["max_tokens"] != float64(8192) {
		t.Errorf("stored tags = %#v, want the three given and the default window", extra)
	}
}

// A model comes into the store with its allow list. A list that is sent with it
// is the model's from the moment the model exists, which is the moment the
// gateway lets a call through to it; nothing is stored when the list cannot be.
func TestModelProviderServiceAddModelStoresTheAllowListWithTheModel(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	seedListedModelTeam(t, db)
	service := NewModelProviderService()
	ctx := serviceTestContext(t, "user-1", "user-1")
	add := func(name string, allowUsers []string) (common.ErrorCode, error) {
		t.Helper()
		return service.AddModel(ctx, &AddModelRequest{
			ProviderName: "OpenAI", InstanceName: "default", ModelName: name, ModelTypes: []string{"chat"}, AllowUsers: allowUsers,
		})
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
		lists, err := dao.NewModelAllowedUserDAO().UserIDsByModelIDs(ctx, db, []string{modelID})
		if err != nil {
			t.Fatalf("read the allow list: %v", err)
		}
		return lists[modelID]
	}

	// A model whose request says nothing of the list, and one whose request
	// sends an empty list, are everyone's.
	for name, list := range map[string][]string{"gpt-unlisted": nil, "gpt-everyones": {}} {
		if code, err := add(name, list); code != common.CodeSuccess || err != nil {
			t.Fatalf("AddModel(%s) = (%v, %v), want success", name, code, err)
		}
		if users := allowListOf(t, modelNamed(t, name).ID); users != nil {
			t.Errorf("the allow list of %s = %v, want none: the model is everyone's", name, users)
		}
	}

	// A list that is sent is stored with the row, trimmed and without
	// duplicates, and the tags the request sends are stored with it.
	code, err := service.AddModel(ctx, &AddModelRequest{
		ProviderName: "OpenAI", InstanceName: "default", ModelName: "gpt-listed", ModelTypes: []string{"chat"},
		Extra:      map[string]interface{}{"vision": true, "thinking": false, "thinking_dialect": "qwen"},
		AllowUsers: []string{"member-2", " member-2 ", "member-1"},
	})
	if code != common.CodeSuccess || err != nil {
		t.Fatalf("AddModel() with a list = (%v, %v), want success", code, err)
	}
	listed := modelNamed(t, "gpt-listed")
	if want := []string{"member-1", "member-2"}; !reflect.DeepEqual(allowListOf(t, listed.ID), want) {
		t.Errorf("allow list = %v, want %v", allowListOf(t, listed.ID), want)
	}
	var extra map[string]interface{}
	if err := json.Unmarshal([]byte(listed.Extra), &extra); err != nil {
		t.Fatalf("decode the stored tags %q: %v", listed.Extra, err)
	}
	if extra["vision"] != true || extra["thinking"] != false || extra["thinking_dialect"] != "qwen" || extra["max_tokens"] != float64(8192) {
		t.Errorf("stored tags = %#v, want the three given and the default window", extra)
	}

	// A list that is not a list of user IDs is refused, and no model is stored
	// without the list it was to come with.
	for name, list := range map[string][]string{
		"a blank user ID":             {" "},
		"a user ID longer than an ID": {strings.Repeat("x", 33)},
	} {
		if code, err := add("gpt-refused", list); code != common.CodeBadRequest || !errors.Is(err, errAllowUsers) {
			t.Errorf("AddModel() with %s = (%v, %v), want the bad request that names the field", name, code, err)
		}
	}
	if rows := rowsIn(t, &entity.TenantModel{}, "model_name = ?", "gpt-refused"); rows != 0 {
		t.Errorf("models named gpt-refused = %d, want none stored", rows)
	}

	// The row is written first. The allow list's write fails after it.
	cause := errors.New("the allow list store is down")
	const failAllowList = "test:fail_allow_list_write_on_add"
	if err := db.Callback().Create().Before("gorm:create").Register(failAllowList, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "model_allowed_user" {
			_ = tx.AddError(cause)
		}
	}); err != nil {
		t.Fatalf("register the failing write: %v", err)
	}
	t.Cleanup(func() { _ = db.Callback().Create().Remove(failAllowList) })

	if code, err := add("gpt-unwritable", []string{"member-1"}); code != common.CodeServerError || !errors.Is(err, cause) {
		t.Fatalf("AddModel() = (%v, %v), want the failure of the allow list's write", code, err)
	}
	// The row is not left behind a list that could not be written: it would be
	// everyone's, which is the opposite of what was asked for.
	if rows := rowsIn(t, &entity.TenantModel{}, "model_name = ?", "gpt-unwritable"); rows != 0 {
		t.Errorf("models named gpt-unwritable = %d, want none: the row and its list are stored together or not at all", rows)
	}
}

// useCatalogThinking says of the first model the catalog lists for a provider
// that it can think, and whether it does so by default, for the length of the
// test. The catalog is read through the provider manager, which the model
// gateway resolves by too. It names the model.
func useCatalogThinking(t *testing.T, providerName string, thinksByDefault bool) string {
	t.Helper()
	provider := dao.GetModelProviderManager().FindProvider(providerName)
	if provider == nil || len(provider.Models) == 0 {
		t.Fatalf("%s lists no model in the catalog", providerName)
	}
	catalog := provider.Models[0]
	original := catalog.Thinking
	catalog.Thinking = &modelModule.ModelThinking{DefaultValue: thinksByDefault}
	t.Cleanup(func() { catalog.Thinking = original })
	return catalog.Name
}

// A model the catalog says can think is stored with the default the catalog
// gives it, on or off, which is what team management is then shown. A model
// the catalog says nothing of is stored without the tag.
func TestModelProviderServiceAddModelTakesTheCatalogsThinkingDefault(t *testing.T) {
	for _, tc := range []struct {
		name   string
		thinks bool
	}{
		{"a model the catalog says thinks by default", true},
		{"a model the catalog says thinks only on request", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupModelProviderServiceTestDB(t)
			useModelProviderServiceTestDB(t, db)
			seedModelProviderServiceScope(t, db)
			if err := db.AutoMigrate(&entity.Tenant{}); err != nil {
				t.Fatalf("failed to migrate the tenant table: %v", err)
			}
			for _, row := range []interface{}{&entity.Tenant{ID: "user-1"}} {
				if err := db.Create(row).Error; err != nil {
					t.Fatalf("failed to seed %T: %v", row, err)
				}
			}
			name := useCatalogThinking(t, "OpenAI", tc.thinks)
			ctx := serviceTestContext(t, "user-1", "user-1")
			service := NewModelProviderService()

			if code, err := service.AddModel(ctx, &AddModelRequest{ProviderName: "OpenAI", InstanceName: "default", ModelName: name, ModelTypes: []string{"chat"}}); code != common.CodeSuccess || err != nil {
				t.Fatalf("AddModel(%s) = (%v, %v), want success", name, code, err)
			}
			var stored entity.TenantModel
			if err := db.Where("model_name = ?", name).Take(&stored).Error; err != nil {
				t.Fatalf("read the model named %s: %v", name, err)
			}
			var extra map[string]interface{}
			if err := json.Unmarshal([]byte(stored.Extra), &extra); err != nil {
				t.Fatalf("decode the stored tags %q: %v", stored.Extra, err)
			}
			if value, tagged := extra["thinking"]; !tagged || value != tc.thinks {
				t.Errorf("the model is stored with thinking = %#v, want the catalog's own default %v", value, tc.thinks)
			}
			// What team management is shown of the model follows the stored tag.
			models, code, err := service.ListModelsForUserInTenant(ctx, "user-1", nil, "", "")
			if err != nil || code != common.CodeSuccess {
				t.Fatalf("ListModelsForUserInTenant() = (%v, %v, %v), want success", models, code, err)
			}
			checkListedThinkingDefault(t, listedModel(t, models, name), true, tc.thinks)
		})
	}

	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	// A name no model of the catalog has.
	const unknown = "gpt-untold"
	if catalog := dao.GetModelProviderManager().FindModel(dao.GetModelProviderManager().FindProvider("OpenAI"), unknown); catalog != nil {
		t.Fatalf("%s is in the catalog as %+#v, want a model the catalog says nothing of", unknown, catalog)
	}
	if code, err := NewModelProviderService().AddModel(serviceTestContext(t, "user-1", "user-1"), &AddModelRequest{ProviderName: "OpenAI", InstanceName: "default", ModelName: unknown, ModelTypes: []string{"chat"}}); code != common.CodeSuccess || err != nil {
		t.Fatalf("AddModel(%s) = (%v, %v), want success", unknown, code, err)
	}
	var stored entity.TenantModel
	if err := db.Where("model_name = ?", unknown).Take(&stored).Error; err != nil {
		t.Fatalf("read the model named %s: %v", unknown, err)
	}
	if strings.Contains(stored.Extra, `"thinking"`) {
		t.Errorf("a model the catalog says nothing of is stored with the tags %s, want no thinking tag", stored.Extra)
	}
}

// A model that is added again after it was set aside is reactivated with the
// fields the new request computes. Its allow list is the one the request sends:
// a request that says nothing of the list keeps the one the model had, and one
// that sends an empty list opens the model to everyone again.
func TestModelProviderServiceAddModelReactivatesWithTheAllowListItIsGiven(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	seedListedModelTeam(t, db)
	service := NewModelProviderService()
	ctx := serviceTestContext(t, "user-1", "user-1")
	allowList := func(t *testing.T) []string {
		t.Helper()
		lists, err := dao.NewModelAllowedUserDAO().UserIDsByModelIDs(ctx, db, []string{"model-1"})
		if err != nil {
			t.Fatalf("read the allow list: %v", err)
		}
		return lists["model-1"]
	}
	setAside := func(t *testing.T) {
		t.Helper()
		if code, err := service.AlterModel(ctx, "OpenAI", "default", "", "model-1", map[string]interface{}{"status": "inactive"}); code != common.CodeSuccess || err != nil {
			t.Fatalf("AlterModel() = (%v, %v), want success", code, err)
		}
	}
	addAgain := func(t *testing.T, allowUsers []string) {
		t.Helper()
		if code, err := service.AddModel(ctx, &AddModelRequest{
			ProviderName: "OpenAI", InstanceName: "default", ModelName: "gpt-test", ModelTypes: []string{"chat"}, MaxTokens: 4096, AllowUsers: allowUsers,
		}); code != common.CodeSuccess || err != nil {
			t.Fatalf("AddModel(%v) = (%v, %v), want success", allowUsers, code, err)
		}
		// The model is the one there was, reactivated, and no second one is made.
		var got entity.TenantModel
		if err := db.Where("id = ?", "model-1").Take(&got).Error; err != nil {
			t.Fatalf("reload the model: %v", err)
		}
		if got.Status != "active" || got.Extra != `{"max_tokens":4096}` {
			t.Errorf("the reactivated model = status %q with tags %q, want it active with what the request computes", got.Status, got.Extra)
		}
		if rows := rowsIn(t, &entity.TenantModel{}, "model_name = ?", "gpt-test"); rows != 1 {
			t.Errorf("models named gpt-test = %d, want the one reactivated", rows)
		}
	}

	seedListedModelAllowList(t, db)
	setAside(t)
	addAgain(t, nil)
	if want := []string{"member-1"}; !reflect.DeepEqual(allowList(t), want) {
		t.Fatalf("allow list after a request that says nothing of it = %v, want the one the model had %v", allowList(t), want)
	}

	setAside(t)
	addAgain(t, []string{})
	if users := allowList(t); users != nil {
		t.Fatalf("allow list after an empty one was sent = %v, want none: the model is everyone's again", users)
	}

	setAside(t)
	addAgain(t, []string{"member-2"})
	if want := []string{"member-2"}; !reflect.DeepEqual(allowList(t), want) {
		t.Fatalf("allow list after another one was sent = %v, want %v", allowList(t), want)
	}
}

func TestListProvidersOfTenantExcludesOtherTenants(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	activeStatus := "1"
	rows := []interface{}{
		&entity.UserTenant{ID: "user-tenant-owner-2", UserID: "owner-2", TenantID: "tenant-2", Role: string(permission.RoleOwner), InvitedBy: "owner-2", Status: &activeStatus},
		&entity.UserTenant{ID: "user-tenant-member-2", UserID: "user-1", TenantID: "tenant-2", Role: string(permission.RoleNormal), InvitedBy: "owner-2", Status: &activeStatus},
		&entity.TenantModelProvider{ID: "provider-2", UserID: "owner-2", TenantID: "tenant-2", ProviderName: "Anthropic"},
	}
	for _, row := range rows {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("failed to seed %T: %v", row, err)
		}
	}

	providers, code, err := NewModelProviderService().ListProvidersOfTenant(serviceTestContext(t, "user-1", "user-1"))
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("ListProvidersOfTenant() = (%v, %v), want success", code, err)
	}
	if len(providers) != 1 || providers[0]["name"] != "OpenAI" {
		t.Fatalf("ListProvidersOfTenant() = %v, want only user-1's own-tenant OpenAI provider", providers)
	}
}

func TestListProviderInstancesUsesOwnedTenantProvider(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	activeStatus := "1"
	rows := []interface{}{
		&entity.UserTenant{ID: "user-tenant-owner-2", UserID: "owner-2", TenantID: "tenant-2", Role: string(permission.RoleOwner), InvitedBy: "owner-2", Status: &activeStatus},
		&entity.UserTenant{ID: "user-tenant-member-2", UserID: "user-1", TenantID: "tenant-2", Role: string(permission.RoleNormal), InvitedBy: "owner-2", Status: &activeStatus},
		&entity.TenantModelProvider{ID: "provider-2", UserID: "owner-2", TenantID: "tenant-2", ProviderName: "OpenAI"},
		&entity.TenantModelInstance{ID: "instance-2", ProviderID: "provider-2", InstanceName: "other-default", APIKey: "sk-other", Status: "active", Extra: "{}"},
	}
	for _, row := range rows {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("failed to seed %T: %v", row, err)
		}
	}

	service := NewModelProviderService()
	instances, code, err := service.ListProviderInstances(serviceTestContext(t, "user-1", "user-1"), "OpenAI")
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("ListProviderInstances() = (%v, %v), want success", code, err)
	}
	if len(instances) != 1 || instances[0]["id"] != "instance-1" {
		t.Fatalf("ListProviderInstances() = %v, want only the instance from user-1's own tenant", instances)
	}

	if instances, code, err = service.ListProviderInstances(serviceTestContext(t, "user-1", "user-1"), "provider-2"); err == nil || len(instances) != 0 {
		t.Fatalf("ListProviderInstances() for another tenant's provider = (%v, %v, %v), want it hidden", instances, code, err)
	}
}

// What the model settings page is told of the team's API keys. Its owner is
// told they own them; an admin of the team is told they may change them
// without owning them, by the operations the listing carries. An ordinary
// member, who may only use them, is told nothing.
func TestProviderInstancesTellTheTeamManagementFromTheOwner(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	seedListedModelTeam(t, db)
	service := NewModelProviderService()

	for _, viewer := range []struct {
		name   string
		userID string
		owns   bool
	}{
		{"the owner", "user-1", true},
		{"an admin", "admin-1", false},
	} {
		t.Run(viewer.name, func(t *testing.T) {
			ctx := serviceTestContext(t, viewer.userID, "user-1")
			instances, code, err := service.ListProviderInstances(ctx, "OpenAI")
			if err != nil || code != common.CodeSuccess || len(instances) != 1 {
				t.Fatalf("ListProviderInstances() = (%v, %v, %v), want the team's instance", instances, code, err)
			}
			if instances[0]["is_owner"] != viewer.owns {
				t.Errorf("is_owner = %v, want %v", instances[0]["is_owner"], viewer.owns)
			}
			// An owner holds everything by owning; an admin by read, write and
			// manage, which is what the page reads to offer a change.
			want := int32(permission.ResourcePermissionRead | permission.ResourcePermissionWrite | permission.ResourcePermissionManage)
			if viewer.owns {
				want = permission.ResourcePermissionOwner
			}
			if instances[0]["operator_permission"] != want {
				t.Errorf("operator_permission = %v, want %d", instances[0]["operator_permission"], want)
			}
			instance, code, err := service.ShowProviderInstance(ctx, "OpenAI", "default")
			if err != nil || code != common.CodeSuccess {
				t.Fatalf("ShowProviderInstance() = (%v, %v, %v), want success", instance, code, err)
			}
			if instance["is_owner"] != viewer.owns {
				t.Errorf("ShowProviderInstance() is_owner = %v, want %v", instance["is_owner"], viewer.owns)
			}
		})
	}
	if instances, code, err := service.ListProviderInstances(serviceTestContext(t, "member-1", "user-1"), "OpenAI"); err != nil || code != common.CodeSuccess || len(instances) != 0 {
		t.Fatalf("ListProviderInstances() as an ordinary member = (%v, %v, %v), want no instance", instances, code, err)
	}
}

func TestProviderModelListingUsesOwnedTenant(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	activeStatus := "1"
	rows := []interface{}{
		&entity.UserTenant{ID: "user-tenant-owner-2", UserID: "owner-2", TenantID: "tenant-2", Role: string(permission.RoleOwner), InvitedBy: "owner-2", Status: &activeStatus},
		&entity.UserTenant{ID: "user-tenant-member-2", UserID: "user-1", TenantID: "tenant-2", Role: string(permission.RoleNormal), InvitedBy: "owner-2", Status: &activeStatus},
		&entity.TenantModelProvider{ID: "provider-2", UserID: "owner-2", TenantID: "tenant-2", ProviderName: "OpenAI"},
		&entity.TenantModelInstance{ID: "instance-2", ProviderID: "provider-2", InstanceName: "default", APIKey: "sk-other", Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "model-2", ProviderID: "provider-2", InstanceID: "instance-2", ModelName: "foreign-model", ModelType: int(entity.ModelTypeChat), Status: "active"},
	}
	for _, row := range rows {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("failed to seed %T: %v", row, err)
		}
	}

	service := NewModelProviderService()
	models, err := service.ListInstanceModels(serviceTestContext(t, "user-1", "user-1"), "OpenAI", "default")
	if err != nil {
		t.Fatalf("ListInstanceModels() error = %v, want success", err)
	}
	if len(models) != 1 || models[0]["name"] != "gpt-test" {
		t.Fatalf("ListInstanceModels() = %v, want only user-1's own-tenant model", models)
	}

	if _, err = service.ListInstanceModels(serviceTestContext(t, "user-1", "user-1"), "provider-2", "default"); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("ListInstanceModels() for another tenant's provider error = %v, want record not found", err)
	}
	if _, err = service.SavedProviderModelTarget(serviceTestContext(t, "user-1", "user-1"), "provider-2", "default", SavedProviderModelOptions{}); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("SavedProviderModelTarget() for another tenant's provider error = %v, want record not found", err)
	}
}

// seedListedModelTags gives model-1 the capability tags in the form AddModel
// writes them: the catalog's thinking boolean, with a request dialect.
func seedListedModelTags(t *testing.T, db *gorm.DB) {
	t.Helper()
	extra := `{"vision":true,"tools":true,"thinking":true,"thinking_dialect":"zhipu"}`
	if err := db.Model(&entity.TenantModel{}).Where("id = ?", "model-1").Update("extra", extra).Error; err != nil {
		t.Fatalf("tag model-1: %v", err)
	}
}

// seedListedModelAllowList makes member-1 the only user allowed to use model-1.
func seedListedModelAllowList(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := dao.NewModelAllowedUserDAO().ReplaceForModel(context.Background(), db, "model-1", []string{"member-1"}); err != nil {
		t.Fatalf("seed the allow list of model-1: %v", err)
	}
}

// seedListedModelTeam adds an admin and an ordinary member to the team of
// user-1, which seedModelProviderServiceScope gives user-1 as its owner.
func seedListedModelTeam(t *testing.T, db *gorm.DB) {
	t.Helper()
	activeStatus := "1"
	rows := []interface{}{
		&entity.UserTenant{ID: "user-tenant-admin", UserID: "admin-1", TenantID: "user-1", Role: string(permission.RoleAdmin), InvitedBy: "user-1", Status: &activeStatus},
		&entity.UserTenant{ID: "user-tenant-member", UserID: "member-1", TenantID: "user-1", Role: string(permission.RoleNormal), InvitedBy: "user-1", Status: &activeStatus},
	}
	for _, row := range rows {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("failed to seed %T: %v", row, err)
		}
	}
}

// checkListedCapabilities checks one listed model's capability summary: the
// tags are there for everyone who sees the model.
func checkListedCapabilities(t *testing.T, entry map[string]interface{}) {
	t.Helper()
	capabilities, ok := entry["capabilities"].(modelconfig.Capabilities)
	if !ok {
		t.Fatalf("capabilities = %#v, want the model's capability summary", entry["capabilities"])
	}
	if !capabilities.Vision || !capabilities.Tools {
		t.Errorf("vision and tools = %v and %v, want both on from the tags", capabilities.Vision, capabilities.Tools)
	}
	if want := (modelconfig.Thinking{Supported: true, Dialect: modelconfig.DialectZhipu}); capabilities.Thinking != want {
		t.Errorf("thinking = %+v, want %+v", capabilities.Thinking, want)
	}
	// The capabilities describe the model. Who may use it is not among them.
	if capabilities.Local || capabilities.ContextLength != 0 {
		t.Errorf("local and context length = %v and %d, want them unset: the tags say nothing", capabilities.Local, capabilities.ContextLength)
	}
}

// checkListedAllowList checks what a listing says of a model's allow list.
// Team management is shown the list itself, an empty one included, and
// anyone else is shown nothing of it.
func checkListedAllowList(t *testing.T, entry map[string]interface{}, seesAllowList bool, want []string) {
	t.Helper()
	allowed, listed := entry["allow_users"].([]string)
	if !seesAllowList {
		if listed {
			t.Errorf("the entry has an allow list: %#v, want it held back from an ordinary member", entry["allow_users"])
		}
		return
	}
	if !listed || !reflect.DeepEqual(allowed, want) {
		t.Errorf("allow list = %#v (listed %v), want %#v", entry["allow_users"], listed, want)
	}
}

// checkListedThinkingDefault checks what a listing says of whether a model
// thinks by default. Team management is told it, and anyone else is told
// nothing of it: what a member is told stops at whether a model can think,
// which the capabilities say.
func checkListedThinkingDefault(t *testing.T, entry map[string]interface{}, manages bool, want bool) {
	t.Helper()
	value, listed := entry["thinking_default"].(bool)
	if !manages {
		if listed {
			t.Errorf("the entry says whether the model thinks by default: %#v, want it held back from an ordinary member", entry["thinking_default"])
		}
		return
	}
	if !listed || value != want {
		t.Errorf("thinking default = %#v (listed %v), want %v", entry["thinking_default"], listed, want)
	}
}

// listedNames is what a listing offers, by model name and in order.
func listedNames(t *testing.T, listing []map[string]interface{}) []string {
	t.Helper()
	names := make([]string, 0, len(listing))
	for _, entry := range listing {
		name, _ := entry["name"].(string)
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// listedModel finds the entry of a listing by its model name.
func listedModel(t *testing.T, listing []map[string]interface{}, name string) map[string]interface{} {
	t.Helper()
	for _, entry := range listing {
		if entry["name"] == name {
			return entry
		}
	}
	t.Fatalf("the listing has no model named %s: %v", name, listing)
	return nil
}

// An instance is the team's configuration, so it is team management, the owner
// and an admin alike, that this listing shows the allow list to.
func TestListInstanceModelsShowsTheAllowListToTeamManagement(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	seedListedModelTeam(t, db)
	seedListedModelTags(t, db)
	seedListedModelAllowList(t, db)
	// A row from before the list had a table of its own carries one in its
	// extra. That is not the list: the listing neither shows it nor takes it
	// for one.
	stale := &entity.TenantModel{ID: "model-stale", ProviderID: "provider-1", InstanceID: "instance-1", ModelName: "gpt-stale", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: `{"allow_users":["member-9"]}`}
	if err := db.Create(stale).Error; err != nil {
		t.Fatalf("failed to seed %T: %v", stale, err)
	}

	models, err := NewModelProviderService().ListInstanceModels(serviceTestContext(t, "user-1", "user-1"), "OpenAI", "default")
	if err != nil || len(models) != 2 {
		t.Fatalf("ListInstanceModels() = (%v, %v), want the two models of the instance", models, err)
	}
	entry, staleEntry := listedModel(t, models, "gpt-test"), listedModel(t, models, "gpt-stale")
	checkListedCapabilities(t, entry)
	if features, _ := entry["features"].([]string); !reflect.DeepEqual(features, []string{"thinking"}) {
		t.Errorf("features = %#v, want the thinking boolean read", features)
	}
	checkListedAllowList(t, entry, true, []string{"member-1"})
	checkListedAllowList(t, staleEntry, true, []string{})
	// Whether a model thinks by default is told with the list: gpt-test is
	// tagged to, and gpt-stale is neither tagged nor in the catalog.
	checkListedThinkingDefault(t, entry, true, true)
	checkListedThinkingDefault(t, staleEntry, true, false)
	for _, listed := range models {
		extra, _ := listed["extra"].(map[string]interface{})
		if _, has := extra["allow_users"]; has {
			t.Errorf("extra = %#v: the allow list has a table of its own and is no tag of the row", extra)
		}
	}

	// An instance is the team's configuration, so it is team management that
	// this listing shows the allow list to: the owner and an admin alike. An
	// ordinary member does not reach this listing at all, so the allow list is
	// out of their reach whatever they are shown.
	models, err = NewModelProviderService().ListInstanceModels(serviceTestContext(t, "admin-1", "user-1"), "OpenAI", "default")
	if err != nil || len(models) != 2 {
		t.Fatalf("ListInstanceModels() as the admin = (%v, %v), want the two models of the instance", models, err)
	}
	entry, staleEntry = listedModel(t, models, "gpt-test"), listedModel(t, models, "gpt-stale")
	checkListedAllowList(t, entry, true, []string{"member-1"})
	checkListedAllowList(t, staleEntry, true, []string{})
	checkListedThinkingDefault(t, entry, true, true)
	checkListedThinkingDefault(t, staleEntry, true, false)

	if models, err := NewModelProviderService().ListInstanceModels(serviceTestContext(t, "member-1", "user-1"), "OpenAI", "default"); err == nil || len(models) != 0 {
		t.Errorf("ListInstanceModels() as an ordinary member = (%v, %v), want the instance left to team management", models, err)
	}
}

// The listing offers what may be used. A model's allow list says who of the
// team may use it, so team management, which is shown every model and the
// list itself, is shown nothing held back; anyone else is shown a model only
// when its list is empty or has them on it.
func TestListModelsForUserInTenantOffersOnlyTheModelsACallerMayUse(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	if err := db.AutoMigrate(&entity.Tenant{}); err != nil {
		t.Fatalf("failed to migrate the tenant table: %v", err)
	}
	seedModelProviderServiceScope(t, db)
	seedListedModelTeam(t, db)
	seedListedModelTags(t, db)
	seedListedModelAllowList(t, db)
	// A model with no allow list is everyone's; team management is shown that
	// as an empty list. Another is for a user none of the listing's callers
	// are. A second ordinary member is on no list at all.
	open := &entity.TenantModel{ID: "model-open", ProviderID: "provider-1", InstanceID: "instance-1", ModelName: "gpt-open", ModelType: int(entity.ModelTypeChat), Status: "active"}
	hidden := &entity.TenantModel{ID: "model-hidden", ProviderID: "provider-1", InstanceID: "instance-1", ModelName: "gpt-hidden", ModelType: int(entity.ModelTypeChat), Status: "active"}
	activeStatus := "1"
	rows := []interface{}{
		open, hidden,
		&entity.UserTenant{ID: "user-tenant-member-2", UserID: "member-2", TenantID: "user-1", Role: string(permission.RoleNormal), InvitedBy: "user-1", Status: &activeStatus},
		&entity.Tenant{ID: "user-1"},
	}
	for _, row := range rows {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("failed to seed %T: %v", row, err)
		}
	}
	if err := dao.NewModelAllowedUserDAO().ReplaceForModel(context.Background(), db, hidden.ID, []string{"member-9"}); err != nil {
		t.Fatalf("seed the allow list of %s: %v", hidden.ID, err)
	}

	everything := []string{"gpt-hidden", "gpt-open", "gpt-test"}
	for _, lister := range []struct {
		name    string
		userID  string
		manages bool
		offered []string
	}{
		{name: "the owner", userID: "user-1", manages: true, offered: everything},
		{name: "an admin", userID: "admin-1", manages: true, offered: everything},
		{name: "a member on a model's list", userID: "member-1", offered: []string{"gpt-open", "gpt-test"}},
		{name: "a member on no list", userID: "member-2", offered: []string{"gpt-open"}},
	} {
		t.Run(lister.name, func(t *testing.T) {
			models, code, err := NewModelProviderService().ListModelsForUserInTenant(serviceTestContext(t, lister.userID, "user-1"), "user-1", nil, "", "")
			if err != nil || code != common.CodeSuccess {
				t.Fatalf("ListModelsForUserInTenant() = (%v, %v, %v), want success", models, code, err)
			}
			if names := listedNames(t, models); !reflect.DeepEqual(names, lister.offered) {
				t.Fatalf("ListModelsForUserInTenant() offers %v, want %v", names, lister.offered)
			}
			open := listedModel(t, models, "gpt-open")
			checkListedAllowList(t, open, lister.manages, []string{})
			checkListedThinkingDefault(t, open, lister.manages, false)
			if slices.Contains(lister.offered, "gpt-test") {
				restricted := listedModel(t, models, "gpt-test")
				checkListedCapabilities(t, restricted)
				checkListedAllowList(t, restricted, lister.manages, []string{"member-1"})
				checkListedThinkingDefault(t, restricted, lister.manages, true)
			}
			if slices.Contains(lister.offered, "gpt-hidden") {
				checkListedAllowList(t, listedModel(t, models, "gpt-hidden"), lister.manages, []string{"member-9"})
				checkListedThinkingDefault(t, listedModel(t, models, "gpt-hidden"), lister.manages, false)
			}
		})
	}
}

// Whether a model thinks by default, as the listing tells it to team management,
// is what the model gateway resolves the model to: the thinking tag on the
// model's row says, and where the row has none, the provider catalog's own
// default says. Nothing applies it to a call yet; it is what the model settings
// show.
func TestListedThinkingDefaultIsTheDefaultTheGatewayResolves(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	if err := db.AutoMigrate(&entity.Tenant{}); err != nil {
		t.Fatalf("failed to migrate the tenant table: %v", err)
	}
	activeStatus := "1"
	for _, row := range []interface{}{
		&entity.Tenant{ID: "user-1"},
		&entity.UserTenant{ID: "user-tenant-1", UserID: "user-1", TenantID: "user-1", Role: "owner", InvitedBy: "user-1", Status: &activeStatus},
		&entity.TenantModelProvider{ID: "provider-ds", UserID: "user-1", TenantID: "user-1", ProviderName: "DeepSeek"},
		&entity.TenantModelInstance{ID: "instance-ds", ProviderID: "provider-ds", InstanceName: "default", APIKey: "sk-test", Status: "active", Extra: "{}"},
		// The catalog says deepseek-v4-flash thinks by default, and knows
		// nothing of gpt-test.
		&entity.TenantModel{ID: "model-catalog", ProviderID: "provider-ds", InstanceID: "instance-ds", ModelName: "deepseek-v4-flash", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: `{"max_tokens":8192}`},
		&entity.TenantModel{ID: "model-off", ProviderID: "provider-ds", InstanceID: "instance-ds", ModelName: "deepseek-v4-flash", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: `{"max_tokens":8192,"thinking":false}`},
		&entity.TenantModel{ID: "model-unknown", ProviderID: "provider-ds", InstanceID: "instance-ds", ModelName: "gpt-test", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: `{"max_tokens":8192}`},
		&entity.TenantModel{ID: "model-tagged", ProviderID: "provider-ds", InstanceID: "instance-ds", ModelName: "gpt-test", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: `{"max_tokens":8192,"thinking":true}`},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("failed to seed %T: %v", row, err)
		}
	}
	ctx := serviceTestContext(t, "user-1", "user-1")
	models, code, err := NewModelProviderService().ListModelsForUserInTenant(ctx, "user-1", nil, "", "")
	if err != nil || code != common.CodeSuccess || len(models) != 4 {
		t.Fatalf("ListModelsForUserInTenant() = (%v, %v, %v), want the four models of the team", models, code, err)
	}
	for _, model := range []struct {
		id, name string
		want     bool
	}{
		{"model-catalog", "a row without the tag takes the catalog's default", true},
		{"model-off", "the tag turns off what the catalog turns on", false},
		{"model-unknown", "a model the catalog does not know thinks by no default", false},
		{"model-tagged", "the tag turns on what the catalog cannot say", true},
	} {
		var entry map[string]interface{}
		for _, listed := range models {
			if listed["model_id"] == model.id {
				entry = listed
			}
		}
		if entry == nil {
			t.Fatalf("%s is not listed: %v", model.id, models)
		}
		checkListedThinkingDefault(t, entry, true, model.want)

		// What the gateway resolves the model to says the same.
		target, err := modelconfig.ResolveForOwningTeam(ctx, db, model.id, entity.ModelTypeChat)
		if err != nil {
			t.Fatalf("resolve %s as the gateway does: %v", model.id, err)
		}
		resolved := target.Catalog != nil && target.Catalog.Thinking != nil && target.Catalog.Thinking.DefaultValue
		if resolved != model.want {
			t.Errorf("%s: the gateway resolves the default of %s to %v, want %v", model.id, model.name, resolved, model.want)
		}
	}
}

// rowsIn is how many rows of table a condition holds in the test's store. An
// empty condition counts every row.
func rowsIn(t *testing.T, table any, condition string, args ...any) int64 {
	t.Helper()
	query := dao.DB.Model(table)
	if condition != "" {
		query = query.Where(condition, args...)
	}
	var rows int64
	if err := query.Count(&rows).Error; err != nil {
		t.Fatalf("count %T: %v", table, err)
	}
	return rows
}

// The team's models, API keys and providers are managed by its owner and its
// admins alike: each of them changes any of them. An ordinary member is
// refused every change, and a refusal changes nothing.
func TestModelManagementIsTheTeamOwnerAndAdmins(t *testing.T) {
	keptModel := []CreateInstanceModelInfo{{ModelName: "gpt-test", ModelTypes: []string{"chat"}}}
	attempts := []struct {
		name string
		call func(ctx context.Context) (common.ErrorCode, error)
		// held is what the change left in the store.
		held func(t *testing.T)
	}{
		{"add a model", func(ctx context.Context) (common.ErrorCode, error) {
			return NewModelProviderService().AddModel(ctx, &AddModelRequest{ProviderName: "provider-1", InstanceName: "default", ModelName: "gpt-new", ModelTypes: []string{"chat"}})
		}, func(t *testing.T) {
			if rows := rowsIn(t, &entity.TenantModel{}, "model_name = ?", "gpt-new"); rows != 1 {
				t.Errorf("models named gpt-new = %d, want the one added", rows)
			}
		}},
		{"alter a model", func(ctx context.Context) (common.ErrorCode, error) {
			return NewModelProviderService().AlterModel(ctx, "provider-1", "default", "gpt-test", "", map[string]interface{}{"status": "inactive"})
		}, func(t *testing.T) {
			if rows := rowsIn(t, &entity.TenantModel{}, "id = ? AND status = ?", "model-1", "inactive"); rows != 1 {
				t.Errorf("model-1 rows set inactive = %d, want the altered one", rows)
			}
		}},
		{"delete a model", func(ctx context.Context) (common.ErrorCode, error) {
			return NewModelProviderService().DropInstanceModels(ctx, "provider-1", "default", []string{"gpt-test"})
		}, func(t *testing.T) {
			if rows := rowsIn(t, &entity.TenantModel{}, "id = ? AND status = ?", "model-1", "inactive"); rows != 1 {
				t.Errorf("model-1 rows set inactive = %d, want the deleted one", rows)
			}
		}},
		{"add an API key", func(ctx context.Context) (common.ErrorCode, error) {
			return NewModelProviderService().CreateProviderInstance(ctx, "provider-1", "second", "sk-typed-in", "", "", nil)
		}, func(t *testing.T) {
			if rows := rowsIn(t, &entity.TenantModelInstance{}, "provider_id = ? AND instance_name = ? AND api_key = ?", "provider-1", "second", "sk-typed-in"); rows != 1 {
				t.Errorf("instances named second with the typed key = %d, want the one added", rows)
			}
		}},
		{"alter an API key", func(ctx context.Context) (common.ErrorCode, error) {
			return NewModelProviderService().AlterProviderInstance(ctx, "provider-1", "default", "", json.RawMessage(`"sk-typed-in"`), false, "", "", keptModel)
		}, func(t *testing.T) {
			if rows := rowsIn(t, &entity.TenantModelInstance{}, "id = ? AND api_key = ?", "instance-1", "sk-typed-in"); rows != 1 {
				t.Errorf("instance-1 rows holding the typed key = %d, want the altered one", rows)
			}
		}},
		{"delete an API key", func(ctx context.Context) (common.ErrorCode, error) {
			return NewModelProviderService().DropProviderInstances(ctx, "provider-1", []string{"default"})
		}, func(t *testing.T) {
			if rows := rowsIn(t, &entity.TenantModelInstance{}, "id = ?", "instance-1"); rows != 0 {
				t.Errorf("instance-1 rows = %d, want the deleted one gone", rows)
			}
		}},
		{"delete the provider", func(ctx context.Context) (common.ErrorCode, error) {
			return NewModelProviderService().DeleteModelProvider(ctx, "provider-1")
		}, func(t *testing.T) {
			if rows := rowsIn(t, &entity.TenantModelProvider{}, "id = ?", "provider-1"); rows != 0 {
				t.Errorf("provider-1 rows = %d, want the deleted one gone", rows)
			}
		}},
	}
	unchanged := func(t *testing.T) {
		t.Helper()
		for _, counted := range []struct {
			table any
			want  int64
		}{{&entity.TenantModelProvider{}, 1}, {&entity.TenantModelInstance{}, 1}, {&entity.TenantModel{}, 1}} {
			if rows := rowsIn(t, counted.table, ""); rows != counted.want {
				t.Errorf("%T holds %d rows, want %d", counted.table, rows, counted.want)
			}
		}
		if rows := rowsIn(t, &entity.TenantModelInstance{}, "id = ? AND api_key = ?", "instance-1", "sk-test"); rows != 1 {
			t.Errorf("the API key was changed: instance-1 rows holding the stored key = %d, want 1", rows)
		}
		if rows := rowsIn(t, &entity.TenantModel{}, "id = ? AND status = ?", "model-1", "active"); rows != 1 {
			t.Errorf("the model was changed: active model-1 rows = %d, want 1", rows)
		}
	}
	for _, actor := range []struct {
		name    string
		userID  string
		manages bool
	}{{"the owner", "user-1", true}, {"an admin", "admin-1", true}, {"an ordinary member", "member-1", false}} {
		for _, attempt := range attempts {
			t.Run(actor.name+" "+attempt.name, func(t *testing.T) {
				db := setupModelProviderServiceTestDB(t)
				useModelProviderServiceTestDB(t, db)
				seedModelProviderServiceScope(t, db)
				seedListedModelTeam(t, db)

				code, err := attempt.call(serviceTestContext(t, actor.userID, "user-1"))
				if !actor.manages {
					// A provider the caller does not own is not found for a
					// change, and a change of what they may read is refused.
					if err == nil || (code != common.CodeForbidden && code != common.CodeNotFound) {
						t.Errorf("%s = (%v, %v), want a refusal", attempt.name, code, err)
					}
					unchanged(t)
					return
				}
				if err != nil || code != common.CodeSuccess {
					t.Fatalf("%s = (%v, %v), want success", attempt.name, code, err)
				}
				attempt.held(t)
			})
		}
	}
}

// Adding a provider is the team owner's and its admins' to do, and it is
// stored under the team owner whoever of them adds it, since it is under the
// team owner that the team's models resolve. An ordinary member is refused
// before anything is stored.
func TestAddModelProviderIsTheTeamOwnerAndAdmins(t *testing.T) {
	for _, actor := range []struct {
		name    string
		userID  string
		manages bool
	}{{"the owner", "user-1", true}, {"an admin", "admin-1", true}, {"an ordinary member", "member-1", false}} {
		t.Run(actor.name, func(t *testing.T) {
			db := setupModelProviderServiceTestDB(t)
			useModelProviderServiceTestDB(t, db)
			seedModelProviderServiceScope(t, db)
			seedListedModelTeam(t, db)

			code, err := NewModelProviderService().AddModelProvider(serviceTestContext(t, actor.userID, "user-1"), "Anthropic")
			if !actor.manages {
				if code != common.CodeForbidden || !errors.Is(err, errAddingProviderIsTeamManagement) {
					t.Fatalf("AddModelProvider() = (%v, %v), want the refusal of someone outside team management", code, err)
				}
				if rows := rowsIn(t, &entity.TenantModelProvider{}, "provider_name = ?", "Anthropic"); rows != 0 {
					t.Errorf("Anthropic providers stored = %d, want none", rows)
				}
				return
			}
			if err != nil || code != common.CodeSuccess {
				t.Fatalf("AddModelProvider() = (%v, %v), want success", code, err)
			}
			var provider entity.TenantModelProvider
			if err := db.Where("provider_name = ?", "Anthropic").First(&provider).Error; err != nil {
				t.Fatalf("the added provider is not stored: %v", err)
			}
			if provider.TenantID != "user-1" || provider.UserID != "user-1" {
				t.Errorf("the added provider belongs to user %q of team %q, want the team owner user-1 of user-1", provider.UserID, provider.TenantID)
			}
			// Adding what the team has again changes nothing.
			if code, err := NewModelProviderService().AddModelProvider(serviceTestContext(t, actor.userID, "user-1"), "Anthropic"); err != nil || code != common.CodeSuccess {
				t.Fatalf("AddModelProvider() again = (%v, %v), want success", code, err)
			}
			if rows := rowsIn(t, &entity.TenantModelProvider{}, "provider_name = ?", "Anthropic"); rows != 1 {
				t.Errorf("Anthropic providers stored = %d, want the one", rows)
			}
		})
	}
}

// An admin configures the team's models as its owner does. The provider they
// add goes under the team owner, and a model they put on it resolves for an
// ordinary member through the model gateway, held by the allow list the admin
// sets as one the owner set would hold them.
func TestAnAdminConfiguresTheModelsTheTeamResolves(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "true")
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	seedListedModelTeam(t, db)
	vendor := gatewaytest.NewVendor(t)
	service := NewModelProviderService()
	admin := serviceTestContext(t, "admin-1", "user-1")

	if code, err := service.AddModelProvider(admin, "OpenAI-API-Compatible"); err != nil || code != common.CodeSuccess {
		t.Fatalf("AddModelProvider() as the admin = (%v, %v), want success", code, err)
	}
	if rows := rowsIn(t, &entity.TenantModelProvider{}, "provider_name = ? AND tenant_id = ? AND user_id = ?", "OpenAI-API-Compatible", "user-1", "user-1"); rows != 1 {
		t.Fatalf("providers named OpenAI-API-Compatible under the team owner of team user-1 = %d, want the one added", rows)
	}
	if code, err := service.CreateProviderInstance(admin, "OpenAI-API-Compatible", "team", "sk-typed-in", vendor.URL(), "", nil); err != nil || code != common.CodeSuccess {
		t.Fatalf("CreateProviderInstance() as the admin = (%v, %v), want success", code, err)
	}
	if code, err := service.AddModel(admin, &AddModelRequest{ProviderName: "OpenAI-API-Compatible", InstanceName: "team", ModelName: "vendor-chat", ModelTypes: []string{"chat"}}); err != nil || code != common.CodeSuccess {
		t.Fatalf("AddModel() as the admin = (%v, %v), want success", code, err)
	}
	var added entity.TenantModel
	if err := db.Where("model_name = ?", "vendor-chat").First(&added).Error; err != nil {
		t.Fatalf("the added model is not stored: %v", err)
	}

	ask := func(ctx context.Context) (*modelModule.ChatResponse, error) {
		model, err := client.NewFactory().NewChatModel(ctx, added.ID)
		if err != nil {
			return nil, err
		}
		return model.ChatWithMessages(ctx, []modelModule.Message{{Role: "user", Content: "hello"}}, nil, nil)
	}
	answered := func(ctx context.Context) {
		t.Helper()
		answer, err := ask(ctx)
		if err != nil || answer == nil || answer.Answer == nil || *answer.Answer != "Hello from the vendor" {
			t.Fatalf("the model answered (%+v, %v), want the vendor's answer", answer, err)
		}
	}

	// A model with no allow list is everyone's on the team.
	answered(serviceTestContext(t, "member-1", "user-1"))
	if authorizations := vendor.Authorizations(); len(authorizations) != 1 || authorizations[0] != "Bearer sk-typed-in" {
		t.Fatalf("the provider was asked as %v, want once with the key the admin typed in", authorizations)
	}
	// The gateway counts the call as the member's who made it.
	if rows := rowsIn(t, &entity.ModelUsage{}, "user_id = ?", "member-1"); rows != 1 {
		t.Fatalf("usage rows of member-1 = %d, want their one call", rows)
	}

	// The allow list the admin sets is what the gateway holds the team to.
	if code, err := service.AlterModel(admin, "OpenAI-API-Compatible", "team", "vendor-chat", "", map[string]interface{}{"allow_users": []string{"member-2"}}); err != nil || code != common.CodeSuccess {
		t.Fatalf("AlterModel(allow list) as the admin = (%v, %v), want success", code, err)
	}
	if _, err := ask(serviceTestContext(t, "member-1", "user-1")); !errors.Is(err, gateway.ErrModelNotAllowed) {
		t.Fatalf("a member off the allow list got %v, want the refusal", err)
	}
	answered(serviceTestContext(t, "member-2", "user-1"))
}

// The settings page's listing shows the team's providers to whoever manages
// the team: its owner and an admin alike are shown the team owner's, which are
// the ones they may change. An ordinary member is shown only their own, and
// nothing of the owner's.
func TestProviderListingShowsTheTeamConfigurationToItsManagement(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	seedListedModelTeam(t, db)
	// A provider of the admin's own, of the same name as the team owner's, and
	// one of the member's.
	for _, row := range []interface{}{
		&entity.TenantModelProvider{ID: "provider-admin", UserID: "admin-1", TenantID: "user-1", ProviderName: "OpenAI"},
		&entity.TenantModelProvider{ID: "provider-member", UserID: "member-1", TenantID: "user-1", ProviderName: "Anthropic"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("failed to seed %T: %v", row, err)
		}
	}

	service := NewModelProviderService()
	// Each viewer is offered listed, withInstance saying whether what is
	// offered carries the team's API key, and is shown keys under the
	// provider the team owner's is named by.
	for _, viewer := range []struct {
		name         string
		userID       string
		listed       []string
		withInstance bool
		keys         []string
	}{
		{name: "the owner", userID: "user-1", listed: []string{"OpenAI"}, withInstance: true, keys: []string{"instance-1"}},
		{name: "an admin", userID: "admin-1", listed: []string{"OpenAI"}, withInstance: true, keys: []string{"instance-1"}},
		{name: "an ordinary member", userID: "member-1", listed: []string{"Anthropic"}, withInstance: false},
	} {
		t.Run(viewer.name, func(t *testing.T) {
			ctx := serviceTestContext(t, viewer.userID, "user-1")
			providers, code, err := service.ListProvidersOfTenant(ctx)
			if err != nil || code != common.CodeSuccess {
				t.Fatalf("ListProvidersOfTenant() = (%v, %v, %v), want success", providers, code, err)
			}
			if names := listedNames(t, providers); !reflect.DeepEqual(names, viewer.listed) {
				t.Fatalf("ListProvidersOfTenant() lists %v, want %v", names, viewer.listed)
			}
			// The team's API key is under the team owner's provider, which is
			// listed with its instance; the member's own provider has none.
			for _, provider := range providers {
				if has, _ := provider["has_instance"].(bool); has != viewer.withInstance {
					t.Errorf("%s has_instance = %v, want %v", provider["name"], has, viewer.withInstance)
				}
			}
			// By name, the team owner's is the provider whoever manages the
			// team is shown the API keys of, a row of their own of that name
			// notwithstanding. An ordinary member is shown none of them.
			instances, code, err := service.ListProviderInstances(ctx, "OpenAI")
			if err != nil || code != common.CodeSuccess {
				t.Fatalf("ListProviderInstances() = (%v, %v, %v), want success", instances, code, err)
			}
			var keys []string
			for _, instance := range instances {
				keys = append(keys, instance["id"].(string))
			}
			if !reflect.DeepEqual(keys, viewer.keys) {
				t.Errorf("ListProviderInstances() shows the keys %v, want %v", keys, viewer.keys)
			}
		})
	}
}

// Whoever manages the team may try a saved API key as it was saved. Sending
// the saved credential to another endpoint stays with whoever owns it.
func TestCheckConnectionLetsAnAdminTestASavedKeyAndOnlyTheOwnerRedirectIt(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	seedListedModelTeam(t, db)
	if err := db.Model(&entity.TenantModelInstance{}).Where("id = ?", "instance-1").Updates(map[string]interface{}{
		"api_key": "sk-stored-secret",
		"extra":   `{"region":"us-east-1","base_url":"https://stored.example"}`,
	}).Error; err != nil {
		t.Fatalf("update saved instance: %v", err)
	}
	provider := dao.GetModelProviderManager().FindProvider("OpenAI")
	if provider == nil {
		t.Fatal("OpenAI provider is not configured")
	}
	probe := &remoteModelProbeDriver{DummyModel: modelModule.NewDummyModel(nil, modelModule.URLSuffix{})}
	originalDriver := provider.ModelDriver
	provider.ModelDriver = probe
	t.Cleanup(func() { provider.ModelDriver = originalDriver })

	service := NewModelProviderService()
	ctx := serviceTestContext(t, "admin-1", "user-1")
	modelInfo := []CheckConnectionModelInfo{{ModelName: "gpt-test", ModelTypes: []string{"doc_parse"}}}
	code, err := service.CheckConnection(ctx, "OpenAI", CheckConnectionRequest{UseSavedCredentials: true, InstanceID: "instance-1", ModelInfo: modelInfo})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("CheckConnection(saved) as the admin = (%v, %v), want success", code, err)
	}
	if probe.checkCalls != 1 || probe.checkConfig == nil || probe.checkConfig.ApiKey == nil || *probe.checkConfig.ApiKey != "sk-stored-secret" {
		t.Fatalf("the saved key was asked for %d times with %+v, want once with the stored credential", probe.checkCalls, probe.checkConfig)
	}

	code, err = service.CheckConnection(ctx, "OpenAI", CheckConnectionRequest{
		UseSavedCredentials: true, BaseURL: "https://elsewhere.example", InstanceID: "instance-1", ModelInfo: modelInfo,
	})
	if err == nil || code != common.CodeNotFound {
		t.Fatalf("CheckConnection(saved key, another endpoint) as the admin = (%v, %v), want the hidden refusal", code, err)
	}
	if probe.checkCalls != 1 {
		t.Fatalf("the provider was asked %d times, want the saved credential kept from the other endpoint", probe.checkCalls)
	}
}

func TestShowProviderInstanceUsesOwnedTenantProvider(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	activeStatus := "1"
	rows := []interface{}{
		&entity.UserTenant{ID: "user-tenant-owner-2", UserID: "owner-2", TenantID: "tenant-2", Role: string(permission.RoleOwner), InvitedBy: "owner-2", Status: &activeStatus},
		&entity.UserTenant{ID: "user-tenant-member-2", UserID: "user-1", TenantID: "tenant-2", Role: string(permission.RoleNormal), InvitedBy: "owner-2", Status: &activeStatus},
		&entity.TenantModelProvider{ID: "provider-2", UserID: "owner-2", TenantID: "tenant-2", ProviderName: "OpenAI"},
		&entity.TenantModelInstance{ID: "instance-2", ProviderID: "provider-2", InstanceName: "default", APIKey: "sk-other", Status: "active", Extra: "{}"},
	}
	for _, row := range rows {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("failed to seed %T: %v", row, err)
		}
	}

	service := NewModelProviderService()
	ctx := serviceTestContext(t, "user-1", "user-1")
	instance, code, err := service.ShowProviderInstance(ctx, "OpenAI", "instance-1")
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("ShowProviderInstance() = (%v, %v), want success", code, err)
	}
	if instance["id"] != "instance-1" || instance["provider_id"] != "provider-1" {
		t.Fatalf("ShowProviderInstance() = %v, want user-1's own-tenant instance", instance)
	}
	if instance["is_owner"] != true {
		t.Fatalf("ShowProviderInstance() is_owner = %v, want true", instance["is_owner"])
	}
	if _, exists := instance["api_key"]; exists {
		t.Fatalf("ShowProviderInstance() returned the stored API key: %v", instance["api_key"])
	}
	if instance["api_key_configured"] != true {
		t.Fatalf("ShowProviderInstance() api_key_configured = %v, want true", instance["api_key_configured"])
	}
	if status, ok := instance["credential_status"].(map[string]bool); !ok || status["api_key"] != true {
		t.Fatalf("ShowProviderInstance() credential_status = %v, want api_key configured", instance["credential_status"])
	}

	if _, code, err = service.ShowProviderInstance(ctx, "provider-2", "instance-2"); err == nil || code != common.CodeNotFound {
		t.Fatalf("ShowProviderInstance() for another tenant's provider = (%v, %v), want hidden provider", code, err)
	}
}

func TestProviderInstanceCredentialMetadataDoesNotExposeSecrets(t *testing.T) {
	apiKey := `{"api_key":"sk-secret","group_id":"group-1","auth_mode":"bedrock_api_key","aws_role_arn":"arn:aws:iam::123456789012:role/model","bedrock_api_key":"br-secret","bedrock_region":"us-east-1","google_service_account_key":"google-secret","unknown_secret":"hidden"}`
	configured, config, status, _ := providerInstanceCredentialMetadata(apiKey)
	if !configured {
		t.Fatal("providerInstanceCredentialMetadata() configured = false, want true")
	}
	if config["group_id"] != "group-1" || config["auth_mode"] != "bedrock_api_key" || config["bedrock_region"] != "us-east-1" {
		t.Fatalf("safe config = %v, missing expected fields", config)
	}
	for _, secret := range []string{"api_key", "aws_role_arn", "bedrock_api_key", "unknown_secret"} {
		if _, exists := config[secret]; exists {
			t.Fatalf("safe config contains secret field %q: %v", secret, config)
		}
	}
	if status["api_key"] != true || status["aws_role_arn"] != true || status["bedrock_api_key"] != true || status["google_service_account_key"] != true || status["unknown_secret"] != true {
		t.Fatalf("credential status = %v, want configured secret field names", status)
	}
}

func TestMergeProviderAPIKeyPreservesBlankCredentialsAndSupportsClear(t *testing.T) {
	tests := []struct {
		name      string
		existing  string
		submitted string
		clear     bool
		want      map[string]string
	}{
		{
			name:      "blank plain key keeps existing",
			existing:  "sk-existing",
			submitted: `""`,
			want:      map[string]string{"api_key": "sk-existing"},
		},
		{
			name:      "structured update keeps blank secrets and updates metadata",
			existing:  `{"api_key":"sk-existing","group_id":"old-group","bedrock_sk":"aws-secret"}`,
			submitted: `{"api_key":"","group_id":"new-group"}`,
			want:      map[string]string{"api_key": "sk-existing", "group_id": "new-group", "bedrock_sk": "aws-secret"},
		},
		{
			name:      "null removes one credential and keeps the rest",
			existing:  `{"api_key":"sk-existing","bedrock_api_key":"br-secret","bedrock_region":"us-east-1"}`,
			submitted: `{"bedrock_api_key":null}`,
			want:      map[string]string{"api_key": "sk-existing", "bedrock_region": "us-east-1"},
		},
		{
			name:      "clear removes old secret fields before applying new config",
			existing:  `{"api_key":"sk-existing","bedrock_sk":"aws-secret"}`,
			submitted: `{"auth_mode":"iam_role","aws_role_arn":"arn:aws:iam::1:role/model"}`,
			clear:     true,
			want:      map[string]string{"auth_mode": "iam_role", "aws_role_arn": "arn:aws:iam::1:role/model"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := mergeProviderAPIKey(tt.existing, json.RawMessage(tt.submitted), tt.clear)
			if err != nil {
				t.Fatalf("mergeProviderAPIKey() error = %v", err)
			}
			var gotMap map[string]string
			if err = json.Unmarshal([]byte(got), &gotMap); err != nil {
				gotMap = map[string]string{"api_key": got}
			}
			if !reflect.DeepEqual(gotMap, tt.want) {
				t.Fatalf("mergeProviderAPIKey() = %v, want %v", gotMap, tt.want)
			}
		})
	}
}

// TestSavedProviderModelTargetNamesTheInstanceWithoutItsCredential verifies
// that model discovery names a saved instance to the gateway and carries none
// of its credential, and that the provider is still asked with the endpoint and
// the key the instance saved.
func TestSavedProviderModelTargetNamesTheInstanceWithoutItsCredential(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "true")
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	vendor := gatewaytest.NewVendor(t)
	activeStatus := string(entity.TenantMembershipStatusJoined)
	if err := db.Model(&entity.TenantModelProvider{}).Where("id = ?", "provider-1").Update("tenant_id", "tenant-1").Error; err != nil {
		t.Fatalf("move provider into test tenant: %v", err)
	}
	if err := db.Model(&entity.TenantModelInstance{}).Where("id = ?", "instance-1").Updates(map[string]interface{}{
		"api_key": "sk-owner-secret",
		"extra":   `{"region":"us-east-1","base_url":"` + vendor.URL() + `"}`,
	}).Error; err != nil {
		t.Fatalf("update saved instance: %v", err)
	}
	if err := db.Create(&entity.UserTenant{
		ID: "user-tenant-owner", UserID: "user-1", TenantID: "tenant-1", Role: string(permission.RoleOwner), Status: &activeStatus,
	}).Error; err != nil {
		t.Fatalf("seed tenant owner: %v", err)
	}

	svc := NewModelProviderService()
	ownerCtx := serviceTestContext(t, "user-1", "tenant-1")
	saved, err := svc.SavedProviderModelTarget(ownerCtx, "OpenAI", "default", SavedProviderModelOptions{})
	if err != nil {
		t.Fatalf("SavedProviderModelTarget(stored credentials) error = %v, want success", err)
	}
	if saved.ProviderName != "OpenAI" || saved.Target.InstanceID != "instance-1" || saved.Target.BaseURL != nil || saved.Target.Region != nil || len(saved.Target.APIKeyConfig) != 0 || !saved.Reachable {
		t.Fatalf("saved provider model = %+v, want the instance named and nothing overridden", saved)
	}
	// What crosses to the gateway is the target, and nothing in it opens the instance.
	target, err := json.Marshal(protocol.SavedProvider(saved.Target))
	if err != nil {
		t.Fatalf("write the target: %v", err)
	}
	if strings.Contains(string(target), "sk-owner-secret") {
		t.Fatalf("the target carries the stored key: %s", target)
	}

	ownerURL := "https://owner-override.example"
	ownerRegion := "eu-west-1"
	ownerSaved, err := svc.SavedProviderModelTarget(ownerCtx, "OpenAI", "default", SavedProviderModelOptions{
		APIKeyConfig: json.RawMessage(`{"group_id":"owner-group"}`),
		BaseURL:      &ownerURL,
		Region:       &ownerRegion,
	})
	if err != nil {
		t.Fatalf("SavedProviderModelTarget(owner overrides) error = %v, want success", err)
	}
	if ownerSaved.Target.BaseURL == nil || *ownerSaved.Target.BaseURL != ownerURL || ownerSaved.Target.Region == nil || *ownerSaved.Target.Region != ownerRegion ||
		string(ownerSaved.Target.APIKeyConfig) != `{"group_id":"owner-group"}` {
		t.Fatalf("owner overrides = %+v, want the endpoint and the configuration the owner sent", ownerSaved.Target)
	}

	// Asked through the gateway, the provider is reached at the stored endpoint
	// with the stored key.
	listed, err := client.Default().ListModels(ownerCtx, protocol.SavedProvider(saved.Target))
	if err != nil {
		t.Fatalf("list the models of the saved instance: %v", err)
	}
	if len(listed) != 1 || listed[0].Name != "vendor-chat" {
		t.Fatalf("the saved instance serves %v, want the vendor's model", listed)
	}
	if authorizations := vendor.Authorizations(); len(authorizations) != 1 || authorizations[0] != "Bearer sk-owner-secret" {
		t.Fatalf("the provider was asked as %v, want the stored key", authorizations)
	}
}

func TestCheckConnectionDeniesBeforeCallingProvider(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	activeStatus := "1"
	if err := db.Create(&entity.UserTenant{
		ID:        "user-tenant-member",
		UserID:    "member-1",
		TenantID:  "tenant-1",
		Role:      string(permission.RoleNormal),
		InvitedBy: "user-1",
		Status:    &activeStatus,
	}).Error; err != nil {
		t.Fatalf("seed tenant member: %v", err)
	}

	provider := dao.GetModelProviderManager().FindProvider("OpenAI")
	if provider == nil {
		t.Fatal("OpenAI provider is not configured")
	}
	probe := &remoteModelProbeDriver{DummyModel: modelModule.NewDummyModel(nil, modelModule.URLSuffix{})}
	originalDriver := provider.ModelDriver
	provider.ModelDriver = probe
	t.Cleanup(func() { provider.ModelDriver = originalDriver })

	code, err := NewModelProviderService().CheckConnection(serviceTestContext(t, "member-1", "tenant-1", "user-1"), "OpenAI", CheckConnectionRequest{
		APIKey:     json.RawMessage(`"sk-test"`),
		Region:     "default",
		InstanceID: "instance-1",
	})
	if err == nil || code != common.CodeNotFound {
		t.Fatalf("CheckConnection() = (%v, %v), want hidden update denial", code, err)
	}
	if probe.checkCalls != 0 {
		t.Fatalf("provider was contacted %d times before authorization", probe.checkCalls)
	}
}

func TestCheckConnectionUsesStoredCredentialsAndAllowsOwnerOverrides(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	if err := db.Model(&entity.TenantModelProvider{}).Where("id = ?", "provider-1").Update("tenant_id", "tenant-1").Error; err != nil {
		t.Fatalf("move provider into test tenant: %v", err)
	}
	if err := db.Model(&entity.TenantModelInstance{}).Where("id = ?", "instance-1").Updates(map[string]interface{}{
		"api_key": "sk-stored-secret",
		"extra":   `{"region":"us-east-1","base_url":"https://stored.example"}`,
	}).Error; err != nil {
		t.Fatalf("update saved instance: %v", err)
	}

	provider := dao.GetModelProviderManager().FindProvider("OpenAI")
	if provider == nil {
		t.Fatal("OpenAI provider is not configured")
	}
	probe := &remoteModelProbeDriver{DummyModel: modelModule.NewDummyModel(nil, modelModule.URLSuffix{})}
	originalDriver := provider.ModelDriver
	provider.ModelDriver = probe
	t.Cleanup(func() { provider.ModelDriver = originalDriver })

	service := NewModelProviderService()
	ctx := serviceTestContext(t, "user-1", "tenant-1", "user-1")
	modelInfo := []CheckConnectionModelInfo{{ModelName: "gpt-test", ModelTypes: []string{"doc_parse"}}}
	code, err := service.CheckConnection(ctx, "OpenAI", CheckConnectionRequest{
		UseSavedCredentials: true,
		InstanceID:          "instance-1",
		ModelInfo:           modelInfo,
	})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("CheckConnection(saved) = (%v, %v), want success", code, err)
	}
	if probe.checkConfig == nil || probe.checkConfig.ApiKey == nil || *probe.checkConfig.ApiKey != "sk-stored-secret" {
		t.Fatalf("saved API key = %+v, want stored credential", probe.checkConfig)
	}
	if probe.checkConfig.BaseURL == nil || *probe.checkConfig.BaseURL != "https://stored.example" || probe.checkConfig.Region == nil || *probe.checkConfig.Region != "us-east-1" {
		t.Fatalf("saved endpoint config = %+v, want persisted endpoint settings", probe.checkConfig)
	}

	code, err = service.CheckConnection(ctx, "OpenAI", CheckConnectionRequest{
		BaseURL:    "https://attacker.example",
		InstanceID: "instance-1",
		ModelInfo:  modelInfo,
	})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("CheckConnection(custom endpoint) = (%v, %v), want provider probe success", code, err)
	}
	if probe.checkConfig == nil || probe.checkConfig.ApiKey == nil || *probe.checkConfig.ApiKey != "" {
		t.Fatalf("custom endpoint received saved credential: %+v", probe.checkConfig)
	}
	if probe.checkConfig.BaseURL == nil || *probe.checkConfig.BaseURL != "https://attacker.example" {
		t.Fatalf("custom endpoint = %+v, want caller-supplied URL", probe.checkConfig)
	}

	code, err = service.CheckConnection(ctx, "OpenAI", CheckConnectionRequest{
		UseSavedCredentials: true,
		BaseURL:             "https://owner-override.example",
		Region:              "eu-west-1",
		APIKeyConfig:        json.RawMessage(`{"group_id":"owner-group"}`),
		InstanceID:          "instance-1",
		ModelInfo:           modelInfo,
	})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("CheckConnection(owner saved credential overrides) = (%v, %v), want success", code, err)
	}
	if probe.checkConfig == nil || probe.checkConfig.ApiKey == nil || *probe.checkConfig.ApiKey != `{"api_key":"sk-stored-secret","group_id":"owner-group"}` {
		t.Fatalf("owner-saved API key config = %+v, want stored key plus config override", probe.checkConfig)
	}
	if probe.checkConfig.BaseURL == nil || *probe.checkConfig.BaseURL != "https://owner-override.example" || probe.checkConfig.Region == nil || *probe.checkConfig.Region != "eu-west-1" {
		t.Fatalf("owner-saved endpoint override = %+v, want supplied URL and region", probe.checkConfig)
	}
}

func TestModelProviderServiceAlterModelRejectsInvalidStatus(t *testing.T) {
	ctx := serviceTestContext(t, "user-1", "tenant-1")
	code, err := NewModelProviderService().AlterModel(ctx, "OpenAI", "default", "", "model-1", map[string]interface{}{"status": "disabled"})
	if err == nil {
		t.Fatalf("AlterModel() error = nil, want invalid status error")
	}
	if code != common.CodeBadRequest {
		t.Fatalf("code = %v, want %v", code, common.CodeBadRequest)
	}
	if !strings.Contains(err.Error(), "status must be") {
		t.Fatalf("error = %v, want status validation message", err)
	}
}

func TestModelProviderServiceAlterModelRejectsMissingModelSelector(t *testing.T) {
	ctx := serviceTestContext(t, "user-1", "tenant-1")
	code, err := NewModelProviderService().AlterModel(ctx, "OpenAI", "default", "", "", map[string]interface{}{"status": "active"})
	if err == nil {
		t.Fatalf("AlterModel() error = nil, want missing model selector error")
	}
	if code != common.CodeBadRequest {
		t.Fatalf("code = %v, want %v", code, common.CodeBadRequest)
	}
	if !strings.Contains(err.Error(), "model name or model ID is required") {
		t.Fatalf("error = %v, want missing model selector message", err)
	}
}

func TestModelProviderServiceAlterModelRejectsWrongScopedModelID(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	if err := db.Create(&entity.TenantModelInstance{ID: "instance-2", ProviderID: "provider-1", InstanceName: "other", APIKey: "sk-test", Status: "active", Extra: "{}"}).Error; err != nil {
		t.Fatalf("failed to seed second instance: %v", err)
	}

	ctx := serviceTestContext(t, "user-1", "user-1")
	code, err := NewModelProviderService().AlterModel(ctx, "OpenAI", "other", "", "model-1", map[string]interface{}{"status": "inactive"})
	if err == nil {
		t.Fatalf("AlterModel() error = nil, want not found error")
	}
	if code != common.CodeNotFound {
		t.Fatalf("code = %v, want %v", code, common.CodeNotFound)
	}
}

func TestParseModelName(t *testing.T) {
	tests := []struct {
		name         string
		composite    string
		wantModel    string
		wantInstance string
		wantProvider string
		wantErr      bool
	}{
		{
			name:         "three parts: model@instance@provider",
			composite:    "text-embedding-3-small@primary@OpenAI",
			wantModel:    "text-embedding-3-small",
			wantInstance: "primary",
			wantProvider: "OpenAI",
		},
		{
			name:         "two parts: model@provider defaults instance",
			composite:    "BAAI/bge-m3@Builtin",
			wantModel:    "BAAI/bge-m3",
			wantInstance: "default",
			wantProvider: "Builtin",
		},
		{
			name:      "single part bare name returns error",
			composite: "BAAI/bge-m3",
			wantErr:   true,
		},
		{
			name:         "embedded @ in modelName preserved (four parts)",
			composite:    "text-embedding-nomic-embed-text-v1.5@q8_0@default@LM-Studio",
			wantModel:    "text-embedding-nomic-embed-text-v1.5@q8_0",
			wantInstance: "default",
			wantProvider: "LM-Studio",
		},
		{
			name:         "multiple embedded @ in modelName preserved (five parts)",
			composite:    "org/repo@tag@1.0@default@Ollama",
			wantModel:    "org/repo@tag@1.0",
			wantInstance: "default",
			wantProvider: "Ollama",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			model, instance, provider, err := common.ParseCompositeModelName(tt.composite)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("parseModelName(%q) error = nil, want error", tt.composite)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseModelName(%q) unexpected error: %v", tt.composite, err)
			}
			if model != tt.wantModel {
				t.Errorf("parseModelName(%q) model = %q, want %q", tt.composite, model, tt.wantModel)
			}
			if instance != tt.wantInstance {
				t.Errorf("parseModelName(%q) instance = %q, want %q", tt.composite, instance, tt.wantInstance)
			}
			if provider != tt.wantProvider {
				t.Errorf("parseModelName(%q) provider = %q, want %q", tt.composite, provider, tt.wantProvider)
			}
		})
	}
}

func TestDropProviderInstancesRollsBackWhenInstanceDeleteFails(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)

	// Force the second delete (tenant_model_instance) to fail so the
	// transaction must roll back the already-applied tenant_model delete.
	if err := db.Callback().Delete().Before("gorm:DELETE").Register(
		"test:fail_tenant_model_instance_delete",
		func(tx *gorm.DB) {
			if tx.Statement != nil && tx.Statement.Table == "tenant_model_instance" {
				_ = tx.AddError(errors.New("forced tenant_model_instance delete failure"))
			}
		},
	); err != nil {
		t.Fatalf("failed to register failing delete callback: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Callback().Delete().Remove("test:fail_tenant_model_instance_delete")
	})

	code, err := NewModelProviderService().DropProviderInstances(serviceTestContext(t, "user-1", "user-1"), "provider-1", []string{"instance-1"})
	if err == nil {
		t.Fatalf("DropProviderInstances() error = nil, want forced instance delete failure")
	}
	if code != common.CodeServerError {
		t.Fatalf("code = %v, want %v", code, common.CodeServerError)
	}

	var modelCount int64
	if err := db.Model(&entity.TenantModel{}).Where("instance_id = ?", "instance-1").Count(&modelCount).Error; err != nil {
		t.Fatalf("failed to count tenant models: %v", err)
	}
	if modelCount != 1 {
		t.Fatalf("rollback must keep tenant models for the instance, got %d rows", modelCount)
	}
}

// seedDeepSeekProvidersForeignFirst inserts a DeepSeek provider plus a "ds"
// instance into tenant-1 before tenant-2, so both insertion order and the
// tenant_id index order put tenant-1 first. Any provider lookup that scans
// every tenant a user belongs to therefore resolves tenant-1, and every
// assertion about tenant-2 fails unless the lookup stays inside the request's
// active tenant.
func seedDeepSeekProvidersForeignFirst(t *testing.T, db *gorm.DB, tenant1UserID, tenant2UserID string) {
	t.Helper()
	activeStatus := entity.TenantMembershipStatusJoined
	rows := []interface{}{
		&entity.UserTenant{ID: "user-tenant-1", UserID: tenant1UserID, TenantID: "tenant-1", Role: string(permission.RoleOwner), InvitedBy: tenant1UserID, Status: &activeStatus},
		&entity.TenantModelProvider{ID: "provider-1", UserID: tenant1UserID, TenantID: "tenant-1", ProviderName: "DeepSeek"},
		&entity.TenantModelInstance{ID: "instance-1", ProviderID: "provider-1", InstanceName: "ds", APIKey: "sk-tenant-1", Status: "active", Extra: "{}"},
		&entity.UserTenant{ID: "user-tenant-2", UserID: tenant2UserID, TenantID: "tenant-2", Role: string(permission.RoleOwner), InvitedBy: tenant2UserID, Status: &activeStatus},
		&entity.TenantModelProvider{ID: "provider-2", UserID: tenant2UserID, TenantID: "tenant-2", ProviderName: "DeepSeek"},
		&entity.TenantModelInstance{ID: "instance-2", ProviderID: "provider-2", InstanceName: "ds", APIKey: "sk-tenant-2", Status: "active", Extra: "{}"},
	}
	for _, row := range rows {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("failed to seed %T: %v", row, err)
		}
	}
}

func reloadTenantModelInstance(t *testing.T, db *gorm.DB, id string) *entity.TenantModelInstance {
	t.Helper()
	var instance entity.TenantModelInstance
	if err := db.Where("id = ?", id).First(&instance).Error; err != nil {
		t.Fatalf("failed to reload instance %s: %v", id, err)
	}
	return &instance
}

// TestAlterProviderInstanceUsesActiveTenantProvider pins the reported bug: the
// saved instance belongs to the active tenant's DeepSeek provider even though
// the user can also read another tenant's same-named provider.
func TestAlterProviderInstanceUsesActiveTenantProvider(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedDeepSeekProvidersForeignFirst(t, db, "owner-2", "user-1")

	activeStatus := entity.TenantMembershipStatusJoined
	if err := db.Create(&entity.UserTenant{
		ID: "user-tenant-1-member", UserID: "user-1", TenantID: "tenant-1", Role: string(permission.RoleNormal), InvitedBy: "owner-2", Status: &activeStatus,
	}).Error; err != nil {
		t.Fatalf("failed to seed tenant-1 membership: %v", err)
	}

	code, err := NewModelProviderService().AlterProviderInstance(
		serviceTestContext(t, "user-1", "tenant-2"),
		"DeepSeek",
		"instance-2",
		"ds",
		json.RawMessage(`"sk-tenant-2-updated"`),
		false,
		"https://api.deepseek.com",
		"default",
		[]CreateInstanceModelInfo{{ModelName: "deepseek-v4-pro", ModelTypes: []string{"chat"}, MaxTokens: 8192}},
	)
	if err != nil {
		t.Fatalf("AlterProviderInstance() error = %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("code = %v, want %v", code, common.CodeSuccess)
	}

	instance2 := reloadTenantModelInstance(t, db, "instance-2")
	if instance2.APIKey != "sk-tenant-2-updated" {
		t.Fatalf("instance-2 api_key = %q, want the submitted key", instance2.APIKey)
	}
	if !strings.Contains(instance2.Extra, "https://api.deepseek.com") {
		t.Fatalf("instance-2 extra = %q, want the submitted base_url", instance2.Extra)
	}
	instance1 := reloadTenantModelInstance(t, db, "instance-1")
	if instance1.APIKey != "sk-tenant-1" {
		t.Fatalf("instance-1 api_key = %q, want it untouched", instance1.APIKey)
	}

	var models []*entity.TenantModel
	if err := db.Where("instance_id = ?", "instance-2").Find(&models).Error; err != nil {
		t.Fatalf("failed to list models: %v", err)
	}
	if len(models) != 1 || models[0].ModelName != "deepseek-v4-pro" || models[0].ProviderID != "provider-2" {
		t.Fatalf("models = %#v, want one model under provider-2", models)
	}

	var foreignModels int64
	if err := db.Model(&entity.TenantModel{}).Where("instance_id = ?", "instance-1").Count(&foreignModels).Error; err != nil {
		t.Fatalf("failed to count instance-1 models: %v", err)
	}
	if foreignModels != 0 {
		t.Fatalf("instance-1 models = %d, want none", foreignModels)
	}
}

// TestAlterProviderInstanceReportsInstanceProviderMismatch covers the instance
// identifier of another provider inside the same tenant: the request must fail
// with an explicit message and leave the data untouched.
func TestAlterProviderInstanceReportsInstanceProviderMismatch(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	activeStatus := entity.TenantMembershipStatusJoined
	rows := []interface{}{
		&entity.UserTenant{ID: "user-tenant-2", UserID: "user-1", TenantID: "tenant-2", Role: string(permission.RoleOwner), InvitedBy: "user-1", Status: &activeStatus},
		&entity.TenantModelProvider{ID: "provider-deepseek", UserID: "user-1", TenantID: "tenant-2", ProviderName: "DeepSeek"},
		&entity.TenantModelInstance{ID: "instance-deepseek", ProviderID: "provider-deepseek", InstanceName: "ds", APIKey: "sk-deepseek", Status: "active", Extra: "{}"},
		&entity.TenantModelProvider{ID: "provider-openai", UserID: "user-1", TenantID: "tenant-2", ProviderName: "OpenAI"},
	}
	for _, row := range rows {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("failed to seed %T: %v", row, err)
		}
	}

	code, err := NewModelProviderService().AlterProviderInstance(
		serviceTestContext(t, "user-1", "tenant-2"),
		"OpenAI",
		"instance-deepseek",
		"ds",
		json.RawMessage(`"sk-testfixture-12f8f6cd9"`),
		false,
		"",
		"",
		[]CreateInstanceModelInfo{{ModelName: "gpt-test", ModelTypes: []string{"chat"}, MaxTokens: 8192}},
	)
	if err == nil {
		t.Fatal("AlterProviderInstance() error = nil, want an instance/provider mismatch")
	}
	if code != common.CodeNotFound {
		t.Fatalf("code = %v, want %v", code, common.CodeNotFound)
	}
	if !strings.Contains(err.Error(), "does not belong to provider") {
		t.Fatalf("error = %q, want an explicit mismatch message", err)
	}

	instance := reloadTenantModelInstance(t, db, "instance-deepseek")
	if instance.APIKey != "sk-deepseek" {
		t.Fatalf("api_key = %q, want the original key", instance.APIKey)
	}
	var modelCount int64
	if err := db.Model(&entity.TenantModel{}).Where("instance_id = ?", "instance-deepseek").Count(&modelCount).Error; err != nil {
		t.Fatalf("failed to count models: %v", err)
	}
	if modelCount != 0 {
		t.Fatalf("models = %d, want no writes after the mismatch", modelCount)
	}
}

// TestAlterProviderInstanceScopesToActiveTenant saves the same provider name in
// two tenants owned by one user and asserts each save touches only its own row.
func TestAlterProviderInstanceScopesToActiveTenant(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedDeepSeekProvidersForeignFirst(t, db, "user-1", "user-1")

	service := NewModelProviderService()
	if code, err := service.AlterProviderInstance(
		serviceTestContext(t, "user-1", "tenant-2"),
		"DeepSeek", "instance-2", "ds", json.RawMessage(`"sk-from-tenant-2"`), false, "", "",
		[]CreateInstanceModelInfo{{ModelName: "model-2", ModelTypes: []string{"chat"}, MaxTokens: 8192}},
	); err != nil || code != common.CodeSuccess {
		t.Fatalf("AlterProviderInstance(tenant-2) = (%v, %v), want success", code, err)
	}
	if code, err := service.AlterProviderInstance(
		serviceTestContext(t, "user-1", "tenant-1"),
		"DeepSeek", "instance-1", "ds", json.RawMessage(`"sk-from-tenant-1"`), false, "", "",
		[]CreateInstanceModelInfo{{ModelName: "model-1", ModelTypes: []string{"chat"}, MaxTokens: 8192}},
	); err != nil || code != common.CodeSuccess {
		t.Fatalf("AlterProviderInstance(tenant-1) = (%v, %v), want success", code, err)
	}

	instance2 := reloadTenantModelInstance(t, db, "instance-2")
	if instance2.APIKey != "sk-from-tenant-2" {
		t.Fatalf("instance-2 api_key = %q, want %q", instance2.APIKey, "sk-from-tenant-2")
	}
	instance1 := reloadTenantModelInstance(t, db, "instance-1")
	if instance1.APIKey != "sk-from-tenant-1" {
		t.Fatalf("instance-1 api_key = %q, want %q", instance1.APIKey, "sk-from-tenant-1")
	}

	var models2, models1 []*entity.TenantModel
	if err := db.Where("provider_id = ?", "provider-2").Find(&models2).Error; err != nil {
		t.Fatalf("failed to list provider-2 models: %v", err)
	}
	if err := db.Where("provider_id = ?", "provider-1").Find(&models1).Error; err != nil {
		t.Fatalf("failed to list provider-1 models: %v", err)
	}
	if len(models2) != 1 || models2[0].ModelName != "model-2" || models2[0].InstanceID != "instance-2" {
		t.Fatalf("provider-2 models = %#v, want model-2 on instance-2", models2)
	}
	if len(models1) != 1 || models1[0].ModelName != "model-1" || models1[0].InstanceID != "instance-1" {
		t.Fatalf("provider-1 models = %#v, want model-1 on instance-1", models1)
	}
}

// TestAddModelUsesActiveTenantProvider keeps AddModel inside the active tenant.
func TestAddModelUsesActiveTenantProvider(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedDeepSeekProvidersForeignFirst(t, db, "user-1", "user-1")

	code, err := NewModelProviderService().AddModel(
		serviceTestContext(t, "user-1", "tenant-2"),
		&AddModelRequest{ProviderName: "DeepSeek", InstanceName: "instance-2", ModelName: "added-model", ModelTypes: []string{"chat"}, MaxTokens: 1024},
	)
	if err != nil {
		t.Fatalf("AddModel() error = %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("code = %v, want %v", code, common.CodeSuccess)
	}

	var model entity.TenantModel
	if err := db.Where("model_name = ?", "added-model").First(&model).Error; err != nil {
		t.Fatalf("failed to reload added model: %v", err)
	}
	if model.ProviderID != "provider-2" || model.InstanceID != "instance-2" {
		t.Fatalf("model provider/instance = %q/%q, want provider-2/instance-2", model.ProviderID, model.InstanceID)
	}
}

// TestCreateProviderInstanceUsesActiveTenantProvider keeps new instances inside
// the active tenant's provider row.
func TestCreateProviderInstanceUsesActiveTenantProvider(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedDeepSeekProvidersForeignFirst(t, db, "user-1", "user-1")

	code, err := NewModelProviderService().CreateProviderInstance(
		serviceTestContext(t, "user-1", "tenant-2"),
		"DeepSeek", "created-in-tenant-2", "sk-created", "", "default",
		[]CreateInstanceModelInfo{{ModelName: "deepseek-v4-pro", ModelTypes: []string{"chat"}, MaxTokens: 8192}},
	)
	if err != nil {
		t.Fatalf("CreateProviderInstance() error = %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("code = %v, want %v", code, common.CodeSuccess)
	}

	var created entity.TenantModelInstance
	if err := db.Where("instance_name = ?", "created-in-tenant-2").First(&created).Error; err != nil {
		t.Fatalf("failed to reload created instance: %v", err)
	}
	if created.ProviderID != "provider-2" {
		t.Fatalf("created instance provider_id = %q, want provider-2", created.ProviderID)
	}
}
