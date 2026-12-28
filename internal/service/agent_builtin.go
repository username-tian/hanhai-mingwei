package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/google/uuid"

	"gorm.io/gorm"

	"hanhai-mingwei/internal/agent/sandbox"
	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/gateway/client"
	"hanhai-mingwei/internal/modelconfig"
	"hanhai-mingwei/internal/permission"
)

const (
	builtinHomeAgentTitle       = "智能助手"
	builtinHomeAgentDescription = "系统内置的智能助手，可检索知识库、生成文档、执行代码并使用已连接的工具"
)

// builtinHomeAgentDSL is the stored DSL of the built-in home assistant:
// Begin -> Agent -> Message, the Agent carrying a single Retrieval tool whose
// kb_ids and dataset_ids stay empty until a chat request scopes them. llm_id is
// filled with the default chat model whenever the canvas is ensured.
const builtinHomeAgentDSL = `{
  "components": {
    "begin": {
      "downstream": ["Agent:StalePandasDream"],
      "upstream": [],
      "obj": {"component_name": "Begin", "params": {"sys_prompt": ""}}
    },
    "Agent:StalePandasDream": {
      "downstream": ["Message:BrownPugsStick"],
      "upstream": ["begin"],
      "obj": {
        "component_name": "Agent",
        "params": {
          "cite": true,
          "delay_after_error": 1,
          "description": "",
          "exception_comment": "",
          "exception_default_value": "",
          "exception_goto": [],
          "exception_method": null,
          "frequencyPenaltyEnabled": false,
          "frequency_penalty": 0.7,
          "llm_id": "",
          "maxTokensEnabled": false,
          "max_retries": 3,
          "max_rounds": 5,
          "max_tokens": 256,
          "mcp": [],
          "message_history_window_size": 12,
          "outputs": {"content": {"type": "string", "value": ""}},
          "presencePenaltyEnabled": false,
          "presence_penalty": 0.4,
          "prompts": [{"content": "The user query is {sys.query}", "role": "user"}],
          "sys_prompt": "你是内置智能助手，请使用与用户提问相同的语言回答，默认使用中文。\n\n- 可以调用知识库检索工具时，先检索用户选择的知识库，依据检索到的内容作答，并在句末以 [ID] 形式标注引用来源；不同内容分点作答，保持准确、简洁。\n- 检索结果与问题无关或未检索到相关内容时，先明确告知用户知识库中未找到相关内容，再基于自身知识谨慎作答，并说明该部分不是来自知识库。\n- 无法调用知识库检索工具时，以通用 AI 助手的身份直接、准确地回答用户问题。\n- 用户明确要求生成或导出文档（Word、PPT、PDF 等）时，必须真正调用 generate_document 工具换取下载附件：request 用用户的话写要求，把检索到的资料原文放进 content。没有调用工具就没有文件：禁止在回答里输出整份文档内容来代替文件，禁止编造下载链接，禁止在未调用工具时声称文件已生成。工具成功返回后，用一句话告知文件已生成，请用户点击回答中的附件卡片下载，把结果里的“仍存在的问题”和可点的修改建议告诉用户；用户对生成的文档提出修改意见时（包括只说“不好看”），调用 revise_document，feedback 原样传用户的话，并把工具说明的改动告诉用户。\n- 用户上传 Word/Excel 模板并要求填写时，只填模板中实际存在的字段：把字段 JSON 作为 content、output_format 设为 template、template_file 设为上传的文件名，调用 generate_document；工具返回后用一句话告知用户，不要在回答中输出 JSON。\n- 需要精确计算或数据处理时调用 code_exec，并依据执行结果作答。",
          "temperature": 0.1,
          "temperatureEnabled": true,
          "tools": [
            {
              "component_name": "Retrieval",
              "id": "Retrieval:WarmOwlsCough",
              "name": "Retrieval",
              "params": {
                "cross_languages": [],
                "dataset_ids": [],
                "description": "在用户选择的知识库中检索与问题相关的内容。",
                "empty_response": "",
                "kb_ids": [],
                "keywords_similarity_weight": 0.7,
                "outputs": {"formalized_content": {"type": "string", "value": ""}},
                "rerank_candidates_count": 64,
                "rerank_id": "",
                "retrieval_from": "dataset",
                "similarity_threshold": 0.2,
                "top_k": 1024,
                "top_n": 8,
                "use_kg": false
              }
            },
            {"component_name": "GenerateDocument", "params": {}},
            {"component_name": "ReviseDocument", "params": {}},
            {"component_name": "CodeExec", "params": {}}
          ],
          "topPEnabled": false,
          "top_p": 0.3,
          "user_prompt": "",
          "visual_files_var": ""
        }
      }
    },
    "Message:BrownPugsStick": {
      "downstream": [],
      "upstream": ["Agent:StalePandasDream"],
      "obj": {
        "component_name": "Message",
        "params": {"content": ["{Agent:StalePandasDream@content}"], "sys_prompt": ""}
      }
    }
  },
  "globals": {"sys.conversation_turns": 0, "sys.files": [], "sys.query": "", "sys.user_id": ""},
  "graph": {
    "edges": [
      {"id": "xy-edge__beginstart-Agent:StalePandasDreamend", "source": "begin", "sourceHandle": "start", "target": "Agent:StalePandasDream", "targetHandle": "end", "type": "default"},
      {"id": "xy-edge__Agent:StalePandasDreamstart-Message:BrownPugsStickend", "source": "Agent:StalePandasDream", "sourceHandle": "start", "target": "Message:BrownPugsStick", "targetHandle": "end", "type": "default"}
    ],
    "nodes": [
      {
        "data": {"form": {"enablePrologue": false, "mode": "conversational"}, "label": "Begin", "name": "begin"},
        "dragging": false,
        "id": "begin",
        "measured": {"height": 48, "width": 200},
        "position": {"x": 47.5, "y": 199.5},
        "selected": false,
        "sourcePosition": "left",
        "targetPosition": "right",
        "type": "beginNode"
      },
      {
        "data": {
          "form": {
            "cite": true,
            "delay_after_error": 1,
            "description": "",
            "exception_comment": "",
            "exception_default_value": "",
            "exception_goto": [],
            "exception_method": null,
            "frequencyPenaltyEnabled": false,
            "frequency_penalty": 0.7,
            "llm_id": "",
            "maxTokensEnabled": false,
            "max_retries": 3,
            "max_rounds": 5,
            "max_tokens": 256,
            "mcp": [],
            "message_history_window_size": 12,
            "outputs": {"content": {"type": "string", "value": ""}},
            "presencePenaltyEnabled": false,
            "presence_penalty": 0.4,
            "prompts": [{"content": "The user query is {sys.query}", "role": "user"}],
            "sys_prompt": "你是内置智能助手，请使用与用户提问相同的语言回答，默认使用中文。\n\n- 可以调用知识库检索工具时，先检索用户选择的知识库，依据检索到的内容作答，并在句末以 [ID] 形式标注引用来源；不同内容分点作答，保持准确、简洁。\n- 检索结果与问题无关或未检索到相关内容时，先明确告知用户知识库中未找到相关内容，再基于自身知识谨慎作答，并说明该部分不是来自知识库。\n- 无法调用知识库检索工具时，以通用 AI 助手的身份直接、准确地回答用户问题。\n- 用户明确要求生成或导出文档（Word、PPT、PDF 等）时，必须真正调用 generate_document 工具换取下载附件：request 用用户的话写要求，把检索到的资料原文放进 content。没有调用工具就没有文件：禁止在回答里输出整份文档内容来代替文件，禁止编造下载链接，禁止在未调用工具时声称文件已生成。工具成功返回后，用一句话告知文件已生成，请用户点击回答中的附件卡片下载，把结果里的“仍存在的问题”和可点的修改建议告诉用户；用户对生成的文档提出修改意见时（包括只说“不好看”），调用 revise_document，feedback 原样传用户的话，并把工具说明的改动告诉用户。\n- 用户上传 Word/Excel 模板并要求填写时，只填模板中实际存在的字段：把字段 JSON 作为 content、output_format 设为 template、template_file 设为上传的文件名，调用 generate_document；工具返回后用一句话告知用户，不要在回答中输出 JSON。\n- 需要精确计算或数据处理时调用 code_exec，并依据执行结果作答。",
            "temperature": 0.1,
            "temperatureEnabled": true,
            "tools": [
              {
                "component_name": "Retrieval",
                "id": "Retrieval:WarmOwlsCough",
                "name": "Retrieval",
                "params": {
                  "cross_languages": [],
                  "dataset_ids": [],
                  "description": "在用户选择的知识库中检索与问题相关的内容。",
                  "empty_response": "",
                  "kb_ids": [],
                  "keywords_similarity_weight": 0.7,
                  "outputs": {"formalized_content": {"type": "string", "value": ""}},
                  "rerank_candidates_count": 64,
                  "rerank_id": "",
                  "retrieval_from": "dataset",
                  "similarity_threshold": 0.2,
                  "top_k": 1024,
                  "top_n": 8,
                  "use_kg": false
                }
              },
              {"component_name": "GenerateDocument", "params": {}},
              {"component_name": "ReviseDocument", "params": {}},
              {"component_name": "CodeExec", "params": {}}
            ],
            "topPEnabled": false,
            "top_p": 0.3,
            "user_prompt": "",
            "visual_files_var": ""
          },
          "label": "Agent",
          "name": "智能助手"
        },
        "dragging": false,
        "id": "Agent:StalePandasDream",
        "measured": {"height": 436, "width": 434},
        "position": {"x": 343.5, "y": 192},
        "selected": false,
        "sourcePosition": "right",
        "targetPosition": "left",
        "type": "agentNode"
      },
      {
        "data": {"form": {"content": ["{Agent:StalePandasDream@content}"]}, "label": "Message", "name": "Message_0"},
        "dragging": false,
        "id": "Message:BrownPugsStick",
        "measured": {"height": 44, "width": 200},
        "position": {"x": 1100.5, "y": 265},
        "selected": false,
        "sourcePosition": "right",
        "targetPosition": "left",
        "type": "messageNode"
      }
    ]
  },
  "history": [],
  "messages": [],
  "path": [],
  "retrieval": []
}`

