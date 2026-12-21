package scopes

import (
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/config"
)

func selectionSection() map[string]any {
	return map[string]any{
		"judge": "steps",
		"selection": map[string]any{
			"order": []any{"quick", "full", "gate"},
			"rules": []any{
				map[string]any{"glob": "docs/**", "scope": "quick"},
				map[string]any{"glob": "Sources/**", "scope": "full"},
			},
		},
		"scopes": map[string]any{
			"quick": map[string]any{"run": argv("sh", "-c", "echo ran 1 tests"), "evidence": "ran ([0-9]+) tests", "when": "for docs"},
			"full":  map[string]any{"run": argv("sh", "-c", "echo ran 2 tests"), "evidence": "ran ([0-9]+) tests", "when": "for code"},
			"gate":  map[string]any{"run": argv("sh", "-c", "echo ran 3 tests"), "evidence": "ran ([0-9]+) tests", "when": "before merge"},
		},
	}
}

func TestSelectionPlanAndRun(t *testing.T) {
	for _, test := range []struct {
		name       string
		files      map[string]string
		wantScope  string
		wantReason string
	}{
		{"markdown", map[string]string{"docs/guide.md": "guide\n"}, "quick", "docs/** -> quick"},
		{"code", map[string]string{"Sources/a.swift": "let a = 2\n"}, "full", "Sources/** -> full"},
		{"mixed", map[string]string{"docs/guide.md": "guide\n", "Sources/a.swift": "let a = 2\n"}, "full", "docs/** -> quick"},
		{"unknown", map[string]string{"assets/logo.txt": "image\n"}, "gate", "unmatched: assets/logo.txt -> gate"},
	} {
		t.Run(test.name, func(t *testing.T) {
			w := newWorld(t, selectionSection(), nil)
			w.repo.Commit("change", test.files)
			w.expectStatus(w.jst("plan", "auto", "--base", "main"), 0)
			for _, want := range []string{"selection: scope=" + test.wantScope + " base=main", test.wantReason} {
				if !strings.Contains(w.stdout.String(), want) {
					t.Fatalf("plan missing %q:\n%s", want, w.stdout.String())
				}
			}
			if !strings.Contains(w.stdout.String(), "when: ") {
				t.Fatalf("missing selected scope's when: %s", w.stdout.String())
			}
			if len(w.launches) != 0 {
				t.Fatal("plan ran a command")
			}
			w.expectStatus(w.jst("auto", "--base", "main"), 0)
			w.expectLast("outcome=passed")
			if got := w.lastRecord("run").Text("scope"); got != test.wantScope {
				t.Fatalf("run scope %q, want %q", got, test.wantScope)
			}
		})
	}
}

func TestSelectionCountsBothRenamePathsAndDeletion(t *testing.T) {
	for _, test := range []struct {
		name       string
		change     func(*world)
		wantScope  string
		wantReason string
	}{
		{"rename", func(w *world) { w.repo.Git("mv", "docs/guide.md", "Sources/guide.md"); w.commit() }, "full", "docs/guide.md"},
		{"deletion", func(w *world) { w.repo.Git("rm", "docs/guide.md"); w.commit() }, "quick", "docs/guide.md"},
	} {
		t.Run(test.name, func(t *testing.T) {
			w := newWorld(t, selectionSection(), nil)
			w.repo.Commit("before", map[string]string{"docs/guide.md": "a reusable guide with enough words for a rename\n"})
			base := w.repo.Git("rev-parse", "HEAD")
			test.change(w)
			w.expectStatus(w.jst("plan", "auto", "--base", base), 0)
			if !strings.Contains(w.stdout.String(), "selection: scope="+test.wantScope) || !strings.Contains(w.stdout.String(), test.wantReason) {
				t.Fatalf("unexpected selection: %s", w.stdout.String())
			}
			if test.name == "rename" && !strings.Contains(w.stdout.String(), "Sources/guide.md") {
				t.Fatalf("new name not counted: %s", w.stdout.String())
			}
		})
	}
}

