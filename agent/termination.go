package agent

import (
	"fmt"

	"github.com/hlfshell/gotonomy/model"
	"github.com/hlfshell/gotonomy/tool"
)

// ExtractDecision describes the result of running an ExtractResultFunc.
// It unifies three concerns:
//   - Should the agent stop looping? (Done)
//   - What typed value should be returned to the caller? (Result)
//   - What non-fatal issues or refinement feedback should be recorded? (Warnings, FeedbackMessages)
//
// Any fatal error is returned via Err and will cause the agent to abort with an error ResultInterface.
type ExtractDecision struct {
	// Done indicates whether the agent should stop iterating.
	Done bool

	// Result is the final typed value to return when Done is true.
	// It may be nil, in which case the agent will fall back to the
	// last assistant message text as a string.
	Result any

	// Warnings are non-fatal issues associated with the extracted result.
	// These are used to guide the model on unsuccessful tool execution
	// but you don't want to terminate via an error.
	Warnings []string

	// Feedback are messages that should be appended to the Session
	// so the model can see additional guidance on the next iteration when
	// Done is false.
	Feedback []model.Message

	// Err is a fatal error. If non-nil, the agent will abort and return
	// an error ResultInterface to the caller.
	Err error
}

// ExtractResult inspects the current Session and decides whether the
// agent should stop, optionally returning a typed result and feedback
// messages for the next iteration. If another tool/agent is used within,
// utilize the context to make it a child node of the existing agent.
type ExtractResult func(
	agent *Agent,
	ctx *tool.Context,
	session *Session,
) ExtractDecision

// ExtractorFromParser adapts a simple ResponseParser into an ExtractResultFunc.
// It uses the parser to produce a structured result once the last step has
// no outstanding tool calls. This simplistic pattern covers most agent use
// cases and is provided as a batteries-included piece.
//
// On parse errors, the extractor returns Done=false with feedback to guide
// the model. The agent's MaxSteps limit controls the total number of retries.
// It is the responsibility of the agent to decide if/how to utilize the
// feedback to guide the model.
func ExtractorFromParser(
	parser ResponseParser,
) ExtractResult {
	return func(
		agent *Agent,
		ctx *tool.Context,
		session *Session,
	) ExtractDecision {
		last := session.LastStep()
		if last == nil {
			return ExtractDecision{}
		}

		resp := last.GetResponse()
		if len(resp.ToolCalls) > 0 {
			// Still have tool calls to resolve; keep going.
			return ExtractDecision{
				Done: false,
			}
		}

		// Parse the response
		parsed, err := parser(resp.Output.Content)
		if err != nil {
			// Parse failed - return Done=false with feedback to guide the model.
			// MaxSteps at the agent level will control how many retries are allowed.
			return ExtractDecision{
				Done:     false,
				Warnings: []string{fmt.Sprintf("failed to parse response: %v", err)},
				Feedback: []model.Message{
					{
						Role: model.RoleSystem,
						Content: fmt.Sprintf(`Your previous response was invalid and could not be parsed.

Parse error: %v

Please return ONLY valid JSON matching the expected schema. Ensure:
- No markdown code blocks (do not use triple backticks)
- No extra text before or after the JSON
- No trailing commas
- Proper quotes around keys and string values
- Valid JSON syntax

Review the original instructions and return a properly formatted response.`, err),
					},
				},
			}
		}

		// Parse succeeded
		return ExtractDecision{
			Done:   true,
			Result: parsed,
		}
	}
}
