package scopes

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/receipts"
)

// guardSection is a gate whose first step runs the shell words given, and a second step that
// counts its runs.
func guardSection(preparation string) map[string]any {
	return map[string]any{"judge": "exit", "timeout": 600,
		"scopes": map[string]any{
			"gate":  map[string]any{"steps": argv("prepare", "verify")},
			"x-gen": map[string]any{"run": argv("sh", "-c", preparation), "kind": "check"},
		},
		"steps": map[string]any{
			"prepare": map[string]any{"run": argv("sh", "-c", preparation), "kind": "check"},
			"verify":  map[string]any{"run": counted("verified", "true"), "kind": "check"},
		}}
}

func TestACleanCopyRunIsUnjudgedWhenAStepChangesTheTree(t *testing.T) {
	for _, each := range []struct {
		name, preparation, path string
	}{
		{"tracked file", `printf changed > Sources/a.swift`, " M Sources/a.swift"},
		{"untracked file", `touch generated.txt`, "?? generated.txt"},
		{"staged file", `touch staged.txt && git add staged.txt`, "A  staged.txt"},
		{"HEAD", `git -c user.name=t -c user.email=t@example.invalid commit -q --allow-empty -m moved`, "HEAD differs"},
	} {
		t.Run(each.name, func(t *testing.T) {
			w := newWorld(t, guardSection(each.preparation), nil)
			w.commit()
			w.expectStatus(w.jst("gate", "--commit", "HEAD"), receipts.StatusUnjudged)
			w.expectSaid("clean copy, after step prepare: ")
			w.expectSaid(each.path)
			if w.counter("verified") != 0 {
				t.Fatal("a step ran on a tree a step had changed")
			}
			gate := w.lastRecord(receipts.EventGate)
			if gate.Text("outcome") != receipts.OutcomeUnjudged || gate.Text("why") != "failed at prepare" ||
				gate["clean"] != true || gate["clean_at_end"] != false {
				t.Fatalf("the gate line: %v", gate)
			}
		})
	}
}

func TestACleanCopyRunPassesWhenAStepWritesOnlyIgnoredFiles(t *testing.T) {
	w := newWorld(t, guardSection(`mkdir -p .build && touch .build/product`), nil)
	w.commit()
	w.expectStatus(w.jst("gate", "--commit", "HEAD"), 0)
	gate := w.lastRecord(receipts.EventGate)
	if gate.Text("outcome") != receipts.OutcomePassed || gate["clean_at_end"] != true || w.counter("verified") != 1 {
		t.Fatalf("the gate line: %v", gate)
	}
}

func TestACleanCopyLeafScopeIsUnjudgedWhenItChangesTheTree(t *testing.T) {
	w := newWorld(t, guardSection(`touch generated.txt`), nil)
	w.commit()
	w.expectStatus(w.jst("x-gen", "--commit", "HEAD"), receipts.StatusUnjudged)
	w.expectSaid("clean copy, after step x-gen: a step changed the tree or the index (?? generated.txt)")
	if run := w.lastRecord(receipts.EventRun); run.Text("outcome") != receipts.OutcomeUnjudged || run["clean_at_end"] != false {
		t.Fatalf("the run line: %v", run)
	}
}

func TestAChangedRangeOnACleanCopyIsUnjudgedWhenItChangesTheTree(t *testing.T) {
	section := selectionSection()
	objectOf(objectOf(section["scopes"])["quick"])["run"] = argv("sh", "-c", `touch generated.txt; echo ran 1 tests`)
	w := newWorld(t, section, nil)
	w.repo.Commit("docs", map[string]string{"docs/new.md": "new\n"})
	w.expectStatus(w.jst("changed", "main..HEAD"), receipts.StatusUnjudged)
	w.expectSaid("clean copy, after step quick: ")
}

func TestAWorkingTreeRunRecordsWhetherItsTreeWasCleanAtTheEnd(t *testing.T) {
	w := newWorld(t, guardSection(`touch generated.txt`), nil)
	w.commit()
	// The working tree is not guarded: the run passes, and its line says the tree changed.
	w.expectStatus(w.jst("gate"), 0)
	if gate := w.lastRecord(receipts.EventGate); gate["clean"] != true || gate["clean_at_end"] != false {
		t.Fatalf("the gate line: %v", gate)
	}
}

