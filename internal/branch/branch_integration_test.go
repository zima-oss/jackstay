//go:build integration

package branch

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zima-oss/jackstay/internal/cardbinding"
	"github.com/zima-oss/jackstay/internal/cli"
	"github.com/zima-oss/jackstay/internal/clonestate"
	"github.com/zima-oss/jackstay/internal/flock"
	"github.com/zima-oss/jackstay/internal/homedir"
	"github.com/zima-oss/jackstay/internal/sandbox"
	_ "github.com/zima-oss/jackstay/internal/tidy" // jst tidy, which waits for a start's lock of a name
	"github.com/zima-oss/jackstay/internal/tidy/tidytest"
)

// fixture is a working clone (remote named remoteName) of a bare repository, and another clone
// (remote `origin`) that moves the remote's main.
type fixture struct {
	t                       *testing.T
	base, bare, root, other string
	remoteName              string
}

func clearEnv(t *testing.T, home string) {
	t.Helper()
	for _, pair := range os.Environ() {
		if name, _, _ := strings.Cut(pair, "="); strings.HasPrefix(name, "JACKSTAY_") || strings.HasPrefix(name, "GIT_") {
			t.Setenv(name, "")
			_ = os.Unsetenv(name)
		}
	}
	// git as jackstay runs it gets no GIT_* variable: the identity and settings come from a HOME of the
	// test's own, never the developer's.
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	// `jst start` adds the clone to the known clones of the jackstay home: the test's own.
	t.Setenv("JACKSTAY_HOME", filepath.Join(home, ".jackstay"))
	saved := sandbox.AccountSettings
	t.Cleanup(func() { sandbox.AccountSettings = saved })
	sandbox.AccountSettings = func() string { return filepath.Join(home, ".claude", "settings.json") }
	config := "[user]\n\tname = t\n\temail = t@example.invalid\n[init]\n\tdefaultBranch = main\n" +
		"[commit]\n\tgpgsign = false\n[advice]\n\tdetachedHead = false\n"
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
}

func newFixture(t *testing.T, remoteName string) *fixture {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(base, "home")
	if err := os.MkdirAll(home, 0o750); err != nil {
		t.Fatal(err)
	}
	clearEnv(t, home)
	fix := &fixture{t: t, base: base, bare: filepath.Join(base, "remote.git"), root: filepath.Join(base, "work"),
		other: filepath.Join(base, "other"), remoteName: remoteName}
	fix.git(base, "init", "-q", "--bare", "-b", "main", fix.bare)
	fix.git(base, "init", "-q", "-b", "main", fix.root)
	fix.git(fix.root, "remote", "add", remoteName, fix.bare)
	fix.write(fix.root, "a.txt", "one\n")
	fix.git(fix.root, "add", ".")
	fix.git(fix.root, "commit", "-qm", "first")
	fix.git(fix.root, "push", "-q", "-u", remoteName, "main")
	fix.git(base, "clone", "-q", fix.bare, fix.other)
	t.Chdir(fix.root)
	return fix
}

