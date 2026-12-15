package scopes

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// materialDigest is the digest of a node's material as the cache computes it, without what the
// machine contributes (the environment, and so the deps' hashes, which are counted instead) and
// with the version pinned, so it is the same on every machine and every release.
func (w *world) materialDigest(name string) string {
	w.t.Helper()
	proj, err := w.tester().open(options{})
	if err != nil {
		w.t.Fatal(err)
	}
	cache := proj.openCache()
	if cache.off != "" {
		w.t.Fatalf("the cache is off: %s", cache.off)
	}
	for _, each := range RunOrder(proj.section, name, proj.operatingSystem) {
		kind, entry := find(proj.section, each)
		chosen := resolve(proj.section, each, kind, entry)
		found, err := proj.wordsOf(chosen, nil)
		if err != nil {
			w.t.Fatal(err)
		}
		node, why := cache.node(each, chosen, found, entry, withEnv(proj.commandEnv(), chosen))
		if node == nil {
			w.t.Fatalf("no hash for %s: %s", each, why)
		}
		if each != name {
			continue
		}
		material := node.material
		material.Environment, material.Jackstay = nil, "pinned"
		material.Deps = make([]string, len(material.Deps))
		data, err := json.Marshal(material)
		if err != nil {
			w.t.Fatal(err)
		}
		sum := sha256.Sum256(data)
		return hex.EncodeToString(sum[:])
	}
	w.t.Fatalf("%s is not in its own run order", name)
	return ""
}

// The keys of a scope that sets none of `inputs`, `exclude` and `refs` are those jackstay 0.6.3
// computed: entries stored by it stay valid. The digests were taken with 0.6.3's code.
func TestAScopeWithoutTheNewKeysKeepsItsKey(t *testing.T) {
	w := newCacheWorld(t, cacheSection(), nil)
	for name, wanted := range map[string]string{
		"x-a": "bacb2962c6a3e1ff4b399ce759b4516bf0c0d31a130a44b54cdae783e21d219c",
		"x-b": "b1f3df04f05a094a0a348c598bea6a55341a408007ccd73c67c0485ed29bcabd",
	} {
		if got := w.materialDigest(name); got != wanted {
			t.Errorf("the material of %s: %s, want %s", name, got, wanted)
		}
	}
}

// setupSection is x-top → x-unit, x-docs, each → x-setup, a setup step; every run writes its name
// to $SIDE/order, x-setup fails while its flag is set, and x-docs keys on $SIDE/tool.
func setupSection() map[string]any {
	check := func(name string, deps ...string) map[string]any {
		return map[string]any{"run": counted(name, `echo `+name+` >> "$SIDE/order"`), "judge": "exit", "kind": "check",
			"deps": argv(deps...)}
	}
	docs := check("docs", "x-setup")
	docs["toolchain"] = []any{argv("sh", "-c", `cat "$SIDE/tool"`)}
	return map[string]any{"timeout": 600, "scopes": map[string]any{
		"x-setup": map[string]any{"kind": "setup", "run": counted("setup", `echo setup >> "$SIDE/order"; test ! -f "$SIDE/setup-fails"`)},
		"x-unit":  check("unit", "x-setup"),
		"x-docs":  docs,
		"x-top":   map[string]any{"deps": argv("x-unit", "x-docs")},
	}}
}

