package planning

import (
	"fmt"

	"github.com/hlfshell/gotonomy/model"
	"github.com/hlfshell/gotonomy/plan"
	"github.com/hlfshell/gotonomy/tool"
)

// PlanningAgent is a high-level agent that combines planning, execution, and judging capabilities.
// It provides a convenient way to create a complete planning system with minimal configuration.
type PlanningAgent struct {
	// Executor handles plan execution
	Executor Executor

	// Planner creates and revises plans
	Planner Planner

	// Judge evaluates step outputs (created automatically if not provided)
	Judge Judge

	// PlannerTools are tools available to the planner when creating plans.
	// These are converted to ToolInfo and automatically included in PlannerInput.
	PlannerTools []ToolInfo
}

// PlanningAgentOption is a functional option for configuring a PlanningAgent.
type PlanningAgentOption func(*PlanningAgent) error

// NewPlanningAgent creates a new planning agent with sensible defaults.
// The minimum required information is just a model. Tools are optional and can be
// added via options.
//
// Example:
//
//	agent, err := NewPlanningAgent(m)
//	if err != nil {
//		// handle error
//	}
//
// Or with tools:
//
//	agent, err := NewPlanningAgent(m,
//		WithTools(tools),         // Tools for both planner and executor
//	)
//
// To specify tools for only the Planner or Executor Agents, then you can use one
// of:
// - WithPlannerTools(tools)
// - WithExecutorTools(tools)
//
// # Note that these tools should only be specified if you are utilizing the default
// judge, planner, and executor models. If you are specifying your own, it is on you
// to specify what tools each have access to.
//
// Planners can be specified via WithPlanner(planner Planner)
// Executors can be specified via WithExecutor(executor Executor)
// Judges can be specified via WithJudge(judge Judge)
func NewPlanningAgent(model model.Model, opts ...PlanningAgentOption) (*PlanningAgent, error) {
	if model == nil {
		return nil, fmt.Errorf("model is required")
	}

	// Create default judge
	judge := NewPlanJudge(model)

	// Create default planner
	planner, err := NewPlannerAgent("", "Planner", "Creates structured plans", Config{
		Model:       model,
		Temperature: 0.2, // Default temperature
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create default planner: %w", err)
	}

	// Create executor with defaults using the constructor
	executor, err := NewPlanExecutor(model,
		WithExecutorJudge(judge),
		WithExecutorPlanner(planner),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to create executor: %w", err)
	}

	agent := &PlanningAgent{
		Executor:     executor,
		Planner:      planner,
		Judge:        judge,
		PlannerTools: []ToolInfo{},
	}

	// Apply options
	for _, opt := range opts {
		if err := opt(agent); err != nil {
			return nil, fmt.Errorf("option error: %w", err)
		}
	}

	return agent, nil
}

// WithJudge sets a custom judge agent.
// If not provided, a default judge will be created.
func WithJudge(judge Judge) PlanningAgentOption {
	return func(a *PlanningAgent) error {
		if judge == nil {
			return fmt.Errorf("judge cannot be nil")
		}
		a.Judge = judge
		// Update executor's judge if it's a PlanExecutor
		if pe, ok := a.Executor.(*PlanExecutor); ok {
			pe.Judge = judge
		}
		return nil
	}
}

// WithPlanner sets a custom planner agent.
// If not provided, a default planner will be created.
func WithPlanner(planner Planner) PlanningAgentOption {
	return func(a *PlanningAgent) error {
		if planner == nil {
			return fmt.Errorf("planner cannot be nil")
		}
		a.Planner = planner
		// Update executor's planner if it's a PlanExecutor
		if pe, ok := a.Executor.(*PlanExecutor); ok {
			pe.Planner = planner
		}
		return nil
	}
}

// WithExecutor sets a custom executor.
// If not provided, a default PlanExecutor will be created.
func WithExecutor(executor Executor) PlanningAgentOption {
	return func(a *PlanningAgent) error {
		if executor == nil {
			return fmt.Errorf("executor cannot be nil")
		}
		a.Executor = executor
		return nil
	}
}

// WithExecutorOptions allows passing PlanExecutor options directly.
// This is useful when you want to configure the executor with its own options.
// This only works if the executor is a PlanExecutor.
func WithExecutorOptions(opts ...PlanExecutorOption) PlanningAgentOption {
	return func(a *PlanningAgent) error {
		if pe, ok := a.Executor.(*PlanExecutor); ok {
			for _, opt := range opts {
				if err := opt(pe); err != nil {
					return fmt.Errorf("executor option error: %w", err)
				}
			}
			return nil
		}
		return fmt.Errorf("executor options can only be set on PlanExecutor")
	}
}

// WithExecutorConfig sets the executor configuration.
// If not provided, defaults are used (MaxAttemptsPerStep: 2, AllowReplan: true, MaxReplans: 2).
// This only works if the executor is a PlanExecutor.
// This delegates to the executor's WithExecutorConfigOption via WithExecutorOptions.
func WithExecutorConfig(config ExecutorConfig) PlanningAgentOption {
	return WithExecutorOptions(WithExecutorConfigOption(config))
}

// WithTools adds tools to both the planner (as ToolInfo) and executor (as tool.Tool).
// This is a convenience option for tools that should be available to both agents.
// This can be called multiple times to add tools incrementally.
// This only works if the executor is a PlanExecutor.
func WithTools(tools map[string]tool.Tool) PlanningAgentOption {
	return func(a *PlanningAgent) error {
		if tools == nil {
			return nil // No-op if nil
		}
		// Add to executor (if it's a PlanExecutor)
		if pe, ok := a.Executor.(*PlanExecutor); ok {
			if pe.Tools == nil {
				pe.Tools = make(map[string]tool.Tool)
			}
			for name, t := range tools {
				pe.Tools[name] = t
			}
		}
		// Add to planner tools (convert to ToolInfo)
		for _, t := range tools {
			a.PlannerTools = append(a.PlannerTools, ToolInfo{
				Name:        t.Name(),
				Description: t.Description(),
			})
		}
		return nil
	}
}

// WithTool adds a single tool to both planner and executor.
// This only works if the executor is a PlanExecutor.
func WithTool(t tool.Tool) PlanningAgentOption {
	return func(a *PlanningAgent) error {
		if t == nil {
			return fmt.Errorf("tool cannot be nil")
		}
		// Add to executor (if it's a PlanExecutor)
		if pe, ok := a.Executor.(*PlanExecutor); ok {
			if pe.Tools == nil {
				pe.Tools = make(map[string]tool.Tool)
			}
			pe.Tools[t.Name()] = t
		}
		// Add to planner tools
		a.PlannerTools = append(a.PlannerTools, ToolInfo{
			Name:        t.Name(),
			Description: t.Description(),
		})
		return nil
	}
}

// WithPlannerTools sets the tools available to the planner when creating plans.
// These are converted to ToolInfo and automatically included in PlannerInput when Plan() is called.
// This can be called multiple times to add tools incrementally.
func WithPlannerTools(tools []ToolInfo) PlanningAgentOption {
	return func(a *PlanningAgent) error {
		if tools == nil {
			return nil // No-op if nil
		}
		if a.PlannerTools == nil {
			a.PlannerTools = []ToolInfo{}
		}
		a.PlannerTools = append(a.PlannerTools, tools...)
		return nil
	}
}

// WithExecutorTools sets the tools available to the executor for step execution.
// These are the actual tool.Tool instances that will be passed to step runners.
// This can be called multiple times to add tools incrementally.
// This only works if the executor is a PlanExecutor.
// This delegates to the executor's WithExecutorToolsOption via WithExecutorOptions.
func WithExecutorTools(tools map[string]tool.Tool) PlanningAgentOption {
	return WithExecutorOptions(WithExecutorToolsOption(tools))
}

// WithPlannerConfig sets the planner configuration.
// This creates a new planner with the specified config.
// If you need more control, use WithPlanner instead.
func WithPlannerConfig(id, name, description string, config Config) PlanningAgentOption {
	return func(a *PlanningAgent) error {
		planner, err := NewPlannerAgent(id, name, description, config)
		if err != nil {
			return fmt.Errorf("failed to create planner: %w", err)
		}
		a.Planner = planner
		// Update executor's planner if it's a PlanExecutor
		if pe, ok := a.Executor.(*PlanExecutor); ok {
			pe.Planner = planner
		}
		return nil
	}
}

// Plan creates a plan from the given objective.
// This is a convenience method that delegates to the underlying Planner.
// Planner tools configured via WithPlannerTools or WithTools are automatically
// merged into the input's Tools field.
func (a *PlanningAgent) Plan(ctx *tool.Context, input PlannerInput) (*PlannerResult, error) {
	if a.Planner == nil {
		return nil, fmt.Errorf("planner is not configured")
	}
	// Merge planner tools into input
	if len(a.PlannerTools) > 0 {
		// Combine with any tools already in input
		toolMap := make(map[string]ToolInfo)
		for _, tool := range input.Tools {
			toolMap[tool.Name] = tool
		}
		for _, tool := range a.PlannerTools {
			toolMap[tool.Name] = tool
		}
		// Convert back to slice
		mergedTools := make([]ToolInfo, 0, len(toolMap))
		for _, tool := range toolMap {
			mergedTools = append(mergedTools, tool)
		}
		input.Tools = mergedTools
	}
	return a.Planner.Plan(ctx, input)
}

// Execute executes a plan and returns an execution report.
// This is a convenience method that delegates to the underlying Executor.
func (a *PlanningAgent) Execute(ctx *tool.Context, plan *plan.Plan, objective string) (*ExecutionReport, error) {
	if a.Executor == nil {
		return nil, fmt.Errorf("executor is not configured")
	}
	return a.Executor.Execute(ctx, plan, objective)
}
