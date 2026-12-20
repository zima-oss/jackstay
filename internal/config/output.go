package config

import "fmt"

// Output shortening (experimental, docs/guide/guard.md): `guard.output` makes the guard hint at, or
// rewrite through `jst out`, a single command likely to print more than the limit. Absent, it is off.
const (
	// OutputHint warns of the command (rule LargeOutputRule) and names the narrower form.
	OutputHint = "hint"
	// OutputRewrite has the hook run the command as `jst out -- COMMAND`.
	OutputRewrite = "rewrite"
	// DefaultOutputLimitKB is `guard.output.limit_kb` when the project does not set it.
	DefaultOutputLimitKB = 8
	// maxOutputLimitKB bounds the limit: a larger one would not shorten anything an agent reads.
	maxOutputLimitKB = 1024
)

// LargeOutputRule is the guard's row for a command likely to print more than the limit.
const LargeOutputRule = "large-output"

// OutputShortening is the mode of a usable `guard` section's `output` ("" when off) and its limit
// in bytes.
func OutputShortening(guard map[string]any) (string, int) {
	output := objectOf(guard["output"])
	mode := stringAt(output, "mode")
	if mode != OutputHint && mode != OutputRewrite {
		return "", 0
	}
	limit := DefaultOutputLimitKB
	if given, ok := numberOf(output["limit_kb"]); ok && given >= 1 && given <= maxOutputLimitKB {
		limit = int(given)
	}
	return mode, limit * 1024
}

// outputProblems are what is wrong with `guard.output` in a `guard` section.
func outputProblems(guard map[string]any) []string {
	if !has(guard, "output") {
		return nil
	}
	output := objectOf(guard["output"])
	var found []string
	if mode := stringAt(output, "mode"); mode != OutputHint && mode != OutputRewrite {
		found = append(found, fmt.Sprintf("`guard.output.mode` must be %q or %q (leave `guard.output` out to turn shortening off)",
			OutputHint, OutputRewrite))
	}
	if given, ok := numberOf(output["limit_kb"]); has(output, "limit_kb") && (!ok || given < 1 || given > maxOutputLimitKB) {
		found = append(found, fmt.Sprintf("`guard.output.limit_kb` must be 1 to %d", maxOutputLimitKB))
	}
	return found
}

// OutputNote is what `jst check` says of a usable file that sets `guard.output` ("" when it does not).
func OutputNote(guard map[string]any) string {
	mode, limit := OutputShortening(guard)
	if mode == "" {
		return ""
	}
	return fmt.Sprintf("`guard.output` is experimental: output shortening is on (%s, %d KiB)", mode, limit/1024)
}
