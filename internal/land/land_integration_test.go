//go:build integration

package land

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/cardbinding"
	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/gitcli"
	"github.com/zima-oss/jackstay/internal/hosting"
	"github.com/zima-oss/jackstay/internal/receipts"
	"github.com/zima-oss/jackstay/internal/testrepo"
)

const (
	greenSettings = `{"jackstay_schema": 3, "github": {"account": "someone", "repository": "owner/checkout"},
 "land": {"autonomy": "merge-when-green"}}`
	prepareSettings = `{"jackstay_schema": 3, "github": {"account": "someone", "repository": "owner/checkout"},
 "land": {"autonomy": "prepare"}}`
	noLandSettings = `{"jackstay_schema": 3, "github": {"account": "someone", "repository": "owner/checkout"}}`
	deploySettings = `{"jackstay_schema": 3, "github": {"account": "someone", "repository": "owner/checkout"},
 "land": {"autonomy": "merge-when-green", "human_paths": ["deploy/**"]}}`
	humanSettings = `{"jackstay_schema": 3, "github": {"account": "someone", "repository": "owner/checkout"},
 "land": {"autonomy": "merge-when-green", "human_paths": ["jackstay.json", ".github/workflows/**", ".claude/settings.json"]}}`
	listedSettings = `{"jackstay_schema": 3, "github": {"account": "someone", "repository": "owner/checkout"},
 "land": {"autonomy": "merge-when-green", "checks": ["test"]}}`
)

func check(name string, state hosting.State) hosting.Check {
	return hosting.Check{Name: name, State: state, Commit: "head"}
}

func required(names ...string) []hosting.RequiredCheck {
	var out []hosting.RequiredCheck
	for _, name := range names {
		out = append(out, hosting.RequiredCheck{Name: name})
	}
	return out
}

// requiresTest are rules that require the check "test" and allow every merge method.
var requiresTest = hosting.Rules{ChecksRead: true, Required: required("test"), UpToDateRead: true, QueueRead: true,
	MethodsRead: true, Methods: []hosting.Method{hosting.Squash, hosting.Merge, hosting.Rebase}}

// landRepo is a checkout on feat, one commit ahead of main, with a bare origin holding main and a
// local SSH transport that answers for git@github.com:owner/checkout.git without the network.
type landRepo struct {
	*testrepo.Repo
	origin string
	host   *fakeHost
	clock  *fakeClock
	// terminal is what Deps.Terminal answers; stdin is what the person types.
	terminal bool
	// insideRun is what Deps.InsideRun answers.
	insideRun error
	stdin     string
	// approval and approvedHead are the number and head a person approved in an MCP client.
	approval, approvedHead string
	// records are the run log jst land reads for a `jst test changed` pass.
	records []receipts.Record
	// dir is where jst land runs (empty: the checkout's root).
	dir string
}

