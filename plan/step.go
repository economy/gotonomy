package plan

import (
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// Step represents a single step in a plan.
type Step struct {
	// ID is a unique identifier for the step.
	ID string
	// Name is the name of the step.
	Name string
	// Instruction is the instruction for executing this step.
	Instruction string
	// Expectation describes what is expected from this step.
	Expectation string
	// Dependencies is a list of pointers to steps that must be completed before this step can execute.
	// If empty, the step has no dependencies and can execute immediately.
	Dependencies []*Step
	// Plan is an optional nested plan that this step contains
	Plan *Plan
	// Inputs is map explaining what the step expects to be passed from prior steps.
	// It can be empty for just accepting whatever (especially the first step). This is to
	// prevent huge dumps of data in progressive steps. The keys are the parameter names, to
	// be unique for the entire plan, and the values are the parameter descriptions.
	Inputs map[string]string
	// Outputs is a map explaining what the step will return. This is parsed out and
	// passed as a name variable.
	Outputs map[string]string
	// Tools is a list of tool names that the step can use, pulled from the tools mentioned
	// to the planner. It is assumed these match. If nil, the step is assumed to have no tools.
	Tools []string
}

// NewStep creates a new step with the given parameters. If id is empty, a new UUID is generated.
func NewStep(
	id,
	name,
	instruction,
	expectation string,
	dependencies []*Step,
	plan *Plan,
	inputs map[string]string,
	outputs map[string]string,
	tools []string,
) Step {
	if id == "" {
		id = uuid.New().String()
	}
	return Step{
		ID:           id,
		Name:         name,
		Instruction:  instruction,
		Expectation:  expectation,
		Dependencies: dependencies,
		Plan:         plan,
		Inputs:       inputs,
		Outputs:      outputs,
		Tools:        tools,
	}
}

// AllDependenciesSatisfied checks if all dependencies for this step are satisfied.
func (s *Step) AllDependenciesSatisfied(completedSteps map[string]bool) bool {
	// If there are no dependencies, the step is ready to execute
	if len(s.Dependencies) == 0 {
		return true
	}
	// Check that all dependencies are completed
	for _, dep := range s.Dependencies {
		if dep == nil {
			return false
		}
		if !completedSteps[dep.ID] {
			return false
		}
	}
	return true
}

// ToText returns a human-friendly text representation of the step.
func (s *Step) ToText() string {
	if s == nil {
		return ""
	}

	var parts []string
	parts = append(parts, s.Name)
	parts = append(parts, fmt.Sprintf("  ID: %s", s.ID))
	parts = append(parts, fmt.Sprintf("  Instruction: %s", s.Instruction))
	parts = append(parts, fmt.Sprintf("  Expected: %s", s.Expectation))

	if len(s.Inputs) > 0 {
		parts = append(parts, "  Inputs:")
		for name, description := range s.Inputs {
			parts = append(parts, fmt.Sprintf("    %s: %s", name, description))
		}
	}

	if len(s.Outputs) > 0 {
		parts = append(parts, "  Outputs:")
		for name, description := range s.Outputs {
			parts = append(parts, fmt.Sprintf("    %s: %s", name, description))
		}
	}

	if len(s.Tools) > 0 {
		parts = append(parts, fmt.Sprintf("  Tools: %s", strings.Join(s.Tools, ", ")))
	}

	if len(s.Dependencies) > 0 {
		depNames := make([]string, 0, len(s.Dependencies))
		for _, dep := range s.Dependencies {
			if dep != nil {
				depNames = append(depNames, fmt.Sprintf("%s (%s)", dep.Name, dep.ID))
			}
		}
		parts = append(parts, fmt.Sprintf("  Depends on: %s", strings.Join(depNames, ", ")))
	}

	if s.Plan != nil {
		parts = append(parts, "  Contains sub-plan:")
		subParts := strings.Split(s.Plan.ToText(), "\n")
		for _, line := range subParts {
			if line != "" {
				parts = append(parts, "    "+line)
			}
		}
	}

	return strings.Join(parts, "\n")
}

// stepSerializable is a serializable version of Step that uses dependency IDs instead of pointers.
// It serves as a helper object for inbetween state for easier serialization.
type stepSerializable struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Instruction  string            `json:"instruction"`
	Expectation  string            `json:"expectation"`
	Dependencies []string          `json:"dependencies"`
	SubPlan      *planSerializable `json:"sub_plan,omitempty"`
	Inputs       map[string]string `json:"inputs,omitempty"`
	Outputs      map[string]string `json:"outputs,omitempty"`
	Tools        []string          `json:"tools,omitempty"`
}

func (s *Step) toSerializable() *stepSerializable {
	if s == nil {
		return nil
	}

	deps := make([]string, len(s.Dependencies))
	for j, dep := range s.Dependencies {
		if dep != nil {
			deps[j] = dep.ID
		}
	}

	var subPlan *planSerializable
	if s.Plan != nil {
		subPlan = s.Plan.toSerializable()
	}

	return &stepSerializable{
		ID:           s.ID,
		Name:         s.Name,
		Instruction:  s.Instruction,
		Expectation:  s.Expectation,
		Dependencies: deps,
		SubPlan:      subPlan,
		Inputs:       s.Inputs,
		Outputs:      s.Outputs,
		Tools:        s.Tools,
	}
}

// fromSerializableStep creates a Step from its serializable representation.
// stepMap is used to resolve dependency IDs to step pointers.
func fromSerializableStep(ss *stepSerializable, stepMap map[string]*Step) (*Step, error) {
	if ss == nil {
		return nil, nil
	}

	step := &Step{
		ID:           ss.ID,
		Name:         ss.Name,
		Instruction:  ss.Instruction,
		Expectation:  ss.Expectation,
		Dependencies: make([]*Step, len(ss.Dependencies)),
		Plan:         nil, // Will be set below
		Inputs:       ss.Inputs,
		Outputs:      ss.Outputs,
		Tools:        ss.Tools,
	}

	// Set up dependencies using stepMap (if available)
	if stepMap != nil {
		for j, depID := range ss.Dependencies {
			dep, ok := stepMap[depID]
			if !ok {
				return nil, fmt.Errorf("dependency step ID not found: %s", depID)
			}
			step.Dependencies[j] = dep
		}
	}

	// Set up sub-plan recursively
	if ss.SubPlan != nil {
		subPlan, err := fromSerializablePlan(ss.SubPlan)
		if err != nil {
			return nil, fmt.Errorf("failed to deserialize sub-plan for step %s: %w", ss.ID, err)
		}
		step.Plan = subPlan
	}

	return step, nil
}
