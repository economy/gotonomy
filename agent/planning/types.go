package planning

import (
	"fmt"
	"time"

	"github.com/hlfshell/gotonomy/plan"
)

type ExecutorConfig struct {
	// MaxAttemptsPerStep controls how many times we retry a failed step before aborting.
	MaxAttemptsPerStep int

	// AllowReplan enables calling the planner when the judge returns verdict=replan.
	AllowReplan bool

	// MaxReplans is the maximum number of replans allowed during a single execution.
	MaxReplans int
}

// validate max attempts and replans >=0 (asmith)
func (c ExecutorConfig) Validate() error {
	if c.MaxAttemptsPerStep < 0 {
		return fmt.Errorf("MaxAttemptsPerStep must be >= 0, got %d", c.MaxAttemptsPerStep)
	}
	if c.MaxReplans < 0 {
		return fmt.Errorf("MaxReplans must be >= 0, got %d", c.MaxReplans)
	}
	return nil
}

func (c ExecutorConfig) withDefaults() ExecutorConfig {
	if c.MaxAttemptsPerStep <= 0 {
		c.MaxAttemptsPerStep = 2
	}
	if c.MaxReplans <= 0 {
		c.MaxReplans = 2
	}
	return c
}

// StepAttempt records one attempt at executing a single step.
type StepAttempt struct {
	Attempt     int       `json:"attempt"`
	StartedAt   time.Time `json:"started_at"`
	EndedAt     time.Time `json:"ended_at"`
	Output      string    `json:"output"`
	JudgeResult Verdict   `json:"judge_result"`
}

// StepExecution is the full execution record for a single step, including attempts.
type StepExecution struct {
	StepID       string           `json:"step_id"`
	StepName     string           `json:"step_name"`
	Instruction  string           `json:"instruction"`
	Expectation  string           `json:"expectation"`
	StartedAt    time.Time        `json:"started_at"`
	EndedAt      time.Time        `json:"ended_at"`
	Attempts     []StepAttempt    `json:"attempts"`
	SubPlan      *ExecutionReport `json:"sub_plan,omitempty"`
	FinalVerdict Ruling           `json:"final_verdict"`
}

// ExecutionReport is a JSON-serializable record of executing a plan.
type ExecutionReport struct {
	Objective string          `json:"objective"`
	PlanID    string          `json:"plan_id"`
	StartedAt time.Time       `json:"started_at"`
	EndedAt   time.Time       `json:"ended_at"`
	Steps     []StepExecution `json:"steps"`
	Replans   []plan.PlanDiff `json:"replans,omitempty"`
	FinalPlan *plan.Plan      `json:"final_plan,omitempty"`
}

func (r *ExecutionReport) Duration() time.Duration {
	if r == nil {
		return 0
	}
	if r.EndedAt.IsZero() {
		return time.Since(r.StartedAt)
	}
	return r.EndedAt.Sub(r.StartedAt)
}

// DependencyOutput represents the output from a step that the current step depends on.
type DependencyOutput struct {
	StepID      string
	StepName    string
	Instruction string
	Output      string
}
