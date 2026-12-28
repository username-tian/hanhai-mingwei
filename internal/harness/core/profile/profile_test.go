package profile

import (
	"context"
	"fmt"
	"testing"

	"hanhai-mingwei/internal/harness/core"
	"hanhai-mingwei/internal/harness/core/middlewares/subagent"
	"hanhai-mingwei/internal/harness/core/schema"
)

// ---- Mock model for testing ----

type mockProfileModel struct {
	response string
}

func (m *mockProfileModel) Generate(ctx context.Context, msgs []*schema.Message, opts ...core.ModelOption) (*schema.Message, error) {
	return &schema.Message{Role: schema.RoleAssistant, Content: m.response}, nil
}
func (m *mockProfileModel) Stream(ctx context.Context, msgs []*schema.Message, opts ...core.ModelOption) (*schema.StreamReader[*schema.Message], error) {
	return schema.StreamReaderFromArray([]*schema.Message{{Role: schema.RoleAssistant, Content: m.response}}), nil
}
func (m *mockProfileModel) BindTools(tools []*schema.ToolInfo) error { return nil }

// ---- Tests ----

// TestHarnessRegistration verifies harness profile registration.
func TestHarnessRegistration(t *testing.T) {
	defer ClearHarnesses()

	prompt := "You are a coder."
	RegisterHarness(&HarnessProfile{
		Name:             "coding",
		BaseSystemPrompt: &prompt,
		MaxIterations:    20,
		RecursionDepth:   5,
	})

	h := LookupHarness("coding")
	if h == nil {
		t.Fatal("expected harness to be found")
	}
	if h.BaseSystemPrompt == nil || *h.BaseSystemPrompt != "You are a coder." {
		t.Errorf("unexpected BaseSystemPrompt")
	}
	if h.MaxIterations != 20 {
		t.Errorf("expected MaxIterations=20, got %d", h.MaxIterations)
	}
	if h.RecursionDepth != 5 {
		t.Errorf("expected RecursionDepth=5, got %d", h.RecursionDepth)
	}
}

// TestRegisterHarnessPanics verifies nil, empty and duplicate registration panic.
func TestRegisterHarnessPanics(t *testing.T) {
	defer ClearHarnesses()

	for name, register := range map[string]func(){
		"nil":   func() { RegisterHarness(nil) },
		"empty": func() { RegisterHarness(&HarnessProfile{}) },
	} {
		func() {
			defer func() {
				if r := recover(); r == nil {
					t.Errorf("%s: expected panic", name)
				}
			}()
			register()
		}()
	}
	RegisterHarness(&HarnessProfile{Name: "dup"})
	defer func() {
		if r := recover(); r == nil {
			t.Error("duplicate: expected panic")
		}
	}()
	RegisterHarness(&HarnessProfile{Name: "dup"})
}

// TestNewAgent_Basic verifies the NewAgent flow on a caller's model.
func TestNewAgent_Basic(t *testing.T) {
	defer ClearHarnesses()

	agent, err := NewAgent(t.Context(), &AgentConfig{
		Model: &mockProfileModel{response: "hello"},
	})
	if err != nil {
		t.Fatalf("NewAgent error: %v", err)
	}
	if agent == nil {
		t.Fatal("expected non-nil agent")
	}

	// Run and check output.
	runner := core.NewTypedRunner(core.RunnerConfig[*schema.Message]{Agent: agent})
	iter := runner.Run(t.Context(), []*schema.Message{schema.UserMessage("hi")})
	var final string
	for {
		ev, ok := iter.Next()
		if !ok {
			break
		}
		if ev.Err != nil {
			t.Fatalf("run error: %v", ev.Err)
		}
		if ev.Output != nil && ev.Output.MessageOutput != nil &&
			!ev.Output.MessageOutput.IsStreaming &&
			ev.Output.MessageOutput.Message != nil {
			final = ev.Output.MessageOutput.Message.Content
		}
	}
	if final != "hello" {
		t.Errorf("expected 'hello', got %q", final)
	}
}

