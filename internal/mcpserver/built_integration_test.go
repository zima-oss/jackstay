//go:build integration

package mcpserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/zima-oss/jackstay/internal/cardbinding"
	"github.com/zima-oss/jackstay/internal/gitcli"
	"github.com/zima-oss/jackstay/internal/telemetry"
	"github.com/zima-oss/jackstay/internal/telemetry/telemetrytest"
	"github.com/zima-oss/jackstay/internal/testrepo"
)

// builtFolder holds the jst the tests build; TestMain removes it.
var builtFolder string

// builtJst is the jst binary of this source, built once. Its package is named, not its folder: a test
// works in its repository.
var builtJst = sync.OnceValues(func() (string, error) {
	folder, err := os.MkdirTemp("", "jst-mcp-")
	if err != nil {
		return "", err
	}
	builtFolder = folder
	binary := filepath.Join(folder, "jst")
	build := exec.Command("go", "build", "-buildvcs=false", "-o", binary, "github.com/zima-oss/jackstay/cmd/jst")
	build.Dir = packageFolder
	if out, err := build.CombinedOutput(); err != nil {
		return "", fmt.Errorf("build: %w\n%s", err, out)
	}
	return binary, nil
})

// packageFolder is this package's folder, where the test binary starts.
var packageFolder, _ = os.Getwd()

// newBuiltHarness is a harness whose server runs the built jst, for the commands and for the holder of
// a run, in a repository with these files on main.
func newBuiltHarness(t *testing.T, files map[string]string) *harness {
	t.Helper()
	binary, err := builtJst()
	if err != nil {
		t.Fatal(err)
	}
	harness := newHarness(t)
	harness.repo.Commit("the project", files)
	harness.server.executable, harness.server.holder = binary, []string{binary, "mcp", "hold"}
	return harness
}

// cardFiles is a project with the cards T-1 to T-4 of stage S (T-2 after T-1) and more in its cards
// section.
func cardFiles(more string) map[string]string {
	files := map[string]string{"jackstay.json": `{"jackstay_schema": 6, "project": "fixture", "github": {"account": "octo", "repository": "octo/demo"},
 "land": {"autonomy": "merge-when-green"}, "cards": {"dir": "cards", "id": "T-[0-9]+", "unit": "pr", "since": "2026-01-01"` + more + `}}`}
	for number, after := range []string{"", `, "depends_on": ["T-1"]`, "", ""} {
		id := fmt.Sprintf("T-%d", number+1)
		files["cards/"+id+"-a.md"] = `---
{"id": "` + id + `", "title": "Card", "state": "ready", "stage": "S"` + after + "}\n---\n"
	}
	return files
}

// branch makes a branch off main in a worktree, bound to cards, and gives the worktree.
func (harness *harness) branch(name string, cards ...string) string {
	repo := harness.repo
	repo.T.Helper()
	folder := filepath.Join(filepath.Dir(repo.Root), "w-"+name)
	repo.Git("worktree", "add", "-q", "-b", name, folder, "main")
	if err := cardbinding.Set(repo.T.Context(), gitcli.Git{Dir: repo.Root}, name, cards); err != nil {
		repo.T.Fatal(err)
	}
	return folder
}

// bound are the cards branch is bound to.
func (harness *harness) bound(branch string) []string {
	harness.repo.T.Helper()
	cards, err := cardbinding.Cards(harness.repo.T.Context(), gitcli.Git{Dir: harness.repo.Root}, branch)
	if err != nil {
		harness.repo.T.Fatal(err)
	}
	return cards
}

// result is a call that is no error, with its exit status and word.
func (harness *harness) result(operation string, arguments map[string]any, status float64, outcome string) map[string]any {
	harness.repo.T.Helper()
	answered, isError := harness.client.call(operation, arguments)
	if isError || answered["exit_status"] != status || answered["outcome"] != outcome {
		harness.repo.T.Fatalf("%s %v: %v, want exit %v %s", operation, arguments, answered, status, outcome)
	}
	return answered
}

