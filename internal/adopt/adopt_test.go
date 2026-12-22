package adopt

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zima-oss/jackstay/internal/adopt/templates"
	"github.com/zima-oss/jackstay/internal/changes"
	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/delivery"
)

// The guard hook exactly as the three adopted projects carry it (adoption survey, section 1).
const projectsSettings = `{
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Bash",
        "hooks": [{"type": "command", "command": "\"$HOME/.local/bin/jst-guard\"", "timeout": 10}]
      }
    ]
  }
}
`

func project(t *testing.T, files map[string]string) string {
	t.Helper()
	t.Setenv("JACKSTAY_HOME", t.TempDir())
	root := t.TempDir()
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	for name, text := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func optionsFor(root string) Options {
	return Options{Dir: root, WorkingDir: root, Home: root, Has: func(string) bool { return true }, Version: "0.5.0"}
}

func plan(t *testing.T, options Options) *Plan {
	t.Helper()
	made, err := Make(options)
	if err != nil {
		t.Fatal(err)
	}
	return made
}

func apply(t *testing.T, options Options) *Plan {
	t.Helper()
	made := plan(t, options)
	if err := made.Apply(); err != nil {
		t.Fatalf("apply: %v (conflicts %v)", err, ids(made.Conflicts))
	}
	return made
}

func TestApplyPreservesEditsMadeAfterPlanning(t *testing.T) {
	for _, existing := range []bool{false, true} {
		files := map[string]string{"jackstay.json": `{"jackstay_schema":2}`}
		if existing {
			files["AGENTS.md"] = "original instructions\n"
		}
		root := project(t, files)
		made := plan(t, optionsFor(root))
		target := filepath.Join(root, "AGENTS.md")
		const edited = "instructions written by another session\n"
		if err := os.WriteFile(target, []byte(edited), 0o600); err != nil {
			t.Fatal(err)
		}
		before := snapshot(t, root)
		if err := made.Apply(); err == nil || !strings.Contains(err.Error(), "AGENTS.md") {
			t.Fatalf("stale plan was accepted: %v", err)
		}
		after := snapshot(t, root)
		if len(after) != len(before) {
			t.Fatalf("stale plan wrote extra files: %v", after)
		}
		for name, prior := range before {
			if !bytes.Equal(prior.data, after[name].data) {
				t.Errorf("stale plan overwrote %s", name)
			}
		}
		apply(t, optionsFor(root))
		content, err := os.ReadFile(target)
		if err != nil || !strings.Contains(string(content), edited) {
			t.Fatalf("fresh plan did not preserve the edit: %v, %q", err, content)
		}
	}
}

func TestApplyRejectsAProfileChangedAfterPlanning(t *testing.T) {
	const before = `{"jackstay_profile":1,"name":"policy","agents":{"rules":["Original policy."]}}`
	const after = `{"jackstay_profile":1,"name":"policy","agents":{"rules":["Updated policy."]}}`
	root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema":2}`, "profile.json": before})
	options := optionsFor(root)
	options.Profile = filepath.Join(root, "profile.json")
	made := plan(t, options)
	if err := os.WriteFile(options.Profile, []byte(after), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := made.Apply(); err == nil || !strings.Contains(err.Error(), "profile changed") {
		t.Fatalf("stale profile was accepted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "AGENTS.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale plan wrote AGENTS.md: %v", err)
	}
}

func TestAdoptReplaysEachInterruptedFileBoundary(t *testing.T) {
	for _, stopAfter := range []int{1, 2, 3} {
		root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema":2}`})
		options := optionsFor(root)
		initial := plan(t, options)
		if len(initial.writes) != 3 {
			t.Fatalf("fixture should have three writes, got %d", len(initial.writes))
		}
		place, err := deliveryPath(root)
		if err != nil {
			t.Fatal(err)
		}
		written := map[string]int{}
		total := 0
		stopped := errors.New("stopped after applying a file")
		recordWrite := func(path string, data []byte) error {
			if err := changes.WriteFileAtomic(path, data); err != nil {
				return err
			}
			written[path]++
			total++
			if total == stopAfter {
				return stopped
			}
			return nil
		}
		if err := initial.apply(recordWrite); !errors.Is(err, stopped) {
			t.Fatalf("attempt did not stop at %d: %v", stopAfter, err)
		}
		first, _, err := delivery.Read[adoptionDelivery](place)
		if err != nil || first.Attempt != 1 || first.Outcome != delivery.Interrupted {
			t.Fatalf("did not record the interrupted attempt: %+v %v", first, err)
		}
		fresh := plan(t, options)
		if err := fresh.apply(recordWrite); err != nil {
			t.Fatal(err)
		}
		second, _, err := delivery.Read[adoptionDelivery](place)
		if err != nil || second.ID != first.ID || second.Attempt != 2 || second.Outcome != delivery.Complete {
			t.Fatalf("did not complete the original delivery: %+v %v", second, err)
		}
		if len(written) != 3 {
			t.Fatalf("wrong number of effects: %v", written)
		}
		for path, count := range written {
			if count != 1 {
				t.Fatalf("wrote %s %d times", path, count)
			}
		}
	}
}

func TestRelativeProfileInASymlinkedWorkingDirectory(t *testing.T) {
	root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema":2}`})
	exampleProfile(t, root, `{}`, nil)
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	options := optionsFor(root)
	options.WorkingDir, options.Profile = alias, "profiles/profile.json"
	if made := plan(t, options); made.Profile != options.Profile {
		t.Fatalf("recorded %q, want %q", made.Profile, options.Profile)
	}
}

func ids(conflicts []Conflict) []string {
	var out []string
	for _, conflict := range conflicts {
		out = append(out, conflict.ID)
	}
	return out
}

func changeIDs(changes []Change) []string {
	var out []string
	for _, change := range changes {
		out = append(out, change.ID)
	}
	return out
}

type fileState struct {
	data     []byte
	modified time.Time
}

func snapshot(t *testing.T, root string) map[string]fileState {
	t.Helper()
	files := map[string]fileState{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path) // #nosec G304 -- the test's own files
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		files[path] = fileState{data: data, modified: info.ModTime()}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// applyTwice is the golden rule (spec section 13): the second apply writes nothing and the plan
// then exits clean.
func applyTwice(t *testing.T, options Options) {
	t.Helper()
	apply(t, options)
	before := snapshot(t, options.Dir)
	time.Sleep(10 * time.Millisecond)
	second := options
	second.Accept = nil
	again := apply(t, second)
	if len(again.Changes) != 0 {
		t.Fatalf("the second apply changed %v", changeIDs(again.Changes))
	}
	after := snapshot(t, options.Dir)
	if len(before) != len(after) {
		t.Fatalf("files before %d, after %d", len(before), len(after))
	}
	for path, state := range before {
		if !bytes.Equal(state.data, after[path].data) || !state.modified.Equal(after[path].modified) {
			t.Fatalf("the second apply touched %s", path)
		}
	}
	final := plan(t, second)
	if len(final.Changes)+len(final.Conflicts) != 0 {
		t.Fatalf("after two applies the plan still has %v %v", changeIDs(final.Changes), ids(final.Conflicts))
	}
}

func read(t *testing.T, root, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name))) // #nosec G304 -- the test's own files
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestAProjectWithEverySectionIsAdoptedOnceAndThenLeftAlone(t *testing.T) {
	root := project(t, map[string]string{
		"jackstay.json": `{"jackstay_schema": 2, "project": "sample", "cards": {"dir": "docs/cards", "id": "S-[0-9]+", "unit": "pr", "since": "2026-11-17"},
			"changes": {"dir": "changes", "into": "CHANGELOG.md", "heading": "## {version}"}, "release": {"base": "trunk", "merge": "owner", "first": "0.1.0", "files": [{"path": "VERSION", "match": "^(?P<version>[0-9]+\\.[0-9]+\\.[0-9]+)$"}]}, "github": {"account": "someone"},
			"lock": {"enabled": true}, "guard": {"rules": {}}, "test": {"scopes": {"gate": {"run": ["just", "gate"], "judge": "exit"}}}}`,
		".claude/settings.json": projectsSettings,
		"CLAUDE.md":             "# sample\n\n@./AGENTS.md\n",
	})
	first := plan(t, optionsFor(root))
	if got := changeIDs(first.Changes); !slices.Equal(got, []string{"agents-block", "jackstay.json", "workflow:card-line", "workflow:release"}) {
		t.Fatalf("changes %v", got)
	}
	applyTwice(t, optionsFor(root))
	release := read(t, root, ".github/workflows/release.yml")
	if !strings.Contains(release, "branches: [trunk]") || !strings.Contains(release, `JACKSTAY_VERSION: "v0.5.0"`) {
		t.Fatalf("release.yml was not rendered with the project's values:\n%s", release)
	}
	if !strings.Contains(read(t, root, "jackstay.json"), `"pin": "v0.5.0"`) {
		t.Fatal("the pin was not recorded in jackstay.json")
	}
	if agents := read(t, root, "AGENTS.md"); !strings.Contains(agents, "jst lock -- COMMAND") || !strings.Contains(agents, "`jst lint pr` judges") {
		t.Fatalf("the block lacks the project's items:\n%s", agents)
	}
}

func TestAnEmptyProjectGetsJackstayJSONTheBlockAndTheHook(t *testing.T) {
	root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema": 2, "project": "bare"}`})
	first := plan(t, optionsFor(root))
	if got := changeIDs(first.Changes); !slices.Equal(got, []string{"agents-block", "claude-md", "hook:guard"}) {
		t.Fatalf("changes %v", got)
	}
	applyTwice(t, optionsFor(root))
	if read(t, root, "CLAUDE.md") != "@AGENTS.md\n" {
		t.Fatal("CLAUDE.md")
	}
	if !strings.Contains(read(t, root, ".claude/settings.json"), "jst-guard") {
		t.Fatal("no hook")
	}
}

func TestAnEditInsideTheMarkersIsNeverOverwrittenSilently(t *testing.T) {
	root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema": 2, "project": "edit"}`, ".claude/settings.json": projectsSettings,
		"CLAUDE.md": "@AGENTS.md\n"})
	apply(t, optionsFor(root))
	path := filepath.Join(root, "AGENTS.md")
	edited := strings.Replace(read(t, root, "AGENTS.md"), "- **Instead of `sleep N`**", "- **Instead of `sleep N`** (our note)", 1)
	if err := os.WriteFile(path, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	second := plan(t, optionsFor(root))
	if got := ids(second.Conflicts); !slices.Equal(got, []string{"agents:edited"}) {
		t.Fatalf("conflicts %v", got)
	}
	options := optionsFor(root)
	options.Accept = []string{"agents:edited"}
	applyTwice(t, options)
	if strings.Contains(read(t, root, "AGENTS.md"), "our note") {
		t.Fatal("--accept did not rewrite the block")
	}
}

func TestMalformedMarkersAndAnUnreadableSettingsFileCannotBeExcepted(t *testing.T) {
	root := project(t, map[string]string{
		"jackstay.json":         `{"jackstay_schema": 2, "project": "broken", "adopt": {"exceptions": {"agents:markers": "x", "hook:settings-unreadable": "y"}}}`,
		"AGENTS.md":             "<!-- jackstay-adopt: begin agents-block sha256:000000000000 -->\nno end\n",
		".claude/settings.json": "[1, 2]\n",
	})
	made := plan(t, optionsFor(root))
	if got := ids(made.Conflicts); !slices.Equal(got, []string{"agents:markers", "hook:settings-unreadable"}) {
		t.Fatalf("conflicts %v", got)
	}
	if len(made.Exceptions) != 0 {
		t.Fatal("a malformed file was excepted")
	}
}

func TestWidgetsHandMadeCardLineIsUnmarkedAndAnExceptionKeepsIt(t *testing.T) {
	files := map[string]string{
		"jackstay.json":                   `{"jackstay_schema": 2, "project": "cards", "cards": {"dir": "docs/cards", "id": "C-[0-9]+", "unit": "pr", "since": "2026-11-17"}}`,
		".github/workflows/card-line.yml": "name: card-line\n# copied by hand\n",
		".github/workflows/pr-checks.yml": "name: pr-checks\n",
		".claude/settings.json":           projectsSettings, "CLAUDE.md": "@AGENTS.md\n", "AGENTS.md": "",
	}
	root := project(t, files)
	made := plan(t, optionsFor(root))
	if got := ids(made.Conflicts); !slices.Equal(got, []string{"workflow:card-line:unmarked"}) {
		t.Fatalf("conflicts %v", got)
	}
	if !slices.ContainsFunc(made.Notes, func(note string) bool { return strings.Contains(note, "pr-checks.yml is the project's own") }) {
		t.Fatalf("the project's own workflow is not listed: %v", made.Notes)
	}
	kept := project(t, files)
	if err := os.WriteFile(filepath.Join(kept, "jackstay.json"), []byte(`{"jackstay_schema": 2, "project": "cards", "cards": {"dir": "docs/cards", "id": "C-[0-9]+", "unit": "pr", "since": "2026-11-17"},
		"adopt": {"exceptions": {"workflow:card-line:unmarked": "ours runs on our runners", "file:gone:present": "stale"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	keptPlan := plan(t, optionsFor(kept))
	if len(keptPlan.Conflicts) != 0 || len(keptPlan.Exceptions) != 1 || keptPlan.Exceptions[0].Why != "ours runs on our runners" {
		t.Fatalf("%+v", keptPlan)
	}
	if !slices.ContainsFunc(keptPlan.Notes, func(note string) bool {
		return strings.Contains(note, "file:gone:present") && strings.Contains(note, "stale")
	}) {
		t.Fatalf("a stale exception is not noted: %v", keptPlan.Notes)
	}
	applyTwice(t, optionsFor(kept))
	if read(t, kept, ".github/workflows/card-line.yml") != "name: card-line\n# copied by hand\n" {
		t.Fatal("an excepted file was written")
	}
	accepted := project(t, files)
	options := optionsFor(accepted)
	options.Accept = []string{"workflow:card-line:unmarked"}
	applyTwice(t, options)
	if marked, _, intact := templates.Header(read(t, accepted, ".github/workflows/card-line.yml")); !marked || !intact {
		t.Fatal("--accept did not write jackstay's template")
	}
}

func TestAcceptNeedsAConflictThatIsThereAndSettledByAccept(t *testing.T) {
	root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema": 2, "project": "x"}`, ".claude/settings.json": "[]"})
	options := optionsFor(root)
	options.Accept = []string{"agents:edited"}
	var usage *UsageError
	if _, err := Make(options); !errors.As(err, &usage) || !strings.Contains(err.Error(), "no such conflict") {
		t.Fatalf("got %v", err)
	}
	options.Accept = []string{"hook:settings-unreadable"}
	if _, err := Make(options); !errors.As(err, &usage) || !strings.Contains(err.Error(), "not by --accept") {
		t.Fatalf("got %v", err)
	}
}

func TestTheHookIsAddedBesideOtherHooksAndNotTwice(t *testing.T) {
	root := project(t, map[string]string{
		"jackstay.json": `{"jackstay_schema": 2, "project": "hooks"}`, "CLAUDE.md": "@AGENTS.md\n",
		".claude/settings.json": `{"model": "x", "hooks": {"PreToolUse": [{"matcher": "Edit", "hooks": []}], "Stop": []}}`,
	})
	applyTwice(t, optionsFor(root))
	settings := read(t, root, ".claude/settings.json")
	if strings.Index(settings, `"model"`) > strings.Index(settings, `"hooks"`) || !strings.Contains(settings, `"Stop"`) ||
		!strings.Contains(settings, `"Edit"`) || strings.Count(settings, "jst-guard") != 1 {
		t.Fatalf("settings:\n%s", settings)
	}
	present := project(t, map[string]string{"jackstay.json": `{"jackstay_schema": 2, "project": "hooks"}`, ".claude/settings.json": projectsSettings})
	for _, change := range plan(t, optionsFor(present)).Changes {
		if change.ID == "hook:guard" {
			t.Fatal("the projects' own hook line was not recognised")
		}
	}
}

func exampleProfile(t *testing.T, root string, defaults string, workflows map[string]string) string {
	t.Helper()
	folder := filepath.Join(root, "profiles")
	if err := os.MkdirAll(folder, 0o750); err != nil {
		t.Fatal(err)
	}
	entries := []string{}
	for name, text := range workflows {
		if err := os.WriteFile(filepath.Join(folder, name+".yml"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		entries = append(entries, `"`+name+`": {"file": "`+name+`.yml"}`)
	}
	slices.Sort(entries)
	text := `{"jackstay_profile": 1, "name": "ours", "jackstay_json": {"defaults": ` + defaults + `},
		"workflows": {` + strings.Join(entries, ", ") + `}, "agents": {"rules": ["Our rule."]}}`
	path := filepath.Join(folder, "profile.json")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestADefaultThatEnablesAnItemLandsWithItInOneApply(t *testing.T) {
	root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema": 1, "project": "p"}`, ".claude/settings.json": projectsSettings, "CLAUDE.md": "@AGENTS.md\n"})
	exampleProfile(t, root, `{"lock": {"enabled": true}}`, nil)
	options := optionsFor(root)
	options.Profile = "profiles/profile.json"
	applyTwice(t, options)
	text := read(t, root, "jackstay.json")
	if !strings.Contains(text, `"jackstay_schema": 2`) || !strings.Contains(text, `"profile": "profiles/profile.json"`) {
		t.Fatalf("jackstay.json:\n%s", text)
	}
	if agents := read(t, root, "AGENTS.md"); !strings.Contains(agents, "jst lock -- COMMAND") || !strings.Contains(agents, "- Our rule.") {
		t.Fatalf("AGENTS.md:\n%s", agents)
	}
}

func TestADefaultBesideTheProjectsValueThatBreaksACheckIsAConflict(t *testing.T) {
	root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema": 2, "project": "p", "procs": {"default_minutes": 300}}`})
	exampleProfile(t, root, `{"procs": {"default_minutes": 30, "max_minutes": 240}}`, nil)
	options := optionsFor(root)
	options.Profile = "profiles/profile.json"
	made := plan(t, options)
	if !slices.Contains(ids(made.Conflicts), "jackstay.json:invalid") {
		t.Fatalf("conflicts %v", ids(made.Conflicts))
	}
	if slices.Contains(changeIDs(made.Changes), "jackstay.json") {
		t.Fatal("an invalid jackstay.json is planned for writing")
	}
}

func TestThePlanIsTheSameEveryTime(t *testing.T) {
	root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema": 1, "project": "p"}`})
	exampleProfile(t, root, `{"review": {"round_limit": 6}, "procs": {"max_minutes": 240, "default_minutes": 30}, "lock": {"enabled": true}}`,
		map[string]string{"zeta": "name: z\n", "alpha": "name: a\n"})
	options := optionsFor(root)
	options.Profile = "profiles/profile.json"
	first := plan(t, options)
	for range 20 {
		again := plan(t, options)
		if !slices.Equal(changeIDs(first.Changes), changeIDs(again.Changes)) || len(first.writes) != len(again.writes) {
			t.Fatal("two plans of one input differ")
		}
		for index := range first.writes {
			if !bytes.Equal(first.writes[index].data, again.writes[index].data) {
				t.Fatalf("%s differs between two plans", first.writes[index].path)
			}
		}
	}
}

func TestAWorkflowNoTemplateWantsIsRemovedOrIsAConflictWhenEdited(t *testing.T) {
	root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema": 2, "project": "p"}`, ".claude/settings.json": projectsSettings, "CLAUDE.md": "@AGENTS.md\n"})
	profilePath := exampleProfile(t, root, `{}`, map[string]string{"deploy": "name: deploy\nenv:\n  JACKSTAY_VERSION: \"@@jackstay_version@@\"\n"})
	options := optionsFor(root)
	options.Profile = "profiles/profile.json"
	applyTwice(t, options)
	// The profile renames deploy to ship.
	if err := os.Remove(filepath.Join(root, "profiles", "deploy.yml")); err != nil {
		t.Fatal(err)
	}
	exampleProfile(t, root, `{}`, map[string]string{"ship": "name: ship\n"})
	_ = profilePath
	renamed := plan(t, optionsFor(root))
	if got := changeIDs(renamed.Changes); !slices.Equal(got, []string{"workflow:deploy", "workflow:ship"}) {
		t.Fatalf("changes %v, conflicts %v", got, ids(renamed.Conflicts))
	}
	applyTwice(t, optionsFor(root))
	if _, err := os.Stat(filepath.Join(root, ".github/workflows/deploy.yml")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the renamed template's old file is still there")
	}
	// An edited marked file no template wants is a conflict.
	exampleProfile(t, root, `{}`, nil)
	ship := filepath.Join(root, ".github/workflows/ship.yml")
	if err := os.WriteFile(ship, []byte(read(t, root, ".github/workflows/ship.yml")+"# ours\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ids(plan(t, optionsFor(root)).Conflicts); !slices.Equal(got, []string{"workflow:ship:edited"}) {
		t.Fatalf("conflicts %v", got)
	}
}

func TestThePinMovesOnlyWithPin(t *testing.T) {
	root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema": 2, "project": "p", "changes": {"dir": "changes", "into": "CHANGELOG.md", "heading": "## {version}"}, ` +
		`"release": {"merge": "owner", "first": "0.1.0", "files": [{"path": "VERSION", "match": "^(?P<version>[0-9]+\\.[0-9]+\\.[0-9]+)$"}]}}`, ".claude/settings.json": projectsSettings, "CLAUDE.md": "@AGENTS.md\n"})
	applyTwice(t, optionsFor(root))
	newer := optionsFor(root)
	newer.Version = "0.6.0"
	if made := plan(t, newer); len(made.Changes) != 0 {
		t.Fatalf("a newer jackstay moved the pin by itself: %v", changeIDs(made.Changes))
	}
	// A repaired workflow keeps its pin under a newer jackstay.
	release := filepath.Join(root, ".github/workflows/release.yml")
	if err := os.WriteFile(release, []byte(read(t, root, ".github/workflows/release.yml")+"# edit\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	newer.Accept = []string{"workflow:release:edited"}
	apply(t, newer)
	if !strings.Contains(read(t, root, ".github/workflows/release.yml"), `JACKSTAY_VERSION: "v0.5.0"`) {
		t.Fatal("--accept moved the pin")
	}
	newer.Accept = nil
	newer.Pin = true
	apply(t, newer)
	if !strings.Contains(read(t, root, ".github/workflows/release.yml"), `JACKSTAY_VERSION: "v0.6.0"`) {
		t.Fatal("--pin did not move the pin")
	}
	landsLast(t, newer)
}

func TestTheProfilesRulesBecomeConflicts(t *testing.T) {
	root := project(t, map[string]string{
		"jackstay.json": `{"jackstay_schema": 2, "project": "p", "test": {"scopes": {"quick": {"steps": ["unit"]}}, "steps": {"unit": {"run": ["make", "unit"]}}}, "receipts": {"toolchain": []}}`,
		"Makefile":      "all:\n",
	})
	folder := filepath.Join(root, "profiles")
	if err := os.MkdirAll(folder, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "profile.json"), []byte(`{"jackstay_profile": 1, "name": "ours",
		"files": {"required": [{"path": "justfile", "why": "recipes"}], "forbidden": [{"path": "Makefile", "why": "one runner", "instead": "just"}]},
		"scopes": {"required": ["gate"], "run_with": ["just"]},
		"jackstay_json": {"required": ["github.account"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	options := optionsFor(root)
	options.Profile = "profiles/profile.json"
	got := ids(plan(t, options).Conflicts)
	want := []string{"file:Makefile:present", "file:justfile:missing", "jackstay.json:github.account:missing", "scope:gate:missing", "scope:quick:runner"}
	if !slices.Equal(got, want) {
		t.Fatalf("conflicts %v, want %v", got, want)
	}
}

func TestAProfileThatCannotBeReadIsAUsageError(t *testing.T) {
	root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema": 2, "project": "p", "adopt": {"profile": "missing.json"}}`})
	var usage *UsageError
	if _, err := Make(optionsFor(root)); !errors.As(err, &usage) || !strings.Contains(err.Error(), "the profile") {
		t.Fatalf("got %v", err)
	}
	inProject, problems, _ := Check(root)
	if !inProject || len(problems) != 1 || !strings.Contains(problems[0], "cannot plan") {
		t.Fatalf("doctor: %v %v", inProject, problems)
	}
}

func TestDoctorsCheckReportsDriftAndKeepsExceptionsAsNotes(t *testing.T) {
	root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema": 2, "project": "drift", "adopt": {"exceptions": {"hook:guard": "x"}}}`})
	inProject, problems, notes := Check(root)
	if !inProject || len(problems) != 1 || !strings.Contains(problems[0], "not up to date") || len(notes) != 0 {
		t.Fatalf("%v %v %v", inProject, problems, notes)
	}
	outside := t.TempDir()
	if inProject, _, _ := Check(outside); inProject {
		t.Fatal("a folder with no jackstay.json above it counted as a project")
	}
}

// Doctor's adoption check says, as a note, that the installed release differs from the pin.
func TestDoctorsCheckNotesAPinThatDiffersFromTheInstalledRelease(t *testing.T) {
	root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema": 2, "project": "pinned", "adopt": {"pin": "v0.0.1"}}`})
	_, _, notes := Check(root)
	want := "installed " + runningVersion + ", pinned v0.0.1: behaviour follows the installed release; the pin governs what jst adopt writes"
	if !slices.Contains(notes, want) {
		t.Fatalf("notes %v, want %q", notes, want)
	}
}

// A marked workflow renamed to .yaml is still jackstay's, and is removed.
func TestAMarkedWorkflowUnderAnotherExtensionIsInTheInventory(t *testing.T) {
	root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema": 2, "project": "p"}`, ".claude/settings.json": projectsSettings,
		"CLAUDE.md": "@AGENTS.md\n", ".github/workflows/deploy.yaml": templates.Marked("deploy", "name: deploy\n")})
	made := plan(t, optionsFor(root))
	if got := changeIDs(made.Changes); !slices.Contains(got, "workflow:deploy") {
		t.Fatalf("changes %v, notes %v", got, made.Notes)
	}
	applyTwice(t, optionsFor(root))
	if _, err := os.Stat(filepath.Join(root, ".github/workflows/deploy.yaml")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the marked .yaml workflow outlived its template")
	}
}

// A default that fills in part of a section the project has is judged
// on the merged file, not on its own.
func TestAPartialDefaultIsJudgedMerged(t *testing.T) {
	root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema": 2, "project": "p", "changes": {"dir": "changes", "into": "CHANGELOG.md", "heading": "## {version}"}}`,
		".claude/settings.json": projectsSettings, "CLAUDE.md": "@AGENTS.md\n"})
	exampleProfile(t, root, `{"changes": {"newest": "first"}}`, nil)
	options := optionsFor(root)
	options.Profile = "profiles/profile.json"
	options.Accept = nil
	made := plan(t, options)
	if len(made.Conflicts) != 0 {
		t.Fatalf("a valid merged file was judged invalid: %+v", made.Conflicts)
	}
}

