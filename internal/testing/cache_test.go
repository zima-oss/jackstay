package scopes

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// cacheSection is a graph x-top → x-b → x-a of checks that count their runs, x-b failing while its
// flag is set, and x-other beside them.
func cacheSection() map[string]any {
	check := func(name, then string) map[string]any {
		return map[string]any{"run": counted(name, then), "judge": "exit", "kind": "check"}
	}
	b := check("b", `test ! -f "$SIDE/b-fails"`)
	b["deps"] = argv("x-a")
	return map[string]any{"timeout": 600, "scopes": map[string]any{
		"x-a":      check("a", "true"),
		"x-b":      b,
		"x-other":  check("other", "true"),
		"x-top":    map[string]any{"deps": argv("x-b", "x-other")},
		"x-only-a": map[string]any{"deps": argv("x-a")},
	}}
}

func newCacheWorld(t *testing.T, section map[string]any, more map[string]any) *world {
	t.Helper()
	w := newWorld(t, section, more)
	// One commit past main: HEAD is not the tip of a branch where nothing is reused.
	w.commit()
	return w
}

// stepOf is a node's line in the last gate record.
func (w *world) stepOf(name string) map[string]any {
	w.t.Helper()
	for _, raw := range items(w.lastRecord("gate")["steps"]) {
		if line := objectOf(raw); textOf(line["step"]) == name {
			return line
		}
	}
	w.t.Fatalf("no step %s in the gate line", name)
	return nil
}

func (w *world) cacheEntries() []string {
	w.t.Helper()
	found, err := filepath.Glob(filepath.Join(w.repo.Home, "cache", "test", "*.json"))
	if err != nil {
		w.t.Fatal(err)
	}
	return found
}

func TestANewCopyOfTheSameCommitRunsNothingAndStillPasses(t *testing.T) {
	w := newCacheWorld(t, cacheSection(), nil)
	w.expectStatus(w.jst("x-b", "--commit", "HEAD"), 0)
	w.expectCounters("a b", 1, 1)
	if line := w.stepOf("x-b"); line["cache"] != "written" || line["cached"] != nil {
		t.Fatalf("the first run's step: %v", line)
	}
	first := w.lastRecord("gate")
	w.expectStatus(w.jst("x-b", "--commit", "HEAD"), 0)
	w.expectCounters("a b", 1, 1)
	w.expectLast("outcome=passed (x-b")
	gate := w.lastRecord("gate")
	if gate.Text("outcome") != "passed" || gate["clean"] != true || gate.Text("head") != first.Text("head") || gate.Inside() {
		t.Fatalf("the gate line does not vouch for the head as jst land reads it: %v", gate)
	}
	for _, name := range []string{"x-a", "x-b"} {
		line := w.stepOf(name)
		if line["outcome"] != "passed" || textOf(line["cached"]) == "" || line["saved_seconds"] == nil {
			t.Fatalf("step %s: %v", name, line)
		}
	}
	// Each cached line names its scope, as a run line does: `jst cards report` reads it.
	if cached := w.records("cached"); len(cached) != 2 || cached[0].Text("gate_run_id") != gate.Text("gate_run_id") ||
		cached[0].Text("scope") != "x-a" || cached[1].Text("scope") != "x-b" {
		t.Fatalf("cached lines: %v", cached)
	}
	w.expectSaid("step x-a: cached: passed in run ")
}

func TestMovingTheBaseRerunsOnlyTheNodesThatReadIt(t *testing.T) {
	section := cacheSection()
	section = with(section, "scopes", "x-based", map[string]any{"run": argv("sh", "-c", `echo run >> "$SIDE/based"; echo "$1"`, "sh", "{base}"),
		"base": "main", "judge": "exit", "kind": "check"})
	section = with(section, "scopes", "x-top", map[string]any{"deps": argv("x-a", "x-based")})
	w := newCacheWorld(t, section, nil)
	w.expectStatus(w.jst("x-top", "--commit", "HEAD"), 0)
	w.expectStatus(w.jst("x-top", "--commit", "HEAD"), 0)
	w.expectCounters("a based", 1, 1)
	work := w.repo.Git("rev-parse", "HEAD")
	w.repo.Git("checkout", "-q", "main")
	w.repo.Commit("on main", map[string]string{"Sources/main.swift": "let m = 1\n"})
	w.repo.Git("checkout", "-q", "work")
	if w.repo.Git("rev-parse", "HEAD") != work {
		t.Fatal("work moved")
	}
	w.expectStatus(w.jst("x-top", "--commit", "HEAD"), 0)
	w.expectCounters("a based", 1, 2)
}

