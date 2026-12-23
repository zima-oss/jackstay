//go:build integration

package branch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/zima-oss/jackstay/internal/cardbinding"
	"github.com/zima-oss/jackstay/internal/clonestate"
	"github.com/zima-oss/jackstay/internal/flock"
)

// command runs one of this package's commands in the working folder.
func command(run func([]string, io.Reader, io.Writer, io.Writer) int, args ...string) outcome {
	var stdout, stderr bytes.Buffer
	code := run(args, nil, &stdout, &stderr)
	return outcome{code: code, stdout: stdout.String(), stderr: stderr.String()}
}

// wantObject checks that stdout is one JSON object, exactly want.
func (got outcome) wantObject(t *testing.T, code int, want map[string]any) {
	t.Helper()
	var object map[string]any
	if err := json.Unmarshal([]byte(got.stdout), &object); err != nil || got.code != code || !reflect.DeepEqual(object, want) {
		t.Fatalf("exit %d (%v), want %d and %v\nstdout: %s\nstderr: %s", got.code, err, code, want, got.stdout, got.stderr)
	}
}

// wantError checks that stdout is exactly the error object of code, with the message stderr has too.
func (got outcome) wantError(t *testing.T, exit int, code, says string) {
	t.Helper()
	var object struct {
		Error struct{ Message string }
	}
	if err := json.Unmarshal([]byte(got.stdout), &object); err != nil {
		t.Fatalf("%v: %s", err, got.stdout)
	}
	message := object.Error.Message
	got.wantObject(t, exit, map[string]any{"error": map[string]any{"code": code, "message": message}})
	if !strings.Contains(message, says) || !strings.Contains(got.stderr, message) {
		t.Fatalf("the message %q, want %q in it and it on stderr: %s", message, says, got.stderr)
	}
}

func heldBy(card, branch, worktree string) any {
	return map[string]any{"card": card, "branch": branch, "worktree": worktree}
}

// cardsSection is a jackstay.json with a cards section and, in it, more members.
func cardsSection(more string) string {
	return `{"jackstay_schema": 6, "cards": {"dir": "docs/cards", "id": "T-[0-9]+", "unit": "pr", "since": "2026-01-01"` + more + `}}`
}

// holdT1 is a cards fixture whose pushed main has more in its cards section, and whose T-1 the branch
// first holds in the worktree returned.
func holdT1(t *testing.T, more string) (*fixture, string) {
	t.Helper()
	fix := cardsFixture(t)
	fix.commitHere("policy", map[string]string{"jackstay.json": cardsSection(more)})
	fix.git(fix.root, "push", "-q", "origin", "main")
	first := filepath.Join(fix.base, "first")
	fix.git(fix.root, "worktree", "add", "-q", "-b", "first", first)
	fix.bind("first", "T-1")
	return fix, first
}

func (fix *fixture) hasBranch(name string) bool {
	_, err := fix.gitMay(fix.root, "rev-parse", "--verify", "--quiet", "refs/heads/"+name)
	return err == nil
}