// Release's rules are among the checks of the prospective file.
func TestReleaseRulesJudgeTheFile(t *testing.T) {
	root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema": 2, "project": "p",
		"changes": {"dir": "changes", "into": "CHANGELOG.md", "heading": "## {version}"}, "release": {"tag": "latest"}}`})
	var usage *UsageError
	if _, err := Make(optionsFor(root)); !errors.As(err, &usage) || !strings.Contains(err.Error(), "{version}") {
		t.Fatalf("got %v", err)
	}
}

// An exception's reason may not be empty.
func TestAnEmptyExceptionReasonIsRefused(t *testing.T) {
	root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema": 2, "project": "p", "adopt": {"exceptions": {"file:Makefile:present": "  "}}}`})
	var usage *UsageError
	if _, err := Make(optionsFor(root)); !errors.As(err, &usage) || !strings.Contains(err.Error(), "adopt.exceptions") {
		t.Fatalf("got %v", err)
	}
}

// A pin move writes jackstay.json and the workflows that download the pin in one apply.
func TestAPinMoveWritesSettingsAndWorkflowsTogether(t *testing.T) {
	root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema": 2, "project": "p", "changes": {"dir": "changes", "into": "CHANGELOG.md", "heading": "## {version}"}, ` +
		`"release": {"merge": "owner", "first": "0.1.0", "files": [{"path": "VERSION", "match": "^(?P<version>[0-9]+\\.[0-9]+\\.[0-9]+)$"}]}}`, ".claude/settings.json": projectsSettings, "CLAUDE.md": "@AGENTS.md\n"})
	applyTwice(t, optionsFor(root))
	release := filepath.Join(root, ".github/workflows/release.yml")
	if err := os.WriteFile(release, []byte(read(t, root, ".github/workflows/release.yml")+"# edit\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	newer := optionsFor(root)
	newer.Version, newer.Pin = "0.6.0", true
	if made := plan(t, newer); len(made.Conflicts) == 0 {
		t.Fatal("the edited workflow is not a conflict")
	}
	newer.Accept = []string{"workflow:release:edited"}
	made := apply(t, newer)
	if got := changeIDs(made.Changes); !slices.Contains(got, "jackstay.json") || !slices.Contains(got, "workflow:release:edited") {
		t.Fatalf("the pin move wrote %v", got)
	}
	if !strings.Contains(read(t, root, "jackstay.json"), `"v0.6.0"`) {
		t.Fatal("the pin did not move")
	}
	if text := read(t, root, ".github/workflows/release.yml"); strings.Contains(text, "# edit") || !strings.Contains(text, `JACKSTAY_VERSION: "v0.6.0"`) {
		t.Fatal("the workflows did not follow the pin")
	}
	after := optionsFor(root)
	after.Version = "0.6.0"
	landsLast(t, after)
}

func TestAnApplySaysWhatItWrote(t *testing.T) {
	both := &Plan{Changes: []Change{{ID: "jackstay.json", Path: "jackstay.json"}, {ID: "workflow:release", Path: ".github/workflows/release.yml"}}}
	var out bytes.Buffer
	writeApplied(&out, both)
	if !strings.Contains(out.String(), "2 change(s) written; `jst adopt --plan` should now find nothing") {
		t.Fatalf("%s", out.String())
	}
}

func TestSettingsOnlyIsGone(t *testing.T) {
	if _, _, _, err := parseArgs([]string{"--apply", "--settings-only"}); err == nil {
		t.Fatal("--settings-only: no error")
	}
}

func TestReleaseWorkflowUsesCardsBranchWhenReleaseBaseIsOmitted(t *testing.T) {
	root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema":2,"project":"p",
		"cards":{"dir":"docs/cards","id":"C-[0-9]+","unit":"pr","since":"2026-11-17","branch":"develop"},
		"changes":{"dir":"changes","into":"CHANGELOG.md","heading":"## {version}"},
		"release":{"first":"0.1.0","files":[{"path":"VERSION","match":"^(?P<version>[0-9]+\\.[0-9]+\\.[0-9]+)$"}]}}`})
	applyTwice(t, optionsFor(root))
	if text := read(t, root, ".github/workflows/release.yml"); !strings.Contains(text, "branches: [develop]") {
		t.Fatalf("release workflow did not use the effective base:\n%s", text)
	}
}

func TestAdoptParsesExpectedProfileArtifactDigest(t *testing.T) {
	digest := strings.Repeat("a", 64)
	options, mode, _, err := parseArgs([]string{"--plan", "--profile", "policy.bundle.json", "--profile-sha256", digest})
	if err != nil || mode != "plan" || options.Profile != "policy.bundle.json" || options.ProfileSHA256 != digest {
		t.Fatalf("profile pin arguments: %+v, %q, %v", options, mode, err)
	}
}

func TestAProfileWorkflowIsPinnedInTheApplyThatWritesIt(t *testing.T) {
	root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema":2,"project":"p"}`})
	options := optionsFor(root)
	options.Profile = exampleProfile(t, root, `{}`, map[string]string{"custom": "name: custom\nenv:\n  VERSION: '@@jackstay_version@@'\n"})
	if got := changeIDs(apply(t, options).Changes); !slices.Contains(got, "jackstay.json") {
		t.Fatalf("plan changes: %v", got)
	}
	options.Profile = ""
	applyTwice(t, options)
	if got := read(t, root, ".github/workflows/custom.yml"); !strings.Contains(got, "VERSION: 'v0.5.0'") {
		t.Fatalf("custom workflow did not use the pin:\n%s", got)
	}
}

