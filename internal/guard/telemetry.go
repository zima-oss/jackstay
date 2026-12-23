package guard

import (
	"crypto/sha256"
	"encoding/hex"

	"go.opentelemetry.io/otel/attribute"

	"github.com/zima-oss/jackstay/internal/telemetry"
	"github.com/zima-oss/jackstay/internal/telemetry/genai"
)

// The guard's outcomes in its span (docs/design/observability.md, section 2).
const (
	outcomeAllowed     = "allowed"
	outcomeRefused     = "refused"
	outcomeWarned      = "warned"
	outcomeFailedOpen  = "failed_open"
	outcomeIgnoredTool = "ignored_tool"
)

// judged is what the guard's span says of a call.
type judged struct {
	Outcome    string
	Rules      []string
	Warnings   []string
	Command    string
	Background bool // run_in_background, not through jst bg
	// ConfigError is why the project's jackstay.json could not be used ("" when it could).
	ConfigError string
	Why         string
	Rewritten   bool // the hook ran the command through `jst out` (output shortening)
}

// recordedFields are the fields of a call its span carries.
var recordedFields = []string{"session_id", "tool_name", "tool_use_id", "agent_type", "agent_id", "prompt_id", "transcript_path", "cwd"}

// recorded is the call with only the fields its span carries: a call's input can be megabytes.
func (given call) recorded() call {
	kept := map[string]any{}
	for _, key := range recordedFields {
		if text := given.text(key); text != "" {
			kept[key] = text
		}
	}
	return call{fields: kept}
}

// record puts the decision on the guard's command span, after the answer (section 8): the
// project and session the call is of, the tool call it judged, the decision as an event.
func record(given call, projectName, projectRoot string, decided judged) {
	telemetry.SetProject(projectName, projectRoot)
	telemetry.SetSession(given.text("session_id"))
	attributes := []attribute.KeyValue{attribute.String(telemetry.AttrGuardOutcome, decided.Outcome),
		attribute.String(telemetry.AttrOutcome, decided.Outcome)}
	if tool := given.text("tool_name"); tool != "" {
		attributes = append(attributes, attribute.String(telemetry.AttrGuardTool, tool))
		attributes = append(attributes, genai.ToolCallAttributes(genai.ToolCall{Name: tool, ID: given.text("tool_use_id"),
			AgentType: given.text("agent_type"), AgentID: given.text("agent_id")})...)
	}
	for key, name := range map[string]string{"prompt_id": telemetry.AttrClaudePrompt, "transcript_path": telemetry.AttrClaudeTranscript,
		"cwd": telemetry.AttrCwd} {
		if value := given.text(key); value != "" {
			attributes = append(attributes, attribute.String(name, value))
		}
	}
	if decided.Command != "" {
		digest := sha256.Sum256([]byte(decided.Command))
		attributes = append(attributes, attribute.String(telemetry.AttrGuardCommand, decided.Command),
			attribute.String(telemetry.AttrGuardCommandID, hex.EncodeToString(digest[:])))
	}
	telemetry.Annotate(attributes...)
	event := []attribute.KeyValue{attribute.String(telemetry.AttrGuardOutcome, decided.Outcome)}
	if len(decided.Rules) > 0 {
		event = append(event, attribute.StringSlice(telemetry.AttrGuardRules, decided.Rules))
		telemetry.Annotate(attribute.StringSlice(telemetry.AttrGuardRules, decided.Rules))
	}
	if len(decided.Warnings) > 0 {
		event = append(event, attribute.StringSlice(telemetry.AttrGuardWarnings, decided.Warnings))
		telemetry.Annotate(attribute.StringSlice(telemetry.AttrGuardWarnings, decided.Warnings))
	}
	if decided.Why != "" {
		event = append(event, attribute.String(telemetry.AttrReason, decided.Why))
	}
	if decided.ConfigError != "" {
		telemetry.Annotate(attribute.String(telemetry.AttrGuardConfigError, decided.ConfigError))
	}
	telemetry.Note(telemetry.EventGuardDecision, event...)
	if decided.Rewritten {
		telemetry.Note(telemetry.EventOutRewrite)
	}
	if decided.Background {
		telemetry.Note(telemetry.EventBgRequestOutside, attribute.String(telemetry.AttrGuardOutcome, decided.Outcome))
	}
	if decided.Outcome == outcomeFailedOpen {
		telemetry.Fail(outcomeFailedOpen, decided.Why)
	}
}

// recordFault puts a recovered panic on the guard's span, with its stack.
func recordFault(given fault) {
	telemetry.Annotate(attribute.String(telemetry.AttrGuardOutcome, outcomeFailedOpen),
		attribute.String(telemetry.AttrOutcome, outcomeFailedOpen))
	telemetry.Note(telemetry.EventException, attribute.String(telemetry.AttrExceptionType, given.Type),
		attribute.String(telemetry.AttrExceptionMessage, given.Message),
		attribute.String(telemetry.AttrExceptionStack, given.Stack))
	telemetry.Fail("panic", given.Message)
}