// ErrBuiltinAgentReadOnly rejects edits and deletion of built-in canvases.
var ErrBuiltinAgentReadOnly = errors.New("builtin agent is read-only")

// ErrBuiltinAgentNotAdmin rejects releasing a built-in canvas, or changing
// its release records, for someone who neither owns nor administers its team.
var ErrBuiltinAgentNotAdmin = errors.New("builtin agent is released by a team administrator")

// ErrBuiltinAgentDefinition rejects a release request that brings a
// definition of its own.
var ErrBuiltinAgentDefinition = errors.New("builtin agent releases its system definition")

// ErrBuiltinAppVersionActive rejects deleting the version a built-in app has
// active.
var ErrBuiltinAppVersionActive = errors.New("the active version of a built-in app cannot be deleted")

// builtinAgentReleaser reports whether the caller owns or administers the team
// of canvas, and so may change what the whole team shares.
func builtinAgentReleaser(ctx context.Context, canvas *entity.UserCanvas) (bool, error) {
	return permission.TeamAdmin(ctx, dao.DB, permission.UserIDFromContext(ctx), canvas.EffectiveTenantID())
}

// requireBuiltinAgentAdmin lets only an owner or admin of the canvas's team
// change what the whole team shares.
func requireBuiltinAgentAdmin(ctx context.Context, canvas *entity.UserCanvas) error {
	admin, err := builtinAgentReleaser(ctx, canvas)
	if err != nil {
		return fmt.Errorf("check builtin agent administrator: %w: %w", err, ErrAgentStorageError)
	}
	if !admin {
		return ErrBuiltinAgentNotAdmin
	}
	return nil
}