func TestNewerKeysAreRefusedForAProjectPinnedBefore060(t *testing.T) {
	for pin, refused := range map[string]bool{"v0.5.11": true, "v0.6.0": false} {
		root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema":2,"adopt":{"pin":"` + pin + `"}}`})
		options := optionsFor(root)
		options.Profile = exampleProfile(t, root, `{"brief": {"max_age_hours": 24}}`, nil)
		_, err := Make(options)
		if refused != (err != nil && strings.Contains(err.Error(), "pinned to "+pin)) {
			t.Errorf("pin %s: %v", pin, err)
		}
	}
	// A key the file has already is not added by this apply: what reads the file reads it already.
	root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema":3,"adopt":{"pin":"v0.5.11"},"brief":{"max_age_hours":24}}`})
	if _, err := Make(optionsFor(root)); err != nil {
		t.Fatalf("a key the file already has: %v", err)
	}
}

// A key that needs schema 4 is refused while the pin is before 0.7.0, and moves the file to 4 once
// it is not; a key that needs schema 3 takes a schema-2 file to 3, never past it, whatever the pin.
func TestSchema4KeysAreRefusedForAProjectPinnedBefore070(t *testing.T) {
	for pin, refused := range map[string]bool{"v0.6.3": true, "v0.7.0": false} {
		root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema":3,"project":"p","adopt":{"pin":"` + pin + `"}}`})
		options := optionsFor(root)
		options.Profile = exampleProfile(t, root, `{"lock": {"enabled": true, "scope": "repository"}}`, nil)
		_, err := Make(options)
		if refused != (err != nil && strings.Contains(err.Error(), "`lock.scope` need jackstay 0.7.0 or later, and this project is pinned to "+pin)) {
			t.Errorf("pin %s: %v", pin, err)
		}
		if refused {
			continue
		}
		applyTwice(t, options)
		if text := read(t, root, "jackstay.json"); !strings.Contains(text, `"jackstay_schema": 4`) || !strings.Contains(text, `"scope": "repository"`) {
			t.Errorf("pin %s wrote:\n%s", pin, text)
		}
	}
	for _, pin := range []string{"v0.6.3", "v0.7.0"} {
		root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema":2,"project":"p","adopt":{"pin":"` + pin + `"}}`})
		options := optionsFor(root)
		options.Profile = exampleProfile(t, root, `{"brief": {"max_age_hours": 24}}`, nil)
		applyTwice(t, options)
		if text := read(t, root, "jackstay.json"); !strings.Contains(text, `"jackstay_schema": 3`) {
			t.Errorf("a schema-3 key with pin %s wrote:\n%s", pin, text)
		}
	}
}

