package service

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"gorm.io/gorm"

	dslpkg "hanhai-mingwei/internal/agent/dsl"
	agenttool "hanhai-mingwei/internal/agent/tool"
	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/gateway/client"
	"hanhai-mingwei/internal/permission"
)

// builtinRetrievalToolParams returns the params of the single Retrieval tool
// carried by an Agent params block of the built-in DSL.
func builtinRetrievalToolParams(t *testing.T, params map[string]any) map[string]any {
	t.Helper()
	tools, _ := params["tools"].([]any)
	for _, raw := range tools {
		tool, _ := raw.(map[string]any)
		if tool["component_name"] != "Retrieval" {
			continue
		}
		toolParams, _ := tool["params"].(map[string]any)
		return toolParams
	}
	t.Fatalf("agent tools carry no Retrieval tool: %v", tools)
	return nil
}

// builtinToolNames lists the component names of the Agent's tools in order.
func builtinToolNames(params map[string]any) []string {
	tools, _ := params["tools"].([]any)
	names := make([]string, 0, len(tools))
	for _, tool := range tools {
		toolDef, _ := tool.(map[string]any)
		name, _ := toolDef["component_name"].(string)
		names = append(names, name)
	}
	return names
}

// assertBuiltinRetrievalToolBuilds feeds the DSL tool params to the real tool
// registry so an unknown or mistyped key fails here instead of at run time.
func assertBuiltinRetrievalToolBuilds(t *testing.T, toolParams map[string]any) {
	t.Helper()
	buildParams := map[string]any{"component_name": "Retrieval"}
	for key, value := range toolParams {
		buildParams[key] = value
	}
	tools, err := agenttool.BuildAll([]string{"Retrieval"}, map[string]map[string]any{"retrieval": buildParams})
	if err != nil {
		t.Fatalf("build built-in Retrieval tool: %v", err)
	}
	if len(tools) != 1 {
		t.Fatalf("built tools = %d, want 1", len(tools))
	}
}

func TestBuiltinHomeAgentDSLIsWellFormed(t *testing.T) {
	dsl := parseBuiltinHomeAgentDSL()

	components, ok := dsl["components"].(map[string]any)
	if !ok || len(components) != 3 {
		t.Fatalf("components = %d, want 3 (Begin, Agent, Message)", len(components))
	}
	for id, raw := range components {
		entry, _ := raw.(map[string]any)
		for _, key := range []string{"upstream", "downstream"} {
			refs, _ := entry[key].([]any)
			for _, ref := range refs {
				refID, _ := ref.(string)
				if _, ok := components[refID]; !ok {
					t.Errorf("component %s %s references unknown component %v", id, key, ref)
				}
			}
		}
		obj, _ := entry["obj"].(map[string]any)
		if name, _ := obj["component_name"].(string); name == "" {
			t.Errorf("component %s has no component_name", id)
		}
	}
	agent, _ := components["Agent:StalePandasDream"].(map[string]any)
	if !reflect.DeepEqual(agent["upstream"], []any{"begin"}) || !reflect.DeepEqual(agent["downstream"], []any{"Message:BrownPugsStick"}) {
		t.Fatalf("agent wiring = %v -> %v, want begin -> Message:BrownPugsStick", agent["upstream"], agent["downstream"])
	}

	graph, _ := dsl["graph"].(map[string]any)
	nodes, _ := graph["nodes"].([]any)
	edges, _ := graph["edges"].([]any)
	if len(nodes) != 3 || len(edges) != 2 {
		t.Fatalf("graph has %d nodes / %d edges, want 3 / 2", len(nodes), len(edges))
	}
	nodeIDs := map[string]bool{}
	for _, raw := range nodes {
		node, _ := raw.(map[string]any)
		id, _ := node["id"].(string)
		nodeIDs[id] = true
		if _, ok := components[id]; !ok {
			t.Errorf("graph node %q has no component", id)
		}
		if node["type"] == "beginNode" {
			data, _ := node["data"].(map[string]any)
			form, _ := data["form"].(map[string]any)
			if enabled, _ := form["enablePrologue"].(bool); enabled {
				t.Errorf("built-in Begin must not enable a prologue")
			}
		}
	}
	for id := range components {
		if !nodeIDs[id] {
			t.Errorf("component %q has no graph node", id)
		}
	}
	for _, raw := range edges {
		edge, _ := raw.(map[string]any)
		for _, end := range []string{"source", "target"} {
			if id, _ := edge[end].(string); !nodeIDs[id] {
				t.Errorf("edge %s %q is not a graph node", end, edge[end])
			}
		}
	}

	// The components and graph blocks each carry the Agent params; they must
	// stay identical so the editor view and the runtime agree.
	params := builtinHomeAgentParams(dsl)
	if len(params) != 2 {
		t.Fatalf("agent param blocks = %d, want 2 (components + graph)", len(params))
	}
	if !reflect.DeepEqual(params[0], params[1]) {
		t.Fatalf("components and graph agent params differ")
	}
	if params[0]["cite"] != true || params[0]["llm_id"] != "" {
		t.Fatalf("agent cite/llm_id = %v/%v, want true/\"\"", params[0]["cite"], params[0]["llm_id"])
	}
	toolParams := builtinRetrievalToolParams(t, params[0])
	if !reflect.DeepEqual(toolParams["kb_ids"], []any{}) || !reflect.DeepEqual(toolParams["dataset_ids"], []any{}) {
		t.Fatalf("stored Retrieval scope must start empty, got kb_ids=%v dataset_ids=%v", toolParams["kb_ids"], toolParams["dataset_ids"])
	}
	assertBuiltinRetrievalToolBuilds(t, toolParams)

	// Every other tool of the built-in Agent must resolve through the
	// registry by its canvas component name.
	for _, name := range builtinToolNames(params[0]) {
		if name == "Retrieval" {
			continue
		}
		if _, err := agenttool.BuildByName(name, map[string]any{"component_name": name}); err != nil {
			t.Fatalf("built-in tool %q does not build: %v", name, err)
		}
	}

	// Normalization must accept the built-in DSL as-is.
	for _, tc := range []struct {
		name      string
		normalize func(map[string]any) map[string]any
	}{
		{"canvas", dslpkg.NormalizeForCanvas},
		{"run", dslpkg.NormalizeForRun},
	} {
		normalized := tc.normalize(dsl)
		if !reflect.DeepEqual(normalized["components"], dsl["components"]) {
			t.Errorf("NormalizeFor%s rewrote components", tc.name)
		}
		normalizedGraph, _ := normalized["graph"].(map[string]any)
		normalizedNodes, _ := normalizedGraph["nodes"].([]any)
		normalizedEdges, _ := normalizedGraph["edges"].([]any)
		if len(normalizedNodes) != len(nodes) || len(normalizedEdges) != len(edges) {
			t.Errorf("NormalizeFor%s changed the graph shape", tc.name)
		}
	}
}

func TestApplyBuiltinHomeKbScope(t *testing.T) {
	dsl := parseBuiltinHomeAgentDSL()
	before, err := json.Marshal(dsl)
	if err != nil {
		t.Fatalf("marshal dsl: %v", err)
	}

	scoped := applyBuiltinHomeKbScope(dsl, []string{"kb-1", "kb-2"})
	params := builtinHomeAgentParams(scoped)
	if len(params) != 2 {
		t.Fatalf("agent param blocks = %d, want 2", len(params))
	}
	for i, block := range params {
		toolParams := builtinRetrievalToolParams(t, block)
		if !reflect.DeepEqual(toolParams["kb_ids"], []any{"kb-1", "kb-2"}) || !reflect.DeepEqual(toolParams["dataset_ids"], []any{"kb-1", "kb-2"}) {
			t.Fatalf("block %d scope = kb_ids %v dataset_ids %v", i, toolParams["kb_ids"], toolParams["dataset_ids"])
		}
		assertBuiltinRetrievalToolBuilds(t, toolParams)
		// The model is told to search first, by the name the tool answers to.
		if rule := builtinHomeRetrievalRule(builtinHomeRetrievalToolName); !strings.HasSuffix(builtinString(block, "sys_prompt"), rule) {
			t.Fatalf("block %d system prompt does not end with %q", i, rule)
		}
		if ask := builtinHomeUserPrompt(t, block); ask != builtinHomeRetrievalAsk(builtinHomeRetrievalToolName)+"The user query is {sys.query}" {
			t.Fatalf("block %d question = %q", i, ask)
		}
		if name := builtinRetrievalToolNameOf(t, toolParams); name != builtinHomeRetrievalToolName {
			t.Fatalf("the model is told of %q, and the tool is called %q", builtinHomeRetrievalToolName, name)
		}
	}

	plain := applyBuiltinHomeKbScope(dsl, nil)
	for i, block := range builtinHomeAgentParams(plain) {
		if got := builtinToolNames(block); !reflect.DeepEqual(got, []string{"GenerateDocument", "ReviseDocument", "CodeExec"}) {
			t.Fatalf("block %d tools without a knowledge base selection = %v", i, got)
		}
		// With nothing selected there is nothing to search: the prompts are the stored ones.
		if strings.Contains(builtinString(block, "sys_prompt"), "必须先调用知识库检索工具") || strings.Contains(builtinHomeUserPrompt(t, block), "请先调用") {
			t.Fatalf("block %d asks for a search with no knowledge base selected", i)
		}
	}

	after, err := json.Marshal(dsl)
	if err != nil {
		t.Fatalf("marshal dsl: %v", err)
	}
	if string(before) != string(after) {
		t.Fatalf("applyBuiltinHomeKbScope mutated its input")
	}
}

// A Retrieval tool the DSL names otherwise is told of by that name, which is
// the one it answers to.
func TestAScopedHomeAgentCallsTheRetrievalToolByTheNameItAnswersTo(t *testing.T) {
	dsl := parseBuiltinHomeAgentDSL()
	for _, block := range builtinHomeAgentParams(dsl) {
		builtinRetrievalToolParams(t, block)["function_name"] = "search_handbook"
	}
	scoped := applyBuiltinHomeKbScope(dsl, []string{"kb-1"})
	for i, block := range builtinHomeAgentParams(scoped) {
		toolParams := builtinRetrievalToolParams(t, block)
		sys, ask := builtinString(block, "sys_prompt"), builtinHomeUserPrompt(t, block)
		if !strings.HasSuffix(sys, builtinHomeRetrievalRule("search_handbook")) || ask != builtinHomeRetrievalAsk("search_handbook")+"The user query is {sys.query}" {
			t.Fatalf("block %d prompts = %q / %q", i, sys[max(0, len(sys)-160):], ask)
		}
		if name := builtinRetrievalToolNameOf(t, toolParams); name != "search_handbook" {
			t.Fatalf("the tool is called %q, want search_handbook", name)
		}
	}
}

// builtinString is the string value of an Agent param, "" when it is none.
func builtinString(params map[string]any, key string) string {
	value, _ := params[key].(string)
	return value
}

