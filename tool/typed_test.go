package tool

import (
	"fmt"
	"testing"
)

func TestT_Run(t *testing.T) {
	type Input struct {
		Name string
	}
	type Output struct {
		Greeting string
	}

	// Create a regular tool
	baseTool := NewTool[Output](
		"greet",
		"Greets someone",
		[]Parameter{
			NewParameter[string]("name", "Name to greet", true, "", func(v string) (string, error) { return v, nil }),
		},
		func(ctx *Context, args Arguments) (Output, error) {
			name := args["name"].(string)
			return Output{Greeting: "Hello, " + name}, nil
		},
	)

	// Wrap it with T
	typedTool := NewT[Input, Output](
		baseTool,
		func(in Input) (Arguments, error) {
			return Arguments{"name": in.Name}, nil
		},
	)

	// Test Run method
	result, err := typedTool.Run(nil, Input{Name: "World"})
	if err != nil {
		t.Fatalf("Run() returned error: %v", err)
	}

	if result.Greeting != "Hello, World" {
		t.Errorf("Run() result = %v, want %v", result.Greeting, "Hello, World")
	}
}

func TestT_ImplementsToolInterface(t *testing.T) {
	type Output struct {
		Value string
	}

	baseTool := NewTool[Output](
		"test_tool",
		"test tool",
		[]Parameter{},
		func(ctx *Context, args Arguments) (Output, error) {
			return Output{Value: "test"}, nil
		},
	)

	typedTool := NewT[Arguments, Output](
		baseTool,
		func(args Arguments) (Arguments, error) { return args, nil },
	)

	// Verify T implements Tool by assigning to interface
	var _ Tool = typedTool

	// Test Execute method (tool.Tool interface)
	res := typedTool.Execute(nil, Arguments{})
	if res.Errored() {
		t.Fatalf("Execute returned error: %v", res.GetError())
	}

	// Verify metadata methods work (ID may be empty if not set by NewTool)
	if typedTool.Name() != "test_tool" {
		t.Fatalf("Name() = %q, want %q", typedTool.Name(), "test_tool")
	}
	if typedTool.Description() != "test tool" {
		t.Fatalf("Description() = %q, want %q", typedTool.Description(), "test tool")
	}
	if typedTool.Parameters() == nil {
		t.Fatal("Parameters() returned nil")
	}
}

func TestT_Run_Error(t *testing.T) {
	type Input struct {
		Name string
	}
	type Output struct {
		Value string
	}

	baseTool := NewTool[Output](
		"test",
		"test",
		[]Parameter{
			NewParameter[string]("name", "name", true, "", func(v string) (string, error) { return v, nil }),
		},
		func(ctx *Context, args Arguments) (Output, error) {
			return Output{}, nil
		},
	)

	typedTool := NewT[Input, Output](
		baseTool,
		func(in Input) (Arguments, error) {
			// Return error from toArgs
			return nil, fmt.Errorf("test error")
		},
	)

	_, err := typedTool.Run(nil, Input{Name: "test"})
	if err == nil {
		t.Fatal("Run() should have returned error")
	}
}