// A project whose only enabling section is `land` still gets the workflow that runs `jst lint pr`,
// which checks that a changed jackstay.json is usable.
func TestALandOnlyProjectGetsTheLintWorkflow(t *testing.T) {
	var names []string
	for _, template := range wantedTemplates(nil, map[string]any{"land": map[string]any{"autonomy": "merge-when-green"}}) {
		names = append(names, template.Name)
	}
	if !slices.Contains(names, "card-line") {
		t.Fatalf("a land-only project's workflows: %v", names)
	}
}

// A schema-5 file with `extends` is adopted as written; a profile that adds a schema-5 key is
// refused while the pin is before 0.7.2, and moves a schema-4 file to 5 once it is not.
func TestASchema5FileIsAdoptedAndItsKeysNeedTheRelease(t *testing.T) {
	root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema":5,"project":"p","extends":["jackstay:os/macos@1"]}`})
	applyTwice(t, optionsFor(root))
	if text := read(t, root, "jackstay.json"); !strings.Contains(text, `"jackstay:os/macos@1"`) || !strings.Contains(text, `"jackstay_schema":5`) {
		t.Errorf("a schema-5 file became:\n%s", text)
	}
	for pin, refused := range map[string]bool{"v0.7.1": true, "v0.7.2": false} {
		root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema":4,"project":"p","adopt":{"pin":"` + pin + `"}}`})
		options := optionsFor(root)
		options.Profile = exampleProfile(t, root, `{"paths": {"classes": {"dist": "disposable"}}}`, nil)
		_, err := Make(options)
		if refused != (err != nil && strings.Contains(err.Error(), "`paths` need jackstay 0.7.2 or later, and this project is pinned to "+pin)) {
			t.Errorf("pin %s: %v", pin, err)
		}
		if refused {
			continue
		}
		applyTwice(t, options)
		if text := read(t, root, "jackstay.json"); !strings.Contains(text, `"jackstay_schema": 5`) {
			t.Errorf("pin %s wrote:\n%s", pin, text)
		}
	}
}

