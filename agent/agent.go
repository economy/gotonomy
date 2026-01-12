package agent

import (
	"fmt"
	"time"

	"github.com/hlfshell/gotonomy/model"
	"github.com/hlfshell/gotonomy/tool"
	"github.com/hlfshell/gotonomy/utils/semver"
)

const SessionKey = "session"

// constants for metrics (asmith)
const (
	MetricIterations = "iterations"
	MetricToolCalls  = "tool_calls"
)

// PrepareInput converts tool arguments and the current Session into
// a set of model messages for the next LLM call.
type PrepareInput func(args tool.Arguments, sess *Session) ([]model.Message, error)

// ResponseParser parses the final LLM text output into a typed value or
// returns an error if parsing fails.
type ResponseParser func(output string) (any, error)

const (
	StopOnFirstToolError string = "stop_on_first_error"
	PassErrorsToModel    string = "pass_errors_to_model"
	FunctionOnError      string = "function_on_error"
)

type AgentConfig struct {
	MaxSteps          int           `json:"max_iterations"`   // if 0, no max iterations
	Timeout           time.Duration `json:"timeout"`          // if 0, no timeout
	MaxToolWorkers    int           `json:"max_tool_workers"` // if 0, no max tool workers
	ToolErrorHandling string        `json:"error_handling"`   // one of StopOnFirstToolError, PassErrorsToModel, FunctionOnError
	// If ToolErrorHandling is FunctionOnError, this function is called to handle the error
	// The function accepts the tool.ResultInterface and returns either a  new tool.ResultInterface
	// or an error to stringify and pass to the model for the tool's failure. Note that the ResultInterface
	// can optionally still contain the error, allowing default parsing to handle it.
	OnToolErrorFunction func(tool.ResultInterface) (tool.ResultInterface, error) `json:"-"`
}

// just a helper function to validate the config and show why it failed if it does (asmith)
func (c *AgentConfig) Validate() error {
	validHandling := map[string]bool{
		StopOnFirstToolError: true,
		PassErrorsToModel:    true,
		FunctionOnError:      true,
	}
	if !validHandling[c.ToolErrorHandling] {
		return fmt.Errorf("invalid ToolErrorHandling: %s", c.ToolErrorHandling)
	}
	if c.ToolErrorHandling == FunctionOnError && c.OnToolErrorFunction == nil {
		return fmt.Errorf("OnToolErrorFunction required when ToolErrorHandling is FunctionOnError")
	}
	return nil
}

func (c *AgentConfig) IterationChecker() func(session *Session) error {
	return func(session *Session) error {
		if c.MaxSteps > 0 && len(session.Steps()) >= c.MaxSteps {
			return fmt.Errorf("exceeded max steps of %d", c.MaxSteps)
		}
		if c.Timeout > 0 && session.Duration() > c.Timeout {
			return fmt.Errorf("exceeded timeout of %s", c.Timeout)
		}
		return nil
	}
}

// Agent is a simple expandable type of tool that utilizes an LLM
// to accomplish a task. It implements tool.Tool directly so it can be
// called as a child tool from other agents.
type Agent struct {
	// id is the globally unique identifier of the agent (e.g., "hlfshell/my_agent")
	id string
	// name is the human-readable name of the agent (can have overlaps).
	// Following function names is recommended to be both human readable and
	// more likely to be utilized by the model correctly.
	name string
	// description is a human readable description of the agent.
	description string
	// parameters is the list of parameters the agent accepts.
	parameters []tool.Parameter
	// model is the language model to use. (Required)
	model model.Model
	// tools is the registry of tools the agent can call.
	tools map[string]tool.Tool
	// toolOrder preserves insertion order for deterministic tool presentation
	toolOrder []string

	// prepareInput converts arguments + session into model messages.
	prepareInput PrepareInput
	// parseResponse parses the final assistant text into a typed result.
	parseResponse ResponseParser

	// extractResult inspects the full Session and decides whether the agent
	// should stop iterating, optionally returning a typed result and feedback
	// messages to feed into the next iteration.
	extractResult ExtractResult

	config AgentConfig
}