// git runs git in dir with fixed dates; a failure fails the test.
func (fix *fixture) git(dir string, args ...string) string {
	fix.t.Helper()
	out, err := fix.gitMay(dir, args...)
	if err != nil {
		fix.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return out
}

func (fix *fixture) gitMay(dir string, args ...string) (string, error) {
	command := exec.Command("git", append([]string{"-C", dir}, args...)...)
	command.Env = append(os.Environ(), "GIT_AUTHOR_DATE=2026-01-01T00:00:00Z", "GIT_COMMITTER_DATE=2026-01-01T00:00:00Z")
	out, err := command.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func (fix *fixture) write(dir, name, text string) {
	fix.t.Helper()
	place := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(place), 0o750); err != nil {
		fix.t.Fatal(err)
	}
	if err := os.WriteFile(place, []byte(text), 0o600); err != nil {
		fix.t.Fatal(err)
	}
}

func (fix *fixture) read(name string) string {
	fix.t.Helper()
	data, err := os.ReadFile(filepath.Join(fix.root, name))
	if err != nil {
		fix.t.Fatal(err)
	}
	return string(data)
}

func (fix *fixture) exclude(pattern string) {
	fix.t.Helper()
	file, err := os.OpenFile(filepath.Join(fix.root, ".git", "info", "exclude"), os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		fix.t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.WriteString(pattern + "\n"); err != nil {
		fix.t.Fatal(err)
	}
}

// advanceMain commits a file in the other clone and pushes main.
func (fix *fixture) advanceMain(name, text string) {
	fix.t.Helper()
	fix.write(fix.other, name, text)
	fix.git(fix.other, "add", ".")
	fix.git(fix.other, "commit", "-qm", "elsewhere "+name)
	fix.git(fix.other, "push", "-q", "origin", "main")
}

// commitHere commits files on the current branch of the working clone.
func (fix *fixture) commitHere(message string, files map[string]string) {
	fix.t.Helper()
	for name, text := range files {
		fix.write(fix.root, name, text)
	}
	fix.git(fix.root, "add", ".")
	fix.git(fix.root, "commit", "-qm", message)
}

// outcome is a command's exit status and output.
type outcome struct {
	code           int
	stdout, stderr string
}

func (fix *fixture) sync(args ...string) outcome {
	var stdout, stderr bytes.Buffer
	code := runSync(append(args, fix.root), nil, &stdout, &stderr)
	return outcome{code: code, stdout: stdout.String(), stderr: stderr.String()}
}

func (fix *fixture) start(args ...string) outcome {
	var stdout, stderr bytes.Buffer
	code := runStart(args, nil, &stdout, &stderr)
	return outcome{code: code, stdout: stdout.String(), stderr: stderr.String()}
}

func (got outcome) want(t *testing.T, code int, says ...string) {
	t.Helper()
	if got.code != code {
		t.Fatalf("exit %d, want %d\nstdout: %s\nstderr: %s", got.code, code, got.stdout, got.stderr)
	}
	for _, words := range says {
		if !strings.Contains(got.stdout+got.stderr, words) {
			t.Fatalf("%q not said\nstdout: %s\nstderr: %s", words, got.stdout, got.stderr)
		}
	}
}

func (fix *fixture) exists(name string) bool {
	_, err := os.Lstat(filepath.Join(fix.root, name))
	return err == nil
}

func TestSyncFastForwardsMain(t *testing.T) {
	fix := newFixture(t, "origin")
	fix.advanceMain("b.txt", "from elsewhere\n")
	fix.sync().want(t, 0, "fast-forwarded")
	if !fix.exists("b.txt") {
		t.Fatal("b.txt not brought in")
	}
}

func TestSyncMergesTheDefaultBranchAndPushes(t *testing.T) {
	fix := newFixture(t, "origin")
	fix.git(fix.root, "checkout", "-q", "-b", "feature")
	fix.commitHere("mine", map[string]string{"c.txt": "mine\n"})
	fix.advanceMain("b.txt", "from elsewhere\n")
	fix.sync("--push").want(t, 0, "merged refs/remotes/origin/main into feature")
	if !fix.exists("b.txt") {
		t.Fatal("b.txt not merged")
	}
	if fix.git(fix.bare, "rev-parse", "feature") != fix.git(fix.root, "rev-parse", "HEAD") {
		t.Fatal("feature not pushed")
	}
	if got := fix.git(fix.root, "config", "--get", "branch.feature.merge"); got != "refs/heads/feature" {
		t.Fatalf("upstream %q, want refs/heads/feature", got)
	}
	fix.sync().want(t, 0, "already has every commit")
}

func TestSyncConflictStopsWithTheFilesNamedAndTheMergeLeft(t *testing.T) {
	fix := newFixture(t, "origin")
	fix.git(fix.root, "checkout", "-q", "-b", "feature")
	fix.commitHere("mine", map[string]string{"a.txt": "mine\n"})
	fix.advanceMain("a.txt", "theirs\n")
	fix.sync().want(t, 1, `"a.txt"`, "git merge --abort")
	if !fix.exists(".git/MERGE_HEAD") {
		t.Fatal("the merge was not left in place")
	}
	fix.sync("--no-fetch").want(t, 2, "already under way")
}

func TestSyncRefusesUncommittedWorkAndADetachedHead(t *testing.T) {
	fix := newFixture(t, "origin")
	fix.write(fix.root, "loose.txt", "x\n")
	fix.sync().want(t, 2, "uncommitted or untracked", "loose.txt")
	if err := os.Remove(filepath.Join(fix.root, "loose.txt")); err != nil {
		t.Fatal(err)
	}
	fix.write(fix.root, "a.txt", "edited\n")
	fix.sync().want(t, 2, "a.txt")
	fix.git(fix.root, "checkout", "-q", "--", "a.txt")
	fix.git(fix.root, "checkout", "-q", "--detach")
	fix.sync().want(t, 2, "detached")
}

func TestSyncRefusesRebaseAndChangesNothing(t *testing.T) {
	fix := newFixture(t, "origin")
	fix.git(fix.root, "checkout", "-q", "-b", "feature")
	fix.commitHere("mine", map[string]string{"c.txt": "mine\n"})
	fix.advanceMain("b.txt", "x\n")
	before := fix.git(fix.root, "rev-parse", "HEAD")
	fix.sync("--rebase").want(t, 2, "merges only; rebase with git yourself")
	if fix.git(fix.root, "rev-parse", "HEAD") != before {
		t.Fatal("HEAD moved")
	}
	if _, err := fix.gitMay(fix.root, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/main~1"); err == nil {
		t.Fatal("--rebase fetched before refusing")
	}
}

func TestSyncAnIgnoredFileTheDefaultBranchNowTracks(t *testing.T) {
	for _, mode := range []string{"merge", "fast-forward"} {
		t.Run(mode, func(t *testing.T) {
			fix := newFixture(t, "origin")
			fix.commitHere("ignore .env", map[string]string{".gitignore": ".env\n"})
			fix.git(fix.root, "push", "-q", "origin", "main")
			fix.git(fix.other, "pull", "-q", "origin", "main")
			if mode == "merge" {
				fix.git(fix.root, "checkout", "-q", "-b", "feature")
				fix.commitHere("mine", map[string]string{"c.txt": "mine\n"})
			}
			fix.write(fix.root, ".env", "TOKEN=mine\n")
			fix.write(fix.other, ".env", "TOKEN=theirs\n")
			fix.git(fix.other, "add", "-f", ".env")
			fix.git(fix.other, "commit", "-qm", "track .env")
			fix.git(fix.other, "push", "-q", "origin", "main")
			fix.sync().want(t, 1, `".env"`, "written over")
			if got := fix.read(".env"); got != "TOKEN=mine\n" {
				t.Fatalf(".env is %q", got)
			}
		})
	}
}

func TestSyncATrackedFileRenamedOntoAnIgnoredOne(t *testing.T) {
	fix := newFixture(t, "origin")
	fix.commitHere("two files", map[string]string{".gitignore": "local.cfg\n", "shared.cfg": "shared\n"})
	fix.git(fix.root, "push", "-q", "origin", "main")
	fix.git(fix.other, "pull", "-q", "origin", "main")
	fix.git(fix.root, "checkout", "-q", "-b", "feature")
	fix.write(fix.root, "local.cfg", "mine\n")
	fix.git(fix.other, "mv", "shared.cfg", "local.cfg")
	fix.git(fix.other, "add", "-f", "local.cfg")
	fix.git(fix.other, "commit", "-qm", "rename onto the ignored name")
	fix.git(fix.other, "push", "-q", "origin", "main")
	fix.sync().want(t, 1, "local.cfg")
	if got := fix.read("local.cfg"); got != "mine\n" {
		t.Fatalf("local.cfg is %q", got)
	}
}

func TestSyncPushSendsThisBranchOnly(t *testing.T) {
	fix := newFixture(t, "origin")
	fix.git(fix.root, "config", "push.default", "matching")
	fix.git(fix.root, "branch", "other-local")
	fix.git(fix.root, "push", "-q", "origin", "other-local")
	fix.git(fix.root, "checkout", "-q", "other-local")
	fix.commitHere("local only", map[string]string{"x.txt": "not to be pushed\n"})
	fix.git(fix.root, "checkout", "-q", "-b", "feature", "main")
	fix.sync("--push").want(t, 0, "pushed feature")
	fix.sync("--push").want(t, 0, "pushed feature") // with an upstream now
	if fix.git(fix.bare, "rev-parse", "other-local") == fix.git(fix.root, "rev-parse", "other-local") {
		t.Fatal("other-local was pushed")
	}
}

func TestSyncAMainThatMovedApartIs1(t *testing.T) {
	fix := newFixture(t, "origin")
	fix.commitHere("local", map[string]string{"local.txt": "on main here\n"})
	fix.advanceMain("b.txt", "x\n")
	fix.sync().want(t, 1, "moved apart")
}

func TestSyncPushNeverSendsABranchToAnotherName(t *testing.T) {
	fix := newFixture(t, "origin")
	fix.git(fix.root, "checkout", "-q", "-b", "feature", "--track", "origin/main")
	fix.commitHere("mine", map[string]string{"c.txt": "mine\n"})
	fix.advanceMain("b.txt", "x\n")
	before := fix.git(fix.bare, "rev-parse", "main")
	head := fix.git(fix.root, "rev-parse", "HEAD")
	fix.sync("--push").want(t, 2, "own name")
	if fix.git(fix.bare, "rev-parse", "main") != before {
		t.Fatal("main on the remote moved")
	}
	if fix.git(fix.root, "rev-parse", "HEAD") != head {
		t.Fatal("the refused request still merged")
	}
}

func TestSyncPushWithNoRemoteIsRefused(t *testing.T) {
	fix := newFixture(t, "origin")
	fix.git(fix.root, "remote", "remove", "origin")
	fix.git(fix.root, "checkout", "-q", "-b", "feature")
	fix.sync("--push").want(t, 2, "there is no remote")
}

func TestSyncAnIgnoredFileWhereTheDefaultBranchPutsAFolder(t *testing.T) {
	fix := newFixture(t, "origin")
	fix.git(fix.root, "checkout", "-q", "-b", "feature")
	fix.commitHere("ignore local", map[string]string{".gitignore": "local\n"})
	fix.write(fix.root, "local", "my notes\n")
	fix.advanceMain("local/x", "theirs\n")
	fix.sync().want(t, 1, "local/x")
	if got := fix.read("local"); got != "my notes\n" {
		t.Fatalf("local is %q", got)
	}
}

func TestSyncATrackedFileMainTurnsIntoAFolderIsMerged(t *testing.T) {
	fix := newFixture(t, "origin")
	fix.advanceMain("local", "a file\n")
	fix.git(fix.root, "pull", "-q", "origin", "main")
	fix.git(fix.root, "checkout", "-q", "-b", "feature")
	fix.git(fix.other, "rm", "-q", "local")
	fix.advanceMain("local/x", "now a folder\n")
	fix.sync().want(t, 0)
	if got := fix.read("local/x"); got != "now a folder\n" {
		t.Fatalf("local/x is %q", got)
	}
}

func TestSyncATrackedFolderMainTurnsIntoAFile(t *testing.T) {
	for _, ignoredInside := range []bool{false, true} {
		t.Run(map[bool]string{false: "merged", true: "an ignored file inside stops it"}[ignoredInside], func(t *testing.T) {
			fix := newFixture(t, "origin")
			fix.advanceMain("local/x", "a folder\n")
			fix.git(fix.root, "pull", "-q", "origin", "main")
			fix.git(fix.root, "checkout", "-q", "-b", "feature")
			fix.git(fix.other, "rm", "-q", "-r", "local")
			fix.advanceMain("local", "now a file\n")
			if !ignoredInside {
				fix.sync().want(t, 0)
				if got := fix.read("local"); got != "now a file\n" {
					t.Fatalf("local is %q", got)
				}
				return
			}
			fix.exclude("local/.env")
			fix.write(fix.root, "local/.env", "PRIVATE\n")
			fix.sync().want(t, 1, "local/.env")
			if got := fix.read("local/.env"); got != "PRIVATE\n" {
				t.Fatalf("local/.env is %q", got)
			}
		})
	}
}

func TestSyncANameGitWouldQuoteIsFound(t *testing.T) {
	fix := newFixture(t, "origin")
	fix.git(fix.root, "checkout", "-q", "-b", "feature")
	name := "local\tnotes"
	fix.exclude("local?notes")
	fix.write(fix.root, name, "mine\n")
	fix.advanceMain(name, "theirs\n")
	fix.sync().want(t, 1, `"local\tnotes"`)
	if got := fix.read(name); got != "mine\n" {
		t.Fatalf("%q is %q", name, got)
	}
}

func TestSyncANameBeginningWithASpaceOrATabIsKeptInEveryMode(t *testing.T) {
	for _, name := range []string{" .env", "\t.env"} {
		for _, mode := range []string{"merge", "fast-forward"} {
			t.Run(mode+" "+strings.ReplaceAll(name, "\t", "tab"), func(t *testing.T) {
				fix := newFixture(t, "origin")
				if mode == "merge" {
					fix.git(fix.root, "checkout", "-q", "-b", "feature")
					fix.commitHere("mine", map[string]string{"c.txt": "mine\n"})
				}
				fix.exclude("?.env")
				fix.write(fix.root, name, "MINE\n")
				fix.advanceMain(name, "THEIRS\n")
				fix.sync().want(t, 1, "written over")
				if got := fix.read(name); got != "MINE\n" {
					t.Fatalf("%q is %q", name, got)
				}
			})
		}
	}
}

func TestSyncAFolderRenamedOnMainTakesANewFileOntoAnIgnoredOne(t *testing.T) {
	// main renames `a` to `b`; this branch adds `a/new`; the merge puts it at `b/new`, a path
	// neither end has, where an ignored file of this checkout is (git 2.54 writes over it, even
	// with --no-overwrite-ignore).
	fix := newFixture(t, "origin")
	fix.advanceMain("a/one", "1\n")
	fix.git(fix.root, "pull", "-q", "origin", "main")
	fix.git(fix.root, "checkout", "-q", "-b", "feature")
	fix.commitHere("a/new", map[string]string{"a/new": "mine\n"})
	fix.git(fix.other, "mv", "a", "b")
	fix.git(fix.other, "commit", "-qm", "rename a to b")
	fix.git(fix.other, "push", "-q", "origin", "main")
	fix.exclude("b/new")
	fix.write(fix.root, "b/new", "PRIVATE\n")
	fix.sync().want(t, 1, "b/new")
	if got := fix.read("b/new"); got != "PRIVATE\n" {
		t.Fatalf("b/new is %q", got)
	}
}

// moveBetweenCheckAndMerge makes move run where another worktree's fetch could land: after the
// check of ignored files, before the merge.
func moveBetweenCheckAndMerge(t *testing.T, move func()) {
	t.Helper()
	saved := afterCheck
	afterCheck = move
	t.Cleanup(func() { afterCheck = saved })
}

func TestSyncMergesTheCommitItCheckedWhenAFetchMovesTheRefMeanwhile(t *testing.T) {
	// A fetch elsewhere moves origin/main after the check, to
	// a commit that tracks the ignored .env. The merge brings in the commit checked, not the new
	// one, so .env is not written over.
	fix := newFixture(t, "origin")
	fix.commitHere("ignore .env", map[string]string{".gitignore": ".env\n"})
	fix.git(fix.root, "push", "-q", "origin", "main")
	fix.git(fix.other, "pull", "-q", "origin", "main")
	fix.git(fix.root, "checkout", "-q", "-b", "feature")
	fix.commitHere("mine", map[string]string{"c.txt": "mine\n"})
	fix.write(fix.root, ".env", "TOKEN=mine\n")
	fix.advanceMain("b.txt", "checked\n")
	checked := fix.git(fix.bare, "rev-parse", "main")
	moveBetweenCheckAndMerge(t, func() {
		fix.write(fix.other, ".env", "TOKEN=theirs\n")
		fix.git(fix.other, "add", "-f", ".env")
		fix.git(fix.other, "commit", "-qm", "track .env")
		fix.git(fix.other, "push", "-q", "origin", "main")
		fix.git(fix.root, "fetch", "-q", "origin")
	})
	fix.sync().want(t, 0, "merged refs/remotes/origin/main into feature (1 commits)")
	if got := fix.read(".env"); got != "TOKEN=mine\n" {
		t.Fatalf(".env is %q", got)
	}
	if got := fix.git(fix.root, "rev-parse", "HEAD^2"); got != checked {
		t.Fatalf("merged %s, want the commit checked %s", got, checked)
	}
	if got := fix.git(fix.root, "log", "-1", "--format=%s"); got != "Merge remote-tracking branch 'refs/remotes/origin/main' into feature" {
		t.Fatalf("message %q", got)
	}
}

func TestSyncStopsWhenHEADMovesBetweenCheckAndMerge(t *testing.T) {
	fix := newFixture(t, "origin")
	fix.git(fix.root, "checkout", "-q", "-b", "feature")
	fix.advanceMain("b.txt", "x\n")
	moveBetweenCheckAndMerge(t, func() { fix.commitHere("meanwhile", map[string]string{"d.txt": "d\n"}) })
	fix.sync().want(t, 1, "HEAD moved")
	if fix.exists("b.txt") {
		t.Fatal("merged although HEAD moved")
	}
}

func TestSyncAConflictedMergeStillChecksIgnoredFiles(t *testing.T) {
	// The merge has a conflict in a.txt and would also write .env: the check reads the conflicted
	// merge's tree, so .env stops it before git writes anything.
	fix := newFixture(t, "origin")
	fix.git(fix.root, "checkout", "-q", "-b", "feature")
	fix.commitHere("mine", map[string]string{"a.txt": "mine\n"})
	fix.exclude(".env")
	fix.write(fix.root, ".env", "MINE\n")
	fix.write(fix.other, "a.txt", "theirs\n")
	fix.write(fix.other, ".env", "THEIRS\n")
	fix.git(fix.other, "add", "-f", ".")
	fix.git(fix.other, "commit", "-qm", "both")
	fix.git(fix.other, "push", "-q", "origin", "main")
	fix.sync().want(t, 1, `".env"`)
	if fix.exists(".git/MERGE_HEAD") {
		t.Fatal("the merge was started")
	}
	if got := fix.read(".env"); got != "MINE\n" {
		t.Fatalf(".env is %q", got)
	}
}

func TestSyncHiddenEditsStopIt(t *testing.T) {
	fix := newFixture(t, "origin")
	fix.git(fix.root, "checkout", "-q", "-b", "feature")
	fix.write(fix.root, "a.txt", "hidden edit\n")
	fix.git(fix.root, "update-index", "--assume-unchanged", "a.txt")
	fix.advanceMain("a.txt", "theirs\n")
	fix.sync().want(t, 2, "assume-unchanged")
	if got := fix.read("a.txt"); got != "hidden edit\n" {
		t.Fatalf("a.txt is %q", got)
	}
}

func TestSyncWithARemoteNotNamedOrigin(t *testing.T) {
	fix := newFixture(t, "octo-org.github.com")
	fix.git(fix.root, "checkout", "-q", "-b", "feature")
	fix.advanceMain("b.txt", "x\n")
	fix.sync().want(t, 0, "octo-org.github.com/main")
	if !fix.exists("b.txt") {
		t.Fatal("b.txt not merged")
	}
}

func TestSyncWithSeveralRemotesTheOneMainTracks(t *testing.T) {
	fix := newFixture(t, "upstream")
	fix.git(fix.root, "remote", "add", "mirror", fix.other)
	fix.advanceMain("b.txt", "x\n")
	fix.sync().want(t, 0, "upstream/main")
	fix.git(fix.root, "config", "--unset", "branch.main.remote")
	fix.sync().want(t, 2, "cannot tell which remote")
}

func TestSyncWithNoRemoteMergesTheLocalMain(t *testing.T) {
	fix := newFixture(t, "origin")
	fix.git(fix.root, "remote", "remove", "origin")
	fix.git(fix.root, "checkout", "-q", "-b", "feature")
	fix.git(fix.root, "checkout", "-q", "main")
	fix.commitHere("on main", map[string]string{"m.txt": "m\n"})
	fix.git(fix.root, "checkout", "-q", "feature")
	fix.sync().want(t, 0, "no remote: nothing fetched", "merged refs/heads/main into feature")
}

func TestSyncInAWorktreeFetchesFromTheMainCheckout(t *testing.T) {
	fix := newFixture(t, "origin")
	tree := filepath.Join(fix.base, "tree")
	fix.git(fix.root, "worktree", "add", "-q", "-b", "feature", tree)
	fix.advanceMain("b.txt", "x\n")
	var stdout, stderr bytes.Buffer
	if code := runSync([]string{tree}, nil, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if _, err := os.Stat(filepath.Join(tree, "b.txt")); err != nil {
		t.Fatal("b.txt not merged in the worktree")
	}
}

func TestSyncOutsideARepositoryAndBadArguments(t *testing.T) {
	fix := newFixture(t, "origin")
	var stdout, stderr bytes.Buffer
	if code := runSync([]string{fix.base}, nil, &stdout, &stderr); code != 2 {
		t.Fatalf("outside a repository: exit %d", code)
	}
	if code := runSync([]string{"a", "b"}, nil, &stdout, &stderr); code != 2 {
		t.Fatalf("two folders: exit %d", code)
	}
	if code := runSync([]string{"--frobnicate"}, nil, &stdout, &stderr); code != 2 {
		t.Fatalf("an unknown option: exit %d", code)
	}
	if code := runSync([]string{"--help"}, nil, &stdout, &stderr); code != 0 {
		t.Fatalf("--help: exit %d", code)
	}
}

func TestStartAWorktreeOnTheFetchedDefaultBranch(t *testing.T) {
	fix := newFixture(t, "origin")
	fix.advanceMain("b.txt", "from elsewhere\n")
	got := fix.start("feat/new-thing")
	path := filepath.Join(fix.root+"-worktrees", "feat-new-thing") // .claude/worktrees is not ignored here
	got.want(t, 0, "cd "+path)
	if _, err := os.Stat(filepath.Join(path, "b.txt")); err != nil {
		t.Fatal("not on the fetched main")
	}
	if branch := fix.git(path, "symbolic-ref", "--short", "HEAD"); branch != "feat/new-thing" {
		t.Fatalf("on %q", branch)
	}
	if upstream, err := fix.gitMay(path, "rev-parse", "--abbrev-ref", "@{u}"); err == nil {
		t.Fatalf("an upstream %q", upstream)
	}
}

func TestStartInsideDotClaudeWhenGitIgnoresIt(t *testing.T) {
	fix := newFixture(t, "origin")
	fix.commitHere("ignore", map[string]string{".gitignore": ".claude/\n"})
	fix.git(fix.root, "push", "-q", "origin", "main")
	fix.start("x", "--no-fetch").want(t, 0)
	if info, err := os.Stat(filepath.Join(fix.root, ".claude", "worktrees", "x")); err != nil || !info.IsDir() {
		t.Fatal("no worktree under .claude/worktrees")
	}
}

// worktrees.dir puts the worktree under it, relative to the main checkout, even from another
// worktree; `..` leaves the checkout.
func TestStartInWorktreesDir(t *testing.T) {
	fix := newFixture(t, "origin")
	fix.write(fix.root, "jackstay.json", `{"jackstay_schema": 5, "worktrees": {"dir": "../trees"}}`)
	fix.start("feat/one", "--no-fetch").want(t, 0, "cd "+filepath.Join(fix.base, "trees", "feat-one"))
	tree := filepath.Join(fix.base, "trees", "feat-one")
	t.Chdir(tree)
	fix.start("two", "--no-fetch").want(t, 0, filepath.Join(fix.base, "trees", "two"))
	fix.write(fix.root, "jackstay.json", `{"jackstay_schema": 5, "worktrees": {"dir": "/abs"}}`)
	fix.start("three", "--no-fetch").want(t, 2, "worktrees.dir")
}

// `jst start` in a project adds its clone to the known clones once, and says `jst setup` must run
// when the sandbox is on and may not write the clone folder yet; outside a project it adds nothing.
func TestStartRemembersTheClone(t *testing.T) {
	fix := newFixture(t, "origin")
	home := filepath.Join(fix.base, "home")
	list := clonestate.ListPath(filepath.Join(home, ".jackstay"), homedir.MarkerName("work"))
	fix.start("plain", "--no-fetch").want(t, 0)
	if _, err := os.Stat(list); err == nil {
		t.Fatal("a clone outside a project was added")
	}
	fix.write(fix.root, "jackstay.json", `{"jackstay_schema": 5}`)
	fix.write(home, ".claude/settings.json", `{"sandbox": {"enabled": true}}`)
	common := filepath.Join(fix.root, ".git")
	got := fix.start("one", "--no-fetch")
	got.want(t, 0, "jackstay must be able to write "+clonestate.Folder(common), "`jst setup`, run in this project outside the sandbox, adds what is missing to sandbox.filesystem.allowWrite in "+filepath.Join(fix.root, ".claude", "settings.local.json"))
	if data, err := os.ReadFile(list); err != nil || string(data) != common+"\n" {
		t.Fatalf("known clones %q %v", data, err)
	}
	tree := filepath.Join(fix.root+"-worktrees", "one")
	t.Chdir(tree)
	if got := fix.start("two", "--no-fetch"); got.code != 0 || strings.Contains(got.stdout, "jst setup") {
		t.Fatalf("a known clone again: %+v", got)
	}
	if data, _ := os.ReadFile(list); string(data) != common+"\n" {
		t.Fatalf("known clones %q", data)
	}
}

func TestStartFromAWorktreeUsesTheMainCheckout(t *testing.T) {
	fix := newFixture(t, "origin")
	tree := filepath.Join(fix.base, "tree")
	fix.git(fix.root, "worktree", "add", "-q", "-b", "feature", tree)
	t.Chdir(tree)
	fix.start("y", "--no-fetch").want(t, 0, filepath.Join(fix.root+"-worktrees", "y"))
}

func TestStartRefusals(t *testing.T) {
	fix := newFixture(t, "origin")
	fix.git(fix.root, "branch", "taken")
	cases := []struct {
		name string
		args []string
		says string
	}{
		{name: "a taken name", args: []string{"taken"}, says: "jst tidy --branch taken"},
		{name: "a bad name", args: []string{"bad..name"}, says: "not a branch name"},
		{name: "a name like an option", args: []string{"--", "-x"}, says: "not a branch name"},
		{name: "a taken folder", args: []string{"ok", "--path", fix.other}, says: "already there"},
		{name: "an unknown --from", args: []string{"ok2", "--from", "no-such-ref"}, says: "not a commit"},
		{name: "a --from like an option", args: []string{"ok3", "--from=--all"}, says: "not a commit"},
		{name: "no name", args: nil, says: "one branch name"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fix.start(append([]string{"--no-fetch"}, c.args...)...).want(t, 2, c.says)
		})
	}
}

func TestStartNoDefaultBranchOnTheRemoteIsSaidNotGuessed(t *testing.T) {
	fix := newFixture(t, "origin")
	fix.git(fix.root, "update-ref", "-d", "refs/remotes/origin/main")
	_, _ = fix.gitMay(fix.root, "remote", "set-head", "origin", "-d")
	fix.start("x", "--no-fetch").want(t, 2, "give --from")
	fix.start("x", "--no-fetch", "--from", "main").want(t, 0)
}

func TestStartWithARemoteNotNamedOrigin(t *testing.T) {
	fix := newFixture(t, "octo-org.github.com")
	fix.advanceMain("b.txt", "x\n")
	fix.start("z").want(t, 0, "refs/remotes/octo-org.github.com/main")
	if _, err := os.Stat(filepath.Join(fix.root+"-worktrees", "z", "b.txt")); err != nil {
		t.Fatal("not on the fetched main")
	}
}

func TestStartTwiceFromTheCommandLine(t *testing.T) {
	fix := newFixture(t, "origin")
	fix.start("cli-made", "--no-fetch").want(t, 0)
	fix.start("cli-made", "--no-fetch").want(t, 2, "jst tidy --branch cli-made")
}

// --card binds the new branch to its cards, each once; a card with no file at the start commit nor on
// cards.branch, or a project without a `cards` section there, is exit 2 and makes nothing.
func TestStartBindsTheBranchToItsCards(t *testing.T) {
	fix := newFixture(t, "origin")
	fix.write(fix.root, "jackstay.json", `{"jackstay_schema": 5}`)
	fix.start("no-section", "--no-fetch", "--card", "T-1").want(t, 2, "`cards` section")
	fix.commitHere("cards", map[string]string{
		"jackstay.json":       `{"jackstay_schema": 5, "cards": {"dir": "docs/cards", "id": "T-[0-9]+", "unit": "pr", "since": "2026-01-01"}}`,
		"docs/cards/T-1-a.md": "---\n{\"id\": \"T-1\", \"state\": \"active\"}\n---\n# One\n",
		"docs/cards/T-2-b.md": "---\n{\"id\": \"T-2\", \"state\": \"active\"}\n---\n# Two\n",
	})
	fix.git(fix.root, "push", "-q", "origin", "main")
	fix.start("bound", "--no-fetch", "--card", "T-1", "--card=T-2", "--card", "T-1").want(t, 0, "work for T-1, T-2")
	if got := fix.binding("bound"); got != "T-1,T-2" {
		t.Fatalf("binding %q", got)
	}
	fix.start("unknown", "--no-fetch", "--card", "T-9").want(t, 2, `card "T-9" has no card file`)
	fix.start("none", "--no-fetch", "--card", "none").want(t, 2, `card "none" has no card file`)
	if _, err := fix.gitMay(fix.root, "rev-parse", "--verify", "--quiet", "refs/heads/unknown"); err == nil {
		t.Fatal("a branch was made for an unknown card")
	}
	// A binding a deleted branch of the name left behind (a tidy stopped after the ref) is not the
	// new branch's: cleared without --card, replaced with it.
	fix.bind("stale", "T-2")
	fix.start("stale", "--no-fetch").want(t, 0)
	if got := fix.binding("stale"); got != "" {
		t.Fatalf("a new branch took an old binding: %q", got)
	}
	// T-1 is held while bound's worktree is there (TestAHeldCardIsRefusedUntilItsWorktreeIsTidied).
	fix.git(fix.root, "worktree", "remove", filepath.Join(fix.base, "work-worktrees", "bound"))
	fix.bind("restarted", "T-2")
	fix.start("restarted", "--no-fetch", "--card", "T-1").want(t, 0)
	if got := fix.binding("restarted"); got != "T-1" {
		t.Fatalf("binding %q", got)
	}

	// The cards are judged by jackstay.json on cards.branch as fetched, not the checkout's file:
	// here the checkout's has no `cards` section, and T-3 is only on the fetched main.
	fix.git(fix.other, "pull", "-q", "--ff-only", "origin", "main")
	fix.advanceMain("docs/cards/T-3-c.md", "---\n{\"id\": \"T-3\", \"state\": \"active\"}\n---\n# Three\n")
	fix.write(fix.root, "jackstay.json", `{"jackstay_schema": 5}`)
	fix.start("pinned", "--card", "T-3").want(t, 0, "work for T-3")
}

// binding is the cards branch is bound to, joined by commas ("" for none).
func (fix *fixture) binding(branch string) string {
	fix.t.Helper()
	ids, err := cardbinding.Cards(context.Background(), at(fix.root).git, branch)
	if err != nil {
		fix.t.Fatal(err)
	}
	return strings.Join(ids, ",")
}

// bind binds branch, there or not, to cards.
func (fix *fixture) bind(branch string, ids ...string) {
	fix.t.Helper()
	if err := cardbinding.Set(context.Background(), at(fix.root).git, branch, ids); err != nil {
		fix.t.Fatal(err)
	}
}

// bindingFile is the file of branch's binding.
func (fix *fixture) bindingFile(branch string) string {
	fix.t.Helper()
	place, err := cardbinding.Path(context.Background(), at(fix.root).git, branch)
	if err != nil {
		fix.t.Fatal(err)
	}
	return place
}

// cardsFixture is a fixture whose pushed main has a cards section and the cards T-1 and T-2.
func cardsFixture(t *testing.T) *fixture {
	t.Helper()
	tidytest.NobodyElse(t)
	fix := newFixture(t, "origin")
	fix.commitHere("cards", map[string]string{
		"jackstay.json":       `{"jackstay_schema": 5, "cards": {"dir": "docs/cards", "id": "T-[0-9]+", "unit": "pr", "since": "2026-01-01"}}`,
		"docs/cards/T-1-a.md": "---\n{\"id\": \"T-1\", \"state\": \"active\"}\n---\n# One\n",
		"docs/cards/T-2-b.md": "---\n{\"id\": \"T-2\", \"state\": \"active\"}\n---\n# Two\n",
	})
	fix.git(fix.root, "push", "-q", "origin", "main")
	return fix
}

// A card ID a binding cannot hold (a comma or a space in it) is refused before anything is made,
// even where cards.id matches it and its card file is there.
func TestStartRefusesACardIDABindingCannotHold(t *testing.T) {
	fix := newFixture(t, "origin")
	fix.commitHere("cards", map[string]string{
		"jackstay.json":         `{"jackstay_schema": 5, "cards": {"dir": "docs/cards", "id": "T-[0-9][0-9, ]*", "unit": "pr", "since": "2026-01-01"}}`,
		"docs/cards/T-1,2-a.md": "---\n{\"id\": \"T-1,2\", \"state\": \"active\"}\n---\n# One\n",
		"docs/cards/T-3 4-b.md": "---\n{\"id\": \"T-3 4\", \"state\": \"active\"}\n---\n# Two\n",
	})
	fix.git(fix.root, "push", "-q", "origin", "main")
	for _, id := range []string{"T-1,2", "T-3 4"} {
		fix.start("odd", "--no-fetch", "--card", id).want(t, 2, "a binding cannot hold")
		if _, err := fix.gitMay(fix.root, "rev-parse", "--verify", "--quiet", "refs/heads/odd"); err == nil {
			t.Fatalf("%q: a branch was made", id)
		}
	}
}

// A branch deleted between its making and its worktree is not said to be kept: the start says it
// is gone and removes the binding it wrote.
func TestAStartWhoseBranchVanishesRemovesItsBinding(t *testing.T) {
	fix := cardsFixture(t)
	saved := bound
	t.Cleanup(func() { bound = saved })
	bound = func(name string) { fix.git(fix.root, "update-ref", "-d", "refs/heads/"+name) }
	got := fix.start("vanishing", "--no-fetch", "--card", "T-1", "--path", filepath.Join(fix.base, "vanishing"))
	got.want(t, 1, "branch vanishing is gone", "its binding is removed")
	if strings.Contains(got.stderr, "is kept") {
		t.Fatalf("said kept: %s", got.stderr)
	}
	if binding := fix.binding("vanishing"); binding != "" {
		t.Fatalf("binding %q left", binding)
	}
}

// Two starts of one name: the second to create the branch is refused at that step, writes no
// binding and leaves the first one's intact.
func TestTwoStartsOfOneNameLeaveTheWinnersBinding(t *testing.T) {
	fix := cardsFixture(t)
	saved := lockName
	t.Cleanup(func() { lockName = saved })
	var winner outcome
	lockName = func(ctx context.Context, git cardbinding.Git, name string) (*flock.File, error) {
		lockName = saved // the other start runs whole, between this one's checks and its lock
		winner = fix.start("race", "--no-fetch", "--card", "T-1", "--path", filepath.Join(fix.base, "winner"))
		return saved(ctx, git, name)
	}
	fix.start("race", "--no-fetch", "--card", "T-1", "--card", "T-2", "--path", filepath.Join(fix.base, "loser")).
		want(t, 2, "the branch race is already there")
	winner.want(t, 0, "work for T-1")
	if got := fix.binding("race"); got != "T-1" {
		t.Fatalf("the winner's binding became %q", got)
	}
	if _, err := os.Stat(filepath.Join(fix.base, "loser")); err == nil {
		t.Fatal("the losing start made a worktree")
	}
}

// A tidy of a name a start is making waits for the start's lock, and judges the branch only once it
// is checked out: the start is paused between its binding and its worktree add, a tidy of the name
// must wait there, and it then keeps the branch and its binding.
func TestATidyWaitsForAStartPausedBetweenBindingAndWorktreeAdd(t *testing.T) {
	fix := cardsFixture(t)
	tidy, _, found := cli.Find([]string{"tidy"})
	if !found {
		t.Fatal("no jst tidy")
	}
	saved, savedWaiting := bound, cardbinding.LockWaiting
	t.Cleanup(func() { bound, cardbinding.LockWaiting = saved, savedWaiting })
	waiting := make(chan string, 1)
	cardbinding.LockWaiting = func(name string) {
		select {
		case waiting <- name:
		default:
		}
	}
	tidied := make(chan outcome, 1)
	bound = func(name string) {
		go func() {
			var stdout, stderr bytes.Buffer
			code := tidy.Run([]string{"--fix", "--branch", name, "--no-fetch", "--no-github"}, nil, &stdout, &stderr)
			tidied <- outcome{code: code, stdout: stdout.String(), stderr: stderr.String()}
		}()
		select {
		case name := <-waiting:
			if name != "fresh" {
				t.Errorf("a tidy waited for %q", name)
			}
		case got := <-tidied:
			t.Errorf("the tidy did not wait for the start's lock: %+v", got)
			tidied <- got
		}
	}
	fix.start("fresh", "--no-fetch", "--card", "T-1").want(t, 0, "work for T-1")
	got := <-tidied
	if got.code != 1 || !strings.Contains(got.stdout, "kept branch fresh: it changed since the survey (it is checked out in") {
		t.Fatalf("the tidy: %+v", got)
	}
	fix.git(fix.root, "rev-parse", "--verify", "refs/heads/fresh")
	if binding := fix.binding("fresh"); binding != "T-1" {
		t.Fatalf("binding %q after the tidy: %+v", binding, got)
	}
}

// A sweep that sees a worktree a start has checked out and is still publishing (it holds the name)
// keeps it: the start is paused after its worktree add, a tidy surveys and waits for the name, and
// the worktree, its branch and its binding are there after both.
func TestATidyKeepsAWorktreeAStartIsStillPublishing(t *testing.T) {
	fix := cardsFixture(t)
	tidy, _, found := cli.Find([]string{"tidy"})
	if !found {
		t.Fatal("no jst tidy")
	}
	saved, savedWaiting := checkedOut, cardbinding.LockWaiting
	t.Cleanup(func() { checkedOut, cardbinding.LockWaiting = saved, savedWaiting })
	waiting := make(chan string, 1)
	cardbinding.LockWaiting = func(name string) {
		select {
		case waiting <- name:
		default:
		}
	}
	tidied := make(chan outcome, 1)
	checkedOut = func(name string) {
		go func() {
			var stdout, stderr bytes.Buffer
			code := tidy.Run([]string{"--fix", "--no-fetch", "--no-github"}, nil, &stdout, &stderr)
			tidied <- outcome{code: code, stdout: stdout.String(), stderr: stderr.String()}
		}()
		select {
		case <-waiting:
		case got := <-tidied:
			t.Errorf("the tidy did not wait for the start's lock: %+v", got)
			tidied <- got
		}
	}
	tree := filepath.Join(fix.base, "publishing")
	fix.start("publishing", "--no-fetch", "--card", "T-1", "--path", tree).want(t, 0, "work for T-1")
	got := <-tidied
	if !strings.Contains(got.stdout, "held its name during this sweep") {
		t.Fatalf("the tidy: %+v", got)
	}
	if _, err := os.Stat(tree); err != nil {
		t.Fatalf("the worktree is gone: %v; the tidy: %+v", err, got)
	}
	fix.git(fix.root, "rev-parse", "--verify", "refs/heads/publishing")
	if binding := fix.binding("publishing"); binding != "T-1" {
		t.Fatalf("binding %q after the tidy: %+v", binding, got)
	}
}

// A start stopped after the branch and before the binding leaves a branch with no binding, never
// part of one; starting again is refused for the existing branch.
func TestAStartStoppedAfterTheBranchLeavesNoBinding(t *testing.T) {
	fix := cardsFixture(t)
	saved := bindCards
	t.Cleanup(func() { bindCards = saved })
	bindCards = func(context.Context, cardbinding.Git, string, []string) error { return errors.New("stopped") }
	fix.start("cut", "--no-fetch", "--card", "T-1", "--card", "T-2").want(t, 1, "bound to no card", "jst tidy --fix --branch cut")
	fix.git(fix.root, "rev-parse", "--verify", "refs/heads/cut")
	if got := fix.binding("cut"); got != "" {
		t.Fatalf("a binding after the stop: %q", got)
	}
	bindCards = saved
	fix.start("cut", "--no-fetch", "--card", "T-1").want(t, 2, "already there")
}

// A worktree that fails late (its post-checkout hook) keeps the branch and its binding, and says
// what is left and how to finish.
func TestAFailingPostCheckoutHookKeepsTheBranchAndItsBinding(t *testing.T) {
	fix := cardsFixture(t)
	fix.write(fix.root, ".git/hooks/post-checkout", "#!/bin/sh\nexit 1\n")
	if err := os.Chmod(filepath.Join(fix.root, ".git", "hooks", "post-checkout"), 0o700); err != nil {
		t.Fatal(err)
	}
	tree := filepath.Join(fix.base, "hooked")
	fix.start("hooked", "--no-fetch", "--card", "T-1", "--card", "T-2", "--path", tree).
		want(t, 1, "git worktree add failed", "branch hooked is kept with its binding", "the worktree "+tree+" is there",
			"jst tidy --fix --branch hooked")
	if got := fix.binding("hooked"); got != "T-1,T-2" {
		t.Fatalf("binding %q", got)
	}
}

func TestStartARelativePath(t *testing.T) {
	fix := newFixture(t, "origin")
	fix.start("rel", "--no-fetch", "--path", "../made-here").want(t, 0, filepath.Join(fix.base, "made-here"))
}

// tidyFix removes the finished branch name and its worktree by `jst tidy --fix`, offline, and fails with
// what tidy printed unless it says both are gone: a worktree it keeps is no failure to tidy.
func (fix *fixture) tidyFix(name, worktree string) {
	fix.t.Helper()
	tidy, _, found := cli.Find([]string{"tidy"})
	if !found {
		fix.t.Fatal("no jst tidy")
	}
	var stdout, stderr bytes.Buffer
	code := tidy.Run([]string{"--fix", "--branch", name, "--no-fetch", "--no-github"}, nil, &stdout, &stderr)
	outcome{code: code, stdout: stdout.String(), stderr: stderr.String()}.want(fix.t, 0, "removed worktree "+worktree+"\n", "deleted branch "+name)
}

// cardsHeld runs `jst cards held` in dir.
func (fix *fixture) cardsHeld(dir string, args ...string) outcome {
	fix.t.Helper()
	fix.t.Chdir(dir)
	var stdout, stderr bytes.Buffer
	code := runHeld(args, nil, &stdout, &stderr)
	return outcome{code: code, stdout: stdout.String(), stderr: stderr.String()}
}

// A card is held while a branch bound to it is checked out in a worktree of this clone: a start of
// it from another worktree goes on, binds the card and names that branch and worktree on stdout;
// once tidy removes the worktree the branch no longer holds it. A binding on a branch with no
// worktree holds nothing, and `jst cards held` lists what is held from any worktree of the clone.
func TestAStartOfAHeldCardWarnsAndBinds(t *testing.T) {
	fix := cardsFixture(t)
	first, second := filepath.Join(fix.base, "first"), filepath.Join(fix.base, "second")
	alone := fix.start("first", "--no-fetch", "--card", "T-1", "--path", first)
	alone.want(t, 0, "branch first is work for T-1 (jst land reads it)")
	if strings.Contains(alone.stdout, "card held") {
		t.Fatalf("a card no other branch holds: %s", alone.stdout)
	}
	fix.cardsHeld(fix.root).want(t, 0, "T-1\tbranch first\t"+first)
	fix.cardsHeld(first, "--json").want(t, 0, `"card": "T-1"`, `"branch": "first"`, `"worktree": "`+first+`"`)

	t.Chdir(first)
	both := fix.start("second", "--no-fetch", "--card", "T-2", "--card", "T-1", "--path", second)
	both.want(t, 0, "work for T-2, T-1")
	if !strings.Contains(both.stdout, "card held\tT-1\tfirst\t"+first+"\n") ||
		strings.Contains(both.stdout, "card held\tT-2") {
		t.Fatalf("the holders on stdout: %s", both.stdout)
	}
	if got := fix.binding("second"); got != "T-2,T-1" {
		t.Fatalf("binding %q", got)
	}
	fix.cardsHeld(fix.root).want(t, 0, "T-1\tbranch first\t"+first, "T-1\tbranch second\t"+second)

	t.Chdir(fix.root)
	fix.tidyFix("first", first)
	fix.tidyFix("second", second)
	fix.cardsHeld(fix.root).want(t, 0, "no card is held in this clone")
	fix.cardsHeld(fix.root, "--json").want(t, 0, "[]")

	// A bound branch that is not checked out holds nothing; the main checkout on it does.
	fix.git(fix.root, "branch", "parked")
	fix.bind("parked", "T-2")
	fix.cardsHeld(fix.root).want(t, 0, "no card is held in this clone")
	fix.git(fix.root, "switch", "-q", "parked")
	fix.cardsHeld(fix.root).want(t, 0, "T-2\tbranch parked\t"+fix.root)
	fix.start("third", "--no-fetch", "--card", "T-2").want(t, 0, "card held\tT-2\tparked\t"+fix.root)
}

// A binding of another checked-out branch that cannot be read hides who holds a card. Holding is a
// warning, so the start goes on: it binds the branch and says on stdout that the holders could not
// be read, naming the file. `jst cards held`, which is asked for nothing else, fails.
func TestAStartGoesOnWhenTheHoldersCannotBeRead(t *testing.T) {
	fix := cardsFixture(t)
	fix.start("first", "--no-fetch", "--card", "T-1", "--path", filepath.Join(fix.base, "first")).want(t, 0)
	broken := fix.bindingFile("first")
	if err := os.WriteFile(broken, []byte(`{"branch":"first","ca`), 0o600); err != nil {
		t.Fatal(err)
	}
	second := fix.start("second", "--no-fetch", "--card", "T-1", "--path", filepath.Join(fix.base, "second"))
	second.want(t, 0, "branch second is work for T-1", "whether another branch holds T-1 could not be read: ", "worktree "+filepath.Join(fix.base, "second"))
	if !strings.Contains(second.stdout, broken) {
		t.Fatalf("stdout does not name %s: %s", broken, second.stdout)
	}
	if got := fix.binding("second"); got != "T-1" {
		t.Fatalf("binding %q", got)
	}
	fix.cardsHeld(fix.root).want(t, 2, broken)

	// A start of the name removes a broken file a deleted branch left.
	fix.tidyFix("second", filepath.Join(fix.base, "second"))
	if err := os.WriteFile(fix.bindingFile("second"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	fix.start("second", "--no-fetch").want(t, 0)
	if got := fix.binding("second"); got != "" {
		t.Fatalf("binding %q", got)
	}
}

// A clone folder jackstay cannot write stops a start before it makes a branch, with or without
// --card, saying which folder it needs; a known-clones list it cannot write stops nothing, and is
// named. `jst setup` is named only as what grants them in Claude Code.
func TestAStartThatCannotWriteItsFolders(t *testing.T) {
	const inClaudeCode = "in Claude Code, `jst setup`, run in this project outside the sandbox, "
	fix := cardsFixture(t)
	folder := clonestate.Folder(filepath.Join(fix.root, ".git"))
	bindings := filepath.Join(folder, "bindings")
	refusedStart := func(stops string, args ...string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(stops), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(stops, nil, 0o600); err != nil { // a file where a folder must be, for root too
			t.Fatal(err)
		}
		got := fix.start(append([]string{"--no-fetch"}, args...)...)
		got.want(t, 1, "jackstay must be able to write "+folder+" (", inClaudeCode+"grants it")
		if strings.Count(got.stdout+got.stderr, "jst setup") != 1 {
			t.Errorf("jst setup named elsewhere: %+v", got)
		}
		if _, err := fix.gitMay(fix.root, "rev-parse", "--verify", "--quiet", "refs/heads/stopped"); err == nil {
			t.Fatal("a branch was made")
		}
		if err := os.Remove(stops); err != nil {
			t.Fatal(err)
		}
	}
	refusedStart(folder, "stopped")
	refusedStart(folder, "stopped", "--card", "T-1")
	refusedStart(bindings, "stopped", "--card", "T-1")

	list := clonestate.ListPath(filepath.Join(fix.base, "home", ".jackstay"), homedir.MarkerName("work"))
	if err := os.MkdirAll(list, 0o750); err != nil { // a folder where the list must be
		t.Fatal(err)
	}
	got := fix.start("listed", "--no-fetch", "--card", "T-1")
	got.want(t, 0, "jackstay must be able to write the list "+list, inClaudeCode+"adds it")
	if strings.Count(got.stdout+got.stderr, "jst setup") != 1 {
		t.Errorf("jst setup named elsewhere: %+v", got)
	}
}

// The cards of a start are judged by jackstay.json on cards.branch, whatever the checkout's or
// --from's says; a card's file may be at the start commit or on cards.branch.
func TestAStartJudgesItsCardsByCardsBranch(t *testing.T) {
	fix := cardsFixture(t)
	before := fix.git(fix.root, "rev-parse", "HEAD~1") // no cards section and no card yet
	fix.start("early", "--no-fetch", "--from", before, "--card", "T-1").want(t, 0, "work for T-1")

	fix.git(fix.root, "switch", "-q", "-c", "proposal")
	fix.commitHere("other rules", map[string]string{
		"jackstay.json":       `{"jackstay_schema": 5, "cards": {"dir": "elsewhere", "id": "X-[0-9]+", "unit": "pr", "since": "2026-01-01"}}`,
		"docs/cards/T-7-g.md": "---\n{\"id\": \"T-7\", \"state\": \"active\"}\n---\n# Seven\n",
		"elsewhere/X-1-x.md":  "---\n{\"id\": \"X-1\", \"state\": \"active\"}\n---\n# X\n",
	})
	fix.start("ours", "--no-fetch", "--from", "proposal", "--card", "T-7", "--card", "T-2").want(t, 0, "work for T-7, T-2")
	fix.start("theirs", "--no-fetch", "--from", "proposal", "--card", "X-1").want(t, 2, `card "X-1" has no card file in docs/cards`)
	fix.start("theirs", "--no-fetch", "--card", "T-7").want(t, 2, `card "T-7" has no card file`)
}

// Two starts of one card under different names: the second waits for the card's lock, held by the
// first from its look at the held cards to its worktree, and then names the first as a holder.
// Paused between its binding and its worktree add, the first has a bound branch no worktree has
// checked out yet: without the lock the second would not see it.
func TestTwoStartsOfOneCardUnderTwoNamesSeeEachOther(t *testing.T) {
	fix := cardsFixture(t)
	saved, savedWaiting := bound, cardbinding.CardLockWaiting
	t.Cleanup(func() { bound, cardbinding.CardLockWaiting = saved, savedWaiting })
	waiting := make(chan string, 1)
	cardbinding.CardLockWaiting = func(id string) {
		select {
		case waiting <- id:
		default:
		}
	}
	other := make(chan outcome, 1)
	bound = func(string) {
		bound = saved
		go func() {
			other <- fix.start("later", "--no-fetch", "--card", "T-1", "--path", filepath.Join(fix.base, "later"))
		}()
		select {
		case id := <-waiting:
			if id != "T-1" {
				t.Errorf("a start waited for card %q", id)
			}
		case got := <-other:
			t.Errorf("the other start did not wait for the card's lock: %+v", got)
			other <- got
		}
	}
	sooner := fix.start("sooner", "--no-fetch", "--card", "T-1", "--path", filepath.Join(fix.base, "sooner"))
	sooner.want(t, 0, "work for T-1")
	if strings.Contains(sooner.stdout, "card held") {
		t.Fatalf("the first start: %s", sooner.stdout)
	}
	(<-other).want(t, 0, "card held\tT-1\tsooner\t")
}

// TestStartChild runs `jst start` in a process of its own , for a test to kill it.
func TestStartChild(t *testing.T) {
	words, ok := os.LookupEnv("JACKSTAY_START_CHILD")
	if !ok {
		t.Skip("run by TestAStartKilledDuringItsWorktreeAddLeavesItsLocksToGit")
	}
	os.Exit(runStart(strings.Split(words, "\x1f"), nil, os.Stdout, os.Stderr))
}

// waitForFile waits for a file a child process makes; the bound only ends a broken test.
func waitForFile(t *testing.T, place string) {
	t.Helper()
	for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(place); err == nil {
			return
		}
	}
	t.Fatalf("no %s", place)
}

// A start killed while its `git worktree add` runs (git is in a group of its own and goes on) leaves
// the name's and the cards' locks to git, which inherited them: until git ends, another start of the
// card waits, and then names the branch git checked out as its holder. Here git's post-checkout hook
// says it has begun and waits for the test's word, and the start is killed meanwhile.
func TestAStartKilledDuringItsWorktreeAddLeavesItsLocksToGit(t *testing.T) {
	fix := cardsFixture(t)
	began, proceed := filepath.Join(fix.base, "hook-began"), filepath.Join(fix.base, "hook-may-end")
	hook := filepath.Join(fix.root, ".git", "hooks", "post-checkout")
	// The hook ends at the test's word, or once the fixture's folder is gone: a test that fails
	// before its word leaves no process behind (the cleanup gives the word first).
	fix.write(fix.root, ".git/hooks/post-checkout", "#!/bin/sh\n: > '"+began+"'\n"+
		"while [ ! -e '"+proceed+"' ] && [ -d '"+fix.base+"' ]; do sleep 0.05; done\n")
	if err := os.Chmod(hook, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.WriteFile(proceed, nil, 0o600) })
	child := exec.Command(os.Args[0], "-test.run=^TestStartChild$") // #nosec G204 -- this test's own binary
	child.Dir = fix.root
	child.Env = append(os.Environ(), "JACKSTAY_START_CHILD="+strings.Join([]string{"killed", "--no-fetch", "--card", "T-1",
		"--path", filepath.Join(fix.base, "killed")}, "\x1f"))
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	waitForFile(t, began)
	if err := child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = child.Wait()

	// The start is gone and git is not: the locks are still held, so a start of T-1 would wait.
	saved, savedWaiting := cardbinding.CardLockWaiting, cardbinding.LockWaiting
	t.Cleanup(func() { cardbinding.CardLockWaiting, cardbinding.LockWaiting = saved, savedWaiting })
	git := at(fix.root).git
	for _, take := range []func(context.Context) error{
		func(ctx context.Context) error {
			taken, err := cardbinding.LockCards(ctx, git, []string{"T-1"})
			for _, one := range taken {
				one.Release()
			}
			return err
		},
		func(ctx context.Context) error {
			held, err := cardbinding.Lock(ctx, git, "killed")
			held.Release()
			return err
		},
	} {
		ctx, cancel := context.WithCancel(context.Background())
		cardbinding.CardLockWaiting = func(string) { cancel() }
		cardbinding.LockWaiting = func(string) { cancel() }
		if err := take(ctx); err == nil {
			t.Fatal("a lock was free while the killed start's git still ran")
		}
		cancel()
	}
	cardbinding.CardLockWaiting, cardbinding.LockWaiting = saved, savedWaiting

	fix.write(fix.base, "hook-may-end", "")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	taken, err := cardbinding.LockCards(ctx, git, []string{"T-1"}) // given back once git has ended
	if err != nil {
		t.Fatalf("the card's lock after git ended: %v", err)
	}
	for _, one := range taken {
		one.Release()
	}
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	fix.start("later", "--no-fetch", "--card", "T-1", "--path", filepath.Join(fix.base, "later")).
		want(t, 0, "card held\tT-1\tkilled\t"+filepath.Join(fix.base, "killed"))
}
