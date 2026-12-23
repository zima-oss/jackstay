//go:build integration

package doctor

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/zima-oss/jackstay/internal/clonestate"
	"github.com/zima-oss/jackstay/internal/homedir"
	"github.com/zima-oss/jackstay/internal/sandbox"
	"github.com/zima-oss/jackstay/internal/testrepo"
)

const sandboxOn = `{"sandbox": {"enabled": true}}`

// setupPlace is a project's repository with an account file of the test's own, in which the sandbox is on.
type setupPlace struct {
	*testrepo.Repo
	account, local, exclude string
}

func newSetupPlace(t *testing.T) *setupPlace {
	t.Helper()
	// The developer's own ignore file (git's, below the home) often lists the local settings.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	repo := testrepo.New(t, map[string]string{"jackstay.json": `{"jackstay_schema": 5, "project": "demo"}`, "deep/er/x": ""})
	place := &setupPlace{Repo: repo, account: filepath.Join(filepath.Dir(repo.Root), "account", "settings.json"),
		local: filepath.Join(repo.Root, ".claude", "settings.local.json"), exclude: filepath.Join(repo.Root, ".git", "info", "exclude")}
	write(t, place.account, sandboxOn)
	saved := sandbox.AccountSettings
	t.Cleanup(func() { sandbox.AccountSettings = saved })
	sandbox.AccountSettings = func() string { return place.account }
	return place
}

// setup runs `jst setup ARGS` in dir.
func (place *setupPlace) setup(dir string, args ...string) (code int, stdout, stderr string) {
	place.T.Helper()
	place.T.Chdir(dir)
	var out, diagnostics bytes.Buffer
	code = RunSetup(append(args, "--prefix", place.Home), strings.NewReader(""), &out, &diagnostics)
	return code, out.String(), diagnostics.String()
}

