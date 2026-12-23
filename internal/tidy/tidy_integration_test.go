//go:build integration

package tidy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	_ "github.com/zima-oss/jackstay/internal/branch" // jst start, which waits for tidy's lock of a name
	"github.com/zima-oss/jackstay/internal/cardbinding"
	"github.com/zima-oss/jackstay/internal/cli"
	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/githubapi"
	"github.com/zima-oss/jackstay/internal/githubapi/githubfake"
	"github.com/zima-oss/jackstay/internal/testrepo"
	"github.com/zima-oss/jackstay/internal/trash"
)

// fixture is a repository: a bare origin, a clone on main with a.txt and a
// .gitignore of .build/, .env and .omc/, origin/HEAD set.
type fixture struct {
	t      *testing.T
	repo   *testrepo.Repo
	base   string
	root   string
	origin string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	repo := testrepo.New(t, map[string]string{"a.txt": "one\n", ".gitignore": ".build/\n.env\n.omc/\n"})
	base := filepath.Dir(repo.Root)
	origin := filepath.Join(base, "origin.git")
	repo.Git("init", "-q", "--bare", "-b", "main", origin)
	repo.Git("remote", "add", "origin", origin)
	repo.Git("push", "-q", "-u", "origin", "main")
	repo.Git("remote", "set-head", "origin", "main")
	return &fixture{t: t, repo: repo, base: base, root: repo.Root, origin: origin}
}