// A card another checked-out branch holds is bound with a `card held` line, or refused (exit 3) with
// nothing written: the call's flag decides, then cards.exclusive, then the default, which binds.
func TestAHeldCardByKeyAndFlag(t *testing.T) {
	for _, each := range []struct {
		key     string
		refuses map[string]bool // by flag
	}{
		{"", map[string]bool{"": false, "--exclusive": true, "--shared": false}},
		{`, "exclusive": false`, map[string]bool{"": false, "--exclusive": true, "--shared": false}},
		{`, "exclusive": true`, map[string]bool{"": true, "--exclusive": true, "--shared": false}},
	} {
		fix, first := holdT1(t, each.key)
		line := "card held\tT-1\tfirst\t" + first + "\n"
		const unassignFirst = "`jst cards unassign T-1 --branch first`"
		for flag, refuses := range each.refuses {
			name := "x" + strings.TrimLeft(flag, "-")
			var flags []string
			if flag != "" {
				flags = []string{flag}
			}
			refusedStart := func(got outcome) {
				t.Helper()
				if got.want(t, 3, unassignFirst); got.stdout != line {
					t.Fatalf("%q %s: stdout %q", each.key, flag, got.stdout)
				}
			}
			tree := filepath.Join(fix.base, name)
			started := fix.start(append([]string{name, "--no-fetch", "--card", "T-1", "--path", tree}, flags...)...)
			if refuses {
				refusedStart(started)
				if _, err := os.Stat(tree); err == nil || fix.hasBranch(name) || fix.binding(name) != "" {
					t.Fatalf("%q %s: a refused start left something", each.key, flag)
				}
			} else {
				started.want(t, 0, "worktree "+tree+"\nbranch "+name+" is work for T-1 (jst land reads it)\n"+line+"cd "+tree+"\n")
				fix.git(fix.root, "worktree", "remove", tree)
			}

			fix.git(fix.root, "branch", name+"-bound", "main")
			binding := append([]string{"T-1", "--branch", name + "-bound"}, flags...)
			asObject := command(runAssign, append(binding, "--json")...)
			if refuses {
				var object struct{ Error struct{ Message string } }
				_ = json.Unmarshal([]byte(asObject.stdout), &object)
				asObject.wantObject(t, 3, map[string]any{"error": map[string]any{"code": "held", "message": object.Error.Message},
					"branch": name + "-bound", "held": []any{heldBy("T-1", "first", first)}})
				if !strings.Contains(object.Error.Message, unassignFirst) {
					t.Fatalf("message %q", object.Error.Message)
				}
				refusedStart(command(runAssign, binding...))
				if got := fix.binding(name + "-bound"); got != "" {
					t.Fatalf("%q %s: a refused assign wrote %q", each.key, flag, got)
				}
				continue
			}
			asObject.wantObject(t, 0, map[string]any{"branch": name + "-bound", "cards": []any{"T-1"}, "held": []any{heldBy("T-1", "first", first)}})
			if asObject.stderr != "" {
				t.Fatalf("stderr %q", asObject.stderr)
			}
			if got := command(runAssign, binding...); got.code != 0 || got.stdout != "branch "+name+"-bound is work for T-1 (jst land reads it)\n"+line {
				t.Fatalf("%q %s: %+v", each.key, flag, got)
			}
		}
		// What the refusal names ends the hold.
		command(runUnassign, "T-1", "--branch", "first").want(t, 0)
		fix.git(fix.root, "branch", "after", "main")
		if got := command(runAssign, "T-1", "--branch", "after", "--exclusive"); got.code != 0 || strings.Contains(got.stdout, "card held") {
			t.Fatalf("after the unassign: %+v", got)
		}
	}
	command(runAssign, "T-1", "--exclusive", "--shared", "--json").wantError(t, 2, "invalid", "--exclusive or --shared")
	command(runStart, "y", "--card", "T-1", "--exclusive", "--shared").want(t, 2, "--exclusive or --shared")
}

// Only a checked-out branch holds a card: two exclusive assigns of branches with no worktree both pass.
// Of two at once on checked-out branches, exactly one does: the second waits for the card's lock.
func TestExclusiveCountsCheckedOutBranches(t *testing.T) {
	fix := cardsFixture(t)
	for _, name := range []string{"a", "b"} {
		fix.git(fix.root, "branch", name)
		command(runAssign, "T-1", "--branch", name, "--exclusive").want(t, 0)
	}
	for _, name := range []string{"c", "d"} {
		fix.git(fix.root, "worktree", "add", "-q", "-b", name, filepath.Join(fix.base, name))
	}
	saved, savedWaiting := bindCards, cardbinding.CardLockWaiting
	t.Cleanup(func() { bindCards, cardbinding.CardLockWaiting = saved, savedWaiting })
	waiting, other := make(chan string, 1), make(chan outcome, 1)
	cardbinding.CardLockWaiting = func(id string) {
		select {
		case waiting <- id:
		default:
		}
	}
	bindCards = func(ctx context.Context, git cardbinding.Git, branch string, ids []string) error {
		bindCards = saved // paused between its look at the holders and its write
		go func() { other <- command(runAssign, "T-2", "--branch", "d", "--exclusive") }()
		select {
		case <-waiting:
		case got := <-other:
			t.Errorf("the other assign did not wait: %+v", got)
			other <- got
		}
		return saved(ctx, git, branch, ids)
	}
	command(runAssign, "T-2", "--branch", "c", "--exclusive").want(t, 0)
	(<-other).want(t, 3, "card held\tT-2\tc\t"+filepath.Join(fix.base, "c"))
	if got := fix.binding("d"); got != "" {
		t.Fatalf("the refused assign wrote %q", got)
	}
}