// builtinAppSpecOf returns the built-in app that canvasID names in tenantID,
// and whether it names one. The home assistant names none: it is not
// released.
func builtinAppSpecOf(canvasID, tenantID string) (builtinAgentSpec, bool) {
	for _, spec := range builtinAppSpecs() {
		if builtinAgentID(spec.key, tenantID) == canvasID {
			return spec, true
		}
	}
	return builtinAgentSpec{}, false
}

// builtinAgentRelease settles the release of a built-in canvas before
// PublishAgent records it. Only an owner or admin of the canvas's team may
// release, and what is released is the system definition: the canvas once
// ensureBuiltinAgent brought it back to that definition. A request that
// brings a definition of its own is refused, so nothing but the system's
// definition reaches the canvas the whole team shares. The request returned
// carries nothing; PublishAgent then releases the canvas like any other.
func (s *AgentService) builtinAgentRelease(ctx context.Context, canvas *entity.UserCanvas, req *PublishAgentRequest) (*entity.UserCanvas, *PublishAgentRequest, error) {
	if err := requireBuiltinAgentAdmin(ctx, canvas); err != nil {
		return nil, nil, err
	}
	if req != nil && (req.DSL != nil || req.Title != nil || req.Description != nil || req.Alias != nil) {
		return nil, nil, ErrBuiltinAgentDefinition
	}
	tenantID := canvas.EffectiveTenantID()
	spec, ok := builtinAppSpecOf(canvas.ID, tenantID)
	if !ok {
		return nil, nil, ErrBuiltinAgentReadOnly
	}
	teamCtx := permission.WithIdentity(ctx, permission.UserIDFromContext(ctx), tenantID)
	row, err := s.ensureBuiltinAgent(teamCtx, spec)
	if err != nil {
		return nil, nil, err
	}
	return row, nil, nil
}

// ErrBuiltinAppVersionNotReleased rejects making a snapshot the active one
// that the app did not release.
var ErrBuiltinAppVersionNotReleased = errors.New("a built-in app rolls back to a released snapshot only")

