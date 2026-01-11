package planning

import (
	"testing"

	"github.com/hlfshell/gotonomy/model"
	"github.com/hlfshell/gotonomy/tool"
)

func TestNewPlanningAgent_Minimal(t *testing.T) {
	// Minimal setup: just model (no tools required)
	mockModel := &plannerMockModel{
		complete: func(ctx *tool.Context, req model.CompletionRequest) (model.CompletionResponse, error) {
			return model.CompletionResponse{Text: "ok"}, nil
		},
	}

	agent, err := NewPlanningAgent(mockModel)
	if err != nil {
		t.Fatalf("expected success, got err: %v", err)
	}
	if agent == nil {
		t.Fatalf("expected agent")
	}
	if agent.Executor == nil {
		t.Fatalf("expected executor")
	}
	if agent.Planner == nil {
		t.Fatalf("expected planner")
	}
	if agent.Judge == nil {
		t.Fatalf("expected judge")
	}
	// Check executor tools via type assertion
	if pe, ok := agent.Executor.(*PlanExecutor); ok {
		if pe.Tools == nil || len(pe.Tools) != 0 {
			t.Fatalf("expected empty tools map, got %d tools", len(pe.Tools))
		}
	}
}

func TestNewPlanningAgent_WithOptions(t *testing.T) {
	mockModel := &plannerMockModel{
		complete: func(ctx *tool.Context, req model.CompletionRequest) (model.CompletionResponse, error) {
			return model.CompletionResponse{Text: "ok"}, nil
		},
	}

	testTool := tool.NewTool[string](
		"test_tool",
		"Test tool",
		[]tool.Parameter{},
		func(ctx *tool.Context, args tool.Arguments) (string, error) {
			return "test", nil
		},
	)

	// Create with custom executor config and tools
	agent, err := NewPlanningAgent(mockModel,
		WithExecutorConfig(ExecutorConfig{
			MaxAttemptsPerStep: 3,
			AllowReplan:        false,
			MaxReplans:         1,
		}),
		WithTool(testTool),
	)
	if err != nil {
		t.Fatalf("expected success, got err: %v", err)
	}
	// Check executor config and tools via type assertion
	if pe, ok := agent.Executor.(*PlanExecutor); ok {
		if pe.Config.MaxAttemptsPerStep != 3 {
			t.Fatalf("expected MaxAttemptsPerStep=3, got %d", pe.Config.MaxAttemptsPerStep)
		}
		if pe.Config.AllowReplan {
			t.Fatalf("expected AllowReplan=false")
		}
		if pe.Tools["test_tool"] == nil {
			t.Fatalf("expected test_tool to be added to executor")
		}
	} else {
		t.Fatalf("expected executor to be *PlanExecutor")
	}
	// WithTool should also add to planner tools
	if len(agent.PlannerTools) == 0 {
		t.Fatalf("expected test_tool to be added to planner tools")
	}
	found := false
	for _, pt := range agent.PlannerTools {
		if pt.Name == "test_tool" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected test_tool in planner tools")
	}
}

func TestNewPlanningAgent_WithCustomJudge(t *testing.T) {
	mockModel := &plannerMockModel{
		complete: func(ctx *tool.Context, req model.CompletionRequest) (model.CompletionResponse, error) {
			return model.CompletionResponse{Text: "ok"}, nil
		},
	}

	customJudge := NewPlanJudge(mockModel)

	agent, err := NewPlanningAgent(mockModel,
		WithJudge(customJudge),
	)
	if err != nil {
		t.Fatalf("expected success, got err: %v", err)
	}
	if agent.Judge != customJudge {
		t.Fatalf("expected custom judge to be set")
	}
	// Check executor judge via type assertion
	if pe, ok := agent.Executor.(*PlanExecutor); ok {
		if pe.Judge != customJudge {
			t.Fatalf("expected executor to use custom judge")
		}
	}
}

func TestNewPlanningAgent_WithCustomPlanner(t *testing.T) {
	mockModel := &plannerMockModel{
		complete: func(ctx *tool.Context, req model.CompletionRequest) (model.CompletionResponse, error) {
			return model.CompletionResponse{Text: "ok"}, nil
		},
	}

	customPlanner, err := NewPlannerAgent("custom", "Custom Planner", "Custom", Config{
		Model:       mockModel,
		Temperature: 0.5,
	})
	if err != nil {
		t.Fatalf("failed to create custom planner: %v", err)
	}

	agent, err := NewPlanningAgent(mockModel,
		WithPlanner(customPlanner),
	)
	if err != nil {
		t.Fatalf("expected success, got err: %v", err)
	}
	if agent.Planner != customPlanner {
		t.Fatalf("expected custom planner to be set")
	}
	// Check executor planner via type assertion
	if pe, ok := agent.Executor.(*PlanExecutor); ok {
		if pe.Planner != customPlanner {
			t.Fatalf("expected executor to use custom planner")
		}
	}
}

func TestNewPlanningAgent_WithPlannerTools(t *testing.T) {
	mockModel := &plannerMockModel{
		complete: func(ctx *tool.Context, req model.CompletionRequest) (model.CompletionResponse, error) {
			return model.CompletionResponse{Text: "ok"}, nil
		},
	}

	plannerTools := []ToolInfo{
		{Name: "calculator", Description: "Calculate math"},
		{Name: "file_reader", Description: "Read files"},
	}

	agent, err := NewPlanningAgent(mockModel,
		WithPlannerTools(plannerTools),
	)
	if err != nil {
		t.Fatalf("expected success, got err: %v", err)
	}
	if len(agent.PlannerTools) != 2 {
		t.Fatalf("expected 2 planner tools, got %d", len(agent.PlannerTools))
	}
	// Executor should not have these tools
	if pe, ok := agent.Executor.(*PlanExecutor); ok {
		if len(pe.Tools) != 0 {
			t.Fatalf("expected executor to have no tools, got %d", len(pe.Tools))
		}
	}
}

func TestNewPlanningAgent_WithExecutorTools(t *testing.T) {
	mockModel := &plannerMockModel{
		complete: func(ctx *tool.Context, req model.CompletionRequest) (model.CompletionResponse, error) {
			return model.CompletionResponse{Text: "ok"}, nil
		},
	}

	executorTool := tool.NewTool[string](
		"executor_tool",
		"Executor tool",
		[]tool.Parameter{},
		func(ctx *tool.Context, args tool.Arguments) (string, error) {
			return "exec", nil
		},
	)
	executorTools := map[string]tool.Tool{
		"executor_tool": executorTool,
	}

	agent, err := NewPlanningAgent(mockModel,
		WithExecutorTools(executorTools),
	)
	if err != nil {
		t.Fatalf("expected success, got err: %v", err)
	}
	// Check executor tools via type assertion
	if pe, ok := agent.Executor.(*PlanExecutor); ok {
		if pe.Tools["executor_tool"] == nil {
			t.Fatalf("expected executor_tool to be added to executor")
		}
	} else {
		t.Fatalf("expected executor to be *PlanExecutor")
	}
	// Planner tools should not have this (unless also added via WithTools)
	if len(agent.PlannerTools) != 0 {
		t.Fatalf("expected no planner tools, got %d", len(agent.PlannerTools))
	}
}