func write(t *testing.T, place, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(place), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(place, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// branch makes a branch from start with one commit per file, and returns its tip.
func (fix *fixture) branch(name string, files map[string]string, start string) string {
	fix.t.Helper()
	fix.repo.Git("branch", name, start)
	place := filepath.Join(fix.base, "tmp-"+strings.ReplaceAll(name, "/", "-"))
	fix.repo.Git("worktree", "add", "-q", place, name)
	names := make([]string, 0, len(files))
	for file := range files {
		names = append(names, file)
	}
	slices.Sort(names)
	for _, file := range names {
		write(fix.t, filepath.Join(place, file), files[file])
		fix.repo.GitIn(place, "add", file)
		fix.repo.GitIn(place, "commit", "-qm", name+": "+file)
	}
	fix.repo.Git("worktree", "remove", place)
	return fix.repo.Git("rev-parse", name)
}

// commitOn adds a commit to a branch through a worktree that is removed afterwards.
func (fix *fixture) commitOn(name, folder string, files map[string]string) string {
	fix.t.Helper()
	place := filepath.Join(fix.base, folder)
	fix.repo.Git("worktree", "add", "-q", place, name)
	for file, text := range files {
		write(fix.t, filepath.Join(place, file), text)
	}
	fix.repo.GitIn(place, "add", "-A")
	fix.repo.GitIn(place, "commit", "-qm", "more on "+name)
	fix.repo.Git("worktree", "remove", place)
	return fix.repo.Git("rev-parse", name)
}

func (fix *fixture) squashOntoMain(files map[string]string) {
	fix.t.Helper()
	fix.repo.Commit("squash", files)
	fix.repo.Git("push", "-q", "origin", "main")
}

// add is a finished branch (or one with files) checked out in a worktree of its own.
func (fix *fixture) add(name string, files map[string]string) string {
	fix.t.Helper()
	fix.branch(name, files, "main")
	place := filepath.Join(fix.base, "wt-"+name)
	fix.repo.Git("worktree", "add", "-q", place, name)
	return place
}

func nobody(context.Context, string) (seen, error) { return seen{complete: true}, nil }

func (fix *fixture) tidier(github *hub, view processView) *tidier {
	workDir, err := os.Getwd()
	if err != nil {
		fix.t.Fatal(err)
	}
	return &tidier{
		connect: func(context.Context, string, config.Config) (*hub, string, error) {
			if github == nil {
				return nil, "", errors.New("no GitHub in this test")
			}
			return github, "", nil
		},
		processes: view, workDir: realPath(workDir), pid: os.Getpid(), noGitHub: github == nil,
	}
}

func (fix *fixture) survey(tidy *tidier, wanted scope) *report {
	fix.t.Helper()
	if wanted.start == "" {
		wanted.start = fix.root
	}
	found, err := tidy.survey(context.Background(), wanted)
	if err != nil {
		fix.t.Fatal(err)
	}
	return found
}

// plain is the plainest survey: fetched, no GitHub, nobody working.
func (fix *fixture) plain(wanted scope) *report {
	fix.t.Helper()
	wanted.fetch = true
	return fix.survey(fix.tidier(nil, nobody), wanted)
}

func (fix *fixture) fix(found *report) (int, []action) {
	var done []action
	failures := fix.tidier(nil, nobody).fix(context.Background(), found, func(one action) { done = append(done, one) })
	return failures, done
}

func merged(number int, head, name string) githubapi.PullRequest {
	return githubapi.PullRequest{Number: number, State: "closed", Merged: true, HeadSHA: head, Head: name}
}

func opened(number int) githubapi.PullRequest {
	return githubapi.PullRequest{Number: number, State: "open", HeadSHA: "x"}
}

// hub answers as a fake GitHub: each local branch's pull requests from byHead,
// each searched tip from byTip (searchErr when set), none for the rest.
func (fix *fixture) hub(byHead, byTip map[string][]githubapi.PullRequest, searchErr error) *hub {
	fix.t.Helper()
	fake := githubfake.New()
	tips := map[string]bool{}
	for _, line := range strings.Split(fix.repo.Git("for-each-ref", "--format=%(refname:short) %(objectname)", "refs/heads"), "\n") {
		name, tip, _ := strings.Cut(line, " ")
		fake.OnPullRequestsByHead("o:"+name, "all", githubfake.Ok(byHead[name]))
		tips[tip] = true
	}
	for tip := range byTip {
		tips[tip] = true
	}
	for tip := range tips {
		if searchErr != nil {
			fake.OnSearchPullRequestsBySHA(tip, githubfake.Fail[[]githubapi.PullRequest](searchErr))
		} else {
			fake.OnSearchPullRequestsBySHA(tip, githubfake.Ok(byTip[tip]))
		}
	}
	return &hub{client: fake, owner: "o"}
}

func branchVerdicts(found *report) map[string]branchItem {
	out := map[string]branchItem{}
	for _, item := range found.Branches {
		out[item.Name] = item
	}
	return out
}

func treeVerdicts(found *report) map[string]treeItem {
	out := map[string]treeItem{}
	for _, item := range found.Worktrees {
		out[filepath.Base(item.Path)] = item
	}
	return out
}

func keepIDs(reasons []reason) string {
	var ids []string
	for _, one := range reasons {
		ids = append(ids, one.ID+": "+one.Detail)
	}
	return strings.Join(ids, " | ")
}

func heads(fix *fixture) []string {
	return strings.Fields(fix.repo.Git("for-each-ref", "--format=%(refname:short)", "refs/heads"))
}

func TestMergedAndSquashMergedAreFinishedOwnWorkIsKept(t *testing.T) {
	fix := newFixture(t)
	fix.branch("merged", nil, "main")
	fix.branch("own", map[string]string{"b.txt": "mine\n"}, "main")
	fix.branch("squashed", map[string]string{"c.txt": "c\n", "a.txt": "two\n"}, "main")
	fix.squashOntoMain(map[string]string{"c.txt": "c\n", "a.txt": "two\n"})
	got := branchVerdicts(fix.plain(scope{}))
	if !got["merged"].Remove || got["merged"].Why.ID != whyMerged {
		t.Errorf("merged: %+v", got["merged"])
	}
	if !got["squashed"].Remove || got["squashed"].Why.ID != whyAddsNothing {
		t.Errorf("squashed: %+v", got["squashed"])
	}
	if got["own"].Remove || got["own"].Why.ID != whyOwnWork {
		t.Errorf("own: %+v", got["own"])
	}
	if _, listed := got["main"]; listed {
		t.Error("the default branch is listed")
	}
}

// The slices of a batch squashed into main add nothing to it, so tidy finds them finished; a slice
// whose line a later slice of the same batch rewrote does not merge cleanly into main, and is
// finished because the batch, still here and adding nothing to main, holds its member commit.
func TestTheSlicesOfASquashedBatchAreFinished(t *testing.T) {
	fix := newFixture(t)
	t.Setenv("HOME", t.TempDir())
	run := func(dir string, words ...string) {
		t.Helper()
		t.Chdir(dir)
		command, used, found := cli.Find(words)
		if !found {
			t.Fatalf("no jst %v", words)
		}
		var out bytes.Buffer
		if code := command.Run(words[used:], nil, &out, &out); code != 0 {
			t.Fatalf("jst %v: exit %d\n%s", words, code, out.String())
		}
	}
	batch := filepath.Join(fix.base, "int")
	run(fix.root, "batch", "new", "int", "--no-fetch", "--path", batch)
	fix.branch("one", map[string]string{"b.txt": "b\n"}, "main")
	fix.branch("two", map[string]string{"c.txt": "c\n"}, "main")
	fix.branch("line", map[string]string{"a.txt": "line\n"}, "main")
	run(batch, "batch", "add", "one")
	run(batch, "batch", "add", "two")
	run(batch, "batch", "add", "line")
	// Cut from the batch's tip, it rewrites the line `line` wrote.
	fix.branch("later", map[string]string{"a.txt": "later\n"}, "int")
	run(batch, "batch", "add", "later")
	t.Chdir(fix.root)
	fix.repo.Git("merge", "--squash", "int")
	fix.repo.Git("commit", "-qm", "the batch")
	fix.repo.Git("push", "-q", "origin", "main")
	got := branchVerdicts(fix.plain(scope{}))
	for _, name := range []string{"one", "two", "later"} {
		if !got[name].Remove || got[name].Why.ID != whyAddsNothing {
			t.Errorf("%s: %+v", name, got[name])
		}
	}
	if !got["line"].Remove || got["line"].Why.ID != whyBatchLanded {
		t.Errorf("line: %+v", got["line"])
	}
}

// jst runs a jst command in dir and gives its exit status and output.
func jst(t *testing.T, dir string, words ...string) (int, string) {
	t.Helper()
	t.Chdir(dir)
	command, used, found := cli.Find(words)
	if !found {
		t.Fatalf("no jst %v", words)
	}
	var out bytes.Buffer
	code := command.Run(words[used:], nil, &out, &out)
	return code, out.String()
}

// overlappingBatch is batch `int` (checked out at the returned path) of the slices `left` and
// `right`, which both rewrite a.txt from main: the batch resolves their conflict, so neither slice
// merges cleanly into main once the batch lands. The slices' tips are returned by name.
func (fix *fixture) overlappingBatch() (string, map[string]string) {
	t := fix.t
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	batch := filepath.Join(fix.base, "int")
	if code, out := jst(t, fix.root, "batch", "new", "int", "--no-fetch", "--path", batch); code != 0 {
		t.Fatalf("jst batch new: exit %d\n%s", code, out)
	}
	tips := map[string]string{
		"left":  fix.branch("left", map[string]string{"a.txt": "left\n", "l.txt": "l\n"}, "main"),
		"right": fix.branch("right", map[string]string{"a.txt": "right\n", "r.txt": "r\n"}, "main"),
	}
	if code, out := jst(t, batch, "batch", "add", "left", "--subject", "left"); code != 0 {
		t.Fatalf("jst batch add left: exit %d\n%s", code, out)
	}
	if code, out := jst(t, batch, "batch", "add", "right", "--subject", "right"); code != 1 || !strings.Contains(out, "conflict") {
		t.Fatalf("jst batch add right: want a conflict, exit %d\n%s", code, out)
	}
	write(t, filepath.Join(batch, "a.txt"), "left and right\n")
	fix.repo.GitIn(batch, "add", "a.txt")
	fix.repo.GitIn(batch, "commit", "-q", "--no-edit", "--cleanup=strip")
	t.Chdir(fix.root)
	return batch, tips
}

// landBatch lands batch int on main as one squash commit with message, and pushes it.
func (fix *fixture) landBatch(message string) {
	fix.t.Helper()
	fix.repo.Git("merge", "-q", "--squash", "int")
	fix.repo.Git("commit", "-qm", message)
	fix.repo.Git("push", "-q", "origin", "main")
	if fix.repo.Git("rev-parse", "main^{tree}") != fix.repo.Git("rev-parse", "int^{tree}") {
		fix.t.Fatal("main's tree is not the batch's")
	}
}

// A batch landed by a squash is known by its branch, while that is here: the squash's message
// carries member lines, but a revert in it names a commit that is not on main, so those lines are
// never read. With the batch branch gone the slices are kept, the safe direction.
func TestTheSlicesOfABatchSquashedWithLinesAndDeletedAreKept(t *testing.T) {
	fix := newFixture(t)
	batch, tips := fix.overlappingBatch()
	fix.landBatch("the batch\n\nBatch-member: left@" + tips["left"] + "\nBatch-member: right@" + tips["right"] + "\n")
	fix.repo.Git("worktree", "remove", batch)
	fix.repo.Git("branch", "-D", "int")
	for name, item := range branchVerdicts(fix.plain(scope{})) {
		if item.Remove || item.Why.ID != whyOwnWork {
			t.Errorf("%s: %+v", name, item)
		}
	}
}

// A batch landed by a squash with no member lines names its members while its branch is here,
// adding nothing to main: one sweep finds the overlapping slices and the batch finished, whatever
// the scope.
func TestTheSlicesOfALandedBatchBranchAreFinished(t *testing.T) {
	fix := newFixture(t)
	batch, tips := fix.overlappingBatch()
	fix.landBatch("the batch, without its member lines")
	found := fix.plain(scope{})
	got := branchVerdicts(found)
	for _, name := range []string{"left", "right"} {
		if !got[name].Remove || got[name].Why.ID != whyBatchLanded || !strings.Contains(got[name].Why.Detail, "batch int") ||
			!strings.Contains(got[name].Why.Detail, tips[name]) {
			t.Errorf("%s: %+v", name, got[name])
		}
	}
	if tree := treeVerdicts(found)["int"]; !tree.Remove || tree.Why.ID != whyAddsNothing {
		t.Errorf("the batch: %+v", tree)
	}
	if scoped := branchVerdicts(fix.plain(scope{branches: []string{"left"}})); !scoped["left"].Remove {
		t.Errorf("left, scoped: %+v", scoped["left"])
	}
	if failures, done := fix.fix(found); failures != 0 {
		t.Fatalf("failures %d: %+v", failures, done)
	}
	if left := heads(fix); slices.Contains(left, "left") || slices.Contains(left, "right") || slices.Contains(left, "int") {
		t.Errorf("left after --fix: %v", left)
	}
	if _, err := os.Stat(batch); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the batch's worktree: %v", err)
	}
}

// How batch int lands in revertedRight: squashed with its branch kept, or merged with its branch
// deleted or kept.
const (
	squashWithBatch      = "a squash, the batch branch kept"
	mergeCommit          = "a merge commit, the batch branch deleted"
	mergeCommitWithBatch = "a merge commit, the batch branch kept"
)

// landInt lands batch int (checked out at batch) as landing says.
func (fix *fixture) landInt(batch, landing string) {
	fix.t.Helper()
	if landing == squashWithBatch {
		fix.landBatch("the batch")
		return
	}
	fix.repo.Git("merge", "-q", "--no-ff", "-m", "the batch", "int")
	fix.repo.Git("push", "-q", "origin", "main")
	if landing == mergeCommit {
		fix.repo.Git("worktree", "remove", batch)
		fix.repo.Git("branch", "-D", "int")
	}
}

// A batch whose merge main reverted (`git revert -m 1`, a host's revert button) has not landed:
// its slices are kept whether its branch is gone or still here (merged, so read from main all the
// same). A revert of that revert lands them.
func TestTheSlicesOfABatchWhoseMergeWasRevertedAreKept(t *testing.T) {
	for _, landing := range []string{mergeCommit, mergeCommitWithBatch} {
		for _, reverts := range []int{1, 2} {
			fix := newFixture(t)
			batch, _ := fix.overlappingBatch()
			fix.landInt(batch, landing)
			fix.repo.Git("revert", "--no-edit", "-m", "1", "HEAD")
			if reverts == 2 {
				fix.repo.Git("revert", "--no-edit", "HEAD")
			}
			fix.repo.Git("push", "-q", "origin", "main")
			found := fix.plain(scope{})
			got := branchVerdicts(found)
			if landing == mergeCommitWithBatch {
				tree := treeVerdicts(found)["int"]
				if (reverts == 1 && (tree.Remove || tree.Why.ID != whyBatchUndone)) || (reverts == 2 && !tree.Remove) {
					t.Errorf("%d reverts, the batch: %+v", reverts, tree)
				}
			}
			for _, name := range []string{"left", "right"} {
				landed := got[name].Remove && got[name].Why.ID == whyBatchLanded
				kept := !got[name].Remove && got[name].Why.ID == whyOwnWork
				if (reverts == 1 && !kept) || (reverts == 2 && !landed) {
					t.Errorf("%s, %d reverts, %s: %+v", landing, reverts, name, got[name])
				}
			}
		}
	}
}

// A batch squashed into main and then reverted there adds something again. Without GitHub its
// slices are kept, and the reason says only GitHub could tell; with it, the pull request was
// merged but its squash (#7) is reverted on main, so they are kept as work of their own.
func TestTheSlicesOfASquashRevertedOnMainAreKept(t *testing.T) {
	fix := newFixture(t)
	fix.overlappingBatch()
	fix.landBatch(squashed7)
	fix.repo.Git("revert", "--no-edit", "HEAD")
	fix.repo.Git("push", "-q", "origin", "main")
	found := fix.plain(scope{})
	got := branchVerdicts(found)
	for _, name := range []string{"left", "right"} {
		if got[name].Remove || got[name].Why.ID != whyBatchUnknown {
			t.Errorf("%s without GitHub: %+v", name, got[name])
		}
	}
	if tree := treeVerdicts(found)["int"]; tree.Remove || tree.Why.ID != whyOwnWork {
		t.Errorf("the batch: %+v", tree)
	}
	github := fix.hub(map[string][]githubapi.PullRequest{"int": {merged(7, fix.repo.Git("rev-parse", "int"), "int")}}, nil, nil)
	found = fix.survey(fix.tidier(github, nobody), scope{fetch: true})
	got = branchVerdicts(found)
	for _, name := range []string{"left", "right"} {
		if got[name].Remove || got[name].Why.ID != whyOwnWork {
			t.Errorf("%s with GitHub: %+v", name, got[name])
		}
	}
	if tree := treeVerdicts(found)["int"]; tree.Remove || tree.Why.ID != whyBatchUndone || !strings.Contains(tree.Why.Detail, "#7") {
		t.Errorf("the batch with GitHub: %+v", tree)
	}
}

// A batch whose pull request was merged but whose landed commit is not on main (a rebase landing,
// an edited title) cannot be told landed: its slices and the batch are kept, and the reason says
// the landed commit of #7 was not found.
func TestABatchWhoseLandedCommitIsNotFoundIsKept(t *testing.T) {
	fix := newFixture(t)
	fix.overlappingBatch()
	fix.landBatch("the batch, its title edited\n\n* Batch: int\n")
	fix.repo.Commit("main moves on", map[string]string{"a.txt": "main moved on\n"})
	fix.repo.Git("push", "-q", "origin", "main")
	github := fix.hub(map[string][]githubapi.PullRequest{"int": {merged(7, fix.repo.Git("rev-parse", "int"), "int")}}, nil, nil)
	found := fix.survey(fix.tidier(github, nobody), scope{fetch: true})
	got := branchVerdicts(found)
	for _, name := range []string{"left", "right"} {
		if got[name].Remove || got[name].Why.ID != whyBatchUnknown || !strings.Contains(got[name].Why.Detail, "(#7)") {
			t.Errorf("%s: %+v", name, got[name])
		}
	}
	if tree := treeVerdicts(found)["int"]; tree.Remove || tree.Why.ID != whyBatchUnknown || !strings.Contains(tree.Why.Detail, "#7") {
		t.Errorf("the batch: %+v", tree)
	}
}

// Without GitHub, a batch nothing on main names (no `Batch: NAME`, no member line) is no more
// likely landed than any branch: its slices are work of their own, and no note is written.
func TestABatchNothingOnMainNamesIsNotAskedAbout(t *testing.T) {
	fix := newFixture(t)
	fix.overlappingBatch()
	fix.landBatch("something else (#7)")
	fix.repo.Commit("main moves on", map[string]string{"a.txt": "main moved on\n"})
	fix.repo.Git("push", "-q", "origin", "main")
	found := fix.plain(scope{})
	got := branchVerdicts(found)
	for _, name := range []string{"left", "right"} {
		if got[name].Remove || got[name].Why.ID != whyOwnWork {
			t.Errorf("%s: %+v", name, got[name])
		}
	}
	if slices.ContainsFunc(found.Notes, func(one note) bool { return one.ID == noteBatchUnknown }) {
		t.Errorf("notes: %+v", found.Notes)
	}
}

// squashed7 is the message a host writes for the squash of batch int's pull request #7: the title,
// then the batch's commit subjects as a list.
const squashed7 = "the batch (#7)\n\n* Batch: int\n* left\n* right\n"

// squashedThenBuiltOn is batch int squashed into main as pull request #7 (right's member commit
// reverted on the batch first, with revertRight), then main changing the lines the batch resolved:
// the batch branch neither is merged nor adds nothing any more.
func squashedThenBuiltOn(t *testing.T, revertRight bool) (*fixture, string) {
	fix := newFixture(t)
	batch, _ := fix.overlappingBatch()
	if revertRight {
		member := fix.repo.Git("log", "-1", "--format=%H", "--fixed-strings", "--grep=Batch-member: right@", "int")
		fix.repo.GitIn(batch, "revert", "--no-edit", member)
	}
	fix.landBatch(squashed7)
	fix.repo.Commit("main moves on", map[string]string{"a.txt": "main moved on\n"})
	fix.repo.Git("push", "-q", "origin", "main")
	return fix, batch
}

// A squashed batch main has built on since is known by its merged pull request: with GitHub its
// slices and the batch are finished, and one --fix removes them; without GitHub they are kept, and
// the reason and a note say GitHub could not be asked.
func TestASquashedBatchMainBuiltOnIsKnownByItsMergedPullRequest(t *testing.T) {
	fix, batch := squashedThenBuiltOn(t, false)
	found := fix.plain(scope{})
	got := branchVerdicts(found)
	for _, name := range []string{"left", "right"} {
		if got[name].Remove || got[name].Why.ID != whyBatchUnknown || !strings.Contains(got[name].Why.Detail, "GitHub") {
			t.Errorf("%s without GitHub: %+v", name, got[name])
		}
	}
	if !slices.ContainsFunc(found.Notes, func(one note) bool { return one.ID == noteBatchUnknown }) {
		t.Errorf("notes: %+v", found.Notes)
	}
	github := fix.hub(map[string][]githubapi.PullRequest{"int": {merged(7, fix.repo.Git("rev-parse", "int"), "int")}}, nil, nil)
	tidy := fix.tidier(github, nobody)
	found = fix.survey(tidy, scope{fetch: true})
	got = branchVerdicts(found)
	for _, name := range []string{"left", "right"} {
		if !got[name].Remove || got[name].Why.ID != whyBatchLanded || !strings.Contains(got[name].Why.Detail, "batch int") {
			t.Errorf("%s with GitHub: %+v", name, got[name])
		}
	}
	if tree := treeVerdicts(found)["int"]; !tree.Remove || tree.Why.ID != whyPullMerged {
		t.Errorf("the batch: %+v", tree)
	}
	var done []action
	if failures := tidy.fix(context.Background(), found, func(one action) { done = append(done, one) }); failures != 0 {
		t.Fatalf("failures %d: %+v", failures, done)
	}
	if left := heads(fix); slices.Contains(left, "left") || slices.Contains(left, "right") || slices.Contains(left, "int") {
		t.Errorf("left after --fix: %v", left)
	}
	if _, err := os.Stat(batch); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the batch's worktree: %v", err)
	}
}

