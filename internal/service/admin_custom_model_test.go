package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/permission"

	"gorm.io/gorm"
)

func TestAdminModelNormalizeInput(t *testing.T) {
	for _, c := range []struct{ address, model, wantURL, wantIssue string }{
		{"https://example.com/v1", "glm5.3flash", "https://example.com/v1", ""},
		{"https://example.com/v1/chat/completions/", "org/model:v2", "https://example.com/v1", ""},
		{"https://example.com/v1?token=abc", "glm5.3flash", "", "invalid-url"},
		{"https://user:secret@example.com/v1", "glm5.3flash", "", "invalid-url"},
		{"file:///tmp/model", "glm5.3flash", "", "invalid-url"},
		{"https://example.com/v1", "wrong@other", "", "invalid-model"},
	} {
		in := AdminCustomModelInput{BaseURL: c.address, ModelName: c.model, APIKey: "test-key"}
		if issue := normalizeAdminCustomModelInput(&in); issue != c.wantIssue {
			t.Fatalf("issue=%q want %q", issue, c.wantIssue)
		}
		if c.wantIssue == "" && in.BaseURL != c.wantURL {
			t.Fatalf("baseURL=%q want %q", in.BaseURL, c.wantURL)
		}
	}
}

// The probe reaches a model where its owner runs it, the loopback included:
// the OpenAI-compatible driver it verifies calls the same address. Nothing
// allows private addresses for this test; none may be needed.
//
// A model is asked for a vector first. One that turns the text into a vector
// is an embedding model and is never asked to answer; any other is asked to
// answer, and is a chat model when it does.
func TestAdminModelProbeUsesExactModelAndNeverFollowsRedirect(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "")
	var hit, followed atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit.Add(1)
		if r.URL.Path == "/must-not-call" {
			followed.Add(1)
			return
		}
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer isolated-test-key" {
			t.Errorf("unexpected test model request shape")
			w.WriteHeader(400)
			return
		}
		var req struct{ Model string }
		if json.NewDecoder(r.Body).Decode(&req) != nil || req.Model != "org/glm5.3flash" {
			t.Errorf("incorrect model ID sent")
			w.WriteHeader(400)
			return
		}
		embedding := strings.HasSuffix(r.URL.Path, "/embeddings")
		switch {
		case strings.HasPrefix(r.URL.Path, "/redirect/"):
			http.Redirect(w, r, "/must-not-call", http.StatusTemporaryRedirect)
		case strings.HasPrefix(r.URL.Path, "/bad-key/"):
			w.WriteHeader(http.StatusUnauthorized)
		case strings.HasPrefix(r.URL.Path, "/rate/"):
			w.WriteHeader(http.StatusTooManyRequests)
		case embedding && strings.HasPrefix(r.URL.Path, "/vector/"):
			_, _ = w.Write([]byte(`{"data":[{"embedding":[0.1,0.2,0.3]}]}`))
		case embedding:
			// A service that does not embed says so.
			w.WriteHeader(http.StatusNotImplemented)
		case strings.HasPrefix(r.URL.Path, "/reasoning/"):
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","reasoning_content":"thinking"}}]}`))
		case strings.HasPrefix(r.URL.Path, "/empty/"):
			_, _ = w.Write([]byte(`{"choices":[]}`))
		case r.URL.Path == "/v1/chat/completions":
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"OK"}}]}`))
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	for _, v := range []struct {
		path, kind, problem string
		requests            int32
	}{
		{"/v1", adminCustomChat, "", 2},
		{"/reasoning", "", "invalid-reply", 2},
		{"/redirect", "", "connection-failed", 2},
		{"/empty", "", "invalid-reply", 2},
		{"/bad-key", "", "invalid-key", 1},
		{"/rate", "", "rate-limited", 1},
		{"/vector", adminCustomEmbedding, "", 1},
	} {
		before := hit.Load()
		kind, problem := probeAdminCustomModel(context.Background(), srv.URL+v.path, "org/glm5.3flash", "isolated-test-key")
		if kind != v.kind || problem != v.problem || hit.Load() != before+v.requests {
			t.Fatalf("%s: got (%q, %q) and %d requests; want (%q, %q) and %d", v.path, kind, problem, hit.Load()-before, v.kind, v.problem, v.requests)
		}
	}
	if followed.Load() != 0 {
		t.Fatalf("a redirect was followed %d times", followed.Load())
	}
}

func TestAdminModelRealOwnerWithoutRowIDAndTeamBoundary(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	joined := entity.TenantMembershipStatusJoined
	rows := []entity.UserTenant{
		{UserID: "owner", TenantID: "owner", Role: "owner", Status: &joined},
		{ID: "membership-b", UserID: "owner", TenantID: "other", Role: "normal", Status: &joined},
		{ID: "membership-c", UserID: "peer", TenantID: "owner", Role: "admin", Status: &joined},
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	ctx := permission.WithSession(t.Context(), "owner", "")
	if id, err := ModelAdminWorkspace(ctx); err != nil || id != "owner" {
		t.Fatalf("personal scope: %q %v", id, err)
	}
	if _, err := ModelAdminWorkspace(permission.WithSession(t.Context(), "owner", "other")); err == nil {
		t.Fatal("member may not configure the other team")
	}
	if id, err := ModelAdminWorkspace(permission.WithSession(t.Context(), "peer", "owner")); err != nil || id != "owner" {
		t.Fatalf("team administrator: %q %v", id, err)
	}
	svc := NewModelProviderService()
	owner, err := svc.lockTeamModelOwner(ctx, db, "owner", "owner")
	if err != nil {
		t.Fatal(err)
	}
	if err := setTeamDefault(ctx, db, owner, adminCustomChat, "local-model"); err != nil {
		t.Fatal(err)
	}
	var changed []entity.UserTenant
	if err := db.Where("tenant_llm_id = ?", "local-model").Find(&changed).Error; err != nil || len(changed) != 1 || changed[0].TenantID != "owner" || changed[0].UserID != "owner" {
		t.Fatalf("unexpected changed memberships: %d, %v", len(changed), err)
	}
	if _, err := svc.lockTeamModelOwner(ctx, db, "absent", "absent"); err == nil {
		t.Fatal("synthetic membership must not authorize a write")
	}
}

// A model that turns texts into vectors is saved as an embedding model and is
// the team's embedding default when the team has none: the administrator who
// configures the model of a knowledge base once configures nothing else, and
// the model is never one to chat with. A chat model saved after it takes the
// chat default and leaves the embedding one alone.
func TestAnEmbeddingModelIsSavedAsTheTeamsEmbeddingDefault(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	// What saving a model writes: its provider, instance and row.
	if err := db.AutoMigrate(&entity.TenantModelProvider{}, &entity.TenantModelInstance{}, &entity.TenantModel{}, &entity.ModelAllowedUser{}, &entity.ModelQuota{}, &entity.ModelUsage{}); err != nil {
		t.Fatalf("migrate the model tables: %v", err)
	}
	joined := entity.TenantMembershipStatusJoined
	if err := db.Create(&entity.UserTenant{UserID: "owner", TenantID: "owner", Role: "owner", Status: &joined}).Error; err != nil {
		t.Fatal(err)
	}
	var vectors, answers atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Model string }
		if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&req) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch {
		case req.Model == "local-embedding" && strings.HasSuffix(r.URL.Path, "/embeddings"):
			vectors.Add(1)
			_, _ = w.Write([]byte(`{"data":[{"embedding":[0.1,0.2,0.3]}]}`))
		case req.Model == "local-embedding":
			// Asked to answer, an embedding service answers with text that
			// means nothing.
			answers.Add(1)
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"user=user=user"}}]}`))
		case strings.HasSuffix(r.URL.Path, "/embeddings"):
			w.WriteHeader(http.StatusNotImplemented)
		case strings.HasSuffix(r.URL.Path, "/chat/completions"):
			answers.Add(1)
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"OK"}}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	ctx := permission.WithSession(t.Context(), "owner", "owner")
	svc := NewModelProviderService()
	embedding, problem := svc.SaveAdminCustomModel(ctx, "", AdminCustomModelInput{ModelName: "local-embedding", BaseURL: srv.URL + "/v1", APIKey: "local-key"})
	if problem != "" || embedding.ModelType != adminCustomEmbedding || !embedding.Verified || !embedding.Default {
		t.Fatalf("the embedding model was saved as (%+v, %q); want the verified embedding default", embedding, problem)
	}
	chat, problem := svc.SaveAdminCustomModel(ctx, "", AdminCustomModelInput{ModelName: "local-chat", BaseURL: srv.URL + "/v1", APIKey: "local-key"})
	if problem != "" || chat.ModelType != adminCustomChat || !chat.Verified || !chat.Default {
		t.Fatalf("the chat model was saved as (%+v, %q); want the verified chat default", chat, problem)
	}
	// The embedding model was never asked to answer; the chat model was, once.
	if vectors.Load() != 1 || answers.Load() != 1 {
		t.Fatalf("asked for %d vectors and %d answers; want one of each", vectors.Load(), answers.Load())
	}
	var owner entity.UserTenant
	if err := db.Where("user_id = ? AND tenant_id = ?", "owner", "owner").Take(&owner).Error; err != nil ||
		owner.EmbdID != embedding.ID || owner.TenantEmbdID == nil || *owner.TenantEmbdID != embedding.ID ||
		owner.LLMID != chat.ID || owner.TenantLLMID == nil || *owner.TenantLLMID != chat.ID {
		t.Fatalf("the team's defaults = chat %q, embedding %q (%v); want each saved model the default of its kind", owner.LLMID, owner.EmbdID, err)
	}
	listed, err := svc.ListAdminCustomModels(ctx)
	ofKind := map[string]bool{}
	for _, item := range listed {
		ofKind[item.ModelName] = item.Default
		if item.ModelName == "local-embedding" {
			ofKind[item.ModelName] = ofKind[item.ModelName] && item.ModelType == adminCustomEmbedding
		} else {
			ofKind[item.ModelName] = ofKind[item.ModelName] && item.ModelType == adminCustomChat
		}
	}
	if err != nil || len(listed) != 2 || !ofKind["local-embedding"] || !ofKind["local-chat"] {
		t.Fatalf("listed = (%+v, %v); want both models, each the default of its kind", listed, err)
	}
}