func newSetupWorld(t *testing.T) *world {
	t.Helper()
	w := newCacheWorld(t, setupSection(), nil)
	if err := os.WriteFile(w.at("tool"), []byte("tool 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return w
}

func TestASetupRootWithCachedDependantsDoesNotRun(t *testing.T) {
	w := newSetupWorld(t)
	w.expectStatus(w.jst("x-top", "--commit", "HEAD"), 0)
	w.expectCounters("setup unit docs", 1, 1, 1)
	if order := w.read("order"); order != "setup\nunit\ndocs" {
		t.Fatalf("the first run's order: %q", order)
	}
	if line := w.stepOf("x-setup"); line["outcome"] != "passed" || line["why"] != "x-unit runs: not in the cache: no entry" ||
		line["cache"] != "off: "+setupOff {
		t.Fatalf("the setup step of the first run: %v", line)
	}
	if line := w.stepOf("x-unit"); line["cache_miss"] != "no entry" || line["cache"] != "written" {
		t.Fatalf("x-unit in the first run: %v", line)
	}
	w.expectStatus(w.jst("x-top", "--commit", "HEAD"), 0)
	w.expectCounters("setup unit docs", 1, 1, 1)
	line := w.stepOf("x-setup")
	if line["outcome"] != "not-needed" || line["why"] != "every dependant came from the cache: x-unit, x-docs" {
		t.Fatalf("the setup step of the cached run: %v", line)
	}
	w.expectSaid("step x-setup: not run (every dependant came from the cache: x-unit, x-docs)")
	w.expectLast("outcome=passed (x-top", "x-setup=not-needed", "x-unit=passed (cached)", "x-docs=passed (cached)")
	if gate := w.lastRecord("gate"); len(items(gate["skipped"])) != 0 {
		t.Fatalf("a setup step that was not needed is not a node skipped for the system: %v", gate)
	}
}

func TestASetupRootRunsBeforeTheDependantThatMissesTheCache(t *testing.T) {
	w := newSetupWorld(t)
	w.expectStatus(w.jst("x-top", "--commit", "HEAD"), 0)
	if err := os.WriteFile(w.at("tool"), []byte("tool 2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	w.expectStatus(w.jst("x-top", "--commit", "HEAD"), 0)
	w.expectCounters("setup unit docs", 2, 1, 2)
	if order := w.read("order"); order != "setup\nunit\ndocs\nsetup\ndocs" {
		t.Fatalf("the order: %q", order)
	}
	if line := w.stepOf("x-setup"); line["outcome"] != "passed" || line["why"] != "x-docs runs: not in the cache: no entry" {
		t.Fatalf("the setup step: %v", line)
	}
	if line := w.stepOf("x-unit"); textOf(line["cached"]) == "" {
		t.Fatalf("x-unit: %v", line)
	}
	w.expectSaid("step x-setup: setup runs: x-docs needs it (not in the cache: no entry)")
	// The steps' lines keep the walk's order, whenever the setup step ran.
	var names []string
	for _, raw := range items(w.lastRecord("gate")["steps"]) {
		names = append(names, textOf(objectOf(raw)["step"]))
	}
	if strings.Join(names, " ") != "x-setup x-unit x-docs x-top" {
		t.Fatalf("the lines: %v", names)
	}
}

func TestAFailingSetupStepFailsTheRun(t *testing.T) {
	w := newSetupWorld(t)
	w.flag("setup-fails", true)
	w.expectStatus(w.jst("x-top", "--commit", "HEAD", "--keep-going"), 1)
	w.expectCounters("setup unit docs", 1, 0, 0)
	for name, outcome := range map[string]string{"x-setup": "failed", "x-unit": "not-run", "x-docs": "not-run"} {
		if line := w.stepOf(name); line["outcome"] != outcome {
			t.Fatalf("%s: %v", name, line)
		}
	}
	w.expectLast("outcome=failed (x-top failed at x-setup")
}

func TestASetupStepGivesItsDependantsNoKeyAndRunsFirstWithoutLookups(t *testing.T) {
	w := newSetupWorld(t)
	w.expectStatus(w.jst("x-top", "--commit", "HEAD"), 0)
	// The setup step's words change; its dependants' keys do not.
	section := with(setupSection(), "scopes", "x-setup", map[string]any{"kind": "setup", "run": counted("setup", "echo changed")})
	w.configure(section, map[string]any{"receipts": map[string]any{"inputs": []any{"Sources"}, "toolchain": []any{}, "env": []any{"DEMO_*"}}})
	w.commit()
	w.expectStatus(w.jst("x-top", "--commit", "HEAD"), 0)
	w.expectStatus(w.jst("x-top", "--commit", "HEAD"), 0)
	w.expectCounters("setup unit docs", 2, 2, 2)
	section = with(section, "scopes", "x-setup", map[string]any{"kind": "setup", "run": counted("setup", "echo changed again")})
	w.configure(section, map[string]any{"receipts": map[string]any{"inputs": []any{"Sources"}, "toolchain": []any{}, "env": []any{"DEMO_*"}}})
	w.commit()
	w.expectStatus(w.jst("x-top", "--commit", "HEAD"), 0)
	w.expectCounters("setup unit docs", 2, 2, 2)
	// With no lookups, the setup step runs in its place.
	w.expectStatus(w.jst("x-top", "--commit", "HEAD", "--no-reuse"), 0)
	w.expectCounters("setup unit docs", 3, 3, 3)
	if line := w.stepOf("x-setup"); line["outcome"] != "passed" || line["why"] != nil {
		t.Fatalf("the setup step without lookups: %v", line)
	}
}

func TestAScopesOwnInputsDecideWhatRerunsIt(t *testing.T) {
	check := func(name string) map[string]any {
		return map[string]any{"run": counted(name, "true"), "judge": "exit", "kind": "check"}
	}
	docs := check("docs")
	docs["inputs"] = argv("docs/**", "scripts/docs/**")
	unit := check("unit")
	unit["exclude"] = argv("docs/**")
	section := map[string]any{"timeout": 600, "scopes": map[string]any{
		"x-docs": docs, "x-unit": unit, "x-top": map[string]any{"deps": argv("x-docs", "x-unit")}}}
	w := newCacheWorld(t, section, nil)
	w.repo.Write(map[string]string{"docs/guide.md": "one\n", "scripts/docs/build.sh": "true\n"})
	w.commit()
	w.expectStatus(w.jst("x-top", "--commit", "HEAD"), 0)
	w.expectCounters("docs unit", 1, 1)
	w.expectSaid("step x-docs: its own inputs: docs/**, scripts/docs/** (2 files)")
	if line := w.stepOf("x-docs"); objectOf(line["inputs"])["files"] != float64(2) {
		t.Fatalf("x-docs: %v", line)
	}
	// An edit outside its inputs serves x-docs from the cache.
	w.repo.Write(map[string]string{"Sources/a.swift": "let a = 2\n"})
	w.commit()
	w.expectStatus(w.jst("x-top", "--commit", "HEAD"), 0)
	w.expectCounters("docs unit", 1, 2)
	// An edit inside them reruns it; one under docs/ does not rerun x-unit, which leaves it out.
	w.repo.Write(map[string]string{"scripts/docs/build.sh": "false\n"})
	w.commit()
	w.expectStatus(w.jst("x-top", "--commit", "HEAD"), 0)
	w.expectCounters("docs unit", 2, 3)
	w.repo.Write(map[string]string{"docs/guide.md": "two\n"})
	w.commit()
	w.expectStatus(w.jst("x-top", "--commit", "HEAD"), 0)
	w.expectCounters("docs unit", 3, 3)
	w.expectSaid("step x-unit: its own inputs: receipts.inputs less docs/** (")
}

func TestAScopesOwnRefsAreInItsKey(t *testing.T) {
	check := func(name string) map[string]any {
		return map[string]any{"run": counted(name, "true"), "judge": "exit", "kind": "check"}
	}
	reads := check("reads")
	reads["refs"] = argv("main")
	section := map[string]any{"timeout": 600, "scopes": map[string]any{
		"x-reads": reads, "x-other": check("other"), "x-top": map[string]any{"deps": argv("x-reads", "x-other")}}}
	w := newCacheWorld(t, section, nil)
	w.expectStatus(w.jst("x-top", "--commit", "HEAD"), 0)
	w.expectStatus(w.jst("x-top", "--commit", "HEAD"), 0)
	w.expectCounters("reads other", 1, 1)
	w.repo.Git("checkout", "-q", "main")
	w.repo.Commit("on main", map[string]string{"Sources/main.swift": "let m = 1\n"})
	w.repo.Git("checkout", "-q", "work")
	w.expectStatus(w.jst("x-top", "--commit", "HEAD"), 0)
	w.expectCounters("reads other", 2, 1)
}

func TestTheNewCacheKeysAreChecked(t *testing.T) {
	section := map[string]any{"scopes": map[string]any{
		"x-a":   map[string]any{"run": argv("true"), "inputs": []any{}},
		"x-top": map[string]any{"deps": argv("x-a"), "inputs": argv("docs"), "exclude": argv("x"), "refs": argv("main")},
	}}
	problems := joinProblems(Problems(section))
	for _, wanted := range []string{"`test.scopes.x-a.inputs` names no path", "`test.scopes.x-top.inputs` belongs to a step that runs a command",
		"`test.scopes.x-top.exclude` belongs to", "`test.scopes.x-top.refs` belongs to"} {
		if !strings.Contains(problems, wanted) {
			t.Fatalf("problems %q lack %q", problems, wanted)
		}
	}
}

func TestAStepThatReadsTheDefaultBranchWithoutItInItsKeyIsNamed(t *testing.T) {
	diff := argv("sh", "-c", "git diff --name-only origin/main...HEAD")
	branches := []string{"main", "master"}
	for _, each := range []struct {
		what     string
		entry    map[string]any
		receipts map[string]any
		branches []string
		warned   bool
	}{
		{"origin/main in a shell line", map[string]any{"run": diff}, nil, branches, true},
		{"a range word", map[string]any{"run": argv("git", "diff", "main...")}, nil, branches, true},
		{"origin/HEAD", map[string]any{"run": argv("git", "log", "origin/HEAD..")}, nil, branches, true},
		{"the configured default branch", map[string]any{"run": argv("git", "diff", "develop...")}, nil, []string{"develop", "main"}, true},
		{"its own refs", map[string]any{"run": diff, "refs": argv("origin/main")}, nil, branches, false},
		{"its own merge bases", map[string]any{"run": diff, "merge_bases": argv("refs/remotes/origin/main")}, nil, branches, false},
		{"another ref of the branch", map[string]any{"run": diff}, map[string]any{"refs": argv("main")}, branches, true},
		{"a second ref after a keyed one", map[string]any{"run": argv("git", "diff", "main", "origin/main")},
			map[string]any{"refs": argv("main")}, branches, true},
		{"a second ref in a range", map[string]any{"run": argv("sh", "-c", "git diff main..origin/main")},
			map[string]any{"refs": argv("main")}, branches, true},
		{"both refs keyed", map[string]any{"run": argv("sh", "-c", "git diff main..origin/main")},
			map[string]any{"refs": argv("main", "origin/main")}, branches, false},
		{"origin/HEAD keyed as the default's remote ref", map[string]any{"run": argv("git", "log", "origin/HEAD..")},
			map[string]any{"refs": argv("origin/main")}, branches, false},
		{"{base}", map[string]any{"run": argv("git", "diff", "{base}...")}, nil, branches, false},
		{"cache false", map[string]any{"run": diff, "cache": false}, nil, branches, false},
		{"a setup step", map[string]any{"run": diff, "kind": "setup"}, nil, branches, false},
		{"a path", map[string]any{"run": argv("go", "run", "./cmd/main", "main.go", "domain")}, nil, branches, false},
		{"receipts.refs", map[string]any{"run": diff}, map[string]any{"refs": argv("refs/remotes/origin/main")}, branches, false},
		{"receipts.merge_bases", map[string]any{"run": diff}, map[string]any{"merge_bases": argv("origin/main")}, branches, false},
		{"its command's refs", map[string]any{"run": diff},
			map[string]any{"commands": []any{map[string]any{"argv": diff, "refs": argv("origin/main")}}}, branches, false},
	} {
		test := map[string]any{"steps": map[string]any{"diff": each.entry}}
		warnings := DefaultBranchWarnings(test, each.receipts, each.branches)
		if each.warned != (len(warnings) == 1) || len(warnings) > 1 {
			t.Errorf("%s: %q", each.what, warnings)
		}
		if each.warned && len(warnings) == 1 && !strings.Contains(warnings[0], "`test.steps.diff` reads the default branch") {
			t.Errorf("%s: %q", each.what, warnings[0])
		}
	}
}

func TestAnUncachedDepOfASetupStepKeepsItsDependantsOut(t *testing.T) {
	section := map[string]any{"timeout": 600, "scopes": map[string]any{
		"x-build": map[string]any{"run": counted("build", "true"), "judge": "exit", "kind": "check", "cache": false},
		"x-setup": map[string]any{"run": counted("setup", "true"), "kind": "setup", "deps": argv("x-build")},
		"x-unit":  map[string]any{"run": counted("unit", "true"), "judge": "exit", "kind": "check", "deps": argv("x-setup")},
	}}
	w := newCacheWorld(t, section, nil)
	for range 2 {
		w.expectStatus(w.jst("x-unit", "--commit", "HEAD"), 0)
	}
	w.expectCounters("build setup unit", 2, 2, 2)
	w.expectSaid("step x-unit: cache=off (its dep x-setup has no hash)")
	if line := w.stepOf("x-setup"); line["why"] != "x-unit runs: cache=off: its dep x-setup has no hash" {
		t.Fatalf("the setup step: %v", line)
	}
}

func TestASetupStepUnderANodeSkippedForTheSystemDoesNotHoldBackTheRun(t *testing.T) {
	check := func(name string, deps ...string) map[string]any {
		return map[string]any{"run": counted(name, "true"), "judge": "exit", "kind": "check", "deps": argv(deps...)}
	}
	mac := check("mac", "x-install")
	mac["systems"] = argv("darwin")
	section := map[string]any{"timeout": 600, "scopes": map[string]any{
		"x-install": map[string]any{"run": counted("install", "true"), "kind": "setup"},
		"x-lin":     check("lin"),
		"x-mac":     mac,
		"x-mixed":   map[string]any{"deps": argv("x-lin", "x-mac")},
		"x-check":   check("check", "x-mixed"),
		"gate":      map[string]any{"steps": argv("x-check", "x-install")},
	}}
	w := newCacheWorld(t, section, nil)
	w.system = "linux"
	w.expectStatus(w.jst("gate", "--commit", "HEAD"), 0)
	w.expectCounters("lin check install mac", 1, 1, 1, 0)
	if line := w.stepOf("x-check"); line["outcome"] != "passed" {
		t.Fatalf("x-check: %v", line)
	}
}

func TestAScopesOwnMergeBasesAreInItsKey(t *testing.T) {
	check := func(name string) map[string]any {
		return map[string]any{"run": counted(name, "true"), "judge": "exit", "kind": "check"}
	}
	diffs := check("diffs")
	diffs["merge_bases"] = argv("main")
	section := map[string]any{"timeout": 600, "scopes": map[string]any{
		"x-diffs": diffs, "x-other": check("other"), "x-top": map[string]any{"deps": argv("x-diffs", "x-other")}}}
	w := newCacheWorld(t, section, nil)
	w.expectStatus(w.jst("x-top", "--commit", "HEAD"), 0)
	// main moves; HEAD's merge base with it does not.
	w.repo.Git("checkout", "-q", "main")
	w.repo.Commit("on main", map[string]string{"Sources/main.swift": "let m = 1\n"})
	w.repo.Git("checkout", "-q", "work")
	w.expectStatus(w.jst("x-top", "--commit", "HEAD"), 0)
	w.expectCounters("diffs other", 1, 1)
	// A merge that keeps the tree moves the merge base alone.
	w.repo.Git("merge", "-q", "-s", "ours", "-m", "take main's history", "main")
	w.expectStatus(w.jst("x-top", "--commit", "HEAD"), 0)
	w.expectCounters("diffs other", 2, 1)
}

func TestASetupStepRunsWhenADependantsRequiresChangeItsKey(t *testing.T) {
	section := setupSection()
	docs := objectOf(objectOf(section["scopes"])["x-docs"])
	docs["requires"] = []any{map[string]any{"run": argv("sh", "-c", `test ! -f "$SIDE/bump" || echo "tool 2" > "$SIDE/tool"`),
		"why": "the tool cannot be bumped"}}
	w := newCacheWorld(t, section, nil)
	if err := os.WriteFile(w.at("tool"), []byte("tool 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	w.expectStatus(w.jst("x-top", "--commit", "HEAD"), 0)
	w.expectStatus(w.jst("x-top", "--commit", "HEAD"), 0)
	w.expectCounters("setup unit docs", 1, 1, 1)
	w.flag("bump", true)
	w.expectStatus(w.jst("x-top", "--commit", "HEAD"), 0)
	w.expectCounters("setup unit docs", 2, 1, 2)
	if line := w.stepOf("x-setup"); line["why"] != "x-docs runs: not in the cache: no entry" {
		t.Fatalf("the setup step: %v", line)
	}
}

func TestASetupStepRunsWhenADependantsRequiresMoveARefOfItsKey(t *testing.T) {
	section := setupSection()
	docs := objectOf(objectOf(section["scopes"])["x-docs"])
	docs["refs"] = argv("side")
	docs["requires"] = []any{map[string]any{"run": argv("sh", "-c", `test ! -f "$SIDE/bump" || git update-ref refs/heads/side HEAD`),
		"why": "side cannot be moved"}}
	w := newCacheWorld(t, section, nil)
	w.repo.Git("branch", "side", "main")
	if err := os.WriteFile(w.at("tool"), []byte("tool 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		w.expectStatus(w.jst("x-top"), 0)
	}
	w.expectCounters("setup unit docs", 1, 1, 1)
	w.flag("bump", true)
	w.expectStatus(w.jst("x-top"), 0)
	w.expectCounters("setup unit docs", 2, 1, 2)
	if line := w.stepOf("x-setup"); line["why"] != "x-docs runs: not in the cache: no entry" {
		t.Fatalf("the setup step: %v", line)
	}
}

// env_unset, umask and run_tmpdir can change a test's outcome: each one set changes the scope's
// definition, which both keys hash, and each one left out leaves it as it was
// (TestAScopeWithoutTheNewKeysKeepsItsKey pins that key).
func TestTheEnvironmentKeysEnterTheScopesKey(t *testing.T) {
	section := map[string]any{"judge": "exit"}
	entry := map[string]any{"run": argv("true")}
	digest := func(chosen leaf) string {
		data, err := json.Marshal(definition(chosen, chosen.run, "."))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(data)
		return hex.EncodeToString(sum[:])
	}
	plain := resolve(section, "x-a", kindScope, entry)
	for _, absent := range []string{"env_unset", "umask", "run_tmpdir"} {
		if _, present := definition(plain, plain.run, ".")[absent]; present {
			t.Errorf("%s is in the definition of a scope without it", absent)
		}
	}
	for name, value := range map[string]any{"env_unset": argv("DEMO_SECRET"), "umask": "022", "run_tmpdir": true} {
		changed := map[string]any{"run": argv("true"), name: value}
		if digest(resolve(section, "x-a", kindScope, changed)) == digest(plain) {
			t.Errorf("%s does not change the scope's key", name)
		}
	}
}