// A batch whose pull request was closed without merging has not landed, and a slice reverted out of
// a batch whose pull request was merged has not either: both are kept as work of their own.
func TestABatchClosedUnmergedOrASliceRevertedOutOfItIsKept(t *testing.T) {
	fix, _ := squashedThenBuiltOn(t, false)
	closed := githubapi.PullRequest{Number: 7, State: "closed", HeadSHA: fix.repo.Git("rev-parse", "int"), Head: "int"}
	got := branchVerdicts(fix.survey(fix.tidier(fix.hub(map[string][]githubapi.PullRequest{"int": {closed}}, nil, nil), nobody),
		scope{fetch: true}))
	for _, name := range []string{"left", "right"} {
		if got[name].Remove || got[name].Why.ID != whyOwnWork {
			t.Errorf("closed unmerged, %s: %+v", name, got[name])
		}
	}

	fix, _ = squashedThenBuiltOn(t, true)
	github := fix.hub(map[string][]githubapi.PullRequest{"int": {merged(7, fix.repo.Git("rev-parse", "int"), "int")}}, nil, nil)
	got = branchVerdicts(fix.survey(fix.tidier(github, nobody), scope{fetch: true}))
	if !got["left"].Remove || got["left"].Why.ID != whyBatchLanded {
		t.Errorf("left: %+v", got["left"])
	}
	if got["right"].Remove || got["right"].Why.ID != whyOwnWork {
		t.Errorf("right, reverted out: %+v", got["right"])
	}
}

// revertedRight is the verdicts on the slices of batch int after right's member commit is reverted
// on the batch reverts times (0: not reverted; 2: that revert reverted), the batch landed as landing
// says.
func revertedRight(t *testing.T, reverts int, landing string) map[string]branchItem {
	fix := newFixture(t)
	batch, _ := fix.overlappingBatch()
	member := fix.repo.Git("log", "-1", "--format=%H", "--fixed-strings", "--grep=Batch-member: right@", "int")
	for count := range reverts {
		target := member
		if count > 0 {
			target = "HEAD"
		}
		fix.repo.GitIn(batch, "revert", "--no-edit", target)
	}
	fix.landInt(batch, landing)
	return branchVerdicts(fix.plain(scope{}))
}

// A slice reverted out of its batch, as `jst batch add` advises for a rewritten slice, is kept
// whether the batch was squashed (its branch here) or merged (the member commit and its revert
// both on main); a revert of that revert puts it back, and it is finished.
func TestASliceRevertedOutOfItsBatchIsKeptUntilTheRevertIsReverted(t *testing.T) {
	for _, landing := range []string{squashWithBatch, mergeCommit} {
		got := revertedRight(t, 1, landing)
		if !got["left"].Remove {
			t.Errorf("%s, left: %+v", landing, got["left"])
		}
		if got["right"].Remove || got["right"].Why.ID != whyOwnWork {
			t.Errorf("%s, right reverted: %+v", landing, got["right"])
		}
		got = revertedRight(t, 2, landing)
		if !got["right"].Remove || got["right"].Why.ID != whyBatchLanded {
			t.Errorf("%s, right's revert reverted: %+v", landing, got["right"])
		}
	}
}

// A batch landed by a merge commit: its overlapping slices, not reverted, are finished.
func TestTheSlicesOfABatchLandedByAMergeAreFinished(t *testing.T) {
	got := revertedRight(t, 0, mergeCommit)
	for _, name := range []string{"left", "right"} {
		if !got[name].Remove || got[name].Why.ID != whyBatchLanded || !strings.Contains(got[name].Why.Detail, "merged into") {
			t.Errorf("%s: %+v", name, got[name])
		}
	}
}

// A slice added twice is finished only while both its member commits are in effect: with either
// one reverted on the batch it is kept, though the other one's work is on main.
func TestASliceAddedTwiceWithOneMemberCommitRevertedIsKept(t *testing.T) {
	for _, undone := range []string{"first", "second"} {
		for _, landing := range []string{squashWithBatch, mergeCommit} {
			fix := newFixture(t)
			batch, _ := fix.overlappingBatch()
			first := fix.repo.Git("log", "-1", "--format=%H", "--fixed-strings", "--grep=Batch-member: right@", "int")
			fix.commitOn("right", "more-right", map[string]string{"r2.txt": "r2\n"})
			if code, out := jst(t, batch, "batch", "add", "right"); code != 0 {
				t.Fatalf("jst batch add right again: exit %d\n%s", code, out)
			}
			t.Chdir(fix.root)
			target := fix.repo.Git("rev-parse", "int")
			if undone == "first" {
				target = first
			}
			fix.repo.GitIn(batch, "revert", "--no-edit", target)
			fix.landInt(batch, landing)
			got := branchVerdicts(fix.plain(scope{}))
			if got["right"].Remove || got["right"].Why.ID != whyOwnWork {
				t.Errorf("%s reverted, %s: right: %+v", undone, landing, got["right"])
			}
			if !got["left"].Remove {
				t.Errorf("%s reverted, %s: left: %+v", undone, landing, got["left"])
			}
		}
	}
}

// A slice with a commit past the tip its member line names is kept, and so is one whose worktree
// has edits.
func TestASliceMovedOnOrDirtyAfterItsBatchLandedIsKept(t *testing.T) {
	fix := newFixture(t)
	fix.overlappingBatch()
	fix.landBatch("the batch")
	fix.commitOn("left", "more-left", map[string]string{"later.txt": "later\n"})
	right := filepath.Join(fix.base, "wt-right")
	fix.repo.Git("worktree", "add", "-q", right, "right")
	write(t, filepath.Join(right, "r.txt"), "edited\n")
	found := fix.plain(scope{})
	if left := branchVerdicts(found)["left"]; left.Remove || left.Why.ID != whyOwnWork {
		t.Errorf("left: %+v", left)
	}
	tree := treeVerdicts(found)["wt-right"]
	if tree.Remove || tree.Why.ID != whyBatchLanded || !slices.ContainsFunc(tree.Keep, func(one reason) bool { return one.ID == whyUncommitted }) {
		t.Errorf("right's worktree: %+v", tree)
	}
	if item := branchVerdicts(found)["right"]; item.Remove {
		t.Errorf("right: %+v", item)
	}
}

func TestMergedIntoTheLocalMainBeforeThePushIsFinished(t *testing.T) {
	fix := newFixture(t)
	fix.branch("landed", map[string]string{"l.txt": "l\n"}, "main")
	fix.branch("squashed-here", map[string]string{"m.txt": "m\n"}, "main")
	fix.branch("pending", map[string]string{"n.txt": "n\n"}, "main")
	fix.repo.Git("merge", "-q", "--ff-only", "landed")
	fix.repo.Commit("squash here, not pushed", map[string]string{"m.txt": "m\n"})
	got := branchVerdicts(fix.survey(fix.tidier(nil, nobody), scope{}))
	for _, name := range []string{"landed", "squashed-here"} {
		if !got[name].Remove || !strings.Contains(got[name].Why.Detail, "refs/heads/main") {
			t.Errorf("%s: %+v", name, got[name])
		}
	}
	if got["pending"].Remove {
		t.Errorf("pending: %+v", got["pending"])
	}
}

func TestWorkTakenBackIsNotFinished(t *testing.T) {
	fix := newFixture(t)
	fix.branch("taken-back", map[string]string{"a.txt": "two\n"}, "main")
	fix.commitOn("taken-back", "tb", map[string]string{"a.txt": "one\n"})
	fix.squashOntoMain(map[string]string{"d.txt": "d\n"})
	if got := branchVerdicts(fix.plain(scope{}))["taken-back"]; got.Remove {
		t.Errorf("work done and taken back is finished: %+v", got)
	}
}

func TestGitHubMergedPullRequestWithThisTip(t *testing.T) {
	fix := newFixture(t)
	tip := fix.branch("feature", map[string]string{"e.txt": "e\n"}, "main")
	fix.squashOntoMain(map[string]string{"e.txt": "e\n"})
	fix.squashOntoMain(map[string]string{"e.txt": "rewritten later on main\n"})
	github := fix.hub(map[string][]githubapi.PullRequest{"feature": {merged(7, tip, "")}}, nil, nil)
	got := branchVerdicts(fix.survey(fix.tidier(github, nobody), scope{}))["feature"]
	if !got.Remove || got.Why.ID != whyPullMerged || !strings.Contains(got.Why.Detail, "#7") {
		t.Errorf("feature: %+v", got)
	}
}