func (place *setupPlace) apply(dir string) (code int, stdout, stderr string) {
	place.T.Helper()
	return place.setup(dir, "--yes", "--select", "sandbox")
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// allowed are the entries of sandbox.filesystem.allowWrite in a settings file.
func allowed(t *testing.T, path string) string {
	t.Helper()
	var settings struct {
		Sandbox struct {
			Filesystem struct {
				AllowWrite []string `json:"allowWrite"`
			} `json:"filesystem"`
		} `json:"sandbox"`
	}
	if err := json.Unmarshal([]byte(readFile(t, path)), &settings); err != nil {
		t.Fatal(err)
	}
	return strings.Join(settings.Sandbox.Filesystem.AllowWrite, "\n")
}

// From the main checkout, a linked worktree or a subdirectory of either, setup writes the same local
// file of the main checkout, leaves the account's as it was and the checkout clean, and a second
// apply changes nothing.
func TestTheSandboxRepairWritesTheMainCheckoutsLocalFile(t *testing.T) {
	for _, from := range []string{".", "deep/er", "../linked", "../linked/deep/er"} {
		t.Run(from, func(t *testing.T) {
			place := newSetupPlace(t)
			linked := filepath.Join(filepath.Dir(place.Root), "linked")
			place.Git("worktree", "add", "-q", "-b", "side", linked)
			dir := filepath.Join(place.Root, from)
			if code, stdout, stderr := place.apply(dir); code != 0 || !strings.Contains(stdout, "updated "+place.local) ||
				!strings.Contains(stdout, "added /.claude/settings.local.json to "+place.exclude) {
				t.Fatalf("exit %d: %s%s", code, stdout, stderr)
			}
			folder := filepath.Join(place.Root, ".git", "jackstay")
			entries := allowed(t, place.local)
			if !strings.Contains(entries, filepath.Join(place.Home, "demo", "ids")) || !strings.HasSuffix(entries, folder) {
				t.Fatalf("allowWrite:\n%s", entries)
			}
			for _, entry := range strings.Split(entries, "\n") {
				if _, err := os.Stat(homedir.Expand(entry)); err != nil {
					t.Errorf("grant not made: %v", err)
				}
			}
			if _, err := os.Stat(filepath.Join(place.Home, "demo", "receipts")); err == nil {
				t.Error("setup made an evidence folder")
			}
			if known := clonestate.Known(place.Home, "demo"); len(known) != 1 || known[0] != filepath.Join(place.Root, ".git") {
				t.Errorf("known clones %v", known)
			}
			if readFile(t, place.account) != sandboxOn {
				t.Error("the account's file was changed")
			}
			if _, err := os.Lstat(filepath.Join(linked, ".claude")); err == nil {
				t.Error("the linked worktree got settings")
			}
			if status := place.Git("status", "--porcelain"); status != "" {
				t.Errorf("the checkout is not clean: %s", status)
			}
			if report := Diagnose(RealInputs(place.Home)); strings.Contains(kinds(report.Problems), "sandbox") {
				t.Errorf("problems after setup: %+v", report.Problems)
			}
			before, excluded := readFile(t, place.local), readFile(t, place.exclude)
			if code, stdout, stderr := place.apply(place.Root); code != 0 || strings.Contains(stdout, "updated") {
				t.Errorf("again: exit %d: %s%s", code, stdout, stderr)
			}
			if readFile(t, place.local) != before || readFile(t, place.exclude) != excluded {
				t.Error("a second apply changed a file")
			}
		})
	}
}

// A sandbox turned on only in the local file is noticed; its other keys stay, and the copy of what was
// there goes into .git/info, so git lists nothing.
func TestTheSandboxRepairKeepsAPresentLocalFile(t *testing.T) {
	place := newSetupPlace(t)
	write(t, place.account, `{"model": "x"}`)
	original := `{"permissions": {"allow": ["Bash(ls:*)"]}, "sandbox": {"enabled": true, "filesystem": {"allowWrite": ["` + place.Home + `"]}}}`
	write(t, place.local, original)
	code, stdout, stderr := place.apply(place.Root)
	if code != 0 || strings.Contains(stdout, "Bash(ls:*)") {
		t.Fatalf("exit %d: %s%s", code, stdout, stderr)
	}
	text := readFile(t, place.local)
	if !strings.Contains(text, "Bash(ls:*)") || strings.Index(text, "permissions") > strings.Index(text, `"enabled": true`) ||
		strings.Contains("\n"+allowed(t, place.local)+"\n", "\n"+place.Home+"\n") {
		t.Fatalf("%s", text)
	}
	backups, err := filepath.Glob(filepath.Join(place.Root, ".git", "info", "settings.local.json.jackstay-backup-*"))
	if err != nil || len(backups) != 1 || readFile(t, backups[0]) != original || !strings.Contains(stdout, backups[0]) {
		t.Fatalf("backups %v %v\n%s", backups, err, stdout)
	}
	if status := place.Git("status", "--porcelain"); status != "" {
		t.Fatalf("the checkout is not clean: %s", status)
	}
}

// Where git ignores the local file already, info/exclude stays as it is; a line without its newline is
// kept whole.
func TestTheSandboxRepairExcludesOnlyWhatGitWouldList(t *testing.T) {
	place := newSetupPlace(t)
	write(t, place.exclude, "own")
	if _, stdout, _ := place.setup(place.Root, "--plan"); !strings.Contains(stdout, "add /.claude/settings.local.json to "+place.exclude) {
		t.Fatalf("the plan does not name the exclude file:\n%s", stdout)
	}
	if code, _, stderr := place.apply(place.Root); code != 0 || readFile(t, place.exclude) != "own\n/.claude/settings.local.json\n" {
		t.Fatalf("exit %d: %s; exclude %q", code, stderr, readFile(t, place.exclude))
	}
	ignored := newSetupPlace(t)
	ignored.Commit("ignore", map[string]string{".gitignore": ".claude/settings.local.json\n"})
	before := readFile(t, ignored.exclude)
	if code, stdout, stderr := ignored.apply(ignored.Root); code != 0 || readFile(t, ignored.exclude) != before || strings.Contains(stdout, "info/exclude") {
		t.Fatalf("exit %d: %s%s", code, stdout, stderr)
	}
}

func TestTheSandboxRepairRefusesAFileItMustNotWrite(t *testing.T) {
	for _, tc := range []struct {
		name string
		make func(place *setupPlace)
		says string
	}{
		{"tracked", func(place *setupPlace) {
			place.Commit("tracked", map[string]string{".claude/settings.local.json": "{}"})
		}, "git tracks .claude/settings.local.json"},
		{"a link", func(place *setupPlace) {
			write(place.T, filepath.Join(place.Home, "elsewhere.json"), "{}")
			_ = os.MkdirAll(filepath.Dir(place.local), 0o750)
			if err := os.Symlink(filepath.Join(place.Home, "elsewhere.json"), place.local); err != nil {
				place.T.Fatal(err)
			}
		}, "is a symbolic link"},
		{"a linked folder", func(place *setupPlace) {
			if err := os.Symlink(place.Home, filepath.Dir(place.local)); err != nil {
				place.T.Fatal(err)
			}
		}, "is a symbolic link"},
		{"malformed", func(place *setupPlace) { write(place.T, place.local, "{") }, "not a single JSON object"},
		{"denied by the account", func(place *setupPlace) {
			write(place.T, place.account, `{"sandbox": {"enabled": true, "filesystem": {"denyWrite": ["`+place.Home+`/.all/**"]}}}`)
		}, "the denyWrite entry"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			place := newSetupPlace(t)
			tc.make(place)
			account, exclude := readFile(t, place.account), readFile(t, place.exclude)
			before, _ := os.ReadFile(place.local)
			if code, stdout, stderr := place.apply(place.Root); code != 1 || !strings.Contains(stderr, tc.says) {
				t.Fatalf("exit %d: %s%s", code, stdout, stderr)
			}
			if after, _ := os.ReadFile(place.local); !bytes.Equal(after, before) || readFile(t, place.account) != account || readFile(t, place.exclude) != exclude {
				t.Fatal("a refused repair changed a file")
			}
		})
	}
}

