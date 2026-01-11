package parser

import (
	"encoding/json"
	"fmt"

	structuredparse "github.com/hlfshell/structured-parse/go"
)

type Parser[T any] interface {
	Parse(input string) (T, error)
}

// #########################################################
// Implementations
// #########################################################

// ##### StructuredLabelsParser #####

// StructuredLabelsParser wraps the structured-parse library parser for single record parsing.
// It implements the Parser[T] interface for any type T.
type StructuredLabelsParser[T any] struct {
	parser      *structuredparse.Parser
	convertFunc func(map[string]any) (T, error)
	validator   func(T) error
}

// NewStructuredParse creates a new StructuredParse parser with the given labels.
// Labels define the expected fields in the LLM output.
// The convertFunc is required and converts map[string]any to type T.
//
// If validator is provided, it will be called after parsing and conversion to validate the result.
// This is useful for types that implement validation methods (e.g., Verdict.Validate()).
func NewStructuredParse[T any](
	labels []structuredparse.Label,
	convertFunc func(map[string]any) (T, error),
	validator ...func(T) error,
) (*StructuredLabelsParser[T], error) {
	parser, err := structuredparse.NewParser(labels, nil)
	if err != nil {
		return nil, err
	}

	var validatorFunc func(T) error
	if len(validator) > 0 && validator[0] != nil {
		validatorFunc = validator[0]
	}

	return &StructuredLabelsParser[T]{
		parser:      parser,
		convertFunc: convertFunc,
		validator:   validatorFunc,
	}, nil
}

// Parse parses the input text and returns the parsed data converted to type T.
// It returns the parsed data and any errors encountered during parsing.
// Errors are non-fatal and parsing continues even if some fields fail.
func (sp *StructuredLabelsParser[T]) Parse(input string) (T, error) {
	var result T
	parsedMap, parseErrors := sp.parser.Parse(input)

	converted, err := sp.convertFunc(parsedMap)
	if err != nil {
		return result, fmt.Errorf("failed to convert parsed data: %w", err)
	}

	// Validate if validator is provided
	if sp.validator != nil {
		if err := sp.validator(converted); err != nil {
			return result, fmt.Errorf("validation failed: %w", err)
		}
	}

	if len(parseErrors) > 0 {
		return converted, &ParseErrors{Errors: parseErrors, Result: parsedMap}
	}

	return converted, nil
}

// ##### StructuredLabelBlocksParser #####

// SliceOf expresses that a type is a slice of element type E.
// This allows expressing relationships like "T is []E" in generic constraints.
type SliceOf[E any] interface {
	~[]E
}

// StructuredLabelBlocksParser wraps the structured-parse library parser for block parsing.
// It parses multiple blocks and returns a slice of type E.
// It implements the Parser[T] interface where T is constrained to be []E.
// T is the slice type (e.g., []Task), and E is the element type (e.g., Task).
type StructuredLabelBlocksParser[T SliceOf[E], E any] struct {
	parser      *structuredparse.Parser
	convertFunc func(map[string]any) (E, error)
	validator   func(E) error
}

// NewStructuredParseBlocks creates a new StructuredParseBlocks parser with the given labels.
// Labels define the expected fields in the LLM output, with at least one label having IsBlockStart: true.
// The convertFunc is required and converts each block (map[string]any) to the element type E.
// T must be a slice type of E (e.g., if E is Task, then T must be []Task).
//
// If validator is provided, it will be called after parsing and conversion for each element.
// This is useful for types that implement validation methods (e.g., Verdict.Validate()).
func NewStructuredParseBlocks[T SliceOf[E], E any](
	labels []structuredparse.Label,
	convertFunc func(map[string]any) (E, error),
	validator ...func(E) error,
) (*StructuredLabelBlocksParser[T, E], error) {
	parser, err := structuredparse.NewParser(labels, nil)
	if err != nil {
		return nil, err
	}

	var validatorFunc func(E) error
	if len(validator) > 0 && validator[0] != nil {
		validatorFunc = validator[0]
	}

	return &StructuredLabelBlocksParser[T, E]{
		parser:      parser,
		convertFunc: convertFunc,
		validator:   validatorFunc,
	}, nil
}

// Parse parses the input text into multiple blocks and returns a slice of type E.
// It returns the parsed data and any errors encountered during parsing.
// Errors are non-fatal and parsing continues even if some blocks fail.
func (sp *StructuredLabelBlocksParser[T, E]) Parse(input string) (T, error) {
	var result T
	blocks, parseErrors := sp.parser.ParseBlocks(input)

	var conversionErrors []string
	results := make([]E, 0, len(blocks))

	for _, block := range blocks {
		converted, err := sp.convertFunc(block)
		if err != nil {
			conversionErrors = append(conversionErrors, fmt.Sprintf("failed to convert block: %v", err))
			continue
		}

		// Validate if validator is provided
		if sp.validator != nil {
			if err := sp.validator(converted); err != nil {
				conversionErrors = append(conversionErrors, fmt.Sprintf("validation failed for block: %v", err))
				continue
			}
		}

		results = append(results, converted)
	}

	// Convert []E to T (where T is constrained to be ~[]E)
	// Use JSON marshaling/unmarshaling to convert between []E and T
	// This works because T's underlying type is []E
	jsonBytes, err := json.Marshal(results)
	if err != nil {
		return result, fmt.Errorf("failed to marshal results: %w", err)
	}
	if err := json.Unmarshal(jsonBytes, &result); err != nil {
		return result, fmt.Errorf("failed to unmarshal to target type: %w", err)
	}

	// Merge errors
	allErrors := append(parseErrors, conversionErrors...)
	if len(allErrors) > 0 {
		return result, &ParseErrors{Errors: allErrors, Result: nil}
	}

	return result, nil
}

// ParseErrors represents non-fatal parsing errors from structured-parse.
// The Result field contains the successfully parsed data even if errors occurred.
type ParseErrors struct {
	Errors []string
	Result map[string]any
}

func (e *ParseErrors) Error() string {
	if len(e.Errors) == 0 {
		return "parse errors"
	}
	return e.Errors[0]
}

// AllErrors returns all parsing errors.
func (e *ParseErrors) AllErrors() []string {
	return e.Errors
}

// ##### JSON Parser #####

// JSONParser parses JSON strings into map[string]any.
type JSONParser struct{}

// NewJSONParser creates a new JSON parser.
func NewJSONParser() *JSONParser {
	return &JSONParser{}
}

// Parse parses a JSON string into a map[string]any.
func (jp *JSONParser) Parse(input string) (map[string]any, error) {
	var result map[string]any
	err := json.Unmarshal([]byte(input), &result)
	if err != nil {
		return nil, err
	}
	return result, nil
}

// #### Typed ####

// NewJSONTypedParser creates a parser function that parses JSON strings into type T.
// The parser uses standard JSON unmarshaling which automatically respects JSON struct tags.
// Returns a typed parser function: func(string) (T, error)
//
// If validator is provided, it will be called after parsing to validate the result.
// This is useful for types that implement validation methods (e.g., Verdict.Validate()).
func NewJSONTypedParser[T any](validator ...func(T) error) func(string) (T, error) {
	return func(output string) (T, error) {
		var result T
		err := json.Unmarshal([]byte(output), &result)
		if err != nil {
			return result, fmt.Errorf("failed to parse JSON: %w", err)
		}
		if len(validator) > 0 && validator[0] != nil {
			if err := validator[0](result); err != nil {
				return result, fmt.Errorf("validation failed: %w", err)
			}
		}
		return result, nil
	}
}
