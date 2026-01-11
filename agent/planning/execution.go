package planning

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/hlfshell/gotonomy/plan"
	"github.com/hlfshell/gotonomy/tool"
)

// collectDependencyOutputs collects outputs from steps that the given step depends on.
// It handles both direct dependencies and dependencies through sub-plans.
func (e *PlanExecutor) collectDependencyOutputs(step plan.Step, stepOutputs map[string]string) []DependencyOutput {
	if len(step.Dependencies) == 0 {
		return nil
	}

	outputs := make([]DependencyOutput, 0, len(step.Dependencies))
	for _, dep := range step.Dependencies {
		if dep == nil {
			continue
		}

		// Check if we have the output for this dependency
		if output, ok := stepOutputs[dep.ID]; ok {
			outputs = append(outputs, DependencyOutput{
				StepID:      dep.ID,
				StepName:    dep.Name,
				Instruction: dep.Instruction,
				Output:      output,
			})
		}
		// If the dependency had a sub-plan, the output would be the sub-plan's execution summary
		// which is already stored in stepOutputs when the sub-plan step passed
	}

	return outputs
}

// filterToolsForStep filters the executor's tools based on the step's tool allow-list.
// If step.Tools is empty, returns all available tools.
// If step.Tools is specified, returns only those tools that match (by name).
func (e *PlanExecutor) filterToolsForStep(step *plan.Step) []tool.Tool {
	if len(step.Tools) == 0 {
		// No tool restriction: return all tools
		tools := make([]tool.Tool, 0, len(e.Tools))
		for _, t := range e.Tools {
			tools = append(tools, t)
		}
		return tools
	}

	// Filter tools based on step's allow-list
	tools := make([]tool.Tool, 0, len(step.Tools))
	for _, toolName := range step.Tools {
		if t, ok := e.Tools[toolName]; ok {
			tools = append(tools, t)
		}
		// If tool not found, silently skip (step requested a tool that's not available)
	}
	return tools
}

// toolsForPlan converts the executor's tools to ToolInfo for the planner.
// If planTools is provided (from plan.Tools()), only those tools are included.
// Otherwise, all available tools are included.
func (e *PlanExecutor) toolsForPlan(planTools map[string]bool) []ToolInfo {
	var toolNames []string
	if planTools != nil && len(planTools) > 0 {
		// Only include tools requested by the plan
		toolNames = make([]string, 0, len(planTools))
		for name := range planTools {
			toolNames = append(toolNames, name)
		}
	} else {
		// Include all available tools
		toolNames = make([]string, 0, len(e.Tools))
		for name := range e.Tools {
			toolNames = append(toolNames, name)
		}
	}

	toolInfos := make([]ToolInfo, 0, len(toolNames))
	for _, name := range toolNames {
		if t, ok := e.Tools[name]; ok {
			toolInfos = append(toolInfos, ToolInfo{
				Name:        t.Name(),
				Description: t.Description(),
			})
		}
	}
	return toolInfos
}