// adopt judges the file with its extends applied: a layer that is missing refuses the plan, and
// one that is there is read.
func TestAdoptJudgesTheFileWithItsExtends(t *testing.T) {
	root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema":5,"project":"p","extends":["base.json"]}`})
	if _, err := Make(optionsFor(root)); err == nil || !strings.Contains(err.Error(), "`extends[0]` (\"base.json\"): no such file") {
		t.Errorf("a missing layer: %v", err)
	}
	root = project(t, map[string]string{"jackstay.json": `{"jackstay_schema":5,"project":"p","extends":["base.json"]}`,
		"base.json": `{"brief": {"max_age_hours": 0}}`})
	if _, err := Make(optionsFor(root)); err == nil || !strings.Contains(err.Error(), "brief.max_age_hours") {
		t.Errorf("an unusable layer: %v", err)
	}
}

// A jackstay of 0.7.2 or later writes a new file at schema 5 with an `extends` of the presets the
// project shows: a build tool's file, an agent's folder, and os/macos@1 on a Mac. The plan writes
// the Claude Code hook, so agents/claude@1 is there though `.claude` was not.
func TestANewFileGetsSchema5AndTheDetectedPresets(t *testing.T) {
	saved := hostOS
	t.Cleanup(func() { hostOS = saved })
	for host, want := range map[string]string{
		"linux":  `"extends":["jackstay:build/node@1","jackstay:build/rust@1","jackstay:agents/claude@1","jackstay:agents/omc@1"]`,
		"darwin": `"extends":["jackstay:build/node@1","jackstay:build/rust@1","jackstay:os/macos@1","jackstay:agents/claude@1","jackstay:agents/omc@1"]`,
	} {
		hostOS = host
		root := project(t, map[string]string{"package.json": "{}", "Cargo.toml": "", ".omc/notepad.md": "x"})
		if output, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
			t.Fatalf("git init: %v %s", err, output)
		}
		options := optionsFor(root)
		options.Version = "0.7.2"
		applyTwice(t, options)
		text := read(t, root, "jackstay.json")
		if !strings.Contains(text, `"jackstay_schema": 5`) || !strings.Contains(strings.Join(strings.Fields(text), ""), want) {
			t.Errorf("%s wrote:\n%s", host, text)
		}
	}
}