// adminModelTeam is a store with a team and its owner, ready for models to be
// saved in it, and the session of the owner.
func adminModelTeam(t *testing.T) (*gorm.DB, context.Context) {
	t.Helper()
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	if err := db.AutoMigrate(&entity.TenantModelProvider{}, &entity.TenantModelInstance{}, &entity.TenantModel{}, &entity.ModelAllowedUser{}, &entity.ModelQuota{}, &entity.ModelUsage{}); err != nil {
		t.Fatalf("migrate the model tables: %v", err)
	}
	joined := entity.TenantMembershipStatusJoined
	if err := db.Create(&entity.UserTenant{UserID: "owner", TenantID: "owner", Role: "owner", Status: &joined}).Error; err != nil {
		t.Fatal(err)
	}
	return db, permission.WithSession(t.Context(), "owner", "owner")
}

// teamDefaults is the chat and the embedding model the team defaults to.
func teamDefaults(t *testing.T, db *gorm.DB) (chat, embedding string) {
	t.Helper()
	var owner entity.UserTenant
	if err := db.Where("user_id = ? AND tenant_id = ?", "owner", "owner").Take(&owner).Error; err != nil {
		t.Fatalf("read the team's defaults: %v", err)
	}
	return owner.LLMID, owner.EmbdID
}

