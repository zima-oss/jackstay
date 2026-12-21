package landed

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/testrepo"
)

// sliceTest is the `test` section of a slice fixture: x-docs for docs/**, gate (x-docs and x-go) the
// top; selection says whether it has `test.selection`.
func sliceTest(selection bool) string {
	text := `"test": {"judge": "steps", "scopes": {"x-docs": {"run": ["true"]}, "x-go": {"run": ["true"]},` +
		` "gate": {"deps": ["x-docs", "x-go"]}}`
	if selection {
		text += `, "selection": {"order": ["x-docs", "gate"], "rules": [{"glob": "docs/**", "scope": "x-docs"}]}`
	}
	return text + "}"
}

func sliceConfig(selection bool) string {
	return `{"jackstay_schema": 5, "project": "demo", "cards": {"dir": "docs/tasks", "id": "APP-[0-9]{3,}", "unit": "pr",` +
		` "branch": "main", "since": "2026-03-01"}, ` + sliceTest(selection) + `}`
}

// cardWith is a card file whose front matter holds the members written.
func cardWith(members string) string {
	return "---\n{\"state\": \"active\", \"commits\": []" + members + "}\n---\n# The card\n\nDo the work.\n"
}

func sliceRun(t *testing.T, run func([]string, *bytes.Buffer) error, args ...string) (string, int) {
	t.Helper()
	var out, errs bytes.Buffer
	code := report("cards", run(args, &out), &errs)
	return out.String() + errs.String(), code
}

func brief(t *testing.T, args ...string) (string, int) {
	t.Helper()
	return sliceRun(t, func(args []string, out *bytes.Buffer) error { return briefCommand(args, out) }, args...)
}

func cardReport(t *testing.T, args ...string) (string, int) {
	t.Helper()
	return sliceRun(t, func(args []string, out *bytes.Buffer) error { return reportCommand(args, out) }, args...)
}

// briefText runs `jst cards brief` and reads the brief it wrote.
func briefText(t *testing.T, args ...string) string {
	t.Helper()
	out, code := brief(t, args...)
	if code != 0 {
		t.Fatalf("brief: exit %d: %s", code, out)
	}
	data, err := os.ReadFile(strings.TrimSpace(out))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// bind makes a branch at main bound to card.
func bind(repo *testrepo.Repo, branch, card string) {
	repo.Git("branch", branch, "main")
	repo.Git("config", "branch."+branch+".jstCard", card)
}

func expectScopes(t *testing.T, text string, want ...string) {
	t.Helper()
	var got []string
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "- required: ") || strings.HasPrefix(line, "- advised (the top scope): ") {
			got = append(got, line)
		}
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("scopes:\n%s\nwant:\n%s\nin:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"), text)
	}
}

const (
	requiredDocs = "- required: `jst test x-docs --commit HEAD`"
	advisedGate  = "- advised (the top scope): `jst test gate --commit HEAD`"
)

func TestBriefListsTheCardItsDependenciesAndTheScopes(t *testing.T) {
	repo := testrepo.New(t, map[string]string{"jackstay.json": sliceConfig(true),
		"docs/tasks/APP-150-first.md":  cardWith(""),
		"docs/tasks/APP-151-second.md": cardWith(`, "depends_on": ["APP-150"]`)})
	t.Setenv("GIT_AUTHOR_DATE", "2026-03-02T00:00:00Z")
	t.Setenv("GIT_COMMITTER_DATE", "2026-03-02T00:00:00Z")
	repo.Commit("The first card's work (#12)\n\nCard: APP-150", map[string]string{"src/a.go": "package a\n"})
	landedHash := repo.Git("rev-parse", "HEAD")
	bind(repo, "second", "APP-151")
	repo.Git("checkout", "-q", "second")
	repo.Commit("docs\n\nCard: APP-151", map[string]string{"docs/guide.md": "words\n"})
	text := briefText(t, "APP-151", "--base", "main")
	for _, want := range []string{"# Brief: APP-151", "Branch second", cardWith(`, "depends_on": ["APP-150"]`),
		"- APP-150: active", "The first card's work (#12)", landedHash[:10],
		filepath.Join(repo.Root, ".git", "jackstay", "reports", "APP-151.md"), "`jst cards report APP-151`"} {
		if !strings.Contains(text, strings.TrimRight(want, "\n")) {
			t.Errorf("the brief lacks %q:\n%s", want, text)
		}
	}
	if !strings.Contains(text, "for the 1 paths the branch changes") {
		t.Errorf("the scopes are not said to come from the diff:\n%s", text)
	}
	expectScopes(t, text, requiredDocs, advisedGate)
	if out, _ := brief(t, "APP-151", "--base", "main"); strings.TrimSpace(out) != filepath.Join(repo.Root, ".git", "jackstay", "briefs", "APP-151.md") {
		t.Fatalf("the brief is not in the clone folder: %s", out)
	}
	repo.Commit("code\n\nCard: APP-151", map[string]string{"src/b.go": "package b\n"})
	expectScopes(t, briefText(t, "APP-151", "--base", "main"), advisedGate)
}