// An assign adds to the binding, once per card; an unassign takes cards, or all, out of it, of a branch
// that is gone too, and removes a file that cannot be read.
func TestAssignAndUnassign(t *testing.T) {
	fix := cardsFixture(t)
	tree := filepath.Join(fix.base, "work tree")
	fix.git(fix.root, "worktree", "add", "-q", "-b", "mine", tree)
	t.Chdir(tree)
	command(runAssign, "T-2", "--json").wantObject(t, 0, map[string]any{"branch": "mine", "cards": []any{"T-2"}, "held": []any{}})
	command(runAssign, "T-1", "T-2", "T-1").want(t, 0, "branch mine is work for T-2, T-1 (jst land reads it)\n")
	before, err := os.Stat(fix.bindingFile("mine"))
	if err != nil {
		t.Fatal(err)
	}
	command(runAssign, "T-1").want(t, 0, "work for T-2, T-1")
	if after, err := os.Stat(fix.bindingFile("mine")); err != nil || !os.SameFile(before, after) {
		t.Fatalf("binding a bound card wrote the file again (%v)", err)
	}

	noted := command(runUnassign, "T-2", "T-9", "--json")
	noted.wantObject(t, 0, map[string]any{"branch": "mine", "cards": []any{"T-1"}, "removed": []any{"T-2"}})
	if noted.stderr != "branch mine is not bound to T-9\n" {
		t.Fatalf("stderr %q", noted.stderr)
	}
	command(runUnassign).want(t, 0, "branch mine is no longer bound to T-1\n")
	if _, err := os.Stat(fix.bindingFile("mine")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the file is there: %v", err)
	}
	command(runUnassign).want(t, 0, "branch mine is bound to no card\n")
	command(runUnassign, "--json").wantObject(t, 0, map[string]any{"branch": "mine", "cards": []any{}, "removed": []any{}})

	t.Chdir(fix.root)
	fix.git(fix.root, "branch", "gone")
	command(runAssign, "T-1", "--branch", "gone").want(t, 0)
	fix.git(fix.root, "branch", "-D", "gone")
	command(runUnassign, "--branch", "gone").want(t, 0, "no longer bound to T-1")
	if _, err := os.Stat(fix.bindingFile("gone")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the file is there: %v", err)
	}

	fix.git(fix.root, "branch", "it's")
	broken := fix.bindingFile("it's")
	fix.write(filepath.Dir(broken), filepath.Base(broken), "{")
	const removes = `jst cards unassign --branch 'it'\''s'`
	command(runAssign, "T-1", "--branch", "it's", "--json").wantError(t, 1, "failed", removes)
	command(runUnassign, "T-1", "--branch", "it's", "--json").wantError(t, 1, "failed", broken)
	command(runUnassign, "--branch", "it's").want(t, 0, "could not be read, and is removed")
	command(runAssign, "T-1", "--branch", "it's").want(t, 0)
}

// What is no binding is refused with exit 2, and with --json as an error object, a mistake in the
// call included.
func TestBindingRefusals(t *testing.T) {
	fix := cardsFixture(t)
	fix.commitHere("release", map[string]string{"jackstay.json": strings.TrimSuffix(cardsSection(""), "}") + `, "release": {"base": "stable"}}`})
	fix.git(fix.root, "branch", "stable")
	fix.git(fix.root, "branch", "other")
	for _, each := range []struct {
		name string
		run  func([]string, io.Reader, io.Writer, io.Writer) int
		args []string
		says string
	}{
		{"no card file", runAssign, []string{"T-9", "--branch", "other"}, `card "T-9" has no card file`},
		{"not an ID", runAssign, []string{"X-1", "--branch", "other"}, `card "X-1" has no card file`},
		{"a comma", runAssign, []string{"T-1,T-2", "--branch", "other"}, "a binding cannot hold"},
		{"an empty ID", runAssign, []string{"", "--branch", "other"}, "a card ID is empty"},
		{"cards.branch", runAssign, []string{"T-1"}, "`cards.branch`"},
		{"release.base", runAssign, []string{"T-1", "--branch", "stable"}, "`release.base`"},
		{"no such branch", runAssign, []string{"T-1", "--branch", "nowhere"}, "there is no branch nowhere"},
		{"a revision", runAssign, []string{"T-1", "--branch", "other~0"}, "there is no branch other~0"},
		{"no ID", runAssign, nil, "no card ID is given"},
		{"an empty branch", runAssign, []string{"T-1", "--branch", ""}, "--branch is empty"},
		{"an empty branch to unassign", runUnassign, []string{"--branch="}, "--branch is empty"},
		{"no branch's name", runAssign, []string{"T-1", "--branch", "--exclusive"}, "--branch needs a branch's name, not --exclusive"},
		{"no branch's name to unassign", runUnassign, []string{"--branch=-x"}, "--branch needs a branch's name, not -x"},
		{"two branches", runUnassign, []string{"--branch", "a", "--branch", "b"}, "one branch"},
		{"an unknown flag", runUnassign, []string{"--shared"}, "unknown option --shared"},
		{"an empty ID to unassign", runUnassign, []string{"", "--branch", "other"}, "a card ID is empty"},
	} {
		t.Run(each.name, func(t *testing.T) {
			if got := command(each.run, each.args...); got.stdout != "" {
				t.Errorf("stdout %q", got.stdout)
			} else {
				got.want(t, 2, each.says)
			}
			command(each.run, append(each.args, "--json")...).wantError(t, 2, "invalid", each.says)
		})
	}
	for _, run := range []func([]string, io.Reader, io.Writer, io.Writer) int{runAssign, runUnassign} {
		command(run, "T-1", "--branch", "--json").wantError(t, 2, "invalid", "--branch needs a branch's name, not --json")
	}
	fix.start("release-work", "--no-fetch", "--card", "T-1").want(t, 0)

	fix.git(fix.root, "switch", "-q", "--detach")
	command(runAssign, "T-1", "--json").wantError(t, 2, "invalid", "--branch NAME")
	command(runUnassign, "--json").wantError(t, 2, "invalid", "--branch NAME")
	command(runAssign, "T-1", "--branch", "other").want(t, 0)

	fix.git(fix.root, "switch", "-q", "main")
	fix.commitHere("no cards", map[string]string{"jackstay.json": `{"jackstay_schema": 6}`})
	command(runAssign, "T-1", "--branch", "other", "--json").wantError(t, 2, "invalid", "no `cards` section")
	command(runUnassign, "--branch", "other", "--json").wantError(t, 2, "invalid", "no `cards` section")
	if got := fix.binding("other"); got != "T-1" {
		t.Fatalf("binding %q", got)
	}
	t.Chdir(fix.base)
	command(runUnassign, "--json").wantError(t, 2, "invalid", "is not in a checkout")
}

