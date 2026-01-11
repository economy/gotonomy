package plan

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Plan represents a plan made up of steps.
type Plan struct {
	// ID is a unique identifier for the plan.
	ID string
	// Steps is the list of steps in the plan.
	Steps []Step
	// CreatedAt is when the plan was created.
	CreatedAt time.Time
	// RevisionDiff contains the diff from the previous plan if this is a revision/replan.
	// The diff's FromPlanID field contains the ID of the previous plan.
	// If nil, this is the original plan.
	RevisionDiff *PlanDiff
}

// NewPlan creates a new plan with the given ID. If id is empty, a new UUID is generated.
func NewPlan(id string) *Plan {
	if id == "" {
		id = uuid.New().String()
	}
	return &Plan{
		ID:           id,
		Steps:        []Step{},
		CreatedAt:    time.Now(),
		RevisionDiff: nil,
	}
}

// AddStep adds a step to the plan.
func (p *Plan) AddStep(step Step) {
	p.Steps = append(p.Steps, step)
}

// FindStep finds a step by ID. Returns a pointer to the step and true if found, or nil and false if not found.
// TODO - the bool is kind of pointless get rid of it. Also should this search sub steps?
func (p *Plan) FindStep(id string) (*Step, bool) {
	for i := range p.Steps {
		if p.Steps[i].ID == id {
			return &p.Steps[i], true
		}
	}
	return nil, false
}

// NextSteps returns all steps that are ready to execute (have no dependencies or all dependencies are satisfied).
func (p *Plan) NextSteps(completedSteps map[string]bool) []*Step {
	var ready []*Step
	for i := range p.Steps {
		if p.Steps[i].AllDependenciesSatisfied(completedSteps) {
			ready = append(ready, &p.Steps[i])
		}
	}
	return ready
}

// Validate validates the plan structure:
// - Checks that all dependency IDs reference existing steps
// - Checks for circular dependencies (basic check)
// - Recursively validates nested sub-plans
func (p *Plan) Validate() error {
	return p.validateRecursive(make(map[string]bool))
}

// validateRecursive validates the plan with a context to track visited plans and prevent infinite recursion.
func (p *Plan) validateRecursive(visitedPlans map[string]bool) error {
	if p == nil {
		return nil
	}

	// Check for circular plan references (plan containing itself through nested steps)
	if visitedPlans[p.ID] {
		return fmt.Errorf("circular plan reference detected: plan %s contains itself", p.ID)
	}
	visitedPlans[p.ID] = true
	defer delete(visitedPlans, p.ID)

	// Build a map of step IDs for quick lookup within this plan
	stepMap := make(map[string]bool)
	for _, step := range p.Steps {
		if step.ID == "" {
			return errors.New("step has empty ID")
		}
		if stepMap[step.ID] {
			return fmt.Errorf("duplicate step ID: %s", step.ID)
		}
		stepMap[step.ID] = true

		// Recursively validate nested sub-plans
		if step.Plan != nil {
			if err := step.Plan.validateRecursive(visitedPlans); err != nil {
				return fmt.Errorf("step %s has invalid sub-plan: %w", step.ID, err)
			}
		}
	}

	// Validate all dependencies reference existing steps in this plan
	for _, step := range p.Steps {
		for _, dep := range step.Dependencies {
			if dep == nil {
				return fmt.Errorf("step %s has nil dependency", step.ID)
			}
			if !stepMap[dep.ID] {
				return fmt.Errorf("step %s has dependency on non-existent step: %s", step.ID, dep.ID)
			}
			// Check for self-dependency
			if dep.ID == step.ID {
				return fmt.Errorf("step %s depends on itself", step.ID)
			}
		}
	}

	// Check for circular dependencies using DFS
	visited := make(map[string]bool)
	recStack := make(map[string]bool)

	var hasCycle func(stepID string) bool
	hasCycle = func(stepID string) bool {
		visited[stepID] = true
		recStack[stepID] = true

		step, _ := p.FindStep(stepID)
		if step == nil {
			recStack[stepID] = false
			return false
		}
		for _, dep := range step.Dependencies {
			if dep == nil {
				continue
			}
			if !visited[dep.ID] {
				if hasCycle(dep.ID) {
					return true
				}
			} else if recStack[dep.ID] {
				return true
			}
		}

		recStack[stepID] = false
		return false
	}

	for _, step := range p.Steps {
		if !visited[step.ID] {
			if hasCycle(step.ID) {
				return fmt.Errorf("circular dependency detected involving step: %s", step.ID)
			}
		}
	}

	return nil
}