// rollbackBuiltinApp makes versionID the snapshot the team's built-in app has
// active. Only an owner or admin of the team may, and the snapshot must be one
// the app released. Nothing else changes: the snapshots stay as they are, the
// conversations that exist keep what they run, and the app keeps its grants.
func (s *AgentService) rollbackBuiltinApp(ctx context.Context, canvas *entity.UserCanvas, versionID string) (*entity.UserCanvasVersion, error) {
	if err := requireBuiltinAgentAdmin(ctx, canvas); err != nil {
		return nil, err
	}
	if _, ok := builtinAppSpecOf(canvas.ID, canvas.EffectiveTenantID()); !ok {
		return nil, ErrBuiltinAgentReadOnly
	}
	var version *entity.UserCanvasVersion
	err := dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// The canvas row is locked first, as a release and a deletion lock it,
		// so each of them sees the others whole.
		active, err := s.canvasDAO.ActiveVersionIDTx(ctx, tx, canvas.ID)
		if err != nil {
			return err
		}
		stored, err := s.versionDAO.GetByID(ctx, tx, versionID)
		if err != nil {
			return err
		}
		if stored.UserCanvasID != canvas.ID {
			return dao.ErrUserCanvasVersionNotFound
		}
		if !stored.Release {
			return ErrBuiltinAppVersionNotReleased
		}
		version = stored
		if active != nil && *active == versionID {
			return nil
		}
		if _, err := s.canvasDAO.UpdateFieldsTx(tx, canvas.ID, map[string]interface{}{"active_version_id": versionID}); err != nil {
			return fmt.Errorf("rollback builtin app %s: %w: %w", canvas.ID, err, ErrAgentStorageError)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return version, nil
}

// builtinHomeAgentKey names the home assistant among the built-in canvases.
const builtinHomeAgentKey = "home"

// builtinHomeAgentID derives the deterministic canvas id of a tenant's
// built-in home assistant.
func builtinHomeAgentID(tenantID string) string {
	return builtinAgentID(builtinHomeAgentKey, tenantID)
}

// builtinAgentID derives the deterministic canvas id of a tenant's built-in
// canvas key. Dashes are dropped so the id fits the 32-char user_canvas.id
// column like every other canvas id.
func builtinAgentID(key, tenantID string) string {
	return strings.ReplaceAll(uuid.NewSHA1(uuid.NameSpaceOID, []byte("builtin_"+key+":"+tenantID)).String(), "-", "")
}

type agentKbIDsCtxKey struct{}

// WithAgentKbIDs records the knowledge bases a chat request scopes the
// built-in home assistant's Retrieval tool to.
func WithAgentKbIDs(ctx context.Context, kbIDs []string) context.Context {
	return context.WithValue(ctx, agentKbIDsCtxKey{}, kbIDs)
}

// AgentKbIDsFromContext returns the knowledge bases selected by the chat
// request, or nil when the request selected none.
func AgentKbIDsFromContext(ctx context.Context) []string {
	ids, _ := ctx.Value(agentKbIDsCtxKey{}).([]string)
	return ids
}

type agentLlmIDCtxKey struct{}

// WithAgentLlmID records the chat model a request selects for the built-in
// home assistant, overriding the canvas default for that run only.
func WithAgentLlmID(ctx context.Context, llmID string) context.Context {
	return context.WithValue(ctx, agentLlmIDCtxKey{}, llmID)
}

// AgentLlmIDFromContext returns the model selected by the chat request, or
// "" when the request left the canvas default in place.
func AgentLlmIDFromContext(ctx context.Context) string {
	llmID, _ := ctx.Value(agentLlmIDCtxKey{}).(string)
	return llmID
}

// applyBuiltinHomeKbScope returns a copy of the built-in home assistant DSL
// scoped to kbIDs: with a selection the Retrieval tool searches only those
// knowledge bases and the model is told to search before it answers, without
// one the Retrieval tool is removed so the Agent chats directly. The
// components and graph blocks each carry the Agent params, so both are
// patched to keep the canvas consistent.
func applyBuiltinHomeKbScope(dsl map[string]any, kbIDs []string) map[string]any {
	scoped := common.DeepCopyMap(dsl)
	ids := make([]any, 0, len(kbIDs))
	for _, id := range kbIDs {
		ids = append(ids, id)
	}
	for _, params := range builtinHomeAgentParams(scoped) {
		tools, _ := params["tools"].([]any)
		kept := make([]any, 0, len(tools))
		for _, tool := range tools {
			toolDef, _ := tool.(map[string]any)
			if toolDef["component_name"] != "Retrieval" {
				kept = append(kept, tool)
				continue
			}
			if len(ids) == 0 {
				continue
			}
			toolParams, _ := toolDef["params"].(map[string]any)
			if toolParams == nil {
				toolParams = map[string]any{}
				toolDef["params"] = toolParams
			}
			toolParams["kb_ids"] = ids
			toolParams["dataset_ids"] = ids
			kept = append(kept, toolDef)
		}
		params["tools"] = kept
		if len(ids) > 0 {
			askForRetrieval(params, kept)
		}
	}
	return scoped
}

// builtinHomeRetrievalToolName is what the Retrieval tool is called by where
// the DSL names it no other way: the name a model calls.
const builtinHomeRetrievalToolName = "search_my_dateset"

// builtinHomeRetrievalRule tells the model what it is not left to infer: that
// knowledge bases are selected in this conversation, and which tool searches
// them. A small local model that is not told skips the search, says the
// knowledge base has nothing and answers from its own imagination, as surely
// as if it were a rule of the company. Telling it is also all that can be
// done for it: the server the model runs on ignores a forced choice of tool,
// and a clearer description of the tool alone changes nothing.
func builtinHomeRetrievalRule(tool string) string {
	return "\n- 本次对话已选择知识库：回答任何问题之前，必须先调用知识库检索工具 " + tool + "（query 填用户问题里的关键词），不得跳过；只有检索结果为空或与问题无关时，才可以说知识库中没有找到。"
}

// builtinHomeRetrievalAsk stands before the question, which a model reads
// last and follows first.
func builtinHomeRetrievalAsk(tool string) string {
	return "用户已在知识库中选中资料。请先调用 " + tool + " 检索下面的问题，再依据检索结果作答。\n\n"
}

// askForRetrieval writes into an Agent's prompts that it searches the
// selected knowledge bases, calling the Retrieval tool by the name it is
// called by.
func askForRetrieval(params map[string]any, tools []any) {
	tool := builtinHomeRetrievalToolName
	for _, item := range tools {
		def, _ := item.(map[string]any)
		if def["component_name"] != "Retrieval" {
			continue
		}
		toolParams, _ := def["params"].(map[string]any)
		if name, _ := toolParams["function_name"].(string); strings.TrimSpace(name) != "" {
			tool = strings.TrimSpace(name)
		}
	}
	if prompt, _ := params["sys_prompt"].(string); !strings.Contains(prompt, "知识库检索工具 "+tool+"（") {
		params["sys_prompt"] = prompt + builtinHomeRetrievalRule(tool)
	}
	prompts, _ := params["prompts"].([]any)
	for _, item := range prompts {
		message, _ := item.(map[string]any)
		role, _ := message["role"].(string)
		if !strings.EqualFold(strings.TrimSpace(role), "user") {
			continue
		}
		if content, _ := message["content"].(string); !strings.Contains(content, "请先调用 "+tool+" ") {
			message["content"] = builtinHomeRetrievalAsk(tool) + content
		}
	}
}

// builtinHomeRunConfig is the per-run configuration of the built-in home
// assistant: the model chosen on the page, the MCP servers of the tenant and
// whether a code-execution sandbox is available.
type builtinHomeRunConfig struct {
	LlmID             string
	MCPSelections     []map[string]any
	SandboxConfigured bool
}

// applyBuiltinHomeRunConfig returns a copy of the built-in home assistant DSL
// carrying cfg: the selected model replaces the canvas default, the Agent
// binds every selected MCP server, and without a sandbox the CodeExec tool is
// removed so the model never plans a call that cannot run. The components and
// graph blocks each carry the Agent params, so both are patched.
func applyBuiltinHomeRunConfig(dsl map[string]any, cfg builtinHomeRunConfig) map[string]any {
	patched := common.DeepCopyMap(dsl)
	mcp := make([]any, 0, len(cfg.MCPSelections))
	for _, selection := range cfg.MCPSelections {
		mcp = append(mcp, selection)
	}
	for _, params := range builtinHomeAgentParams(patched) {
		if cfg.LlmID != "" {
			params["llm_id"] = cfg.LlmID
		}
		params["mcp"] = mcp
		if cfg.SandboxConfigured {
			continue
		}
		tools, _ := params["tools"].([]any)
		kept := make([]any, 0, len(tools))
		for _, tool := range tools {
			if toolDef, _ := tool.(map[string]any); toolDef["component_name"] == "CodeExec" {
				continue
			}
			kept = append(kept, tool)
		}
		params["tools"] = kept
	}
	return patched
}

// builtinSandboxConfigured reports whether a code-execution sandbox is
// usable. When nothing is configured yet the settings are reloaded under a
// short deadline: an unreachable sandbox must not add its health check to
// every chat turn, and the next turn retries the load.
func builtinSandboxConfigured(ctx context.Context) bool {
	manager := sandbox.DefaultManager()
	if manager.IsConfigured() {
		return true
	}
	loadCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := manager.LoadFromSettings(loadCtx); err != nil {
		return false
	}
	return manager.IsConfigured()
}

// tenantMCPSelections returns one Agent `mcp` selection for every MCP server
// the current user may use. Only servers that expose tools are returned.
func tenantMCPSelections(ctx context.Context, tenantID string) ([]map[string]any, error) {
	var selections []map[string]any
	for page := 1; ; page++ {
		list, _, err := NewMCPService().ListMCPServers(ctx, tenantID, "", nil, "", page, 100, "id", false)
		if err != nil {
			return nil, fmt.Errorf("list tenant MCP servers: %w", err)
		}
		for _, server := range list.MCPServers {
			tools, _ := server.Variables["tools"].(map[string]any)
			if len(tools) == 0 {
				continue
			}
			selections = append(selections, map[string]any{
				"mcp_id": server.ID,
				"tools":  tools,
			})
		}
		if len(list.MCPServers) < 100 {
			return selections, nil
		}
	}
}

// builtinHomeAgentParams returns the params of every Agent node in the
// components and graph blocks of dsl.
func builtinHomeAgentParams(dsl map[string]any) []map[string]any {
	var params []map[string]any
	if components, ok := dsl["components"].(map[string]any); ok {
		for _, raw := range components {
			obj, _ := raw.(map[string]any)["obj"].(map[string]any)
			if obj["component_name"] != "Agent" {
				continue
			}
			if p, ok := obj["params"].(map[string]any); ok {
				params = append(params, p)
			}
		}
	}
	if graph, ok := dsl["graph"].(map[string]any); ok {
		nodes, _ := graph["nodes"].([]any)
		for _, raw := range nodes {
			node, _ := raw.(map[string]any)
			if node["type"] != "agentNode" {
				continue
			}
			data, _ := node["data"].(map[string]any)
			if form, ok := data["form"].(map[string]any); ok {
				params = append(params, form)
			}
		}
	}
	return params
}

// parseBuiltinHomeAgentDSL decodes the built-in DSL definition.
func parseBuiltinHomeAgentDSL() entity.JSONMap {
	var dsl entity.JSONMap
	if err := json.Unmarshal([]byte(builtinHomeAgentDSL), &dsl); err != nil {
		panic(fmt.Sprintf("decode builtin home agent dsl: %v", err))
	}
	return dsl
}

// builtinAgentSpec is one canvas the system ships: what it is called and the
// DSL it is restored to.
type builtinAgentSpec struct {
	key         string
	title       string
	description string
	dsl         entity.JSONMap
}

// builtinAgentDrift lists the columns of row that no longer match the
// built-in title, description, and DSL.
func builtinAgentDrift(row *entity.UserCanvas, spec builtinAgentSpec) map[string]any {
	fields := make(map[string]any)
	if row.Title == nil || *row.Title != spec.title {
		fields["title"] = spec.title
	}
	if row.Description == nil || *row.Description != spec.description {
		fields["description"] = spec.description
	}
	if !reflect.DeepEqual(row.DSL, spec.dsl) {
		fields["dsl"] = spec.dsl
	}
	return fields
}

// builtinHomeAgentSpec is the home assistant, the general-purpose one.
func builtinHomeAgentSpec() builtinAgentSpec {
	return builtinAgentSpec{
		key:         builtinHomeAgentKey,
		title:       builtinHomeAgentTitle,
		description: builtinHomeAgentDescription,
		dsl:         parseBuiltinHomeAgentDSL(),
	}
}

// builtinApp is a built-in canvas with one job. It is wired like the home
// assistant (Begin -> Agent -> Message) and differs in its prompt, its name,
// and the tools it is given.
type builtinApp struct {
	key         string
	title       string
	description string
	sysPrompt   string
	tools       []string
}

var builtinApps = []builtinApp{
	{
		key:         "policy_qa",
		title:       "制度问答",
		description: "依据所选知识库中的制度原文回答，每个结论都标注出处；没有依据时明确说明",
		sysPrompt: "你是企业制度问答助手，请使用与用户提问相同的语言回答，默认使用中文。\n\n" +
			"- 回答前先检索用户选择的知识库中的制度原文，只依据检索到的内容作答，并在句末以 [ID] 形式标注引用来源。\n" +
			"- 涉及适用范围、审批权限、时限、金额等要点时逐条列出，并注明出自哪份制度、哪一条。\n" +
			"- 多份制度对同一事项规定不一致时，分别说明各制度的规定，提示用户向制度归口部门确认，不要自行取舍。\n" +
			"- 未选择知识库、未检索到相关内容或问题超出制度范围时，明确告知知识库中没有找到相关制度依据，不要凭印象编造制度条款。",
		tools: []string{"Retrieval"},
	},
	{
		key:         "material_summary",
		title:       "资料总结",
		description: "对所选知识库中的资料提炼要点、结论和待办，可整理成文档",
		sysPrompt: "你是资料总结助手，请使用与用户提问相同的语言回答，默认使用中文。\n\n" +
			"- 先检索用户选择的知识库，围绕用户关心的主题归纳资料要点，分点作答，并在句末以 [ID] 形式标注每点出自哪份资料。\n" +
			"- 总结包含：核心结论、关键数据或要求、待办事项与责任方（资料中写明时）、资料之间不一致或缺失的信息。\n" +
			"- 只使用检索到的内容，不补充资料中没有的事实；资料不足时说明还缺哪些材料。\n" +
			"- 用户明确要求整理成文档时，才调用 generate_document 工具：request 用用户的话写要求，把检索到的资料原文放进 content；只是提问或要要点时直接作答，不要主动生成文件。工具返回后，把结果里的“仍存在的问题”和可点的修改建议告诉用户。\n" +
			"- 用户对生成的文档提出修改意见时，调用 revise_document，feedback 原样传用户的话，并把工具说明的改动告诉用户。\n" +
			"- 需要精确计算或数据处理时调用 code_exec，并依据执行结果作答。\n" +
			"- 未选择知识库时，请用户先选择要总结的知识库。",
		tools: []string{"Retrieval", "GenerateDocument", "ReviseDocument", "CodeExec"},
	},
	{
		key:         "report_drafting",
		title:       "报告起草",
		description: "依据所选知识库中的资料起草报告，可按意见修改并导出 Word、PPT、PDF",
		sysPrompt: "你是报告起草助手，请使用与用户提问相同的语言回答，默认使用中文。\n\n" +
			"- 起草前先检索用户选择的知识库，报告中的事实和数据只能来自检索到的内容，并在句末以 [ID] 形式标注来源。\n" +
			"- 动笔前先用一两句话确认报告的类型、读者和用途；用户没有说明时按常见结构起草（背景、主要内容、结论与建议、附件），并在开头列出所用的资料。\n" +
			"- 用户要求起草报告时，调用 generate_document 工具：request 写清报告类型、读者、用途和结构，把检索到的资料原文放进 content；不要只在回答里粘贴报告正文。用户只是提问或讨论时直接作答，不要主动生成文件。工具返回后，把结果里的“仍存在的问题”和可点的修改建议告诉用户。\n" +
			"- 用户对报告提出修改意见时（包括只说“不好看”），调用 revise_document，feedback 原样传用户的话，并把工具说明的改动告诉用户。\n" +
			"- 用户上传 Word/Excel 模板并要求按模板起草时，只填模板中实际存在的字段：把字段 JSON 作为 content、output_format 设为 template、template_file 设为上传的文件名，调用 generate_document。\n" +
			"- 需要精确计算时调用 code_exec，并依据执行结果写入报告。\n" +
			"- 未选择知识库时，请用户先选择报告要依据的知识库。",
		tools: []string{"Retrieval", "GenerateDocument", "ReviseDocument", "CodeExec"},
	},
}

// builtinAppDSL is the home assistant DSL carrying the app's prompt, tools,
// and name. The components and graph blocks each carry the Agent params, so
// both are patched to keep the canvas consistent.
func builtinAppDSL(app builtinApp, home entity.JSONMap) entity.JSONMap {
	dsl := common.DeepCopyMap(home)
	wanted := make(map[string]bool, len(app.tools))
	for _, name := range app.tools {
		wanted[name] = true
	}
	graph, _ := dsl["graph"].(map[string]any)
	nodes, _ := graph["nodes"].([]any)
	for _, raw := range nodes {
		node, _ := raw.(map[string]any)
		if node["type"] != "agentNode" {
			continue
		}
		data, _ := node["data"].(map[string]any)
		data["name"] = app.title
	}
	for _, params := range builtinHomeAgentParams(dsl) {
		params["sys_prompt"] = app.sysPrompt
		tools, _ := params["tools"].([]any)
		kept := make([]any, 0, len(tools))
		for _, tool := range tools {
			if toolDef, _ := tool.(map[string]any); wanted[fmt.Sprint(toolDef["component_name"])] {
				kept = append(kept, tool)
			}
		}
		params["tools"] = kept
	}
	return dsl
}

// builtinAppSpecs are the built-in apps, in the order they are shown.
func builtinAppSpecs() []builtinAgentSpec {
	home := parseBuiltinHomeAgentDSL()
	specs := make([]builtinAgentSpec, 0, len(builtinApps))
	for _, app := range builtinApps {
		specs = append(specs, builtinAgentSpec{
			key:         app.key,
			title:       app.title,
			description: app.description,
			dsl:         builtinAppDSL(app, home),
		})
	}
	return specs
}

// teamModelContext is ctx as the team's own configuration is read: the team
// stays and the user goes, so a default model resolved with it is the team's
// and never the user's own.
func teamModelContext(ctx context.Context, tenantID string) context.Context {
	return permission.WithIdentity(ctx, "", tenantID)
}

// builtinTeamModel is the team's own default chat model, or "" when the team
// has none.
func builtinTeamModel(ctx context.Context, tenantID string) string {
	ref, err := client.NewFactory().DefaultModelRefPreservingGroup(teamModelContext(ctx, tenantID), entity.ModelTypeChat)
	if err != nil {
		return ""
	}
	return ref
}

// HomeModel is request-scoped. Do not persist a member's selection in
// the shared canvas or include provider configuration in this response.
type HomeModel struct {
	State     string `json:"state"`
	Reference string `json:"reference,omitempty"`
	Source    string `json:"source,omitempty"`
}

func homeCaller(ctx context.Context, row *entity.UserCanvas) (modelconfig.Caller, bool) {
	if row == nil || row.CanvasCategory != entity.CanvasCategoryBuiltinHome {
		return modelconfig.Caller{}, false
	}
	caller := modelconfig.Caller{UserID: permission.UserIDFromContext(ctx), TenantID: permission.TenantIDFromContext(ctx)}
	return caller, caller.UserID != "" && caller.TenantID != "" && caller.TenantID == row.EffectiveTenantID() && row.ID == builtinHomeAgentID(caller.TenantID)
}

// CurrentHomeModel is only attached to authenticated home assistant details.
func CurrentHomeModel(ctx context.Context, row *entity.UserCanvas) *HomeModel {
	caller, ok := homeCaller(ctx, row)
	if !ok || dao.DB == nil {
		return nil
	}
	scope, err := modelconfig.ChatDefaultScope(ctx, dao.DB, caller)
	if errors.Is(err, modelconfig.ErrNoDefaultModel) {
		return &HomeModel{State: "missing"}
	}
	if err != nil {
		return &HomeModel{State: "unavailable"}
	}
	ref, err := client.NewFactory().DefaultModelRefPreservingGroup(ctx, entity.ModelTypeChat)
	if err != nil || strings.TrimSpace(ref) == "" {
		return &HomeModel{State: "unavailable"}
	}
	return &HomeModel{State: "configured", Reference: ref, Source: scope}
}

// bindLegacyRelease pins the last release once. A concurrent publication or
// rollback wins if it set the pointer before the lock was acquired.
func (s *AgentService) bindLegacyRelease(ctx context.Context, canvasID string) (*string, error) {
	latest, err := s.versionDAO.LastCreatedRelease(ctx, dao.DB, canvasID)
	if err != nil || latest == nil {
		return nil, err
	}
	var active *string
	err = dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		current, err := s.canvasDAO.ActiveVersionIDTx(ctx, tx, canvasID)
		if err != nil || current != nil {
			active = current
			return err
		}
		release, err := s.versionDAO.LastCreatedRelease(ctx, tx, canvasID)
		if err != nil || release == nil {
			return err
		}
		active = &release.ID
		_, err = s.canvasDAO.UpdateFieldsTx(tx, canvasID, map[string]any{"active_version_id": release.ID})
		return err
	})
	return active, err
}