// Moving a file to schema 5 (here with --pin) turns its guard.regenerable names into disposable
// paths.classes; without --pin the plan says what to write.
func TestMovingToSchema5MigratesGuardRegenerable(t *testing.T) {
	saved := hostOS
	t.Cleanup(func() { hostOS = saved })
	hostOS = "linux"
	file := `{"jackstay_schema":4,"project":"p","guard":{"regenerable":["out/","?*"]}}`
	root := project(t, map[string]string{"jackstay.json": file, "pyproject.toml": ""})
	options := optionsFor(root)
	options.Version = "0.7.2"
	made := plan(t, options)
	if !slices.ContainsFunc(made.Notes, func(note string) bool {
		return strings.Contains(note, "schema 4") && strings.Contains(note, `["jackstay:build/python@1","jackstay:agents/claude@1"]`) && strings.Contains(note, "--pin")
	}) {
		t.Errorf("notes %v", made.Notes)
	}
	options.Pin = true
	applyTwice(t, options)
	text := strings.Join(strings.Fields(read(t, root, "jackstay.json")), "")
	for _, want := range []string{`"jackstay_schema":5`, `"extends":["jackstay:build/python@1","jackstay:agents/claude@1"]`, `"paths":{"classes":{"out":"disposable"}}`} {
		if !strings.Contains(text, want) {
			t.Errorf("%s not in:\n%s", want, text)
		}
	}
	if strings.Contains(text, "regenerable") || strings.Contains(text, `"?*"`) || strings.Contains(text, `"guard"`) {
		t.Errorf("guard.regenerable left:\n%s", text)
	}
}

// The file's own word goes before a detected preset: a preset with an entry `jst check` refuses
// beside a class the file gives is left out of `extends`, and what else it says is written into the
// file, so the move is made and each path keeps its class. The plan says what is left out.
func TestAPresetThatClashesWithTheFilesClassesIsLeftOut(t *testing.T) {
	saved := hostOS
	t.Cleanup(func() { hostOS = saved })
	hostOS = "linux"
	for name, each := range map[string]struct {
		regenerable, extends, classes, left string
		same                                []string // paths whose class the move does not change
	}{
		"a folder a preset salvages from": {regenerable: ".omc", extends: `["jackstay:agents/claude@1"]`,
			classes: `{".omc":"disposable"}`, left: "jackstay:agents/omc@1", same: []string{".omc/state/x", ".omc/logs", "web/.omc"}},
		"another preset, and an entry of it that does not clash": {regenerable: ".claude", extends: `["jackstay:agents/omc@1"]`,
			classes: `{".claude":"disposable",".cc-writes":"disposable"}`, left: "jackstay:agents/claude@1",
			same: []string{".cc-writes/x", ".omc/state", ".omc/plans/x"}},
		"a name inside the preset's folder": {regenerable: "plans", extends: `["jackstay:agents/claude@1"]`,
			classes: `{"plans":"disposable",".omc/artifacts":"salvage",".omc/handoffs":"salvage",".omc/logs":"disposable",` +
				`".omc/notepad.md":"salvage",".omc/project-memory.json":"salvage",".omc/research":"salvage",` +
				`".omc/sessions":"disposable",".omc/state":"disposable",".omc/ultragoal":"salvage"}`,
			left: "jackstay:agents/omc@1", same: []string{"plans", ".omc/state/x", ".omc/research/x"}},
	} {
		t.Run(name, func(t *testing.T) {
			root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema":3,"project":"p","guard":{"regenerable":["` + each.regenerable + `"]},` +
				`"adopt":{"pin":"v0.7.3"}}`, ".omc/state/x": "", ".claude/settings.local.json": "{}"})
			before, _, _, err := config.ClassesAt(root)
			if err != nil {
				t.Fatal(err)
			}
			options := optionsFor(root)
			options.Version, options.Preview = "0.8.0", true
			made := plan(t, options)
			if len(made.Conflicts) != 0 {
				t.Errorf("the plan has conflicts %v", made.Conflicts)
			}
			says := func(made *Plan) bool {
				return slices.ContainsFunc(made.Notes, func(note string) bool { return strings.Contains(note, "leaves "+each.left+" out") })
			}
			if !says(made) || !slices.ContainsFunc(made.Notes, func(note string) bool { return strings.Contains(note, `"extends": `+each.extends) }) {
				t.Errorf("the plan's notes: %q", made.Notes)
			}
			options.Preview, options.Pin = false, true
			if made := plan(t, options); !says(made) {
				t.Errorf("the move's notes: %q", made.Notes)
			}
			applyTwice(t, options)
			_, loaded, err := config.Load(root, nil)
			if err != nil {
				t.Fatalf("the moved file: %v", err)
			}
			text := strings.Join(strings.Fields(read(t, root, "jackstay.json")), "")
			for _, want := range []string{`"jackstay_schema":6`, `"extends":` + each.extends, `"classes":` + each.classes} {
				if !strings.Contains(text, want) {
					t.Errorf("%s not in:\n%s", want, text)
				}
			}
			after := loaded.PathClasses()
			for _, relative := range each.same {
				was, _ := before.Class(relative)
				if is, _ := after.Class(relative); is != was {
					t.Errorf("%s was %q and is %q", relative, was, is)
				}
			}
			if after.Classes[each.regenerable] != config.PathDisposable {
				t.Errorf("the guard no longer lets %s be deleted", each.regenerable)
			}
		})
	}
}

// --plan of a file that `--apply --pin` would move shows why that move would be refused: the file
// it would write fails `jst check`, or none can be planned. An --apply without --pin still works.
func TestThePlanShowsAMoveThatWouldBeRefused(t *testing.T) {
	saved := hostOS
	t.Cleanup(func() { hostOS = saved })
	hostOS = "linux"
	for name, each := range map[string]struct{ file, want string }{
		"the moved file fails the check": {want: "human",
			file: `{"jackstay_schema":5,"project":"p","adopt":{"pin":"v0.7.3"},"land":{"host":"github","autonomy":"prepare","method":"squash",` +
				`"checks":[],"human_paths":["~/notes/**"]}}`},
		"no moved file can be planned": {want: "scope-x-a",
			file: `{"jackstay_schema":5,"project":"p","adopt":{"pin":"v0.7.3"},"test":{"scopes":{"x-A":{"run":["true"]},"x-a":{"run":["true"]}},` +
				`"selection":{"order":["x-A","x-a"],"rules":[{"glob":"x/**","scope":"x-A"},{"glob":"y/**","scope":"x-a"}]}}}`},
	} {
		t.Run(name, func(t *testing.T) {
			options := optionsFor(project(t, map[string]string{"jackstay.json": each.file}))
			options.Version = "0.8.0"
			if made := plan(t, options); len(made.Conflicts) != 0 {
				t.Errorf("an apply without --pin has conflicts: %v", made.Conflicts)
			}
			options.Preview = true
			made := plan(t, options)
			if len(made.Conflicts) != 1 || made.Conflicts[0].ID != "jackstay.json:invalid" ||
				!strings.Contains(made.Conflicts[0].What, "--pin") || !strings.Contains(made.Conflicts[0].What, each.want) {
				t.Errorf("the plan's conflicts: %+v", made.Conflicts)
			}
		})
	}
}

// --plan shows what only `--apply --pin` meets, saying so, and once: a conflict of a file the move
// brings, and, when the pin the project has cannot read schema 5, the folders whose files `jst tidy`
// stops salvaging, which the apply that moves the file prints too. A plan of the pin alone has none.
func TestThePlanShowsWhatOnlyThePinnedMoveMeets(t *testing.T) {
	saved := hostOS
	t.Cleanup(func() { hostOS = saved })
	hostOS = "linux"
	root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema":2,"project":"p","adopt":{"pin":"v0.5.11"}}`,
		".github/workflows/card-line.yml": "name: ours\n"})
	options := optionsFor(root)
	options.Version, options.Preview = "0.8.0", true
	made := plan(t, options)
	if got := ids(made.Conflicts); !slices.Equal(got, []string{"workflow:card-line:unmarked"}) || !strings.Contains(made.Conflicts[0].What, "--apply --pin") {
		t.Errorf("the plan's conflicts: %+v", made.Conflicts)
	}
	options.Preview = false
	if made := plan(t, options); len(made.Conflicts) != 0 {
		t.Errorf("an apply without --pin is held by %v", made.Conflicts)
	}

	root = project(t, map[string]string{"jackstay.json": `{"jackstay_schema":3,"project":"p","guard":{"regenerable":[".omc"]},"adopt":{"pin":"v0.6.0"}}`,
		".omc/plans/x": ""})
	options = optionsFor(root)
	options.Version, options.Preview = "0.8.0", true
	warned := func(texts []string) int {
		return len(slices.DeleteFunc(slices.Clone(texts), func(text string) bool {
			return !strings.Contains(text, "jackstay:agents/omc@1") || !strings.Contains(text, "deleted as disposable")
		}))
	}
	if made := plan(t, options); warned(made.Notes) != 1 {
		t.Errorf("the plan's notes: %q", made.Notes)
	}
	options.Preview, options.Pin = false, true
	var said strings.Builder
	writeApplied(&said, apply(t, options))
	if warned([]string{said.String()}) != 1 {
		t.Errorf("the apply said:\n%s", said.String())
	}

	// A pin that reads schema 5: the plan says it once, and an apply that leaves the file where it is
	// does not.
	root = project(t, map[string]string{"jackstay.json": `{"jackstay_schema":3,"project":"p","guard":{"regenerable":[".omc"]},"adopt":{"pin":"v0.7.3"}}`,
		".omc/plans/x": ""})
	options = optionsFor(root)
	options.Version, options.Preview = "0.8.0", true
	if made := plan(t, options); warned(made.Notes) != 1 {
		t.Errorf("the plan's notes: %q", made.Notes)
	}
	options.Preview = false
	said.Reset()
	writeApplied(&said, apply(t, options))
	if warned([]string{said.String()}) != 0 {
		t.Errorf("an apply that moves nothing said:\n%s", said.String())
	}
}