func TestAFailedHashIsCachedOnNoPassUntilItsMarkerExpires(t *testing.T) {
	w := newCacheWorld(t, cacheSection(), nil)
	w.flag("b-fails", true)
	w.expectStatus(w.jst("x-b", "--commit", "HEAD"), 1)
	if line := w.stepOf("x-b"); line["cache"] != "failure recorded" {
		t.Fatalf("the failed step: %v", line)
	}
	w.flag("b-fails", false)
	w.expectStatus(w.jst("x-b", "--commit", "HEAD"), 0)
	w.expectLast("outcome=passed")
	if line := w.stepOf("x-b"); !strings.HasPrefix(textOf(line["cache"]), "not written: a failure of this hash") {
		t.Fatalf("the rerun that passed: %v", line)
	}
	w.expectStatus(w.jst("x-b", "--commit", "HEAD"), 0)
	w.expectCounters("a b", 1, 3)
	// The marker lives for the age limit (72 h) and a day; the entry of x-a is older than 72 h by then.
	w.clock.Advance(97 * time.Hour)
	w.expectStatus(w.jst("x-b", "--commit", "HEAD"), 0)
	if line := w.stepOf("x-b"); line["cache"] != "written" {
		t.Fatalf("after the marker expired: %v", line)
	}
	w.expectStatus(w.jst("x-b", "--commit", "HEAD"), 0)
	w.expectCounters("a b", 2, 4)
}

func TestCacheFalseRunsTheScopeAndItsDependantsEveryTime(t *testing.T) {
	section := with(cacheSection(), "scopes", "x-a", map[string]any{"run": counted("a", "true"), "judge": "exit", "kind": "check",
		"cache": false})
	w := newCacheWorld(t, section, nil)
	for range 2 {
		w.expectStatus(w.jst("x-top", "--commit", "HEAD"), 0)
	}
	w.expectCounters("a b other", 2, 2, 1)
	w.expectSaid("step x-a: cache=off (`cache: false`)")
	w.expectSaid("step x-b: cache=off (its dep x-a has no hash)")
	if line := w.stepOf("x-b"); line["cache"] != "off: its dep x-a has no hash" {
		t.Fatalf("step x-b: %v", line)
	}
}

func TestADirtyCheckoutHasNoCache(t *testing.T) {
	w := newCacheWorld(t, cacheSection(), nil)
	w.repo.Write(map[string]string{"notes.txt": "not committed\n"})
	for range 2 {
		w.expectStatus(w.jst("x-b"), 0)
	}
	w.expectCounters("a b", 2, 2)
	w.expectSaid("cache=off (not clean: a file is changed or untracked (notes.txt))")
	if entries := w.cacheEntries(); len(entries) != 0 {
		t.Fatalf("entries written from a dirty checkout: %v", entries)
	}
}

func TestNoReuseRunsEverythingAndStillWrites(t *testing.T) {
	w := newCacheWorld(t, cacheSection(), nil)
	w.expectStatus(w.jst("x-b", "--commit", "HEAD"), 0)
	w.expectStatus(w.jst("x-b", "--commit", "HEAD", "--no-reuse"), 0)
	w.expectSaid("cache: no lookups (--no-reuse); a pass is still written")
	w.expectCounters("a b", 2, 2)
	if line := w.stepOf("x-b"); line["cache"] != "written" {
		t.Fatalf("step x-b: %v", line)
	}
	w.expectStatus(w.jst("x-b", "--commit", "HEAD"), 0)
	w.expectCounters("a b", 2, 2)
}

func TestAnInputRewrittenWhileTheNodeRanWritesNoEntry(t *testing.T) {
	section := with(cacheSection(), "scopes", "x-a", map[string]any{"judge": "exit", "kind": "check",
		"run": counted("a", `content=$(cat Sources/a.swift); printf '%s\n' "$content" > Sources/a.swift`)})
	w := newCacheWorld(t, section, nil)
	w.expectStatus(w.jst("x-b", "--commit", "HEAD"), 0)
	if line := w.stepOf("x-a"); line["cache"] != "not written: an input was rewritten while it ran" {
		t.Fatalf("step x-a: %v", line)
	}
	w.expectStatus(w.jst("x-b", "--commit", "HEAD"), 0)
	w.expectCounters("a b", 2, 1)
}

func TestHeadOnANoReuseBranchLooksNothingUpAndStillWrites(t *testing.T) {
	w := newCacheWorld(t, cacheSection(), nil)
	w.configure(cacheSection(), map[string]any{"receipts": map[string]any{"inputs": []any{"."}, "toolchain": []any{},
		"env": []any{"DEMO_*"}, "no_reuse_branches": []any{"work"}}})
	w.commit()
	for range 2 {
		w.expectStatus(w.jst("x-b"), 0)
	}
	w.expectCounters("a b", 2, 2)
	w.expectSaid("cache: no lookups (the branch is work); a pass is still written")
	if entries := w.cacheEntries(); len(entries) != 2 {
		t.Fatalf("entries: %v", entries)
	}
}