// binding is the cards branch is bound to, joined by commas ("" for none).
func (fix *fixture) binding(branch string) string {
	fix.t.Helper()
	ids, err := cardbinding.Cards(context.Background(), repo{dir: fix.root}.git(), branch)
	if err != nil {
		fix.t.Fatal(err)
	}
	return strings.Join(ids, ",")
}

// bind binds branch to cards, as `jst start branch --card ID` does.
func (fix *fixture) bind(branch string, ids ...string) {
	fix.t.Helper()
	if err := cardbinding.Set(context.Background(), repo{dir: fix.root}.git(), branch, ids); err != nil {
		fix.t.Fatal(err)
	}
}

func TestWhatPrLandLeavesIsRemovedByFix(t *testing.T) {
	// W-019: pr-land merges on GitHub, deletes only the remote branch and leaves the local one.
	fix := newFixture(t)
	tip := fix.branch("landed", map[string]string{"e.txt": "e\n"}, "main")
	fix.repo.Git("push", "-q", "-u", "origin", "landed")
	fix.squashOntoMain(map[string]string{"e.txt": "e\n"})
	fix.squashOntoMain(map[string]string{"e.txt": "changed on main afterwards\n"})
	fix.repo.Git("push", "-q", "origin", ":refs/heads/landed")
	fix.bind("landed", "T-1") // as `jst start landed --card T-1` binds it
	tidy := fix.tidier(fix.hub(map[string][]githubapi.PullRequest{"landed": {merged(7, tip, "")}}, nil, nil), nobody)
	found := fix.survey(tidy, scope{})
	var done []action
	if failures := tidy.fix(context.Background(), found, func(one action) { done = append(done, one) }); failures != 0 {
		t.Fatalf("failures %d: %+v", failures, done)
	}
	if slices.Contains(heads(fix), "landed") {
		t.Errorf("landed is still there: %+v", done)
	}
	if listed := fix.binding("landed"); listed != "" {
		t.Errorf("the card binding outlived its branch: %q", listed)
	}
}

// Where the clone folds case, a branch whose worktree's HEAD spells it otherwise is checked out there,
// and --branch may spell it otherwise too.
func TestABranchIsCheckedOutUnderAnySpellingWhereCaseFolds(t *testing.T) {
	fix := newFixture(t)
	fix.repo.Git("config", "core.ignorecase", "true")
	place := fix.add("Done-Work", map[string]string{"d.txt": "d\n"})
	fix.repo.Git("-C", place, "symbolic-ref", "HEAD", "refs/heads/done-work")
	for _, wanted := range []scope{{}, {branches: []string{"DONE-work"}}} {
		found := fix.plain(wanted)
		if len(found.Branches) != 1 || found.Branches[0].Name != "Done-Work" || found.Branches[0].Remove || found.Branches[0].Why.ID != whyCheckedOut {
			t.Errorf("%v: %+v", wanted.branches, found.Branches)
		}
	}
}

// The binding of a branch deleted without jst stays for one made again under its name, until a
// `jst tidy --fix` of the whole clone; one scoped to a branch or a worktree touches no other binding,
// and a branch made again between the sweep's list and its removal keeps its own.
func TestASweepRemovesTheBindingsOfGoneBranches(t *testing.T) {
	fix := newFixture(t)
	fix.branch("other", map[string]string{"o.txt": "o\n"}, "main")
	sweep := func(wanted scope, failed int) (*report, []action) {
		t.Helper()
		tidy := fix.tidier(nil, nobody)
		var done []action
		found := fix.survey(tidy, wanted)
		if failures := tidy.fix(context.Background(), found, func(one action) { done = append(done, one) }); failures != failed {
			t.Fatalf("failures %d: %+v", failures, done)
		}
		return found, done
	}
	noted := func(found *report) bool {
		return slices.ContainsFunc(found.Notes, func(one note) bool { return one.ID == noteBindings && strings.HasSuffix(one.Detail, ": gone") })
	}
	fix.repo.Git("branch", "gone")
	fix.bind("gone", "T-1")
	fix.repo.Git("branch", "-D", "gone")

	if found, done := sweep(scope{branches: []string{"other"}}, 0); len(done) != 0 || noted(found) || fix.binding("gone") != "T-1" {
		t.Fatalf("a scoped sweep: %+v %+v, binding %q", found.Notes, done, fix.binding("gone"))
	}

	saved := revisitingBinding
	t.Cleanup(func() { revisitingBinding = saved })
	revisitingBinding = func(branch string) { fix.repo.Git("branch", branch, "other") } // unfinished work, so kept
	found, done := sweep(scope{}, 0)
	revisitingBinding = saved
	if len(done) != 0 || !noted(found) || fix.binding("gone") != "T-1" {
		t.Fatalf("a branch made again during the sweep: %+v %+v, binding %q", found.Notes, done, fix.binding("gone"))
	}
	if found, done := sweep(scope{}, 0); len(done) != 0 || noted(found) || fix.binding("gone") != "T-1" {
		t.Fatalf("the branch is there: %+v %+v, binding %q", found.Notes, done, fix.binding("gone"))
	}

	fix.repo.Git("branch", "-D", "gone")
	if _, done := sweep(scope{}, 0); len(done) != 1 || done[0].ID != didUnbind || done[0].Target != "gone" {
		t.Fatalf("the sweep: %+v", done)
	}
	fix.repo.Git("branch", "gone", "other")
	if got := fix.binding("gone"); got != "" {
		t.Fatalf("made again after the sweep, bound to %q", got)
	}
}

// A start of a name tidy is deleting waits for tidy's lock of the name, so tidy never
// removes the new branch's binding: tidy is paused after the ref is gone, the start of the name
// must not get past the lock, and once tidy is done the new binding is there.
func TestAStartOfTheNameWaitsForTidyAndKeepsItsBinding(t *testing.T) {
	fix := newFixture(t)
	t.Chdir(fix.root)
	t.Setenv("HOME", t.TempDir())
	fix.squashOntoMain(map[string]string{
		"jackstay.json":          `{"jackstay_schema": 5, "cards": {"dir": "docs/cards", "id": "T-[0-9]+", "unit": "pr", "since": "2026-01-01"}}`,
		"docs/cards/T-9-next.md": "---\n{\"id\": \"T-9\", \"state\": \"active\"}\n---\n# Next\n",
	})
	tip := fix.branch("landed", map[string]string{"e.txt": "e\n"}, "main")
	fix.repo.Git("push", "-q", "-u", "origin", "landed")
	fix.squashOntoMain(map[string]string{"e.txt": "e\n"})
	fix.repo.Git("push", "-q", "origin", ":refs/heads/landed")
	fix.bind("landed", "T-1")
	start, _, found := cli.Find([]string{"start"})
	if !found {
		t.Fatal("no jst start")
	}
	saved, savedWaiting := refDeleted, cardbinding.LockWaiting
	t.Cleanup(func() { refDeleted, cardbinding.LockWaiting = saved, savedWaiting })
	waiting := make(chan string, 1)
	cardbinding.LockWaiting = func(name string) {
		select {
		case waiting <- name:
		default:
		}
	}
	started := make(chan string, 1)
	refDeleted = func(name string) {
		go func() {
			var out bytes.Buffer
			code := start.Run([]string{name, "--no-fetch", "--card", "T-9", "--path", filepath.Join(fix.base, "again")}, nil, &out, &out)
			started <- strconv.Itoa(code) + " " + out.String()
		}()
		// Tidy goes on only once the start waits for the lock it holds; a start that got past the
		// lock (none) would end first.
		select {
		case name := <-waiting:
			if name != "landed" {
				t.Errorf("a start waited for %q", name)
			}
		case got := <-started:
			t.Errorf("the start did not wait for tidy's lock: %s", got)
			started <- got
		}
	}
	tidy := fix.tidier(fix.hub(map[string][]githubapi.PullRequest{"landed": {merged(7, tip, "")}}, nil, nil), nobody)
	var done []action
	if failures := tidy.fix(context.Background(), fix.survey(tidy, scope{}), func(one action) { done = append(done, one) }); failures != 0 {
		t.Fatalf("failures %d: %+v", failures, done)
	}
	if got := <-started; !strings.HasPrefix(got, "0 ") || !strings.Contains(got, "work for T-9") {
		t.Fatalf("the start: %s", got)
	}
	if got := fix.binding("landed"); got != "T-9" {
		t.Fatalf("the new branch's binding became %q", got)
	}
}

// A clone has one `jst tidy --fix` at a time, survey to last removal: a second one waits, so no
// other sweep can free a path the first has judged and let a start make a worktree there before
// the first removes it. The first is paused before its last look at the worktree; the second must
// wait for it, and then finds nothing left to remove.
func TestASecondTidyFixWaitsForTheFirst(t *testing.T) {
	fix := newFixture(t)
	t.Chdir(fix.root)
	place := fix.add("done", nil)
	fix.bind("done", "T-1")
	savedTree, savedWaiting := revisitingTree, fixWaiting
	t.Cleanup(func() { revisitingTree, fixWaiting = savedTree, savedWaiting })
	waiting := make(chan struct{}, 1)
	fixWaiting = func() {
		select {
		case waiting <- struct{}{}:
		default:
		}
	}
	type ended struct {
		code   int
		stdout string
		stderr string
	}
	second := make(chan ended, 1)
	sweep := func() ended {
		var stdout, stderr bytes.Buffer
		code := fix.tidier(nil, nobody).main(context.Background(), request{fix: true, noFetch: true, noGitHub: true, dir: fix.root}, &stdout, &stderr)
		return ended{code, stdout.String(), stderr.String()}
	}
	revisitingTree = func(string) {
		revisitingTree = savedTree
		go func() { second <- sweep() }()
		select {
		case <-waiting:
		case got := <-second:
			t.Errorf("the second sweep did not wait for the first: %+v", got)
			second <- got
		}
	}
	first := sweep()
	if first.code != 0 || !strings.Contains(first.stdout, "deleted branch done") {
		t.Fatalf("the first sweep: %+v", first)
	}
	got := <-second
	if got.code != 0 || !strings.Contains(got.stderr, "waiting for another `jst tidy --fix` of this clone") ||
		strings.Contains(got.stdout, "REMOVE") || strings.Contains(got.stdout, "removed") {
		t.Fatalf("the second sweep: %+v", got)
	}
	if _, err := os.Stat(place); err == nil || slices.Contains(heads(fix), "done") {
		t.Fatal("the worktree or the branch is still there")
	}
	if listed := fix.binding("done"); listed != "" {
		t.Fatalf("the binding outlived its branch: %q", listed)
	}
}

