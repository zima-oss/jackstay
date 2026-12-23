package tidy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zima-oss/jackstay/internal/expected"
	"github.com/zima-oss/jackstay/internal/flock"
	"github.com/zima-oss/jackstay/internal/homedir"
	"github.com/zima-oss/jackstay/internal/testcache"
	"github.com/zima-oss/jackstay/internal/trash"
)

// projectHome is a jackstay home of project folders, all of it untouched for longer than the quiet
// window once settle is called.
type projectHome struct {
	t          *testing.T
	base, home string
}

func newProjectHome(t *testing.T) projectHome {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	made := projectHome{t: t, base: base, home: filepath.Join(base, "home")}
	t.Setenv("JACKSTAY_HOME", made.home)
	t.Setenv("JACKSTAY_CACHE", "")
	return made
}

func (made projectHome) put(relative, text string) {
	made.t.Helper()
	place := filepath.Join(made.home, relative)
	if err := os.MkdirAll(filepath.Dir(place), 0o700); err != nil {
		made.t.Fatal(err)
	}
	if err := os.WriteFile(place, []byte(text), 0o600); err != nil {
		made.t.Fatal(err)
	}
}

func (made projectHome) settle() {
	made.t.Helper()
	old := time.Now().Add(-(testcache.KeepDays + 1) * 24 * time.Hour)
	if err := filepath.WalkDir(made.home, func(place string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if info, err := os.Lstat(place); err != nil || info.Mode()&os.ModeSymlink != 0 {
			return err
		}
		return os.Chtimes(place, old, old)
	}); err != nil {
		made.t.Fatal(err)
	}
}

func (made projectHome) there(name string) bool {
	_, err := os.Lstat(filepath.Join(made.home, name))
	return err == nil
}

// tidy runs `jst tidy --projects` with a view in which no process works anywhere, or view.
func (made projectHome) tidy(view processView, fix bool) (projectsReport, int) {
	made.t.Helper()
	if view == nil {
		view = func(context.Context, string) (seen, error) { return seen{complete: true}, nil }
	}
	var stdout, stderr bytes.Buffer
	code := (&tidier{processes: view, workDir: made.base}).projects(context.Background(),
		request{projects: true, fix: fix, json: true}, &stdout, &stderr)
	var found projectsReport
	if err := json.Unmarshal(stdout.Bytes(), &found); err != nil {
		made.t.Fatalf("exit %d: %v\n%s%s", code, err, stdout.String(), stderr.String())
	}
	return found, code
}

func reasonIDs(item projectItem) string {
	if item.Remove {
		return item.Why.ID
	}
	ids := make([]string, 0, len(item.Keep))
	for _, why := range item.Keep {
		ids = append(ids, why.ID)
	}
	return strings.Join(ids, " ")
}