func TestSelectionRequiresBaseAndFallsBackForEmptyRange(t *testing.T) {
	w := newWorld(t, selectionSection(), nil)
	w.expectStatus(w.jst("plan", "auto"), statusRefused)
	w.expectSaid("no known default ref")
	w.expectStatus(w.jst("plan", "auto", "--base", "main"), 0)
	if !strings.Contains(w.stdout.String(), "no changed path -> gate") {
		t.Fatal(w.stdout.String())
	}
	w.repo.Git("update-ref", "refs/remotes/origin/main", w.repo.Git("rev-parse", "main"))
	w.repo.Git("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	w.repo.Commit("docs", map[string]string{"docs/new.md": "new\n"})
	w.expectStatus(w.jst("plan", "auto"), 0)
	if !strings.Contains(w.stdout.String(), "selection: scope=quick base=refs/remotes/origin/main") {
		t.Fatal(w.stdout.String())
	}
}

func TestSelectionCountsUncommittedAndUntrackedPathsInTheWorkingTree(t *testing.T) {
	for _, test := range []struct {
		name      string
		change    func(*world)
		wantScope string
		wantPath  string
	}{
		{"untracked", func(w *world) { w.repo.Write(map[string]string{"assets/untracked.txt": "unknown\n"}) },
			"gate", "unmatched: assets/untracked.txt -> gate"},
		{"untracked in a new folder", func(w *world) { w.repo.Write(map[string]string{"Sources/new/a.swift": "let a = 1\n"}) },
			"full", "Sources/new/a.swift"},
		{"modified", func(w *world) { w.repo.Write(map[string]string{"Sources/a.swift": "let a = 3\n"}) },
			"full", "Sources/a.swift"},
		{"staged", func(w *world) {
			w.repo.Write(map[string]string{"Sources/a.swift": "let a = 3\n"})
			w.repo.Git("add", "Sources/a.swift")
		}, "full", "Sources/a.swift"},
		{"deleted", func(w *world) { w.repo.Git("rm", "--quiet", "Sources/a.swift") }, "full", "Sources/a.swift"},
	} {
		t.Run(test.name, func(t *testing.T) {
			w := newWorld(t, selectionSection(), nil)
			w.repo.Commit("code", map[string]string{"Sources/a.swift": "let a = 2\n"})
			base := w.repo.Git("rev-parse", "HEAD")
			w.repo.Commit("docs", map[string]string{"docs/new.md": "new\n"})
			test.change(w)
			w.expectStatus(w.jst("plan", "auto", "--base", base), 0)
			if !strings.Contains(w.stdout.String(), "selection: scope="+test.wantScope) || !strings.Contains(w.stdout.String(), test.wantPath) {
				t.Fatalf("working-tree change not counted: %s", w.stdout.String())
			}
			w.expectStatus(w.jst("auto", "--base", base), 0)
			if got := w.lastRecord("run").Text("scope"); got != test.wantScope {
				t.Fatalf("ran scope %q, want %q", got, test.wantScope)
			}
		})
	}
}

func TestSelectionOnACleanCopyIgnoresTheWorkingTree(t *testing.T) {
	w := newWorld(t, selectionSection(), nil)
	w.repo.Commit("docs", map[string]string{"docs/new.md": "new\n"})
	w.repo.Write(map[string]string{"assets/uncommitted.txt": "unknown\n"})
	w.expectStatus(w.jst("plan", "changed", "main..HEAD"), 0)
	if !strings.Contains(w.stdout.String(), "selection: scope=quick") {
		t.Fatal(w.stdout.String())
	}
	w.expectStatus(w.jst("auto", "--base", "main", "--commit", "HEAD"), 0)
	if got := w.lastRecord("run").Text("scope"); got != "quick" {
		t.Fatalf("clean copy chose %q, want quick", got)
	}
}

func TestSelectionRejectsBadOrderAndPatterns(t *testing.T) {
	for _, test := range []struct {
		change func(map[string]any)
		want   string
	}{
		{func(selection map[string]any) { selection["order"] = []any{"quick", "quick", "gate"} }, "repeats `quick`"},
		{func(selection map[string]any) { selection["order"] = []any{} }, "needs at least one scope"},
		{func(selection map[string]any) { selection["order"] = []any{"quick", "full", "x-all"} }, "names undeclared scope `x-all`"},
		{func(selection map[string]any) { selection["order"] = []any{"quick", "gate"} }, "outside `test.selection.order`"},
		{func(selection map[string]any) {
			selection["rules"] = []any{map[string]any{"glob": "../docs/**", "scope": "quick"}}
		}, "path segments are not allowed"},
	} {
		section := selectionSection()
		test.change(objectOf(section["selection"]))
		if problems := strings.Join(Problems(section), "; "); !strings.Contains(problems, test.want) {
			t.Errorf("problems %q do not include %q", problems, test.want)
		}
	}
}

// topSection's order ends in x-all and declares no scope named `gate`.
func topSection() map[string]any {
	return map[string]any{
		"judge": "steps",
		"selection": map[string]any{
			"order": []any{"x-docs", "x-all"},
			"rules": []any{map[string]any{"glob": "docs/**", "scope": "x-docs"}},
		},
		"scopes": map[string]any{
			"x-docs": map[string]any{"run": argv("sh", "-c", "echo ran 1 tests"), "evidence": "ran ([0-9]+) tests"},
			"x-all":  map[string]any{"run": argv("sh", "-c", "echo ran 2 tests"), "evidence": "ran ([0-9]+) tests"},
		},
	}
}

func TestSelectionOrderEndingInAnyDeclaredScopeLoads(t *testing.T) {
	if problems := Problems(topSection()); len(problems) != 0 {
		t.Fatalf("an order ending in a declared x-all is refused: %v", problems)
	}
}

func TestSelectedScopeAndCompositeDepsForOtherCommands(t *testing.T) {
	selected := config.Config{"jackstay_schema": 5, "test": topSection()}
	cases := []struct {
		paths []string
		want  string
	}{
		{[]string{"docs/a.md"}, "x-docs"},
		{[]string{"docs/a.md", "src/b.go"}, "x-all"},
		{nil, "x-all"},
	}
	for _, each := range cases {
		if got := SelectedScope(selected, each.paths); got != each.want {
			t.Errorf("paths %v: %s, want %s", each.paths, got, each.want)
		}
	}
	if got := SelectedScope(config.Config{"test": map[string]any{}}, []string{"docs/a.md"}); got != config.GateScope {
		t.Errorf("without test.selection: %s, want gate", got)
	}
	section := map[string]any{"scopes": map[string]any{"gate": map[string]any{"deps": argv("x-docs", "x-all")},
		"x-docs": map[string]any{"run": argv("true"), "deps": argv("x-all")}}}
	if got := CompositeDeps(section, "gate"); strings.Join(got, ",") != "x-docs,x-all" {
		t.Errorf("a composite's deps: %v", got)
	}
	if got := CompositeDeps(section, "x-docs"); got != nil {
		t.Errorf("a scope that runs a command is no composite: %v", got)
	}
}

func TestSelectionStatusParser(t *testing.T) {
	paths, err := changedPaths([]byte("R100\x00old name\x00new name\x00D\x00gone\x00"))
	if err != nil || strings.Join(paths, ",") != "old name,new name,gone" {
		t.Fatalf("paths=%q error=%v", paths, err)
	}
	if _, err := changedPaths([]byte("R100\x00old\x00")); err == nil {
		t.Fatal("accepted incomplete rename")
	}
}

func TestSelectionWorkingTreeStatusParser(t *testing.T) {
	paths, err := statusPaths([]byte(" M a file\x00?? new/b\x00D  gone\x00"))
	if err != nil || strings.Join(paths, ",") != "a file,new/b,gone" {
		t.Fatalf("paths=%q error=%v", paths, err)
	}
	for _, bad := range []string{" M a", "M\x00", "XYZpath\x00"} {
		if _, err := statusPaths([]byte(bad)); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}

func TestSelectionCommitUsesCopy(t *testing.T) {
	w := newWorld(t, selectionSection(), nil)
	w.repo.Commit("docs", map[string]string{"docs/new.md": "new\n"})
	commit := w.repo.Git("rev-parse", "HEAD")
	w.repo.Commit("code", map[string]string{"Sources/a.swift": "let a = 2\n"})
	w.expectStatus(w.jst("auto", "--base", "main", "--commit", commit), 0)
	if !strings.Contains(w.stdout.String(), "selection: scope=quick") {
		t.Fatal(w.stdout.String())
	}
}

func TestChangedSelectionRangeUsesRevisionCopy(t *testing.T) {
	section := selectionSection()
	objectOf(objectOf(section["scopes"])["quick"])["run"] = argv("sh", "-c", `git rev-parse HEAD > "$SIDE/head"; echo ran 1 tests`)
	w := newWorld(t, section, nil)
	w.repo.Commit("docs", map[string]string{"docs/new.md": "new\n"})
	selectedRevision := w.repo.Git("rev-parse", "HEAD")
	w.repo.Commit("code", map[string]string{"Sources/a.swift": "let a = 2\n"})
	w.expectStatus(w.jst("plan", "changed", "main.."+selectedRevision), 0)
	if !strings.Contains(w.stdout.String(), "selection: scope=quick") || len(w.launches) != 0 {
		t.Fatalf("plan selected incorrectly or launched: %s", w.stdout.String())
	}
	if copies := w.copies(); len(copies) != 0 {
		t.Fatalf("plan left copies: %v", copies)
	}
	w.expectStatus(w.jst("changed", "main.."+selectedRevision), 0)
	w.expectLast("outcome=passed")
	if head := w.seen("head"); head != selectedRevision {
		t.Fatalf("ran at %q, want %q", head, selectedRevision)
	}
	if got := w.lastRecord("run").Text("scope"); got != "quick" {
		t.Fatalf("ran scope %q, want quick", got)
	}
	if copies := w.copies(); len(copies) != 0 {
		t.Fatalf("run left copies: %v", copies)
	}
	w.expectStatus(w.jst("changed", "--base", "main"), 0)
	if !strings.Contains(w.stdout.String(), "selection: scope=full") {
		t.Fatalf("no-range alias selected incorrectly: %s", w.stdout.String())
	}
}

func TestChangedSelectionRejectsAmbiguousRange(t *testing.T) {
	w := newWorld(t, selectionSection(), nil)
	w.expectStatus(w.jst("plan", "changed", "main...HEAD"), statusRefused)
	w.expectSaid("range must be BASE..REV")
	w.expectStatus(w.jst("changed", "main..HEAD", "--base", "main"), statusRefused)
	w.expectSaid("without --base or --commit")
}

func TestChangedSelectionUsesTheCommittedConfiguration(t *testing.T) {
	w := newWorld(t, selectionSection(), nil)
	w.repo.Commit("docs", map[string]string{"docs/new.md": "new\n"})
	w.configure(scopesSection(), nil)
	w.expectStatus(w.jst("plan", "changed", "main..HEAD"), 0)
	if !strings.Contains(w.stdout.String(), "selection: scope=quick") {
		t.Fatalf("range used the live configuration: %s", w.stdout.String())
	}
	w.expectStatus(w.jst("changed", "--base", "main", "--commit", "HEAD"), 0)
	if got := w.lastRecord("run").Text("scope"); got != "quick" {
		t.Fatalf("committed selection chose %q, want quick", got)
	}
}

func TestChangedSelectionUsesTheCommittedDefaultRef(t *testing.T) {
	w := newWorld(t, selectionSection(), nil)
	w.repo.Git("update-ref", "refs/remotes/origin/main", w.repo.Git("rev-parse", "main"))
	w.repo.Git("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	w.repo.Commit("docs", map[string]string{"docs/new.md": "new\n"})
	w.expectStatus(w.jst("changed", "--commit", "HEAD"), 0)
	if !strings.Contains(w.stdout.String(), "selection: scope=quick base=refs/remotes/origin/main") {
		t.Fatalf("copy lost origin/HEAD: %s", w.stdout.String())
	}
}

func TestNamedChangedScopeWorksWithoutSelection(t *testing.T) {
	w := newWorld(t, scopesSection(), nil)
	w.expectStatus(w.jst("changed"), 0)
	if got := w.lastRecord("run").Text("scope"); got != "changed" {
		t.Fatalf("legacy scope %q, want changed", got)
	}
}

// In schema 6 a rule names a path set: a path any glob of the set matches selects the rule's scope,
// and the plan reports the match by the set's name.
func TestSelectionRulesNamePathSets(t *testing.T) {
	section := selectionSection()
	objectOf(section["selection"])["rules"] = []any{
		map[string]any{"set": "docs", "scope": "quick"},
		map[string]any{"set": "code", "scope": "full"},
	}
	sets := map[string]any{"paths": map[string]any{"sets": map[string]any{"docs": []any{"docs/**", "*.md"}, "code": []any{"Sources/**"}}}}
	for _, test := range []struct {
		files                 map[string]string
		wantScope, wantReason string
	}{
		{map[string]string{"README.md": "read me\n"}, "quick", "rule: docs -> quick (README.md)"},
		{map[string]string{"docs/guide.md": "guide\n", "Sources/a.swift": "let a = 2\n"}, "full", "rule: code -> full (Sources/a.swift)"},
		{map[string]string{"assets/README.md": "nested\n"}, "gate", "unmatched: assets/README.md -> gate"},
	} {
		w := newWorld(t, section, sets)
		w.repo.Commit("change", test.files)
		w.expectStatus(w.jst("plan", "auto", "--base", "main"), 0)
		for _, want := range []string{"selection: scope=" + test.wantScope + " base=main", test.wantReason} {
			if !strings.Contains(w.stdout.String(), want) {
				t.Errorf("plan missing %q:\n%s", want, w.stdout.String())
			}
		}
	}
}