// The key counts as last fetched: `jst start` fetches and refuses, `--no-fetch` and `jst cards assign`
// do not know yet. A local cards.branch ahead of the remote's counts at once.
func TestExclusiveIsReadAsFetched(t *testing.T) {
	fix, _ := holdT1(t, "")
	fix.git(fix.root, "branch", "bound")
	fix.git(fix.other, "pull", "-q", "--ff-only", "origin", "main")
	fix.advanceMain("jackstay.json", cardsSection(`, "exclusive": true`))
	fix.start("x1", "--no-fetch", "--card", "T-1").want(t, 0, "card held\tT-1\tfirst\t")
	command(runAssign, "T-1", "--branch", "bound").want(t, 0, "card held\tT-1\tfirst\t")
	fix.start("x2", "--card", "T-1").want(t, 3)
	command(runAssign, "T-1", "--branch", "bound").want(t, 3) // the start fetched it

	fix, _ = holdT1(t, "")
	fix.git(fix.root, "branch", "bound")
	fix.commitHere("exclusive, not pushed", map[string]string{"jackstay.json": cardsSection(`, "exclusive": true`)})
	fix.start("x3", "--card", "T-1").want(t, 3)
	command(runAssign, "T-1", "--branch", "bound").want(t, 3)
}

// The key is cards.branch's alone: neither the work branch's committed jackstay.json, nor its working
// copy, nor --from's turns it on.
func TestExclusiveIsNotReadFromTheWorkBranch(t *testing.T) {
	fix, _ := holdT1(t, "")
	fix.git(fix.root, "switch", "-q", "-c", "work")
	fix.commitHere("exclusive here", map[string]string{"jackstay.json": cardsSection(`, "exclusive": true`)})
	fix.write(fix.root, "jackstay.json", cardsSection(`, "exclusive": true `))
	const line = "card held\tT-1\tfirst\t"
	fix.start("x1", "--card", "T-1").want(t, 0, line)
	fix.start("x2", "--card", "T-1", "--from", "work").want(t, 0, line)
	command(runAssign, "T-1").want(t, 0, line)
}

// A card's file may be on the branch alone, or on cards.branch alone.
func TestACardFileOnTheBranchOrOnCardsBranch(t *testing.T) {
	fix := cardsFixture(t)
	fix.git(fix.root, "branch", "early", "HEAD~1") // before any card
	fix.git(fix.root, "switch", "-q", "-c", "slice")
	fix.commitHere("a card", map[string]string{"docs/cards/T-7-g.md": "---\n{\"id\": \"T-7\", \"state\": \"active\"}\n---\n# Seven\n"})
	fix.git(fix.root, "switch", "-q", "main")
	command(runAssign, "T-7", "--branch", "slice").want(t, 0)
	fix.start("from-slice", "--no-fetch", "--from", "slice", "--card", "T-7").want(t, 0)
	command(runAssign, "T-7", "--branch", "early").want(t, 2, "no card file")
	command(runAssign, "T-1", "--branch", "early").want(t, 0)
	fix.start("from-early", "--no-fetch", "--from", "early", "--card", "T-1").want(t, 0)
}