func TestAProjectFolderGoesOnlyWhenNothingUsesIt(t *testing.T) {
	made := newProjectHome(t)
	gone, alive := filepath.Join(made.base, "gone"), filepath.Join(made.base, "alive")
	if err := os.MkdirAll(filepath.Join(alive, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(alive, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	clones := func(checkouts ...string) string {
		var lines strings.Builder
		for _, checkout := range checkouts {
			lines.WriteString(filepath.Join(checkout, ".git") + "\n")
		}
		return lines.String()
	}
	tests := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"throwaway-mcp", map[string]string{"clones": clones(gone), "mcp-runs/a.log": "x", "outputs/a.log": "x", "telemetry/d": "x"}, whyNoCheckout},
		{"gone-empty-records", map[string]string{"clones": clones(gone), "guard-seen": gone, "outputs/a.log": "x"}, whyNoCheckout},
		{"gone-with-receipts", map[string]string{"clones": clones(gone), "guard-seen": gone, "receipts/k.json": "{}", "ids/T.jsonl": "1"}, whyEvidence},
		{"stray", map[string]string{"guard-seen": "", "telemetry/d": "x"}, whyNoCheckout},
		{"gone-mark-no-evidence", map[string]string{"guard-seen": gone, "telemetry/d": "x"}, whyNoCheckout},
		{"checkout-there", map[string]string{"guard-seen": alive, "clones": clones(gone)}, whyCheckoutThere},
		{"one-clone-there", map[string]string{"guard-seen": gone, "clones": clones(gone, alive)}, whyCheckoutThere},
		{"expected-one", map[string]string{"clones": clones(gone)}, whyExpected},
		{"empty-mark-receipts", map[string]string{"guard-seen": "", "receipts/k.json": "{}"}, whyEvidence},
		{"no-mark-counters", map[string]string{"ids/T.jsonl": "1"}, whyEvidence},
		{"gone-mark-reviews", map[string]string{"guard-seen": gone, "reviews/T/round": "x"}, whyEvidence},
		{"other-cache", map[string]string{"clones": clones(gone), "test/k.json": "{}"}, whyForeign},
	}
	for _, test := range tests {
		for file, text := range test.files {
			made.put(filepath.Join(test.name, file), text)
		}
	}
	made.put(filepath.Join(homedir.Shared, expected.FileName), "expected-one\n")
	for _, folder := range []string{"receipts", "reviews", "ids"} { // empty: no records
		if err := os.MkdirAll(filepath.Join(made.home, "gone-empty-records", folder), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	made.put("cache/telemetry/d", "x") // the test cache's folder, a stray's state in it
	made.put(".trash/x", "x")
	outside := filepath.Join(made.base, "outside")
	if err := os.MkdirAll(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(made.home, "link")); err != nil {
		t.Fatal(err)
	}
	made.settle()

	found, code := made.tidy(nil, false)
	if code != 1 || len(found.Projects) != len(tests) {
		t.Fatalf("exit %d, %d folders, want 1 and %d: %+v", code, len(found.Projects), len(tests), found.Projects)
	}
	for _, test := range tests {
		index := slices.IndexFunc(found.Projects, func(item projectItem) bool { return item.Name == test.name })
		if index < 0 {
			t.Errorf("%s is not in the report", test.name)
		} else if got := reasonIDs(found.Projects[index]); got != test.want || !made.there(test.name) {
			t.Errorf("%s: %s, want %s (there: %v)", test.name, got, test.want, made.there(test.name))
		}
	}

	found, code = made.tidy(nil, true)
	if code != 0 || len(found.Done) != 4 {
		t.Fatalf("--fix: exit %d, done %+v", code, found.Done)
	}
	for _, test := range tests {
		if left := test.want != whyNoCheckout; made.there(test.name) != left {
			t.Errorf("%s left: %v, want %v", test.name, made.there(test.name), left)
		}
	}
	for _, name := range []string{homedir.Shared, ".trash", "cache", "link"} {
		if !made.there(name) {
			t.Errorf("%s was deleted", name)
		}
	}
	folder, err := trash.Folder()
	if err != nil {
		t.Fatal(err)
	}
	log, err := os.ReadFile(filepath.Join(folder, "deleted.jsonl"))
	if err != nil || strings.Count(string(log), "\n") != 4 || !strings.Contains(string(log), filepath.Join(made.home, "throwaway-mcp")) {
		t.Errorf("the deletion log: %v\n%s", err, log)
	}
}

func TestAProjectFolderInUseStays(t *testing.T) {
	made := newProjectHome(t)
	made.put("recent/telemetry/d", "x")
	made.put("recent/outputs/old", "x")
	made.settle()
	now := time.Now()
	if err := os.Chtimes(filepath.Join(made.home, "recent", "telemetry", "d"), now, now); err != nil {
		t.Fatal(err)
	}
	made.put("quiet/mcp-runs/locks/a.lock", "")
	lock := filepath.Join(made.home, "quiet", "mcp-runs", "locks", "a.lock")
	old := now.Add(-(testcache.KeepDays + 1) * 24 * time.Hour)
	for place := lock; place != made.home; place = filepath.Dir(place) {
		if err := os.Chtimes(place, old, old); err != nil {
			t.Fatal(err)
		}
	}
	verdicts := func(view processView) string {
		found, _ := made.tidy(view, false)
		var said []string
		for _, item := range found.Projects {
			said = append(said, item.Name+" "+reasonIDs(item))
		}
		return strings.Join(said, ", ")
	}
	held, err := flock.TryFile(lock)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(lock, old, old); err != nil {
		t.Fatal(err)
	}
	if got := verdicts(nil); got != "quiet "+whyLockHeld+", recent "+whyRecentlyUsed {
		t.Errorf("a held lock: %s", got)
	}
	held.Release()
	for want, view := range map[string]processView{
		whyInUse: func(context.Context, string) (seen, error) {
			return seen{complete: true, holders: []holder{{PID: 7, Name: "sh"}}}, nil
		},
		whyProcessPartial:  func(context.Context, string) (seen, error) { return seen{}, nil },
		whyProcessUnusable: func(context.Context, string) (seen, error) { return seen{}, errors.New("no table") },
		whyNoCheckout:      nil,
	} {
		if got := verdicts(view); got != "quiet "+want+", recent "+whyRecentlyUsed {
			t.Errorf("want %s: %s", want, got)
		}
	}
}

// A folder that something starts to use between the survey and its deletion stays.
func TestAProjectFolderIsJudgedAgainBeforeItGoes(t *testing.T) {
	made := newProjectHome(t)
	made.put("back/telemetry/d", "x")
	made.settle()
	revisitingProject = func(name string) { made.put(name+"/telemetry/new", "x") }
	t.Cleanup(func() { revisitingProject = func(string) {} })
	found, code := made.tidy(nil, true)
	if code != 1 || len(found.Done) != 1 || found.Done[0].ID != didKeepProject || !made.there("back") {
		t.Fatalf("exit %d, %+v", code, found.Done)
	}
}

func TestProjectFoldersAreNotDeletedWhereTheHomeCannotBeWritten(t *testing.T) {
	made := newProjectHome(t)
	made.put("stray/telemetry/d", "x")
	made.settle()
	if err := os.Chmod(made.home, 0o500); err != nil { // #nosec G302 -- a folder that cannot be written
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(made.home, 0o700) }) // #nosec G302 -- the test's own folder, removable again
	if probe, err := os.CreateTemp(made.home, "probe-*"); err == nil {
		_ = probe.Close()
		t.Skip("this account writes read-only folders")
	}
	var stdout, stderr bytes.Buffer
	code := (&tidier{workDir: made.base}).projects(context.Background(), request{projects: true, fix: true}, &stdout, &stderr)
	if code != 2 || !strings.Contains(stderr.String(), "outside the sandbox") || !made.there("stray") {
		t.Fatalf("exit %d: %s%s", code, stdout.String(), stderr.String())
	}
}

// Wherever JACKSTAY_CACHE puts the cache in the home, its folder is no project's; a home that is
// not there holds none.
func TestTheCacheFolderIsNoProject(t *testing.T) {
	made := newProjectHome(t)
	if names, err := projectNames(made.home); err != nil || len(names) != 0 {
		t.Fatalf("no home: %v %v", names, err)
	}
	for _, name := range []string{"cache", "elsewhere", "stray"} {
		made.put(name+"/telemetry/d", "x")
	}
	t.Setenv("JACKSTAY_CACHE", filepath.Join(made.home, "elsewhere", "deep"))
	if names, err := projectNames(made.home); err != nil || !slices.Equal(names, []string{"stray"}) {
		t.Fatalf("%v %v", names, err)
	}
}

func TestProjectsTakesNoFilterOfAClone(t *testing.T) {
	for _, args := range [][]string{{"--branch", "x"}, {"--worktree", "x"}, {"."}, {"--no-fetch"}, {"--no-github"}} {
		if _, err := parse(append([]string{"--projects"}, args...)); err == nil {
			t.Errorf("%v was accepted", args)
		}
	}
	if wanted, err := parse([]string{"--projects", "--fix", "--json"}); err != nil || !wanted.projects || !wanted.fix || !wanted.json {
		t.Errorf("%+v %v", wanted, err)
	}
}

// The project of the working folder keeps its folder without git's help; while its jackstay.json
// cannot be used every folder stays.
func TestTheCurrentProjectKeepsItsFolder(t *testing.T) {
	made := newProjectHome(t)
	made.put("demo/clones", filepath.Join(made.base, "before", ".git")+"\n")
	made.put("demo/telemetry/d", "x")
	made.put("stray/telemetry/d", "x")
	made.settle()
	settings := filepath.Join(made.base, "jackstay.json")
	for _, step := range []struct {
		text string
		left bool // whether stray stays
	}{{"{", true}, {`{"jackstay_schema":6,"project":"demo"}`, false}} {
		if err := os.WriteFile(settings, []byte(step.text), 0o600); err != nil {
			t.Fatal(err)
		}
		found, code := made.tidy(nil, true)
		if code != 0 || !made.there("demo") || made.there("stray") != step.left || reasonIDs(found.Projects[0]) != whyCurrentProject {
			t.Fatalf("%s: exit %d, %+v", step.text, code, found)
		}
	}
}

// The text report says what each folder holds, kept or not.
func TestTheProjectsReportSaysWhatEachFolderHolds(t *testing.T) {
	made := newProjectHome(t)
	made.put("kept/receipts/k.json", "{}")
	made.put("kept/telemetry/d", "x")
	made.put("stray/telemetry/d", "x")
	made.settle()
	var stdout, stderr bytes.Buffer
	view := func(context.Context, string) (seen, error) { return seen{complete: true}, nil }
	code := (&tidier{processes: view, workDir: made.base}).projects(context.Background(), request{projects: true}, &stdout, &stderr)
	for _, want := range []string{
		"keep   project kept: it holds receipts, which `--fix` never deletes (if the project is gone, `jst trash " + filepath.Join(made.home, "kept") + "` does)\n",
		"\n       holds receipts (files: 1), telemetry (files: 1), 1 KB\n",
		"REMOVE project stray: no checkout it names is there",
		"\n       deletes " + filepath.Join(made.home, "stray") + ": telemetry (files: 1), 1 KB\n",
		"\nproject folders no checkout uses: 1; `jst tidy --projects --fix` deletes them.\n",
	} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("no %q in:\n%s", want, stdout.String())
		}
	}
	if code != 1 || stderr.Len() != 0 {
		t.Errorf("exit %d: %s", code, stderr.String())
	}
}