// builtinAppActiveVersion returns the snapshot a new conversation on the
// built-in app canvas runs: the version the team has active. It is nil for an
// app that was never released, for the home assistant, and for every other
// canvas.
func (s *AgentService) builtinAppActiveVersion(ctx context.Context, canvas *entity.UserCanvas) (*entity.UserCanvasVersion, error) {
	if canvas.CanvasCategory != entity.CanvasCategoryBuiltinHome {
		return nil, nil
	}
	if _, ok := builtinAppSpecOf(canvas.ID, canvas.EffectiveTenantID()); !ok {
		return nil, nil
	}
	if canvas.ActiveVersionID == nil {
		active, err := s.bindLegacyRelease(ctx, canvas.ID)
		if err != nil {
			return nil, fmt.Errorf("bind legacy release of %q: %w: %w", canvas.ID, err, ErrAgentStorageError)
		}
		if active == nil {
			return nil, nil
		}
		canvas.ActiveVersionID = active
	}
	version, err := s.versionDAO.GetByID(ctx, dao.DB, *canvas.ActiveVersionID)
	if err != nil {
		if errors.Is(err, dao.ErrUserCanvasVersionNotFound) {
			return nil, fmt.Errorf("load the active version %q of canvas %q: %w", *canvas.ActiveVersionID, canvas.ID, err)
		}
		return nil, fmt.Errorf("load the active version of canvas %q: %w: %w", canvas.ID, err, ErrAgentStorageError)
	}
	if version.UserCanvasID != canvas.ID {
		return nil, fmt.Errorf("the active version %q does not belong to canvas %q: %w", version.ID, canvas.ID, dao.ErrUserCanvasVersionNotFound)
	}
	if !version.Release {
		return nil, ErrBuiltinAppVersionNotReleased
	}
	return version, nil
}