// The wait for the locks has one bound for all of them, and past it the command ends with exit 4 and
// has written nothing. No clock: the test ends the wait once the command says what it waits for.
func TestALockNotFreeInTimeIsExitBusy(t *testing.T) {
	fix := cardsFixture(t)
	fix.git(fix.root, "branch", "b")
	git := at(fix.root).git
	saved, savedName, savedCard := lockTime, cardbinding.LockWaiting, cardbinding.CardLockWaiting
	t.Cleanup(func() { lockTime, cardbinding.LockWaiting, cardbinding.CardLockWaiting = saved, savedName, savedCard })
	var limits []time.Duration
	var end context.CancelFunc
	lockTime = func(limit time.Duration) (context.Context, context.CancelFunc) {
		limits = append(limits, limit)
		var ctx context.Context
		ctx, end = context.WithCancel(context.Background())
		return ctx, end
	}
	holdName := func(name string) *flock.File {
		t.Helper()
		held, err := cardbinding.Lock(context.Background(), git, name)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(held.Release)
		return held
	}
	oneWait := func(want time.Duration) {
		t.Helper()
		if len(limits) != 1 || limits[0] != want {
			t.Fatalf("waits of %v, want one of %v", limits, want)
		}
		limits = nil
	}

	cardbinding.LockWaiting = func(string) { end() }
	name := holdName("b")
	command(runAssign, "T-1", "--branch", "b", "--json").wantError(t, 4, "busy", "the lock of branch b")
	oneWait(30 * time.Second)
	command(runUnassign, "--branch", "b", "--json").wantError(t, 4, "busy", "the lock of branch b")
	oneWait(30 * time.Second)
	holdName("s")
	fix.start("s", "--no-fetch", "--card", "T-1").want(t, 4, "the lock of branch s")
	oneWait(5 * time.Minute)
	command(runBatchNew, "s", "--no-fetch").want(t, 4, "the lock of branch s")
	oneWait(5 * time.Minute)

	// The name's lock comes free during the wait, a card's does not: still the one bound.
	cards, err := cardbinding.LockCards(context.Background(), git, []string{"T-1"})
	if err != nil {
		t.Fatal(err)
	}
	defer release(cards)
	waited := ""
	cardbinding.LockWaiting = func(branch string) { waited = branch; name.Release() }
	cardbinding.CardLockWaiting = func(string) { end() }
	command(runAssign, "T-1", "--branch", "b", "--exclusive", "--json").wantError(t, 4, "busy", "the lock of card T-1")
	oneWait(30 * time.Second)
	if waited != "b" {
		t.Fatalf("waited for the name %q", waited)
	}
	fix.start("u", "--no-fetch", "--card", "T-1").want(t, 4, "the lock of card T-1")
	oneWait(5 * time.Minute)
	if fix.hasBranch("s") || fix.hasBranch("u") || fix.binding("b") != "" {
		t.Fatal("a command that ended busy wrote something")
	}
	command(runAssign, "T-1", "--branch", "b", "--shared").want(t, 0) // takes no card's lock
}

// A clone folder that cannot be written is a failure (exit 1), not a busy lock, for every command.
func TestAnUnwritableCloneFolderIsAFailure(t *testing.T) {
	fix := cardsFixture(t)
	fix.git(fix.root, "branch", "b")
	folder := clonestate.Folder(filepath.Join(fix.root, ".git"))
	if err := os.WriteFile(folder, nil, 0o600); err != nil { // a file where the folder must be
		t.Fatal(err)
	}
	says := "jackstay must be able to write " + folder
	command(runAssign, "T-1", "--branch", "b", "--json").wantError(t, 1, "failed", says)
	command(runUnassign, "--branch", "b", "--json").wantError(t, 1, "failed", says)
	command(runStart, "s", "--no-fetch", "--card", "T-1").want(t, 1, says)
	command(runBatchNew, "s", "--no-fetch").want(t, 1, says)
	if fix.hasBranch("s") {
		t.Fatal("a branch was made")
	}
}