// GetExecutionOrder returns steps in a valid execution order (topological sort).
// Returns an error if the plan has circular dependencies or is invalid.
// TODO - why is this needed? I think this is causing us to not run concurrent and
// is legacy code atm.
func (p *Plan) GetExecutionOrder() ([]Step, error) {
	if err := p.Validate(); err != nil {
		return nil, fmt.Errorf("plan validation failed: %w", err)
	}

	// Build dependency graph
	inDegree := make(map[string]int)
	graph := make(map[string][]string)

	// Initialize in-degree for all steps
	for _, step := range p.Steps {
		inDegree[step.ID] = 0
		graph[step.ID] = []string{}
	}

	// Build graph and calculate in-degrees
	for _, step := range p.Steps {
		for _, dep := range step.Dependencies {
			if dep == nil {
				continue
			}
			graph[dep.ID] = append(graph[dep.ID], step.ID)
			inDegree[step.ID]++
		}
	}

	// Topological sort using Kahn's algorithm
	var queue []string
	var result []Step

	// Find all steps with no dependencies
	for _, step := range p.Steps {
		if inDegree[step.ID] == 0 {
			queue = append(queue, step.ID)
		}
	}

	// Process queue
	for len(queue) > 0 {
		currentID := queue[0]
		queue = queue[1:]

		step, _ := p.FindStep(currentID)
		if step != nil {
			result = append(result, *step)
		}

		// Reduce in-degree of dependent steps
		for _, dependentID := range graph[currentID] {
			inDegree[dependentID]--
			if inDegree[dependentID] == 0 {
				queue = append(queue, dependentID)
			}
		}
	}

	// Check if all steps were processed (should be if no cycles)
	if len(result) != len(p.Steps) {
		return nil, errors.New("circular dependency detected: cannot determine execution order")
	}

	return result, nil
}

// GetAllSteps returns all steps in the plan and all nested sub-plans, flattened.
// The result includes steps from the current plan and all nested sub-plans at any depth.
// TODO - only used in tests - might need to get rid of it.
func (p *Plan) GetAllSteps() []*Step {
	var allSteps []*Step
	p.collectStepsRecursive(&allSteps)
	return allSteps
}

// collectStepsRecursive is a helper that recursively collects all steps from the plan and nested sub-plans.
// TODO - if we remove GetAllSteps, we can remove this.
func (p *Plan) collectStepsRecursive(collector *[]*Step) {
	if p == nil {
		return
	}

	for i := range p.Steps {
		*collector = append(*collector, &p.Steps[i])
		// Recursively collect steps from sub-plans
		if p.Steps[i].Plan != nil {
			p.Steps[i].Plan.collectStepsRecursive(collector)
		}
	}
}

// GetMaxDepth returns the maximum nesting depth of the plan.
// A plan with no nested sub-plans has depth 1.
// TODO - again, only used in tests. probably worth removing
func (p *Plan) GetMaxDepth() int {
	if p == nil {
		return 0
	}

	maxDepth := 1
	for _, step := range p.Steps {
		if step.Plan != nil {
			subDepth := step.Plan.GetMaxDepth() + 1
			if subDepth > maxDepth {
				maxDepth = subDepth
			}
		}
	}
	return maxDepth
}

// planSerializable is a serializable version of Plan that uses step IDs instead of pointers.
// This is used for JSON marshaling/unmarshaling to make serialization possible; an inbetween
// state to act as a helper object
type planSerializable struct {
	ID           string             `json:"id"`
	Steps        []stepSerializable `json:"steps"`
	CreatedAt    time.Time          `json:"created_at"`
	RevisionDiff *PlanDiff          `json:"revision_diff,omitempty"`
}

// toSerializable converts a Plan to its serializable representation.
func (p *Plan) toSerializable() *planSerializable {
	if p == nil {
		return nil
	}

	steps := make([]stepSerializable, len(p.Steps))
	for i := range p.Steps {
		ss := p.Steps[i].toSerializable()
		if ss != nil {
			steps[i] = *ss
		}
	}

	return &planSerializable{
		ID:           p.ID,
		Steps:        steps,
		CreatedAt:    p.CreatedAt,
		RevisionDiff: p.RevisionDiff,
	}
}