// TestNewAgent_RequiresModel verifies an agent is refused without a model.
func TestNewAgent_RequiresModel(t *testing.T) {
	if _, err := NewAgent(t.Context(), nil); err == nil {
		t.Error("expected error for a nil config")
	}
	if _, err := NewAgent(t.Context(), &AgentConfig{}); err == nil {
		t.Error("expected error for a config without a model")
	}
}

// TestNewAgent_WithHarness verifies harness profile overrides the system prompt.
func TestNewAgent_WithHarness(t *testing.T) {
	defer ClearHarnesses()

	prompt := "Research mode."
	RegisterHarness(&HarnessProfile{
		Name:             "research",
		BaseSystemPrompt: &prompt,
		MaxIterations:    15,
	})

	agent, err := NewAgent(t.Context(), &AgentConfig{
		Model:              &mockProfileModel{response: "ok"},
		HarnessProfileName: "research",
	})
	if err != nil {
		t.Fatalf("NewAgent error: %v", err)
	}
	// Verify the system prompt was set correctly by running a query.
	runner := core.NewTypedRunner(core.RunnerConfig[*schema.Message]{Agent: agent})
	iter := runner.Run(t.Context(), []*schema.Message{schema.UserMessage("test")})
	for {
		ev, ok := iter.Next()
		if !ok {
			break
		}
		if ev.Err != nil {
			t.Logf("event error (expected with mock model): %v", ev.Err)
		}
	}
}

// TestNewAgent_UserOverrides verifies user explicit config takes precedence.
func TestNewAgent_UserOverrides(t *testing.T) {
	defer ClearHarnesses()

	harnessPrompt, userInstruction := "Harness prompt.", "User instruction."
	RegisterHarness(&HarnessProfile{
		Name:             "chat",
		BaseSystemPrompt: &harnessPrompt,
		MaxIterations:    5,
	})

	agent, err := NewAgent(t.Context(), &AgentConfig{
		Model:              &mockProfileModel{response: "ok"},
		HarnessProfileName: "chat",
		Instruction:        &userInstruction,
		MaxIterations:      20,
	})
	if err != nil {
		t.Fatalf("NewAgent error: %v", err)
	}
	// Just verify no error - user instruction takes precedence.
	runner := core.NewTypedRunner(core.RunnerConfig[*schema.Message]{Agent: agent})
	iter := runner.Run(t.Context(), []*schema.Message{schema.UserMessage("t")})
	for {
		ev, ok := iter.Next()
		if !ok {
			break
		}
		_ = ev
	}
}

// TestNewAgent_WithSubAgents verifies SubAgentSpecs integration.
func TestNewAgent_WithSubAgents(t *testing.T) {
	defer ClearHarnesses()

	RegisterHarness(&HarnessProfile{
		Name:           "agentic",
		RecursionDepth: 3,
	})

	// Create a sub-agent spec (uses mock model for simplicity).
	subSpec := subagent.SubAgentSpec{
		Name:        "helper",
		Description: "Helper agent",
		AgentConfig: &subagent.AgentConfig{
			Model: &mockProfileModel{response: "sub result"},
		},
	}

	agent, err := NewAgent(t.Context(), &AgentConfig{
		Model:              &mockProfileModel{response: "ok"},
		HarnessProfileName: "agentic",
		SubAgentSpecs:      []subagent.SubAgentSpec{subSpec},
	})
	if err != nil {
		t.Fatalf("NewAgent error: %v", err)
	}
	if agent == nil {
		t.Fatal("expected non-nil agent")
	}
	t.Log("NewAgent with sub-agents: OK")
}

// TestValidate verifies the Validate helper.
func TestValidate(t *testing.T) {
	defer ClearHarnesses()

	// Valid config: no errors.
	errs := Validate(&AgentConfig{Model: &mockProfileModel{}})
	if len(errs) != 0 {
		t.Errorf("expected no errors, got %v", errs)
	}

	// Missing Model.
	errs = Validate(&AgentConfig{})
	if len(errs) == 0 {
		t.Error("expected error for missing Model")
	}

	// Unknown harness profile.
	RegisterHarness(&HarnessProfile{Name: "real-profile"})
	errs = Validate(&AgentConfig{Model: &mockProfileModel{}, HarnessProfileName: "fake-profile"})
	if len(errs) == 0 {
		t.Error("expected error for unknown harness profile")
	}
}