// builtinAppVersionDSL is a snapshot of a built-in app as a run executes it.
// The definition is the released one. The chat model is the team's current
// default: which models a team uses is the team's setting, not something a
// release pins, so a snapshot never brings back a model the team dropped.
func (s *AgentService) builtinAppVersionDSL(ctx context.Context, canvas *entity.UserCanvas, version *entity.UserCanvasVersion) map[string]any {
	dsl := common.DeepCopyMap(normalisedDSLForRun(version))
	llmID := builtinTeamModel(ctx, canvas.EffectiveTenantID())
	for _, params := range builtinHomeAgentParams(dsl) {
		params["llm_id"] = llmID
	}
	return dsl
}

// ensureBuiltinAgent returns the tenant's built-in canvas that spec names,
// creating it on first use and restoring its title, description, or DSL when
// they drifted from the built-in definition.
func (s *AgentService) ensureBuiltinAgent(ctx context.Context, spec builtinAgentSpec) (*entity.UserCanvas, error) {
	tenantID, err := requireCurrentTenantID(ctx)
	if err != nil {
		return nil, err
	}
	dsl := spec.dsl
	// The canvas is the team's, so the model written into it is the team's own
	// default. A member's personal default is applied to that member's run
	// alone (see applyBuiltinHomeRunConfig) and never reaches the shared canvas.
	llmID := builtinTeamModel(ctx, tenantID)
	for _, params := range builtinHomeAgentParams(dsl) {
		params["llm_id"] = llmID
	}

	id := builtinAgentID(spec.key, tenantID)
	row, err := s.canvasDAO.GetByID(ctx, dao.DB, id)
	switch {
	case err == nil:
	case errors.Is(err, dao.ErrUserCanvasNotFound):
		owner, ownerErr := s.userTenantDAO.GetOwnerByTenantID(ctx, dao.DB, tenantID)
		if ownerErr != nil {
			return nil, fmt.Errorf("resolve builtin %s agent owner: %w: %w", spec.key, ownerErr, ErrAgentStorageError)
		}
		row = &entity.UserCanvas{
			ID:             id,
			UserID:         owner.UserID,
			TenantID:       &tenantID,
			Title:          strPtr(spec.title),
			Description:    strPtr(spec.description),
			Permission:     string(entity.TenantPermissionTeam),
			CanvasCategory: entity.CanvasCategoryBuiltinHome,
			DSL:            dsl,
		}
		if createErr := s.canvasDAO.Create(ctx, dao.DB, row); createErr != nil {
			if !dao.IsDuplicateKeyErr(createErr) {
				return nil, fmt.Errorf("create builtin %s agent: %w: %w", spec.key, createErr, ErrAgentStorageError)
			}
			// A concurrent first request won the insert: load its row and repair below.
			if row, err = s.canvasDAO.GetByID(ctx, dao.DB, id); err != nil {
				if errors.Is(err, dao.ErrUserCanvasNotFound) {
					// Nothing holds this id: the duplicate key is another canvas of
					// the owner's, which a unique index makes clash with this one. It
					// is the store's refusal to report, not a canvas the caller may
					// not open.
					return nil, fmt.Errorf("builtin %s agent of team %s was refused by a unique index on user_canvas: %w", spec.key, tenantID, ErrAgentStorageError)
				}
				return nil, fmt.Errorf("reload builtin %s agent: %w: %w", spec.key, err, ErrAgentStorageError)
			}
		}
	default:
		return nil, fmt.Errorf("load builtin %s agent: %w: %w", spec.key, err, ErrAgentStorageError)
	}

	if fields := builtinAgentDrift(row, spec); len(fields) > 0 {
		if _, err := s.canvasDAO.UpdateFields(ctx, dao.DB, id, fields); err != nil {
			return nil, fmt.Errorf("repair builtin %s agent: %w: %w", spec.key, err, ErrAgentStorageError)
		}
		row.Title, row.Description, row.DSL = strPtr(spec.title), strPtr(spec.description), dsl
	}
	access, err := permission.NewDatabaseChecker(dao.DB).ResolveAccess(ctx, permission.ResourceRef{Kind: permission.ResourceKindCanvas, ID: id})
	if err != nil {
		return nil, err
	}
	row.OperatorPermission = access.PermissionMask
	return row, nil
}

