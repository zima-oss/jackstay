package mcpserver

import (
	"encoding/json"
	"os"
	"path/filepath"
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
	if len(ids) != runsKept {
		t.Fatalf("%d runs kept, want %d", len(ids), runsKept)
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
	place := checkout{dir: t.TempDir()}
	for _, input := range []arguments{
		{Cards: []string{"T-1"}, Closes: []string{"T-9"}},
		{Cards: []string{"none"}, Reason: "docs", ClosesAll: true},
	} {
		if problem := checkCloses(place, input); problem == nil || problem.Code != codeInvalidArgument {
			t.Errorf("%+v: %v", input, problem)
		}
	}
	if problem := checkCloses(place, arguments{Cards: []string{"T-1", "T-2"}, Closes: []string{"T-1"}}); problem != nil {
		t.Fatalf("a card among cards: %v", problem)
	}
}

func TestStartWordsAreJstStartsFlags(t *testing.T) {
	words, problem := startWords(arguments{Name: "feat/x", Cards: []string{"T-1", "T-2"}, From: "origin/main"})
	if want := []string{"start", "feat/x", "--card", "T-1", "--card", "T-2", "--from", "origin/main"}; problem != nil || !slices.Equal(words, want) {
		t.Fatalf("words %q (%v), want %q", words, problem, want)
	}
	for _, input := range []arguments{{Name: "-x"}, {Name: "a", Cards: []string{"none"}}, {Name: "a", From: "a..b"}} {
		if _, problem := startWords(input); problem == nil || problem.Code != codeInvalidArgument {
			t.Errorf("%+v: %v", input, problem)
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