// builtinHomeUserPrompt is the question the built-in Agent is asked, as stored.
func builtinHomeUserPrompt(t *testing.T, params map[string]any) string {
	t.Helper()
	prompts, _ := params["prompts"].([]any)
	if len(prompts) != 1 {
		t.Fatalf("agent prompts = %v, want the one question", prompts)
	}
	message, _ := prompts[0].(map[string]any)
	content, _ := message["content"].(string)
	return content
}

// builtinRetrievalToolNameOf builds the Retrieval tool from its DSL params
// and returns the name a model calls it by.
func builtinRetrievalToolNameOf(t *testing.T, toolParams map[string]any) string {
	t.Helper()
	buildParams := map[string]any{"component_name": "Retrieval"}
	for key, value := range toolParams {
		buildParams[key] = value
	}
	tools, err := agenttool.BuildAll([]string{"Retrieval"}, map[string]map[string]any{"retrieval": buildParams})
	if err != nil || len(tools) != 1 {
		t.Fatalf("build built-in Retrieval tool: (%d tools, %v)", len(tools), err)
	}
	info, err := tools[0].Info(t.Context())
	if err != nil || info == nil {
		t.Fatalf("read the Retrieval tool's name: %v", err)
	}
	return info.Name
}

func TestApplyBuiltinHomeRunConfig(t *testing.T) {
	dsl := parseBuiltinHomeAgentDSL()
	before, err := json.Marshal(dsl)
	if err != nil {
		t.Fatalf("marshal dsl: %v", err)
	}

	mcpTools := map[string]any{"echo": map[string]any{"name": "echo"}}
	configured := applyBuiltinHomeRunConfig(dsl, builtinHomeRunConfig{
		LlmID:             "model-7",
		MCPSelections:     []map[string]any{{"mcp_id": "mcp-1", "tools": mcpTools}},
		SandboxConfigured: true,
	})
	for i, block := range builtinHomeAgentParams(configured) {
		if block["llm_id"] != "model-7" {
			t.Fatalf("block %d llm_id = %v, want model-7", i, block["llm_id"])
		}
		mcp, _ := block["mcp"].([]any)
		if len(mcp) != 1 || mcp[0].(map[string]any)["mcp_id"] != "mcp-1" {
			t.Fatalf("block %d mcp = %v, want the mcp-1 selection", i, mcp)
		}
		if got := builtinToolNames(block); !reflect.DeepEqual(got, []string{"Retrieval", "GenerateDocument", "ReviseDocument", "CodeExec"}) {
			t.Fatalf("block %d tools with a sandbox = %v", i, got)
		}
	}

	// No selection keeps the canvas model, drops stale MCP bindings and
	// removes CodeExec when no sandbox is available.
	plain := applyBuiltinHomeRunConfig(dsl, builtinHomeRunConfig{})
	for i, block := range builtinHomeAgentParams(plain) {
		if block["llm_id"] != "" {
			t.Fatalf("block %d llm_id = %v, want the canvas default", i, block["llm_id"])
		}
		if mcp, _ := block["mcp"].([]any); len(mcp) != 0 {
			t.Fatalf("block %d mcp = %v, want none", i, mcp)
		}
		if got := builtinToolNames(block); !reflect.DeepEqual(got, []string{"Retrieval", "GenerateDocument", "ReviseDocument"}) {
			t.Fatalf("block %d tools without a sandbox = %v", i, got)
		}
	}

	after, err := json.Marshal(dsl)
	if err != nil {
		t.Fatalf("marshal dsl: %v", err)
	}
	if string(before) != string(after) {
		t.Fatalf("applyBuiltinHomeRunConfig mutated its input")
	}
}

func TestAgentLlmIDContext(t *testing.T) {
	if got := AgentLlmIDFromContext(t.Context()); got != "" {
		t.Fatalf("llm id without selection = %q, want empty", got)
	}
	if got := AgentLlmIDFromContext(WithAgentLlmID(t.Context(), "model-7")); got != "model-7" {
		t.Fatalf("llm id = %q, want model-7", got)
	}
}

func TestAgentKbIDsContext(t *testing.T) {
	if got := AgentKbIDsFromContext(t.Context()); got != nil {
		t.Fatalf("kb ids without scope = %v, want nil", got)
	}
	want := []string{"kb-1"}
	if got := AgentKbIDsFromContext(WithAgentKbIDs(t.Context(), want)); !reflect.DeepEqual(got, want) {
		t.Fatalf("kb ids = %v, want %v", got, want)
	}
}

func TestTenantMCPSelectionsReturnsServersWithTools(t *testing.T) {
	db := setupServiceTestDB(t)
	if err := db.AutoMigrate(&entity.MCPServer{}); err != nil {
		t.Fatalf("migrate MCP server: %v", err)
	}
	pushServiceDB(t, db)
	addMCPOwnerMembership(t, db, "tenant-1", "tenant-1")

	for _, srv := range []*entity.MCPServer{
		{ID: "mcp-bare", Name: "bare", TenantID: "tenant-1", URL: "http://example.com/sse", ServerType: mcpServerTypeSSE},
		{ID: "mcp-tools", Name: "tools", TenantID: "tenant-1", URL: "http://example.com/sse", ServerType: mcpServerTypeSSE, Variables: entity.JSONMap{"tools": map[string]any{"search": map[string]any{"description": "web search"}}}},
		{ID: "mcp-other", Name: "other", TenantID: "tenant-2", URL: "http://example.com/sse", ServerType: mcpServerTypeSSE, Variables: entity.JSONMap{"tools": map[string]any{"search": map[string]any{"description": "web search"}}}},
	} {
		if err := db.Create(srv).Error; err != nil {
			t.Fatalf("create mcp server: %v", err)
		}
	}

	selections, err := tenantMCPSelections(serviceTestContext(t, "tenant-1", "tenant-1"), "tenant-1")
	if err != nil {
		t.Fatalf("tenantMCPSelections: %v", err)
	}
	if len(selections) != 1 {
		t.Fatalf("expected only the server of this tenant that exposes tools, got %v", selections)
	}
	if selections[0]["mcp_id"] != "mcp-tools" {
		t.Errorf("expected mcp-tools, got %v", selections[0]["mcp_id"])
	}
	tools, _ := selections[0]["tools"].(map[string]any)
	if _, ok := tools["search"]; !ok {
		t.Errorf("expected the server tools in the selection, got %v", selections[0]["tools"])
	}
}

func TestEnsureBuiltinHomeAgentCreatesOnceAndSharesWithTenant(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	ctx := serviceTestContext(t, "user-1", "user-1", "user-2")
	svc := NewAgentService()

	row, err := svc.EnsureBuiltinHomeAgent(ctx)
	if err != nil {
		t.Fatalf("EnsureBuiltinHomeAgent: %v", err)
	}
	id := builtinHomeAgentID("user-1")
	if len(id) != 32 || row.ID != id || builtinHomeAgentID("user-2") == id {
		t.Fatalf("built-in canvas id = %q (derived %q), want a 32-char id unique per tenant", row.ID, id)
	}
	if row.Title == nil || *row.Title != builtinHomeAgentTitle {
		t.Fatalf("title = %v, want %q", row.Title, builtinHomeAgentTitle)
	}
	if row.Description == nil || *row.Description != builtinHomeAgentDescription {
		t.Fatalf("description = %v, want %q", row.Description, builtinHomeAgentDescription)
	}
	if row.Permission != string(entity.TenantPermissionTeam) {
		t.Fatalf("permission = %q, want %q", row.Permission, entity.TenantPermissionTeam)
	}
	if row.CanvasCategory != entity.CanvasCategoryBuiltinHome {
		t.Fatalf("canvas category = %q, want %q", row.CanvasCategory, entity.CanvasCategoryBuiltinHome)
	}
	if row.UserID != "user-1" || row.TenantID == nil || *row.TenantID != "user-1" {
		t.Fatalf("owner/tenant = %s/%v, want the tenant owner user-1", row.UserID, row.TenantID)
	}
	if row.CanvasType != nil {
		t.Fatalf("canvas type = %v, want nil", row.CanvasType)
	}
	// No default chat model is configured in this tenant, so llm_id stays empty.
	if want := parseBuiltinHomeAgentDSL(); !reflect.DeepEqual(row.DSL, want) {
		t.Fatalf("stored dsl differs from the built-in definition")
	}
	assertCanRun := func(who context.Context) {
		t.Helper()
		access, err := permission.NewDatabaseChecker(dao.DB).ResolveAccess(who, permission.ResourceRef{
			Kind: permission.ResourceKindCanvas,
			ID:   id,
		})
		if err != nil {
			t.Fatalf("resolve built-in canvas access: %v", err)
		}
		if !access.Allows(permission.OperationRead) || !access.Allows(permission.OperationRun) {
			t.Fatalf("built-in canvas access %v lacks read/run", access.Operations)
		}
	}
	assertCanRun(ctx)
	// The detail view reports the same operator permission the ensure response carries.
	detail, err := svc.GetAgent(ctx, id)
	if err != nil {
		t.Fatalf("owner GetAgent: %v", err)
	}
	if detail.OperatorPermission != row.OperatorPermission {
		t.Fatalf("operator permission = %d from ensure, %d from GetAgent", row.OperatorPermission, detail.OperatorPermission)
	}

	again, err := svc.EnsureBuiltinHomeAgent(ctx)
	if err != nil {
		t.Fatalf("second EnsureBuiltinHomeAgent: %v", err)
	}
	if again.ID != id {
		t.Fatalf("second ensure returned canvas %q, want %q", again.ID, id)
	}
	var count int64
	if err := dao.DB.Model(&entity.UserCanvas{}).Count(&count).Error; err != nil {
		t.Fatalf("count canvases: %v", err)
	}
	if count != 1 {
		t.Fatalf("stored canvases = %d, want 1", count)
	}
	stored, err := svc.canvasDAO.GetByID(ctx, dao.DB, id)
	if err != nil {
		t.Fatalf("reload built-in canvas: %v", err)
	}
	if fields := builtinAgentDrift(stored, builtinHomeAgentSpec()); len(fields) != 0 {
		t.Fatalf("freshly created canvas reports drift on %v", fields)
	}

	// team visibility: every tenant member can open the assistant by id.
	peerCtx := serviceTestContext(t, "user-2", "user-1")
	assertCanRun(peerCtx)
	shared, err := svc.GetAgent(peerCtx, id)
	if err != nil {
		t.Fatalf("tenant peer GetAgent: %v", err)
	}
	if shared.ID != id || shared.Title == nil || *shared.Title != builtinHomeAgentTitle {
		t.Fatalf("tenant peer loaded canvas %q (%v)", shared.ID, shared.Title)
	}
}