func (e *PlanExecutor) executePlan(
	ctx *tool.Context,
	p *plan.Plan,
	objective string,
	cfg ExecutorConfig,
	replans *int,
	replanCollector *[]plan.PlanDiff,
) ([]StepExecution, error) {
	completed := map[string]bool{}
	stepOutputs := make(map[string]string) // step ID -> output
	facts := make(map[string]Fact)         // fact key -> Fact
	out := make([]StepExecution, 0, len(p.Steps))

	for len(completed) < len(p.Steps) {
		readyAll := p.NextSteps(completed)
		ready := make([]*plan.Step, 0, len(readyAll))
		for _, s := range readyAll {
			if !completed[s.ID] {
				ready = append(ready, s)
			}
		}
		if len(ready) == 0 {
			return out, fmt.Errorf("no executable steps available; remaining=%d", len(p.Steps)-len(completed))
		}

		// Deterministic: execute the first ready step (plan order).
		step := ready[0]

		// Collect outputs from dependencies
		dependencyOutputs := e.collectDependencyOutputs(*step, stepOutputs)

		stepExec, verdict, replanDiff, newPlan, err := e.executeStep(ctx, p, step, objective, cfg, dependencyOutputs, facts)
		out = append(out, stepExec)

		// Check if this is an escalated replan from a sub-plan (before general error handling)
		isEscalated := err != nil && strings.HasPrefix(err.Error(), "escalated: ")

		if err != nil && !isEscalated {
			return out, err
		}

		switch verdict {
		case VerdictPass:
			completed[step.ID] = true
			// Store the output from the last successful attempt
			if len(stepExec.Attempts) > 0 {
				lastAttempt := stepExec.Attempts[len(stepExec.Attempts)-1]
				stepOutputs[step.ID] = lastAttempt.Output
				// Extract and store facts from the output
				extractedFacts := extractFacts(lastAttempt.Output, step.ID)
				for _, fact := range extractedFacts {
					facts[fact.Key] = fact
				}
			}

		case VerdictFail:
			return out, fmt.Errorf("step %s failed after %d attempt(s)", step.ID, len(stepExec.Attempts))

		case VerdictReplan:
			if !cfg.AllowReplan {
				return out, fmt.Errorf("step %s requested replan but replanning is disabled", step.ID)
			}
			if e.Planner == nil {
				return out, fmt.Errorf("step %s requested replan but executor has no Planner", step.ID)
			}

			// Handle escalated replan from a sub-plan
			if isEscalated {
				// Extract escalation feedback
				escalationFeedback := strings.TrimPrefix(err.Error(), "escalated: ")

				// Replan at this (parent) level
				*replans++
				if *replans > cfg.MaxReplans {
					return out, fmt.Errorf("exceeded max replans (%d)", cfg.MaxReplans)
				}

				// Save old plan state for incremental replanning
				oldPlan := *p
				oldCompleted := make(map[string]bool)
				oldStepOutputs := make(map[string]string)
				for k, v := range completed {
					oldCompleted[k] = v
				}
				for k, v := range stepOutputs {
					oldStepOutputs[k] = v
				}

				// Determine what tools are needed for the plan
				planTools := p.Tools()
				res, replanErr := e.Planner.Replan(ctx, p, escalationFeedback, PlannerInput{
					Objective: objective,
					Context:   escalationFeedback,
					Tools:     e.toolsForPlan(planTools),
				})
				if replanErr != nil {
					return out, fmt.Errorf("escalated replan failed: %w", replanErr)
				}

				if replanCollector != nil && res.Plan.RevisionDiff != nil {
					*replanCollector = append(*replanCollector, *res.Plan.RevisionDiff)
				}
				if res.Plan == nil {
					return out, fmt.Errorf("escalated replan returned nil plan")
				}

				*p = *res.Plan
				// Apply incremental replan: preserve outputs and facts from unchanged steps
				oldFacts := make(map[string]Fact)
				for k, v := range facts {
					oldFacts[k] = v
				}
				completed, stepOutputs, facts = applyIncrementalReplan(
					&oldPlan,
					res.Plan,
					res.Plan.RevisionDiff,
					oldCompleted,
					oldStepOutputs,
					oldFacts,
				)
				continue
			}

			// Normal replan handling
			*replans++
			if *replans > cfg.MaxReplans {
				return out, fmt.Errorf("exceeded max replans (%d)", cfg.MaxReplans)
			}
			if replanDiff != nil && replanCollector != nil {
				*replanCollector = append(*replanCollector, *replanDiff)
			}
			if newPlan == nil {
				return out, fmt.Errorf("replan requested but new plan is nil")
			}

			// Save old plan state for incremental replanning
			oldPlan := *p
			oldCompleted := make(map[string]bool)
			oldStepOutputs := make(map[string]string)
			for k, v := range completed {
				oldCompleted[k] = v
			}
			for k, v := range stepOutputs {
				oldStepOutputs[k] = v
			}

			// Swap to the new plan and apply incremental replan
			oldFacts := make(map[string]Fact)
			for k, v := range facts {
				oldFacts[k] = v
			}
			*p = *newPlan
			completed, stepOutputs, facts = applyIncrementalReplan(
				&oldPlan,
				newPlan,
				replanDiff,
				oldCompleted,
				oldStepOutputs,
				oldFacts,
			)
		default:
			return out, fmt.Errorf("unknown verdict %q", verdict)
		}
	}

	return out, nil
}