// Moving a file to schema 6 drops its entry for the guard rule `git-worktree`, which 6 refuses,
// with a note, and keeps the others; an object left empty goes with it.
func TestMovingToSchema6DropsTheRemovedGuardRule(t *testing.T) {
	saved := hostOS
	t.Cleanup(func() { hostOS = saved })
	hostOS = "linux"
	for rules, want := range map[string]string{
		`{"git-worktree":{"level":"off"},"sleep-wait":{"level":"off"}}`: `"guard":{"rules":{"sleep-wait":{"level":"off"}}}`,
		`{"git-worktree":{"level":"off"}}`:                              "",
	} {
		root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema":5,"project":"p","extends":["jackstay:agents/claude@1"],` +
			`"guard":{"rules":` + rules + `}}`})
		options := optionsFor(root)
		options.Version = "0.8.0"
		dropped := func(made *Plan) bool {
			return slices.ContainsFunc(made.Notes, func(note string) bool { return strings.Contains(note, "guard.rules.git-worktree") })
		}
		if made := plan(t, options); dropped(made) {
			t.Errorf("%s stays at 5: notes %v", rules, made.Notes)
		}
		options.Pin = true
		if made := plan(t, options); !dropped(made) {
			t.Errorf("%s: notes %v", rules, made.Notes)
		}
		applyTwice(t, options)
		if _, _, err := config.Load(root, nil); err != nil {
			t.Errorf("%s: the moved file: %v", rules, err)
		}
		text := strings.Join(strings.Fields(read(t, root, "jackstay.json")), "")
		if !strings.Contains(text, `"jackstay_schema":6`) || strings.Contains(text, "git-worktree") || !strings.Contains(text, want) ||
			(want == "" && strings.Contains(text, `"guard"`)) {
			t.Errorf("%s wrote:\n%s", rules, text)
		}
	}
}

// A profile whose defaults set the removed rule `git-worktree` never brings it back into a file at
// schema 6: not in the plan that moves the file, nor in one after it. Its other defaults are taken.
func TestAProfilesRemovedGuardRuleStaysOutOfSchema6(t *testing.T) {
	saved := hostOS
	t.Cleanup(func() { hostOS = saved })
	hostOS = "linux"
	for defaults, want := range map[string]string{
		`{"guard": {"rules": {"git-worktree": {"level": "off"}, "sleep-wait": {"level": "off"}}}}`: `"guard":{"rules":{"sleep-wait":{"level":"off"}}}`,
		`{"guard": {"rules": {"git-worktree": {"level": "off"}}}}`:                                 "",
	} {
		root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema":5,"project":"p","extends":["jackstay:agents/claude@1"],` +
			`"guard":{"rules":{"git-worktree":{"level":"off"}}}}`})
		exampleProfile(t, root, defaults, nil)
		options := optionsFor(root)
		options.Version = "0.8.0"
		options.Profile = "profiles/profile.json"
		options.Pin = true
		apply(t, options)
		again := plan(t, options)
		if len(again.Changes)+len(again.Conflicts) != 0 {
			t.Errorf("%s: the second plan has %v %v", defaults, changeIDs(again.Changes), ids(again.Conflicts))
		}
		text := strings.Join(strings.Fields(read(t, root, "jackstay.json")), "")
		if !strings.Contains(text, `"jackstay_schema":6`) || strings.Contains(text, "git-worktree") || !strings.Contains(text, want) ||
			(want == "" && strings.Contains(text, `"guard"`)) {
			t.Errorf("%s wrote:\n%s", defaults, text)
		}
	}
}

// A release candidate counts as its release (W-152): its binary proposes the step to the schema
// the release reads, and its pin reads that schema. Shown on the schema-5 step, the one the
// schema-6 step copies.
func TestACandidateProposesItsReleasesSchemaStep(t *testing.T) {
	saved := hostOS
	t.Cleanup(func() { hostOS = saved })
	hostOS = "linux"
	root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema":4,"project":"p"}`, "pyproject.toml": ""})
	options := optionsFor(root)
	options.Version = config.Schema5Release + "-rc.1"
	made := plan(t, options)
	if !slices.ContainsFunc(made.Notes, func(note string) bool {
		return strings.Contains(note, "schema 4") && strings.Contains(note, "--pin")
	}) {
		t.Errorf("a candidate of %s did not propose the schema-5 step: notes %v", config.Schema5Release, made.Notes)
	}
	options.Pin = true
	applyTwice(t, options)
	text := strings.Join(strings.Fields(read(t, root, "jackstay.json")), "")
	for _, want := range []string{`"jackstay_schema":5`, `"pin":"v` + options.Version + `"`} {
		if !strings.Contains(text, want) {
			t.Errorf("%s not in:\n%s", want, text)
		}
	}
}

// A jackstay of 0.8.0 or later proposes the schema-6 step for a schema-5 file whose pin reads 6 and
// takes it with --pin; it writes a new file at 6. An older jackstay, or a pin before 0.8.0, leaves
// the file at 5 and says nothing of 6. A candidate of 0.8.0 counts as 0.8.0.
func TestTheSchema6Step(t *testing.T) {
	saved := hostOS
	t.Cleanup(func() { hostOS = saved })
	hostOS = "linux"
	proposes := func(made *Plan) bool {
		return slices.ContainsFunc(made.Notes, func(note string) bool {
			return strings.Contains(note, "schema 5") && strings.Contains(note, "schema 6") && strings.Contains(note, "--pin")
		})
	}
	file := `{"jackstay_schema":5,"project":"p","extends":["jackstay:agents/claude@1"],"paths":{"classes":{"out":"disposable"}}}`
	for _, version := range []string{"0.7.3", "0.8.0-rc.1", "0.8.0"} {
		root := project(t, map[string]string{"jackstay.json": file})
		options := optionsFor(root)
		options.Version = version
		if made := plan(t, options); proposes(made) != (version != "0.7.3") {
			t.Errorf("version %s notes %v", version, made.Notes)
		}
		applyTwice(t, options)
		if text := strings.Join(strings.Fields(read(t, root, "jackstay.json")), ""); !strings.Contains(text, `"jackstay_schema":5`) {
			t.Errorf("version %s without --pin wrote:\n%s", version, text)
		}
	}
	root := project(t, map[string]string{"jackstay.json": file})
	options := optionsFor(root)
	options.Version = "0.8.0"
	options.Pin = true
	applyTwice(t, options)
	text := strings.Join(strings.Fields(read(t, root, "jackstay.json")), "")
	for _, want := range []string{`"jackstay_schema":6`, `"extends":["jackstay:agents/claude@1"]`, `"pin":"v0.8.0"`,
		`"paths":{"classes":{"out":"disposable"},"sets":{"human":[".claude/settings.json"]}}`, `"human_paths":["human"]`} {
		if !strings.Contains(text, want) {
			t.Errorf("%s not in:\n%s", want, text)
		}
	}
	pinned := strings.Replace(file, `"project":"p"`, `"project":"p","adopt":{"pin":"v0.7.3"}`, 1)
	root = project(t, map[string]string{"jackstay.json": pinned})
	options = optionsFor(root)
	options.Version = "0.8.0"
	if made := plan(t, options); proposes(made) {
		t.Errorf("a pin before 0.8.0: notes %v", made.Notes)
	}
	root = project(t, map[string]string{"jackstay.json": strings.Replace(pinned, "v0.7.3", "v0.8.0-rc.2", 1)})
	options = optionsFor(root)
	options.Version = "0.8.0"
	if made := plan(t, options); !proposes(made) {
		t.Errorf("a pin to a candidate of 0.8.0: notes %v", made.Notes)
	}
	root = project(t, map[string]string{"package.json": "{}"})
	if output, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, output)
	}
	options = optionsFor(root)
	options.Version = "0.8.0"
	applyTwice(t, options)
	text = strings.Join(strings.Fields(read(t, root, "jackstay.json")), "")
	if !strings.Contains(text, `"jackstay_schema":6`) || !strings.Contains(text, `"extends":["jackstay:build/node@1","jackstay:agents/claude@1"]`) {
		t.Errorf("a new file:\n%s", text)
	}
}