// newLandRepo makes main from settings and baseFiles, pushes it, and commits featFiles on feat
// (b.txt when none are given). The host's change #7 is feat into main at those commits.
func newLandRepo(t *testing.T, settings string, baseFiles, featFiles map[string]string) *landRepo {
	t.Helper()
	all := map[string]string{"jackstay.json": settings, "a.txt": "one\n"}
	for name, text := range baseFiles {
		all[name] = text
	}
	repo := testrepo.New(t, all)
	origin := filepath.Join(filepath.Dir(repo.Root), "origin.git")
	repo.Git("init", "-q", "--bare", "-b", "main", origin)
	transport := filepath.Join(filepath.Dir(repo.Root), "local-ssh")
	const script = `#!/bin/sh
while [ "$#" -gt 2 ]; do shift; done
[ "$1" = git@github.com ] || exit 2
case "$2" in
	"git-upload-pack 'owner/checkout.git'") exec git upload-pack "$JST_TEST_BARE_REPO" ;;
	"git-receive-pack 'owner/checkout.git'") exec git receive-pack "$JST_TEST_BARE_REPO" ;;
	*) exit 2 ;;
esac
`
	if err := os.WriteFile(transport, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_SSH_COMMAND", transport)
	t.Setenv("GIT_SSH_VARIANT", "ssh")
	t.Setenv("JST_TEST_BARE_REPO", origin)
	repo.Git("remote", "add", "origin", "git@github.com:owner/checkout.git")
	repo.Git("push", "-q", "origin", "main")
	repo.Git("checkout", "-q", "-b", "feat")
	if featFiles == nil {
		featFiles = map[string]string{"b.txt": "two\n"}
	}
	repo.Commit("feature", featFiles)
	land := &landRepo{Repo: repo, origin: origin, clock: newClock()}
	land.host = newFakeHost(hosting.Change{Number: 7, ID: "PR_node7", URL: "https://github.com/owner/checkout/pull/7", State: "open",
		Head: "feat", HeadSHA: land.Git("rev-parse", "feat"), HeadRepository: "owner/checkout",
		Base: "main", BaseSHA: land.remoteBranch("main"), BaseRepository: "owner/checkout", Mergeable: "yes"}, requiresTest)
	land.host.checks = passing(check("test", hosting.Pass))
	// The host's branch tip is origin's, as the bare repository has it now.
	land.host.tip = land.remoteBranch
	return land
}

// run is `jst land ARGS` against the fake host: its exit code, standard output and standard error.
func (land *landRepo) run(args ...string) (int, string, string) {
	land.T.Helper()
	var stdout, stderr bytes.Buffer
	dir := land.dir
	if dir == "" {
		dir = land.Root
	}
	code := Main(args, Deps{Stdin: strings.NewReader(land.stdin), Stdout: &stdout, Stderr: &stderr, Dir: dir,
		Git: func(dir string) Git { return gitcli.Git{Dir: dir} },
		Connect: func(_ context.Context, settings config.GitHub, repository string) (hosting.Host, string, error) {
			if settings.Account != "someone" || repository != "owner/checkout" {
				return nil, "", errors.New("connected to " + settings.Account + " " + repository)
			}
			return land.host, "", nil
		},
		Clock:    land.clock,
		Terminal: func() bool { return land.terminal }, InsideRun: func() error { return land.insideRun },
		Approval: land.approval, ApprovedHead: land.approvedHead,
		Records: func() []receipts.Record { return land.records }})
	return code, stdout.String(), stderr.String()
}

// expect runs jst land and asserts its exit code and its last line, `jst land: STATE`.
func (land *landRepo) expect(code int, state string, args ...string) string {
	land.T.Helper()
	got, stdout, stderr := land.run(args...)
	lines := strings.Split(strings.TrimRight(stderr, "\n"), "\n")
	// At a terminal the person's Enter ends the prompt's line; here nothing echoes it.
	last := strings.TrimPrefix(lines[len(lines)-1], "type the change's number to merge it (#7): ")
	if got != code || last != "jst land: "+state {
		land.T.Fatalf("jst land %v: exit %d, want %d and `jst land: %s`\nstdout:\n%s\nstderr:\n%s\nhost calls: %v",
			args, got, code, state, stdout, stderr, land.host.calls)
	}
	return stdout + stderr
}

func (land *landRepo) remoteBranch(name string) string {
	land.T.Helper()
	return land.GitIn(land.origin, "for-each-ref", "--format=%(objectname)", "refs/heads/"+name)
}

// checkoutState is what jst land must not change here (W-019): HEAD, every local branch, and
// every file of the working tree.
func (land *landRepo) checkoutState() string {
	land.T.Helper()
	var out strings.Builder
	out.WriteString(land.Git("symbolic-ref", "HEAD") + "\n" + land.Git("for-each-ref", "refs/heads") + "\n")
	err := filepath.WalkDir(land.Root, func(place string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && entry.Name() == ".git" {
			return filepath.SkipDir
		}
		if !entry.IsDir() {
			data, err := os.ReadFile(place)
			if err != nil {
				return err
			}
			out.WriteString(place + "=" + string(data) + "\n")
		}
		return nil
	})
	if err != nil {
		land.T.Fatal(err)
	}
	return out.String()
}

// side is a clone of origin by path, for commits made elsewhere (on the host).
func (land *landRepo) side() string {
	land.T.Helper()
	place := filepath.Join(filepath.Dir(land.Root), "side")
	if _, err := os.Stat(place); err != nil {
		land.Git("clone", "-q", land.origin, place)
	}
	return place
}

// advanceMain pushes a commit to origin's main from elsewhere and returns it.
func (land *landRepo) advanceMain(file string) string {
	land.T.Helper()
	place := land.side()
	land.GitIn(place, "checkout", "-q", "main")
	land.GitIn(place, "pull", "-q", "origin", "main")
	if err := os.WriteFile(filepath.Join(place, file), []byte("base\n"), 0o600); err != nil {
		land.T.Fatal(err)
	}
	land.GitIn(place, "add", "-A")
	land.GitIn(place, "commit", "-q", "-m", "base moves")
	land.GitIn(place, "push", "-q", "origin", "main")
	return land.remoteBranch("main")
}

func (land *landRepo) noMerge() {
	land.T.Helper()
	if len(land.host.merges) != 0 || len(land.host.enqueued) != 0 {
		land.T.Fatalf("merged though it must not: merges %+v, enqueued %v", land.host.merges, land.host.enqueued)
	}
}

func (land *landRepo) mergedOnceAt(head string) {
	land.T.Helper()
	if merges := land.host.merges; len(merges) != 1 || merges[0].ExpectedHead != head || merges[0].Method != hosting.Squash {
		land.T.Fatalf("merges %+v, want one squash at %s", merges, head)
	}
}

func contains(t *testing.T, text, part string) {
	t.Helper()
	if !strings.Contains(text, part) {
		t.Fatalf("%q is not in:\n%s", part, text)
	}
}

// --- landing -----------------------------------------------------------------------------------

func TestLandMergesAGreenChangeDeletesTheRemoteBranchAndLeavesTheCheckout(t *testing.T) {
	land := newLandRepo(t, greenSettings, nil, nil)
	head := land.Git("rev-parse", "feat")
	remoteAtMerge := ""
	land.host.mergeAnswer = func(host *fakeHost, request hosting.MergeRequest) (hosting.Merged, error) {
		remoteAtMerge = land.remoteBranch("feat")
		host.change.State = "merged"
		return hosting.Merged{Merged: true, SHA: "5ca1ab1e00000000000000000000000000000000"}, nil
	}
	before := land.checkoutState()
	out := land.expect(0, "landed", "--title", "a feature")
	contains(t, out, "pushed feat")
	contains(t, out, "opened #7")
	contains(t, out, "deleted origin/feat")
	land.mergedOnceAt(head)
	if remoteAtMerge != head {
		t.Fatalf("origin had %q at the merge, want %s", remoteAtMerge, head)
	}
	if len(land.host.opens) != 1 || land.host.opens[0].Title != "a feature" || land.host.opens[0].Base != "main" {
		t.Fatalf("opens %+v", land.host.opens)
	}
	if land.remoteBranch("feat") != "" {
		t.Fatal("the remote branch is still there")
	}
	if after := land.checkoutState(); after != before {
		t.Fatalf("the checkout changed (W-019):\nbefore %s\nafter %s", before, after)
	}
}

func TestPlanStopsBeforePushingOrOpening(t *testing.T) {
	land := newLandRepo(t, greenSettings, nil, nil)
	out := land.expect(0, "planned", "--plan", "--title", "a feature")
	contains(t, out, "push feat (new upstream)")
	contains(t, out, "wait for the required checks (test)")
	if land.remoteBranch("feat") != "" {
		t.Fatal("--plan pushed")
	}
	if len(land.host.opens) != 0 {
		t.Fatalf("--plan opened %+v", land.host.opens)
	}
	land.noMerge()
}

// What stops a plan before it is printed ends with its own state: a new change with no title is
// invalid, a host that does not answer in time pending.
func TestAPlanStoppedBeforeItIsPrintedSaysWhy(t *testing.T) {
	land := newLandRepo(t, greenSettings, nil, nil)
	contains(t, land.expect(2, "invalid", "--plan"), "a new change request needs --title")
	land.host.defaultBranchErr = fmt.Errorf("asking the host: %w", context.DeadlineExceeded)
	land.expect(3, "pending", "--plan", "--title", "a feature")
}

func TestNoLandSectionInTheCheckoutIsInvalidAndNamesAdopt(t *testing.T) {
	land := newLandRepo(t, noLandSettings, nil, nil)
	out := land.expect(2, "invalid", "--title", "a feature")
	contains(t, out, "`jst adopt`")
	if len(land.host.calls) != 0 {
		t.Fatalf("the host was asked: %v", land.host.calls)
	}
}

func TestADraftIsRefused(t *testing.T) {
	land := newLandRepo(t, greenSettings, nil, nil)
	land.host.template.Draft = true
	out := land.expect(1, "refused", "--title", "a feature")
	contains(t, out, "a draft is not merged")
	land.noMerge()
}

// --- policy ------------------------------------------------------------------------------------

func TestAChangeTouchingAHumanPathIsReadyForAPerson(t *testing.T) {
	cases := []struct {
		name, settings string
		files          map[string]string
	}{
		{"jackstay.json", humanSettings, map[string]string{"jackstay.json": humanSettings + "\n"}},
		{"a workflow", humanSettings, map[string]string{".github/workflows/ci.yml": "on: push\n"}},
		{"the agent settings", humanSettings, map[string]string{".claude/settings.json": "{}\n"}},
		{"the base's human_paths", deploySettings, map[string]string{"deploy/x": "x\n"}},
	}
	for _, each := range cases {
		t.Run(each.name, func(t *testing.T) {
			land := newLandRepo(t, each.settings, nil, each.files)
			out := land.expect(6, "ready for a person", "--title", "a feature")
			contains(t, out, "it touches paths only a person lands")
			contains(t, out, "GREEN") // handed over with its checks passed
			land.noMerge()
		})
	}
}

// Only land.human_paths makes a path a person's: an unlisted workflow lands like any other file.
func TestAnUnlistedWorkflowIsLanded(t *testing.T) {
	land := newLandRepo(t, greenSettings, nil, map[string]string{".github/workflows/ci.yml": "on: push\n"})
	land.expect(0, "landed", "--title", "a feature")
}

func TestAPrepareBaseIsReadyForAPerson(t *testing.T) {
	land := newLandRepo(t, prepareSettings, nil, nil)
	out := land.expect(6, "ready for a person", "--title", "a feature")
	contains(t, out, "`land.autonomy` is prepare on main")
	land.noMerge()
}

// Autonomy is read from the base only: a branch whose file says merge-when-green does not lift a
// prepare base.
func TestABranchCannotGrantItselfMergeWhenGreenOnAPrepareBase(t *testing.T) {
	land := newLandRepo(t, prepareSettings, nil, map[string]string{"jackstay.json": greenSettings})
	out := land.expect(6, "ready for a person", "--title", "a feature")
	contains(t, out, "`land.autonomy` is prepare on main")
	land.noMerge()
}

func TestAChangeAddingTheFirstLandSectionIsReadyForAPerson(t *testing.T) {
	land := newLandRepo(t, noLandSettings, nil, map[string]string{"jackstay.json": greenSettings})
	out := land.expect(6, "ready for a person", "--title", "a feature")
	contains(t, out, "main has no landing policy yet")
	land.noMerge()
}

func TestPrepareFlagIsReadyForAPerson(t *testing.T) {
	land := newLandRepo(t, greenSettings, nil, nil)
	out := land.expect(6, "ready for a person", "--prepare", "--title", "a feature")
	contains(t, out, "for a person: --prepare")
	contains(t, out, "head "+land.Git("rev-parse", "feat")) // the head a person approves in an MCP client
	land.noMerge()
}

func TestConfirmWithoutATerminalIsInvalid(t *testing.T) {
	land := newLandRepo(t, greenSettings, nil, nil)
	land.stdin = "7\n"
	land.expect(2, "invalid", "--confirm", "--title", "a feature")
	if len(land.host.calls) != 0 {
		t.Fatalf("the host was asked: %v", land.host.calls)
	}
}

func TestConfirmInsideARunIsRefusedBeforeTheHostIsAsked(t *testing.T) {
	for _, approved := range []bool{false, true} {
		land := openedAndPushed(t)
		land.terminal, land.stdin, land.insideRun = true, "7\n", errors.New("under a run")
		if approved {
			land.approval, land.approvedHead = "7", land.Git("rev-parse", "feat")
		}
		contains(t, land.expect(1, "refused", "--confirm"), "under a run")
		if len(land.host.calls) != 0 {
			t.Fatalf("the host was asked: %v", land.host.calls)
		}
	}
}

func TestConfirmWithPrepareIsInvalid(t *testing.T) {
	land := newLandRepo(t, greenSettings, nil, nil)
	land.terminal, land.stdin = true, "7\n"
	land.expect(2, "invalid", "--confirm", "--prepare", "--title", "a feature")
	land.noMerge()
}

func TestConfirmWithTheNumberTypedMergesAPersonsChange(t *testing.T) {
	land := newLandRepo(t, deploySettings, nil, map[string]string{"deploy/x": "x\n"})
	land.terminal, land.stdin = true, "7\n"
	head := land.Git("rev-parse", "feat")
	out := land.expect(0, "landed", "--confirm", "--title", "a feature")
	contains(t, out, "type the change's number")
	land.mergedOnceAt(head)
}

func TestConfirmWithTheWrongNumberTypedIsRefused(t *testing.T) {
	land := newLandRepo(t, deploySettings, nil, map[string]string{"deploy/x": "x\n"})
	land.terminal, land.stdin = true, "8\n"
	out := land.expect(1, "refused", "--confirm", "--title", "a feature")
	contains(t, out, "not merging")
	land.noMerge()
}

// openedAndPushed is a landRepo whose change #7 is open with feat pushed: what a person approves.
func openedAndPushed(t *testing.T) *landRepo {
	t.Helper()
	land := newLandRepo(t, deploySettings, nil, map[string]string{"deploy/x": "x\n"})
	land.Git("push", "-q", "-u", "origin", "feat")
	land.host.change = land.host.template
	land.host.opened = true
	return land
}

// writesBeforeTheMerge are the host's writes other than the merge: an approved merge makes none.
func (land *landRepo) writesBeforeTheMerge() []string {
	var writes []string
	for _, call := range land.host.calls {
		for _, write := range []string{"open ", "update-branch", "set-description", "enqueue"} {
			if strings.HasPrefix(call, write) {
				writes = append(writes, call)
			}
		}
	}
	return writes
}

// A person's approval in an MCP client stands for the number typed at a terminal: no terminal is
// needed, nothing is pushed or rewritten, and the host merges at the approved head only.
func TestConfirmWithTheNumberAndHeadApprovedInAClientMergesWithoutAPush(t *testing.T) {
	land := openedAndPushed(t)
	land.host.change.Body = "rewritten by nobody\n"
	head := land.Git("rev-parse", "feat")
	land.approval, land.approvedHead = "7", head
	out := land.expect(0, "landed", "--confirm", "--title", "another title")
	contains(t, out, "a person approved merging #7 at "+head+" in the MCP client")
	if strings.Contains(out, "pushed feat") || len(land.writesBeforeTheMerge()) != 0 {
		t.Fatalf("an approved merge wrote before the merge: %v\n%s", land.writesBeforeTheMerge(), out)
	}
	land.mergedOnceAt(head)
}

// A branch behind a base that must be up to date is not updated: that would be a head the person
// did not see.
func TestConfirmApprovedOnABranchBehindItsBaseIsRefusedAndUpdatesNothing(t *testing.T) {
	land := openedAndPushed(t)
	fresh := requiresTest
	fresh.UpToDate = true
	land.host.rules = []hosting.Rules{fresh}
	land.host.change.BaseSHA = land.advanceMain("c.txt")
	land.host.change.Behind = true
	land.approval, land.approvedHead = "7", land.Git("rev-parse", "feat")
	out := land.expect(1, "refused", "--confirm")
	contains(t, out, "update with `jst land`, then ask the person again")
	if len(land.host.updates) != 0 || len(land.writesBeforeTheMerge()) != 0 {
		t.Fatalf("an approved merge updated the branch: %v", land.host.calls)
	}
	land.noMerge()
}

// A head that moves after the last read is refused by the host: the merge names the approved head.
func TestConfirmApprovedWhoseHeadMovesAtTheMergeIsNotMerged(t *testing.T) {
	land := openedAndPushed(t)
	head := land.Git("rev-parse", "feat")
	land.approval, land.approvedHead = "7", head
	land.host.mergeAnswer = func(host *fakeHost, request hosting.MergeRequest) (hosting.Merged, error) {
		host.change.HeadSHA = land.Git("rev-parse", "main") // someone pushed just now
		return hosting.Merged{}, fmt.Errorf("head moved: %s is not the head", short(request.ExpectedHead, 8))
	}
	out := land.expect(5, "unexpected", "--confirm")
	contains(t, out, "the host did not merge #7")
	if merges := land.host.merges; len(merges) != 1 || merges[0].ExpectedHead != head {
		t.Fatalf("merges %+v, want one asked at %s", merges, head)
	}
	if land.host.change.Merged() {
		t.Fatal("merged at a head nobody approved")
	}
}

func TestConfirmWithAnotherNumberApprovedIsRefused(t *testing.T) {
	land := openedAndPushed(t)
	land.approval, land.approvedHead = "8", land.Git("rev-parse", "feat")
	out := land.expect(1, "refused", "--confirm")
	contains(t, out, "#8 was approved, but the change from feat is #7: not merging")
	land.noMerge()
}

// The person approved the head they were shown: a change at another head is a move, not merged.
func TestConfirmWithAnotherHeadApprovedIsAMove(t *testing.T) {
	land := openedAndPushed(t)
	land.approval, land.approvedHead = "7", land.Git("rev-parse", "main")
	out := land.expect(4, "moved", "--confirm")
	contains(t, out, "which the person approved: show them the new head")
	land.noMerge()
}

// A commit made after the approval is not pushed and merged with it.
func TestConfirmWithACommitNotPushedIsRefusedAndPushesNothing(t *testing.T) {
	land := openedAndPushed(t)
	pushed := land.Git("rev-parse", "feat")
	land.approval, land.approvedHead = "7", pushed
	land.Commit("more after the approval", map[string]string{"c.txt": "three\n"})
	out := land.expect(1, "refused", "--confirm")
	contains(t, out, "with commits after")
	contains(t, out, "not pushed")
	if land.remoteBranch("feat") != pushed {
		t.Fatal("an approved merge pushed")
	}
	land.noMerge()
}

// The host updated the branch (a base merged in on its page): the approved head is ahead of this
// branch, which is fast-forwarded, not pushed over.
func TestConfirmWithTheBranchBehindTheApprovedHeadSaysFastForward(t *testing.T) {
	land := openedAndPushed(t)
	local := land.Git("rev-parse", "feat")
	place := land.side()
	land.GitIn(place, "fetch", "-q", "origin")
	land.GitIn(place, "checkout", "-q", "-B", "feat", "origin/feat")
	land.GitIn(place, "commit", "-q", "--allow-empty", "-m", "updated on the host")
	land.GitIn(place, "push", "-q", "origin", "feat")
	updated := land.remoteBranch("feat")
	land.host.change.HeadSHA = updated
	land.approval, land.approvedHead = "7", updated
	out := land.expect(1, "refused", "--confirm")
	contains(t, out, "fast-forward it with `git merge --ff-only "+updated+"`")
	if land.Git("rev-parse", "feat") != local || len(land.writesBeforeTheMerge()) != 0 {
		t.Fatal("an approved merge changed the branch")
	}
	land.noMerge()
}

// An approved merge keeps the refusals every landing starts with, before the host is written to.
func TestConfirmApprovedInADirtyTreeOrOnTheDefaultBranchIsInvalid(t *testing.T) {
	land := openedAndPushed(t)
	land.approval, land.approvedHead = "7", land.Git("rev-parse", "feat")
	if err := os.WriteFile(filepath.Join(land.Root, "dirty.txt"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	contains(t, land.expect(2, "invalid", "--confirm"), "the work tree is dirty")
	if err := os.Remove(filepath.Join(land.Root, "dirty.txt")); err != nil {
		t.Fatal(err)
	}
	land.Git("checkout", "-q", "main")
	contains(t, land.expect(2, "invalid", "--confirm"), "a landing needs a feature branch")
	if len(land.writesBeforeTheMerge()) != 0 {
		t.Fatalf("the host was written to: %v", land.host.calls)
	}
	land.noMerge()
}

func TestConfirmWithAnApprovalButNoHeadIsInvalid(t *testing.T) {
	land := newLandRepo(t, deploySettings, nil, nil)
	land.approval = "7"
	land.expect(2, "invalid", "--confirm", "--title", "a feature")
	if len(land.host.calls) != 0 {
		t.Fatalf("the host was asked: %v", land.host.calls)
	}
}

// --confirm always asks, even for a change the agent could merge on its own.
func TestConfirmAsksEvenForAChangeTheAgentMayMerge(t *testing.T) {
	land := newLandRepo(t, greenSettings, nil, nil)
	land.terminal, land.stdin = true, ""
	out := land.expect(1, "refused", "--confirm", "--title", "a feature")
	contains(t, out, "no answer was typed")
	land.noMerge()
}

// The recheck reads the base branch's live tip, not only the base the host reports for the
// change: a base that moved after the policy and checks were judged stops the landing.
func TestABaseThatMovedAfterItWasJudgedIsMoved(t *testing.T) {
	land := newLandRepo(t, greenSettings, nil, nil)
	land.host.onRules = func(call int) {
		if call == 3 { // the recheck's read: the base moved during the local checks
			land.advanceMain("c.txt")
		}
	}
	out := land.expect(4, "moved", "--title", "a feature")
	contains(t, out, "not at")
	contains(t, out, "`jst sync`")
	land.noMerge()
}

// A change for a person is rechecked before it is handed over: a required check that turned red
// after the wait stops it with moved, not ready for a person.
func TestAHandOverIsRecheckedFirst(t *testing.T) {
	land := newLandRepo(t, greenSettings, nil, nil)
	land.host.checks = func(call int, change hosting.Change) []hosting.Check {
		if call == 1 {
			return onHead(change, []hosting.Check{check("test", hosting.Pass)})
		}
		return onHead(change, []hosting.Check{check("test", hosting.Fail)})
	}
	out := land.expect(4, "moved", "--prepare", "--title", "a feature")
	contains(t, out, "no longer passes (test)")
	land.noMerge()
}

const cardSettings = `{"jackstay_schema": 3, "github": {"account": "someone", "repository": "owner/checkout"},
 "land": {"autonomy": "merge-when-green"},
 "cards": {"dir": "cards", "id": "APP-[0-9]+", "unit": "pr", "branch": "main", "since": "2026-01-01"}}`

var firstCard = map[string]string{"cards/APP-1-x.md": "---\n{\"id\": \"APP-1\", \"state\": \"active\"}\n---\n# APP-1\n"}

// The Card line is judged on the merge with the base's tip: a card added to the base after the
// branch split is found, at the opening and before the merge.
func TestACardAddedToTheBaseAfterTheSplitIsFound(t *testing.T) {
	land := newLandRepo(t, cardSettings, firstCard, nil)
	place := land.side()
	land.GitIn(place, "checkout", "-q", "main")
	land.GitIn(place, "pull", "-q", "origin", "main")
	if err := os.WriteFile(filepath.Join(place, "cards", "APP-2-y.md"), []byte("---\n{\"id\": \"APP-2\", \"state\": \"active\"}\n---\n# APP-2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	land.GitIn(place, "add", "-A")
	land.GitIn(place, "commit", "-q", "-m", "card APP-2")
	land.GitIn(place, "push", "-q", "origin", "main")
	land.host.template.BaseSHA = land.remoteBranch("main")
	land.expect(0, "landed", "--title", "a feature", "--card", "APP-2")
	if len(land.host.opens) != 1 || land.host.opens[0].Body != "Card: APP-2\n" {
		t.Fatalf("opens %+v", land.host.opens)
	}
	if len(land.host.merges) != 1 || land.host.merges[0].Body != "Card: APP-2\n" {
		t.Fatalf("merges %+v", land.host.merges)
	}
}

// A rebase lands no description, so a base whose Card line is in the description refuses it.
func TestARebaseIsRefusedWhereTheCardLineIsInTheDescription(t *testing.T) {
	settings := strings.Replace(cardSettings, `"autonomy": "merge-when-green"`, `"autonomy": "merge-when-green", "method": "rebase"`, 1)
	land := newLandRepo(t, settings, firstCard, nil)
	out := land.expect(2, "invalid", "--title", "a feature", "--card", "APP-1")
	contains(t, out, "a rebase does not land")
	land.noMerge()
}

// The rebase guard reads the base's file: a branch that predates the base's Card policy is refused too.
func TestTheRebaseGuardReadsTheBasesFile(t *testing.T) {
	settings := strings.Replace(greenSettings, `"autonomy": "merge-when-green"`, `"autonomy": "merge-when-green", "method": "rebase"`, 1)
	land := newLandRepo(t, settings, nil, nil)
	place := land.side()
	land.GitIn(place, "checkout", "-q", "main")
	land.GitIn(place, "pull", "-q", "origin", "main")
	withCards := strings.Replace(settings, `"land":`, `"cards": {"dir": "cards", "id": "APP-[0-9]+", "unit": "pr", "branch": "main", "since": "2026-01-01"}, "land":`, 1)
	for name, text := range map[string]string{"jackstay.json": withCards, "cards/APP-1-x.md": firstCard["cards/APP-1-x.md"]} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(place, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(place, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	land.GitIn(place, "add", "-A")
	land.GitIn(place, "commit", "-q", "-m", "cards on the base")
	land.GitIn(place, "push", "-q", "origin", "main")
	out := land.expect(2, "invalid", "--title", "a feature")
	contains(t, out, "a rebase does not land")
	land.noMerge()
}

// A change retargeted to another branch at the same commit while its checks are read is moved.
func TestARetargetDuringTheWaitIsMoved(t *testing.T) {
	land := newLandRepo(t, greenSettings, nil, nil)
	land.host.beforeRead = func(host *fakeHost, read int) {
		if read == 3 {
			host.change.Base = "release"
		}
	}
	out := land.expect(4, "moved", "--title", "a feature")
	contains(t, out, "retargeted from main to release")
	land.noMerge()
}

// A base that requires the host's merge queue: the queue merges later, on a base jackstay has not
// judged, so the agent does not queue it (no auto-merge); it is ready for a person.
func TestABaseWithAQueueIsReadyForAPerson(t *testing.T) {
	land := newLandRepo(t, greenSettings, nil, nil)
	queued := requiresTest
	queued.Queue = true
	land.host.rules = []hosting.Rules{queued}
	out := land.expect(6, "ready for a person", "--title", "a feature")
	contains(t, out, "requires the host's merge queue")
	if len(land.host.enqueued) != 0 {
		t.Fatalf("the agent queued it: %v", land.host.enqueued)
	}
	land.noMerge()
}

// A retarget during the read of mergeability makes no update of the branch.
func TestARetargetBeforeTheBranchUpdateUpdatesNothing(t *testing.T) {
	land := newLandRepo(t, greenSettings, nil, nil)
	fresh := requiresTest
	fresh.UpToDate = true
	land.host.rules = []hosting.Rules{fresh}
	land.host.template.Behind = true
	land.host.beforeRead = func(host *fakeHost, read int) {
		// Reads: the loop's, the wait's before and after the checks, then mergeability's.
		if read == 4 {
			host.change.Base = "release"
		}
	}
	out := land.expect(4, "moved", "--title", "a feature")
	contains(t, out, "retargeted from main to release")
	if len(land.host.updates) != 0 {
		t.Fatalf("the branch was updated after a retarget: %v", land.host.updates)
	}
}

// A description edited after the checks were read (the commits unchanged) stops with moved: the
// merge commit's message is the description CI's lint judged.
func TestADescriptionEditedAfterTheChecksIsMoved(t *testing.T) {
	land := newLandRepo(t, greenSettings, nil, nil)
	land.host.onRules = func(call int) {
		if call == 3 { // the recheck
			land.host.change.Body = "edited\n"
		}
	}
	out := land.expect(4, "moved", "--title", "a feature")
	contains(t, out, "description of #7 was edited")
	land.noMerge()
}

// A description edited before jst land read it, to a Card line no card file backs, is refused
// before the merge however green the checks read by commit are: the description sent is the one
// judged.
func TestAnEditedDescriptionIsJudgedAsItIsSent(t *testing.T) {
	land := newLandRepo(t, cardSettings, firstCard, nil)
	land.Git("push", "-q", "-u", "origin", "feat")
	land.host.change = land.host.template
	land.host.change.Body = "What it does.\n\nCard: APP-9\n"
	land.host.opened = true
	out := land.expect(1, "refused")
	contains(t, out, "APP-9")
	land.noMerge()
}

// A retarget while the base's tip is read is seen by the last read before the write.
func TestARetargetDuringTheTipReadIsMoved(t *testing.T) {
	land := newLandRepo(t, greenSettings, nil, nil)
	land.host.tip = func(branch string) string {
		land.host.change.Base = "release"
		return land.remoteBranch(branch)
	}
	out := land.expect(4, "moved", "--title", "a feature")
	contains(t, out, "retargeted from main to release")
	land.noMerge()
}

// A base that moves during the check wait, dropping a required check, is judged again with its
// own requirements instead of waiting for the old one to the deadline.
func TestABaseMovingDuringTheWaitIsJudgedWithItsOwnRules(t *testing.T) {
	land := newLandRepo(t, greenSettings, nil, nil)
	moved := land.advanceMain("c.txt")
	both := hosting.Rules{ChecksRead: true, Required: required("test", "old"), MethodsRead: true, Methods: []hosting.Method{hosting.Squash}}
	land.host.rules = []hosting.Rules{requiresTest, both, requiresTest}
	land.host.beforeRead = func(host *fakeHost, read int) {
		if read == 3 {
			host.change.BaseSHA = moved
		}
	}
	land.expect(0, "landed", "--title", "a feature", "--timeout", "120")
	land.mergedOnceAt(land.Git("rev-parse", "feat"))
}

const changesSettings = `{"jackstay_schema": 3, "github": {"account": "someone", "repository": "owner/checkout"},
 "land": {"autonomy": "merge-when-green"},
 "changes": {"dir": "changes", "into": "CHANGELOG.md", "heading": "## {version} — {date}"}}`

// D1 is judged on the exact description sent: an edit that removed its `Changes: none` line before
// jst land read it is refused however green the checks read by commit are; with the line, it lands.
func TestTheChangelogLineIsJudgedOnTheDescriptionSent(t *testing.T) {
	for _, each := range []struct {
		body  string
		code  int
		state string
	}{
		{"What it does.\n", 1, "refused"},
		{"What it does.\n\nChanges: none (a test)\n", 0, "landed"},
	} {
		land := newLandRepo(t, changesSettings, map[string]string{"CHANGELOG.md": "# Changelog\n"}, nil)
		land.Git("push", "-q", "-u", "origin", "feat")
		land.host.change = land.host.template
		land.host.change.Body = each.body
		land.host.opened = true
		out := land.expect(each.code, each.state)
		if each.code == 1 {
			contains(t, out, "fails the changelog rule")
			land.noMerge()
		}
	}
}

// A hand-over is judged as a merge would be: --prepare on a description that fails the changelog
// rule is refused, not handed to a person on a check result read by commit.
func TestAHandOverJudgesTheDescriptionFirst(t *testing.T) {
	land := newLandRepo(t, changesSettings, map[string]string{"CHANGELOG.md": "# Changelog\n"}, nil)
	land.Git("push", "-q", "-u", "origin", "feat")
	land.host.change = land.host.template
	land.host.change.Body = "What it does.\n"
	land.host.opened = true
	out := land.expect(1, "refused", "--prepare")
	contains(t, out, "fails the changelog rule")
	land.noMerge()
}

// The changelog rule is judged on a new change's description before anything is pushed or opened.
func TestANewDescriptionFailingTheChangelogRuleIsNotOpened(t *testing.T) {
	land := newLandRepo(t, changesSettings, map[string]string{"CHANGELOG.md": "# Changelog\n"}, nil)
	out := land.expect(1, "refused", "--title", "a feature")
	contains(t, out, "fails the changelog rule")
	if len(land.host.opens) != 0 || land.remoteBranch("feat") != "" {
		t.Fatalf("opened %v, pushed %q", land.host.opens, land.remoteBranch("feat"))
	}
	bodyFile := filepath.Join(t.TempDir(), "body.md")
	if err := os.WriteFile(bodyFile, []byte("What it does.\n\nChanges: none (a test)\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	land.expect(0, "landed", "--title", "a feature", "--body-file", bodyFile)
}

// A description built from several commits carries their newest `Changes:` line, as it does their
// Card line, so D1 judges what the commits say (issue #181).
func TestTheChangesLineIsTakenFromTheCommits(t *testing.T) {
	land := newLandRepo(t, changesSettings, map[string]string{"CHANGELOG.md": "# Changelog\n"}, nil)
	land.Git("commit", "-q", "--allow-empty", "-m", "second step", "-m", "Changes: none (a test)")
	land.host.template.HeadSHA = land.Git("rev-parse", "feat")
	land.expect(0, "landed", "--title", "a feature")
	want := "- feature\n- second step\n\nChanges: none (a test)\n"
	if len(land.host.opens) != 1 || land.host.opens[0].Body != want {
		t.Fatalf("opens %+v, want a description %q", land.host.opens, want)
	}
}

// --- checks ------------------------------------------------------------------------------------

func TestRulesUnreadWithListedChecksRequireOnlyThose(t *testing.T) {
	land := newLandRepo(t, listedSettings, nil, nil)
	land.host.rules = []hosting.Rules{{Unread: "the plan does not include rulesets"}}
	land.host.checks = passing(check("test", hosting.Pass), check("lint", hosting.Fail))
	head := land.Git("rev-parse", "feat")
	out := land.expect(0, "landed", "--title", "a feature")
	contains(t, out, "wait for the required checks (test)")
	contains(t, out, "not required: lint fail")
	land.mergedOnceAt(head)
}

func TestRulesUnreadWithoutListedChecksWaitReportAndStopForAPerson(t *testing.T) {
	land := newLandRepo(t, greenSettings, nil, nil)
	land.host.rules = []hosting.Rules{{Unread: "the plan does not include rulesets"}}
	land.host.checks = func(call int, change hosting.Change) []hosting.Check {
		if call == 1 {
			return onHead(change, []hosting.Check{check("test", hosting.Pending)})
		}
		return onHead(change, []hosting.Check{check("test", hosting.Fail)})
	}
	out := land.expect(6, "ready for a person", "--title", "a feature")
	contains(t, out, "the base's rules cannot be read (the plan does not include rulesets)")
	contains(t, out, "not required: test fail") // reported, never a blocker
	if len(land.clock.sleeps) == 0 {
		t.Fatal("it did not wait for the checks to settle")
	}
	land.noMerge()
}

func TestRulesRequiringNoCheckStopForAPerson(t *testing.T) {
	land := newLandRepo(t, greenSettings, nil, nil)
	land.host.rules = []hosting.Rules{{ChecksRead: true, MethodsRead: true, Methods: []hosting.Method{hosting.Squash}}}
	out := land.expect(6, "ready for a person", "--title", "a feature")
	contains(t, out, "the base's rules require no check and `land.checks` lists none")
	land.noMerge()
}

// A new repository with no CI: the rules require none and no check ever registers. It stops
// ready for a person once checks had time to appear, not pending at the deadline.
func TestABaseWithNoCheckAtAllStopsForAPerson(t *testing.T) {
	land := newLandRepo(t, greenSettings, nil, nil)
	land.host.rules = []hosting.Rules{{ChecksRead: true, MethodsRead: true, Methods: []hosting.Method{hosting.Squash}}}
	land.host.checks = nil
	out := land.expect(6, "ready for a person", "--title", "a feature")
	contains(t, out, "nothing to wait for")
	land.noMerge()
}

func TestARequiredCheckFailingIsRefused(t *testing.T) {
	for _, state := range []hosting.State{hosting.Fail, hosting.Cancelled} {
		t.Run(string(state), func(t *testing.T) {
			land := newLandRepo(t, greenSettings, nil, nil)
			land.host.checks = passing(check("test", state))
			out := land.expect(1, "refused", "--title", "a feature")
			contains(t, out, "required check(s) of #7 did not pass: test")
			land.noMerge()
		})
	}
}

func TestAFailingCheckThatIsNotRequiredDoesNotBlockTheLanding(t *testing.T) {
	land := newLandRepo(t, greenSettings, nil, nil)
	land.host.checks = passing(check("test", hosting.Pass), check("flaky", hosting.Fail))
	land.expect(0, "landed", "--title", "a feature")
	land.mergedOnceAt(land.Git("rev-parse", "feat"))
}

func TestChecksStillPendingAtTheDeadlineArePending(t *testing.T) {
	land := newLandRepo(t, greenSettings, nil, nil)
	land.host.checks = passing(check("test", hosting.Pending))
	out := land.expect(3, "pending", "--title", "a feature", "--timeout", "60", "--interval", "20")
	contains(t, out, "still pending at the deadline: test")
	land.noMerge()
}

// --- races -------------------------------------------------------------------------------------

func TestTheHeadMovingDuringTheWaitIsMoved(t *testing.T) {
	land := newLandRepo(t, greenSettings, nil, nil)
	land.host.checks = passing(check("test", hosting.Pending))
	land.host.beforeRead = func(host *fakeHost, read int) {
		if read == 4 { // the second look of the wait
			host.change.HeadSHA = strings.Repeat("e", 40)
		}
	}
	out := land.expect(4, "moved", "--title", "a feature")
	contains(t, out, "the head of #7 moved")
	land.noMerge()
}

// openBehindTheBranch is change #7 open at feat's first commit, pushed, with a second commit on feat
// that is not; it returns the second commit.
func (land *landRepo) openBehindTheBranch() string {
	land.T.Helper()
	land.Git("push", "-q", "-u", "origin", "feat")
	land.host.change = land.host.template
	land.host.opened = true
	return land.Commit("second step", map[string]string{"c.txt": "three\n"})
}

// The head jst land pushed itself is not a move, though the host shows the push a read later
// (issue #182).
func TestTheHeadThisCallPushedIsNotAMove(t *testing.T) {
	land := newLandRepo(t, greenSettings, nil, nil)
	oldHead := land.host.template.HeadSHA
	pushed := land.openBehindTheBranch()
	land.host.beforeRead = func(host *fakeHost, read int) {
		if read >= 2 && host.change.HeadSHA == oldHead {
			host.change.HeadSHA = pushed
		}
	}
	out := land.expect(0, "landed")
	contains(t, out, "pushed feat")
	land.mergedOnceAt(pushed)
}

// A head that is neither the one before the push nor the one pushed is someone else's push: moved.
func TestAForeignPushAfterThisCallsPushIsMoved(t *testing.T) {
	land := newLandRepo(t, greenSettings, nil, nil)
	land.openBehindTheBranch()
	land.host.beforeRead = func(host *fakeHost, read int) {
		if read == 1 {
			host.change.HeadSHA = strings.Repeat("e", 40)
		}
	}
	out := land.expect(4, "moved")
	contains(t, out, "someone else pushed")
	land.noMerge()
}

// A foreign push right after the host showed this call's push is a move too: the policy is judged
// only on the head this call pushed.
func TestAForeignPushAfterThePushShowedIsMoved(t *testing.T) {
	land := newLandRepo(t, greenSettings, nil, nil)
	pushed := land.openBehindTheBranch()
	land.host.beforeRead = func(host *fakeHost, read int) {
		switch read {
		case 1: // the wait for the push
			host.change.HeadSHA = pushed
		case 2: // the policy's first read
			host.change.HeadSHA = strings.Repeat("e", 40)
		}
	}
	out := land.expect(4, "moved", "--title", "a feature")
	contains(t, out, "the head of #7 moved from "+short(pushed, 8))
	land.noMerge()
}

// The landing stays bound to its head when the base moves and the policy is judged again: a push
// from elsewhere before that read is moved, not judged and merged.
func TestAForeignPushBeforeThePolicyIsJudgedAgainIsMoved(t *testing.T) {
	land := newLandRepo(t, greenSettings, nil, nil)
	moved := land.advanceMain("c.txt")
	land.host.beforeRead = func(host *fakeHost, read int) {
		switch read {
		case 3: // after the checks of the first look were read
			host.change.BaseSHA = moved
		case 6: // the policy's read at the new base
			host.change.HeadSHA = strings.Repeat("e", 40)
		}
	}
	out := land.expect(4, "moved", "--title", "a feature")
	contains(t, out, "the head of #7 moved")
	land.noMerge()
}

// With nothing to push, the landing is bound to the head read when the change was selected.
func TestAForeignPushBeforeTheFirstPolicyReadIsMoved(t *testing.T) {
	land := newLandRepo(t, greenSettings, nil, nil)
	land.Git("push", "-q", "-u", "origin", "feat")
	land.host.change = land.host.template
	land.host.opened = true
	land.host.beforeRead = func(host *fakeHost, read int) {
		if read == 1 {
			host.change.HeadSHA = strings.Repeat("e", 40)
		}
	}
	out := land.expect(4, "moved")
	contains(t, out, "the head of #7 moved")
	land.noMerge()
}

// A push from elsewhere that shows while the host updates the branch is not taken for the update.
func TestAForeignPushDuringTheBranchUpdateIsMoved(t *testing.T) {
	land := newLandRepo(t, greenSettings, nil, nil)
	fresh := requiresTest
	fresh.UpToDate = true
	land.host.rules = []hosting.Rules{fresh}
	land.host.template.BaseSHA = land.advanceMain("c.txt")
	land.host.template.Behind = true
	land.host.onUpdate = func(host *fakeHost) error {
		place := land.side()
		land.GitIn(place, "fetch", "-q", "origin")
		land.GitIn(place, "checkout", "-q", "-B", "feat", "origin/feat")
		if err := os.WriteFile(filepath.Join(place, "d.txt"), []byte("elsewhere\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		land.GitIn(place, "add", "-A")
		land.GitIn(place, "commit", "-q", "-m", "pushed elsewhere")
		land.GitIn(place, "push", "-q", "origin", "feat")
		host.change.HeadSHA, host.change.Behind = land.remoteBranch("feat"), false
		return nil
	}
	out := land.expect(4, "moved", "--title", "a feature")
	contains(t, out, "not the update of its branch")
	land.noMerge()
}

// A merge of another branch into the head, pushed elsewhere during the update, is not the update
// either: the update merges the base.
func TestAForeignMergeDuringTheBranchUpdateIsMoved(t *testing.T) {
	land := newLandRepo(t, greenSettings, nil, nil)
	fresh := requiresTest
	fresh.UpToDate = true
	land.host.rules = []hosting.Rules{fresh}
	land.host.template.BaseSHA = land.advanceMain("c.txt")
	land.host.template.Behind = true
	land.host.onUpdate = func(host *fakeHost) error {
		place := land.side()
		land.GitIn(place, "fetch", "-q", "origin")
		land.GitIn(place, "checkout", "-q", "-B", "other", "origin/feat~1")
		if err := os.WriteFile(filepath.Join(place, "d.txt"), []byte("other\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		land.GitIn(place, "add", "-A")
		land.GitIn(place, "commit", "-q", "-m", "another feature")
		land.GitIn(place, "checkout", "-q", "-B", "feat", "origin/feat")
		land.GitIn(place, "merge", "-q", "--no-edit", "other")
		land.GitIn(place, "push", "-q", "origin", "feat")
		host.change.HeadSHA, host.change.Behind = land.remoteBranch("feat"), false
		return nil
	}
	out := land.expect(4, "moved", "--title", "a feature")
	contains(t, out, "not the update of its branch")
	land.noMerge()
}

// After a person confirmed, the change is judged again at the head they were shown.
func TestAForeignPushWhileThePersonAnswersIsMoved(t *testing.T) {
	land := newLandRepo(t, deploySettings, nil, map[string]string{"deploy/x": "x\n"})
	land.terminal, land.stdin = true, "7\n"
	land.host.beforeRead = func(host *fakeHost, read int) {
		if read == 5 { // the first read after the answer
			host.change.HeadSHA = strings.Repeat("e", 40)
		}
	}
	out := land.expect(4, "moved", "--confirm", "--title", "a feature")
	contains(t, out, "the head of #7 moved")
	land.noMerge()
}

// A description edited while the push shows is not written over by --card: moved.
func TestADescriptionEditedWhileThePushShowsIsMoved(t *testing.T) {
	land := newLandRepo(t, cardSettings, firstCard, nil)
	land.host.template.Body = "Card: APP-1\n"
	land.openBehindTheBranch()
	land.host.beforeRead = func(host *fakeHost, read int) {
		if read == 1 {
			host.change.Body = "Edited.\n\nCard: APP-1\n"
		}
	}
	out := land.expect(4, "moved", "--card", "APP-1")
	contains(t, out, "the description of #7 was edited")
	if len(land.host.descriptions) != 0 {
		t.Fatalf("the description was written over: %q", land.host.descriptions)
	}
}

// The base seen moved by the recheck's last read of the change says what to do, as the tip does.
func TestABaseMovedAtTheLastReadNamesSync(t *testing.T) {
	land := newLandRepo(t, greenSettings, nil, nil)
	// Reads: 1 the policy, 2 and 3 the wait, 4 mergeability, 5 and 6 the recheck.
	land.host.beforeRead = func(host *fakeHost, read int) {
		if read == 6 {
			host.change.BaseSHA = strings.Repeat("d", 40)
		}
	}
	out := land.expect(4, "moved", "--title", "a feature")
	contains(t, out, "`jst sync`")
	land.noMerge()
}

func TestTheHeadMovingBetweenTheWaitAndTheRecheckIsMoved(t *testing.T) {
	land := newLandRepo(t, greenSettings, nil, nil)
	// Reads: 1 the policy, 2 and 3 the wait (green), 4 mergeability, 5 the recheck.
	land.host.beforeRead = func(host *fakeHost, read int) {
		if read == 5 {
			host.change.HeadSHA = strings.Repeat("e", 40)
		}
	}
	out := land.expect(4, "moved", "--title", "a feature")
	contains(t, out, "GREEN")
	contains(t, out, "the head of #7 moved")
	land.noMerge()
}

func TestARequiredCheckRerunRedBeforeTheRecheckIsMoved(t *testing.T) {
	land := newLandRepo(t, greenSettings, nil, nil)
	land.host.checks = func(call int, change hosting.Change) []hosting.Check {
		if call == 1 {
			return onHead(change, []hosting.Check{check("test", hosting.Pass)})
		}
		return onHead(change, []hosting.Check{check("test", hosting.Fail)})
	}
	out := land.expect(4, "moved", "--title", "a feature")
	contains(t, out, "a required check of #7 no longer passes (test)")
	land.noMerge()
}

// The base moving during the wait sends the change back to step 2: the policy is judged at the
// new base, and it lands at the new base.
func TestTheBaseMovingDuringTheWaitJudgesThePolicyAgain(t *testing.T) {
	land := newLandRepo(t, greenSettings, nil, nil)
	moved := land.advanceMain("c.txt")
	land.host.beforeRead = func(host *fakeHost, read int) {
		if read == 3 { // after the checks of the first look were read
			host.change.BaseSHA = moved
		}
	}
	land.expect(0, "landed", "--title", "a feature")
	land.mergedOnceAt(land.Git("rev-parse", "feat"))
	if land.host.ruleCalls < 3 {
		t.Fatalf("the rules were read %d times: the policy was not judged again", land.host.ruleCalls)
	}
}

func TestALostMergeAnswerIsSettledByReadingTheChange(t *testing.T) {
	land := newLandRepo(t, greenSettings, nil, nil)
	land.host.mergeAnswer = func(host *fakeHost, request hosting.MergeRequest) (hosting.Merged, error) {
		host.change.State = "merged"
		return hosting.Merged{}, errors.New("connection reset")
	}
	head := land.Git("rev-parse", "feat")
	out := land.expect(0, "landed", "--title", "a feature")
	contains(t, out, "the answer to the merge was lost (connection reset)")
	land.mergedOnceAt(head)
	if land.remoteBranch("feat") != "" {
		t.Fatal("the remote branch is still there")
	}
}

// A person queues it with --confirm: the change is enqueued at the checked head and lands.
func TestAPersonQueuesTheChangeWithConfirm(t *testing.T) {
	land := newLandRepo(t, greenSettings, nil, nil)
	queued := requiresTest
	queued.Queue = true
	land.host.rules = []hosting.Rules{queued}
	land.host.queueMergesAfter = 3
	land.terminal, land.stdin = true, "7\n"
	head := land.Git("rev-parse", "feat")
	out := land.expect(0, "landed", "--confirm", "--title", "a feature")
	contains(t, out, "in the host's merge queue")
	if !slices.Equal(land.host.enqueued, []string{head}) || len(land.host.merges) != 0 {
		t.Fatalf("enqueued %v, merges %+v", land.host.enqueued, land.host.merges)
	}
}

func TestTheHostsQueueHoldingPastTheDeadlineIsPending(t *testing.T) {
	land := newLandRepo(t, greenSettings, nil, nil)
	queued := requiresTest
	queued.Queue = true
	land.host.rules = []hosting.Rules{queued}
	land.terminal, land.stdin = true, "7\n"
	out := land.expect(3, "pending", "--confirm", "--title", "a feature", "--timeout", "60", "--interval", "20")
	contains(t, out, "still in the merge queue at the deadline")
	if len(land.host.enqueued) != 1 || land.remoteBranch("feat") == "" {
		t.Fatalf("enqueued %v; the remote branch must be kept", land.host.enqueued)
	}
}

// --- freshness ---------------------------------------------------------------------------------

func TestABranchBehindAnUpToDateBaseIsUpdatedAndJudgedAgain(t *testing.T) {
	land := newLandRepo(t, greenSettings, nil, nil)
	fresh := requiresTest
	fresh.UpToDate = true
	land.host.rules = []hosting.Rules{fresh}
	oldHead := land.Git("rev-parse", "feat")
	land.host.template.BaseSHA = land.advanceMain("c.txt")
	land.host.template.Behind = true
	newHead := ""
	land.host.onUpdate = func(host *fakeHost) error {
		place := land.side()
		land.GitIn(place, "fetch", "-q", "origin")
		land.GitIn(place, "checkout", "-q", "-B", "feat", "origin/feat")
		land.GitIn(place, "merge", "-q", "--no-edit", "origin/main")
		land.GitIn(place, "push", "-q", "origin", "feat")
		newHead = land.remoteBranch("feat")
		host.change.HeadSHA, host.change.Behind = newHead, false
		return nil
	}
	out := land.expect(0, "landed", "--title", "a feature")
	contains(t, out, "judging it again")
	if !slices.Equal(land.host.updates, []string{oldHead}) {
		t.Fatalf("updates %v, want one at %s", land.host.updates, oldHead)
	}
	land.mergedOnceAt(newHead)
	if land.remoteBranch("feat") != "" {
		t.Fatal("the remote branch is still there")
	}
}

const passSettings = `{"jackstay_schema": 3, "project": "demo", "github": {"account": "someone", "repository": "owner/checkout"},
 "land": {"autonomy": "merge-when-green", "changed_pass": true}}`

// changedPass is the run log's last line of a passing `jst test changed` from a clean tree at head
// on base.
func (land *landRepo) changedPass(head, base string) receipts.Record {
	land.T.Helper()
	return receipts.Record{"event": receipts.EventRun, "project": "demo", "run_id": "run-1", "asked": "changed", "scope": "quick",
		"outcome": receipts.OutcomePassed, "head": head, "clean": true, "clean_at_end": true, "base": base,
		"merge_base": land.Git("merge-base", base, head)}
}

// Without a pass of `jst test changed` for the head, jst land refuses before it pushes, and names
// the pass it looked for.
func TestNoChangedPassIsRefusedBeforeThePushAndNamesThePass(t *testing.T) {
	land := newLandRepo(t, passSettings, nil, nil)
	head, base := land.Git("rev-parse", "feat"), land.remoteBranch("main")
	stale := land.changedPass(head, base)
	stale["clean"] = false
	land.records = []receipts.Record{stale}
	out := land.expect(1, "refused", "--title", "a feature")
	contains(t, out, "no passing `jst test changed`")
	contains(t, out, "head "+head[:12]+", merge base "+base[:12]+" with main")
	if land.remoteBranch("feat") != "" || len(land.host.opens) != 0 {
		t.Fatal("pushed or opened without a pass")
	}
}

func TestAChangedPassForTheHeadAndBaseLands(t *testing.T) {
	land := newLandRepo(t, passSettings, nil, nil)
	head := land.Git("rev-parse", "feat")
	land.records = []receipts.Record{land.changedPass(head, land.remoteBranch("main"))}
	out := land.expect(0, "landed", "--title", "a feature")
	contains(t, out, "a passing `jst test changed` vouches for")
	land.mergedOnceAt(head)
}

// advanceBaseWhileWaiting moves main on while the checks are waited for, after the pass at the
// head on the old tip; the head's merge base with main stays the same. It is the new tip.
func (land *landRepo) advanceBaseWhileWaiting() *string {
	land.T.Helper()
	head, old := land.Git("rev-parse", "feat"), land.remoteBranch("main")
	land.records = []receipts.Record{land.changedPass(head, old)}
	moved := ""
	land.host.beforeRead = func(host *fakeHost, read int) {
		if read == 3 {
			moved = land.advanceMain("c.txt")
			host.change.BaseSHA = moved
		}
	}
	return &moved
}

// `jst test changed` selects by the merge base, so a pass on an older tip with the same merge base
// tested what is merged: the base moving on alone needs no rerun.
func TestAPassOnAnOlderTipWithTheSameMergeBaseLands(t *testing.T) {
	land := newLandRepo(t, passSettings, nil, nil)
	land.advanceBaseWhileWaiting()
	out := land.expect(0, "landed", "--title", "a feature")
	contains(t, out, "a passing `jst test changed` vouches for")
	land.mergedOnceAt(land.Git("rev-parse", "feat"))
}

// A scope given the base by name ({base}) may read its tip, so there the pass must have run on the
// tip the change merges onto: one on an older tip is refused as the base moving, never re-checked.
func TestWhereAScopeReadsTheBaseAPassOnAnOlderTipIsRefused(t *testing.T) {
	settings := strings.Replace(passSettings, `"land":`, `"test": {"scopes": {"lint": {"run": ["true", "{base}"]}}}, "land":`, 1)
	land := newLandRepo(t, settings, nil, nil)
	moved := land.advanceBaseWhileWaiting()
	out := land.expect(1, "refused", "--title", "a feature")
	contains(t, out, "base moved, rerun jst test changed")
	contains(t, out, "main at "+(*moved)[:12])
	contains(t, out, "a scope reads {base}")
	land.noMerge()
}

// The setting is read from the base's file: off there, no pass is needed.
func TestChangedPassOffNeedsNoPass(t *testing.T) {
	land := newLandRepo(t, strings.Replace(passSettings, `"changed_pass": true`, `"changed_pass": false`, 1), nil, nil)
	land.expect(0, "landed", "--title", "a feature")
}

// --card on an open change replaces the Card line of its description (issue #145).
func TestCardOnAnOpenChangeReplacesItsCardLine(t *testing.T) {
	land := newLandRepo(t, cardSettings, firstCard, nil)
	land.Git("push", "-q", "-u", "origin", "feat")
	land.host.change = land.host.template
	land.host.change.Body = "What it does.\n\nCard: APP-9\n"
	land.host.opened = true
	land.expect(0, "landed", "--card", "APP-1")
	if want := "What it does.\n\nCard: APP-1\n"; len(land.host.descriptions) != 1 || land.host.descriptions[0] != want {
		t.Fatalf("descriptions %q, want one %q", land.host.descriptions, want)
	}
	if len(land.host.merges) != 1 || land.host.merges[0].Body != "What it does.\n\nCard: APP-1\n" {
		t.Fatalf("merges %+v", land.host.merges)
	}
}

// A Card line no card backs is refused before the open change's description is touched.
func TestABadCardOnAnOpenChangeChangesNothing(t *testing.T) {
	land := newLandRepo(t, cardSettings, firstCard, nil)
	land.Git("push", "-q", "-u", "origin", "feat")
	land.host.change = land.host.template
	land.host.change.Body = "Card: APP-1\n"
	land.host.opened = true
	out := land.expect(1, "refused", "--card", "APP-9")
	contains(t, out, "APP-9")
	if len(land.host.descriptions) != 0 {
		t.Fatalf("the description was changed: %q", land.host.descriptions)
	}
}

// Without --card or --body-file, the description is built from the commits and its Card line is
// theirs.
func TestTheCardLineIsTakenFromTheCommits(t *testing.T) {
	land := newLandRepo(t, cardSettings, firstCard, nil)
	land.Git("commit", "-q", "--allow-empty", "-m", "second step", "-m", "Card: APP-1")
	land.host.template.HeadSHA = land.Git("rev-parse", "feat")
	land.expect(0, "landed", "--title", "a feature")
	want := "- feature\n- second step\n\nCard: APP-1\n"
	if len(land.host.opens) != 1 || land.host.opens[0].Body != want {
		t.Fatalf("opens %+v, want a description %q", land.host.opens, want)
	}
}

// Neither the flags nor the commits give a Card line: refused before anything is pushed.
func TestNoCardLineInTheFlagsOrTheCommitsIsRefused(t *testing.T) {
	land := newLandRepo(t, cardSettings, firstCard, nil)
	out := land.expect(1, "refused", "--title", "a feature")
	contains(t, out, "no commit of the branch has one")
	if land.remoteBranch("feat") != "" || len(land.host.opens) != 0 {
		t.Fatal("pushed or opened without a Card line")
	}
}

// A change only a person may land is handed over without a pass: jst land does not merge it.
func TestAHumanPathChangeIsHandedOverWithoutAPass(t *testing.T) {
	settings := strings.Replace(passSettings, `"changed_pass": true`, `"changed_pass": true, "human_paths": ["deploy/**"]`, 1)
	land := newLandRepo(t, settings, nil, map[string]string{"deploy/app.yaml": "x\n"})
	out := land.expect(6, "ready for a person", "--title", "a deploy change")
	contains(t, out, "deploy/app.yaml")
	land.noMerge()
}

// --closes writes the --card cards `ID (closes)`; each must be done or verified in the merge.
func TestClosesNeedsTheCardFinishedInTheMerge(t *testing.T) {
	land := newLandRepo(t, cardSettings, firstCard, nil)
	out := land.expect(1, "refused", "--title", "a feature", "--card", "APP-1", "--closes")
	contains(t, out, "[card-closes-open]")
	contains(t, out, "cards/APP-1-x.md")
	if land.remoteBranch("feat") != "" || len(land.host.opens) != 0 {
		t.Fatal("pushed or opened with a card not finished")
	}
	land.Commit("finish APP-1", map[string]string{"cards/APP-1-x.md": "---\n{\"id\": \"APP-1\", \"state\": \"done\"}\n---\n# APP-1\n"})
	land.host.template.HeadSHA = land.Git("rev-parse", "feat")
	land.expect(0, "landed", "--title", "a feature", "--card", "APP-1", "--closes")
	if len(land.host.opens) != 1 || land.host.opens[0].Body != "Card: APP-1 (closes)\n" {
		t.Fatalf("opens %+v", land.host.opens)
	}
}

// --closes goes with --card ID.
func TestClosesNeedsACard(t *testing.T) {
	land := newLandRepo(t, cardSettings, firstCard, nil)
	land.expect(2, "invalid", "--title", "a feature", "--closes")
	land.expect(2, "invalid", "--title", "a feature", "--card", "none", "--reason", "x", "--closes")
	land.expect(2, "invalid", "--title", "a feature", "--card", "APP-1", "--closes", "APP-2")
}

// bind binds the branch feat to cards, as `jst start feat --card ID` does.
func (land *landRepo) bind(ids ...string) {
	land.T.Helper()
	if err := cardbinding.Set(context.Background(), gitcli.Git{Dir: land.Root}, "feat", ids); err != nil {
		land.T.Fatal(err)
	}
}

// Without --card the cards the branch is bound to name the change: the description names them,
// first, beside the commits' lines.
func TestTheBoundCardsStandInForCard(t *testing.T) {
	land := newLandRepo(t, cardSettings, firstCard, nil)
	land.bind("APP-1")
	out := land.expect(0, "landed", "--title", "a feature")
	contains(t, out, "bound cards: APP-1 (policy at ")
	if len(land.host.opens) != 1 || land.host.opens[0].Body != "Card: APP-1\n" {
		t.Fatalf("opens %+v", land.host.opens)
	}
}

// A tag with the branch's name changes neither the branch jst land lands nor its binding.
func TestATagOfTheBranchsNameKeepsItsBinding(t *testing.T) {
	land := newLandRepo(t, cardSettings, firstCard, nil)
	land.bind("APP-1")
	land.Git("tag", "feat")
	out := land.expect(0, "landed", "--title", "a feature")
	contains(t, out, "bound cards: APP-1 (policy at ")
	if len(land.host.opens) != 1 || land.host.opens[0].Body != "Card: APP-1\n" {
		t.Fatalf("opens %+v", land.host.opens)
	}
}

// A binding made under another spelling of the branch's name is its own where the clone folds case.
func TestABindingOfAnotherSpellingStandsInWhereCaseFolds(t *testing.T) {
	land := newLandRepo(t, cardSettings, firstCard, nil)
	land.Git("config", "core.ignorecase", "true")
	if err := cardbinding.Set(context.Background(), gitcli.Git{Dir: land.Root}, "Feat", []string{"APP-1"}); err != nil {
		t.Fatal(err)
	}
	contains(t, land.expect(0, "landed", "--title", "a feature"), "bound cards: APP-1 (policy at ")
}

// A bound card joins the union of the commits' lines: a `(closes)` a commit gives is kept.
func TestABoundCardKeepsTheCommitsCloses(t *testing.T) {
	land := newLandRepo(t, cardSettings, twoCards, nil)
	twoCardsCommits(land)
	land.bind("APP-2")
	land.expect(0, "landed", "--title", "two slices")
	want := "- feature\n- first slice\n- second slice\n\nCard: APP-2 (closes), APP-1\n" +
		"Batch-member: slice-2@0123456789abcdef0123456789abcdef01234567\n"
	if len(land.host.opens) != 1 || land.host.opens[0].Body != want {
		t.Fatalf("opens %+v, want a description %q", land.host.opens, want)
	}
}

// A bare --closes finishes every bound card; --closes ID one of them, and an ID the branch is not
// bound to is refused.
func TestClosesFinishesTheBoundCards(t *testing.T) {
	land := newLandRepo(t, cardSettings, twoCards, nil)
	land.bind("APP-1", "APP-2")
	out := land.expect(2, "invalid", "--title", "a feature", "--closes", "APP-3")
	contains(t, out, "the cards branch feat is bound to are APP-1, APP-2")
	land.expect(1, "refused", "--title", "a feature", "--closes")
	land.expect(0, "landed", "--title", "a feature", "--closes", "APP-2")
	if len(land.host.opens) != 1 || land.host.opens[0].Body != "Card: APP-1, APP-2 (closes)\n" {
		t.Fatalf("opens %+v", land.host.opens)
	}
}

// A bound card whose ID the base's cards.id does not match is refused, naming it and the rule,
// before anything is pushed: the union would drop it, and the closure --closes asks for with it.
func TestABoundCardTheBaseCannotReadIsRefused(t *testing.T) {
	land := newLandRepo(t, cardSettings, twoCards, nil)
	land.bind("APP-2", "T-171a")
	land.Commit("APP-1 work\n\nCard: APP-1", map[string]string{"c.txt": "three\n"})
	land.host.template.HeadSHA = land.Git("rev-parse", "feat")
	out := land.expect(2, "invalid", "--title", "a feature", "--closes", "T-171a")
	contains(t, out, "branch feat is bound to T-171a, which is no card ID by the base's `cards.id` (APP-[0-9]+)")
	contains(t, out, "`jst cards assign ID --branch feat`, `jst cards unassign T-171a --branch feat`")
	land.expect(2, "invalid", "--title", "a feature")
	if land.remoteBranch("feat") != "" || len(land.host.opens) != 0 {
		t.Fatal("pushed or opened with a binding the base cannot read")
	}
}

// On an open change request a bound card changes nothing without --closes: a second call must not
// undo the `(closes)` an earlier one wrote. With --closes it rewrites the Card line.
func TestABoundCardLeavesAnOpenChangeAsItIs(t *testing.T) {
	for _, closes := range []bool{false, true} {
		land := newLandRepo(t, cardSettings, twoCards, nil)
		land.bind("APP-2")
		land.Git("push", "-q", "-u", "origin", "feat")
		land.host.change = land.host.template
		land.host.opened = true
		if !closes {
			land.host.change.Body = "What it does.\n\nCard: APP-2 (closes)\n"
			land.expect(0, "landed")
			if len(land.host.descriptions) != 0 {
				t.Fatalf("the description was changed: %q", land.host.descriptions)
			}
			continue
		}
		land.host.change.Body = "What it does.\n\nCard: APP-2\n"
		land.expect(0, "landed", "--closes")
		if want := "What it does.\n\nCard: APP-2 (closes)\n"; len(land.host.descriptions) != 1 || land.host.descriptions[0] != want {
			t.Fatalf("descriptions %q, want one %q", land.host.descriptions, want)
		}
	}
}

// A description built from the commits keeps every line that says what a commit reverts, so
// `jst cards --check` sees a revert of more than one commit.
func TestTheFilledDescriptionKeepsTheRevertLines(t *testing.T) {
	land := newLandRepo(t, cardSettings, firstCard, nil)
	land.Git("commit", "-q", "--allow-empty", "-m", "Revert a", "-m", "This reverts commit 0123456789abcdef0123456789abcdef01234567.")
	land.Git("commit", "-q", "--allow-empty", "-m", "Revert b", "-m", "Reverts owner/checkout#5", "-m", "Card: APP-1")
	land.host.template.HeadSHA = land.Git("rev-parse", "feat")
	land.expect(0, "landed", "--title", "reverts")
	want := "- feature\n- Revert a\n- Revert b\n\nThis reverts commit 0123456789abcdef0123456789abcdef01234567.\nReverts owner/checkout#5\n\nCard: APP-1\n"
	if len(land.host.opens) != 1 || land.host.opens[0].Body != want {
		t.Fatalf("opens %+v, want a description %q", land.host.opens, want)
	}
}

// --card without --body-file keeps the branch's revert lines beside the given Card line.
func TestCardKeepsTheRevertLines(t *testing.T) {
	land := newLandRepo(t, cardSettings, firstCard, nil)
	land.Git("commit", "-q", "--allow-empty", "-m", "Revert \"feature\"", "-m", "This reverts commit 0123456789abcdef0123456789abcdef01234567.")
	land.host.template.HeadSHA = land.Git("rev-parse", "feat")
	land.expect(0, "landed", "--title", "revert", "--card", "APP-1")
	want := "This reverts commit 0123456789abcdef0123456789abcdef01234567.\n\nCard: APP-1\n"
	if len(land.host.opens) != 1 || land.host.opens[0].Body != want {
		t.Fatalf("opens %+v, want a description %q", land.host.opens, want)
	}
}

// twoCardsCommits gives the branch a commit naming APP-1 and one closing APP-2 (finished in the
// base) that carries a `Batch-member:` line.
func twoCardsCommits(land *landRepo) {
	land.Git("commit", "-q", "--allow-empty", "-m", "first slice", "-m", "Card: APP-1")
	land.Git("commit", "-q", "--allow-empty", "-m", "second slice", "-m", "Card: APP-2 (closes)\nBatch-member: slice-2@0123456789abcdef0123456789abcdef01234567")
	land.host.template.HeadSHA = land.Git("rev-parse", "feat")
}

var twoCards = map[string]string{"cards/APP-1-x.md": "---\n{\"id\": \"APP-1\", \"state\": \"active\"}\n---\n# APP-1\n",
	"cards/APP-2-y.md": "---\n{\"id\": \"APP-2\", \"state\": \"done\"}\n---\n# APP-2\n"}

// A description that lacks a card or a `(closes)` a commit gives is refused before anything is
// pushed, with the lines to paste and the commit that brought each (card-line-incomplete).
func TestADescriptionLackingACommitsCardIsRefused(t *testing.T) {
	land := newLandRepo(t, cardSettings, twoCards, nil)
	twoCardsCommits(land)
	bodyFile := filepath.Join(t.TempDir(), "body.md")
	if err := os.WriteFile(bodyFile, []byte("What it does.\n\nCard: APP-1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := land.expect(1, "refused", "--title", "two slices", "--body-file", bodyFile)
	contains(t, out, "[card-line-incomplete]")
	contains(t, out, "`Card: APP-1, APP-2 (closes)`")
	contains(t, out, "`Batch-member: slice-2@0123456789abcdef0123456789abcdef01234567`")
	contains(t, out, "APP-2, named by commit "+land.Git("rev-parse", "--short=10", "feat"))
	if land.remoteBranch("feat") != "" || len(land.host.opens) != 0 {
		t.Fatal("pushed or opened with an incomplete description")
	}
	// --card stands for the Card lines, so it too must name what the commits name.
	out = land.expect(1, "refused", "--title", "two slices", "--card", "APP-1")
	contains(t, out, "[card-line-incomplete]")
}

// jst land judges as jst lint pr does: what the base has landed since the commits of a lower branch
// left it (its card, closure and batch member) is not asked of the upper description, and is again
// once that landing is reverted.
func TestALandedLowerBranchAsksForNothing(t *testing.T) {
	for name, reverted := range map[string]bool{"landed": false, "landed and reverted": true} {
		t.Run(name, func(t *testing.T) {
			land := newLandRepo(t, cardSettings, twoCards, nil)
			land.Commit("lower\n\nCard: APP-2 (closes)\nBatch-member: slice-2@0123456789abcdef0123456789abcdef01234567",
				map[string]string{"log.md": "- lower\n"})
			land.Git("checkout", "-q", "main")
			land.Git("merge", "-q", "--squash", "feat")
			land.Commit("the lower change (#6)\n\nCard: APP-2 (closes)\nBatch-member: slice-2@0123456789abcdef0123456789abcdef01234567", nil)
			land.Git("checkout", "-q", "feat")
			land.Git("merge", "-q", "-m", "Merge main", "main")
			land.Commit("upper\n\nCard: APP-1", map[string]string{"upper.txt": "upper\n"})
			land.Git("checkout", "-q", "main")
			if reverted {
				land.Git("revert", "--no-edit", "HEAD")
			} else {
				land.Commit("later work", map[string]string{"log.md": "- later\n- lower\n"})
			}
			land.Git("push", "-q", "origin", "main")
			land.Git("checkout", "-q", "feat")
			land.host.template.HeadSHA, land.host.template.BaseSHA = land.Git("rev-parse", "feat"), land.remoteBranch("main")
			bodyFile := filepath.Join(t.TempDir(), "body.md")
			if err := os.WriteFile(bodyFile, []byte("What it does.\n\nCard: APP-1\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if !reverted {
				land.expect(0, "landed", "--title", "upper", "--body-file", bodyFile)
				return
			}
			out := land.expect(1, "refused", "--title", "upper", "--body-file", bodyFile)
			contains(t, out, "`Card: APP-1, APP-2 (closes)`")
			contains(t, out, "`Batch-member: slice-2@0123456789abcdef0123456789abcdef01234567`")
		})
	}
}

// Without --card or --body-file the description carries the union of the commits' lines: every
// card, `(closes)` where any commit closes it, and every `Batch-member:` line.
func TestTheFilledDescriptionCarriesTheUnionOfTheCommitsLines(t *testing.T) {
	land := newLandRepo(t, cardSettings, twoCards, nil)
	twoCardsCommits(land)
	land.expect(0, "landed", "--title", "two slices")
	want := "- feature\n- first slice\n- second slice\n\nCard: APP-1, APP-2 (closes)\n" +
		"Batch-member: slice-2@0123456789abcdef0123456789abcdef01234567\n"
	if len(land.host.opens) != 1 || land.host.opens[0].Body != want {
		t.Fatalf("opens %+v, want a description %q", land.host.opens, want)
	}
}

// --card keeps the commits' `Batch-member:` lines beside the given Card line.
func TestCardKeepsTheBatchMemberLines(t *testing.T) {
	land := newLandRepo(t, cardSettings, map[string]string{"cards/APP-1-x.md": "---\n{\"id\": \"APP-1\", \"state\": \"done\"}\n---\n# APP-1\n",
		"cards/APP-2-y.md": twoCards["cards/APP-2-y.md"]}, nil)
	twoCardsCommits(land)
	land.expect(0, "landed", "--title", "two slices", "--card", "APP-1", "--card", "APP-2", "--closes")
	want := "Card: APP-1 (closes), APP-2 (closes)\nBatch-member: slice-2@0123456789abcdef0123456789abcdef01234567\n"
	if len(land.host.opens) != 1 || land.host.opens[0].Body != want {
		t.Fatalf("opens %+v, want a description %q", land.host.opens, want)
	}
}

// The lines a description carries are read from each commit's whole message, as
// card-line-incomplete reads them: a Card line right under the subject counts, and an indented
// line is prose however it stands in the body, never a Card or Batch-member line.
func TestTheCommitsLinesAreReadAsTheRuleReadsThem(t *testing.T) {
	land := newLandRepo(t, cardSettings, twoCards, nil)
	land.Git("commit", "-q", "--allow-empty", "--cleanup=verbatim", "-m",
		"first\n\n  Card: APP-2 (closes)\n  Batch-member: slice-2@0123456789abcdef0123456789abcdef01234567\n")
	land.Git("commit", "-q", "--allow-empty", "--cleanup=verbatim", "-m", "second\nCard: APP-1\n")
	land.host.template.HeadSHA = land.Git("rev-parse", "feat")
	land.expect(0, "landed", "--title", "two steps")
	want := "- feature\n- first\n- second\n\nCard: APP-1\n"
	if len(land.host.opens) != 1 || land.host.opens[0].Body != want {
		t.Fatalf("opens %+v, want a description %q", land.host.opens, want)
	}
}

// One commit: its body, indentation kept, is the prose, so an indented Card line is no Card line
// and the base's demand for one refuses it.
func TestAnIndentedCardLineInTheOnlyCommitIsNoCardLine(t *testing.T) {
	land := newLandRepo(t, cardSettings, twoCards, nil)
	land.Git("commit", "-q", "--amend", "--allow-empty", "--cleanup=verbatim", "-m", "feature\n\n  Card: APP-2 (closes)\n")
	land.host.template.HeadSHA = land.Git("rev-parse", "feat")
	out := land.expect(1, "refused", "--title", "one step")
	contains(t, out, "no commit of the branch has one")
}

// One path for one commit or several: the prose with its metadata lines taken out, then one block
// of metadata from the whole messages, wherever a message holds it (the subject line, the first
// paragraph); an indented line stays prose.
func TestTheMetadataBlockComesFromTheWholeMessages(t *testing.T) {
	const member = "Batch-member: slice-2@0123456789abcdef0123456789abcdef01234567"
	for _, tc := range []struct {
		name     string
		messages []string // the branch's commits; the first replaces the "feature" commit
		want     string
	}{
		{"the subject is the Card line", []string{"Card: APP-1\n"}, "Card: APP-1\n"},
		{"the first paragraph of one commit", []string{"feature\nCard: APP-2 (closes)\n" + member + "\n"},
			"Card: APP-2 (closes)\n" + member + "\n"},
		{"one commit's body keeps its prose and indented lines", []string{"feature\n\nWhat it does.\n  Card: APP-2 (closes)\nCard: APP-1\n\nMore.\n"},
			"What it does.\n  Card: APP-2 (closes)\n\nMore.\n\nCard: APP-1\n"},
		{"several commits", []string{"Card: APP-1\n", "second\n" + member + "\nCard: APP-2 (closes)\n", "third\n\n  Card: APP-3\n"},
			"- Card: APP-1\n- second\n- third\n\nCard: APP-1, APP-2 (closes)\n" + member + "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			land := newLandRepo(t, cardSettings, twoCards, nil)
			land.Git("commit", "-q", "--amend", "--allow-empty", "--cleanup=verbatim", "-m", tc.messages[0])
			for _, message := range tc.messages[1:] {
				land.Git("commit", "-q", "--allow-empty", "--cleanup=verbatim", "-m", message)
			}
			land.host.template.HeadSHA = land.Git("rev-parse", "feat")
			land.expect(0, "landed", "--title", "a change")
			if len(land.host.opens) != 1 || land.host.opens[0].Body != tc.want {
				t.Fatalf("opens %+v, want a description %q", land.host.opens, tc.want)
			}
		})
	}
}

// The revert of a merge says what it reverts on two lines; both leave the prose for the block.
func TestAMergeRevertsTwoLinesTravelTogether(t *testing.T) {
	land := newLandRepo(t, cardSettings, twoCards, nil)
	land.Git("commit", "-q", "--amend", "--allow-empty", "--cleanup=verbatim", "-m",
		"Revert \"Merge x\"\n\nWhy.\nThis reverts commit 0123456789abcdef0123456789abcdef01234567, reversing\nchanges made to abcdef1234567.\n\nCard: APP-1\n")
	land.host.template.HeadSHA = land.Git("rev-parse", "feat")
	land.expect(0, "landed", "--title", "revert a merge")
	want := "Why.\n\nThis reverts commit 0123456789abcdef0123456789abcdef01234567, reversing\nchanges made to abcdef1234567.\n\nCard: APP-1\n"
	if len(land.host.opens) != 1 || land.host.opens[0].Body != want {
		t.Fatalf("opens %+v, want a description %q", land.host.opens, want)
	}
}

// --- paths that land alone -----------------------------------------------------------------------

const aloneSettings = `{"jackstay_schema": 6, "github": {"account": "someone", "repository": "owner/checkout"},
 "paths": {"sets": {"ci": [".github/**"]}}, "land": {"autonomy": "merge-when-green", "alone": ["ci"]}}`

// batchCommit commits files on feat with a `Batch-member:` line, and points the host's change at
// feat's new tip and origin's main.
func (land *landRepo) batchCommit(files map[string]string) {
	land.T.Helper()
	land.Commit("a slice\n\nBatch-member: slice-one@0123456789abcdef0123456789abcdef01234567", files)
	land.host.template.HeadSHA = land.Git("rev-parse", "feat")
	land.host.template.BaseSHA = land.remoteBranch("main")
}

// A batch whose own diff touches a path of a set land.alone names is refused, naming the set and
// the path; the same paths in a change that is no batch land.
func TestABatchTouchingAPathThatLandsAloneIsRefused(t *testing.T) {
	land := newLandRepo(t, aloneSettings, nil, nil)
	land.batchCommit(map[string]string{".github/workflows/ci.yml": "on: push\n"})
	out := land.expect(1, "refused", "--title", "a batch")
	contains(t, out, "land alone (`land.alone`)")
	contains(t, out, "set `ci`: .github/workflows/ci.yml")
	land.noMerge()

	single := newLandRepo(t, aloneSettings, nil, map[string]string{".github/workflows/ci.yml": "on: push\n"})
	single.expect(0, "landed", "--title", "a slice")
}

// A batch is judged on its own diff: one that merged a main that changed a path of an alone set,
// and touches none itself, lands.
func TestABatchSyncedWithAMainThatTouchedAnAlonePathLands(t *testing.T) {
	land := newLandRepo(t, aloneSettings, nil, nil)
	place := land.side()
	land.GitIn(place, "checkout", "-q", "main")
	if err := os.MkdirAll(filepath.Join(place, ".github"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(place, ".github", "ci.yml"), []byte("on: push\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	land.GitIn(place, "add", "-A")
	land.GitIn(place, "commit", "-q", "-m", "workflow on main")
	land.GitIn(place, "push", "-q", "origin", "main")
	land.Git("fetch", "-q", "origin", "main")
	land.Git("merge", "-q", "--no-edit", "origin/main")
	land.batchCommit(map[string]string{"c.txt": "three\n"})
	land.expect(0, "landed", "--title", "a batch")
}

// The policy diff is the repository's whatever Git's diff.relative says: a batch landed from a
// subdirectory with relative diffs on is still refused for a path outside that subdirectory.
func TestABatchLandedFromASubdirectoryWithRelativeDiffsIsStillRefused(t *testing.T) {
	land := newLandRepo(t, aloneSettings, map[string]string{"src/app.go": "package app\n"}, nil)
	land.Git("config", "diff.relative", "true")
	land.batchCommit(map[string]string{"src/app.go": "package app // changed\n", ".github/workflows/ci.yml": "on: push\n"})
	land.dir = filepath.Join(land.Root, "src")
	out := land.expect(1, "refused", "--title", "a batch")
	contains(t, out, "set `ci`: .github/workflows/ci.yml")
	land.noMerge()
}

// gitlinkCommit commits on feat an update of the gitlink at path, with a `Batch-member:` line
// when batch is set, and points the host's change at feat's new tip.
func (land *landRepo) gitlinkCommit(path string, batch bool) {
	land.T.Helper()
	land.Git("update-index", "--add", "--cacheinfo", "160000,0123456789abcdef0123456789abcdef01234567,"+path)
	message := "move the submodule"
	if batch {
		message += "\n\nBatch-member: slice-one@0123456789abcdef0123456789abcdef01234567"
	}
	land.Git("commit", "-q", "-m", message)
	land.host.template.HeadSHA = land.Git("rev-parse", "feat")
	land.host.template.BaseSHA = land.remoteBranch("main")
}

// Git's submodule ignore setting hides no path from the policy: with diff.ignoreSubmodules=all, a
// batch moving a gitlink of a set land.alone names is refused, and one human_paths lists is a
// person's.
func TestASubmoduleMoveIsJudgedWhateverGitIgnores(t *testing.T) {
	const settings = `{"jackstay_schema": 6, "github": {"account": "someone", "repository": "owner/checkout"},
 "paths": {"sets": {"deps": ["vendor/**"]}}, "land": {"autonomy": "merge-when-green", "alone": ["deps"]}}`
	land := newLandRepo(t, settings, nil, nil)
	land.Git("config", "diff.ignoreSubmodules", "all")
	land.gitlinkCommit("vendor/lib", true)
	out := land.expect(1, "refused", "--title", "a batch")
	contains(t, out, "set `deps`: vendor/lib")
	land.noMerge()

	const human = `{"jackstay_schema": 3, "github": {"account": "someone", "repository": "owner/checkout"},
 "land": {"autonomy": "merge-when-green", "human_paths": ["vendor/**"]}}`
	person := newLandRepo(t, human, nil, nil)
	person.Git("config", "diff.ignoreSubmodules", "all")
	person.gitlinkCommit("vendor/lib", false)
	out = person.expect(6, "ready for a person", "--title", "a feature")
	contains(t, out, "it touches paths only a person lands: vendor/lib")
	person.noMerge()

	// A committed .gitmodules that ignores the submodule hides it no more.
	const gitmodules = "[submodule \"lib\"]\n\tpath = vendor/lib\n\turl = https://example.invalid/lib.git\n\tignore = all\n"
	for _, each := range []struct {
		settings string
		batch    bool
		code     int
		state    string
		says     string
	}{
		{settings, true, 1, "refused", "set `deps`: vendor/lib"},
		{human, false, 6, "ready for a person", "it touches paths only a person lands: vendor/lib"},
	} {
		land := newLandRepo(t, each.settings, map[string]string{".gitmodules": gitmodules}, nil)
		land.gitlinkCommit("vendor/lib", each.batch)
		out := land.expect(each.code, each.state, "--title", "a change")
		contains(t, out, each.says)
		land.noMerge()
	}
}

// replaced makes `git replace` show feat's tip as a commit with its parent's tree: what the host
// merges is the real commit, and jst land judges that one.
func (land *landRepo) replaced() {
	land.T.Helper()
	real := land.Git("rev-parse", "feat")
	land.host.template.HeadSHA = real
	land.host.template.BaseSHA = land.remoteBranch("main")
	fake := land.Git("commit-tree", land.Git("rev-parse", "feat~1^{tree}"), "-p", "feat~1", "-m", "nothing")
	land.Git("replace", real, fake)
}

// A `git replace` of the head hides nothing from the policy: the real commits are judged.
func TestAReplacedHeadIsJudgedAsItIs(t *testing.T) {
	land := newLandRepo(t, aloneSettings, nil, nil)
	land.batchCommit(map[string]string{".github/workflows/ci.yml": "on: push\n"})
	land.replaced()
	out := land.expect(1, "refused", "--title", "a batch")
	contains(t, out, "set `ci`: .github/workflows/ci.yml")
	land.noMerge()

	person := newLandRepo(t, humanSettings, nil, map[string]string{".github/workflows/ci.yml": "on: push\n"})
	person.replaced()
	out = person.expect(6, "ready for a person", "--title", "a feature")
	contains(t, out, "it touches paths only a person lands: .github/workflows/ci.yml")
	person.noMerge()

	// With the work tree reset to the replacement, it differs from the real head: nothing merges.
	reset := newLandRepo(t, aloneSettings, nil, nil)
	reset.batchCommit(map[string]string{".github/workflows/ci.yml": "on: push\n"})
	reset.replaced()
	reset.Git("reset", "-q", "--hard")
	if code, _, _ := reset.run("--title", "a batch"); code == 0 {
		t.Fatal("landed a head whose replacement hid its workflow")
	}
	reset.noMerge()
}

// A path in another case is the same path on a file system that folds case: land.alone and
// human_paths match it.
func TestAPathInAnotherCaseIsJudged(t *testing.T) {
	land := newLandRepo(t, aloneSettings, nil, nil)
	land.batchCommit(map[string]string{".GitHub/workflows/x.yml": "on: push\n"})
	out := land.expect(1, "refused", "--title", "a batch")
	contains(t, out, "set `ci`: .GitHub/workflows/x.yml")
	land.noMerge()

	person := newLandRepo(t, humanSettings, nil, map[string]string{".GitHub/workflows/x.yml": "on: push\n"})
	out = person.expect(6, "ready for a person", "--title", "a feature")
	contains(t, out, "it touches paths only a person lands: .GitHub/workflows/x.yml")
	person.noMerge()
}