// A model saved as a chat model while its service did not embed, and found to
// embed when it is saved again, becomes the team's embedding default: the
// administrator repairs a model with the same "verify and save" that saved it,
// and nothing else is left to do. The chat default is not touched.
func TestAModelFoundToEmbedWhenSavedAgainBecomesTheEmbeddingDefault(t *testing.T) {
	db, ctx := adminModelTeam(t)
	var embeds atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Model string }
		if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&req) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch {
		case req.Model == "local-embedding" && strings.HasSuffix(r.URL.Path, "/embeddings") && embeds.Load():
			_, _ = w.Write([]byte(`{"data":[{"embedding":[0.1,0.2,0.3]}]}`))
		case strings.HasSuffix(r.URL.Path, "/embeddings"):
			w.WriteHeader(http.StatusNotImplemented)
		case strings.HasSuffix(r.URL.Path, "/chat/completions"):
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"OK"}}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	svc := NewModelProviderService()
	save := func(name, id string) AdminCustomModel {
		t.Helper()
		model, problem := svc.SaveAdminCustomModel(ctx, id, AdminCustomModelInput{ModelName: name, BaseURL: srv.URL + "/v1", APIKey: "k"})
		if problem != "" {
			t.Fatalf("save %s: %q", name, problem)
		}
		return model
	}

	chat := save("local-chat", "")
	vector := save("local-embedding", "")
	if vector.ModelType != adminCustomChat || vector.Default {
		t.Fatalf("while its service did not embed, the model was saved as (%+v); want a chat model that is no default", vector)
	}

	embeds.Store(true)
	repaired := save("local-embedding", vector.ID)
	if repaired.ModelType != adminCustomEmbedding || !repaired.Default {
		t.Fatalf("saved again, the model is (%+v); want the embedding default", repaired)
	}
	if c, e := teamDefaults(t, db); c != chat.ID || e != vector.ID {
		t.Fatalf("the team's defaults = chat %q, embedding %q; want the chat model and the repaired one", c, e)
	}
	listed, err := svc.ListAdminCustomModels(ctx)
	defaults := map[string]bool{}
	for _, item := range listed {
		if item.ModelName == "local-embedding" && item.ModelType != adminCustomEmbedding {
			t.Fatalf("the repaired model is listed as (%+v); want an embedding model", item)
		}
		defaults[item.ModelName] = item.Default
	}
	if err != nil || len(listed) != 2 || !defaults["local-embedding"] || !defaults["local-chat"] {
		t.Fatalf("listed = (%+v, %v); want both models, each the default of its kind", listed, err)
	}
}

