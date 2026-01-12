package planning

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/hlfshell/gotonomy/assets"
	"github.com/hlfshell/gotonomy/plan"
	"github.com/hlfshell/gotonomy/tool"
)

// magic number constant - configurable and self-documenting (asmith)
const (
	maxStepsInSubPlanSummary = 3
)

// instructionHash computes a hash of a step's instruction for change detection.
// Used to determine if a step's instruction changed during replanning.
func instructionHash(stepID, instruction string) string {
	h := sha256.Sum256([]byte(stepID + ":" + instruction))
	return hex.EncodeToString(h[:])
}

// applyIncrementalReplan applies a replan while preserving outputs and facts from unchanged steps.
// Returns updated completed map, stepOutputs map, and facts map with preserved values.
func applyIncrementalReplan(
	oldPlan *plan.Plan,
	newPlan *plan.Plan,
	replanDiff *plan.PlanDiff,
	oldCompleted map[string]bool,
	oldStepOutputs map[string]string,
	oldFacts map[string]Fact,
) (map[string]bool, map[string]string, map[string]Fact) {
	// Start with empty state
	newCompleted := make(map[string]bool)
	newStepOutputs := make(map[string]string)
	newFacts := make(map[string]Fact)

	// If no diff, preserve everything
	if replanDiff == nil {
		return oldCompleted, oldStepOutputs, oldFacts
	}

	// Build maps of old steps by ID for quick lookup
	oldStepMap := make(map[string]*plan.Step)
	if oldPlan != nil {
		for i := range oldPlan.Steps {
			oldStepMap[oldPlan.Steps[i].ID] = &oldPlan.Steps[i]
		}
	}

	// Build maps of new steps by ID
	newStepMap := make(map[string]*plan.Step)
	if newPlan != nil {
		for i := range newPlan.Steps {
			newStepMap[newPlan.Steps[i].ID] = &newPlan.Steps[i]
		}
	}

	// Preserve outputs for steps that:
	// 1. Exist in both old and new plans (not removed, not added)
	// 2. Have the same ID and instruction (unchanged)
	// 3. Were completed in the old plan
	for stepID, wasCompleted := range oldCompleted {
		if !wasCompleted {
			continue
		}

		oldStep, oldExists := oldStepMap[stepID]
		newStep, newExists := newStepMap[stepID]

		// Step must exist in both plans
		if !oldExists || !newExists {
			continue
		}

		// Check if step was changed (in the diff's Changed map)
		if change, wasChanged := replanDiff.Steps.Changed[stepID]; wasChanged {
			// Step was changed - check if instruction is the same
			oldHash := instructionHash(change.From.ID, change.From.Instruction)
			newHash := instructionHash(change.To.ID, change.To.Instruction)
			if oldHash == newHash {
				// Instruction unchanged, preserve output
				if output, ok := oldStepOutputs[stepID]; ok {
					newStepOutputs[stepID] = output
					newCompleted[stepID] = true
				}
			}
			// If instruction changed, don't preserve
		} else {
			// Step not in Changed map - check if it's truly unchanged
			// (not in Added or Removed)
			if _, wasAdded := replanDiff.Steps.Added[stepID]; wasAdded {
				continue
			}
			if _, wasRemoved := replanDiff.Steps.Removed[stepID]; wasRemoved {
				continue
			}

			// Step exists in both and wasn't explicitly changed/added/removed
			// Double-check instruction and dependencies haven't changed
			if oldStep.Instruction == newStep.Instruction {
				// Check dependencies are unchanged (compare by ID)
				oldDepIDs := make(map[string]bool)
				newDepIDs := make(map[string]bool)
				for _, dep := range oldStep.Dependencies {
					if dep != nil {
						oldDepIDs[dep.ID] = true
					}
				}
				for _, dep := range newStep.Dependencies {
					if dep != nil {
						newDepIDs[dep.ID] = true
					}
				}
				// Dependencies must match exactly
				if len(oldDepIDs) == len(newDepIDs) {
					depsMatch := true
					for id := range oldDepIDs {
						if !newDepIDs[id] {
							depsMatch = false
							break
						}
					}
					if depsMatch {
						// Preserve output (instruction and dependencies unchanged)
						if output, ok := oldStepOutputs[stepID]; ok {
							newStepOutputs[stepID] = output
							newCompleted[stepID] = true
							// Re-extract facts from preserved output
							extractedFacts := extractFacts(output, stepID)
							for _, fact := range extractedFacts {
								newFacts[fact.Key] = fact
							}
						}
					}
				}
			}
		}
	}

	return newCompleted, newStepOutputs, newFacts
}

