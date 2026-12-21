package mcpserver

import (
	"encoding/json"
	"math"
	"regexp"
	"slices"
	"unicode/utf8"
)

// field is one input of an operation: the one source of both its inputSchema entry and the check
// of the raw value before it is decoded. A value of another type, or null, is refused.
type field struct {
	kind        string // "string", "integer", "boolean" or "array"
	description string
	// minimum and maximum bound an integer; maxLength and pattern a string; minItems, maxItems and
	// items an array.
	minimum, maximum   int
	maxLength          int
	pattern            *regexp.Regexp
	enum               []string
	minItems, maxItems int
	items              *field
}

func stringField(description string, maximum int) field {
	return field{kind: "string", maxLength: maximum, description: description}
}

func patternField(description string, pattern *regexp.Regexp) field {
	return field{kind: "string", pattern: pattern, description: description}
}

func integerField(description string, minimum, maximum int) field {
	return field{kind: "integer", minimum: minimum, maximum: maximum, description: description}
}

func booleanField(description string) field {
	return field{kind: "boolean", description: description}
}

func arrayField(description string, items field, minimum, maximum int) field {
	return field{kind: "array", items: &items, minItems: minimum, maxItems: maximum, description: description}
}

// schema is the field's JSON Schema.
func (input field) schema() map[string]any {
	schema := map[string]any{"type": input.kind}
	if input.description != "" {
		schema["description"] = input.description
	}
	switch input.kind {
	case "integer":
		schema["minimum"], schema["maximum"] = input.minimum, input.maximum
	case "string":
		if input.maxLength > 0 {
			schema["maxLength"] = input.maxLength
		}
		if input.pattern != nil {
			schema["pattern"] = input.pattern.String()
		}
		if input.enum != nil {
			schema["enum"] = input.enum
		}
	case "array":
		schema["items"] = input.items.schema()
		if input.minItems > 0 {
			schema["minItems"] = input.minItems
		}
		schema["maxItems"] = input.maxItems
	}
	return schema
}

// check refuses a raw value the schema does not allow.
func (input field) check(name string, raw json.RawMessage) *opError {
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return refuse(codeInvalidArgument, "%s cannot be read", name)
	}
	return input.checkValue(name, value)
}

func (input field) checkValue(name string, value any) *opError {
	wrongType := refuse(codeInvalidArgument, "%s must be a%s %s", name, map[bool]string{true: "n"}[input.kind == "integer" || input.kind == "array"], input.kind)
	switch input.kind {
	case "integer":
		number, ok := value.(float64)
		switch {
		case !ok || number != math.Trunc(number):
			return wrongType
		case number < float64(input.minimum):
			return refuse(codeInvalidArgument, "%s must be at least %d", name, input.minimum)
		case number > float64(input.maximum):
			return refuse(codeInvalidArgument, "%s must be at most %d", name, input.maximum)
		}
	case "string":
		text, ok := value.(string)
		switch {
		case !ok:
			return wrongType
		case input.maxLength > 0 && utf8.RuneCountInString(text) > input.maxLength:
			return refuse(codeInvalidArgument, "%s must be at most %d characters", name, input.maxLength)
		case input.pattern != nil && !input.pattern.MatchString(text):
			return refuse(codeInvalidArgument, "%s %q does not match %s", name, text, input.pattern)
		case input.enum != nil && !slices.Contains(input.enum, text):
			return refuse(codeInvalidArgument, "%s %q is not one of %v", name, text, input.enum)
		}
	case "boolean":
		if _, ok := value.(bool); !ok {
			return wrongType
		}
	case "array":
		list, ok := value.([]any)
		switch {
		case !ok:
			return wrongType
		case len(list) < input.minItems:
			return refuse(codeInvalidArgument, "%s needs at least %d items", name, input.minItems)
		case len(list) > input.maxItems:
			return refuse(codeInvalidArgument, "%s takes at most %d items", name, input.maxItems)
		}
		for _, item := range list {
			if problem := input.items.checkValue(name+"[]", item); problem != nil {
				return problem
			}
		}
	}
	return nil
}