// ended starts a run and reads it once it ended, with its exit status and word.
func (harness *harness) ended(operation string, arguments map[string]any, status float64, outcome string) map[string]any {
	harness.repo.T.Helper()
	started, isError := harness.client.call(operation, arguments)
	if isError {
		harness.repo.T.Fatalf("%s %v: %v", operation, arguments, started)
	}
	run := harness.client.runUntilEnded(started["run"].(map[string]any)["id"].(string))
	if run["exit_status"] != status || run["outcome"] != outcome {
		harness.repo.T.Fatalf("%s %v: %v, want exit %v %s", operation, arguments, run, status, outcome)
	}
	return run
}

// asJSON is value as JSON, its members sorted.
func asJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// holds is the list of holders `held` gives, one of T-1.
func holds(t *testing.T, branch, worktree string) string {
	t.Helper()
	return asJSON(t, []any{map[string]any{"card": "T-1", "branch": branch, "worktree": worktree}})
}

// cards.assign of a held card binds and names the holder; exclusive refuses it as a result that names
// the holder too, and writes nothing. cards.unassign says what it took out, of a deleted branch too.
func TestBindingOverMCP(t *testing.T) {
	harness := newBuiltHarness(t, cardFiles(""))
	one := harness.branch("one", "T-1")
	harness.branch("two")
	held := holds(t, "one", one)

	refused := harness.result(opCardsAssign, map[string]any{"cards": []string{"T-1"}, "branch": "two", "exclusive": true}, 3, "held")
	report := refused["report"].(map[string]any)
	if asJSON(t, report["held"]) != held || report["branch"] != "two" || report["error"].(map[string]any)["code"] != "held" ||
		!strings.Contains(refused["stderr"].(string), "jst cards unassign") {
		t.Fatalf("exclusive: %v", refused)
	}
	if cards := harness.bound("two"); len(cards) != 0 {
		t.Fatalf("a refused assign wrote %v", cards)
	}
	report = harness.result(opCardsAssign, map[string]any{"cards": []string{"T-1", "T-2"}, "branch": "two"}, 0, "bound")["report"].(map[string]any)
	if got, want := asJSON(t, report), `{"branch":"two","cards":["T-1","T-2"],"held":`+held+`}`; got != want {
		t.Fatalf("a held card bound: %s, want %s", got, want)
	}
	if invalid := harness.result(opCardsAssign, map[string]any{"cards": []string{"T-404"}, "branch": "two"}, 2, "invalid"); invalid["report"].(map[string]any)["error"].(map[string]any)["code"] != "invalid" {
		t.Fatalf("a card with no file: %v", invalid)
	}

	// A binding that cannot be read may hide a holder: said beside held at 0 and at 3.
	harness.branch("three", "T-3")
	bindings, err := filepath.Glob(filepath.Join(harness.repo.Root, ".git", "jackstay", "bindings", "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	broken := ""
	for _, file := range bindings {
		if data, err := os.ReadFile(file); err == nil && strings.Contains(string(data), `"three"`) {
			broken = file
		}
	}
	if broken == "" {
		t.Fatalf("no binding of three in %v", bindings)
	}
	if err := os.WriteFile(broken, []byte("not JSON"), 0o600); err != nil {
		t.Fatal(err)
	}
	for exclusive, want := range map[bool]struct {
		status  float64
		outcome string
	}{false: {0, "bound"}, true: {3, "held"}} {
		report := harness.result(opCardsAssign, map[string]any{"cards": []string{"T-1"}, "branch": "two", "exclusive": exclusive}, want.status, want.outcome)["report"].(map[string]any)
		if list, _ := report["unreadable"].([]any); len(list) != 1 || filepath.Base(fmt.Sprint(list[0])) != filepath.Base(broken) || asJSON(t, report["held"]) != held {
			t.Errorf("exclusive %v with a binding that cannot be read: %v", exclusive, report)
		}
	}

	report = harness.result(opCardsUnassign, map[string]any{"cards": []string{"T-1"}, "branch": "two"}, 0, "unbound")["report"].(map[string]any)
	if got := asJSON(t, report); got != `{"branch":"two","cards":["T-2"],"removed":["T-1"]}` {
		t.Fatalf("one card taken out: %s", got)
	}
	// The server's checkout is on main: null arguments must not clear the binding of its branch.
	harness.bind("T-4")
	if code := harness.client.errorCode(opCardsUnassign, nil); code != codeInvalidArgument {
		t.Fatalf("cards.unassign with null arguments: %s", code)
	}
	if cards := harness.bound("main"); !slices.Equal(cards, []string{"T-4"}) {
		t.Fatalf("null arguments left main bound to %v", cards)
	}
	harness.repo.Git("worktree", "remove", one)
	harness.repo.Git("branch", "-D", "one")
	report = harness.result(opCardsUnassign, map[string]any{"branch": "one"}, 0, "unbound")["report"].(map[string]any)
	if got := asJSON(t, report); got != `{"branch":"one","cards":[],"removed":["T-1"]}` {
		t.Fatalf("a deleted branch unbound: %s", got)
	}
}

// branch.start of a held card says who holds it, started or refused; shared goes before the project's
// cards.exclusive.
func TestAStartOfAHeldCardOverMCP(t *testing.T) {
	for _, row := range []struct {
		name, more string
		arguments  map[string]any
		held       bool
	}{
		{"no key", "", map[string]any{}, false},
		{"no key, exclusive", "", map[string]any{"exclusive": true}, true},
		{"the key", `, "exclusive": true`, map[string]any{}, true},
		{"the key, shared", `, "exclusive": true`, map[string]any{"shared": true}, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			harness := newBuiltHarness(t, cardFiles(row.more))
			held := holds(t, "one", harness.branch("one", "T-1"))
			row.arguments["name"], row.arguments["cards"] = "two", []string{"T-1"}
			status, outcome := 0.0, "started"
			if row.held {
				status, outcome = 3, "held"
			}
			made, _ := harness.ended(opBranchStart, row.arguments, status, outcome)["start"].(map[string]any)
			if asJSON(t, made["held"]) != held {
				t.Fatalf("start: %v, want held %s", made, held)
			}
			branches := harness.repo.Git("branch", "--list", "two")
			if row.held && (len(made) != 2 || asJSON(t, made["cards"]) != "[]" || branches != "") {
				t.Fatalf("a refused start: %v, branch %q", made, branches)
			}
			if !row.held && (made["branch"] != "two" || made["worktree"] == nil || asJSON(t, made["cards"]) != `["T-1"]` || branches == "") {
				t.Fatalf("a start: %v, branch %q", made, branches)
			}
		})
	}
}

// onGitHub makes the repository one of a GitHub served on this machine, with no open pull request: it
// is fetched from a local bare repository, and its push address is GitHub's, which nothing here
// contacts.
func onGitHub(t *testing.T, repo *testrepo.Repo) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(answer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet {
			t.Errorf("a write to the host: %s %s", request.Method, request.URL)
		}
		switch request.URL.Path {
		case "/repos/octo/demo":
			fmt.Fprint(answer, `{"default_branch": "main"}`)
		case "/repos/octo/demo/pulls":
			fmt.Fprint(answer, `[]`)
		default: // the branch's rules, which a plan without them hides
			http.NotFound(answer, request)
		}
	}))
	t.Cleanup(server.Close)
	remote := filepath.Join(filepath.Dir(repo.Root), "remote.git")
	repo.Git("init", "-q", "--bare", "-b", "main", remote)
	repo.Git("remote", "add", "origin", remote)
	repo.Git("push", "-q", "origin", "main")
	repo.Git("remote", "set-url", "--push", "origin", "https://github.com/octo/demo")
	t.Setenv("JACKSTAY_GITHUB_API_URL", server.URL+"/")
	t.Setenv("GITHUB_ACTIONS", "true")
	t.Setenv("GH_TOKEN", "made-up")
}