func TestBriefBeforeAnyCommitSelectsFromTouches(t *testing.T) {
	sets := `{"jackstay_schema": 6, "project": "demo", "paths": {"sets": {"docs": ["docs/**"]}},` +
		` "cards": {"dir": "docs/tasks", "id": "APP-[0-9]{3,}", "unit": "pr", "branch": "main", "since": "2026-03-01"},` +
		` "test": {"judge": "steps", "scopes": {"x-docs": {"run": ["true"]}, "x-go": {"run": ["true"]}, "gate": {"deps": ["x-docs", "x-go"]}},` +
		` "selection": {"order": ["x-docs", "gate"], "rules": [{"set": "docs", "scope": "x-docs"}]}}}`
	cases := []struct {
		name, touches string
		want          []string
	}{
		{"a set's name", `, "touches": ["docs"]`, []string{requiredDocs, advisedGate}},
		{"a glob", `, "touches": ["docs/*.md"]`, []string{requiredDocs, advisedGate}},
		{"a plain path still to be made", `, "touches": ["docs/new.md"]`, []string{requiredDocs, advisedGate}},
		{"a glob that matches no file", `, "touches": ["docs/missing/**"]`, []string{advisedGate}},
		{"a path no rule matches", `, "touches": ["docs", "src/a.go"]`, []string{advisedGate}},
		{"no touches", ``, []string{advisedGate}},
	}
	for _, each := range cases {
		t.Run(each.name, func(t *testing.T) {
			repo := testrepo.New(t, map[string]string{"jackstay.json": sets, "docs/guide.md": "words\n", "src/a.go": "package a\n",
				"docs/tasks/APP-150-first.md": cardWith(each.touches)})
			bind(repo, "first", "APP-150")
			text := briefText(t, "APP-150", "--base", "main")
			expectScopes(t, text, each.want...)
			if each.touches != "" && !strings.Contains(text, "Selected for the card's `touches`") {
				t.Errorf("the scopes are not said to come from touches:\n%s", text)
			}
		})
	}
	repo := testrepo.New(t, map[string]string{"jackstay.json": sets, "docs/tasks/APP-150-first.md": cardWith(`, "touches": ["../out"]`)})
	if out, code := brief(t, "APP-150", "--base", "main"); code != 2 || !strings.Contains(out, "no set of `paths.sets` and no glob") {
		t.Errorf("a touches entry that is neither a set nor a glob: exit %d: %s", code, out)
	}
	repo.Write(map[string]string{"docs/tasks/APP-150-first.md": cardWith(`, "touches": "docs"`)})
	if out, code := brief(t, "APP-150", "--base", "main"); code != 2 || !strings.Contains(out, "is not a list") {
		t.Errorf("touches that is not a list: exit %d: %s", code, out)
	}
}

func TestBriefWithoutSelectionRequiresNothing(t *testing.T) {
	repo := testrepo.New(t, map[string]string{"jackstay.json": sliceConfig(false), "docs/tasks/APP-150-first.md": cardWith("")})
	bind(repo, "first", "APP-150")
	repo.Git("checkout", "-q", "first")
	repo.Commit("docs\n\nCard: APP-150", map[string]string{"docs/guide.md": "words\n"})
	text := briefText(t, "APP-150", "--base", "main")
	expectScopes(t, text, advisedGate)
	if !strings.Contains(text, "nothing is required") {
		t.Errorf("the brief does not say nothing is required:\n%s", text)
	}
}