func TestGitHubCommitsAfterTheMergeOrAnOpenPullRequestKeepIt(t *testing.T) {
	fix := newFixture(t)
	old := fix.branch("later", map[string]string{"g.txt": "g\n"}, "main")
	fix.commitOn("later", "lt", map[string]string{"h.txt": "after the merge\n"})
	fix.branch("open", map[string]string{"i.txt": "i\n"}, "main")
	github := fix.hub(map[string][]githubapi.PullRequest{"later": {merged(8, old, "")}, "open": {opened(9)}}, nil, nil)
	got := branchVerdicts(fix.survey(fix.tidier(github, nobody), scope{}))
	if got["later"].Remove || got["later"].Why.ID != whyAfterMerged || !strings.Contains(got["later"].Why.Detail, "commits that are not in it") {
		t.Errorf("later: %+v", got["later"])
	}
	if got["open"].Remove || got["open"].Why.ID != whyPullOpen || !strings.Contains(got["open"].Why.Detail, "#9 is open") {
		t.Errorf("open: %+v", got["open"])
	}
}

func TestABranchOfAnotherNameHoldingAMergedTipIsFinished(t *testing.T) {
	fix := newFixture(t)
	tip := fix.branch("feature", map[string]string{"e.txt": "e\n"}, "main")
	fix.repo.Git("branch", "pr-7", tip)
	fix.squashOntoMain(map[string]string{"e.txt": "e\n"})
	fix.squashOntoMain(map[string]string{"e.txt": "rewritten later on main\n"})
	pulls := []githubapi.PullRequest{merged(7, tip, "feature")}
	github := fix.hub(map[string][]githubapi.PullRequest{"feature": pulls}, map[string][]githubapi.PullRequest{tip: pulls}, nil)
	got := branchVerdicts(fix.survey(fix.tidier(github, nobody), scope{}))["pr-7"]
	if !got.Remove || !strings.Contains(got.Why.Detail, "#7 (from feature) was merged with this very tip") {
		t.Errorf("pr-7: %+v", got)
	}
}

func TestATipHeldByAnOpenPullRequestKeepsIt(t *testing.T) {
	fix := newFixture(t)
	tip := fix.branch("copy", map[string]string{"o.txt": "o\n"}, "main")
	held := []githubapi.PullRequest{merged(7, tip, ""), {Number: 8, State: "open", HeadSHA: "x"}}
	github := fix.hub(nil, map[string][]githubapi.PullRequest{tip: held}, nil)
	got := branchVerdicts(fix.survey(fix.tidier(github, nobody), scope{}))["copy"]
	if got.Remove || got.Why.ID != whySearchOpen || !strings.Contains(got.Why.Detail, "#8 holds this tip and is open") {
		t.Errorf("copy: %+v", got)
	}
}

func TestATipMergedUnderAnotherHeadWithMoreHereIsKept(t *testing.T) {
	fix := newFixture(t)
	old := fix.branch("grown", map[string]string{"p.txt": "p\n"}, "main")
	fix.commitOn("grown", "gr", map[string]string{"q.txt": "after\n"})
	github := fix.hub(nil, map[string][]githubapi.PullRequest{old: {merged(7, old, "")}}, nil)
	if got := branchVerdicts(fix.survey(fix.tidier(github, nobody), scope{}))["grown"]; got.Remove {
		t.Errorf("grown: %+v", got)
	}
}

func TestAFailedSearchByTipKeepsItAndIsSaid(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
		note string
	}{
		{"failed", errors.New("GitHub answered 502"), noteSearchFailed},
		{"rate limited", &githubapi.RateLimitedError{Until: time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)}, noteSearchRefused},
	} {
		t.Run(test.name, func(t *testing.T) {
			fix := newFixture(t)
			fix.branch("lonely", map[string]string{"r.txt": "r\n"}, "main")
			found := fix.survey(fix.tidier(fix.hub(nil, nil, test.err), nobody), scope{})
			if got := branchVerdicts(found)["lonely"]; got.Remove || got.Why.ID != whySearchUnknown {
				t.Errorf("lonely: %+v", got)
			}
			if !slices.ContainsFunc(found.Notes, func(said note) bool {
				return said.ID == test.note && strings.Contains(said.Detail, "lonely")
			}) {
				t.Errorf("notes: %+v", found.Notes)
			}
		})
	}
}

func TestGitHubFailingIsNotFinishedAndIsSaid(t *testing.T) {
	// Also "rows of another shape": githubapi decodes them, and an answer it
	// cannot decode is an error like any other.
	fix := newFixture(t)
	fix.branch("merged", nil, "main")
	fix.branch("feature", map[string]string{"e.txt": "e\n"}, "main")
	fake := githubfake.New()
	fake.OnPullRequestsByHead("o:merged", "all", githubfake.Fail[[]githubapi.PullRequest](&githubapi.GraphQLError{Messages: []string{"odd"}}))
	fake.OnPullRequestsByHead("o:feature", "all", githubfake.Fail[[]githubapi.PullRequest](errors.New("502")))
	found := fix.survey(fix.tidier(&hub{client: fake, owner: "o"}, nobody), scope{})
	got := branchVerdicts(found)
	for _, name := range []string{"merged", "feature"} {
		if got[name].Remove || got[name].Why.ID != whyGitHubUnknown {
			t.Errorf("%s: %+v", name, got[name])
		}
		if !slices.ContainsFunc(found.Notes, func(said note) bool { return said.ID == noteGitHubFailed && strings.Contains(said.Detail, name) }) {
			t.Errorf("no note for %s: %+v", name, found.Notes)
		}
	}
}

func TestAnOpenPullRequestKeepsEvenAMergedBranch(t *testing.T) {
	fix := newFixture(t)
	fix.branch("merged-but-open", nil, "main")
	github := fix.hub(map[string][]githubapi.PullRequest{"merged-but-open": {{Number: 3, State: "open", HeadSHA: "x"}}}, nil, nil)
	if got := branchVerdicts(fix.survey(fix.tidier(github, nobody), scope{}))["merged-but-open"]; got.Remove || got.Why.ID != whyPullOpen {
		t.Errorf("merged-but-open: %+v", got)
	}
}

func TestGitHubUnavailableIsSaidAndKeepsWhatOnlyItCouldShow(t *testing.T) {
	fix := newFixture(t)
	tip := fix.branch("feature", map[string]string{"e.txt": "e\n"}, "main")
	fix.squashOntoMain(map[string]string{"e.txt": "e\n"})
	fix.squashOntoMain(map[string]string{"e.txt": "rewritten later on main\n"})
	tidy := fix.tidier(nil, nobody)
	tidy.noGitHub = false
	tidy.connect = func(context.Context, string, config.Config) (*hub, string, error) {
		return nil, "", &githubapi.AccountMissingError{}
	}
	found := fix.survey(tidy, scope{})
	if got := branchVerdicts(found)["feature"]; got.Remove {
		t.Errorf("feature (%s) finished without GitHub: %+v", tip, got)
	}
	if !slices.ContainsFunc(found.Notes, func(said note) bool {
		return said.ID == noteGitHubMissing && strings.Contains(said.Detail, "github.account")
	}) {
		t.Errorf("notes: %+v", found.Notes)
	}
}

func TestADefaultBranchWithASlashIsTheDefaultBranch(t *testing.T) {
	fix := newFixture(t)
	fix.repo.Git("checkout", "-q", "-b", "release/stable")
	fix.repo.Git("push", "-q", "-u", "origin", "release/stable")
	fix.repo.Git("remote", "set-head", "origin", "release/stable")
	fix.repo.Git("checkout", "-q", "main")
	found := fix.survey(fix.tidier(nil, nobody), scope{})
	if found.Default != "refs/remotes/origin/release/stable" {
		t.Errorf("default %q", found.Default)
	}
	if _, listed := branchVerdicts(found)["release/stable"]; listed {
		t.Error("the default branch is listed")
	}
}

func TestABranchThatMovedAfterTheSurveyIsKept(t *testing.T) {
	// The re-judgement before removal: a commit made between the report and --fix calls it off.
	fix := newFixture(t)
	fix.branch("merged", nil, "main")
	found := fix.plain(scope{})
	if !branchVerdicts(found)["merged"].Remove {
		t.Fatalf("merged: %+v", branchVerdicts(found)["merged"])
	}
	fix.commitOn("merged", "late", map[string]string{"late.txt": "committed after the survey\n"})
	failures, done := fix.fix(found)
	if failures != 1 || exitFor(failures) != 1 {
		t.Errorf("failures %d: %+v", failures, done)
	}
	if !slices.Contains(heads(fix), "merged") {
		t.Error("merged was deleted")
	}
	if !slices.ContainsFunc(done, func(one action) bool { return one.ID == didKeepBranch && one.Target == "merged" }) {
		t.Errorf("done: %+v", done)
	}
}

func TestABranchCheckedOutInANewWorktreeAfterTheSurveyIsKept(t *testing.T) {
	fix := newFixture(t)
	fix.branch("merged", nil, "main")
	found := fix.plain(scope{})
	place := filepath.Join(fix.base, "new-home")
	fix.repo.Git("worktree", "add", "-q", place, "merged")
	failures, done := fix.fix(found)
	if failures != 1 {
		t.Errorf("failures %d: %+v", failures, done)
	}
	if !slices.Contains(heads(fix), "merged") {
		t.Error("merged was deleted")
	}
	if _, err := os.Stat(place); err != nil {
		t.Error(err)
	}
	if !slices.ContainsFunc(done, func(one action) bool { return strings.Contains(one.Detail, "checked out in") }) {
		t.Errorf("done: %+v", done)
	}
}

func TestFixDeletesOnlyWhatIsFinished(t *testing.T) {
	fix := newFixture(t)
	fix.branch("merged", nil, "main")
	fix.branch("own", map[string]string{"b.txt": "mine\n"}, "main")
	failures, done := fix.fix(fix.plain(scope{}))
	if failures != 0 {
		t.Errorf("failures %d: %+v", failures, done)
	}
	if got := heads(fix); !slices.Equal(got, []string{"main", "own"}) {
		t.Errorf("heads %v", got)
	}
	if !slices.ContainsFunc(done, func(one action) bool { return one.ID == didDeleteBranch && one.Target == "merged" }) {
		t.Errorf("done: %+v", done)
	}
}

func TestAFailedFetchIsSaidAndJudgedOnTheRefsAsTheyWere(t *testing.T) {
	fix := newFixture(t)
	fix.branch("merged", nil, "main")
	fix.repo.Git("remote", "set-url", "origin", filepath.Join(fix.base, "gone.git"))
	found := fix.plain(scope{})
	if !slices.ContainsFunc(found.Notes, func(said note) bool { return said.ID == noteFetchFailed }) {
		t.Errorf("notes: %+v", found.Notes)
	}
	if !branchVerdicts(found)["merged"].Remove {
		t.Errorf("merged: %+v", branchVerdicts(found)["merged"])
	}
}

