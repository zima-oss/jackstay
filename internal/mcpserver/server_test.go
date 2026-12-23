package mcpserver

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestArgumentsAreCheckedAgainstTheOperation(t *testing.T) {
	testRun, _ := operationNamed(opTestRun)
	cases := []struct {
		name, raw, code string
	}{
		{"its own", `{"scope":"x-docs","commit":"HEAD"}`, ""},
		{"none where one is needed", `{}`, codeInvalidArgument},
		{"another operation's", `{"scope":"x-docs","task":"t"}`, codeInvalidArgument},
		{"the wrong type", `{"scope":7}`, codeInvalidArgument},
		{"not an object", `["scope"]`, codeInvalidArgument},
		{"a member twice", `{"scope":"a","scope":"b"}`, codeInvalidArgument},
		{"a string past its length", `{"scope":"` + strings.Repeat("x", 300) + `"}`, codeInvalidArgument},
	}
	for _, each := range cases {
		t.Run(each.name, func(t *testing.T) {
			_, problem := readArguments(testRun, json.RawMessage(each.raw))
			switch {
			case each.code == "" && problem != nil:
				t.Fatalf("refused: %v", problem)
			case each.code != "" && (problem == nil || problem.Code != each.code):
				t.Fatalf("got %v, want %s", problem, each.code)
			}
		})
	}
}

func TestTheConfirmOperationIsMarkedAMergeAndTheReadersReadOnly(t *testing.T) {
	annotations := map[string]map[string]any{}
	for _, tool := range definitions() {
		annotations[tool["name"].(string)] = tool["annotations"].(map[string]any)
		if tool["outputSchema"] == nil || tool["inputSchema"] == nil {
			t.Fatalf("%s lacks a schema", tool["name"])
		}
	}
	want := map[string][4]bool{ // readOnly, destructive, idempotent, openWorld
		opLandConfirm:      {false, true, false, true},
		opLandRun:          {false, true, false, true},
		opStatusRepository: {true, false, true, false},
		opRunsStatus:       {true, false, true, false},
		opChecksStatus:     {true, false, true, true},
		opTestRun:          {false, false, false, true},
		opBranchStart:      {false, false, false, true},
		opCardsFromReview:  {false, false, false, false},
		opCardsHeld:        {true, false, true, false},
		opCardsAssign:      {false, false, true, false},
		opCardsUnassign:    {false, true, true, false}, // it removes a binding
		opCardsShow:        {true, false, true, false},
		opCardsNext:        {true, false, true, false},
		opStageShow:        {true, false, true, false},
		opBatchShow:        {true, false, true, true},
		opBatchBlame:       {true, false, true, false},
		opBatchNew:         {false, false, false, true},
		opBatchAdd:         {false, false, false, false},
	}
	for name, hints := range want {
		got := annotations[name]
		if got["readOnlyHint"] != hints[0] || got["destructiveHint"] != hints[1] || got["idempotentHint"] != hints[2] || got["openWorldHint"] != hints[3] {
			t.Errorf("%s: %v, want %v", name, got, hints)
		}
	}
	confirm, _ := operationNamed(opLandConfirm)
	if !strings.Contains(confirm.description, "MERGES THE CHANGE REQUEST ON THE HOST") || !strings.Contains(confirm.description, "a person approved") {
		t.Fatalf("land.confirm does not say it merges and needs a person: %q", confirm.description)
	}
	if len(annotations) != len(operations) {
		t.Fatalf("%d tools for %d operations", len(annotations), len(operations))
	}
}