// The chat default, found to be an embedding model when it is saved again,
// leaves the chat default: a team is not answered by an embedding model. It is
// the embedding default instead, the team having none.
func TestTheChatDefaultFoundToEmbedLeavesTheChatDefault(t *testing.T) {
	db, ctx := adminModelTeam(t)
	var embeds atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Model string }
		if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&req) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/embeddings") && embeds.Load():
			_, _ = w.Write([]byte(`{"data":[{"embedding":[0.1,0.2,0.3]}]}`))
		case strings.HasSuffix(r.URL.Path, "/embeddings"):
			w.WriteHeader(http.StatusNotImplemented)
		case strings.HasSuffix(r.URL.Path, "/chat/completions"):
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"OK"}}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	svc := NewModelProviderService()
	save := func(id string) AdminCustomModel {
		t.Helper()
		model, problem := svc.SaveAdminCustomModel(ctx, id, AdminCustomModelInput{ModelName: "local-chat", BaseURL: srv.URL + "/v1", APIKey: "k"})
		if problem != "" {
			t.Fatalf("save: %q", problem)
		}
		return model
	}

	chat := save("")
	if chat.ModelType != adminCustomChat || !chat.Default {
		t.Fatalf("the model was saved as (%+v); want the chat default", chat)
	}
	embeds.Store(true)
	again := save(chat.ID)
	if again.ModelType != adminCustomEmbedding || !again.Default {
		t.Fatalf("saved again, the model is (%+v); want the embedding default", again)
	}
	if c, e := teamDefaults(t, db); c != "" || e != chat.ID {
		t.Fatalf("the team's defaults = chat %q, embedding %q; want no chat model and this one to embed with", c, e)
	}
}
