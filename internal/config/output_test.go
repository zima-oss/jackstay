package config

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// `guard.output` and the rule large-output need schema 6; a usable section gives its mode and limit,
// a wrong one is named, and large-output never refuses.
func TestGuardOutput(t *testing.T) {
	for text, want := range map[string]string{
		`{"jackstay_schema":5,"guard":{"output":{"mode":"hint"}}}`:                    "`guard.output` need `\"jackstay_schema\": 6`",
		`{"jackstay_schema":5,"guard":{"rules":{"large-output":{"level":"off"}}}}`:    "`guard.rules.large-output` need `\"jackstay_schema\": 6`",
		`{"jackstay_schema":6,"guard":{"output":{"mode":"hint"}}}`:                    "",
		`{"jackstay_schema":6,"guard":{"output":{"mode":"rewrite","limit_kb":16}}}`:   "",
		`{"jackstay_schema":6,"guard":{"output":{"limit_kb":16}}}`:                    "`guard.output.mode` must be \"hint\" or \"rewrite\"",
		`{"jackstay_schema":6,"guard":{"output":{"mode":"always"}}}`:                  "`guard.output.mode` must be",
		`{"jackstay_schema":6,"guard":{"output":{"mode":"hint","limit_kb":0}}}`:       "`guard.output.limit_kb` must be 1 to 1024",
		`{"jackstay_schema":6,"guard":{"rules":{"large-output":{"level":"refuse"}}}}`: "`guard.rules.large-output.level` must be \"warn\" or \"off\"",
		`{"jackstay_schema":6,"guard":{"rules":{"large-output":{"level":"warn"}}}}`:   "",
		`{"jackstay_schema":6,"guard":{"output":{"mode":"hint","extra":1}}}`:          "unknown key",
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
	for text, want := range map[string]string{
		`{}`: " 0", `{"output":{"mode":"hint"}}`: "hint 8192", `{"output":{"mode":"rewrite","limit_kb":2}}`: "rewrite 2048",
		`{"output":{"mode":"other"}}`: " 0",
	} {
		var guard map[string]any
		decoder := json.NewDecoder(strings.NewReader(text))
		decoder.UseNumber()
		if err := decoder.Decode(&guard); err != nil {
			t.Fatal(err)
		}
		mode, limit := OutputShortening(guard)
		if got := fmt.Sprintf("%s %d", mode, limit); got != want {
			t.Errorf("%s: %q, want %q", text, got, want)
		}
	}
	if rule := GuardRules[LargeOutputRule]; !rule.Configurable || !rule.WarnOnly || rule.Default != LevelWarn {
		t.Errorf("large-output: %+v", rule)
	}
}