// A binding of another checked-out branch that cannot be read may hide a holder. A shared assign says
// so and names the holders it could read; an exclusive assign or start is refused (exit 1), naming the
// file and the command that removes it.
func TestABindWhoseHoldersCannotBeRead(t *testing.T) {
	fix, first := holdT1(t, "")
	fix.git(fix.root, "worktree", "add", "-q", "-b", "torn", filepath.Join(fix.base, "torn"))
	fix.git(fix.root, "branch", "b")
	broken := fix.bindingFile("torn")
	fix.write(filepath.Dir(broken), filepath.Base(broken), "{")
	const removes = "jst cards unassign --branch torn"

	shared := command(runAssign, "T-1", "--branch", "b", "--json")
	shared.wantObject(t, 0, map[string]any{"branch": "b", "cards": []any{"T-1"}, "held": []any{heldBy("T-1", "first", first)}, "unreadable": []any{broken}})
	if !strings.Contains(shared.stderr, broken) || !strings.Contains(shared.stderr, removes) {
		t.Fatalf("stderr %q", shared.stderr)
	}
	command(runAssign, "T-1", "--branch", "b").want(t, 0, "card held\tT-1\tfirst\t"+first, "whether another branch holds T-1 could not be read: ", broken)
	refused := command(runAssign, "T-1", "--branch", "b", "--exclusive", "--json")
	var object struct{ Error struct{ Message string } }
	_ = json.Unmarshal([]byte(refused.stdout), &object)
	refused.wantObject(t, 3, map[string]any{"error": map[string]any{"code": "held", "message": object.Error.Message},
		"branch": "b", "held": []any{heldBy("T-1", "first", first)}, "unreadable": []any{broken}})
	for _, says := range []string{"jst cards unassign T-1 --branch first", broken, removes} {
		if !strings.Contains(object.Error.Message, says) {
			t.Fatalf("the message %q does not say %q", object.Error.Message, says)
		}
	}
	command(runAssign, "T-1", "--branch", "b", "--exclusive").want(t, 3, broken)

	command(runAssign, "T-2", "--branch", "b", "--exclusive", "--json").wantError(t, 1, "failed", broken)
	fix.start("s", "--no-fetch", "--card", "T-2", "--exclusive").want(t, 1, broken, removes)
	if fix.hasBranch("s") || fix.binding("b") != "T-1" {
		t.Fatal("a refused command wrote something")
	}
	command(runUnassign, "--branch", "torn").want(t, 0)
	fix.start("s", "--no-fetch", "--card", "T-2", "--exclusive").want(t, 0)
}

// A branch made again elsewhere while an assign waits for its name is judged at its new tip: a card only
// its old tip has is refused.
func TestABindJudgesTheTipItWaitedFor(t *testing.T) {
	fix := cardsFixture(t)
	fix.git(fix.root, "switch", "-q", "-c", "slice")
	fix.commitHere("a card", map[string]string{"docs/cards/T-7-g.md": "---\n{\"id\": \"T-7\", \"state\": \"active\"}\n---\n# Seven\n"})
	fix.git(fix.root, "switch", "-q", "main")
	held, err := cardbinding.Lock(context.Background(), at(fix.root).git, "slice")
	if err != nil {
		t.Fatal(err)
	}
	saved := cardbinding.LockWaiting
	t.Cleanup(func() { cardbinding.LockWaiting = saved; held.Release() })
	cardbinding.LockWaiting = func(string) {
		fix.git(fix.root, "branch", "-f", "slice", "main")
		held.Release()
	}
	command(runAssign, "T-7", "--branch", "slice", "--json").wantError(t, 2, "invalid", `card "T-7" has no card file`)
	if got := fix.binding("slice"); got != "" {
		t.Fatalf("binding %q", got)
	}
}

// A lock that comes free once the time is over is given back, and nothing is written.
func TestALockFreeTooLateIsExitBusy(t *testing.T) {
	fix := cardsFixture(t)
	fix.git(fix.root, "branch", "b")
	git := at(fix.root).git
	saved, savedName, savedCard := lockTime, cardbinding.LockWaiting, cardbinding.CardLockWaiting
	t.Cleanup(func() { lockTime, cardbinding.LockWaiting, cardbinding.CardLockWaiting = saved, savedName, savedCard })
	var end context.CancelFunc
	lockTime = func(time.Duration) (context.Context, context.CancelFunc) {
		var ctx context.Context
		ctx, end = context.WithCancel(context.Background())
		return ctx, end
	}
	name, err := cardbinding.Lock(context.Background(), git, "b")
	if err != nil {
		t.Fatal(err)
	}
	cardbinding.LockWaiting = func(string) { end(); name.Release() }
	command(runAssign, "T-1", "--branch", "b", "--json").wantError(t, 4, "busy", "the lock of branch b")
	cards, err := cardbinding.LockCards(context.Background(), git, []string{"T-1"})
	if err != nil {
		t.Fatal(err)
	}
	cardbinding.CardLockWaiting = func(string) { end(); release(cards) }
	command(runAssign, "T-1", "--branch", "b", "--exclusive", "--json").wantError(t, 4, "busy", "the lock of card T-1")
	if got := fix.binding("b"); got != "" {
		t.Fatalf("binding %q", got)
	}
	command(runAssign, "T-1", "--branch", "b", "--exclusive").want(t, 0) // both locks were given back
}