func TestTheOutcomeIsTheLineTheCommandEndedWith(t *testing.T) {
	zero, one, three := 0, 1, 3
	cases := []struct {
		operation string
		status    *int
		tail      []string
		line, out string
	}{
		{opTestRun, &zero, []string{"jst bg: 1-2 started", "step x", "jst test: outcome=passed scope=x-docs", "jst bg: 1-2 ended"},
			"jst test: outcome=passed scope=x-docs", "passed"},
		{opTestRun, &one, []string{"jst test: outcome=failed scope=x-go"}, "jst test: outcome=failed scope=x-go", "failed"},
		{opTestRun, nil, []string{"compiling"}, "", ""},
		// A pass counts only with exit 0 recorded: a gate stopped after a passing node is not passed.
		{opTestRun, nil, []string{"jst test: outcome=passed scope=x-check"}, "jst test: outcome=passed scope=x-check", ""},
		{opTestRun, &one, []string{"jst test: outcome=passed scope=x-check", "killed"}, "jst test: outcome=passed scope=x-check", "exit 1"},
		{opLandConfirm, &one, []string{"jst land: landed"}, "jst land: landed", "exit 1"},
		{opLandRun, nil, []string{"plan:", "jst land: ready for a person"}, "jst land: ready for a person", "ready for a person"},
		{opLandConfirm, &zero, []string{"jst land: landed"}, "jst land: landed", "landed"},
		{opChecksWait, &three, []string{"checks pending", "jst bg: done"}, "checks pending", "pending"},
		{opReviewRun, &one, []string{"round 2 blocks"}, "round 2 blocks", "blocks"},
	}
	for _, each := range cases {
		line := outcomeLine(each.operation, each.tail)
		if line != each.line {
			t.Errorf("%s %v: line %q, want %q", each.operation, each.tail, line, each.line)
		}
		if out := outcomeOf(each.operation, each.status, line); out != each.out {
			t.Errorf("%s %v: outcome %q, want %q", each.operation, each.tail, out, each.out)
		}
	}
}

func TestValuesThatWouldReadAsFlagsAreRefused(t *testing.T) {
	for _, bad := range []string{"main", "-x..HEAD", "main..--exec", "main...HEAD", "a..b..c"} {
		if checkRange(bad) == nil {
			t.Errorf("range %q was taken", bad)
		}
	}
	if problem := checkRange("origin/main..HEAD"); problem != nil {
		t.Errorf("origin/main..HEAD: %v", problem)
	}
	for _, input := range []arguments{{Title: "--confirm"}, {Reason: "-x"}, {Cards: []string{"--closes"}}, {Title: "two\nlines"}} {
		if _, problem := landWords(input); problem == nil || problem.Code != codeInvalidArgument {
			t.Errorf("%+v: %v", input, problem)
		}
	}
	words, problem := landWords(arguments{Title: "Fix the parser", Cards: []string{"T-1"}, ClosesAll: true, Change: 7})
	want := []string{"--change", "7", "--title", "Fix the parser", "--card", "T-1", "--closes"}
	if problem != nil || !slices.Equal(words, want) {
		t.Fatalf("words %q (%v), want %q", words, problem, want)
	}
	if slices.Contains(words, "--confirm") {
		t.Fatal("land.run's words hold --confirm")
	}
}

func TestTheStoreKeepsTheNewestRunsAndTheRunningOnes(t *testing.T) {
	folder := t.TempDir()
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	store := runStore{folder: folder, now: func() time.Time { return now }}
	write := func(id string, running bool) {
		record := runRecord{ID: id, Operation: opTestRun, Key: "test x", Worktree: "/w"}
		if err := store.write(record); err != nil {
			t.Fatal(err)
		}
		if running {
			held, err := takeLock(store.lockFile(record.Worktree, record.Key))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(held.Release)
			if err := nameHolder(held, id); err != nil {
				t.Fatal(err)
			}
		} else if err := store.writeEnd(id, 0); err != nil {
			t.Fatal(err)
		}
	}
	write("20261101T000000-aaaaaa", true)  // old, but running
	write("20261102T000000-bbbbbb", false) // old and ended
	for index := range runsKept + 2 {
		write(now.Add(-time.Duration(runsKept+2-index)*time.Minute).Format("20060102T150405")+"-cccccc", false)
	}
	store.prune()
	ids, err := store.ids()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(ids, "20261101T000000-aaaaaa") || slices.Contains(ids, "20261102T000000-bbbbbb") {
		t.Fatalf("the running run went or the old ended one stayed: %v", ids[:3])
	}
	if want := runsKept + 1; len(ids) != want { // the newest, and the old one that still runs
		t.Fatalf("%d runs kept, want %d", len(ids), want)
	}
	if _, err := os.Stat(filepath.Join(folder, "20261102T000000-bbbbbb.end.json")); !os.IsNotExist(err) {
		t.Fatalf("a removed run's end stayed: %v", err)
	}
}