func TestAFinishedCleanWorktreeGoesWithItsBranch(t *testing.T) {
	fix := newFixture(t)
	place := fix.add("done", nil)
	for _, folder := range []string{".build/x", ".omc/state"} {
		if err := os.MkdirAll(filepath.Join(place, folder), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	found := fix.plain(scope{})
	if got := treeVerdicts(found)["wt-done"]; !got.Remove {
		t.Fatalf("wt-done: %s", keepIDs(got.Keep))
	}
	if failures, done := fix.fix(found); failures != 0 {
		t.Fatalf("failures %d: %+v", failures, done)
	}
	if _, err := os.Stat(place); !os.IsNotExist(err) {
		t.Errorf("the worktree is still there: %v", err)
	}
	if slices.Contains(heads(fix), "done") {
		t.Error("the branch is still there")
	}
}

func TestWhatWouldBeLostKeepsTheWorktreeAndItsBranch(t *testing.T) {
	fix := newFixture(t)
	dirty := fix.add("dirty", nil)
	write(t, filepath.Join(dirty, "new.txt"), "untracked\n")
	changed := fix.add("changed", nil)
	write(t, filepath.Join(changed, "a.txt"), "edited\n")
	locked := fix.add("locked", nil)
	fix.repo.Git("worktree", "lock", locked)
	own := fix.add("own", map[string]string{"b.txt": "b\n"})
	found := fix.plain(scope{})
	got := treeVerdicts(found)
	for name, want := range map[string]string{"wt-dirty": whyUncommitted, "wt-changed": whyUncommitted,
		"wt-locked": whyLocked, "wt-own": whyOwnWork} {
		if !slices.ContainsFunc(got[name].Keep, func(one reason) bool { return one.ID == want }) || got[name].Remove {
			t.Errorf("%s: want %s, got %s", name, want, keepIDs(got[name].Keep))
		}
	}
	if !strings.Contains(keepIDs(got["wt-dirty"].Keep), "untracked") {
		t.Errorf("details: %s", keepIDs(got["wt-dirty"].Keep))
	}
	for _, item := range found.Branches {
		if item.Remove {
			t.Errorf("branch %s marked for removal", item.Name)
		}
	}
	if failures, done := fix.fix(found); failures != 0 {
		t.Errorf("failures %d: %+v", failures, done)
	}
	for _, place := range []string{dirty, changed, locked, own} {
		if _, err := os.Stat(place); err != nil {
			t.Error(err)
		}
	}
}

func TestAnIgnoredFileWrittenAfterTheSurveyKeepsTheWorktree(t *testing.T) {
	fix := newFixture(t)
	write(t, filepath.Join(fix.root, "jackstay.json"), `{"jackstay_schema": 5, "paths": {"classes": {".omc/vault": "keep"}}}`)
	place := fix.add("done", nil)
	found := fix.plain(scope{})
	if !treeVerdicts(found)["wt-done"].Remove {
		t.Fatalf("wt-done: %s", keepIDs(treeVerdicts(found)["wt-done"].Keep))
	}
	write(t, filepath.Join(place, ".omc", "vault", "key"), "written later\n")
	failures, done := fix.fix(found)
	if failures != 1 || !slices.ContainsFunc(done, func(one action) bool { return one.ID == didKeepTree }) {
		t.Errorf("failures %d: %+v", failures, done)
	}
	if _, err := os.Stat(place); err != nil {
		t.Error(err)
	}
	if !slices.Contains(heads(fix), "done") {
		t.Error("the branch was deleted")
	}
}

func TestEditsGitWasToldNotToSeeKeepTheWorktree(t *testing.T) {
	for _, flag := range []string{"--skip-worktree", "--assume-unchanged"} {
		t.Run(flag, func(t *testing.T) {
			fix := newFixture(t)
			place := fix.add("hidden", nil)
			write(t, filepath.Join(place, "a.txt"), "a hidden local edit\n")
			fix.repo.GitIn(place, "update-index", flag, "a.txt")
			if status := fix.repo.GitIn(place, "status", "--porcelain"); status != "" {
				t.Fatalf("status shows %q", status)
			}
			got := treeVerdicts(fix.plain(scope{}))["wt-hidden"]
			if got.Remove || !strings.Contains(keepIDs(got.Keep), whyHiddenEdits) {
				t.Errorf("wt-hidden: %s", keepIDs(got.Keep))
			}
		})
	}
}

// A finished worktree's salvage and unclassified ignored files go into one kept trash entry, with
// their layout, before the worktree is removed; its disposable ones go with it. The entry puts them
// back where they were, whatever trash.keep says.
func TestTidySalvagesIntoTheTrashAndRemovesTheWorktree(t *testing.T) {
	fix := newFixture(t)
	t.Setenv("JACKSTAY_HOME", t.TempDir())
	place := fix.add("done", nil)
	write(t, filepath.Join(place, ".env"), "TOKEN=local\n")
	write(t, filepath.Join(place, ".omc", "plans", "next.md"), "a plan\n")
	write(t, filepath.Join(place, ".omc", "state", "s.json"), "{}\n")
	write(t, filepath.Join(place, "Pkg", ".build", "out"), "x\n")
	found := fix.plain(scope{})
	got := treeVerdicts(found)["wt-done"]
	if !got.Remove {
		t.Fatalf("wt-done: %s", keepIDs(got.Keep))
	}
	var salvage []string
	for _, one := range got.Salvage {
		salvage = append(salvage, one.Path+" "+one.Class)
	}
	slices.Sort(salvage)
	if !slices.Equal(salvage, []string{".env unclassified", ".omc/plans salvage"}) {
		t.Errorf("salvage %v", salvage)
	}
	if !slices.Contains(got.Disposable, "Pkg/.build") || !slices.Contains(got.Disposable, ".omc/state") {
		t.Errorf("disposable %v", got.Disposable)
	}
	var shown bytes.Buffer
	show(found, &shown)
	if !strings.Contains(shown.String(), "salvages 2 into jst trash first") || !strings.Contains(shown.String(), ".env (unclassified, 1 KB)") ||
		!strings.Contains(shown.String(), "removes 2 disposable") {
		t.Errorf("shown:\n%s", shown.String())
	}
	failures, done := fix.fix(found)
	if failures != 0 || !slices.ContainsFunc(done, func(one action) bool { return one.ID == didSalvage }) {
		t.Fatalf("failures %d: %+v", failures, done)
	}
	if _, err := os.Stat(place); !os.IsNotExist(err) {
		t.Fatalf("the worktree is still there: %v", err)
	}
	folder, err := trash.Folder()
	if err != nil {
		t.Fatal(err)
	}
	entries := trash.Entries(folder)
	if len(entries) != 1 || entries[0].Via != "tidy" || entries[0].Path != place {
		t.Fatalf("entries %+v (done %+v)", entries, done)
	}
	var out, errs bytes.Buffer
	if code := trash.Command([]string{"restore", entries[0].ID}, nil, &out, &errs); code != 0 {
		t.Fatalf("restore: %d %s", code, errs.String())
	}
	for name, want := range map[string]string{".env": "TOKEN=local\n", ".omc/plans/next.md": "a plan\n"} {
		if data, err := os.ReadFile(filepath.Join(place, filepath.FromSlash(name))); err != nil || string(data) != want {
			t.Errorf("%s: %q, %v", name, data, err)
		}
	}
	if _, err := os.Stat(filepath.Join(place, ".omc", "state")); !os.IsNotExist(err) {
		t.Errorf("disposable state came back: %v", err)
	}
}

// More to salvage than paths.salvage_limit_mb keeps the worktree, and the line says which key decided.
func TestSalvageOverTheLimitKeepsTheWorktree(t *testing.T) {
	fix := newFixture(t)
	write(t, filepath.Join(fix.root, "jackstay.json"), `{"jackstay_schema": 5, "paths": {"salvage_limit_mb": 1}}`)
	place := fix.add("big", nil)
	write(t, filepath.Join(place, ".omc", "dump.bin"), strings.Repeat("x", 2<<20))
	got := treeVerdicts(fix.plain(scope{}))["wt-big"]
	if got.Remove || !strings.Contains(keepIDs(got.Keep), whySalvageLimit) ||
		!strings.Contains(details(got.Keep), "2 MB to salvage over paths.salvage_limit_mb 1 (.omc 2 MB)") {
		t.Errorf("wt-big: %s / %s", keepIDs(got.Keep), details(got.Keep))
	}
}

// A keep class keeps the worktree, naming the entry and where it came from.
func TestAKeepClassKeepsTheWorktree(t *testing.T) {
	fix := newFixture(t)
	write(t, filepath.Join(fix.root, "base.json"), `{"paths": {"classes": {".omc/vault": "keep"}}}`)
	write(t, filepath.Join(fix.root, "jackstay.json"), `{"jackstay_schema": 5, "extends": ["./base.json"]}`)
	place := fix.add("vault", nil)
	write(t, filepath.Join(place, ".omc", "vault", "key"), "k\n")
	got := treeVerdicts(fix.plain(scope{}))["wt-vault"]
	if got.Remove || !strings.Contains(details(got.Keep), `.omc/vault is keep (paths.classes.".omc/vault" from base.json)`) {
		t.Errorf("wt-vault: %s", details(got.Keep))
	}
}

// A keep name beside disposable ones holds at any depth, in a salvage folder too, but not inside a
// disposable folder: that is removed with the worktree, whatever is in it (issue #272).
func TestAKeepNameKeepsTheWorktreeButInADisposableFolder(t *testing.T) {
	fix := newFixture(t)
	home := t.TempDir()
	t.Setenv("JACKSTAY_HOME", home)
	write(t, filepath.Join(fix.root, "jackstay.json"),
		`{"jackstay_schema": 5, "extends": ["jackstay:build/swift@1", "jackstay:os/macos@1"], "paths": {"classes": {"*.p8": "keep", ".omc/a": "salvage"}}}`)
	kept, built := fix.add("kept", nil), fix.add("built", nil)
	write(t, filepath.Join(kept, ".omc", "a", "b", "signing.p8"), "k\n")
	write(t, filepath.Join(built, ".build", "out", "signing.p8"), "k\n")
	found := fix.plain(scope{})
	got := treeVerdicts(found)
	if got["wt-kept"].Remove || !strings.Contains(details(got["wt-kept"].Keep), `.omc/a/b/signing.p8 is keep (paths.classes."*.p8" from jackstay.json)`) {
		t.Errorf("wt-kept: %s", details(got["wt-kept"].Keep))
	}
	if !got["wt-built"].Remove {
		t.Errorf("wt-built: %s", details(got["wt-built"].Keep))
	}
	if failures, done := fix.fix(found); failures != 0 {
		t.Errorf("failures %d: %+v", failures, done)
	}
	if _, err := os.Stat(filepath.Join(kept, ".omc", "a", "b", "signing.p8")); err != nil {
		t.Errorf("the kept key: %v", err)
	}
	if _, err := os.Stat(built); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("wt-built is still there: %v", err)
	}
	if err := filepath.WalkDir(home, func(place string, _ os.DirEntry, err error) error {
		if filepath.Base(place) == "signing.p8" {
			t.Errorf("a copy of a key at %s", place)
		}
		return err
	}); err != nil {
		t.Error(err)
	}
}

// When the move into the trash fails, the worktree stays and nothing is lost.
func TestATrashFailureKeepsTheWorktree(t *testing.T) {
	fix := newFixture(t)
	t.Setenv("JACKSTAY_HOME", t.TempDir())
	place := fix.add("done", nil)
	write(t, filepath.Join(place, ".env"), "TOKEN=local\n")
	saved := salvageInto
	salvageInto = func(string, string, []string, string, string, string, int, time.Time) (trash.Entry, error) {
		return trash.Entry{}, errors.New("disk full")
	}
	t.Cleanup(func() { salvageInto = saved })
	failures, done := fix.fix(fix.plain(scope{}))
	if failures != 1 || !slices.ContainsFunc(done, func(one action) bool {
		return one.ID == didKeepTree && strings.Contains(one.Detail, "disk full")
	}) {
		t.Errorf("failures %d: %+v", failures, done)
	}
	if data, err := os.ReadFile(filepath.Join(place, ".env")); err != nil || string(data) != "TOKEN=local\n" {
		t.Errorf(".env: %q, %v", data, err)
	}
	if !slices.Contains(heads(fix), "done") {
		t.Error("the branch was deleted")
	}
}

// A jackstay.json whose classes cannot be established keeps every finished worktree, naming the
// error: nothing is removed or salvaged by a guess.
func TestUnknownClassesKeepEveryWorktree(t *testing.T) {
	fix := newFixture(t)
	write(t, filepath.Join(fix.root, "jackstay.json"), `{"jackstay_schema": 5, "extends": ["missing.json"]}`)
	place := fix.add("done", nil)
	write(t, filepath.Join(place, ".build", "out"), "x\n")
	found := fix.plain(scope{})
	got := treeVerdicts(found)["wt-done"]
	if got.Remove || !strings.Contains(keepIDs(got.Keep), whyClassesUnknown) || !strings.Contains(details(got.Keep), "missing.json") {
		t.Fatalf("wt-done: %s / %s", keepIDs(got.Keep), details(got.Keep))
	}
	fix.fix(found)
	if _, err := os.Stat(filepath.Join(place, ".build", "out")); err != nil {
		t.Errorf("the worktree's files went: %v", err)
	}
}

// The main checkout's classes decide, not a worktree's own jackstay.json.
func TestAWorktreesOwnJackstayJSONDoesNotClassItsFiles(t *testing.T) {
	fix := newFixture(t)
	place := fix.add("cfg", map[string]string{"jackstay.json": `{"jackstay_schema": 5, "paths": {"classes": {".build-*": "disposable"}}}`,
		".gitignore": ".build-*/\n"})
	fix.repo.Git("push", "-q", "origin", "cfg:main")
	write(t, filepath.Join(place, "Packages", "Core", ".build-graph-check", "x"), "x\n")
	got := treeVerdicts(fix.plain(scope{}))["wt-cfg"]
	if len(got.Salvage) != 1 || got.Salvage[0].Path != "Packages/Core/.build-graph-check/x" || got.Salvage[0].Class != "unclassified" {
		t.Errorf("wt-cfg: %+v", got)
	}
}

func TestNamingAWorktreeTakesItsBranchToo(t *testing.T) {
	fix := newFixture(t)
	place := fix.add("one", nil)
	fix.add("two", nil)
	found := fix.plain(scope{worktrees: []string{place}})
	if len(found.Branches) != 1 || found.Branches[0].Name != "one" {
		t.Fatalf("branches: %+v", found.Branches)
	}
	if failures, done := fix.fix(found); failures != 0 {
		t.Fatalf("failures %d: %+v", failures, done)
	}
	if got := heads(fix); slices.Contains(got, "one") || !slices.Contains(got, "two") {
		t.Errorf("heads %v", got)
	}
}

func TestAWorktreeInUseOrAnUnreadableTableOrAPartialViewIsKept(t *testing.T) {
	fix := newFixture(t)
	place := fix.add("busy", nil)
	views := map[string]processView{
		whyInUse: func(context.Context, string) (seen, error) {
			return seen{holders: []holder{{PID: 123, Name: "claude"}}, complete: true}, nil
		},
		whyProcessUnusable: func(context.Context, string) (seen, error) { return seen{}, errors.New("sysctl refused") },
		whyProcessPartial:  func(context.Context, string) (seen, error) { return seen{unseen: []holder{{PID: 77}}}, nil },
	}
	for want, view := range views {
		found := fix.survey(fix.tidier(nil, view), scope{fetch: true})
		got := treeVerdicts(found)["wt-busy"]
		if got.Remove || !strings.Contains(keepIDs(got.Keep), want) {
			t.Errorf("%s: %s", want, keepIDs(got.Keep))
		}
		if want == whyInUse && !strings.Contains(keepIDs(got.Keep), "claude (123)") {
			t.Errorf("in use: %s", keepIDs(got.Keep))
		}
		if branch := branchVerdicts(found)["busy"]; branch.Remove || branch.Why.ID != whyCheckedOut {
			t.Errorf("%s: branch %+v", want, branch)
		}
		tidy := fix.tidier(nil, view)
		if failures := tidy.fix(context.Background(), found, func(action) {}); failures != 0 {
			t.Errorf("%s: failures %d", want, failures)
		}
	}
	if _, err := os.Stat(place); err != nil {
		t.Error(err)
	}
}

func TestAProcessWorkingInAWorktreeKeepsIt(t *testing.T) {
	fix := newFixture(t)
	place := fix.add("worked-in", nil)
	ready := filepath.Join(fix.base, "ready")
	child := exec.Command("/bin/sh", "-c", `echo ready > "$1"; exec /bin/sleep 600`, "sh", ready)
	child.Dir = place
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = child.Process.Kill()
		_ = child.Wait()
	})
	waitForFile(t, ready)
	got := treeVerdicts(fix.survey(fix.tidier(nil, realProcesses), scope{}))["wt-worked-in"]
	if got.Remove || !slices.ContainsFunc(got.Holders, func(one holder) bool { return one.PID == child.Process.Pid }) ||
		!strings.Contains(keepIDs(got.Keep), whyInUse) {
		t.Errorf("wt-worked-in (child %d): %s, holders %+v", child.Process.Pid, keepIDs(got.Keep), got.Holders)
	}
}

