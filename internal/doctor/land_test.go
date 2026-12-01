package doctor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/hosting"
)

// fakeHost answers the two questions doctor asks; every other operation is not offered.
type fakeHost struct {
	hosting.Host
	rules hosting.Rules
}

func (fakeHost) DefaultBranch(context.Context) (string, error) { return "main", nil }
func (host fakeHost) Rules(context.Context, string) (hosting.Rules, error) {
	return host.rules, nil
}

func landProject(t *testing.T, text string, rules hosting.Rules, connectErr error) func() (LandProject, bool) {
	t.Helper()
	return landProjectWith(t, text, false, rules, connectErr)
}

func landProjectWith(t *testing.T, text string, lintMissing bool, rules hosting.Rules, connectErr error) func() (LandProject, bool) {
	t.Helper()
	parsed, err := config.Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return func() (LandProject, bool) {
		return LandProject{Config: parsed, LintMissing: lintMissing, Connect: func(context.Context) (hosting.Host, string, error) {
			if connectErr != nil {
				return nil, "", connectErr
			}
			return fakeHost{rules: rules}, "example/widgets", nil
		}}, true
	}
}

func landReport(t *testing.T, text string, rules hosting.Rules, connectErr error) Report {
	t.Helper()
	report := Report{Facts: map[string]any{}, Problems: []Finding{}, Notes: []Finding{}}
	checkLand(&report, Inputs{Land: landProject(t, text, rules, connectErr)})
	return report
}

func TestLandChecks(t *testing.T) {
	read := hosting.Rules{ChecksRead: true, Required: []hosting.RequiredCheck{{Name: "build"}, {Name: "card-line"}}, QueueRead: true,
		MethodsRead: true, Methods: []hosting.Method{hosting.Squash, hosting.Merge}}
	unread := hosting.Rules{Unread: "GitHub refused to show the rules of main"}
	none := hosting.Rules{ChecksRead: true, MethodsRead: true, Methods: []hosting.Method{hosting.Squash}}
	noLint := read
	noLint.Required = []hosting.RequiredCheck{{Name: "build"}}
	queued := read
	queued.Queue = true
	land := func(extra string) string {
		return `{"jackstay_schema":3,"land":{"autonomy":"merge-when-green","human_paths":[".claude/settings.json"]` + extra + `}}`
	}
	for _, testCase := range []struct {
		name, file      string
		rules           hosting.Rules
		connectErr      error
		problems, notes string
	}{
		{"healthy", land(""), read, nil, "", "land-lint-confirm"},
		{"invalid section", `{"jackstay_schema":3,"land":{"autonomy":"always"}}`, read, nil, "land-invalid", ""},
		{"no account", land(""), read, errors.New("no token"), "land-account", "land-lint-confirm"},
		{"rules unread, no checks", land(""), unread, nil, "land-rules-unread", "land-lint-confirm,land-method"},
		{"rules unread, checks listed", land(`,"checks":["build"]`), unread, nil, "", "land-lint-confirm,land-method,land-rules-unread"},
		{"rules require none, no checks", land(""), none, nil, "land-lint-not-required,land-no-required-checks", ""},
		{"rules require none, checks listed", land(`,"checks":["build"]`), none, nil, "land-lint-not-required", "land-no-required-checks"},
		{"lint not required", land(""), noLint, nil, "land-lint-not-required", ""},
		{"method not allowed", land(`,"method":"rebase"`), read, nil, "land-method", "land-lint-confirm"},
		{"queue required", land(""), queued, nil, "", "land-lint-confirm,land-queue"},
		{"guard off", `{"jackstay_schema":3,"guard":{"rules":{"gh-pr-merge":{"level":"off"}}},"land":{"autonomy":"prepare","human_paths":[".claude/settings.json"]}}`, read, nil, "land-guard", "land-lint-confirm"},
		{"the agent settings not listed", `{"jackstay_schema":3,"land":{"autonomy":"merge-when-green","human_paths":["deploy/**"]}}`, read, nil, "",
			"land-human-paths,land-lint-confirm"},
		{"guard warns", `{"jackstay_schema":3,"guard":{"rules":{"gh-pr-merge":{"level":"warn"}}},"land":{"autonomy":"prepare","human_paths":[".claude/settings.json"]}}`, read, nil, "", "land-guard,land-lint-confirm"},
	} {
		report := landReport(t, testCase.file, testCase.rules, testCase.connectErr)
		if got := kinds(report.Problems); got != testCase.problems {
			t.Errorf("%s: problems %q, want %q (%+v)", testCase.name, got, testCase.problems, report.Problems)
		}
		if got := kinds(report.Notes); got != testCase.notes {
			t.Errorf("%s: notes %q, want %q (%+v)", testCase.name, got, testCase.notes, report.Notes)
		}
		for _, problem := range report.Problems {
			if problem.Fix == "" {
				t.Errorf("%s: %s names no fix", testCase.name, problem.Kind)
			}
		}
	}
	facts := landReport(t, land(""), read, nil).Facts["land"].(map[string]any)
	if required, _ := facts["required_checks"].([]string); strings.Join(required, ",") != "build,card-line" || facts["base"] != "main" {
		t.Fatalf("facts %v", facts)
	}
}