func TestAScopeToolchainRekeysOnlyItsNodeAndItsDependants(t *testing.T) {
	b := map[string]any{"run": counted("b", "true"), "judge": "exit", "kind": "check", "deps": argv("x-a"),
		"toolchain": []any{argv("sh", "-c", `cat "$SIDE/tool"`)}}
	section := with(cacheSection(), "scopes", "x-b", b)
	section = with(section, "scopes", "x-c", map[string]any{"run": counted("c", "true"), "judge": "exit", "kind": "check",
		"deps": argv("x-b")})
	section = with(section, "scopes", "x-top", map[string]any{"deps": argv("x-c", "x-other")})
	w := newCacheWorld(t, section, nil)
	if err := os.WriteFile(w.at("tool"), []byte("tool 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	w.expectStatus(w.jst("x-top", "--commit", "HEAD"), 0)
	w.expectStatus(w.jst("x-top", "--commit", "HEAD"), 0)
	w.expectCounters("a b c other", 1, 1, 1, 1)
	if err := os.WriteFile(w.at("tool"), []byte("tool 2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	w.expectStatus(w.jst("x-top", "--commit", "HEAD"), 0)
	w.expectCounters("a b c other", 1, 2, 2, 1)
	// A toolchain command that fails turns the cache off for its node and dependants only.
	w.flag("tool", false)
	w.expectStatus(w.jst("x-top", "--commit", "HEAD"), 0)
	w.expectCounters("a b c other", 1, 3, 3, 1)
	w.expectSaid("step x-b: cache=off (the toolchain command sh -c cat \"$SIDE/tool\" failed (1))")
	w.expectSaid("step x-c: cache=off (its dep x-b has no hash)")
}

func TestAReadOnlyCacheServesHitsAndSaysWhatItCannotWrite(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes into a read-only folder")
	}
	w := newCacheWorld(t, cacheSection(), nil)
	w.expectStatus(w.jst("x-only-a", "--commit", "HEAD"), 0)
	folder := filepath.Join(w.repo.Home, "cache", "test")
	if err := os.Chmod(folder, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(folder, 0o700) })
	w.expectStatus(w.jst("x-b", "--commit", "HEAD"), 0)
	w.expectLast("outcome=passed")
	w.expectCounters("a b", 1, 1)
	w.expectSaid("step x-b: cache: not written (")
	if line := w.stepOf("x-b"); !strings.HasPrefix(textOf(line["cache"]), "not written: ") {
		t.Fatalf("step x-b: %v", line)
	}
}

func TestTheCacheKeysAreCheckedOnScopes(t *testing.T) {
	section := with(cacheSection(), "scopes", "x-top", map[string]any{"deps": argv("x-b"), "cache": false})
	section = with(section, "scopes", "x-a", map[string]any{"run": argv("true"), "toolchain": []any{[]any{}}})
	problems := joinProblems(Problems(section))
	for _, wanted := range []string{"`test.scopes.x-top.cache` belongs to a step that runs a command",
		"`test.scopes.x-a.toolchain[0]` is an empty command"} {
		if !strings.Contains(problems, wanted) {
			t.Fatalf("problems %q lack %q", problems, wanted)
		}
	}
}

func TestThePinnedGateCountsCachedNodes(t *testing.T) {
	w := newCacheWorld(t, with(cacheSection(), "scopes", "gate", map[string]any{"deps": argv("x-b")}), nil)
	commit := w.repo.Git("rev-parse", "HEAD")
	if runID, status := w.tester().pinnedGate(commit); status != 0 || runID == "" {
		t.Fatalf("the first pinned gate: %q %d; stderr:\n%s", runID, status, w.stderr.String())
	}
	runID, status := w.tester().pinnedGate(commit)
	if status != 0 || runID == "" {
		t.Fatalf("the cached pinned gate: %q %d; stderr:\n%s", runID, status, w.stderr.String())
	}
	w.expectCounters("a b", 1, 1)
	if gate := w.lastRecord("gate"); gate.Text("pinned_candidate") != commit || textOf(w.stepOf("x-b")["cached"]) == "" {
		t.Fatalf("the pinned gate's line: %v", gate)
	}
}

func TestTheCacheIsOptedIntoThroughTheReceiptsSection(t *testing.T) {
	for _, each := range []struct {
		receipts any
		why      string
	}{
		{nil, "cache=off (jackstay.json has no receipts section)"},
		{map[string]any{"toolchain": []any{}, "env": []any{"DEMO_*"}}, "cache=off (jackstay.json names no receipts.inputs)"},
	} {
		w := newWorld(t, cacheSection(), nil)
		more := map[string]any{"receipts": each.receipts}
		if each.receipts == nil {
			// configText always writes a receipts section; a test section alone has none.
			config := map[string]any{"jackstay_schema": 3, "project": "demo", "test": cacheSection()}
			data, err := json.MarshalIndent(config, "", " ")
			if err != nil {
				t.Fatal(err)
			}
			w.repo.Write(map[string]string{"jackstay.json": string(data)})
		} else {
			w.configure(cacheSection(), more)
		}
		w.commit()
		for range 2 {
			w.expectStatus(w.jst("x-b", "--commit", "HEAD"), 0)
		}
		w.expectCounters("a b", 2, 2)
		w.expectSaid(each.why)
		if entries := w.cacheEntries(); len(entries) != 0 {
			t.Fatalf("entries written: %v", entries)
		}
	}
}