func TestTheRunsLastLineCarriesItsTreeAndGraph(t *testing.T) {
	section := guardSection(`true`)
	w := newWorld(t, section, nil)
	w.commit()
	w.expectStatus(w.jst("gate", "--commit", "HEAD"), 0)
	gate := w.lastRecord(receipts.EventGate)
	if gate.Text("tree") != w.repo.Git("rev-parse", "HEAD^{tree}") || gate.Text("graph") != graphDigest(section, []string{"gate"}) {
		t.Fatalf("the gate line: %v", gate)
	}
	w.expectStatus(w.jst("x-gen"), 0)
	if run := w.lastRecord(receipts.EventRun); run.Text("graph") != graphDigest(section, []string{"x-gen"}) || run["clean_at_end"] != true {
		t.Fatalf("the run line: %v", run)
	}
}

func TestTheGraphDigestFollowsTheDefinitionOfEveryNodeReached(t *testing.T) {
	section := guardSection(`true`)
	digest := graphDigest(section, []string{"gate"})
	if graphDigest(guardSection(`true`), []string{"gate"}) != digest {
		t.Fatal("the same graph has two digests")
	}
	changed := []map[string]any{
		with(section, "steps", "verify", map[string]any{"run": argv("sh", "-c", "false"), "kind": "check"}),
		with(section, "steps", "verify", map[string]any{"run": counted("verified", "true"), "kind": "check", "timeout": 5}),
		with(section, "scopes", "gate", map[string]any{"steps": argv("prepare")}),
	}
	for index, other := range changed {
		if graphDigest(other, []string{"gate"}) == digest {
			t.Fatalf("change %d left the digest as it was", index)
		}
	}
	// A node the scope does not reach is not part of its graph.
	if graphDigest(with(section, "scopes", "x-gen", map[string]any{"run": argv("false")}), []string{"gate"}) != digest {
		t.Fatal("a node outside the graph changed its digest")
	}
}

// passed runs `jst test passed ARGS` in the world.
func (w *world) passed(args ...string) int {
	w.t.Helper()
	return w.tester().passed(args)
}

func TestTestPassedFindsAWholePassOfTheScopeOnTheCommit(t *testing.T) {
	w := newWorld(t, guardSection(`true`), nil)
	w.commit()
	commit := w.repo.Git("rev-parse", "HEAD")
	w.expectStatus(w.passed("--scope", "gate"), 1)
	w.expectSaid("no pass of gate on " + commit[:12])

	w.expectStatus(w.jst("gate", "--commit", "HEAD"), 0)
	w.expectStatus(w.passed("--scope", "gate", "--commit", commit), 0)
	if !strings.HasPrefix(w.stdout.String(), "gate passed on "+commit[:12]) {
		t.Fatalf("stdout: %q", w.stdout.String())
	}
	w.expectStatus(w.passed("--scope", "gate", "--json"), 0)
	var answer map[string]any
	if err := json.Unmarshal(w.stdout.Bytes(), &answer); err != nil || answer["passed"] != true || answer["commit"] != commit {
		t.Fatalf("json: %v %s", err, w.stdout.String())
	}
	// Another scope's pass, and another commit, are not this one.
	w.expectStatus(w.passed("--scope", "x-gen"), 1)
	w.repo.Commit("more", map[string]string{"docs/new.md": "new\n"})
	w.expectStatus(w.passed("--scope", "gate"), 1)
}

func TestTestPassedRefusesAPassOverAnotherGraph(t *testing.T) {
	w := newWorld(t, guardSection(`true`), nil)
	w.commit()
	w.expectStatus(w.jst("gate", "--commit", "HEAD"), 0)
	// jackstay.json here now defines verify otherwise: the pass is not of this graph.
	w.configure(with(guardSection(`true`), "steps", "verify", map[string]any{"run": argv("true"), "kind": "check"}), nil)
	w.expectStatus(w.passed("--scope", "gate", "--commit", "HEAD"), 1)
	w.expectSaid("ran another graph than jackstay.json defines now")
}

