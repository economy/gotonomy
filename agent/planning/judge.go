package planning

import (
	"encoding/json"
	"fmt"

	"github.com/hlfshell/gotonomy/agent"
	"github.com/hlfshell/gotonomy/assets"
	"github.com/hlfshell/gotonomy/model"
	"github.com/hlfshell/gotonomy/parser"
	"github.com/hlfshell/gotonomy/prompt"
	"github.com/hlfshell/gotonomy/tool"
)

// Ruling is the judge's decision for a step.
type Ruling string

const (
	VerdictPass   Ruling = "pass"
	VerdictFail   Ruling = "fail"
	VerdictReplan Ruling = "replan"
)

func (v Ruling) Validate() error {
	switch v {
	case VerdictPass, VerdictFail, VerdictReplan:
		return nil
	default:
		return fmt.Errorf("invalid verdict %q", string(v))
	}
}

// Verdict is the structured output of the judge agent.
type Verdict struct {
	Ruling        Ruling `json:"verdict"`
	Justification string `json:"justification"`
	SuggestedFix  string `json:"suggested_fix,omitempty"`
}

func (r Verdict) Validate() error {
	if err := r.Ruling.Validate(); err != nil {
		return err
	}
	if r.Justification == "" {
		return fmt.Errorf("justification is required")
	}
	return nil
}

// PlanJudge is the default implementation of Judge that uses an LLM-based agent.
// It implements the Judge interface by wrapping a typed gotonomy agent.
type PlanJudge struct {
	agent          tool.Typed[JudgeInput, Verdict]
	promptTemplate *prompt.Template
}

// Judge implements the Judge interface by calling the underlying typed agent.
func (j *PlanJudge) Judge(ctx *tool.Context, input JudgeInput) (Verdict, error) {
	return j.agent.Run(ctx, input)
}

// NewPlanJudge constructs an LLM-based judge as a typed gotonomy agent.
// This is the default judge, with no specific tools available for its use
// or encoded knowledge about its task beyond the initial ask and context around
// tools and outputs.
//
// If a more specialized judge is needed, you can create your own as long as it
// implements the Judge interface.
//
// This judge does NOT use tools, but it does know about which tools were avaialable
// to the executor at this point. It outputs strict JSON for a Verdict.
// TODO - we should be able to set the prompt
func NewPlanJudge(m model.Model) *PlanJudge {
	// Parser for typed output with validation
	verdictParser := agent.ToResponseParser(parser.NewJSONTypedParser[Verdict](func(v Verdict) error {
		return v.Validate()
	}))

	// Load prompt template once for caching (asmith)
	tmpl, err := assets.LoadPrompt("judge.prompt")
	if err != nil {
		panic(fmt.Sprintf("failed to load judge prompt: %v", err))
	}

	// Pass JudgeInput as "input" key so WithArgumentsToMessages can access it
	typedJudge := agent.NewTypedAgent[JudgeInput, Verdict](
		"judge",
		"Judges whether a step output satisfies its expectation; returns pass|fail|replan with justification.",
		m,
		func(in JudgeInput) (tool.Arguments, error) {
			return tool.Arguments{"input": in}, nil
		},
		agent.WithArgumentsToMessages(func(args tool.Arguments, sess *agent.Session) ([]model.Message, error) {
			// Replay conversation if we already have iterations (for multi-turn support).
			if sess != nil && len(sess.Steps()) > 0 {
				return sess.Conversation(), nil
			}

			// First iteration: extract JudgeInput from arguments and build prompt
			input, ok := args["input"].(JudgeInput)
			if !ok {
				// Fallback: reconstruct from individual fields if "input" key doesn't exist
				input = FromArguments(args)
			}

			rendered, err := tmpl.Render(map[string]any{
				"objective":   input.Objective,
				"step_name":   input.StepName,
				"instruction": input.Instruction,
				"expectation": input.Expectation,
				"output":      input.Output,
				"context":     input.Context,
			})
			if err != nil {
				return nil, fmt.Errorf("failed to render judge prompt: %w", err)
			}
			return []model.Message{
				{
					Role:    model.RoleSystem,
					Content: rendered,
				},
			}, nil
		}),
		agent.WithParameters([]tool.Parameter{
			tool.NewParameter[JudgeInput](
				"input",
				`A struct of strings, consisting of:
- objective
- step_name
- instruction
- expectation
- output
- context`,
				true,
				JudgeInput{},
				func(in JudgeInput) (string, error) {
					b, err := json.Marshal(in)
					if err != nil {
						return "", err
					}
					return string(b), nil
				}),
		}),
		agent.WithExtractor(agent.ExtractorFromParser(verdictParser)),
		agent.WithParser(verdictParser),
	)

	return &PlanJudge{
		agent:          typedJudge,
		promptTemplate: tmpl,
	}
}