// runLine appends a record to the run log of the test's jackstay home.
func runLine(t *testing.T, repo *testrepo.Repo, record map[string]any) {
	t.Helper()
	place := filepath.Join(repo.Home, ".all", "runs.jsonl")
	if err := os.MkdirAll(filepath.Dir(place), 0o700); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(place, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.Write(append(data, '\n')); err != nil {
		t.Fatal(err)
	}
}

// reportFixture is a card APP-150 on branch first with a docs commit, and its report written.
func reportFixture(t *testing.T, selection bool) (*testrepo.Repo, string) {
	t.Helper()
	repo := testrepo.New(t, map[string]string{"jackstay.json": sliceConfig(selection), "docs/tasks/APP-150-first.md": cardWith("")})
	bind(repo, "first", "APP-150")
	repo.Git("checkout", "-q", "first")
	tip := repo.Commit("docs\n\nCard: APP-150", map[string]string{"docs/guide.md": "words\n"})
	repo.Write(map[string]string{".git/jackstay/reports/APP-150.md": "done; x-docs passed\n"})
	return repo, tip
}

func TestReportJudgesTheRequiredScopesAtTheTip(t *testing.T) {
	repo, tip := reportFixture(t, true)
	out, code := cardReport(t, "APP-150", "--base", "main")
	want := "APP-150 " + tip[:7] + " scopes: x-docs missing (required), gate missing (advised; no pass of x-docs, x-go); report " +
		filepath.Join(repo.Root, ".git", "jackstay", "reports", "APP-150.md")
	if code != 1 || strings.TrimSpace(out) != want {
		t.Fatalf("no pass: exit %d: %q, want 1: %q", code, out, want)
	}
	runLine(t, repo, map[string]any{"event": "run", "project": "demo", "scope": "x-docs", "head": "0123456", "clean": true, "outcome": "passed"})
	runLine(t, repo, map[string]any{"event": "run", "project": "demo", "scope": "x-docs", "head": tip, "clean": false, "outcome": "passed"})
	if out, code := cardReport(t, "APP-150", "--base", "main"); code != 1 || !strings.Contains(out, "x-docs missing (required)") {
		t.Fatalf("a pass on another head or an unclean tree counted: exit %d: %s", code, out)
	}
	runLine(t, repo, map[string]any{"event": "run", "project": "demo", "scope": "x-docs", "head": tip, "clean": true, "outcome": "passed"})
	out, code = cardReport(t, "APP-150", "--base", "main")
	if code != 0 || !strings.Contains(out, "x-docs passed (required), gate missing (advised; no pass of x-go)") {
		t.Fatalf("only the top missing: exit %d: %s", code, out)
	}
	runLine(t, repo, map[string]any{"event": "gate", "project": "demo", "scope": "x-other", "head": tip, "clean": true, "outcome": "passed",
		"steps": []any{map[string]any{"step": "x-go", "outcome": "passed"}}})
	out, code = cardReport(t, "APP-150", "--base", "main", "--json")
	var answer struct {
		Scopes []briefScope `json:"scopes"`
	}
	if err := json.Unmarshal([]byte(out), &answer); code != 0 || err != nil || len(answer.Scopes) != 2 || !answer.Scopes[0].Passed ||
		!answer.Scopes[0].Required || !answer.Scopes[1].Passed || answer.Scopes[1].Scope != "gate" {
		t.Fatalf("the composite whose deps passed: exit %d: %s", code, out)
	}
}

func TestReportWithoutSelectionRequiresNothing(t *testing.T) {
	_, tip := reportFixture(t, false)
	out, code := cardReport(t, "APP-150", "--base", "main")
	if code != 0 || !strings.HasPrefix(out, "APP-150 "+tip[:7]+" scopes: gate missing (advised; no pass of x-docs, x-go); report ") {
		t.Fatalf("exit %d: %s", code, out)
	}
}

func TestReportRefusesAReportItCannotRead(t *testing.T) {
	repo, _ := reportFixture(t, true)
	repo.Write(map[string]string{".git/jackstay/reports/APP-150.md": strings.Repeat("x", 256<<10+1)})
	if out, code := cardReport(t, "APP-150", "--base", "main"); code != 2 || !strings.Contains(out, "more than the 262144") {
		t.Errorf("a report over 256 KiB: exit %d: %s", code, out)
	}
	if err := os.Remove(filepath.Join(repo.Root, ".git", "jackstay", "reports", "APP-150.md")); err != nil {
		t.Fatal(err)
	}
	if out, code := cardReport(t, "APP-150", "--base", "main"); code != 2 || !strings.Contains(out, "there is no report at") {
		t.Errorf("no report: exit %d: %s", code, out)
	}
	repo.Git("config", "--unset", "branch.first.jstCard")
	if out, code := cardReport(t, "APP-150", "--base", "main"); code != 2 || !strings.Contains(out, "no branch is bound to APP-150") {
		t.Errorf("no bound branch: exit %d: %s", code, out)
	}
	if out, code := cardReport(t, "APP-15", "--base", "main"); code != 2 || !strings.Contains(out, "not a card ID") {
		t.Errorf("no card ID: exit %d: %s", code, out)
	}
}

func TestSeveralBoundBranchesNeedTheOneCheckedOut(t *testing.T) {
	repo, _ := reportFixture(t, true)
	bind(repo, "second", "APP-150")
	if _, code := cardReport(t, "APP-150", "--base", "main"); code != 1 {
		t.Errorf("the checked-out branch is the one judged: exit %d", code)
	}
	repo.Git("checkout", "-q", "main")
	if out, code := cardReport(t, "APP-150", "--base", "main"); code != 2 || !strings.Contains(out, "bound to 2 branches (first, second)") {
		t.Errorf("two bound branches, neither checked out: exit %d: %s", code, out)
	}
}