// What jst land decides about the cards it is to finish, or takes from the binding, is a result; only
// a call that contradicts itself is an error.
func TestALandingsCardsOverMCP(t *testing.T) {
	harness := newBuiltHarness(t, cardFiles(""))
	onGitHub(t, harness.repo)
	bound, unbound := harness.branch("bound", "T-1"), harness.branch("unbound")
	for _, worktree := range []string{bound, unbound} {
		// A Card line of its own: a description with none is refused, whatever the binding gives.
		harness.repo.GitIn(worktree, "commit", "-q", "--allow-empty", "-m", "work", "-m", "Card: T-4")
	}
	for _, operation := range []string{opLandPlan, opLandRun} {
		if code := harness.client.errorCode(operation, map[string]any{"repo": bound, "title": "x", "cards": []string{"T-4"}, "closes": []string{"T-1"}}); code != codeInvalidArgument {
			t.Errorf("%s with closes not among cards: %s", operation, code)
		}
	}
	runs, _ := harness.client.call(opRunsList, map[string]any{})
	if list := runs["runs"].([]any); len(list) != 0 {
		t.Fatalf("a malformed call ran: %v", list)
	}

	const said = "--closes marks cards finished: give --card ID, or bind the branch to its cards"
	for _, closes := range []map[string]any{{"closes_all": true}, {"closes": []string{"T-1"}}} {
		closes["repo"], closes["title"] = unbound, "x"
		planned := harness.result(opLandPlan, closes, 2, "invalid")
		if _, given := planned["bound_cards"]; given || !strings.Contains(planned["stderr"].(string), said) {
			t.Errorf("land.plan %v on an unbound branch: %v", closes, planned)
		}
		run := harness.ended(opLandRun, closes, 2, "invalid")
		if _, given := run["bound_cards"]; given || !strings.Contains(fmt.Sprint(run["lines"]), said) {
			t.Errorf("land.run %v on an unbound branch: %v", closes, run)
		}
	}
	for _, row := range []struct {
		repo      string
		arguments map[string]any
		want      any
	}{
		{bound, map[string]any{}, []any{"T-1"}},
		{bound, map[string]any{"binding_defaults": true}, []any{"T-1"}},
		{bound, map[string]any{"binding_defaults": false}, []any{}},
		{bound, map[string]any{"binding_defaults": false, "cards": []string{"T-4"}}, []any{}},
		{unbound, map[string]any{}, nil},
	} {
		row.arguments["repo"], row.arguments["title"] = row.repo, "x"
		planned := harness.result(opLandPlan, row.arguments, 0, "planned")
		if got := planned["bound_cards"]; !reflect.DeepEqual(got, row.want) {
			t.Errorf("land.plan %v: bound_cards %#v, want %#v\n%v", row.arguments, got, row.want, planned["stdout"])
		}
	}
}