func (e *PlanExecutor) executeStep(
	ctx *tool.Context,
	currentPlan *plan.Plan,
	step *plan.Step,
	objective string,
	cfg ExecutorConfig,
	dependencyOutputs []DependencyOutput,
	facts map[string]Fact,
) (StepExecution, Ruling, *plan.PlanDiff, *plan.Plan, error) {
	stepExec := StepExecution{
		StepID:       step.ID,
		StepName:     step.Name,
		Instruction:  step.Instruction,
		Expectation:  step.Expectation,
		StartedAt:    time.Now(),
		Attempts:     []StepAttempt{},
		SubPlan:      nil,
		FinalVerdict: "",
	}

	// If the step contains a sub-plan, treat it as a delegation: execute the sub-plan
	// and use its results as the step's output. No need to call the step runner.
	if step.Plan != nil {
		// For sub-plans, we need to determine what tools are needed.
		// The sub-plan's steps may reference tools, so we pass all available tools
		// and let the executor filter per-step during sub-plan execution.
		subReport, err := e.Execute(ctx, step.Plan, objective)
		if err != nil {
			stepExec.EndedAt = time.Now()
			stepExec.FinalVerdict = VerdictFail
			return stepExec, VerdictFail, nil, nil, fmt.Errorf("sub-plan for step %s failed: %w", step.ID, err)
		}
		stepExec.SubPlan = subReport

		// Generate summary for judging and dependency outputs
		// Full details are stored in stepExec.SubPlan for logs/inspection
		subSummary := e.generateSubPlanSummary(subReport)

		// Judge sees summary only
		judgeContext := fmt.Sprintf("This step executed a nested sub-plan (id=%s)", step.Plan.ID)
		jr, err := e.Judge.Judge(ctx, JudgeInput{
			Objective:   objective,
			StepName:    step.Name,
			Instruction: step.Instruction,
			Expectation: step.Expectation,
			Output:      subSummary,
			Context:     judgeContext,
		})
		if err != nil {
			stepExec.EndedAt = time.Now()
			stepExec.FinalVerdict = VerdictFail
			return stepExec, VerdictFail, nil, nil, fmt.Errorf("judge errored for step %s: %w", step.ID, err)
		}

		// Record the attempt (store summary for output, details in SubPlan)
		at := StepAttempt{
			Attempt:     1,
			StartedAt:   stepExec.StartedAt,
			EndedAt:     time.Now(),
			Output:      subSummary, // Store summary, not full JSON
			JudgeResult: jr,
		}
		stepExec.Attempts = append(stepExec.Attempts, at)
		stepExec.EndedAt = time.Now()
		stepExec.FinalVerdict = jr.Ruling

		// Handle replan verdict for sub-plan steps
		if jr.Ruling == VerdictReplan {
			if e.Planner == nil {
				return stepExec, VerdictReplan, nil, nil, nil
			}

			// Check if we should escalate to parent plan
			// Only check if we have a parent context (currentPlan != step.Plan)
			shouldEscalate := false
			escalationReason := ""

			if currentPlan != nil && currentPlan.ID != step.Plan.ID {
				feedback := fmt.Sprintf("Judge requested replan at step %s (%s) after sub-plan execution: %s\nSuggestedFix: %s",
					step.ID, step.Name, jr.Justification, jr.SuggestedFix)

				var err error
				shouldEscalate, escalationReason, err = e.shouldEscalateReplan(
					ctx,
					step,        // parent step (pointer)
					currentPlan, // parent plan
					step.Plan,   // sub-plan
					feedback,    // replan reason
					objective,
				)

				if err != nil {
					// If escalation check fails, default to local replan
					shouldEscalate = false
				}
			}

			if shouldEscalate {
				// Escalate: return replan verdict to parent executor
				// The parent will handle replanning at its level
				escalationFeedback := fmt.Sprintf(
					"Sub-plan execution escalated replan request to parent level.\n"+
						"Sub-plan: %s\n"+
						"Escalation reason: %s\n"+
						"Original replan reason: %s",
					step.Plan.ID,
					escalationReason,
					jr.Justification,
				)
				return stepExec, VerdictReplan, nil, nil, fmt.Errorf("escalated: %s", escalationFeedback)
			}

			// Local replan: proceed with sub-plan replanning
			// Determine what tools are needed for the sub-plan
			subPlanTools := step.Plan.Tools()
			feedback := fmt.Sprintf("Judge requested replan at step %s (%s) after sub-plan execution: %s\nSuggestedFix: %s",
				step.ID, step.Name, jr.Justification, jr.SuggestedFix)
			res, err := e.Planner.Replan(ctx, step.Plan, feedback, PlannerInput{
				Objective: objective,
				Context:   feedback,
				Tools:     e.toolsForPlan(subPlanTools),
			})
			if err != nil {
				stepExec.FinalVerdict = VerdictFail
				return stepExec, VerdictFail, nil, nil, fmt.Errorf("replan failed: %w", err)
			}

			// Update the step's sub-plan in place
			step.Plan = res.Plan
			return stepExec, VerdictReplan, res.Plan.RevisionDiff, nil, nil
		}

		return stepExec, jr.Ruling, nil, nil, nil
	}

	// No sub-plan: execute the step using the step runner
	// Filter tools based on step's allow-list
	filteredTools := e.filterToolsForStep(step)

	// Create a new step runner agent with filtered tools for this step
	stepRunnerAgent, err := NewStepRunnerAgent(e.Model, filteredTools)
	if err != nil {
		stepExec.EndedAt = time.Now()
		stepExec.FinalVerdict = VerdictFail
		return stepExec, VerdictFail, nil, nil, fmt.Errorf("failed to create step runner: %w", err)
	}

	var lastJudge Verdict
	var lastOutput string
	for attempt := 1; attempt <= cfg.MaxAttemptsPerStep; attempt++ {
		at := StepAttempt{
			Attempt:   attempt,
			StartedAt: time.Now(),
		}

		runArgs := tool.Arguments{
			"objective": objective,
			"plan":      currentPlan,
			"step":      step,
			"attempt":   attempt,
			"prior_feedback": func() string {
				if attempt == 1 {
					return ""
				}
				return lastJudge.SuggestedFix
			}(),
			"dependency_outputs": dependencyOutputs,
		}

		runRes := stepRunnerAgent.Execute(ctx, runArgs)
		if runRes.Errored() {
			lastOutput = fmt.Sprintf("step runner error: %v", runRes.GetError())
		} else {
			s, err := runRes.String()
			if err != nil {
				lastOutput = fmt.Sprintf("step runner stringify error: %v", err)
			} else {
				// String() returns JSON for strings; try to unwrap for readability.
				var maybeString string
				if err := json.Unmarshal([]byte(s), &maybeString); err == nil {
					lastOutput = maybeString
				} else {
					lastOutput = s
				}
			}
		}

		// Build consistency context if step has dependencies
		consistencyContext := e.buildConsistencyContext(step, dependencyOutputs, facts)

		jr, err := e.Judge.Judge(ctx, JudgeInput{
			Objective:   objective,
			StepName:    step.Name,
			Instruction: step.Instruction,
			Expectation: step.Expectation,
			Output:      lastOutput,
			Context:     consistencyContext,
		})
		if err != nil {
			stepExec.EndedAt = time.Now()
			stepExec.FinalVerdict = VerdictFail
			return stepExec, VerdictFail, nil, nil, fmt.Errorf("judge errored for step %s: %w", step.ID, err)
		}
		lastJudge = jr

		at.Output = lastOutput
		at.EndedAt = time.Now()
		at.JudgeResult = jr
		stepExec.Attempts = append(stepExec.Attempts, at)

		switch jr.Ruling {
		case VerdictPass:
			stepExec.EndedAt = time.Now()
			stepExec.FinalVerdict = VerdictPass
			return stepExec, VerdictPass, nil, nil, nil
		case VerdictFail:
			// retry until max attempts
			continue
		case VerdictReplan:
			if e.Planner == nil {
				stepExec.EndedAt = time.Now()
				stepExec.FinalVerdict = VerdictReplan
				return stepExec, VerdictReplan, nil, nil, nil
			}
			// Ask planner for a revised plan.
			// Determine what tools are needed for the plan
			planTools := currentPlan.Tools()
			feedback := fmt.Sprintf("Judge requested replan at step %s (%s): %s\nSuggestedFix: %s\nLastOutput: %s",
				step.ID, step.Name, jr.Justification, jr.SuggestedFix, lastOutput)

			res, err := e.Planner.Replan(ctx, currentPlan, feedback, PlannerInput{
				Objective: objective,
				Context:   feedback,
				Tools:     e.toolsForPlan(planTools),
			})
			if err != nil {
				stepExec.EndedAt = time.Now()
				stepExec.FinalVerdict = VerdictFail
				return stepExec, VerdictFail, nil, nil, fmt.Errorf("replan failed: %w", err)
			}
			stepExec.EndedAt = time.Now()
			stepExec.FinalVerdict = VerdictReplan
			return stepExec, VerdictReplan, res.Plan.RevisionDiff, res.Plan, nil
		default:
			stepExec.EndedAt = time.Now()
			stepExec.FinalVerdict = VerdictFail
			return stepExec, VerdictFail, nil, nil, fmt.Errorf("unknown judge verdict %q", jr.Ruling)
		}
	}

	stepExec.EndedAt = time.Now()
	stepExec.FinalVerdict = VerdictFail
	return stepExec, VerdictFail, nil, nil, nil
}