// A file that changed after the plan was made is left as it is.
func TestTheSandboxRepairSeesAConcurrentEdit(t *testing.T) {
	place := newSetupPlace(t)
	for _, original := range []string{"", `{"model": "x"}`} {
		if original != "" {
			write(t, place.local, original)
		}
		plan := planSetup(Diagnose(RealInputs(place.Home)), t.TempDir(), "/bin/zsh")
		write(t, place.local, `{"mine": 1}`)
		var stdout, stderr bytes.Buffer
		if code := executeSetup(plan, true, map[string]bool{"sandbox": true}, strings.NewReader(""), &stdout, &stderr); code != 1 ||
			!strings.Contains(stderr.String(), "changed while planning") || readFile(t, place.local) != `{"mine": 1}` {
			t.Fatalf("%q: exit %d: %s", original, code, stderr.String())
		}
	}
}

// Two projects each get their own folders, and doctor in one asks nothing of the other.
func TestTwoProjectsKeepTheirOwnGrants(t *testing.T) {
	place := newSetupPlace(t)
	other := filepath.Join(filepath.Dir(place.Root), "other")
	place.Git("init", "-q", "-b", "main", other)
	write(t, filepath.Join(other, "jackstay.json"), `{"jackstay_schema": 5, "project": "second"}`)
	for _, dir := range []string{place.Root, other} {
		if code, _, stderr := place.apply(dir); code != 0 {
			t.Fatalf("%s: exit %d: %s", dir, code, stderr)
		}
	}
	first, second := allowed(t, place.local), allowed(t, filepath.Join(other, ".claude", "settings.local.json"))
	if strings.Contains(first, "second") || strings.Contains(first, other) || strings.Contains(second, "demo") || strings.Contains(second, place.Root) {
		t.Fatalf("first:\n%s\nsecond:\n%s", first, second)
	}
}