// batch.add's run says the bound cards it took, or none when binding_defaults leaves them, and has no
// such member when it added nothing.
func TestABatchAddSaysItsBoundCardsOverMCP(t *testing.T) {
	harness := newBuiltHarness(t, cardFiles(""))
	for name, card := range map[string]string{"one": "T-1", "two": "T-2"} {
		harness.repo.GitIn(harness.branch(name, card), "commit", "-q", "--allow-empty", "-m", name)
	}
	batch := harness.ended(opBatchNew, map[string]any{"name": "int", "no_fetch": true}, 0, "started")["start"].(map[string]any)["worktree"]
	for _, row := range []struct {
		arguments map[string]any
		status    float64
		outcome   string
		want      any
	}{
		{map[string]any{"slice": "one"}, 0, "added", []any{"T-1"}},
		{map[string]any{"slice": "one"}, 0, "nothing to add", nil},
		{map[string]any{"slice": "two", "binding_defaults": false, "closes_all": true}, 2, "refused", nil},
		{map[string]any{"slice": "two", "binding_defaults": false}, 0, "added", []any{}},
	} {
		row.arguments["repo"] = batch
		run := harness.ended(opBatchAdd, row.arguments, row.status, row.outcome)
		if got := run["bound_cards"]; !reflect.DeepEqual(got, row.want) {
			t.Errorf("batch.add %v: bound_cards %#v, want %#v", row.arguments, got, row.want)
		}
	}
}

