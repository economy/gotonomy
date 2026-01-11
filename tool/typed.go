package tool

import (
	"fmt"
)

// Typed represents a tool or agent that can be called with typed input/output.
// This allows tools and agents wrapped in T to be used interchangeably.
type Typed[In, Out any] interface {
	// Run executes the tool/agent with typed input and returns typed output.
	Run(ctx *Context, input In) (Out, error)

	// Unwrap returns the underlying untyped Tool where needed.
	Unwrap() Tool
}

// T is a typed wrapper around Tool to simplify dev usage of tools
// without breaking the Execute interface promise that agents internally
// utilize.
//
// T embeds Tool and thus acts as a tool in all expected ways.
type T[In, Out any] struct {
	Tool
	toArgs func(In) (Arguments, error)
}

// Run executes the tool with typed input and returns typed output.
func (t *T[In, Out]) Run(ctx *Context, input In) (Out, error) {
	args, err := t.toArgs(input)
	if err != nil {
		var zero Out
		return zero, err
	}

	res := t.Tool.Execute(ctx, args)
	if res.Errored() {
		var zero Out
		return zero, res.GetError()
	}

	// Extract typed result from ResultInterface
	if typed, ok := res.GetResult().(Out); ok {
		return typed, nil
	} else {
		var zero Out
		return zero, fmt.Errorf("tool returned unexpected type %T, expected %v", res.GetResult(), Type[Out]())
	}
}

// Unwrap returns the underlying untyped Tool interface.
func (t *T[In, Out]) Unwrap() Tool {
	return t.Tool
}

// NewT creates a typed tool wrapper.
func NewT[In, Out any](
	tool Tool,
	toArgs func(In) (Arguments, error),
) *T[In, Out] {
	return &T[In, Out]{
		Tool:   tool,
		toArgs: toArgs,
	}
}