// waitForFile waits for a child's acknowledgement; the bound only ends a broken test.
func waitForFile(t *testing.T, place string) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(place); err == nil {
			return
		}
	}
	t.Fatalf("no %s", place)
}

func TestTidyRunFromInsideAWorktreeKeepsThatOne(t *testing.T) {
	fix := newFixture(t)
	place := fix.add("mine", nil)
	t.Chdir(place)
	got := treeVerdicts(fix.survey(fix.tidier(nil, realProcesses), scope{start: place}))["wt-mine"]
	if got.Remove || !strings.Contains(keepIDs(got.Keep), whyInUse) {
		t.Errorf("wt-mine: %s", keepIDs(got.Keep))
	}
}

// An agent's plans are not lost: they are salvaged into the trash before the worktree goes.
func TestReviewA9AgentsPlansAndHandoffsAreSalvaged(t *testing.T) {
	fix := newFixture(t)
	place := fix.add("planned", nil)
	if err := os.MkdirAll(filepath.Join(place, ".omc", "state"), 0o750); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(place, ".omc", "plans", "next.md"), "the plan\n")
	got := treeVerdicts(fix.plain(scope{}))["wt-planned"]
	if !got.Remove || len(got.Salvage) != 1 || got.Salvage[0].Path != ".omc/plans" {
		t.Errorf("wt-planned: %+v", got)
	}
}

func TestReviewA9OnlyTheRecordsAskedAboutArePruned(t *testing.T) {
	fix := newFixture(t)
	asked, other := fix.add("asked", nil), fix.add("other", nil)
	for _, place := range []string{asked, other} {
		if err := os.RemoveAll(place); err != nil {
			t.Fatal(err)
		}
	}
	found := fix.plain(scope{worktrees: []string{asked}})
	if !slices.Equal(found.Prunable, []string{asked}) {
		t.Fatalf("prunable %v", found.Prunable)
	}
	fix.fix(found)
	listed := fix.repo.Git("worktree", "list")
	if strings.Contains(listed, asked) || !strings.Contains(listed, other) {
		t.Errorf("worktree list:\n%s", listed)
	}
}

func TestARecordWhoseFolderIsGoneIsPrunedOnlyWhenNamed(t *testing.T) {
	fix := newFixture(t)
	place := fix.add("gone", nil)
	if err := os.RemoveAll(place); err != nil {
		t.Fatal(err)
	}
	found := fix.plain(scope{})
	if !slices.Equal(found.Prunable, []string{place}) {
		t.Fatalf("prunable %v", found.Prunable)
	}
	failures, done := fix.fix(found)
	if failures != 1 {
		t.Errorf("sweep reported %d failures while leaving a finished record", failures)
	}
	if !strings.Contains(fix.repo.Git("worktree", "list"), place) {
		t.Error("a sweep pruned: the worktree may have been moved")
	}
	if !slices.ContainsFunc(done, func(one action) bool { return strings.Contains(one.Detail, "git worktree repair") }) {
		t.Errorf("done: %+v", done)
	}
	fix.fix(fix.plain(scope{worktrees: []string{place}}))
	if strings.Contains(fix.repo.Git("worktree", "list"), place) {
		t.Error("the named record was not pruned")
	}
}

func TestPruneReportsWhichRecordsWereKept(t *testing.T) {
	fix := newFixture(t)
	gone, returned := fix.add("gone", nil), fix.add("returned", nil)
	for _, place := range []string{gone, returned} {
		if err := os.RemoveAll(place); err != nil {
			t.Fatal(err)
		}
	}
	found := fix.plain(scope{worktrees: []string{gone, returned}})
	if !slices.Contains(found.Prunable, gone) || !slices.Contains(found.Prunable, returned) {
		t.Fatalf("prunable %v", found.Prunable)
	}
	if err := os.Mkdir(returned, 0o700); err != nil {
		t.Fatal(err)
	}
	failures, done := fix.fix(found)
	if failures != 1 || !slices.ContainsFunc(done, func(one action) bool {
		return one.Target == returned && one.ID == didFailPrune && strings.Contains(one.Detail, "exists")
	}) || !slices.ContainsFunc(done, func(one action) bool {
		return one.Target == gone && one.ID == didPrune
	}) {
		t.Fatalf("failures %d, actions %+v", failures, done)
	}
	listed := fix.repo.Git("worktree", "list")
	if strings.Contains(listed, gone) || !strings.Contains(listed, returned) {
		t.Fatalf("worktree list: %s", listed)
	}
}

func TestPruneDoesNotClaimARecordItCannotFindWasPruned(t *testing.T) {
	fix := newFixture(t)
	unknown := filepath.Join(t.TempDir(), "unknown")
	failures, done := fix.fix(&report{Repository: fix.root, Scoped: true, Prunable: []string{unknown}})
	if failures != 1 || len(done) != 1 || done[0].ID != didFailPrune {
		t.Fatalf("failures %d, actions %+v", failures, done)
	}
}