// The three questions answer with what the CLI's --json prints, their refusals with its words; the
// calls' spans hold a card's id, and not a stage's name.
func TestTheCardQuestionsOverMCP(t *testing.T) {
	harness := newBuiltHarness(t, cardFiles(""))
	harness.branch("one", "T-1")
	home := telemetrytest.Begin(t, "mcp", nil, nil)
	for _, row := range []struct {
		operation string
		arguments map[string]any
		words     []string
		status    float64
		outcome   string
	}{
		{opCardsShow, map[string]any{"card": "T-1"}, []string{"cards", "show", "T-1"}, 0, "shown"},
		{opCardsNext, map[string]any{}, []string{"cards", "next"}, 0, "shown"},
		{opCardsNext, map[string]any{"stage": "S", "free": true}, []string{"cards", "next", "--stage", "S", "--free"}, 0, "shown"},
		{opStageShow, map[string]any{"stage": "S"}, []string{"stage", "show", "S"}, 0, "shown"},
		{opStageShow, map[string]any{"stage": "nowhere at all"}, []string{"stage", "show", "nowhere at all"}, 2, "invalid"},
		{opCardsShow, map[string]any{"card": "T-404"}, []string{"cards", "show", "T-404"}, 2, "invalid"},
	} {
		command := exec.Command(harness.server.executable, append(row.words, "--json")...)
		command.Dir = harness.repo.Root
		printed, _ := command.Output()
		answered := harness.result(row.operation, row.arguments, row.status, row.outcome)
		if row.status != 0 {
			if answered["report"] != nil || answered["stderr"] == "" {
				t.Errorf("%s %v: %v", row.operation, row.arguments, answered)
			}
			continue
		}
		var want any
		if err := json.Unmarshal(printed, &want); err != nil || !reflect.DeepEqual(answered["report"], want) {
			t.Errorf("%s %v: %v (%v), and jst prints %s", row.operation, row.arguments, answered["report"], err, printed)
		}
	}
	harness.result(opCardsAssign, map[string]any{"cards": []string{"T-3"}, "branch": "one"}, 0, "bound")
	harness.result(opCardsUnassign, map[string]any{"cards": []string{"T-3"}, "branch": "one"}, 0, "unbound")

	telemetry.Finish(0)
	var said []string
	for _, span := range telemetrytest.Named(telemetrytest.Spans(t, home), "mcp.call") {
		said = append(said, fmt.Sprintf("%v %v %v", span.Attributes[telemetry.AttrMCPOperation], span.Attributes[telemetry.AttrExitCode], span.Attributes[telemetry.AttrMCPCards]))
		for name, value := range span.Attributes {
			if strings.Contains(fmt.Sprint(value), "nowhere") || (span.Attributes[telemetry.AttrMCPOperation] == opStageShow && strings.HasPrefix(name, "jackstay.mcp.") &&
				name != telemetry.AttrMCPOperation && name != telemetry.AttrMCPRepo) {
				t.Errorf("the span of %v holds %s=%v", span.Attributes[telemetry.AttrMCPOperation], name, value)
			}
		}
	}
	want := []string{"cards.show 0 [T-1]", "cards.next 0 <nil>", "cards.next 0 <nil>", "stage.show 0 <nil>", "stage.show 2 <nil>", "cards.show 2 [T-404]",
		"cards.assign 0 [T-3]", "cards.unassign 0 [T-3]"}
	slices.Sort(said)
	slices.Sort(want)
	if !slices.Equal(said, want) {
		t.Errorf("the calls' spans %q, want %q", said, want)
	}

	// A cycle is an answer too.
	files := cardFiles("")
	files["cards/T-1-a.md"] = strings.Replace(files["cards/T-2-a.md"], `"id": "T-2"`, `"id": "T-1"`, 1)
	files["cards/T-2-a.md"] = files["cards/T-2-a.md"] + "\n"
	files["cards/T-1-a.md"] = strings.Replace(files["cards/T-1-a.md"], `["T-1"]`, `["T-2"]`, 1)
	harness.repo.Commit("a cycle", files)
	for operation, arguments := range map[string]map[string]any{opStageShow: {"stage": "S"}, opCardsNext: {}} {
		if report := harness.result(operation, arguments, 1, "cycle")["report"].(map[string]any); len(report["cycle"].([]any)) == 0 {
			t.Errorf("%s: %v", operation, report)
		}
	}
}