func TestEnsureBuiltinHomeAgentRepairsDrift(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	ctx := serviceTestContext(t, "user-1", "user-1")
	svc := NewAgentService()

	row, err := svc.EnsureBuiltinHomeAgent(ctx)
	if err != nil {
		t.Fatalf("EnsureBuiltinHomeAgent: %v", err)
	}
	if _, err := svc.canvasDAO.UpdateFields(ctx, dao.DB, row.ID, map[string]any{
		"title":       "tampered",
		"description": "tampered",
		"dsl":         entity.JSONMap{"components": map[string]any{}},
	}); err != nil {
		t.Fatalf("tamper built-in canvas: %v", err)
	}

	repaired, err := svc.EnsureBuiltinHomeAgent(ctx)
	if err != nil {
		t.Fatalf("EnsureBuiltinHomeAgent after drift: %v", err)
	}
	if repaired.Title == nil || *repaired.Title != builtinHomeAgentTitle || repaired.Description == nil || *repaired.Description != builtinHomeAgentDescription {
		t.Fatalf("repaired title/description = %v/%v", repaired.Title, repaired.Description)
	}
	if !reflect.DeepEqual(repaired.DSL, parseBuiltinHomeAgentDSL()) {
		t.Fatalf("repaired dsl differs from the built-in definition")
	}
	stored, err := svc.canvasDAO.GetByID(ctx, dao.DB, row.ID)
	if err != nil {
		t.Fatalf("reload built-in canvas: %v", err)
	}
	if fields := builtinAgentDrift(stored, builtinHomeAgentSpec()); len(fields) != 0 {
		t.Fatalf("repair did not persist, remaining drift on %v", fields)
	}
}