func TestPruneReportsAnUnreadableRecordsDirectory(t *testing.T) {
	fix := newFixture(t)
	target := fix.add("missing", nil)
	if err := os.RemoveAll(target); err != nil {
		t.Fatal(err)
	}
	found := fix.plain(scope{worktrees: []string{target}})
	if !slices.Equal(found.Prunable, []string{target}) {
		t.Fatalf("prunable %v", found.Prunable)
	}
	admin := filepath.Join(fix.root, ".git", "worktrees")
	if err := os.Rename(admin, admin+".old"); err != nil {
		t.Fatal(err)
	}
	write(t, admin, "not a directory")
	failures, done := fix.fix(found)
	if failures != 1 || len(done) != 1 || done[0].ID != didFailPrune ||
		!strings.Contains(done[0].Detail, "could not read worktree records") {
		t.Fatalf("failures %d, actions %+v", failures, done)
	}
}

func TestARemovalGitRefusesIsSaidAndTheRestGoesOn(t *testing.T) {
	fix := newFixture(t)
	place := fix.add("stuck", nil)
	fix.branch("merged", nil, "main")
	stuck := filepath.Join(place, ".build", "sealed")
	write(t, filepath.Join(stuck, "x"), "x\n")
	if err := os.Chmod(stuck, 0o500); err != nil { // #nosec G302 -- a folder git cannot empty
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(stuck, 0o750) })
	found := fix.plain(scope{})
	if !treeVerdicts(found)["wt-stuck"].Remove {
		t.Fatalf("wt-stuck: %s", keepIDs(treeVerdicts(found)["wt-stuck"].Keep))
	}
	failures, done := fix.fix(found)
	if failures == 0 || !slices.ContainsFunc(done, func(one action) bool { return one.ID == didFailTree }) {
		t.Errorf("failures %d: %+v", failures, done)
	}
	if !slices.ContainsFunc(done, func(one action) bool { return one.ID == didDeleteBranch && one.Target == "merged" }) {
		t.Errorf("the rest did not go on: %+v", done)
	}
	if !slices.Contains(heads(fix), "stuck") {
		t.Error("the branch of a worktree not removed was deleted")
	}
}

func TestADetachedWorktreeIsJudgedByItsCommit(t *testing.T) {
	fix := newFixture(t)
	onMain := filepath.Join(fix.base, "wt-detached")
	fix.repo.Git("worktree", "add", "-q", "--detach", onMain, "main")
	loose := filepath.Join(fix.base, "wt-loose")
	fix.repo.Git("worktree", "add", "-q", "--detach", loose, "main")
	write(t, filepath.Join(loose, "z.txt"), "z\n")
	fix.repo.GitIn(loose, "add", "z.txt")
	fix.repo.GitIn(loose, "commit", "-qm", "loose")
	got := treeVerdicts(fix.plain(scope{}))
	if !got["wt-detached"].Remove || got["wt-detached"].Why.ID != whyDetachedOnMain {
		t.Errorf("wt-detached: %+v", got["wt-detached"])
	}
	if got["wt-loose"].Remove || got["wt-loose"].Why.ID != whyDetachedUnheld {
		t.Errorf("wt-loose: %+v", got["wt-loose"])
	}
}

func TestFiltersExitCodesAndJSON(t *testing.T) {
	fix := newFixture(t)
	fix.add("one", nil)
	fix.add("two", nil)
	found := fix.plain(scope{branches: []string{"one"}})
	if len(found.Worktrees) != 1 || filepath.Base(found.Worktrees[0].Path) != "wt-one" || len(found.Branches) != 1 || found.Branches[0].Name != "one" {
		t.Errorf("scoped: %+v / %+v", found.Worktrees, found.Branches)
	}
	tidy := fix.tidier(nil, nobody)
	for _, wanted := range []scope{{start: fix.root, branches: []string{"nope"}}, {start: fix.root, worktrees: []string{fix.base}}, {start: fix.base}} {
		if _, err := tidy.survey(context.Background(), wanted); err == nil {
			t.Errorf("%+v: no error", wanted)
		}
	}
	var stdout, stderr bytes.Buffer
	if code := tidy.main(context.Background(), request{noFetch: true, noGitHub: true, branches: []string{"nope"}, dir: fix.root}, &stdout, &stderr); code != 2 {
		t.Errorf("an unknown branch: exit %d", code)
	}
	stdout.Reset()
	if code := tidy.main(context.Background(), request{noFetch: true, noGitHub: true, dir: fix.root}, &stdout, &stderr); code != 1 {
		t.Errorf("report with finished items: exit %d", code)
	}
	if !strings.Contains(stdout.String(), "wt-one") {
		t.Errorf("report:\n%s", stdout.String())
	}
	if _, err := os.Stat(filepath.Join(fix.base, "wt-one")); err != nil {
		t.Errorf("report mode removed something: %v", err)
	}
	stdout.Reset()
	if code := tidy.main(context.Background(), request{noFetch: true, json: true, dir: fix.root}, &stdout, &stderr); code != 1 {
		t.Errorf("--json report: exit %d", code)
	}
	var shape map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &shape); err != nil {
		t.Fatalf("%v:\n%s", err, stdout.String())
	}
	for _, key := range []string{"repository", "default", "scoped", "notes", "worktrees", "branches", "prunable"} {
		if _, ok := shape[key]; !ok {
			t.Errorf("--json has no %s", key)
		}
	}
	stdout.Reset()
	if code := tidy.main(context.Background(), request{fix: true, noFetch: true, json: true, dir: fix.root}, &stdout, &stderr); code != 0 {
		t.Errorf("--fix: exit %d\n%s%s", code, stdout.String(), stderr.String())
	}
	var fixed report
	if err := json.Unmarshal(stdout.Bytes(), &fixed); err != nil || fixed.Failures == nil || *fixed.Failures != 0 || len(fixed.Done) != 4 {
		t.Errorf("--fix --json: %v\n%s", err, stdout.String())
	}
	stdout.Reset()
	if code := tidy.main(context.Background(), request{noFetch: true, dir: fix.root}, &stdout, &stderr); code != 0 {
		t.Errorf("after --fix: exit %d\n%s", code, stdout.String())
	}
}

// A review tree (docs/design/review.md section 3.1): a detached worktree at the reviewed commit, in
// the review store outside the checkout, locked by `jst review` with its reason. Its commit is on
// the default branch, so it would be finished; the lock keeps it, also with --fix.
func TestALockedReviewTreeOutsideTheCheckoutIsKept(t *testing.T) {
	fix := newFixture(t)
	store := filepath.Join(t.TempDir(), "home", ".jackstay", "demo", "reviews", ".trees")
	if err := os.MkdirAll(store, 0o700); err != nil {
		t.Fatal(err)
	}
	tree := filepath.Join(store, "R-1-r1-codex-abc123")
	fix.repo.Git("worktree", "add", "--detach", "--lock", "--reason", "jst review 4242 1763300000", tree, "main")
	found := fix.plain(scope{})
	verdicts := treeVerdicts(found)
	var mine *treeItem
	for name, verdict := range verdicts {
		if strings.Contains(name, "R-1-r1-codex") {
			mine = &verdict
		}
	}
	if mine == nil {
		t.Fatalf("the review tree is not in the report: %v", verdicts)
	}
	if mine.Remove || !slices.ContainsFunc(mine.Keep, func(one reason) bool { return one.ID == whyLocked }) {
		t.Fatalf("the review tree is not kept as locked: %s", keepIDs(mine.Keep))
	}
	if failures, done := fix.fix(found); failures != 0 {
		t.Errorf("failures %d: %+v", failures, done)
	}
	if _, err := os.Stat(tree); err != nil {
		t.Errorf("the review tree was removed: %v", err)
	}
}

// The pull request was merged after its head moved on GitHub (a conflict fixed there): that head
// was never fetched. The branch here is behind it, so its work is in the merged pull request.
func TestMergedHeadMovedOnTheHostIsFetchedAndHoldsTheTip(t *testing.T) {
	fix := newFixture(t)
	tip := fix.branch("feature", map[string]string{"e.txt": "mine\n"}, "main")
	fix.repo.Git("push", "-q", "origin", "feature")
	other := filepath.Join(fix.base, "other-clone")
	fix.repo.Git("clone", "-q", fix.origin, other)
	fix.repo.GitIn(other, "checkout", "-q", "feature")
	write(t, filepath.Join(other, "e.txt"), "mine, conflict fixed on the host\n")
	fix.repo.GitIn(other, "commit", "-qam", "resolve on the host")
	head := fix.repo.GitIn(other, "rev-parse", "HEAD")
	fix.repo.GitIn(other, "push", "-q", "origin", "HEAD:refs/pull/7/head")
	fix.repo.Git("push", "-q", "origin", ":refs/heads/feature")
	fix.squashOntoMain(map[string]string{"e.txt": "mine, conflict fixed on the host\nand more\n"})
	fix.repo.Git("fetch", "-q", "--prune", "origin")
	if exec.Command("git", "-C", fix.root, "cat-file", "-e", head+"^{commit}").Run() == nil {
		t.Fatal("the fixture must not have the moved head")
	}
	github := fix.hub(map[string][]githubapi.PullRequest{"feature": {merged(7, head, "")}}, nil, nil)
	got := branchVerdicts(fix.survey(fix.tidier(github, nobody), scope{}))["feature"]
	if !got.Remove || got.Why.ID != whyPullMerged || got.Tip != tip {
		t.Errorf("feature: %+v", got)
	}
}

// A branch checked out in a worktree is judged as one without (the worktree goes with it).
func TestMergedPullRequestOfABranchInAWorktreeIsFinished(t *testing.T) {
	fix := newFixture(t)
	place := fix.add("feature", map[string]string{"e.txt": "mine\n"})
	tip := fix.repo.Git("rev-parse", "feature")
	fix.squashOntoMain(map[string]string{"e.txt": "rewritten on main\n"})
	github := fix.hub(map[string][]githubapi.PullRequest{"feature": {merged(7, tip, "")}}, nil, nil)
	found := fix.survey(fix.tidier(github, nobody), scope{})
	for _, item := range found.Worktrees {
		if item.Path == place && (!item.Remove || item.Why.ID != whyPullMerged) {
			t.Errorf("worktree: %+v", item)
		}
	}
	if got := branchVerdicts(found)["feature"]; got.Why.ID != whyPullMerged && got.Why.ID != whyCheckedOut {
		t.Errorf("branch: %+v", got)
	}
}

// Outside any git repository `jst tidy` is asked something wrong, with --fix as without (exit 2):
// taking the clone's --fix lock keeps the survey's answer.
func TestTidyOutsideARepositoryIsARequestError(t *testing.T) {
	outside := t.TempDir()
	for _, args := range [][]string{{"--no-fetch", outside}, {"--fix", "--no-fetch", outside}} {
		var stdout, stderr bytes.Buffer
		if code := run(args, nil, &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), "is not in a git repository") {
			t.Errorf("jst tidy %v: exit %d, %q", args, code, stderr.String())
		}
	}
}