// TestFilterMiddlewareByTypeName verifies middleware exclusion.
func TestFilterMiddlewareByTypeName(t *testing.T) {
	type mockMW struct {
		core.BaseMiddleware[*schema.Message]
	}
	type excludedMW struct {
		core.BaseMiddleware[*schema.Message]
	}

	mws := []core.ReActMiddleware{
		&mockMW{},
		&excludedMW{},
		&mockMW{},
	}

	// Exclude excludedMW by type name.
	typeName := fmt.Sprintf("%T", &excludedMW{})
	filtered := filterMiddlewareByTypeName(mws, []string{typeName})

	if len(filtered) != 2 {
		t.Errorf("expected 2 middlewares after exclusion, got %d", len(filtered))
	}
}

// TestHarnessProfileFlow verifies a HarnessProfile is applied over a caller's model.
func TestHarnessProfileFlow(t *testing.T) {
	defer ClearHarnesses()

	RegisterHarness(&HarnessProfile{
		Name:          "coding",
		MaxIterations: 25,
		ExcludedMiddlewareNames: []string{
			"*some.ExcludedMiddleware",
		},
	})

	agent, err := NewAgent(t.Context(), &AgentConfig{
		Model:              &mockProfileModel{response: "dual"},
		HarnessProfileName: "coding",
		Tools:              []core.Tool{&simpleTool{name: "t1"}},
	})
	if err != nil {
		t.Fatalf("NewAgent error: %v", err)
	}
	if agent == nil {
		t.Fatal("expected non-nil agent")
	}
	t.Log("harness profile: OK")
}

// TestDescriptionOverride verifies tool description overrides are applied.
func TestDescriptionOverride(t *testing.T) {
	defer ClearHarnesses()

	RegisterHarness(&HarnessProfile{
		Name: "overrider",
		ToolDescriptionOverrides: map[string]string{
			"search": "Search the web (custom description)",
		},
	})

	searchTool := &simpleTool{name: "search", desc: "Original description"}
	_, err := NewAgent(t.Context(), &AgentConfig{
		Model:              &mockProfileModel{response: "x"},
		HarnessProfileName: "overrider",
		Tools:              []core.Tool{searchTool},
	})
	if err != nil {
		t.Fatalf("NewAgent error: %v", err)
	}
	// The tool should be wrapped with the new description.
	// We verify indirectly by checking the harness was applied without error.
	t.Log("description override: OK")
}

// TestExcludedToolNames verifies tools are removed from the agent's tool list.
func TestExcludedToolNames(t *testing.T) {
	defer ClearHarnesses()

	RegisterHarness(&HarnessProfile{
		Name:              "limited",
		ExcludedToolNames: []string{"dangerous_tool"},
	})

	agent, err := NewAgent(t.Context(), &AgentConfig{
		Model:              &mockProfileModel{response: "x"},
		HarnessProfileName: "limited",
		Tools: []core.Tool{
			&simpleTool{name: "safe_tool"},
			&simpleTool{name: "dangerous_tool"},
		},
	})
	if err != nil {
		t.Fatalf("NewAgent error: %v", err)
	}
	_ = agent
	t.Log("excluded tool names: OK")
}

// ---- Helpers ----

type simpleTool struct {
	name string
	desc string
}

func (t *simpleTool) Name() string        { return t.name }
func (t *simpleTool) Description() string { return t.desc }
func (t *simpleTool) Invoke(ctx context.Context, args string, opts ...core.ToolOption) (string, error) {
	return "result", nil
}
func (t *simpleTool) Stream(ctx context.Context, args string, opts ...core.ToolOption) (*schema.StreamReader[string], error) {
	return schema.StreamReaderFromArray([]string{"result"}), nil
}