func TestTestPassedRefusesAnUnjudgedRunAndAChangedTree(t *testing.T) {
	w := newWorld(t, guardSection(`touch generated.txt`), nil)
	w.commit()
	w.expectStatus(w.jst("gate", "--commit", "HEAD"), receipts.StatusUnjudged)
	w.expectStatus(w.passed("--scope", "gate"), 1)
	w.expectSaid("ended unjudged")
	// In the working tree the run passes, but its tree was not clean at the end.
	w.expectStatus(w.jst("gate"), 0)
	w.expectStatus(w.passed("--scope", "gate"), 1)
	w.expectSaid("ended on a tree that was not clean")
}

func TestTestPassedRefusesABadRequest(t *testing.T) {
	w := newWorld(t, guardSection(`true`), nil)
	w.commit()
	for _, args := range [][]string{{}, {"--scope"}, {"--scope", "gate", "--bogus"}, {"--scope", "nothing"},
		{"--scope", "gate", "--commit", "no-such-commit"}, {"--scope", "gate", "--commit", "-x"}} {
		w.expectStatus(w.passed(args...), statusRefused)
	}
}

func TestTestPassedRefusesANarrowedOrSelectedRun(t *testing.T) {
	w := newWorld(t, guardSection(`true`), nil)
	w.commit()
	w.expectStatus(w.jst("x-gen", "--base", "HEAD", "--commit", "HEAD"), 0)
	if run := w.lastRecord(receipts.EventRun); run["narrowed"] != true {
		t.Fatalf("the run line: %v", run)
	}
	w.expectStatus(w.passed("--scope", "x-gen"), 1)
	w.expectSaid("ran part of the scope")
	w.expectStatus(w.jst("x-gen", "--commit", "HEAD"), 0)
	w.expectStatus(w.passed("--scope", "x-gen"), 0)

	section := selectionSection()
	selected := newWorld(t, section, nil)
	selected.repo.Commit("docs", map[string]string{"docs/new.md": "new\n"})
	selected.expectStatus(selected.jst("changed", "main..HEAD"), 0)
	if run := selected.lastRecord(receipts.EventRun); run.Text("scope") != "quick" || run["narrowed"] != true {
		t.Fatalf("the run line: %v", run)
	}
	selected.expectStatus(selected.passed("--scope", "quick"), 1)
}

func TestTestPassedCountsARunThatSkippedNodesOnlyForItsSystem(t *testing.T) {
	section := guardSection(`true`)
	section = with(section, "scopes", "x-elsewhere", map[string]any{"run": argv("true"), "kind": "check", "systems": argv("linux")})
	section = with(section, "scopes", "gate", map[string]any{"deps": argv("verify", "x-elsewhere")})
	w := newWorld(t, section, nil)
	w.system = "darwin"
	w.commit()
	w.expectStatus(w.jst("gate", "--commit", "HEAD"), 0)
	gate := w.lastRecord(receipts.EventGate)
	if skipped, _ := gate["skipped"].([]any); len(skipped) != 1 || skipped[0] != "x-elsewhere" || gate.Text("system") != "darwin" {
		t.Fatalf("the gate line: %v", gate)
	}
	w.expectStatus(w.passed("--scope", "gate"), 1)
	w.expectSaid("--system darwin counts it")
	w.expectStatus(w.passed("--scope", "gate", "--system", "linux"), 1)
	w.expectStatus(w.passed("--scope", "gate", "--system", "darwin"), 0)
}

func TestTestPassedSaysARecordPredatesWhatItNeeds(t *testing.T) {
	want := passWanted{project: "demo", scope: "gate", commit: "c", graph: "g"}
	old := receipts.Record{"event": receipts.EventGate, "project": "demo", "scope": "gate", "head": "c", "clean": true,
		"outcome": receipts.OutcomePassed}
	if why := want.missing(old); !strings.Contains(why, "run it again") {
		t.Fatalf("why: %q", why)
	}
}

func TestACleanCopyKeepsTheCheckoutsOwnIgnoreRules(t *testing.T) {
	w := newWorld(t, guardSection(`mkdir -p local-only && touch local-only/product`), nil)
	w.commit()
	exclude := filepath.Join(w.repo.Root, ".git", "info", "exclude")
	if err := os.MkdirAll(filepath.Dir(exclude), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exclude, []byte("local-only/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	w.expectStatus(w.jst("gate", "--commit", "HEAD"), 0)
}