// Outside a project the sandbox checks of a project are silent, and setup says to run it in one; with
// the sandbox off and nothing selected it says nothing of it.
func TestSetupOutsideAProject(t *testing.T) {
	place := newSetupPlace(t)
	outside := t.TempDir()
	t.Chdir(outside)
	if report := Diagnose(RealInputs(place.Home)); strings.Contains(kinds(report.Problems), "sandbox") {
		t.Fatalf("problems outside a project: %+v", report.Problems)
	}
	if code, _, stderr := place.apply(outside); code != 1 || !strings.Contains(stderr, "run `jst setup` in an adopted project") {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if code, stdout, _ := place.setup(outside, "--plan"); code != 0 || !strings.Contains(stdout, "run `jst setup` in an adopted project") {
		t.Fatalf("exit %d: %s", code, stdout)
	}
	write(t, place.account, `{}`)
	if _, stdout, _ := place.setup(outside, "--plan"); strings.Contains(stdout, "sandbox [") {
		t.Fatalf("sandbox off: %s", stdout)
	}
	if readFile(t, place.account) != `{}` {
		t.Fatal("the account's file was changed")
	}
}

// Entries an earlier setup left in the account's file are a note, never a problem, and stay.
func TestDoctorNotesWhatIsLeftInTheAccountsFile(t *testing.T) {
	place := newSetupPlace(t)
	left := `{"sandbox": {"enabled": true, "filesystem": {"allowWrite": ["` + place.Home + `/.all/telemetry", "/x/.git/jackstay", "/mine"]}}}`
	write(t, place.account, left)
	if code, _, stderr := place.apply(place.Root); code != 0 || readFile(t, place.account) != left {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	report := Diagnose(RealInputs(place.Home))
	if strings.Contains(kinds(report.Problems), "sandbox") || !strings.Contains(kinds(report.Notes), "sandbox-account-entries") {
		t.Fatalf("problems %+v notes %+v", report.Problems, report.Notes)
	}
	for _, note := range report.Notes {
		if note.Kind == "sandbox-account-entries" && (!strings.Contains(note.Text, "has 2 entries") || !strings.Contains(note.Text, "upgrading.md")) {
			t.Errorf("note %s", note.Text)
		}
	}
}

// A setup preview, and a repair other than the sandbox's, write nothing for the clone.
func TestSetupPreviewsWriteNothing(t *testing.T) {
	place := newSetupPlace(t)
	folder := clonestate.Folder(filepath.Join(place.Root, ".git"))
	list := clonestate.ListPath(place.Home, homedir.MarkerName("demo"))
	exclude := readFile(t, place.exclude)
	for _, args := range [][]string{{"--plan"}, {"--json"}, {"--yes", "--select", "path"}} {
		_, stdout, stderr := place.setup(place.Root, args...)
		if !strings.Contains(stdout, place.local) {
			t.Fatalf("%v: the plan does not name the local file:\n%s", args, stdout)
		}
		for _, path := range []string{folder, list, place.local} {
			if _, err := os.Lstat(path); err == nil {
				t.Fatalf("%v wrote %s\n%s%s", args, path, stdout, stderr)
			}
		}
		if readFile(t, place.exclude) != exclude {
			t.Fatalf("%v wrote the exclude file", args)
		}
	}
}

// An invalid JACKSTAY_HOME is reported, and no sandbox repair is planned: neither command hangs.
func TestAnInvalidHomeIsReported(t *testing.T) {
	place := newSetupPlace(t)
	t.Setenv("JACKSTAY_HOME", "relative")
	ended := make(chan string, 1)
	go func() {
		report := Diagnose(RealInputs(place.Home))
		var stdout, stderr bytes.Buffer
		code := RunSetup([]string{"--yes", "--select", "sandbox", "--prefix", place.Home}, strings.NewReader(""), &stdout, &stderr)
		ended <- fmt.Sprintf("%s|%s|%d|%s", kinds(report.Problems), kinds(report.Notes), code, stderr.String())
	}()
	select {
	case said := <-ended:
		if strings.Contains(said, "sandbox-blocks") || !strings.Contains(said, "lock-unwritable") || !strings.Contains(said, "|sandbox-unchecked|1|") ||
			!strings.Contains(said, "set JACKSTAY_HOME to an absolute folder") {
			t.Fatal(said)
		}
	case <-time.After(time.Minute):
		t.Fatal("doctor or setup did not end")
	}
	if _, err := os.Lstat(place.local); err == nil {
		t.Fatal("setup wrote the local settings")
	}
}

// A jackstay.json above the top of the checkout is another project's: a checkout nested in a project
// gets none of its grants. A project that is a subfolder of its repository gets its own.
func TestTheSandboxProjectIsTheCheckouts(t *testing.T) {
	place := newSetupPlace(t)
	nested := filepath.Join(place.Root, "vendor", "nested")
	place.Git("init", "-q", "-b", "main", nested)
	if code, _, stderr := place.apply(nested); code != 1 || !strings.Contains(stderr, "run `jst setup` in an adopted project") {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	for _, path := range []string{filepath.Join(nested, ".claude"), filepath.Join(nested, ".git", "jackstay"), place.local} {
		if _, err := os.Lstat(path); err == nil {
			t.Errorf("setup wrote %s", path)
		}
	}
	whole := filepath.Join(filepath.Dir(place.Root), "whole")
	place.Git("init", "-q", "-b", "main", whole)
	write(t, filepath.Join(whole, "services", "one", "jackstay.json"), `{"jackstay_schema": 5, "project": "one"}`)
	if code, _, stderr := place.apply(filepath.Join(whole, "services", "one")); code != 0 {
		t.Fatalf("a subfolder's project: exit %d: %s", code, stderr)
	}
	if entries := allowed(t, filepath.Join(whole, ".claude", "settings.local.json")); !strings.Contains(entries, filepath.Join(place.Home, "one", "ids")) {
		t.Fatalf("allowWrite:\n%s", entries)
	}
}

// The new settings are staged in the clone's git folder: stopped before the rename, setup leaves
// nothing git lists.
func TestTheNewSettingsAreStagedWhereGitDoesNotLook(t *testing.T) {
	place := newSetupPlace(t)
	saved := rename
	t.Cleanup(func() { rename = saved })
	staged := false
	rename = func(from, to string) error {
		if to == place.local {
			staged = true
			if filepath.Dir(from) != filepath.Dir(place.exclude) {
				t.Errorf("staged at %s", from)
			}
			if status := place.Git("status", "--porcelain"); status != "" {
				t.Errorf("git lists %s", status)
			}
		}
		return saved(from, to)
	}
	if code, _, stderr := place.apply(place.Root); code != 0 || !staged {
		t.Fatalf("exit %d, staged %v: %s", code, staged, stderr)
	}
	again := newSetupPlace(t)
	rename = func(from, to string) error {
		if to == again.local {
			return &os.LinkError{Op: "rename", Old: from, New: to, Err: syscall.EXDEV}
		}
		return saved(from, to)
	}
	code, _, stderr := again.apply(again.Root)
	if code != 1 || !strings.Contains(stderr, "another file system") || !strings.Contains(stderr, again.local) {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if _, err := os.Lstat(again.local); err == nil {
		t.Fatal("a refused repair wrote the settings")
	}
}

// A rule that wins over info/exclude leaves the file in git's sight: setup names it and
// writes no settings, also when its line was there before. The line stays.
func TestTheSandboxRepairRefusesAFileGitWouldStillList(t *testing.T) {
	for _, exclude := range []string{"own\n", "own\n/.claude/settings.local.json\n"} {
		place := newSetupPlace(t)
		place.Commit("negation", map[string]string{".gitignore": ".claude/*\n!.claude/*.json\n"})
		write(t, place.exclude, exclude)
		code, _, stderr := place.apply(place.Root)
		if code != 1 || !strings.Contains(stderr, ".gitignore:2:!.claude/*.json") {
			t.Errorf("%q: exit %d: %s", exclude, code, stderr)
		}
		if _, err := os.Lstat(place.local); err == nil || readFile(t, place.exclude) != "own\n/.claude/settings.local.json\n" {
			t.Errorf("%q: settings written, or exclude %q", exclude, readFile(t, place.exclude))
		}
	}
}

// Two setups at once: the first adds the exclude line, the second relies on it and writes the
// settings, and the first then fails. The line stays, or git would list the second's settings.
func TestAFailedSandboxRepairLeavesTheExcludeLine(t *testing.T) {
	place := newSetupPlace(t)
	saved := rename
	t.Cleanup(func() { rename = saved })
	rename = func(from, to string) error {
		err := saved(from, to)
		if to == place.exclude {
			rename = saved
			if code, _, stderr := place.apply(place.Root); code != 0 {
				t.Errorf("the second setup: exit %d: %s", code, stderr)
			}
		}
		return err
	}
	if code, _, stderr := place.apply(place.Root); code != 1 || !strings.Contains(stderr, "file changed while planning") {
		t.Fatalf("the first setup: exit %d: %s", code, stderr)
	}
	if status := place.Git("status", "--porcelain"); status != "" || readFile(t, place.local) == "" {
		t.Fatalf("git lists %s", status)
	}
}

// A plan made while git ignored the file has no exclude edit: the apply asks git all the same.
func TestTheSandboxRepairAsksGitWhenItWrites(t *testing.T) {
	place := newSetupPlace(t)
	write(t, place.exclude, "/.claude/settings.local.json\n")
	t.Chdir(place.Root)
	items := planSetup(Diagnose(RealInputs(place.Home)), place.Home, "/bin/zsh").Items
	index := slices.IndexFunc(items, func(item SetupItem) bool { return item.edit.path == place.local })
	if index < 0 || items[index].exclude != nil {
		t.Fatalf("items %+v", items)
	}
	write(t, place.exclude, "")
	if _, err := applySandbox(items[index]); err == nil || !strings.Contains(err.Error(), "git would still list") {
		t.Fatalf("apply: %v", err)
	}
	if _, err := os.Lstat(place.local); err == nil {
		t.Fatal("the settings were written")
	}
}

// In a clone with no main checkout there is no local file to write: doctor notes it while the
// sandbox is on.
func TestDoctorNotesACloneWithNoMainCheckout(t *testing.T) {
	place := newSetupPlace(t)
	base := filepath.Dir(place.Root)
	bare, tree := filepath.Join(base, "bare.git"), filepath.Join(base, "tree")
	place.Git("clone", "-q", "--bare", place.Root, bare)
	place.GitIn(bare, "worktree", "add", "-q", tree, "main")
	t.Chdir(tree)
	if report := Diagnose(RealInputs(place.Home)); strings.Contains(kinds(report.Problems), "sandbox") || !strings.Contains(kinds(report.Notes), "sandbox-no-main-checkout") {
		t.Fatalf("problems %+v notes %+v", report.Problems, report.Notes)
	}
	write(t, place.account, `{}`)
	if report := Diagnose(RealInputs(place.Home)); strings.Contains(kinds(report.Notes), "sandbox-no-main-checkout") {
		t.Fatalf("sandbox off: %+v", report.Notes)
	}
}