// shouldEscalateReplan determines if a replan request from a sub-plan should
// be escalated to the parent plan level. Returns true if escalation is needed.
//
// NOTE: This function reuses the JudgeAgent with a special escalation prompt.
// The escalation prompt uses the same JSON schema as the judge (JudgeResult),
// but with different semantic interpretation:
//   - Verdict "replan" = ESCALATE to parent (structural issue requiring parent-level changes)
//   - Verdict "pass" or "fail" = LOCAL replan is sufficient (issue can be fixed in sub-plan)
//
// This semantic overload is intentional for code reuse, but be aware that "replan"
// means different things in different contexts:
//   - In normal judging: "the step/plan structure needs changes"
//   - In escalation context: "this problem should bubble up to the parent plan"
func (e *PlanExecutor) shouldEscalateReplan(
	ctx *tool.Context,
	parentStep *plan.Step,
	parentPlan *plan.Plan,
	subPlan *plan.Plan,
	replanReason string,
	objective string,
) (bool, string, error) {
	if e.Judge == nil {
		return false, "", nil // No judge, default to local replan
	}

	// Load the escalation prompt template
	tmpl, err := assets.LoadPrompt("escalation.prompt")
	if err != nil {
		return false, "", fmt.Errorf("failed to load escalation prompt: %w", err)
	}

	// Render the escalation prompt
	templateData := map[string]interface{}{
		"objective":               objective,
		"parent_step_name":        parentStep.Name,
		"parent_step_instruction": parentStep.Instruction,
		"parent_step_expectation": parentStep.Expectation,
		"sub_plan_structure":      subPlan.ToText(),
		"replan_reason":           replanReason,
	}

	rendered, err := tmpl.Render(templateData)
	if err != nil {
		return false, "", fmt.Errorf("failed to render escalation prompt: %w", err)
	}

	// Use judge to determine escalation
	// The escalation prompt uses the same JSON schema as judge, but interprets:
	// - "replan" verdict = escalate to parent (structural issue)
	// - "pass" or "fail" verdict = local replan is fine
	jr, err := e.Judge.Judge(ctx, JudgeInput{
		Objective:   objective,
		StepName:    parentStep.Name,
		Instruction: parentStep.Instruction,
		Expectation: parentStep.Expectation,
		Output:      fmt.Sprintf("Sub-plan execution requested replan: %s", replanReason),
		Context:     rendered,
	})

	if err != nil {
		return false, "", err
	}

	// Semantic mapping: "replan" verdict in escalation context means "escalate to parent"
	// "pass" or "fail" means "local replan is fine"
	shouldEscalate := jr.Ruling == VerdictReplan

	return shouldEscalate, jr.Justification, nil
}

// generateSubPlanSummary creates a concise summary of sub-plan execution results.
func (e *PlanExecutor) generateSubPlanSummary(subReport *ExecutionReport) string {
	if subReport == nil {
		return "Sub-plan execution completed."
	}

	var parts []string
	parts = append(parts, fmt.Sprintf("Sub-plan executed successfully in %s.", subReport.Duration()))
	parts = append(parts, fmt.Sprintf("Completed %d step(s).", len(subReport.Steps)))

	// Include key results from steps
	if len(subReport.Steps) > 0 {
		parts = append(parts, "Key results:")
		for i, stepExec := range subReport.Steps {
			if i >= maxStepsInSubPlanSummary {
				parts = append(parts, fmt.Sprintf("  ... and %d more step(s)", len(subReport.Steps)-maxStepsInSubPlanSummary))
				break
			}
			if stepExec.FinalVerdict == VerdictPass && len(stepExec.Attempts) > 0 {
				lastAttempt := stepExec.Attempts[len(stepExec.Attempts)-1]
				// Extract first line or first 100 chars of output as summary
				outputLines := strings.Split(lastAttempt.Output, "\n")
				summary := outputLines[0]
				if len(summary) > 100 {
					summary = summary[:100] + "..."
				}
				parts = append(parts, fmt.Sprintf("  - %s: %s", stepExec.StepName, summary))
			}
		}
	}

	return strings.Join(parts, "\n")
}
