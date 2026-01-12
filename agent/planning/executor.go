package planning

import (
	"fmt"
	"time"

	"github.com/hlfshell/gotonomy/model"
	"github.com/hlfshell/gotonomy/plan"
	"github.com/hlfshell/gotonomy/tool"
)

// PlanExecutor runs plan steps using a step runner and validates results with a judge.
type PlanExecutor struct {
	Config ExecutorConfig

	// Model is the language model used for step execution.
	Model model.Model

	// Tools is the registry of tools available for step execution.
	// Tools are filtered per-step based on step.Tools.
	Tools map[string]tool.Tool

	// Judge evaluates step outputs and returns JudgeResult based on expectation vs output.
	Judge Judge

	// Planner is optional; used only when AllowReplan=true and judge returns verdict=replan.
	Planner Planner
}

// PlanExecutorOption is a functional option for configuring a PlanExecutor.
type PlanExecutorOption func(*PlanExecutor) error

// NewPlanExecutor creates a new plan executor with the given model and options.
// The model is required. Judge will be created automatically if not provided.
//
// Example:
//
//	executor, err := NewPlanExecutor(model,
//		WithExecutorJudge(judge),
//		WithExecutorTools(tools),
//		WithExecutorConfig(ExecutorConfig{MaxAttemptsPerStep: 3}),
//	)
func NewPlanExecutor(model model.Model, opts ...PlanExecutorOption) (*PlanExecutor, error) {
	if model == nil {
		return nil, fmt.Errorf("model is required")
	}

	// Create default judge
	judge := NewPlanJudge(model)

	executor := &PlanExecutor{
		Config: ExecutorConfig{
			MaxAttemptsPerStep: 2,
			AllowReplan:        true,
			MaxReplans:         2,
		},
		Model:   model,
		Tools:   make(map[string]tool.Tool),
		Judge:   judge,
		Planner: nil, // Planner is optional
	}

	// Apply options
	for _, opt := range opts {
		if err := opt(executor); err != nil {
			return nil, fmt.Errorf("executor option error: %w", err)
		}
	}

	return executor, nil
}

// WithExecutorJudge sets the judge for the executor.
// If not provided, a default judge will be created.
func WithExecutorJudge(judge Judge) PlanExecutorOption {
	return func(e *PlanExecutor) error {
		if judge == nil {
			return fmt.Errorf("judge cannot be nil")
		}
		e.Judge = judge
		return nil
	}
}

// WithExecutorToolsOption sets the tools available for step execution.
// This can be called multiple times to add tools incrementally.
// For use in PlanningAgent, use WithExecutorTools in planning.go instead.
func WithExecutorToolsOption(tools map[string]tool.Tool) PlanExecutorOption {
	return func(e *PlanExecutor) error {
		if tools == nil {
			return nil // No-op if nil
		}
		if e.Tools == nil {
			e.Tools = make(map[string]tool.Tool)
		}
		for name, t := range tools {
			e.Tools[name] = t
		}
		return nil
	}
}

// WithExecutorTool adds a single tool to the executor.
func WithExecutorTool(t tool.Tool) PlanExecutorOption {
	return func(e *PlanExecutor) error {
		if t == nil {
			return fmt.Errorf("tool cannot be nil")
		}
		if e.Tools == nil {
			e.Tools = make(map[string]tool.Tool)
		}
		e.Tools[t.Name()] = t
		return nil
	}
}

// WithExecutorConfigOption sets the executor configuration.
// If not provided, defaults are used (MaxAttemptsPerStep: 2, AllowReplan: true, MaxReplans: 2).
// For use in PlanningAgent, use WithExecutorConfig in planning.go instead.
func WithExecutorConfigOption(config ExecutorConfig) PlanExecutorOption {
	return func(e *PlanExecutor) error {
		e.Config = config
		return nil
	}
}

// WithExecutorPlanner sets the planner for the executor.
// This is optional and only used when AllowReplan=true and judge returns verdict=replan.
func WithExecutorPlanner(planner Planner) PlanExecutorOption {
	return func(e *PlanExecutor) error {
		e.Planner = planner
		return nil
	}
}

func (e *PlanExecutor) Execute(ctx *tool.Context, p *plan.Plan, objective string) (*ExecutionReport, error) {
	if p == nil {
		return nil, fmt.Errorf("plan is nil")
	}
	if err := p.Validate(); err != nil {
		return nil, fmt.Errorf("plan validation failed: %w", err)
	}
	if e.Model == nil {
		return nil, fmt.Errorf("executor missing Model")
	}
	if e.Judge == nil {
		return nil, fmt.Errorf("executor missing Judge")
	}
	// call config validation here (asmith)
	if err := e.Config.Validate(); err != nil {
		return nil, fmt.Errorf("invalid executor config: %w", err)
	}
	cfg := e.Config.withDefaults()

	report := &ExecutionReport{
		Objective: objective,
		PlanID:    p.ID,
		StartedAt: time.Now(),
		Steps:     []StepExecution{},
		Replans:   []plan.PlanDiff{},
		FinalPlan: nil,
	}

	replans := 0

	// Execute to completion. Replanning is handled by mutating *p in-place.
	steps, err := e.executePlan(ctx, p, objective, cfg, &replans, &report.Replans)
	report.Steps = append(report.Steps, steps...)
	report.FinalPlan = p
	report.PlanID = p.ID
	report.EndedAt = time.Now()
	if err != nil {
		return report, err
	}
	return report, nil
}