func TestARunWithoutAnEndWhoseProcessIsGoneIsLost(t *testing.T) {
	store := runStore{folder: t.TempDir(), now: time.Now}
	record := runRecord{ID: "20261221T120000-abcdef", Operation: opTestRun, Command: []string{"jst", "test", "x"}}
	if err := os.WriteFile(store.logPath(record.ID), []byte("\x1b[1mstep\x1b[0m\njst test: outcome=passed scope=x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	view := store.view(record, 40)
	// The diagnostic line stays; a lost run is never passed.
	if view.State != stateLost || view.Outcome != stateLost || view.OutcomeLine != "jst test: outcome=passed scope=x" ||
		view.ExitStatus != nil || view.Lines[0] != "step" {
		t.Fatalf("view %+v", view)
	}
	if view := store.view(record, -1); len(view.Lines) != 0 {
		t.Fatalf("lines -1: %v", view.Lines)
	}
	if _, found, err := store.read("../../etc/passwd"); found || err != nil {
		t.Fatalf("a path was read as an id: %v %v", found, err)
	}
}

func TestValuesOutsideTheirAdvertisedSchemaAreRefused(t *testing.T) {
	cases := []struct{ operation, raw string }{
		{opRunsStatus, `{"id":"x","lines":-1}`},
		{opRunsStatus, `{"id":"x","lines":201}`},
		{opLandConfirm, `{"change":-3,"head":"` + strings.Repeat("a", 40) + `"}`},
		{opLandConfirm, `{"change":0,"head":"` + strings.Repeat("a", 40) + `"}`},
		{opLandConfirm, `{"change":7,"head":"` + strings.Repeat("a", 40) + `","timeout":0}`},
		{opLandRun, `{"change":-1}`},
		{opChecksWait, `{"timeout":99999999}`},
		{opRunsList, `{"limit":1.5}`},
		{opReviewRun, `{"range":"a..b","task":"t","reviewers":[]}`},
		// Wrong types and null, refused before decoding.
		{opLandConfirm, `{"change":null,"head":"` + strings.Repeat("a", 40) + `"}`},
		{opLandConfirm, `{"change":"7","head":"` + strings.Repeat("a", 40) + `"}`},
		{opLandConfirm, `{"change":7,"head":null}`},
		{opLandRun, `{"prepare":"yes"}`},
		{opLandRun, `{"prepare":null}`},
		{opLandRun, `{"cards":"I-1"}`},
		{opLandRun, `{"cards":[7]}`},
		{opLandRun, `{"cards":["-x"]}`},
		{opReviewRun, `{"range":"a..b","task":"t","reviewers":["someone"]}`},
		{opRunsStatus, `{"id":["x"]}`},
		{opRunsStatus, `{"id":"x","lines":1e3}`},
		{opLandRun, `{"closes_all":"yes"}`},
		{opLandRun, `{"closes":true}`},
		{opLandRun, `{"closes":[]}`},
		{opLandPlan, `{"closes":["-x"]}`},
		{opBranchStart, `{}`},
		{opBranchStart, `{"name":"-x"}`},
		{opBranchStart, `{"name":"a","cards":"T-1"}`},
		{opBranchStart, `{"name":"a","from":"--exec"}`},
		{opCardsFromReview, `{"task":"t","round":0,"finding":"r1-codex-F1"}`},
		{opCardsFromReview, `{"task":"t","round":1}`},
		{opCardsFromReview, `{"task":"t","round":1,"finding":"r1-codex-F1","slug":"Not A Slug"}`},
		{opCardsHeld, `{"name":"x"}`},
		{opBatchShow, `{"name":"-x"}`},
		{opBatchShow, `{"name":"a b"}`},
		{opBatchBlame, `{}`},
		{opBatchBlame, `{"check":7}`},
		{opBatchBlame, `{"check":"lint","name":"-x"}`},
		{opBatchNew, `{}`},
		{opBatchNew, `{"name":"-x"}`},
		{opBatchNew, `{"name":"a","from":"--exec"}`},
		{opBatchNew, `{"name":"a","no_fetch":"yes"}`},
		{opBatchNew, `{"name":"a","cards":["T-1"]}`},
		{opBatchAdd, `{}`},
		{opBatchAdd, `{"slice":"-x"}`},
		{opBatchAdd, `{"slice":"a","closes":true}`},
		{opBatchAdd, `{"slice":"a","closes_all":"yes"}`},
		{opBatchAdd, `{"slice":"a","subject":7}`},
		{opBatchAdd, `{"slice":"a","subject":"` + strings.Repeat("x", 201) + `"}`},
	}
	for _, each := range cases {
		operation, _ := operationNamed(each.operation)
		if _, problem := readArguments(operation, json.RawMessage(each.raw)); problem == nil || problem.Code != codeInvalidArgument {
			t.Errorf("%s %s: %v", each.operation, each.raw, problem)
		}
	}
	confirm, _ := operationNamed(opLandConfirm)
	if _, problem := readArguments(confirm, json.RawMessage(`{"change":7}`)); problem == nil {
		t.Error("land.confirm without the approved head was taken")
	}
}

// A run runs while its kind's lock is held and names it; with the lock free, or held for
// another run, and no end, it is lost at once: there is no grace window and no process guessed at.
func TestARunIsRunningWhileItsLockIsHeldForIt(t *testing.T) {
	store := runStore{folder: t.TempDir(), now: time.Now}
	record := runRecord{ID: "20261221T120000-abcdef", Operation: opLandRun, Key: keyLand, Worktree: "/w"}
	if store.running(record) || store.view(record, 0).State != stateLost {
		t.Fatal("a run whose lock was never taken is not lost")
	}
	held, err := takeLock(store.lockFile(record.Worktree, record.Key))
	if err != nil {
		t.Fatal(err)
	}
	if err := nameHolder(held, record.ID); err != nil {
		t.Fatal(err)
	}
	if !store.running(record) || store.view(record, 0).State != stateRunning {
		t.Fatal("a run whose lock is held for it is not running")
	}
	other := record
	other.ID = "20261221T120001-abcdef"
	if store.running(other) {
		t.Fatal("a run is running on another run's lock")
	}
	held.Release()
	if store.running(record) || store.view(record, 0).State != stateLost {
		t.Fatal("a run whose lock is free is not lost")
	}
}

// The schema a client reads and the check a call meets are one table: every allowed example passes.
func TestTheAdvertisedSchemaAndTheCheckAgree(t *testing.T) {
	cases := []struct{ operation, raw string }{
		{opLandConfirm, `{"change":2147483647,"head":"` + strings.Repeat("a", 64) + `"}`},
		{opLandRun, `{"cards":["I-1","none"],"prepare":false,"timeout":21600}`},
		{opReviewRun, `{"range":"main..HEAD","task":"t","reviewers":["codex","claude-code"]}`},
		{opRunsStatus, `{"id":"x","lines":0}`},
		{opLandRun, `{"cards":["I-1","I-2"],"closes":["I-2"]}`},
		{opLandPlan, `{"closes_all":true}`},
		{opBranchStart, `{"name":"feat/new-thing","cards":["T-1","T-2"],"from":"origin/main"}`},
		{opCardsFromReview, `{"task":"fix-login","round":2,"finding":"r2-codex-F3","slug":"login-after-update"}`},
		{opCardsHeld, `{}`},
		{opBatchShow, `{"name":"r2/int"}`},
		{opBatchBlame, `{"check":"jst test ci (linux)","name":"r2/int"}`},
		{opBatchNew, `{"name":"r2-int","from":"origin/main","no_fetch":true}`},
		{opBatchAdd, `{"slice":"feat/parser","closes_all":true,"subject":"parser: read the header and the body"}`},
	}
	for _, each := range cases {
		operation, _ := operationNamed(each.operation)
		if _, problem := readArguments(operation, json.RawMessage(each.raw)); problem != nil {
			t.Errorf("%s %s: %v", each.operation, each.raw, problem)
		}
	}
	for _, tool := range definitions() {
		operation, _ := operationNamed(tool["name"].(string))
		properties := tool["inputSchema"].(map[string]any)["properties"].(map[string]any)
		for name, input := range operation.properties {
			if properties[name].(map[string]any)["type"] != input.kind {
				t.Errorf("%s.%s: the schema and the check differ", operation.name, name)
			}
		}
	}
}

// A run that records its end and lets its lock go between the first look at its end and the look
// at its lock is ended, never lost.
func TestARunEndingWhileItIsReadIsEndedNotLost(t *testing.T) {
	store := runStore{folder: t.TempDir(), now: time.Now}
	record := runRecord{ID: "20261221T120000-abcdef", Operation: opTestRun, Key: "test x", Worktree: "/w"}
	if err := os.WriteFile(store.logPath(record.ID), []byte("jst test: outcome=passed scope=x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	lock := store.lockFile(record.Worktree, record.Key)
	if err := os.MkdirAll(filepath.Dir(lock), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lock, []byte(record.ID+"\n"), 0o600); err != nil { // its holder named it
		t.Fatal(err)
	}
	store.held = func(string) bool {
		if err := store.writeEnd(record.ID, 0); err != nil { // the run ends right now
			t.Fatal(err)
		}
		return false
	}
	view := store.view(record, 0)
	if view.State != stateEnded || view.ExitStatus == nil || *view.ExitStatus != 0 || view.Outcome != "passed" {
		t.Fatalf("view %+v", view)
	}
}

// closes takes every card (closes_all) or some (closes), never both; each named one is a --closes ID.
func TestClosesIsAllOrTheCardsNamed(t *testing.T) {
	words, problem := landWords(arguments{Cards: []string{"T-1", "T-2"}, Closes: []string{"T-2"}})
	if want := []string{"--card", "T-1", "--card", "T-2", "--closes", "T-2"}; problem != nil || !slices.Equal(words, want) {
		t.Fatalf("words %q (%v), want %q", words, problem, want)
	}
	if _, problem := landWords(arguments{ClosesAll: true, Closes: []string{"T-1"}}); problem == nil || problem.Code != codeInvalidArgument {
		t.Fatalf("closes_all with closes: %v", problem)
	}
	for _, input := range []arguments{
		{Cards: []string{"T-1"}, Closes: []string{"T-9"}},
		{Cards: []string{"none"}, Reason: "docs", ClosesAll: true},
	} {
		if _, problem := landWords(input); problem == nil || problem.Code != codeInvalidArgument {
			t.Errorf("%+v: %v", input, problem)
		}
	}
	// Without cards, whether the branch's binding has the card is jst land's to say.
	for _, row := range []struct {
		input arguments
		want  []string
	}{{arguments{ClosesAll: true}, []string{"--closes"}}, {arguments{Closes: []string{"T-9"}}, []string{"--closes", "T-9"}}} {
		if words, problem := landWords(row.input); problem != nil || !slices.Equal(words, row.want) {
			t.Errorf("%+v: words %q (%v), want %q", row.input, words, problem, row.want)
		}
	}
}

func TestStartWordsAreJstStartsFlags(t *testing.T) {
	words, problem := startWords(arguments{Name: "feat/x", Cards: []string{"T-1", "T-2"}, From: "origin/main"})
	if want := []string{"start", "feat/x", "--card", "T-1", "--card", "T-2", "--from", "origin/main"}; problem != nil || !slices.Equal(words, want) {
		t.Fatalf("words %q (%v), want %q", words, problem, want)
	}
	words, problem = startWords(arguments{Name: "a", Cards: []string{"T-1"}, Exclusive: true})
	if want := []string{"start", "a", "--card", "T-1", "--exclusive"}; problem != nil || !slices.Equal(words, want) {
		t.Fatalf("words %q (%v), want %q", words, problem, want)
	}
	words, problem = startWords(arguments{Name: "a", Cards: []string{"T-1"}, Shared: true})
	if want := []string{"start", "a", "--card", "T-1", "--shared"}; problem != nil || !slices.Equal(words, want) {
		t.Fatalf("words %q (%v), want %q", words, problem, want)
	}
	for _, input := range []arguments{{Name: "-x"}, {Name: "a", Cards: []string{"none"}}, {Name: "a", From: "a..b"}, {Name: "a", Exclusive: true, Shared: true}} {
		if _, problem := startWords(input); problem == nil || problem.Code != codeInvalidArgument {
			t.Errorf("%+v: %v", input, problem)
		}
	}
}

// Arguments that are left out are none; an explicit null is no object, and must not read as "all".
func TestNullArgumentsAreRefused(t *testing.T) {
	for _, each := range operations {
		if _, problem := readArguments(each, json.RawMessage("null")); problem == nil || problem.Code != codeInvalidArgument {
			t.Errorf("%s with null: %v", each.name, problem)
		}
		if _, problem := readArguments(each, nil); (problem == nil) != (len(each.required) == 0) {
			t.Errorf("%s with no arguments: %v", each.name, problem)
		}
	}
}

// The error codes a report's schema lists are those its command's exit statuses have.
func TestAReportsErrorCodesAreItsCommands(t *testing.T) {
	for name, want := range map[string][]string{
		opCardsAssign:   {"failed", "invalid", "held", "busy", "unexpected"},
		opCardsUnassign: {"failed", "invalid", "busy", "unexpected"},
	} {
		operation, _ := operationNamed(name)
		failure, _ := members(operation.output["report"])["error"].(map[string]any)
		code, _ := members(failure)["code"].(map[string]any)
		if got, _ := code["enum"].([]string); !slices.Equal(got, want) {
			t.Errorf("%s: error codes %q, want %q", name, got, want)
		}
		if said, _ := failure["description"].(string); strings.Contains(said, "held") != slices.Contains(want, "held") {
			t.Errorf("%s: %q", name, said)
		}
	}
}

func TestAssignWordsAreJstCardsFlags(t *testing.T) {
	for _, row := range []struct {
		verb  string
		input arguments
		want  []string
	}{
		{"assign", arguments{Cards: []string{"T-1", "T-2"}}, []string{"cards", "assign", "T-1", "T-2", "--json"}},
		{"assign", arguments{Cards: []string{"T-1"}, Branch: "b", Exclusive: true}, []string{"cards", "assign", "T-1", "--branch", "b", "--exclusive", "--json"}},
		{"assign", arguments{Cards: []string{"T-1"}, Shared: true}, []string{"cards", "assign", "T-1", "--shared", "--json"}},
		{"unassign", arguments{Branch: "b"}, []string{"cards", "unassign", "--branch", "b", "--json"}},
	} {
		if words, problem := assignWords(row.verb, row.input); problem != nil || !slices.Equal(words, row.want) {
			t.Errorf("%+v: words %q (%v), want %q", row.input, words, problem, row.want)
		}
	}
	if _, problem := assignWords("assign", arguments{Cards: []string{"T-1"}, Exclusive: true, Shared: true}); problem == nil || problem.Code != codeInvalidArgument {
		t.Errorf("exclusive with shared: %v", problem)
	}
	// An empty value is no way to say "the default": of unassign it would mean every card.
	for _, row := range [][2]string{
		{opCardsUnassign, `{"cards":[]}`}, {opCardsUnassign, `{"branch":""}`}, {opCardsAssign, `{}`}, {opCardsAssign, `{"cards":["T-1"],"branch":"--json"}`},
		{opCardsShow, `{}`}, {opCardsShow, `{"card":"--json"}`}, {opCardsNext, `{"stage":""}`}, {opStageShow, `{"stage":"-x"}`}, {opStageShow, `{"stage":"a\nb"}`},
	} {
		operation, _ := operationNamed(row[0])
		if _, problem := readArguments(operation, json.RawMessage(row[1])); problem == nil || problem.Code != codeInvalidArgument {
			t.Errorf("%s %s: %v", row[0], row[1], problem)
		}
	}
	// A harness names its branches as it likes.
	assign, _ := operationNamed(opCardsAssign)
	if input, problem := readArguments(assign, json.RawMessage(`{"cards":["T-1"],"branch":"agent/fix-#12+é"}`)); problem != nil || input.Branch != "agent/fix-#12+é" {
		t.Errorf("a branch of another shape: %q (%v)", input.Branch, problem)
	}
}

// binding_defaults is a flag either way, and none when it was not given.
func TestBindingDefaultsIsAFlagWhenGiven(t *testing.T) {
	for _, row := range []struct{ given, flag string }{{``, ""}, {`"binding_defaults":true`, "--binding-defaults"}, {`"binding_defaults":false`, "--no-binding-defaults"}} {
		for name, wordsOf := range map[string]func(arguments) ([]string, *opError){opLandPlan: landWords, opLandRun: landWords, opBatchAdd: batchAddWords} {
			raw := "{" + row.given + "}"
			if name == opBatchAdd {
				raw = strings.TrimSuffix(`{"slice":"one",`+row.given, ",") + "}"
			}
			operation, _ := operationNamed(name)
			input, problem := readArguments(operation, json.RawMessage(raw))
			if problem != nil {
				t.Fatalf("%s %s: %v", name, raw, problem)
			}
			words, problem := wordsOf(input)
			var flags []string
			for _, word := range words {
				if strings.Contains(word, "binding-defaults") {
					flags = append(flags, word)
				}
			}
			if problem != nil || strings.Join(flags, " ") != row.flag {
				t.Errorf("%s %s: words %q (%v), want the flag %q", name, raw, words, problem, row.flag)
			}
		}
	}
}

// The last `bound cards:` line counts: a landing's plan has one, and its closing line may differ.
func TestTheBoundCardsAreThoseOfTheLastLine(t *testing.T) {
	const plan, closing, none = "bound cards: T-1, T-2 (policy at 0123456789)\n", "bound cards: T-2 (policy at 0123456789)", "bound cards: none (policy at 0123456789)\n"
	for _, row := range []struct {
		lines []string
		want  []string
	}{
		{[]string{"plan: open\n"}, nil},
		{[]string{"bound cards: what a hook says\n"}, nil},
		{[]string{plan, "jst land: planned\n"}, []string{"T-1", "T-2"}},
		{[]string{plan, "pushed\n", closing, "jst land: landed\n"}, []string{"T-2"}},
		{[]string{plan, none, "jst land: pending\n"}, []string{}},
	} {
		if got := boundBy(row.lines); !slices.Equal(got, row.want) || (got == nil) != (row.want == nil) {
			t.Errorf("%q: %#v, want %#v", row.lines, got, row.want)
		}
	}
}

// What an ended run's view holds beside its lines: a refused start its holders and nothing made, a
// landing or an add its bound cards (absent, or [] for none).
func TestTheViewOfAnEndedRunSaysHoldersAndBoundCards(t *testing.T) {
	const held = "card held\tT-1\tone\t/w/one\n"
	const bound, none = "bound cards: T-1 (policy at 0123456789)\n", "bound cards: none (policy at 0123456789)\n"
	for _, row := range []struct {
		operation string
		status    int
		log       string
		want      string // its start and bound_cards, as JSON
	}{
		{opBranchStart, 3, held, `{"start":{"cards":[],"held":[{"card":"T-1","branch":"one","worktree":"/w/one"}]}}`},
		{opBranchStart, 4, "jst start: busy\n", `{}`},
		{opBatchNew, 4, "jst batch new: busy\n", `{}`},
		{opLandRun, 0, bound + "opened\n" + none + "jst land: landed\n", `{"bound_cards":[]}`},
		{opLandRun, 1, bound + "jst land: refused\n", `{"bound_cards":["T-1"]}`},
		{opLandRun, 2, "jst land: invalid\n", `{}`},
		{opBatchAdd, 0, bound, `{"bound_cards":["T-1"]}`},
		{opBatchAdd, 0, "one is in batch int at abc already: nothing to add\n", `{}`},
	} {
		store := runStore{folder: t.TempDir(), now: time.Now}
		id, err := store.newID()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(store.logPath(id), []byte(row.log), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := store.writeEnd(id, row.status); err != nil {
			t.Fatal(err)
		}
		view := store.view(runRecord{ID: id, Operation: row.operation, Worktree: store.folder}, 0)
		got, err := json.Marshal(struct {
			Start      *startMade `json:"start,omitempty"`
			BoundCards []string   `json:"bound_cards,omitzero"`
		}{view.Start, view.BoundCards})
		if err != nil || string(got) != row.want {
			t.Errorf("%s exit %d %q: %s (%v), want %s", row.operation, row.status, row.log, got, err, row.want)
		}
	}
}

// What the operations say is a reference: no order of work, and nothing of what was cut before release.
func TestTheDescriptionsPrescribeNoOrderOfWork(t *testing.T) {
	order := regexp.MustCompile(`(?i)work for a card|starts with|work there|files the rounds under|ask the owner to run|to start|next step|after a compaction|` +
		`as their branches have them|, then in its worktree|once per slice|then land|land the batch with|instead of .git worktree|` +
		`then call|before you|after that|give it as repo|where the work goes on|add slices with`)
	factual := strings.NewReplacer("the commit or branch to start from", "") // an input's meaning
	data, err := json.Marshal(definitions())
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"the definitions": string(data), "the instructions": instructions, "the usage": usage} {
		if found := order.FindAllString(factual.Replace(strings.Join(strings.Fields(text), " ")), -1); len(found) > 0 {
			t.Errorf("%s prescribe: %q", name, found)
		}
	}
}

// The reference page says what a program cannot read from a schema alone.
func TestTheReferenceSaysWhatTheRunsAndTheWordsMean(t *testing.T) {
	page := strings.Join(strings.Fields(Reference()), " ")
	for _, part := range []string{"`busy` has two meanings", "Absent when the command printed no such line", "`[]` when it said none",
		"After a `branch.start` refused for a held card (exit status 3) only `held` and an empty `cards`", "malformed call, never a command's own refusal"} {
		if !strings.Contains(page, part) {
			t.Errorf("the reference lacks %q", part)
		}
	}
}

func TestBatchWordsAreJstBatchsFlags(t *testing.T) {
	words, problem := batchNewWords(arguments{Name: "r2-int", From: "origin/main", NoFetch: true})
	if want := []string{"batch", "new", "r2-int", "--from", "origin/main", "--no-fetch"}; problem != nil || !slices.Equal(words, want) {
		t.Fatalf("batch new words %q (%v), want %q", words, problem, want)
	}
	words, problem = batchAddWords(arguments{Slice: "feat/x", ClosesAll: true, Subject: "x: do the thing"})
	if want := []string{"batch", "add", "feat/x", "--closes", "--subject", "x: do the thing"}; problem != nil || !slices.Equal(words, want) {
		t.Fatalf("batch add words %q (%v), want %q", words, problem, want)
	}
	for _, input := range []arguments{{Name: "-x"}, {Name: "a", From: "a..b"}, {Name: "a", From: "--exec"}} {
		if _, problem := batchNewWords(input); problem == nil || problem.Code != codeInvalidArgument {
			t.Errorf("batch new %+v: %v", input, problem)
		}
	}
	for _, input := range []arguments{{Slice: "-x"}, {Slice: "a", Subject: "--closes"}, {Slice: "a", Subject: "two\nlines"}, {Slice: "a", Subject: "a\x7f"}} {
		if _, problem := batchAddWords(input); problem == nil || problem.Code != codeInvalidArgument {
			t.Errorf("batch add %+v: %v", input, problem)
		}
	}
	words, problem = batchBlameWords(arguments{Check: "jst test ci (linux)", Name: "r2-int"})
	if want := []string{"batch", "blame", "jst test ci (linux)", "r2-int", "--json"}; problem != nil || !slices.Equal(words, want) {
		t.Fatalf("batch blame words %q (%v), want %q", words, problem, want)
	}
	for _, input := range []arguments{{Check: "--json"}, {Check: "a\nb"}, {Check: "lint", Name: "-x"}} {
		if _, problem := batchBlameWords(input); problem == nil || problem.Code != codeInvalidArgument {
			t.Errorf("batch blame %+v: %v", input, problem)
		}
	}
	one, two, five := 1, 2, 5
	for _, each := range []struct {
		operation string
		status    *int
		want      string
	}{{opBatchAdd, &one, "not added"}, {opBatchAdd, &two, "refused"}, {opBatchShow, &five, "unexpected"}, {opBatchNew, &two, "refused"}, {opCardsHeld, &two, "invalid"}} {
		if got := outcomeOf(each.operation, each.status, ""); got != each.want {
			t.Errorf("%s exit %d: %q, want %q", each.operation, *each.status, got, each.want)
		}
	}
}

// An ended batch.add run says what it did: from its exit status, its `nothing to add` line, and the
// line of a squash stopped at a conflict (a re-add's conflict changed nothing: not added).
func TestABatchAddRunSaysWhatItDid(t *testing.T) {
	folder := t.TempDir() // no checkout: git names no unmerged file
	cases := []struct {
		status   int
		lines    []string
		outcome  string
		conflict bool
	}{
		{0, []string{"jst bg: 1-2 started", "one at abc added to batch int as def: one: x\n"}, "added", false},
		{0, []string{"one is in batch int at abc already: nothing to add\n", "jst bg: 1-2 ended"}, "nothing to add", false},
		{1, []string{"jst batch add: the squash of three stopped at a conflict in: shared.txt. Resolve, `git add` them\n"}, "conflict", true},
		{1, []string{"jst batch add: the commits of three since abc conflict with the batch in: shared.txt; nothing changed.\n"}, "not added", false},
		{2, []string{"jst batch add: there is no branch x here\n"}, "refused", false},
		{5, nil, "unexpected", false},
	}
	for _, each := range cases {
		added := addedBy(folder, each.status, each.lines)
		if added.Outcome != each.outcome || (added.Conflict != nil) != each.conflict {
			t.Errorf("exit %d %q: %+v, want %s", each.status, each.lines, added, each.outcome)
		}
		if added.Conflict != nil && (added.Conflict.Files == nil || added.Conflict.Next != squashNext) {
			t.Errorf("the conflict %+v", added.Conflict)
		}
	}
}

// A card named twice is one card in the command and the answer, in the order first given.
func TestACardNamedTwiceIsOneCard(t *testing.T) {
	start, _ := operationNamed(opBranchStart)
	input, problem := readArguments(start, json.RawMessage(`{"name":"a","cards":["T-2","T-1","T-2"]}`))
	if problem != nil || !slices.Equal(input.Cards, []string{"T-2", "T-1"}) {
		t.Fatalf("cards %q (%v)", input.Cards, problem)
	}
	landRun, _ := operationNamed(opLandRun)
	input, problem = readArguments(landRun, json.RawMessage(`{"cards":["T-1","T-1"],"closes":["T-1","T-1"]}`))
	if problem != nil || !slices.Equal(input.Cards, []string{"T-1"}) || !slices.Equal(input.Closes, []string{"T-1"}) {
		t.Fatalf("cards %q closes %q (%v)", input.Cards, input.Closes, problem)
	}
	if words, _ := landWords(input); !slices.Equal(words, []string{"--card", "T-1", "--closes", "T-1"}) {
		t.Fatalf("words %q", words)
	}
}
