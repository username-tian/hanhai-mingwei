// Package profile keeps the harness profiles of agentcore: the runtime
// behaviour a use-case asks of an agent, kept apart from the model the agent
// runs on.
//
// Usage:
//
//	// Register once at init time.
//	profile.RegisterHarness(&profile.HarnessProfile{
//	    Name:             "coding-agent",
//	    BaseSystemPrompt: &prompt,
//	    MaxIterations:    20,
//	    RecursionDepth:   5,
//	})
//
//	// Create an agent in one call, on a model the caller built.
//	agent, err := profile.NewAgent(ctx, &profile.AgentConfig{
//	    Model:              model,
//	    HarnessProfileName: "coding-agent",
//	    Tools:              []core.Tool{myTool},
//	})
//
// Config precedence (highest wins): user > HarnessProfile > defaults.
package profile

import (
	"context"
	"fmt"
	"sync"

	"hanhai-mingwei/internal/harness/core"
	"hanhai-mingwei/internal/harness/core/internal"
	"hanhai-mingwei/internal/harness/core/middlewares/subagent"
	"hanhai-mingwei/internal/harness/core/schema"
)

// HarnessProfile controls the agent's runtime behaviour for a specific use-case.
// The same model can be used with different harness profiles (coding, chat, research, …).
type HarnessProfile struct {
	// Name identifies the profile, e.g. "coding-agent", "research-agent".
	Name string

	// BaseSystemPrompt replaces the default system prompt entirely.
	// When nil, the system default is used.
	BaseSystemPrompt *string

	// SystemPromptSuffix is appended to the system prompt after BaseSystemPrompt.
	SystemPromptSuffix string

	// ToolDescriptionOverrides replaces the Description() of matching tools.
	// Key = tool name, value = new description.
	ToolDescriptionOverrides map[string]string

	// ExcludedToolNames removes matching tools from the agent's tool list.
	ExcludedToolNames []string

	// ExcludedMiddlewareNames removes matching middlewares from the agent's
	// middleware chain. Matching uses fmt.Sprintf("%T", mw) — include the
	// fully qualified type name, e.g. "*subagent.SubAgentMiddleware".
	ExcludedMiddlewareNames []string

	// ExtraMiddlewares are appended to the agent's middleware chain at the end.
	ExtraMiddlewares []core.ReActMiddleware

	// MaxIterations overrides the ReAct loop iteration limit. 0 = use default.
	MaxIterations int

	// RecursionDepth sets the sub-agent recursion depth limit.
	// 0 = unlimited (system default).
	RecursionDepth int
}

var harnesses sync.Map // map[string]*HarnessProfile

// RegisterHarness registers a harness profile. Panics on duplicate name.
func RegisterHarness(h *HarnessProfile) {
	if h == nil {
		panic("profile: RegisterHarness called with nil")
	}
	if h.Name == "" {
		panic("profile: HarnessProfile.Name is required")
	}
	if _, loaded := harnesses.LoadOrStore(h.Name, h); loaded {
		panic(fmt.Sprintf("profile: harness profile %q already registered", h.Name))
	}
}

// LookupHarness returns the registered harness profile, or nil if not found.
func LookupHarness(name string) *HarnessProfile {
	if v, ok := harnesses.Load(name); ok {
		return v.(*HarnessProfile)
	}
	return nil
}

// ClearHarnesses removes all registered harness profiles. Used in tests.
func ClearHarnesses() {
	harnesses = sync.Map{}
}

// AgentConfig combines the model, a harness profile and user overrides.
type AgentConfig struct {
	// Model is the agent's model, as the caller built it. A profile says
	// nothing of how a model is come by: in the main service a model is had
	// from the model gateway, and no provider or credential is named here.
	Model core.Model[*schema.Message]

	// HarnessProfileName selects a registered HarnessProfile.
	// Empty string means no harness profile.
	HarnessProfileName string

	// Instruction overrides the system prompt. When non-nil, it takes
	// precedence over both HarnessProfile.BaseSystemPrompt and the system default.
	Instruction *string

	// Tools available to the agent. When non-nil, replaces all previous tool lists.
	Tools []core.Tool

	// Middlewares to apply. Appended after HarnessProfile.ExtraMiddlewares.
	Middlewares []core.ReActMiddleware

	// MaxIterations overrides both HarnessProfile and system default.
	MaxIterations int

	// SubAgentSpecs declares sub-agents. The SubAgentMiddleware is automatically
	// created with recursion depth from the active HarnessProfile.
	SubAgentSpecs []subagent.SubAgentSpec
}