// NewAgent creates a new agent with the given name, description, and model.
// Additional configuration can be provided via AgentOption functions.
//
// Example:
//
//	agent := agent.NewAgent(
//	    "my_agent",
//	    "Performs calculations",
//	    myModel,
//	    agent.WithPrompt("You are a helpful calculator"),
//	    agent.WithTools(tool1, tool2),
//	)
func NewAgent(
	name, description string,
	model model.Model,
	opts ...AgentOption,
) *Agent {
	// Create agent with sensible defaults - default parameter is "input"
	defaultParams := []tool.Parameter{
		tool.NewParameter[string](
			"input",
			"The input for the agent",
			true,
			"",
			func(v string) (string, error) { return v, nil },
		),
	}

	// Generate a globally unique ID from the name if not provided
	// Use a default prefix to ensure uniqueness
	agentID := fmt.Sprintf("agent/%s", name)

	a := &Agent{
		id:            agentID,
		name:          name,
		description:   description,
		parameters:    defaultParams,
		model:         model,
		tools:         make(map[string]tool.Tool),
		toolOrder:     []string{}, // Tools presented in the order the user specified them, rather than random order or other (asmith)
		prepareInput:  DefaultArgumentsToMessages,
		parseResponse: DefaultResponseParser,
		extractResult: nil,
		config:        DefaultAgentConfig,
	}

	// Apply all options
	for _, opt := range opts {
		opt(a)
	}

	if err := a.config.Validate(); err != nil {
		panic(fmt.Sprintf("invalid agent config: %v", err))
	}

	// If no custom extractor was provided, derive a default one from the
	// configured parser. This keeps the developer API simple: providing a
	// ResponseParser is enough to get structured results.
	if a.extractResult == nil {
		a.extractResult = ExtractorFromParser(a.parseResponse)
	}

	return a
}

func (a *Agent) ID() string {
	return a.id
}

func (a *Agent) Version() semver.SemVer {
	return semver.SemVer{} // Default version for agents
}

func (a *Agent) Name() string {
	return a.name
}

func (a *Agent) Description() string {
	return a.description
}

// Parameters returns the list of parameters for the agent.
func (a *Agent) Parameters() []tool.Parameter {
	// Preserve declaration order; return a shallow copy for encapsulation
	result := make([]tool.Parameter, len(a.parameters))
	copy(result, a.parameters)
	return result
}

// Execute executes the agent with the given arguments and returns a result.
// This method implements the tool.Tool interface, allowing agents to be used as tools.
// Errors are returned as part of the ResultInterface, not as a separate error.
//
// The execution loop:
//  1. Prepare a tool.Context and mark stats started/finished.
//  2. Load or create a Session from the context-scoped ledger.
//  3. Repeatedly build messages, call the model, handle tool calls, and
//     either continue or return the final parsed result.
func (a *Agent) Execute(ctx *tool.Context, args tool.Arguments) tool.ResultInterface {
	// 1) Ensure we have a proper context for this agent call.
	ctx = tool.PrepareContext(ctx, a, args)
	ctx.Stats().MarkStarted()
	defer ctx.Stats().MarkFinished()

	// 2) Start our session for internal agent looping
	// Try to load existing session from context, or create new one
	sessionLedger := ctx.Data()
	session := NewSession(sessionLedger)
	// When this function leaves, we save the current
	// state of the session to our context's scoped
	// data ledger.
	// TODO - this was done due to the ledger interface on
	// the context, but since that's changing, this odd
	// code smell can be reworked to just write it outright
	defer ctx.Data().SetData(SessionKey, session)

	// 3) Get the iteration checker from config
	shouldContinue := a.config.IterationChecker()

	// Main iteration loop - continues until checker returns false
	for {
		// Check if we should continue before starting this iteration
		if err := shouldContinue(session); err != nil {
			return tool.NewError(err)
		}

		ctx.Stats().Incr(MetricIterations)

		// 1) Build messages from args + session.
		messages, err := a.prepareInput(args, session)
		if err != nil {
			return tool.NewError(fmt.Errorf("building messages: %w", err))
		}

		// 2) Create Step.
		step := NewStep(messages)

		// 3) Call model.
		resp, err := a.model.Complete(ctx, model.CompletionRequest{
			Messages: messages,
			Tools:    a.toolsSlice(),
			Config:   model.ModelConfig{},
		})

		if err != nil {
			// Record error in session and return an error result.
			step.SetResponse(Response{
				Output: model.Message{
					Role:    model.RoleAssistant,
					Content: "",
				},
				ToolCalls: nil,
				Error:     err.Error(),
			})
			session.AddStep(step)
			return tool.NewError(err)
		}

		// 4) Attach response to step & session.
		step.SetResponse(ResponseFromModel(resp))
		session.AddStep(step)

		// Track tool calls via ctx metrics.
		if len(resp.ToolCalls) > 0 {
			ctx.Stats().Add(MetricToolCalls, int64(len(resp.ToolCalls)))
			// Execute tools before making any extraction decisions.
			// Some extractors may depend on tool outputs being present
			// in the session's conversation.
			if err := a.handleToolCalls(ctx, session, step); err != nil {
				return tool.NewError(err)
			}
		}

		decision := a.extractResult(a, ctx, session)
		if decision.Err != nil {
			return tool.NewError(decision.Err)
		}

		// Append any feedback messages so they are included in the next
		// iteration's step.
		for _, msg := range decision.Feedback {
			session.AppendToolMessage(msg)
		}

		if !decision.Done {
			// Continue iterating; extractor has not reached a terminal state.
			continue
		}

		// Terminal state reached - determine the final result to return.
		result := decision.Result
		if result == nil {
			// Fall back to the last assistant message text.
			last := session.LastStep()
			if last != nil {
				result = last.GetResponse().Output.Content
			}
		}

		if len(decision.Warnings) > 0 {
			ctx.Stats().Set("agent_extract_warnings", decision.Warnings)
		}

		return tool.NewOK(result)
	}
}