func link(t *testing.T, root, name, target string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, full); err != nil {
		t.Fatal(err)
	}
}

func notesAbout(notes []string, subject string) []string {
	var out []string
	for _, note := range notes {
		if strings.HasPrefix(note, subject) {
			out = append(out, note)
		}
	}
	return out
}

// A CLAUDE.md that links to AGENTS.md is AGENTS.md: no change, no note, and apply writes the block
// into AGENTS.md and leaves the link a link (issue #226). It holds before AGENTS.md exists too.
func TestClaudeLinkedToAgentsIsAgents(t *testing.T) {
	for _, agents := range []bool{true, false} {
		files := map[string]string{"jackstay.json": `{"jackstay_schema": 2, "project": "linked"}`, ".claude/settings.json": projectsSettings}
		if agents {
			files["AGENTS.md"] = "Our instructions.\n"
		}
		root := project(t, files)
		link(t, root, "CLAUDE.md", "AGENTS.md")
		made := plan(t, optionsFor(root))
		if slices.Contains(changeIDs(made.Changes), "claude-md") || len(notesAbout(made.Notes, "CLAUDE.md")) != 0 {
			t.Fatalf("AGENTS.md %v: changes %v, notes %v", agents, changeIDs(made.Changes), made.Notes)
		}
		applyTwice(t, optionsFor(root))
		if text := read(t, root, "AGENTS.md"); !strings.Contains(text, "jackstay-adopt: begin agents-block") {
			t.Fatalf("AGENTS.md %v: no block:\n%s", agents, text)
		}
		if info, err := os.Lstat(filepath.Join(root, "CLAUDE.md")); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("AGENTS.md %v: CLAUDE.md is no longer a link (%v)", agents, err)
		}
	}
}

// A CLAUDE.md that links to another file of the repository is read through, read only.
func TestClaudeLinkedInsideTheRepositoryIsReadThrough(t *testing.T) {
	for _, text := range []string{"@AGENTS.md\n", "Our own notes.\n"} {
		root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema": 2, "project": "linked"}`,
			".claude/settings.json": projectsSettings, "docs/x.md": text})
		link(t, root, "CLAUDE.md", "docs/x.md")
		made := plan(t, optionsFor(root))
		notes := notesAbout(made.Notes, "CLAUDE.md")
		imports := strings.HasPrefix(text, "@")
		if slices.Contains(changeIDs(made.Changes), "claude-md") || imports != (len(notes) == 0) ||
			!imports && !strings.Contains(notes[0], "does not read AGENTS.md") {
			t.Fatalf("%q: changes %v, notes %v", text, changeIDs(made.Changes), made.Notes)
		}
		apply(t, optionsFor(root))
		if read(t, root, "docs/x.md") != text {
			t.Fatalf("%q: the link's target was written", text)
		}
	}
}

// A CLAUDE.md that links out of the repository, or to nothing, is a note and never a failure.
func TestClaudeLinkedOutsideOrDanglingIsANote(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "CLAUDE.md")
	if err := os.WriteFile(outside, []byte("@AGENTS.md\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{outside, "missing.md", "docs"} {
		root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema": 2, "project": "linked"}`, "docs/keep": ""})
		link(t, root, "CLAUDE.md", target)
		made := plan(t, optionsFor(root))
		notes := notesAbout(made.Notes, "CLAUDE.md")
		if slices.Contains(changeIDs(made.Changes), "claude-md") || len(notes) != 1 || !strings.Contains(notes[0], "cannot see whether it reads AGENTS.md") {
			t.Fatalf("%s: changes %v, notes %v", target, changeIDs(made.Changes), made.Notes)
		}
	}
}

// adopt writes AGENTS.md, so a link there is a conflict settled by hand, not an error.
func TestAgentsLinkIsAConflict(t *testing.T) {
	root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema": 2, "project": "linked"}`, "docs/agents.md": "Ours.\n"})
	link(t, root, "AGENTS.md", "docs/agents.md")
	made := plan(t, optionsFor(root))
	if got := ids(made.Conflicts); !slices.Equal(got, []string{"agents:link"}) {
		t.Fatalf("conflicts %v", got)
	}
	if err := made.Apply(); !errors.Is(err, ErrConflicts) {
		t.Fatalf("apply: %v", err)
	}
}

// A folder adopt writes into that is a symbolic link, inside the repository or out of it, is a
// conflict on that change: the rest of the plan is still shown and nothing goes through the link.
func TestALinkedFolderOnAWritePathIsAConflict(t *testing.T) {
	outside := t.TempDir()
	for _, target := range []string{"real", outside} {
		root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema": 2, "project": "linked"}`, "real/keep": ""})
		link(t, root, ".claude", target)
		made := plan(t, optionsFor(root))
		if got := ids(made.Conflicts); !slices.Equal(got, []string{"link:.claude/settings.json"}) {
			t.Fatalf("%s: conflicts %v", target, got)
		}
		if changed := changeIDs(made.Changes); !slices.Contains(changed, "agents-block") || slices.Contains(changed, "hook:guard") {
			t.Fatalf("%s: changes %v", target, changed)
		}
		if err := made.Apply(); !errors.Is(err, ErrConflicts) {
			t.Fatalf("%s: apply: %v", target, err)
		}
		if _, err := os.Lstat(filepath.Join(root, "real", "settings.json")); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s: written through the link: %v", target, err)
		}
	}
	root := project(t, map[string]string{"real/keep": "", "jackstay.json": `{"jackstay_schema": 2, "project": "linked",
		"cards": {"dir": "docs/cards", "id": "S-[0-9]+", "unit": "pr", "since": "2026-11-17"}}`})
	link(t, root, ".github", "real")
	made := plan(t, optionsFor(root))
	if got := ids(made.Conflicts); !slices.Equal(got, []string{"link:.github/workflows/card-line.yml"}) {
		t.Fatalf("conflicts %v", got)
	}
	if changed := changeIDs(made.Changes); !slices.Contains(changed, "hook:guard") || slices.ContainsFunc(changed, func(id string) bool { return strings.HasPrefix(id, "workflow:") }) {
		t.Fatalf("changes %v", changed)
	}
}

// adopt never writes an extended file: a layer that links inside the repository is read through.
func TestAnExtendedFileLinkedInsideTheRepositoryIsRead(t *testing.T) {
	root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema":5,"project":"p","extends":["base.json"]}`,
		"config/base.json": `{"brief": {"max_age_hours": 0}}`})
	link(t, root, "base.json", "config/base.json")
	if _, err := Make(optionsFor(root)); err == nil || !strings.Contains(err.Error(), "brief.max_age_hours") {
		t.Errorf("the linked layer was not read: %v", err)
	}
}