// fromSerializablePlan creates a Plan from its serializable representation.
func fromSerializablePlan(ps *planSerializable) (*Plan, error) {
	if ps == nil {
		return nil, nil
	}

	plan := &Plan{
		ID:           ps.ID,
		Steps:        make([]Step, len(ps.Steps)),
		CreatedAt:    ps.CreatedAt,
		RevisionDiff: nil,
	}

	// First, create all steps without dependencies (stepMap is nil)
	// This allows us to build a stepMap before resolving dependencies
	for i, ss := range ps.Steps {
		step, err := fromSerializableStep(&ss, nil)
		if err != nil {
			return nil, fmt.Errorf("failed to deserialize step %s: %w", ss.ID, err)
		}
		plan.Steps[i] = *step
	}

	// Build a map of step IDs to step pointers
	stepMap := make(map[string]*Step)
	for i := range plan.Steps {
		stepMap[plan.Steps[i].ID] = &plan.Steps[i]
	}

	// Now resolve dependencies using the stepMap
	for i, ss := range ps.Steps {
		deps := make([]*Step, len(ss.Dependencies))
		for j, depID := range ss.Dependencies {
			dep, ok := stepMap[depID]
			if !ok {
				return nil, fmt.Errorf("dependency step ID not found: %s", depID)
			}
			deps[j] = dep
		}
		plan.Steps[i].Dependencies = deps
	}

	// Handle revision diff
	plan.RevisionDiff = ps.RevisionDiff

	return plan, nil
}

// MarshalJSON implements json.Marshaler for Plan.
func (p *Plan) MarshalJSON() ([]byte, error) {
	return json.Marshal(p.toSerializable())
}

// UnmarshalJSON implements json.Unmarshaler for Plan.
func (p *Plan) UnmarshalJSON(data []byte) error {
	var ps planSerializable
	if err := json.Unmarshal(data, &ps); err != nil {
		return err
	}

	deserialized, err := fromSerializablePlan(&ps)
	if err != nil {
		return err
	}

	// TODO - this assignment can be problematic I think?
	*p = *deserialized
	return nil
}

// AddStepByID adds a step to the plan and sets up dependencies by step IDs.
// This is a convenience method for building plans from serialized data.
// If subPlan is provided, it will be attached to the step.
// TODO - is this needed? test only.
func (p *Plan) AddStepByID(id, name, instruction, expectation string, dependencyIDs []string, subPlan *Plan) error {
	// Create the step
	step := Step{
		ID:           id,
		Name:         name,
		Instruction:  instruction,
		Expectation:  expectation,
		Dependencies: make([]*Step, len(dependencyIDs)),
		Plan:         subPlan,
	}

	// Set up dependencies by finding steps by ID
	for i, depID := range dependencyIDs {
		dep, found := p.FindStep(depID)
		if !found {
			return fmt.Errorf("dependency step not found: %s", depID)
		}
		step.Dependencies[i] = dep
	}

	p.AddStep(step)
	return nil
}

// ToText returns a human-readable text representation of the plan.
func (p *Plan) ToText() string {
	if p == nil {
		return ""
	}

	var parts []string
	parts = append(parts, fmt.Sprintf("Plan: %s", p.ID))
	parts = append(parts, fmt.Sprintf("Created: %s", p.CreatedAt.Format(time.RFC3339)))

	if len(p.Steps) == 0 {
		parts = append(parts, "\nNo steps defined.")
	} else {
		parts = append(parts, fmt.Sprintf("\nSteps (%d):", len(p.Steps)))
		for i, step := range p.Steps {
			parts = append(parts, fmt.Sprintf("\n%d. %s", i+1, step.ToText()))
		}
	}

	return strings.Join(parts, "\n")
}

func (p *Plan) ToFile(filepath string) error {
	if p == nil {
		return fmt.Errorf("plan is nil")
	}
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal plan: %w", err)
	}
	if err := os.WriteFile(filepath, b, 0o644); err != nil {
		return fmt.Errorf("write plan file: %w", err)
	}
	return nil
}

func FromFile(filepath string) (*Plan, error) {
	b, err := os.ReadFile(filepath)
	if err != nil {
		return nil, fmt.Errorf("read plan file: %w", err)
	}
	var p Plan
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, fmt.Errorf("unmarshal plan: %w", err)
	}
	return &p, nil
}

// Tools returns a set of all unique tool names referenced by steps in this plan
// (including nested sub-plans). Returns an empty map if no tools are referenced.
func (p *Plan) Tools() map[string]bool {
	if p == nil {
		return nil
	}
	tools := make(map[string]bool)
	p.collectToolsRecursive(tools)
	return tools
}

// collectToolsRecursive recursively collects all tool names from steps and sub-plans.
func (p *Plan) collectToolsRecursive(tools map[string]bool) {
	if p == nil {
		return
	}
	for i := range p.Steps {
		step := &p.Steps[i]
		// Add tools from this step
		for _, toolName := range step.Tools {
			if toolName != "" {
				tools[toolName] = true
			}
		}
		// Recursively collect from sub-plans
		if step.Plan != nil {
			step.Plan.collectToolsRecursive(tools)
		}
	}
}