func (a *Agent) toolsSlice() []tool.Tool {
	if len(a.tools) == 0 {
		return nil
	}

	result := make([]tool.Tool, 0, len(a.toolOrder))
	for _, name := range a.toolOrder {
		if t, ok := a.tools[name]; ok {
			result = append(result, t)
		}
	}
	return result
}

// ResponseFromModel converts a model.CompletionResponse into an agent Response.
func ResponseFromModel(resp model.CompletionResponse) Response {
	return Response{
		Output: model.Message{
			Role:    model.RoleAssistant,
			Content: resp.Text,
		},
		ToolCalls: resp.ToolCalls,
	}
}

// T is a typed wrapper around Agent that implements tool.Typed[In, Out].
// This allows agents to be used with typed input/output while maintaining
// compatibility with the untyped Tool interface.
type T[In, Out any] struct {
	*Agent
	toArgs func(In) (tool.Arguments, error)
}

// Run executes the agent with typed input and returns typed output.
func (t *T[In, Out]) Run(ctx *tool.Context, input In) (Out, error) {
	args, err := t.toArgs(input)
	if err != nil {
		var zero Out
		return zero, err
	}

	res := t.Agent.Execute(ctx, args)
	if res.Errored() {
		var zero Out
		return zero, res.GetError()
	}

	result := res.GetResult()
	if typed, ok := result.(Out); ok {
		return typed, nil
	}
	var zero Out
	return zero, fmt.Errorf("type mismatch: agent returned %T, expected %s", result, tool.Type[Out]())
}

// Unwrap returns the underlying untyped Tool interface.
func (t *T[In, Out]) Unwrap() tool.Tool {
	return t.Agent
}

// NewT creates a typed agent wrapper that implements tool.Typed[In, Out].
// The toArgs function converts typed input to tool.Arguments for the agent.
func NewT[In, Out any](
	agent *Agent,
	toArgs func(In) (tool.Arguments, error),
) *T[In, Out] {
	return &T[In, Out]{
		Agent:  agent,
		toArgs: toArgs,
	}
}

// NewTypedAgent creates a typed agent directly, combining NewAgent and NewT into a single call.
// This avoids the need to create an untyped agent and then wrap it.
func NewTypedAgent[In, Out any](
	name, description string,
	model model.Model,
	toArgs func(In) (tool.Arguments, error),
	opts ...AgentOption,
) *T[In, Out] {
	agent := NewAgent(name, description, model, opts...)
	return NewT[In, Out](agent, toArgs)
}

// stubbing GenerateToolWrapper, which  generates a tool wrapper for the given type - used in main.go (asmith)
func GenerateToolWrapper(typeName, packageName, goFile string) (string, error) {
	return fmt.Sprintf(`// Code generated by gentool. DO NOT EDIT.
package %s

import (
	"github.com/hlfshell/gotonomy/tool"
)

// %sTool wraps %s as a tool.
type %sTool struct {
	tool.Tool
}

// New%sTool creates a new tool wrapper for %s.
func New%sTool(t tool.Tool) *%sTool {
	return &%sTool{Tool: t}
}
`, packageName, typeName, typeName, typeName, typeName, typeName, typeName, typeName), nil
}
