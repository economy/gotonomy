package planning

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/hlfshell/gotonomy/plan"
)

// Fact represents a fact extracted from a step output.
type Fact struct {
	Key    string
	Value  string
	StepID string
}

// extractFacts extracts facts from step output using the convention "FACT: key = value".
// Handles various formats: "FACT: key = value", "FACT:key=value", etc.
func extractFacts(output string, stepID string) []Fact {
	var facts []Fact

	// Pattern to match: FACT: (optional whitespace) key (optional whitespace) = (optional whitespace) value
	// Handles: "FACT: key = value", "FACT:key=value", "FACT: key=value", etc.
	pattern := regexp.MustCompile(`(?i)FACT\s*:\s*([^\s=]+)\s*=\s*(.+)`)
	lines := strings.Split(output, "\n")

	for _, line := range lines {
		matches := pattern.FindStringSubmatch(line)
		if len(matches) == 3 {
			key := strings.TrimSpace(matches[1])
			value := strings.TrimSpace(matches[2])
			if key != "" && value != "" {
				facts = append(facts, Fact{
					Key:    key,
					Value:  value,
					StepID: stepID,
				})
			}
		}
	}

	return facts
}

// buildConsistencyContext builds context about prior facts and potential conflicts for the judge.
func (e *PlanExecutor) buildConsistencyContext(step *plan.Step, dependencyOutputs []DependencyOutput, facts map[string]Fact) string {
	var contextParts []string

	// Collect authoritative facts from dependencies
	if len(dependencyOutputs) > 0 {
		authoritativeFacts := []string{}
		conflictingFacts := []string{}

		// Check each dependency for authoritative role or facts
		for _, dep := range dependencyOutputs {
			// Extract facts from dependency output
			depFacts := extractFacts(dep.Output, dep.StepID)

			for _, fact := range depFacts {
				// Check if this fact already exists
				if existingFact, exists := facts[fact.Key]; exists {
					if existingFact.Value != fact.Value {
						conflictingFacts = append(conflictingFacts,
							fmt.Sprintf("Fact '%s' has conflicting values: existing=%s (from step %s), new=%s (from step %s)",
								fact.Key, existingFact.Value, existingFact.StepID, fact.Value, fact.StepID))
					}
				} else {
					// New fact from authoritative step
					authoritativeFacts = append(authoritativeFacts,
						fmt.Sprintf("%s = %s (from step %s)", fact.Key, fact.Value, fact.StepID))
				}
			}
		}

		if len(authoritativeFacts) > 0 {
			contextParts = append(contextParts, "Prior authoritative facts:")
			contextParts = append(contextParts, strings.Join(authoritativeFacts, "\n"))
		}

		if len(conflictingFacts) > 0 {
			contextParts = append(contextParts, "\nConflicting values detected:")
			contextParts = append(contextParts, strings.Join(conflictingFacts, "\n"))
		}
	}

	// Also check existing facts in registry for potential conflicts
	if len(facts) > 0 && len(contextParts) == 0 {
		// If no dependency facts but registry has facts, mention them
		factList := []string{}
		for key, fact := range facts {
			factList = append(factList, fmt.Sprintf("%s = %s (from step %s)", key, fact.Value, fact.StepID))
		}
		if len(factList) > 0 {
			contextParts = append(contextParts, "Existing facts in registry:")
			contextParts = append(contextParts, strings.Join(factList, "\n"))
		}
	}

	if len(contextParts) == 0 {
		return ""
	}

	return strings.Join(contextParts, "\n")
}