func TestEnsureBuiltinHomeAgentFillsTenantDefaultChatModel(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	if err := db.AutoMigrate(&entity.TenantModelProvider{}, &entity.TenantModelInstance{}, &entity.TenantModel{}, &entity.ModelAllowedUser{}); err != nil {
		t.Fatalf("migrate model tables: %v", err)
	}
	for _, row := range []interface{}{
		&entity.TenantModelProvider{ID: "provider-1", UserID: "user-1", TenantID: "user-1", ProviderName: "OpenAI"},
		&entity.TenantModelInstance{ID: "instance-1", ProviderID: "provider-1", InstanceName: "default", APIKey: "sk-test", Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "model-1", ProviderID: "provider-1", InstanceID: "instance-1", ModelName: "gpt-test", ModelType: int(entity.ModelTypeChat), Status: "active"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}
	ctx := serviceTestContext(t, "user-1", "user-1")
	if err := db.Model(&entity.UserTenant{}).Where("user_id = ? AND tenant_id = ?", "user-1", "user-1").Update("llm_id", "model-1").Error; err != nil {
		t.Fatalf("set tenant default chat model: %v", err)
	}
	wantLLM, err := client.NewFactory().DefaultModelRefPreservingGroup(permission.WithTenantID(ctx, "user-1"), entity.ModelTypeChat)
	if err != nil || wantLLM == "" {
		t.Fatalf("resolve tenant default chat model: %q, %v", wantLLM, err)
	}

	svc := NewAgentService()
	row, err := svc.EnsureBuiltinHomeAgent(ctx)
	if err != nil {
		t.Fatalf("EnsureBuiltinHomeAgent: %v", err)
	}
	for i, params := range builtinHomeAgentParams(row.DSL) {
		if params["llm_id"] != wantLLM {
			t.Fatalf("agent block %d llm_id = %v, want %q", i, params["llm_id"], wantLLM)
		}
	}

	// A cleared llm_id is drift and is restored on the next ensure.
	if _, err := svc.canvasDAO.UpdateDSL(ctx, dao.DB, row.ID, parseBuiltinHomeAgentDSL()); err != nil {
		t.Fatalf("clear built-in llm_id: %v", err)
	}
	repaired, err := svc.EnsureBuiltinHomeAgent(ctx)
	if err != nil {
		t.Fatalf("EnsureBuiltinHomeAgent after clearing llm_id: %v", err)
	}
	for i, params := range builtinHomeAgentParams(repaired.DSL) {
		if params["llm_id"] != wantLLM {
			t.Fatalf("repaired agent block %d llm_id = %v, want %q", i, params["llm_id"], wantLLM)
		}
	}
}

// The canvas is the team's: the model written into it is the team's own
// default, whoever opens the assistant. A member's personal default belongs
// to that member's run and never reaches the canvas the whole team shares.
func TestEnsureBuiltinHomeAgentWritesTheTeamsDefaultModelNotAMembersOwn(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	if err := db.AutoMigrate(&entity.TenantModelProvider{}, &entity.TenantModelInstance{}, &entity.TenantModel{}, &entity.ModelAllowedUser{}); err != nil {
		t.Fatalf("migrate model tables: %v", err)
	}
	for _, row := range []interface{}{
		&entity.TenantModelProvider{ID: "provider-1", UserID: "user-1", TenantID: "user-1", ProviderName: "OpenAI"},
		&entity.TenantModelInstance{ID: "instance-1", ProviderID: "provider-1", InstanceName: "default", APIKey: "sk-test", Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "model-team", ProviderID: "provider-1", InstanceID: "instance-1", ModelName: "gpt-team", ModelType: int(entity.ModelTypeChat), Status: "active"},
		&entity.TenantModel{ID: "model-member", ProviderID: "provider-1", InstanceID: "instance-1", ModelName: "gpt-member", ModelType: int(entity.ModelTypeChat), Status: "active"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}
	ownerCtx := serviceTestContext(t, "user-1", "user-1", "user-2")
	if err := db.Model(&entity.UserTenant{}).Where("user_id = ? AND tenant_id = ?", "user-1", "user-1").Update("llm_id", "model-team").Error; err != nil {
		t.Fatalf("set the team default chat model: %v", err)
	}
	if err := db.Model(&entity.UserTenant{}).Where("user_id = ? AND tenant_id = ?", "user-2", "user-1").Update("llm_id", "model-member").Error; err != nil {
		t.Fatalf("set the member's own default chat model: %v", err)
	}
	teamLLM, err := client.NewFactory().DefaultModelRefPreservingGroup(teamModelContext(ownerCtx, "user-1"), entity.ModelTypeChat)
	if err != nil || teamLLM == "" {
		t.Fatalf("resolve the team default chat model: %q, %v", teamLLM, err)
	}
	if strings.Contains(teamLLM, "member") {
		t.Fatalf("the team default resolved to the member's own model: %q", teamLLM)
	}

	memberCtx := permission.WithIdentity(t.Context(), "user-2", "user-1")
	row, err := NewAgentService().EnsureBuiltinHomeAgent(memberCtx)
	if err != nil {
		t.Fatalf("EnsureBuiltinHomeAgent as a member: %v", err)
	}
	if row.UserID != "user-1" {
		t.Fatalf("canvas owner = %s, want the team owner", row.UserID)
	}
	for i, params := range builtinHomeAgentParams(row.DSL) {
		if params["llm_id"] != teamLLM {
			t.Fatalf("agent block %d llm_id = %v, want the team default %q", i, params["llm_id"], teamLLM)
		}
	}
}

func TestTeamModelContextKeepsTheTeamAndDropsTheUser(t *testing.T) {
	ctx := teamModelContext(permission.WithIdentity(t.Context(), "member-1", "tenant-1"), "tenant-1")
	if user, tenant := permission.UserIDFromContext(ctx), permission.TenantIDFromContext(ctx); user != "" || tenant != "tenant-1" {
		t.Fatalf("team model context = (%q, %q), want no user in tenant-1", user, tenant)
	}
}

func TestBuiltinAppsAreWellFormedAndDifferFromEachOther(t *testing.T) {
	wantTools := map[string][]string{
		"制度问答": {"Retrieval"},
		"资料总结": {"Retrieval", "GenerateDocument", "ReviseDocument", "CodeExec"},
		"报告起草": {"Retrieval", "GenerateDocument", "ReviseDocument", "CodeExec"},
	}
	home := builtinHomeAgentSpec()
	homePrompt, _ := builtinHomeAgentParams(home.dsl)[0]["sys_prompt"].(string)
	prompts := map[string]string{home.title: homePrompt}
	ids := map[string]bool{builtinHomeAgentID("tenant-1"): true}

	specs := builtinAppSpecs()
	if len(specs) != len(wantTools) {
		t.Fatalf("built-in apps = %d, want %d", len(specs), len(wantTools))
	}
	for _, spec := range specs {
		if len(builtinComponentsOf(t, spec.dsl)) != 3 {
			t.Errorf("app %s has %d components, want 3 (Begin, Agent, Message)", spec.title, len(builtinComponentsOf(t, spec.dsl)))
		}
		blocks := builtinHomeAgentParams(spec.dsl)
		if len(blocks) != 2 {
			t.Fatalf("app %s carries %d Agent params blocks, want 2 (components and graph)", spec.title, len(blocks))
		}
		for _, params := range blocks {
			prompt, _ := params["sys_prompt"].(string)
			if prompt == "" {
				t.Fatalf("app %s has an empty prompt", spec.title)
			}
			if prompts[spec.title] != "" && prompts[spec.title] != prompt {
				t.Errorf("the two Agent params blocks of app %s carry different prompts", spec.title)
			}
			prompts[spec.title] = prompt
			assertBuiltinRetrievalToolBuilds(t, builtinRetrievalToolParams(t, params))
		}
		if names := builtinToolNames(blocks[0]); !reflect.DeepEqual(names, wantTools[spec.title]) {
			t.Errorf("tools of app %s = %v, want %v", spec.title, names, wantTools[spec.title])
		}
		if id := builtinAgentID(spec.key, "tenant-1"); len(id) != 32 || ids[id] {
			t.Errorf("canvas id of app %s is %q, want 32 characters no other built-in canvas has", spec.title, id)
		}
		ids[builtinAgentID(spec.key, "tenant-1")] = true
	}
	for title, prompt := range prompts {
		for other, otherPrompt := range prompts {
			if title != other && prompt == otherPrompt {
				t.Errorf("apps %q and %q share one prompt", title, other)
			}
		}
	}
}

func builtinComponentsOf(t *testing.T, dsl entity.JSONMap) map[string]any {
	t.Helper()
	components, ok := dsl["components"].(map[string]any)
	if !ok {
		t.Fatalf("dsl has no components block: %v", dsl)
	}
	return components
}

func TestEnsureBuiltinAppsCreateOnceAndStayReadOnly(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	ctx := serviceTestContext(t, "user-1", "user-1", "user-2")
	svc := NewAgentService()

	apps, err := svc.EnsureBuiltinApps(ctx)
	if err != nil {
		t.Fatalf("EnsureBuiltinApps: %v", err)
	}
	if len(apps) != len(builtinApps) {
		t.Fatalf("built-in apps = %d, want %d", len(apps), len(builtinApps))
	}
	seen := map[string]bool{builtinHomeAgentID("user-1"): true}
	for _, app := range apps {
		if seen[app.ID] || app.UserID != "user-1" {
			t.Fatalf("app %q has id %q and owner %q; ids must be distinct and the owner is the team owner", *app.Title, app.ID, app.UserID)
		}
		seen[app.ID] = true
		if app.CanvasCategory != entity.CanvasCategoryBuiltinHome || app.Permission != string(entity.TenantPermissionTeam) {
			t.Fatalf("app %q category/permission = %q/%q, want %q/%q", *app.Title, app.CanvasCategory, app.Permission, entity.CanvasCategoryBuiltinHome, entity.TenantPermissionTeam)
		}
		if err := svc.UpdateAgent(ctx, app.ID, map[string]interface{}{"title": "renamed"}); !errors.Is(err, ErrBuiltinAgentReadOnly) {
			t.Fatalf("update of app %q = %v, want ErrBuiltinAgentReadOnly", app.ID, err)
		}
	}

	again, err := svc.EnsureBuiltinApps(ctx)
	if err != nil {
		t.Fatalf("second EnsureBuiltinApps: %v", err)
	}
	for i, app := range again {
		if app.ID != apps[i].ID {
			t.Fatalf("second EnsureBuiltinApps returned canvas %q at %d, want %q", app.ID, i, apps[i].ID)
		}
	}
	var count int64
	if err := db.Model(&entity.UserCanvas{}).Count(&count).Error; err != nil || count != int64(len(builtinApps)) {
		t.Fatalf("stored canvases = %d, %v; want %d", count, err, len(builtinApps))
	}
}

func TestBuiltinHomeAgentIsHiddenFromAgentLists(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	if err := db.AutoMigrate(&entity.CompilationTemplateGroup{}, &entity.CompilationTemplate{}); err != nil {
		t.Fatalf("migrate compilation template tables: %v", err)
	}
	ctx := serviceTestContext(t, "user-1", "user-1")
	svc := NewAgentService()

	builtin, err := svc.EnsureBuiltinHomeAgent(ctx)
	if err != nil {
		t.Fatalf("EnsureBuiltinHomeAgent: %v", err)
	}
	const ownID = "canvas-own"
	if err := svc.canvasDAO.Create(ctx, dao.DB, &entity.UserCanvas{
		ID: ownID, UserID: "user-1", TenantID: sptr("user-1"), Title: sptr("Mine"),
		Permission: "me", CanvasCategory: "agent_canvas", DSL: entity.JSONMap{},
	}); err != nil {
		t.Fatalf("create own agent: %v", err)
	}

	terms := []dao.OrderTerm{{Column: "create_time", Desc: true}}
	for _, category := range []string{"", "agent_canvas"} {
		list, code, err := svc.ListAgents(ctx, "", 1, 30, terms, nil, category, "", nil)
		if err != nil {
			t.Fatalf("ListAgents(category %q): code %d, %v", category, code, err)
		}
		if list.Total != 1 || len(list.Canvas) != 1 {
			t.Fatalf("ListAgents(category %q) returned %d/%d items, want 1", category, len(list.Canvas), list.Total)
		}
		var item struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(list.Canvas[0], &item); err != nil {
			t.Fatalf("decode list item: %v", err)
		}
		if item.ID != ownID {
			t.Fatalf("ListAgents(category %q) returned canvas %q, want the user's own agent %q", category, item.ID, ownID)
		}
	}

	filters, code, err := svc.ListAgentFilters(ctx, "")
	if err != nil {
		t.Fatalf("ListAgentFilters: code %d, %v", code, err)
	}
	for _, category := range filters.Filter.CanvasCategory {
		if category.ID == entity.CanvasCategoryBuiltinHome {
			t.Fatalf("filter bar offers the built-in category %q", category.ID)
		}
	}
	// Hidden from lists, but still reachable by id.
	if _, err := svc.GetAgent(ctx, builtin.ID); err != nil {
		t.Fatalf("GetAgent on the built-in canvas: %v", err)
	}
}

func TestBuiltinHomeAgentRejectsEditAndDelete(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	ownerCtx := serviceTestContext(t, "user-1", "user-1", "user-2")
	peerCtx := serviceTestContext(t, "user-2", "user-1")
	svc := NewAgentService()

	builtin, err := svc.EnsureBuiltinHomeAgent(ownerCtx)
	if err != nil {
		t.Fatalf("EnsureBuiltinHomeAgent: %v", err)
	}
	for name, call := range map[string]func() error{
		"owner update": func() error {
			return svc.UpdateAgent(ownerCtx, builtin.ID, map[string]interface{}{"title": "renamed"})
		},
		"peer update": func() error {
			return svc.UpdateAgent(peerCtx, builtin.ID, map[string]interface{}{"dsl": entity.JSONMap{}})
		},
		"owner delete": func() error {
			return svc.DeleteAgent(ownerCtx, builtin.ID)
		},
	} {
		err := call()
		if !errors.Is(err, ErrBuiltinAgentReadOnly) {
			t.Fatalf("%s of the built-in canvas = %v, want ErrBuiltinAgentReadOnly", name, err)
		}
	}
	if _, err := svc.canvasDAO.GetByID(ownerCtx, dao.DB, builtin.ID); err != nil {
		t.Fatalf("built-in canvas must survive rejected edits: %v", err)
	}

	// The guard is keyed on the built-in category only.
	const ownID = "canvas-own"
	if err := svc.canvasDAO.Create(ownerCtx, dao.DB, &entity.UserCanvas{
		ID: ownID, UserID: "user-1", TenantID: sptr("user-1"), Title: sptr("Mine"),
		Permission: "me", CanvasCategory: "agent_canvas", DSL: entity.JSONMap{},
	}); err != nil {
		t.Fatalf("create own agent: %v", err)
	}
	if err := svc.DeleteAgent(ownerCtx, ownID); err != nil {
		t.Fatalf("DeleteAgent on a regular agent: %v", err)
	}
}

// seedBuiltinChatModel gives the team of user-1 an active chat model.
func seedBuiltinChatModel(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := db.AutoMigrate(&entity.TenantModelProvider{}, &entity.TenantModelInstance{}, &entity.TenantModel{}, &entity.ModelAllowedUser{}); err != nil {
		t.Fatalf("migrate model tables: %v", err)
	}
	for _, row := range []interface{}{
		&entity.TenantModelProvider{ID: "provider-1", UserID: "user-1", TenantID: "user-1", ProviderName: "OpenAI"},
		&entity.TenantModelInstance{ID: "instance-1", ProviderID: "provider-1", InstanceName: "default", APIKey: "sk-test", Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "model-1", ProviderID: "provider-1", InstanceID: "instance-1", ModelName: "gpt-test", ModelType: int(entity.ModelTypeChat), Status: "active"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}
}

// makeChatModelTheTeamDefault makes the seeded model the default of the team
// of user-1, once its memberships exist, and returns the reference its
// canvases carry.
func makeChatModelTheTeamDefault(t *testing.T, db *gorm.DB) string {
	t.Helper()
	if err := db.Model(&entity.UserTenant{}).Where("user_id = ? AND tenant_id = ?", "user-1", "user-1").Update("llm_id", "model-1").Error; err != nil {
		t.Fatalf("set the team default chat model: %v", err)
	}
	llmID, err := client.NewFactory().DefaultModelRefPreservingGroup(permission.WithTenantID(t.Context(), "user-1"), entity.ModelTypeChat)
	if err != nil || llmID == "" {
		t.Fatalf("resolve the team default chat model: %q, %v", llmID, err)
	}
	return llmID
}

// builtinSystemDSL is the definition of spec as the team's canvases carry it.
func builtinSystemDSL(spec builtinAgentSpec, llmID string) entity.JSONMap {
	dsl := common.DeepCopyMap(spec.dsl)
	for _, params := range builtinHomeAgentParams(dsl) {
		params["llm_id"] = llmID
	}
	return dsl
}

func countBuiltinVersions(t *testing.T, db *gorm.DB, canvasID string) int64 {
	t.Helper()
	var count int64
	if err := db.Model(&entity.UserCanvasVersion{}).Where("user_canvas_id = ?", canvasID).Count(&count).Error; err != nil {
		t.Fatalf("count app versions: %v", err)
	}
	return count
}

func TestPublishBuiltinAppIsReservedForTeamAdministrators(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	seedBuiltinChatModel(t, db)
	ownerCtx := serviceTestContext(t, "user-1", "user-1", "user-2", "user-3")
	if err := db.Model(&entity.UserTenant{}).Where("user_id = ? AND tenant_id = ?", "user-3", "user-1").Update("role", string(permission.RoleAdmin)).Error; err != nil {
		t.Fatalf("make user-3 a team administrator: %v", err)
	}
	// user-4 administers another team and holds no membership in this one.
	outsiderCtx := serviceTestContext(t, "user-4", "user-5")
	if err := db.Model(&entity.UserTenant{}).Where("user_id = ? AND tenant_id = ?", "user-4", "user-5").Update("role", string(permission.RoleAdmin)).Error; err != nil {
		t.Fatalf("make user-4 the other team's administrator: %v", err)
	}
	llmID := makeChatModelTheTeamDefault(t, db)
	memberCtx := permission.WithIdentity(t.Context(), "user-2", "user-1")
	adminCtx := permission.WithIdentity(t.Context(), "user-3", "user-1")

	svc := NewAgentService()
	apps, err := svc.EnsureBuiltinApps(ownerCtx)
	if err != nil {
		t.Fatalf("EnsureBuiltinApps: %v", err)
	}
	appID := apps[0].ID
	wantDSL := builtinSystemDSL(builtinAppSpecs()[0], llmID)

	// The owner and an administrator of the team release, and what they
	// release is the system definition.
	var releasedID string
	for _, who := range []struct {
		name string
		ctx  context.Context
	}{{"owner", ownerCtx}, {"administrator", adminCtx}} {
		version, err := svc.PublishAgent(who.ctx, appID, nil)
		if err != nil {
			t.Fatalf("%s PublishAgent: %v", who.name, err)
		}
		if !version.Release || !reflect.DeepEqual(version.DSL, wantDSL) {
			t.Fatalf("%s released release = %v and a dsl that differs from the system definition: %t", who.name, version.Release, !reflect.DeepEqual(version.DSL, wantDSL))
		}
		if releasedID != "" && version.ID != releasedID {
			t.Fatalf("%s released a second record %q for an unchanged definition; the release is %q", who.name, version.ID, releasedID)
		}
		releasedID = version.ID
	}
	stored, err := svc.canvasDAO.GetByID(ownerCtx, dao.DB, appID)
	if err != nil {
		t.Fatalf("reload the app: %v", err)
	}
	if !stored.Release || !reflect.DeepEqual(stored.DSL, wantDSL) {
		t.Fatalf("released app: release = %v, dsl differs from the system definition: %t", stored.Release, !reflect.DeepEqual(stored.DSL, wantDSL))
	}

	// An ordinary member and an administrator of another team release nothing.
	for _, tc := range []struct {
		name string
		ctx  context.Context
		want error
	}{
		{"member", memberCtx, ErrBuiltinAgentNotAdmin},
		{"another team's administrator", outsiderCtx, dao.ErrUserCanvasNotFound},
	} {
		if _, err := svc.PublishAgent(tc.ctx, appID, nil); !errors.Is(err, tc.want) {
			t.Fatalf("%s PublishAgent = %v, want %v", tc.name, err, tc.want)
		}
	}
	if count := countBuiltinVersions(t, db, appID); count != 1 {
		t.Fatalf("app versions = %d, want the one release", count)
	}
}

func TestPublishBuiltinAppReleasesOnlyTheSystemDefinition(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	seedBuiltinChatModel(t, db)
	ownerCtx := serviceTestContext(t, "user-1", "user-1")
	llmID := makeChatModelTheTeamDefault(t, db)
	svc := NewAgentService()
	apps, err := svc.EnsureBuiltinApps(ownerCtx)
	if err != nil {
		t.Fatalf("EnsureBuiltinApps: %v", err)
	}
	spec := builtinAppSpecs()[0]
	appID := apps[0].ID
	wantDSL := builtinSystemDSL(spec, llmID)
	assertNothingReleased := func(when string) {
		t.Helper()
		if count := countBuiltinVersions(t, db, appID); count != 0 {
			t.Fatalf("%s the app holds %d versions, want none", when, count)
		}
		stored, err := svc.canvasDAO.GetByID(ownerCtx, dao.DB, appID)
		if err != nil {
			t.Fatalf("%s reload the app: %v", when, err)
		}
		if stored.Release || stored.Title == nil || *stored.Title != spec.title || !reflect.DeepEqual(stored.DSL, wantDSL) {
			t.Fatalf("%s the app was changed: release = %v, title = %v, dsl differs from the system definition: %t", when, stored.Release, stored.Title, !reflect.DeepEqual(stored.DSL, wantDSL))
		}
	}

	// A release takes no definition from the request.
	for _, tc := range []struct {
		name string
		req  *PublishAgentRequest
	}{
		{"dsl", &PublishAgentRequest{DSL: entity.JSONMap{"components": map[string]any{}}}},
		{"title", &PublishAgentRequest{Title: sptr("renamed")}},
		{"description", &PublishAgentRequest{Description: sptr("renamed")}},
		{"alias", &PublishAgentRequest{Alias: sptr("stable")}},
	} {
		if _, err := svc.PublishAgent(ownerCtx, appID, tc.req); !errors.Is(err, ErrBuiltinAgentDefinition) {
			t.Fatalf("PublishAgent with %s = %v, want ErrBuiltinAgentDefinition", tc.name, err)
		}
	}
	assertNothingReleased("after refused requests")

	// A canvas that drifted is released as, and left at, the system definition.
	if _, err := svc.canvasDAO.UpdateFields(ownerCtx, dao.DB, appID, map[string]any{
		"title": "tampered",
		"dsl":   entity.JSONMap{"components": map[string]any{}},
	}); err != nil {
		t.Fatalf("tamper the app: %v", err)
	}
	version, err := svc.PublishAgent(ownerCtx, appID, nil)
	if err != nil {
		t.Fatalf("PublishAgent: %v", err)
	}
	if !version.Release || !reflect.DeepEqual(version.DSL, wantDSL) {
		t.Fatalf("released release = %v and a dsl that differs from the system definition: %t", version.Release, !reflect.DeepEqual(version.DSL, wantDSL))
	}
	stored, err := svc.canvasDAO.GetByID(ownerCtx, dao.DB, appID)
	if err != nil {
		t.Fatalf("reload the app: %v", err)
	}
	if !stored.Release || stored.Title == nil || *stored.Title != spec.title || !reflect.DeepEqual(stored.DSL, wantDSL) {
		t.Fatalf("released app: release = %v, title = %v, dsl differs from the system definition: %t", stored.Release, stored.Title, !reflect.DeepEqual(stored.DSL, wantDSL))
	}
}

func TestPublishBuiltinAppWithoutTheTeamsChatModelReleasesNothing(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	ownerCtx := serviceTestContext(t, "user-1", "user-1")
	svc := NewAgentService()
	apps, err := svc.EnsureBuiltinApps(ownerCtx)
	if err != nil {
		t.Fatalf("EnsureBuiltinApps: %v", err)
	}
	appID := apps[0].ID

	_, err = svc.PublishAgent(ownerCtx, appID, nil)
	if err == nil {
		t.Fatalf("PublishAgent without a chat model released the app")
	}
	if count := countBuiltinVersions(t, db, appID); count != 0 {
		t.Fatalf("app versions = %d, want none", count)
	}
	stored, err := svc.canvasDAO.GetByID(ownerCtx, dao.DB, appID)
	if err != nil {
		t.Fatalf("reload the app: %v", err)
	}
	if stored.Release || stored.ActiveVersionID != nil {
		t.Fatalf("the app is marked released (%v) with active version %q without a release", stored.Release, derefString(stored.ActiveVersionID))
	}
}

func TestBuiltinAppReleaseRecordsAreKeptByTeamAdministrators(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	seedBuiltinChatModel(t, db)
	ownerCtx := serviceTestContext(t, "user-1", "user-1", "user-2")
	makeChatModelTheTeamDefault(t, db)
	memberCtx := permission.WithIdentity(t.Context(), "user-2", "user-1")
	svc := NewAgentService()
	apps, err := svc.EnsureBuiltinApps(ownerCtx)
	if err != nil {
		t.Fatalf("EnsureBuiltinApps: %v", err)
	}
	appID := apps[0].ID
	version, err := svc.PublishAgent(ownerCtx, appID, nil)
	if err != nil {
		t.Fatalf("owner PublishAgent: %v", err)
	}
	patch := dao.UserCanvasVersionPatch{Alias: sptr("stable")}

	// A member reads the release but changes nothing about it.
	if err := svc.UpdateVersion(memberCtx, appID, version.ID, patch); !errors.Is(err, ErrBuiltinAgentNotAdmin) {
		t.Fatalf("member UpdateVersion = %v, want ErrBuiltinAgentNotAdmin", err)
	}
	got, err := svc.GetVersion(memberCtx, appID, version.ID)
	if err != nil || got.Alias != nil {
		t.Fatalf("member GetVersion = (%v, %v), want the unlabelled release", got, err)
	}
	if err := svc.UpdateVersion(ownerCtx, appID, version.ID, patch); err != nil {
		t.Fatalf("owner UpdateVersion: %v", err)
	}
	got, err = svc.GetVersion(ownerCtx, appID, version.ID)
	if err != nil || got.Alias == nil || *got.Alias != "stable" {
		t.Fatalf("owner GetVersion = (%v, %v), want the labelled release", got, err)
	}

	// Rolling a built-in app back is for whoever may release it. The member
	// may not; the owner may, and the release stays the active snapshot.
	if err := svc.ApplyVersion(memberCtx, appID, version.ID); !errors.Is(err, ErrBuiltinAgentNotAdmin) {
		t.Fatalf("member ApplyVersion = %v, want ErrBuiltinAgentNotAdmin", err)
	}
	if err := svc.ApplyVersion(ownerCtx, appID, version.ID); err != nil {
		t.Fatalf("owner ApplyVersion on the active snapshot = %v, want no change", err)
	}
	stored, err := svc.canvasDAO.GetByID(ownerCtx, dao.DB, appID)
	if err != nil {
		t.Fatalf("reload the app: %v", err)
	}
	if stored.ActiveVersionID == nil || *stored.ActiveVersionID != version.ID {
		t.Fatalf("active snapshot after the applies = %q, want the release %q kept", derefString(stored.ActiveVersionID), version.ID)
	}
	// Neither is resetting the canvas, which would drop the release.
	if _, err := svc.ResetAgent(memberCtx, appID); !errors.Is(err, ErrBuiltinAgentReadOnly) {
		t.Fatalf("member ResetAgent = %v, want ErrBuiltinAgentReadOnly", err)
	}
	if stored, err := svc.canvasDAO.GetByID(ownerCtx, dao.DB, appID); err != nil || !stored.Release {
		t.Fatalf("app after a refused reset = (release %v, %v), want the release kept", stored, err)
	}

	// The home assistant is not one of the apps: it is not released, not even
	// by the owner of the team.
	home, err := svc.EnsureBuiltinHomeAgent(ownerCtx)
	if err != nil {
		t.Fatalf("EnsureBuiltinHomeAgent: %v", err)
	}
	if _, err := svc.PublishAgent(ownerCtx, home.ID, nil); !errors.Is(err, ErrBuiltinAgentReadOnly) {
		t.Fatalf("owner PublishAgent on the home assistant = %v, want ErrBuiltinAgentReadOnly", err)
	}
	if count := countBuiltinVersions(t, db, home.ID); count != 0 {
		t.Fatalf("home assistant versions = %d, want none", count)
	}
}

func TestPublishBuiltinAppRecordsTheActiveVersion(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	seedBuiltinChatModel(t, db)
	ownerCtx := serviceTestContext(t, "user-1", "user-1")
	makeChatModelTheTeamDefault(t, db)
	svc := NewAgentService()
	apps, err := svc.EnsureBuiltinApps(ownerCtx)
	if err != nil {
		t.Fatalf("EnsureBuiltinApps: %v", err)
	}
	appID := apps[0].ID
	// activeVersion is the version the app has active.
	activeVersion := func(when string) *string {
		t.Helper()
		stored, err := svc.canvasDAO.GetByID(ownerCtx, dao.DB, appID)
		if err != nil {
			t.Fatalf("%s reload the app: %v", when, err)
		}
		return stored.ActiveVersionID
	}

	// Until a release the app has no active version.
	if active := activeVersion("before a release"); active != nil {
		t.Fatalf("before a release the app has active version %q, want none", *active)
	}
	version, err := svc.PublishAgent(ownerCtx, appID, nil)
	if err != nil {
		t.Fatalf("owner PublishAgent: %v", err)
	}
	if active := activeVersion("after a release"); active == nil || *active != version.ID {
		t.Fatalf("after a release the app has active version %q, want the release %q", derefString(active), version.ID)
	}

	// A later visit that repairs the app leaves the active version alone.
	if _, err := svc.canvasDAO.UpdateFields(ownerCtx, dao.DB, appID, map[string]any{"title": "tampered"}); err != nil {
		t.Fatalf("tamper the app: %v", err)
	}
	if _, err := svc.EnsureBuiltinApps(ownerCtx); err != nil {
		t.Fatalf("EnsureBuiltinApps after drift: %v", err)
	}
	if active := activeVersion("after a repair"); active == nil || *active != version.ID {
		t.Fatalf("after a repair the app has active version %q, want the release %q", derefString(active), version.ID)
	}
}

func TestTheActiveVersionOfABuiltinAppIsNotDeleted(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	seedBuiltinChatModel(t, db)
	ownerCtx := serviceTestContext(t, "user-1", "user-1")
	makeChatModelTheTeamDefault(t, db)
	svc := NewAgentService()
	apps, err := svc.EnsureBuiltinApps(ownerCtx)
	if err != nil {
		t.Fatalf("EnsureBuiltinApps: %v", err)
	}
	appID := apps[0].ID
	version, err := svc.PublishAgent(ownerCtx, appID, nil)
	if err != nil {
		t.Fatalf("owner PublishAgent: %v", err)
	}
	// A snapshot that is not the active version.
	const spareID = "spare-version"
	if err := db.Create(&entity.UserCanvasVersion{ID: spareID, UserCanvasID: appID, DSL: entity.JSONMap{}}).Error; err != nil {
		t.Fatalf("seed a spare version: %v", err)
	}

	// The owner, who may delete versions, deletes the spare snapshot.
	if err := svc.DeleteVersion(ownerCtx, appID, spareID); err != nil {
		t.Fatalf("owner DeleteVersion on the spare snapshot: %v", err)
	}
	// The active version stays.
	if err := svc.DeleteVersion(ownerCtx, appID, version.ID); !errors.Is(err, ErrBuiltinAppVersionActive) {
		t.Fatalf("owner DeleteVersion on the active version = %v, want ErrBuiltinAppVersionActive", err)
	}
	if _, err := svc.GetVersion(ownerCtx, appID, version.ID); err != nil {
		t.Fatalf("the active version did not survive a refused delete: %v", err)
	}
	stored, err := svc.canvasDAO.GetByID(ownerCtx, dao.DB, appID)
	if err != nil {
		t.Fatalf("reload the app: %v", err)
	}
	if stored.ActiveVersionID == nil || *stored.ActiveVersionID != version.ID {
		t.Fatalf("after a refused delete the app has active version %q, want the release %q", derefString(stored.ActiveVersionID), version.ID)
	}
}

func TestReleasingARegularAgentKeepsNoActiveVersion(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	ownerCtx := serviceTestContext(t, "user-1", "user-1")
	svc := NewAgentService()
	const ownID = "canvas-own"
	if err := svc.canvasDAO.Create(ownerCtx, db, &entity.UserCanvas{
		ID: ownID, UserID: "user-1", TenantID: sptr("user-1"), Title: sptr("Mine"),
		Permission: "me", CanvasCategory: "agent_canvas", DSL: entity.JSONMap{},
	}); err != nil {
		t.Fatalf("create own agent: %v", err)
	}

	version, err := svc.PublishAgent(ownerCtx, ownID, &PublishAgentRequest{DSL: entity.JSONMap{
		"graph": map[string]any{
			"nodes": []any{map[string]any{"id": "begin"}},
			"edges": []any{},
		},
		"components": map[string]any{
			"begin": map[string]any{
				"obj": map[string]any{"component_name": "Begin"},
			},
		},
	}})
	if err != nil {
		t.Fatalf("PublishAgent on a regular agent: %v", err)
	}
	stored, err := svc.canvasDAO.GetByID(ownerCtx, dao.DB, ownID)
	if err != nil {
		t.Fatalf("reload own agent: %v", err)
	}
	if !stored.Release || !version.Release {
		t.Fatalf("regular agent released = canvas %v, version %v", stored.Release, version.Release)
	}
	if stored.ActiveVersionID != nil {
		t.Fatalf("a regular agent has active version %q, want none", *stored.ActiveVersionID)
	}
}

// appWithSnapshots gives the team of user-1 a built-in app that holds two
// released snapshots. The canvas and the snapshots are message-only
// definitions, so that a run reports which of them it executed: a released
// snapshot of the app's real definition needs a chat model to answer. The app
// has no active snapshot until a test names one.
func appWithSnapshots(t *testing.T, db *gorm.DB, ownerCtx context.Context, svc *AgentService) (app *entity.UserCanvas, first, second *entity.UserCanvasVersion) {
	t.Helper()
	// The run path of a built-in canvas reads the team's MCP servers.
	if err := db.AutoMigrate(&entity.MCPServer{}); err != nil {
		t.Fatalf("migrate MCP servers: %v", err)
	}
	apps, err := svc.EnsureBuiltinApps(ownerCtx)
	if err != nil {
		t.Fatalf("EnsureBuiltinApps: %v", err)
	}
	app = apps[0]
	if _, err := svc.canvasDAO.UpdateFields(ownerCtx, dao.DB, app.ID, map[string]any{"dsl": entity.JSONMap(channelMessageDSL("canvas"))}); err != nil {
		t.Fatalf("give the app a message-only canvas: %v", err)
	}
	older, newer := int64(1000), int64(2000)
	first = &entity.UserCanvasVersion{ID: "snapshot-first", UserCanvasID: app.ID, Release: true, DSL: entity.JSONMap(channelMessageDSL("first")), BaseModel: entity.BaseModel{CreateTime: &older}}
	second = &entity.UserCanvasVersion{ID: "snapshot-second", UserCanvasID: app.ID, Release: true, DSL: entity.JSONMap(channelMessageDSL("second")), BaseModel: entity.BaseModel{CreateTime: &newer}}
	for _, snapshot := range []*entity.UserCanvasVersion{first, second} {
		if err := db.Create(snapshot).Error; err != nil {
			t.Fatalf("seed %s: %v", snapshot.ID, err)
		}
	}
	return app, first, second
}

// An unbound app with released versions represents an upgrade. A genuinely
// unreleased app must have only drafts when its first conversation starts.
func setSnapshotReleaseState(t *testing.T, db *gorm.DB, appID string, released bool) {
	t.Helper()
	if err := db.Model(&entity.UserCanvasVersion{}).Where("user_canvas_id = ?", appID).UpdateColumn("release", released).Error; err != nil {
		t.Fatal(err)
	}
}

func TestNewConversationOnAReleasedBuiltinAppRunsTheActiveSnapshot(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	ownerCtx := serviceTestContext(t, "user-1", "user-1", "user-2")
	memberCtx := permission.WithIdentity(t.Context(), "user-2", "user-1")
	svc := NewAgentService()
	app, first, second := appWithSnapshots(t, db, ownerCtx, svc)

	// makeActive switches the snapshot the team has active, the way a later
	// release or a rollback does.
	makeActive := func(versionID string) {
		t.Helper()
		if _, err := svc.canvasDAO.UpdateFields(ownerCtx, dao.DB, app.ID, map[string]any{"active_version_id": versionID}); err != nil {
			t.Fatalf("make %q the active snapshot: %v", versionID, err)
		}
	}
	// conversations counts the app's conversations bound to versionID, or all
	// of them when versionID is empty.
	conversations := func(versionID string) int64 {
		t.Helper()
		var count int64
		query := db.Model(&entity.API4Conversation{}).Where("dialog_id = ?", app.ID)
		if versionID != "" {
			query = query.Where("agent_version_id = ?", versionID)
		}
		if err := query.Count(&count).Error; err != nil {
			t.Fatalf("count the conversations bound to %q: %v", versionID, err)
		}
		return count
	}
	// ask sends one question to a conversation and checks what answered it. An
	// empty conversation id starts one.
	ask := func(sessionID, want string) {
		t.Helper()
		events, err := svc.RunAgent(memberCtx, app.ID, sessionID, "", "question", nil)
		if err != nil {
			t.Fatalf("ask in conversation %q: %v", sessionID, err)
		}
		messages, waiting, runErrors, _, done := drainAgentEvents(t, events)
		if !done || len(waiting) != 0 || len(runErrors) != 0 || len(messages) != 1 || messages[0].Content != want {
			t.Fatalf("conversation %q answered %+v (waiting %v, errors %v, done %v), want %q", sessionID, messages, waiting, runErrors, done, want)
		}
	}

	// Before any release a conversation runs the canvas, as it always did.
	setSnapshotReleaseState(t, db, app.ID, false)
	before, code, err := svc.CreateAgentSession(memberCtx, &CreateAgentSessionRequest{AgentID: app.ID})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("start a conversation before a release = %d, %v", code, err)
	}
	if before.AgentVersionID != nil {
		t.Fatalf("a conversation on an unreleased app is bound to %q, want no snapshot", *before.AgentVersionID)
	}
	ask(before.ID, "canvas")

	setSnapshotReleaseState(t, db, app.ID, true)
	// Once a snapshot is active, a new conversation runs it and is bound to it.
	makeActive(first.ID)
	ask("", "first")
	if got := conversations(first.ID); got != 1 {
		t.Fatalf("conversations bound to the active snapshot = %d, want the one just started", got)
	}
	started, code, err := svc.CreateAgentSession(memberCtx, &CreateAgentSessionRequest{AgentID: app.ID, AgentVersionID: &second.ID})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("start a conversation on a released app = %d, %v", code, err)
	}
	if started.AgentVersionID == nil || *started.AgentVersionID != first.ID {
		t.Fatalf("a started conversation is bound to %q, want the active snapshot", derefString(started.AgentVersionID))
	}
	ask(started.ID, "first")

	// Another snapshot becomes the one the team has active.
	makeActive(second.ID)
	ask("", "second")
	if got := conversations(second.ID); got != 1 {
		t.Fatalf("conversations bound to the new active snapshot = %d, want the one just started", got)
	}
	// The conversations there already were keep the definition they run.
	ask(started.ID, "first")
	ask(before.ID, "canvas")
	if got := conversations(first.ID); got != 2 {
		t.Fatalf("conversations bound to the first snapshot = %d, want the two that ran it", got)
	}
	reloaded := getAPIConversationForTest(t, db, started.ID)
	if reloaded.AgentVersionID == nil || *reloaded.AgentVersionID != first.ID {
		t.Fatalf("after the active snapshot changed, the conversation is bound to %q, want the first snapshot", derefString(reloaded.AgentVersionID))
	}
}

func TestAStartedConversationIsBoundToWhatTheTeamReleased(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	seedBuiltinChatModel(t, db)
	ownerCtx := serviceTestContext(t, "user-1", "user-1", "user-2")
	makeChatModelTheTeamDefault(t, db)
	memberCtx := permission.WithIdentity(t.Context(), "user-2", "user-1")
	svc := NewAgentService()
	apps, err := svc.EnsureBuiltinApps(ownerCtx)
	if err != nil {
		t.Fatalf("EnsureBuiltinApps: %v", err)
	}
	released, err := svc.PublishAgent(ownerCtx, apps[0].ID, nil)
	if err != nil {
		t.Fatalf("owner PublishAgent: %v", err)
	}
	// start opens a conversation and reports it.
	start := func(who context.Context, canvasID string) *entity.API4Conversation {
		t.Helper()
		session, code, err := svc.CreateAgentSession(who, &CreateAgentSessionRequest{AgentID: canvasID})
		if err != nil || code != common.CodeSuccess {
			t.Fatalf("start a conversation on %q = %d, %v", canvasID, code, err)
		}
		return session
	}

	// A member who starts a conversation on the released app is bound to the release.
	if session := start(memberCtx, apps[0].ID); session.AgentVersionID == nil || *session.AgentVersionID != released.ID {
		t.Fatalf("a conversation on the released app is bound to %q, want the release %q", derefString(session.AgentVersionID), released.ID)
	}
	// An app that was not released, and the home assistant, bind nothing.
	for _, canvasID := range []string{apps[1].ID, apps[2].ID} {
		if session := start(memberCtx, canvasID); session.AgentVersionID != nil {
			t.Fatalf("a conversation on the unreleased app %q is bound to %q", canvasID, *session.AgentVersionID)
		}
	}
	home, err := svc.EnsureBuiltinHomeAgent(ownerCtx)
	if err != nil {
		t.Fatalf("EnsureBuiltinHomeAgent: %v", err)
	}
	if session := start(memberCtx, home.ID); session.AgentVersionID != nil {
		t.Fatalf("a conversation on the home assistant is bound to %q", *session.AgentVersionID)
	}

	// Another team's app is the other team's: this team's release reaches nothing of it.
	otherCtx := serviceTestContext(t, "team-b", "team-b")
	// Team B needs its own usable model, independent of team A's release.
	for _, row := range []any{
		&entity.TenantModelProvider{ID: "provider-b", UserID: "team-b", TenantID: "team-b", ProviderName: "OpenAI"},
		&entity.TenantModelInstance{ID: "instance-b", ProviderID: "provider-b", InstanceName: "default", APIKey: "synthetic-b", Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "model-b", ProviderID: "provider-b", InstanceID: "instance-b", ModelName: "chat-b", ModelType: int(entity.ModelTypeChat), Status: "active"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Model(&entity.UserTenant{}).Where("user_id = ? AND tenant_id = ?", "team-b", "team-b").Update("llm_id", "model-b").Error; err != nil {
		t.Fatal(err)
	}
	otherApps, err := svc.EnsureBuiltinApps(otherCtx)
	if err != nil {
		t.Fatalf("EnsureBuiltinApps for the other team: %v", err)
	}
	if len(otherApps) != len(apps) || otherApps[0].ID == apps[0].ID {
		t.Fatalf("the other team's first app is %q against %q, want an app of its own", otherApps[0].ID, apps[0].ID)
	}
	if session := start(otherCtx, otherApps[0].ID); session.AgentVersionID != nil {
		t.Fatalf("a conversation on the other team's unreleased app is bound to %q, want no snapshot", *session.AgentVersionID)
	}
}

func TestBuiltinAppSnapshotRunsWithTheTeamsCurrentModel(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	seedBuiltinChatModel(t, db)
	ownerCtx := serviceTestContext(t, "user-1", "user-1")
	teamModel := makeChatModelTheTeamDefault(t, db)
	svc := NewAgentService()
	apps, err := svc.EnsureBuiltinApps(ownerCtx)
	if err != nil {
		t.Fatalf("EnsureBuiltinApps: %v", err)
	}
	// A snapshot released while another model was the team's default.
	snapshot := builtinSystemDSL(builtinAppSpecs()[0], "model-the-team-dropped")
	for _, params := range builtinHomeAgentParams(snapshot) {
		params["sys_prompt"] = "the released prompt"
	}
	version := &entity.UserCanvasVersion{ID: "snapshot", UserCanvasID: apps[0].ID, Release: true, DSL: snapshot}
	if err := db.Create(version).Error; err != nil {
		t.Fatalf("seed the snapshot: %v", err)
	}

	// As a run takes it, the snapshot is the released definition on the team's current model.
	blocks := builtinHomeAgentParams(svc.builtinAppVersionDSL(ownerCtx, apps[0], version))
	if len(blocks) != 2 {
		t.Fatalf("the snapshot as run carries %d Agent param blocks, want 2", len(blocks))
	}
	for i, params := range blocks {
		if params["sys_prompt"] != "the released prompt" || params["llm_id"] != teamModel {
			t.Fatalf("block %d of the snapshot as run = prompt %v on model %v, want the released prompt on the team's model %q", i, params["sys_prompt"], params["llm_id"], teamModel)
		}
	}
	// The stored snapshot is as it was released.
	stored, err := svc.versionDAO.GetByID(ownerCtx, dao.DB, version.ID)
	if err != nil {
		t.Fatalf("reload the snapshot: %v", err)
	}
	for i, params := range builtinHomeAgentParams(stored.DSL) {
		if params["llm_id"] != "model-the-team-dropped" {
			t.Fatalf("stored block %d runs on model %v, want the model it was released with", i, params["llm_id"])
		}
	}
}

func TestRollbackBuiltinAppSwitchesTheActiveSnapshotOnly(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	ownerCtx := serviceTestContext(t, "user-1", "user-1", "user-2")
	memberCtx := permission.WithIdentity(t.Context(), "user-2", "user-1")
	svc := NewAgentService()
	app, first, second := appWithSnapshots(t, db, ownerCtx, svc)

	// setActive stands in for the release that moved the team on.
	setActive := func(versionID string) {
		t.Helper()
		if _, err := svc.canvasDAO.UpdateFields(ownerCtx, dao.DB, app.ID, map[string]any{"active_version_id": versionID}); err != nil {
			t.Fatalf("make %q the active snapshot: %v", versionID, err)
		}
	}
	activeVersion := func() string {
		t.Helper()
		stored, err := svc.canvasDAO.GetByID(ownerCtx, dao.DB, app.ID)
		if err != nil {
			t.Fatalf("reload the app: %v", err)
		}
		return derefString(stored.ActiveVersionID)
	}
	// appRow reads the app as it is stored, without the snapshot the team has
	// active and the time the app last changed, which are what a rollback
	// writes.
	appRow := func() entity.UserCanvas {
		t.Helper()
		stored, err := svc.canvasDAO.GetByID(ownerCtx, dao.DB, app.ID)
		if err != nil {
			t.Fatalf("reload the app: %v", err)
		}
		stored.ActiveVersionID = nil
		stored.UpdateTime, stored.UpdateDate = nil, nil
		return *stored
	}
	// snapshots reads the app's two snapshots as they are stored.
	snapshots := func() []*entity.UserCanvasVersion {
		t.Helper()
		var stored []*entity.UserCanvasVersion
		for _, versionID := range []string{first.ID, second.ID} {
			version, err := svc.versionDAO.GetByID(ownerCtx, dao.DB, versionID)
			if err != nil {
				t.Fatalf("reload the snapshot %q: %v", versionID, err)
			}
			stored = append(stored, version)
		}
		return stored
	}
	// ask sends one question to a conversation and checks what answered it. An
	// empty conversation id starts one.
	ask := func(sessionID, want string) {
		t.Helper()
		events, err := svc.RunAgent(memberCtx, app.ID, sessionID, "", "question", nil)
		if err != nil {
			t.Fatalf("ask in conversation %q: %v", sessionID, err)
		}
		messages, waiting, runErrors, _, done := drainAgentEvents(t, events)
		if !done || len(waiting) != 0 || len(runErrors) != 0 || len(messages) != 1 || messages[0].Content != want {
			t.Fatalf("conversation %q answered %+v (waiting %v, errors %v, done %v), want %q", sessionID, messages, waiting, runErrors, done, want)
		}
	}
	// conversations counts the app's conversations bound to versionID.
	conversations := func(versionID string) int64 {
		t.Helper()
		var count int64
		if err := db.Model(&entity.API4Conversation{}).Where("dialog_id = ? AND agent_version_id = ?", app.ID, versionID).Count(&count).Error; err != nil {
			t.Fatalf("count the conversations bound to %q: %v", versionID, err)
		}
		return count
	}
	start := func() *entity.API4Conversation {
		t.Helper()
		session, code, err := svc.CreateAgentSession(memberCtx, &CreateAgentSessionRequest{AgentID: app.ID})
		if err != nil || code != common.CodeSuccess {
			t.Fatalf("start a conversation = %d, %v", code, err)
		}
		return session
	}

	// A conversation from before any release runs the canvas.
	setSnapshotReleaseState(t, db, app.ID, false)
	before := start()
	if before.AgentVersionID != nil {
		t.Fatalf("a conversation on an unreleased app is bound to %q, want no snapshot", *before.AgentVersionID)
	}
	ask(before.ID, "canvas")

	setSnapshotReleaseState(t, db, app.ID, true)
	// The team has moved on to the second snapshot.
	setActive(second.ID)
	ask("", "second")
	started := start()
	if started.AgentVersionID == nil || *started.AgentVersionID != second.ID {
		t.Fatalf("a started conversation is bound to %q, want the second snapshot", derefString(started.AgentVersionID))
	}

	// The owner rolls the app back to the first snapshot.
	appBefore, snapshotsBefore := appRow(), snapshots()
	if err := svc.ApplyVersion(ownerCtx, app.ID, first.ID); err != nil {
		t.Fatalf("owner rolls back to the first snapshot: %v", err)
	}
	if active := activeVersion(); active != first.ID {
		t.Fatalf("after the rollback the active snapshot is %q, want the first one", active)
	}
	// The pointer is all that changed. The app keeps everything else it holds,
	// the audience it is granted to included, and no snapshot was rewritten.
	if stored := appRow(); !reflect.DeepEqual(stored, appBefore) {
		t.Fatalf("the app changed beyond its active snapshot: %+v", stored)
	}
	if stored := snapshots(); !reflect.DeepEqual(stored, snapshotsBefore) {
		t.Fatalf("the snapshots of the app changed: %+v", stored)
	}
	// A conversation started from now on runs the first snapshot.
	ask("", "first")
	if got := conversations(first.ID); got != 1 {
		t.Fatalf("conversations bound to the first snapshot = %d, want the one just started", got)
	}
	// The conversations there already were keep the snapshot they run.
	ask(started.ID, "second")
	ask(before.ID, "canvas")
	if got := conversations(second.ID); got != 2 {
		t.Fatalf("conversations bound to the second snapshot = %d, want the two there were", got)
	}
	reloaded := getAPIConversationForTest(t, db, started.ID)
	if reloaded.AgentVersionID == nil || *reloaded.AgentVersionID != second.ID {
		t.Fatalf("after the rollback the started conversation is bound to %q, want the second snapshot", derefString(reloaded.AgentVersionID))
	}
	// Both snapshots are still there.
	if got := countBuiltinVersions(t, db, app.ID); got != 2 {
		t.Fatalf("snapshots of the app after the rollback = %d, want the two there were", got)
	}
	// Rolling back to the snapshot that is active changes nothing.
	kept, snapshotsKept := appRow(), snapshots()
	if err := svc.ApplyVersion(ownerCtx, app.ID, first.ID); err != nil {
		t.Fatalf("owner rolls back to the active snapshot: %v", err)
	}
	if active := activeVersion(); active != first.ID {
		t.Fatalf("after rolling back to the active snapshot it is %q, want the first one kept", active)
	}
	if stored := appRow(); !reflect.DeepEqual(stored, kept) {
		t.Fatalf("rolling back to the active snapshot changed the app: %+v", stored)
	}
	if stored := snapshots(); !reflect.DeepEqual(stored, snapshotsKept) {
		t.Fatalf("rolling back to the active snapshot changed the snapshots: %+v", stored)
	}
}

func TestRollbackBuiltinAppKeepsToTheTeamsAdministratorsAndItsOwnSnapshots(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	ownerCtx := serviceTestContext(t, "user-1", "user-1", "user-2", "user-3")
	if err := db.Model(&entity.UserTenant{}).Where("user_id = ? AND tenant_id = ?", "user-3", "user-1").Update("role", string(permission.RoleAdmin)).Error; err != nil {
		t.Fatalf("make user-3 a team administrator: %v", err)
	}
	memberCtx := permission.WithIdentity(t.Context(), "user-2", "user-1")
	adminCtx := permission.WithIdentity(t.Context(), "user-3", "user-1")
	svc := NewAgentService()
	app, first, second := appWithSnapshots(t, db, ownerCtx, svc)
	if _, err := svc.canvasDAO.UpdateFields(ownerCtx, dao.DB, app.ID, map[string]any{"active_version_id": second.ID}); err != nil {
		t.Fatalf("make the second snapshot active: %v", err)
	}
	activeVersion := func() string {
		t.Helper()
		stored, err := svc.canvasDAO.GetByID(ownerCtx, dao.DB, app.ID)
		if err != nil {
			t.Fatalf("reload the app: %v", err)
		}
		return derefString(stored.ActiveVersionID)
	}

	// team-b is another team. Its owner holds no membership in this one.
	otherCtx := serviceTestContext(t, "team-b", "team-b")
	otherApps, err := svc.EnsureBuiltinApps(otherCtx)
	if err != nil {
		t.Fatalf("EnsureBuiltinApps for the other team: %v", err)
	}
	// Loading the catalogue again brings the app's canvas back to the system
	// definition. The snapshot the team has active is not on the canvas, and
	// stays where it is.
	apps, err := svc.EnsureBuiltinApps(ownerCtx)
	if err != nil {
		t.Fatalf("EnsureBuiltinApps: %v", err)
	}
	if active := activeVersion(); active != second.ID {
		t.Fatalf("after the catalogue repaired the app the active snapshot is %q, want the second one kept", active)
	}
	home, err := svc.EnsureBuiltinHomeAgent(ownerCtx)
	if err != nil {
		t.Fatalf("EnsureBuiltinHomeAgent: %v", err)
	}
	// Snapshots the app does not roll back to.
	for _, snapshot := range []*entity.UserCanvasVersion{
		{ID: "other-app-snapshot", UserCanvasID: apps[1].ID, Release: true, DSL: entity.JSONMap{}},
		{ID: "unreleased", UserCanvasID: app.ID, DSL: entity.JSONMap{}},
	} {
		if err := db.Create(snapshot).Error; err != nil {
			t.Fatalf("seed %s: %v", snapshot.ID, err)
		}
	}

	// Each of these leaves the app on the second snapshot.
	refused := func(name string, who context.Context, versionID string, want error) {
		t.Helper()
		if err := svc.ApplyVersion(who, app.ID, versionID); !errors.Is(err, want) {
			t.Fatalf("%s: rollback = %v, want %v", name, err, want)
		}
		if active := activeVersion(); active != second.ID {
			t.Fatalf("%s: the active snapshot became %q, want the second one kept", name, active)
		}
	}
	refused("member", memberCtx, first.ID, ErrBuiltinAgentNotAdmin)
	refused("another team's owner", otherCtx, first.ID, dao.ErrUserCanvasNotFound)
	refused("a snapshot of another app of the team", ownerCtx, "other-app-snapshot", dao.ErrUserCanvasVersionNotFound)
	refused("a snapshot that was not released", ownerCtx, "unreleased", ErrBuiltinAppVersionNotReleased)
	refused("no snapshot", ownerCtx, "", dao.ErrUserCanvasVersionNotFound)
	refused("an unknown snapshot", ownerCtx, "unknown", dao.ErrUserCanvasVersionNotFound)

	// An administrator of the team rolls the app back, and so does its owner.
	if err := svc.ApplyVersion(adminCtx, app.ID, first.ID); err != nil {
		t.Fatalf("administrator rolls back to the first snapshot: %v", err)
	}
	if active := activeVersion(); active != first.ID {
		t.Fatalf("after the administrator's rollback the active snapshot is %q, want the first one", active)
	}
	if err := svc.ApplyVersion(ownerCtx, app.ID, second.ID); err != nil {
		t.Fatalf("owner rolls back to the second snapshot: %v", err)
	}
	if active := activeVersion(); active != second.ID {
		t.Fatalf("after the owner's rollback the active snapshot is %q, want the second one", active)
	}
	// The home assistant is not one of the apps.
	if err := svc.ApplyVersion(ownerCtx, home.ID, first.ID); !errors.Is(err, ErrBuiltinAgentReadOnly) {
		t.Fatalf("owner rolls the home assistant back = %v, want ErrBuiltinAgentReadOnly", err)
	}
	// The other team's apps are as they were, with nothing active.
	for _, other := range otherApps {
		stored, err := svc.canvasDAO.GetByID(otherCtx, dao.DB, other.ID)
		if err != nil {
			t.Fatalf("reload the other team's app %q: %v", other.ID, err)
		}
		if stored.ActiveVersionID != nil {
			t.Fatalf("the other team's app %q has active snapshot %q, want none", other.ID, *stored.ActiveVersionID)
		}
	}
	// Nothing was removed along the way.
	if got := countBuiltinVersions(t, db, app.ID); got != 3 {
		t.Fatalf("snapshots of the app = %d, want the two released ones and the unreleased one", got)
	}
}

func TestBuiltinAppSnapshotLegacyBindingAndRollbackReads(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	ctx := serviceTestContext(t, "user-1", "user-1", "user-2")
	svc := NewAgentService()
	app, first, second := appWithSnapshots(t, db, ctx, svc)
	newest := int64(3000)
	draft := &entity.UserCanvasVersion{ID: "later-draft", UserCanvasID: app.ID, BaseModel: entity.BaseModel{CreateTime: &newest}}
	if err := db.Create(draft).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(first).UpdateColumn("update_time", newest).Error; err != nil {
		t.Fatal(err)
	}
	check := func(want *entity.UserCanvasVersion) {
		t.Helper()
		detail, err := svc.GetAgent(ctx, app.ID)
		if err != nil {
			t.Fatal(err)
		}
		when, err := svc.CanvasPublishTime(ctx, detail, app.ID)
		if err != nil || when == nil || *when != *want.CreateTime || derefString(detail.ActiveVersionID) != want.ID {
			t.Fatalf("detail mismatch for %s: %v", want.ID, err)
		}
		stored, err := svc.canvasDAO.GetByID(ctx, db, app.ID)
		if err != nil || derefString(stored.ActiveVersionID) != want.ID {
			t.Fatalf("binding not persisted: %v", err)
		}
		accesses, err := svc.BuiltinAppAccesses(ctx, []*entity.UserCanvas{stored})
		if err != nil || accesses[0].ReleaseTime == nil || *accesses[0].ReleaseTime != *want.CreateTime {
			t.Fatalf("incorrect catalog time for %s: %v", want.ID, err)
		}
	}
	check(second)
	if err := svc.ApplyVersion(ctx, app.ID, first.ID); err != nil {
		t.Fatal(err)
	}
	check(first)
	app.ActiveVersionID = &draft.ID
	if _, err := svc.builtinAppActiveVersion(ctx, app); !errors.Is(err, ErrBuiltinAppVersionNotReleased) {
		t.Fatalf("draft selected: %v", err)
	}
}

// The built-in canvases of a team are its owner's, and one user is in several
// teams and may make teams of their own: the owner of a team holds the home
// assistant of that team next to the one of their own. What keeps a canvas's
// title unique for one user is an index that names the team. The index that
// left the team out refused the second team's canvases as duplicates of the
// first's, and its assistant was answered as one the caller may not open.
func TestTheBuiltinCanvasesOfATeamItsOwnerAlsoHasOfTheirOwnDoNotCollide(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	// On MySQL the migrations keep this index; the desktop store has none.
	if err := db.Exec("CREATE UNIQUE INDEX idx_user_canvas_tenant_user_category_title ON user_canvas (tenant_id, user_id, canvas_category, title)").Error; err != nil {
		t.Fatalf("create the index that makes a title unique within a team: %v", err)
	}
	svc := NewAgentService()
	own := serviceTestContext(t, "user-1", "user-1")
	if _, err := svc.EnsureBuiltinHomeAgent(own); err != nil {
		t.Fatalf("the home assistant of the owner's own team: %v", err)
	}
	if _, err := svc.EnsureBuiltinApps(own); err != nil {
		t.Fatalf("the built-in apps of the owner's own team: %v", err)
	}

	// The team its owner makes: a tenant row and the owner's membership in it.
	joined, name := entity.TenantMembershipStatusJoined, "产品体验组"
	for _, row := range []any{
		&entity.Tenant{ID: "team-9", Name: &name},
		&entity.UserTenant{ID: "owner-in-team-9", UserID: "user-1", TenantID: "team-9", Role: TenantRoleOwner, InvitedBy: "user-1", Status: &joined},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("create %T: %v", row, err)
		}
	}
	team := serviceTestContext(t, "user-1", "team-9")
	assistant, err := svc.EnsureBuiltinHomeAgent(team)
	if err != nil || assistant.ID != builtinHomeAgentID("team-9") || assistant.TenantID == nil || *assistant.TenantID != "team-9" {
		t.Fatalf("the home assistant of the team its owner makes = (%+v, %v), want the canvas of team-9", assistant, err)
	}
	if _, err := svc.EnsureBuiltinApps(team); err != nil {
		t.Fatalf("the built-in apps of the team its owner makes: %v", err)
	}

	var builtIn int64
	if err := db.Model(&entity.UserCanvas{}).Where("canvas_category = ?", entity.CanvasCategoryBuiltinHome).Count(&builtIn).Error; err != nil || builtIn != 8 {
		t.Fatalf("built-in canvases = (%d, %v), want the home assistant and three apps of each team", builtIn, err)
	}
	// Within one team a title is still the owner's alone.
	another := &entity.UserCanvas{ID: "another-home", UserID: "user-1", TenantID: strPtr("team-9"), Title: strPtr(builtinHomeAgentTitle),
		Permission: string(entity.TenantPermissionTeam), CanvasCategory: entity.CanvasCategoryBuiltinHome}
	if err := db.Create(another).Error; err == nil {
		t.Fatal("a second canvas of the home assistant's title was written into one team")
	}
}