// NewAgent creates a ReActAgent from a declarative AgentConfig.
//
// Precedence (highest wins): user explicit > HarnessProfile > defaults.
func NewAgent(ctx context.Context, cfg *AgentConfig) (core.Agent, error) {
	if cfg == nil {
		return nil, fmt.Errorf("profile: AgentConfig is nil")
	}
	if cfg.Model == nil {
		return nil, fmt.Errorf("profile: AgentConfig.Model is required")
	}

	reactCfg := buildReactConfig(cfg)
	reactCfg.Model = cfg.Model

	harness := lookupHarness(cfg.HarnessProfileName)

	// Handle HarnessProfile's ExcludedToolNames.
	if harness != nil && len(harness.ExcludedToolNames) > 0 {
		excluded := makeMap(harness.ExcludedToolNames)
		filtered := make([]core.Tool, 0, len(reactCfg.Tools))
		for _, t := range reactCfg.Tools {
			if excluded[t.Name()] {
				continue
			}
			filtered = append(filtered, t)
		}
		reactCfg.Tools = filtered
	}

	// Apply tool description overrides (wrap matching tools).
	if harness != nil && len(harness.ToolDescriptionOverrides) > 0 {
		for i, t := range reactCfg.Tools {
			if newDesc, ok := harness.ToolDescriptionOverrides[t.Name()]; ok && newDesc != "" {
				reactCfg.Tools[i] = &descriptionOverrideTool{Tool: t, newDesc: newDesc}
			}
		}
	}

	// Handle SubAgentSpecs — create SubAgentMiddleware and init.
	if len(cfg.SubAgentSpecs) > 0 {
		subCfg := &subagent.Config{}
		if harness != nil && harness.RecursionDepth > 0 {
			subCfg.MaxDepth = harness.RecursionDepth
		}
		saMW := subagent.New(cfg.SubAgentSpecs, subCfg)
		reactCfg.Middlewares = append(reactCfg.Middlewares, saMW)
		saMW.Init(ctx, reactCfg)
	}

	return core.NewReActAgent(reactCfg), nil
}

// buildReactConfig applies the override chain for the non-model config fields.
func buildReactConfig(cfg *AgentConfig) *core.ReActConfig[*schema.Message] {
	// Start with system defaults.
	result := &core.ReActConfig[*schema.Message]{
		MaxIterations: 10,
		Instruction:   internal.DefaultSystemPrompt,
	}

	harness := lookupHarness(cfg.HarnessProfileName)

	// Layer 1: HarnessProfile.
	if harness != nil {
		if harness.MaxIterations > 0 {
			result.MaxIterations = harness.MaxIterations
		}
		if harness.BaseSystemPrompt != nil {
			result.Instruction = *harness.BaseSystemPrompt
		}
		result.Instruction += harness.SystemPromptSuffix

		// Extra middlewares (appended; ExcludedMiddlewareNames applied later).
		result.Middlewares = append(result.Middlewares, harness.ExtraMiddlewares...)
	}

	// Layer 2: User explicit config (highest priority).
	if cfg.Instruction != nil {
		result.Instruction = *cfg.Instruction
	}
	if cfg.Tools != nil {
		result.Tools = cfg.Tools
	}
	if cfg.MaxIterations > 0 {
		result.MaxIterations = cfg.MaxIterations
	}
	if cfg.Middlewares != nil {
		result.Middlewares = append(result.Middlewares, cfg.Middlewares...)
	}

	// Apply ExcludedMiddlewareNames from HarnessProfile.
	if harness != nil && len(harness.ExcludedMiddlewareNames) > 0 {
		result.Middlewares = filterMiddlewareByTypeName(result.Middlewares, harness.ExcludedMiddlewareNames)
	}

	return result
}

// Validate checks the AgentConfig for common errors and returns them all at once.
func Validate(cfg *AgentConfig) []error {
	var errs []error
	if cfg == nil {
		return []error{fmt.Errorf("profile: AgentConfig is nil")}
	}
	if cfg.Model == nil {
		errs = append(errs, fmt.Errorf("profile: AgentConfig.Model is required"))
	}
	if cfg.HarnessProfileName != "" && LookupHarness(cfg.HarnessProfileName) == nil {
		errs = append(errs, fmt.Errorf("profile: harness profile %q not found", cfg.HarnessProfileName))
	}
	return errs
}

func lookupHarness(name string) *HarnessProfile {
	if name == "" {
		return nil
	}
	return LookupHarness(name)
}

func makeMap(keys []string) map[string]bool {
	m := make(map[string]bool, len(keys))
	for _, k := range keys {
		m[k] = true
	}
	return m
}

// filterMiddlewareByTypeName removes middlewares whose fmt.Sprintf("%T") matches
// any name in the exclusion list.
func filterMiddlewareByTypeName(mws []core.ReActMiddleware, exclude []string) []core.ReActMiddleware {
	if len(exclude) == 0 {
		return mws
	}
	excluded := makeMap(exclude)
	filtered := make([]core.ReActMiddleware, 0, len(mws))
	for _, mw := range mws {
		if mw == nil {
			continue
		}
		typeName := fmt.Sprintf("%T", mw)
		if excluded[typeName] {
			continue
		}
		filtered = append(filtered, mw)
	}
	return filtered
}

// descriptionOverrideTool wraps a Tool to override its Description().
type descriptionOverrideTool struct {
	core.Tool
	newDesc string
}

func (t *descriptionOverrideTool) Description() string { return t.newDesc }