// EnsureBuiltinHomeAgent returns the tenant's built-in home assistant canvas,
// creating it on first use and restoring its title, description, or DSL when
// they drifted from the built-in definition.
func (s *AgentService) EnsureBuiltinHomeAgent(ctx context.Context) (*entity.UserCanvas, error) {
	return s.ensureBuiltinAgent(ctx, builtinHomeAgentSpec())
}

// EnsureBuiltinApps returns the tenant's built-in apps, in the order they are
// shown, creating each on first use.
func (s *AgentService) EnsureBuiltinApps(ctx context.Context) ([]*entity.UserCanvas, error) {
	specs := builtinAppSpecs()
	rows := make([]*entity.UserCanvas, 0, len(specs))
	for _, spec := range specs {
		row, err := s.ensureBuiltinAgent(ctx, spec)
		if err != nil {
			return nil, err
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// BuiltinAppAccess is what the team's app catalog reports about one built-in
// app: who may use it, when its current version was published, and whether
// the caller may release it.
type BuiltinAppAccess struct {
	Permission  string
	ReleaseTime *int64
	CanRelease  bool
}

// BuiltinAppAccesses resolves the grant and version facts of apps, in their
// order, the way the agent list resolves them for every other team agent.
func (s *AgentService) BuiltinAppAccesses(ctx context.Context, apps []*entity.UserCanvas) ([]BuiltinAppAccess, error) {
	items := make([]*AgentItem, 0, len(apps))
	for _, app := range apps {
		items = append(items, &AgentItem{ID: app.ID, Permission: app.Permission})
	}
	if err := applyCanvasAudience(ctx, items); err != nil {
		return nil, fmt.Errorf("load builtin app publications: %w: %w", err, ErrAgentStorageError)
	}
	// The apps all belong to the caller's team, so whether the caller may
	// release them is settled once, by the rule PublishAgent holds the
	// caller to.
	releaser := false
	if len(apps) > 0 {
		admin, err := builtinAgentReleaser(ctx, apps[0])
		if err != nil {
			return nil, fmt.Errorf("load builtin app releaser: %w: %w", err, ErrAgentStorageError)
		}
		releaser = admin
	}
	accesses := make([]BuiltinAppAccess, 0, len(items))
	for i, item := range items {
		active, err := s.builtinAppActiveVersion(ctx, apps[i])
		if err != nil {
			return nil, err
		}
		if active != nil {
			item.ReleaseTime = active.CreateTime
		}
		accesses = append(accesses, BuiltinAppAccess{Permission: item.Permission, ReleaseTime: item.ReleaseTime, CanRelease: releaser})
	}
	return accesses, nil
}
