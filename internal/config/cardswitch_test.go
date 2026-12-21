package config

import (
	"strings"
	"testing"
)

// The guard rule card-worktree-switch (`jst start --here`) is a schema-6 id, warns by default, and
// takes every level.
func TestCardWorktreeSwitchRule(t *testing.T) {
	if rule := GuardRules["card-worktree-switch"]; !rule.Configurable || rule.Default != LevelWarn || rule.WarnOnly {
		t.Fatalf("%+v", rule)
	}
	for text, want := range map[string]string{
		`{"jackstay_schema":5,"guard":{"rules":{"card-worktree-switch":{"level":"off"}}}}`:    "`guard.rules.card-worktree-switch` need `\"jackstay_schema\": 6`",
		`{"jackstay_schema":6,"guard":{"rules":{"card-worktree-switch":{"level":"refuse"}}}}`: "",
		`{"jackstay_schema":6,"guard":{"rules":{"card-worktree-switch":{"level":"off"}}}}`:    "",
	} {
		parsed, err := Parse([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		var all []string
		for _, problems := range SectionProblems(parsed).found {
			all = append(all, problems...)
		}
		got := strings.Join(all, "; ")
		if (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%s: %q, want %q", text, got, want)
		}
	}
}