// Git failing to answer is a failure (exit 1), whatever it was asked; exit 2 is left for the request.
func TestGitFailingIsNoInvalidRequest(t *testing.T) {
	fix := cardsFixture(t)
	fix.git(fix.root, "branch", "b")
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	fake := filepath.Join(fix.base, "fake")
	path := os.Getenv("PATH")
	broken := func(question string) {
		t.Helper()
		fix.write(fake, "git", "#!/bin/sh\ncase \" $* \" in *'"+question+"'*) echo 'fatal: made to fail' >&2; exit 128 ;; esac\nexec '"+real+"' \"$@\"\n")
		if err := os.Chmod(filepath.Join(fake, "git"), 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", fake+string(os.PathListSeparator)+path)
	}
	for _, question := range []string{"--show-toplevel", " remote ", "core.ignorecase", "refs/remotes/origin/main^{commit}", "refs/heads/main^{commit}",
		"merge-base", " ls-tree -z ", " show "} { // the checkout and the policy
		broken(question)
		command(runAssign, "T-1", "--branch", "b", "--json").wantError(t, 1, "failed", "made to fail")
		command(runUnassign, "--branch", "b", "--json").wantError(t, 1, "failed", "made to fail")
	}
	for _, question := range []string{"for-each-ref", "refs/heads/b^{commit}", " ls-tree -r ", "worktree list"} { // the branch, the card files, the holders
		broken(question)
		command(runAssign, "T-1", "--branch", "b", "--json").wantError(t, 1, "failed", "made to fail")
	}
	broken(" ls-tree -r ")
	fix.start("s", "--no-fetch", "--card", "T-1").want(t, 1, "made to fail")
	t.Setenv("PATH", filepath.Join(fix.base, "nothing"))
	command(runAssign, "T-1", "--branch", "b", "--json").wantError(t, 1, "failed", "executable file not found")
	t.Setenv("PATH", path)
	t.Chdir(filepath.Join(fix.root, ".git"))
	command(runAssign, "T-1", "--branch", "b", "--json").wantError(t, 2, "invalid", "is not in a checkout")
	if got := fix.binding("b"); got != "" {
		t.Fatalf("binding %q", got)
	}
}

// An unassign of the whole binding removes a file it could not read only when the file is what is wrong:
// after another failure of the read (git's, here once, under the lock) the binding is still there.
func TestAnUnassignThatCannotLookRemovesNothing(t *testing.T) {
	fix := cardsFixture(t)
	fix.bind("b", "T-1")
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	fake, once := filepath.Join(fix.base, "fake"), filepath.Join(fix.base, "once")
	fix.write(fake, "git", "#!/bin/sh\ncase \" $* \" in *--git-common-dir*) if rm '"+once+"' 2>/dev/null; then echo 'fatal: made to fail' >&2; exit 128; fi ;; esac\nexec '"+real+"' \"$@\"\n")
	if err := os.Chmod(filepath.Join(fake, "git"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fake+string(os.PathListSeparator)+os.Getenv("PATH"))
	saved := lockName
	t.Cleanup(func() { lockName = saved })
	lockName = func(ctx context.Context, git cardbinding.Git, name string) (*flock.File, error) {
		held, err := saved(ctx, git, name)
		fix.write(fix.base, "once", "")
		return held, err
	}
	command(runUnassign, "--branch", "b", "--json").wantError(t, 1, "failed", "made to fail")
	if got := fix.binding("b"); got != "T-1" {
		t.Fatalf("binding %q", got)
	}
}

// Where the clone folds case, every command meets one binding under any spelling of a branch's name,
// and prints the name as git lists it.
func TestCommandsMeetOneBindingWhereCaseFolds(t *testing.T) {
	fix := cardsFixture(t)
	fix.git(fix.root, "config", "core.ignorecase", "true") // as git finds a file system that folds case
	tree := filepath.Join(fix.base, "tree")
	fix.git(fix.root, "worktree", "add", "-q", "-b", "Fix-Parser", tree)
	fix.git(fix.root, "worktree", "add", "-q", "-b", "other", filepath.Join(fix.base, "other-tree"))
	command(runAssign, "T-1", "--branch", "fix-parser", "--exclusive", "--json").
		wantObject(t, 0, map[string]any{"branch": "Fix-Parser", "cards": []any{"T-1"}, "held": []any{}})
	command(runAssign, "T-1", "--branch", "FIX-PARSER", "--exclusive").want(t, 0, "branch Fix-Parser is work for T-1") // its own
	fix.cardsHeld(fix.root).want(t, 0, "T-1\tbranch Fix-Parser\t"+tree+"\n")
	command(runAssign, "T-1", "--branch", "Other", "--exclusive").want(t, 3, "card held\tT-1\tFix-Parser\t"+tree)
	fix.start("fix-parser", "--no-fetch").want(t, 2, "the branch Fix-Parser is already there")
	command(runAssign, "T-1", "--branch", "Main").want(t, 2, "`cards.branch`")

	fix.git(tree, "commit", "-q", "--allow-empty", "-m", "a slice")
	batch := filepath.Join(fix.base, "batch")
	command(runBatchNew, "batch", "--no-fetch", "--path", batch).want(t, 0)
	fix.write(tree, "slice.txt", "x\n")
	fix.git(tree, "add", ".")
	fix.git(tree, "commit", "-q", "-m", "more of it")
	t.Chdir(batch)
	command(runBatchAdd, "BATCH", "--subject", "x").want(t, 2, "is the batch or the default branch")
	command(runBatchAdd, "fix-parser", "--subject", "the slice").want(t, 0, "bound cards: T-1 ")
	if message := fix.git(batch, "log", "-1", "--format=%B"); !strings.Contains(message, "Card: T-1\n") || !strings.Contains(message, "Batch-member: Fix-Parser@") {
		t.Fatalf("the member commit: %s", message)
	}
	t.Chdir(fix.root)
	command(runUnassign, "--branch", "fix-parser", "--json").
		wantObject(t, 0, map[string]any{"branch": "Fix-Parser", "cards": []any{}, "removed": []any{"T-1"}})

	// Beside Feature/one, git makes feature/two as Feature/two where refs are files that fold case.
	fix.git(fix.root, "branch", "Feature/one")
	two := filepath.Join(fix.base, "two")
	started := fix.start("feature/two", "--no-fetch", "--card", "T-2", "--exclusive", "--path", two)
	listed := ""
	for _, name := range strings.Fields(fix.git(fix.root, "for-each-ref", "--format=%(refname:lstrip=2)", "refs/heads")) {
		if strings.EqualFold(name, "feature/two") {
			listed = name
		}
	}
	started.want(t, 0, "branch "+listed+" is work for T-2")
	fix.cardsHeld(fix.root).want(t, 0, "T-2\tbranch "+listed+"\t"+two+"\n")
	// Packed refs are read by their exact names: HEAD must hold the one git lists.
	fix.git(fix.root, "pack-refs", "--all")
	if head := fix.git(two, "symbolic-ref", "HEAD"); head != "refs/heads/"+listed {
		t.Errorf("HEAD is %s, want %s", head, listed)
	}
	if _, err := fix.gitMay(two, "rev-parse", "--verify", "--quiet", "HEAD"); err != nil {
		t.Error("HEAD has no commit once the refs are packed")
	}
	command(runAssign, "T-2", "--branch", "other", "--exclusive").want(t, 3, "card held\tT-2\t"+listed+"\t"+two)
	// So must a batch's first commit, which names the batch.
	fix.git(fix.root, "branch", "Slices/one")
	slices := filepath.Join(fix.base, "slices")
	command(runBatchNew, "slices/all", "--no-fetch", "--path", slices).want(t, 0)
	t.Chdir(slices)
	command(runBatchShow).want(t, 0)
	t.Chdir(fix.root)
	fix.start("feature/three", "--no-fetch", "--card", "T-2", "--exclusive").want(t, 3)
}

// Where the clone does not fold case, another spelling is another name.
func TestAnotherSpellingIsNoBranchWhereCaseCounts(t *testing.T) {
	fix := cardsFixture(t)
	fix.git(fix.root, "config", "core.ignorecase", "false")
	fix.git(fix.root, "branch", "Fix-Parser")
	command(runAssign, "T-1", "--branch", "fix-parser").want(t, 2, "there is no branch fix-parser in this clone")
	command(runAssign, "T-1", "--branch", "Fix-Parser").want(t, 0)
	command(runUnassign, "--branch", "fix-parser").want(t, 0, "branch fix-parser is bound to no card")
	if got := fix.binding("Fix-Parser"); got != "T-1" {
		t.Fatalf("binding %q", got)
	}
}
