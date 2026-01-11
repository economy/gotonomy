package planning

import (
	"github.com/hlfshell/gotonomy/plan"
	"github.com/hlfshell/gotonomy/tool"
)

// Planner defines the interface for creating and revising plans.
type Planner interface {
	// Plan creates a plan from the given objective and optional tools.
	Plan(ctx *tool.Context, input PlannerInput) (*PlannerResult, error)

	// Replan creates a revised plan based on feedback or new information.
	Replan(ctx *tool.Context, currentPlan *plan.Plan, feedback string, input PlannerInput) (*PlannerResult, error)
}

// Executor defines the interface for executing plans.
type Executor interface {
	// Execute executes a plan and returns an execution report.
	Execute(ctx *tool.Context, p *plan.Plan, objective string) (*ExecutionReport, error)
}

// JudgeInput contains the parameters for judging a step output.
type JudgeInput struct {
	// Objective is the overall objective of the plan.
	Objective string

	// StepName is the human-friendly step name (optional).
	StepName string

	// Instruction is the instruction that was executed.
	Instruction string

	// Expectation is what success looks like for this step.
	Expectation string

	// Output is the actual output produced for the step.
	Output string

	// Context provides optional additional context (prior outputs, constraints, etc.).
	Context string
}

// ToArguments converts JudgeInput to tool.Arguments.
func (in JudgeInput) ToArguments() tool.Arguments {
	return tool.Arguments{
		"objective":   in.Objective,
		"step_name":   in.StepName,
		"instruction": in.Instruction,
		"expectation": in.Expectation,
		"output":      in.Output,
		"context":     in.Context,
	}
}

// FromArguments reconstructs JudgeInput from tool.Arguments.
func FromArguments(args tool.Arguments) JudgeInput {
	return JudgeInput{
		Objective:   getString(args, "objective", ""),
		StepName:    getString(args, "step_name", ""),
		Instruction: getString(args, "instruction", ""),
		Expectation: getString(args, "expectation", ""),
		Output:      getString(args, "output", ""),
		Context:     getString(args, "context", ""),
	}
}

func getString(args tool.Arguments, key string, defaultValue string) string {
	if v, ok := args[key].(string); ok {
		return v
	}
	return defaultValue
}

// Judge defines the interface for judging step outputs.
type Judge interface {
	// Judge evaluates a step output against its expectation and returns a judgment.
	// It accepts the context, objective, step details, and output, then returns
	// a JudgeResult indicating whether the step passed, failed, or needs replanning.
	Judge(ctx *tool.Context, input JudgeInput) (Verdict, error)
}