// A system with scopes CI covers needs its job, `jst test ci (SYSTEM)`, required by the base's rules.
func TestDoctorReportsACIJobTheRulesDoNotRequire(t *testing.T) {
	file := `{"jackstay_schema":3,"land":{"autonomy":"prepare"},"test":{"scopes":{` +
		`"x-go":{"run":["go","test"],"ci":["linux"]},"x-ui":{"run":["ui"],"ci":["darwin","linux"]},"gate":{"deps":["x-go","x-ui"]}}}}`
	rules := hosting.Rules{ChecksRead: true, Required: []hosting.RequiredCheck{{Name: "card-line"}, {Name: "jst test ci (linux)"}},
		MethodsRead: true, Methods: []hosting.Method{hosting.Squash}}
	report := landReport(t, file, rules, nil)
	if kinds(report.Problems) != "land-ci-job-not-required" || !strings.Contains(report.Problems[0].Text, "`jst test ci (darwin)`") {
		t.Fatalf("problems %+v", report.Problems)
	}
	rules.Required = append(rules.Required, hosting.RequiredCheck{Name: "jst test ci (darwin)"})
	if report := landReport(t, file, rules, nil); len(report.Problems) != 0 {
		t.Fatalf("both jobs required: %+v", report.Problems)
	}
	if report := landReport(t, file, hosting.Rules{Unread: "refused"}, nil); strings.Contains(kinds(report.Problems), "ci-job") {
		t.Fatalf("unread rules: %+v", report.Problems)
	}
}

// A project whose scopes CI covers needs the jobs required also when it has no land section.
func TestDoctorReportsACIJobTheRulesDoNotRequireWithoutLand(t *testing.T) {
	file := `{"jackstay_schema":3,"test":{"scopes":{"x-go":{"run":["go","test"],"ci":["linux"]}}}}`
	report := landReport(t, file, hosting.Rules{ChecksRead: true, Required: []hosting.RequiredCheck{{Name: "build"}}}, nil)
	if kinds(report.Problems) != "land-ci-job-not-required" || kinds(report.Notes) != "" {
		t.Fatalf("problems %+v, notes %+v", report.Problems, report.Notes)
	}
	report = landReport(t, file, hosting.Rules{}, errors.New("no token"))
	if len(report.Problems) != 0 || kinds(report.Notes) != "ci-jobs-unchecked" {
		t.Fatalf("no account: problems %+v, notes %+v", report.Problems, report.Notes)
	}
	// The project around the folder is read for its `ci` scopes alone.
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, config.Name), []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(folder)
	if _, found := realLandProject(); !found {
		t.Fatal("a project with ci scopes and no land section was not read")
	}
	// Without a land section and with no `ci`, the host is not asked.
	report = landReport(t, `{"jackstay_schema":3,"test":{"scopes":{"x-go":{"run":["go","test"]}}}}`, hosting.Rules{}, errors.New("asked"))
	if len(report.Problems)+len(report.Notes) != 0 {
		t.Fatalf("no ci: %+v", report)
	}
}

// A project without a land section, or doctor outside one, asks the host nothing.
func TestLandChecksSkipAProjectWithoutLand(t *testing.T) {
	report := Report{Facts: map[string]any{}}
	checkLand(&report, Inputs{Land: func() (LandProject, bool) { return LandProject{}, false }})
	checkLand(&report, Inputs{})
	if _, present := report.Facts["land"]; present || len(report.Problems)+len(report.Notes) != 0 {
		t.Fatalf("%+v", report)
	}
}

// Doctor never reports `jst lint pr` as enforced: a missing lint workflow and readable rules that
// require no `card-line` check are problems; otherwise one note leaves the confirmation to a person.
func TestDoctorNeverConfirmsTheLintCheck(t *testing.T) {
	file := `{"jackstay_schema":3,"land":{"autonomy":"prepare","human_paths":[".claude/settings.json"]}}`
	requires := func(names ...string) hosting.Rules {
		rules := hosting.Rules{ChecksRead: true, MethodsRead: true, Methods: []hosting.Method{hosting.Squash}}
		for _, name := range names {
			rules.Required = append(rules.Required, hosting.RequiredCheck{Name: name})
		}
		return rules
	}
	unread := hosting.Rules{MethodsRead: true, Methods: []hosting.Method{hosting.Squash}, Unread: "refused"}
	for _, testCase := range []struct {
		name            string
		missing         bool
		rules           hosting.Rules
		problems, notes string
	}{
		{"the workflow missing", true, requires("build", "card-line"), "land-lint-missing", ""},
		{"readable rules without card-line", false, requires("build"), "land-lint-not-required", ""},
		{"rules that require card-line", false, requires("build", "card-line"), "", "land-lint-confirm"},
		{"a card-line check of another app", false, hosting.Rules{ChecksRead: true, Required: []hosting.RequiredCheck{{Name: "card-line", App: 7}},
			MethodsRead: true, Methods: []hosting.Method{hosting.Squash}}, "", "land-lint-confirm"},
		{"rules unreadable", false, unread, "land-rules-unread", "land-lint-confirm"},
	} {
		report := Report{Facts: map[string]any{}, Problems: []Finding{}, Notes: []Finding{}}
		checkLand(&report, Inputs{Land: landProjectWith(t, file, testCase.missing, testCase.rules, nil)})
		if got := kinds(report.Problems); got != testCase.problems {
			t.Errorf("%s: problems %q, want %q (%+v)", testCase.name, got, testCase.problems, report.Problems)
		}
		if got := kinds(report.Notes); got != testCase.notes {
			t.Errorf("%s: notes %q, want %q (%+v)", testCase.name, got, testCase.notes, report.Notes)
		}
		for _, finding := range append(append([]Finding{}, report.Problems...), report.Notes...) {
			if strings.Contains(finding.Text, "is enforced\n") || strings.HasPrefix(finding.Text, "`jst lint pr` is enforced\n") {
				t.Errorf("%s: doctor vouches for the lint check: %s", testCase.name, finding.Text)
			}
		}
	}
}
