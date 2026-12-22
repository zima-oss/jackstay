//go:build integration

package land

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/hosting"
)

// bindingSettings is cardSettings at schema 6, its `cards` section with more members.
func bindingSettings(more string) string {
	return strings.Replace(strings.Replace(cardSettings, `"jackstay_schema": 3`, `"jackstay_schema": 6`, 1),
		`"since": "2026-01-01"`, `"since": "2026-01-01"`+more, 1)
}

const bindingOff = `, "binding_defaults": false`

// newBoundRepo is a repository whose main has these settings and the cards APP-1 and APP-2 (done),
// and whose feat, bound to APP-1, has a commit naming APP-2.
func newBoundRepo(t *testing.T, settings string) *landRepo {
	t.Helper()
	land := newLandRepo(t, settings, twoCards, nil)
	land.Git("commit", "-q", "--allow-empty", "-m", "more", "-m", "Card: APP-2")
	land.host.template.HeadSHA = land.Git("rev-parse", "feat")
	land.bind("APP-1")
	return land
}

// openedWith opens the host's change with this description, at feat as pushed now.
func (land *landRepo) openedWith(body string) {
	land.T.Helper()
	land.Git("push", "-q", "-u", "origin", "feat")
	land.host.change = land.host.template
	land.host.change.Body = body
	land.host.opened = true
}

// boundLine is the `bound cards:` line for names, at the policy's commit.
func (land *landRepo) boundLine(names, policy string) string {
	land.T.Helper()
	return "bound cards: " + names + " (policy at " + land.Git("rev-parse", "--short=10", policy) + ")"
}

// says runs jst land and asserts its exit code, that the lines of standard output beginning
// `bound cards:` are times of line, that standard error has none, and that it ends with
// `jst land: STATE`. It gives both outputs.
func (land *landRepo) says(code int, state, line string, times int, args ...string) (string, string) {
	land.T.Helper()
	got, stdout, stderr := land.run(args...)
	if got != code || !strings.HasSuffix(stderr, "jst land: "+state+"\n") || strings.Contains(stderr, "bound cards:") {
		land.T.Fatalf("jst land %v: exit %d, want %d and `jst land: %s` last\nstdout:\n%s\nstderr:\n%s", args, got, code, state, stdout, stderr)
	}
	var found []string
	for _, each := range strings.Split(stdout, "\n") {
		if strings.HasPrefix(each, "bound cards:") {
			found = append(found, each)
		}
	}
	if len(found) != times || slices.ContainsFunc(found, func(each string) bool { return each != line }) {
		land.T.Fatalf("jst land %v: says %q, want %d times %q", args, found, times, line)
	}
	return stdout, stderr
}

// Whether a bound branch's cards join the new description: --card, then a flag, then
// cards.binding_defaults (default on). The line says which were taken, once under --plan, and with
// the plan and at the end of a full run.
func TestTheBoundCardsByFlagAndKey(t *testing.T) {
	const taken, left = "Card: APP-1, APP-2\n", "Card: APP-2\n"
	for _, row := range []struct {
		name, key string
		args      []string
		card      string
		names     string
	}{
		{"unset", "", nil, taken, "APP-1"},
		{"true", `, "binding_defaults": true`, nil, taken, "APP-1"},
		{"false", bindingOff, nil, left, "none"},
		{"false and --binding-defaults", bindingOff, []string{"--binding-defaults"}, taken, "APP-1"},
		{"unset and --no-binding-defaults", "", []string{"--no-binding-defaults"}, left, "none"},
		{"--card", "", []string{"--card", "APP-2"}, left, "none"},
		{"--card and --no-binding-defaults", "", []string{"--card", "APP-2", "--no-binding-defaults"}, left, "none"},
		{"--card and --binding-defaults", bindingOff, []string{"--card", "APP-2", "--binding-defaults"}, left, "none"},
		{"--card with --closes, the key false", bindingOff, []string{"--card", "APP-2", "--closes"}, "Card: APP-2 (closes)\n", "none"},
	} {
		t.Run(row.name, func(t *testing.T) {
			land := newBoundRepo(t, bindingSettings(row.key))
			line := land.boundLine(row.names, "main")
			args := append([]string{"--title", "a feature"}, row.args...)
			land.says(0, "planned", line, 1, append(args, "--plan")...)
			stdout, _ := land.says(0, "landed", line, 2, args...)
			if !strings.HasSuffix(stdout, "\n"+line+"\n") {
				t.Errorf("standard output does not end with the line:\n%s", stdout)
			}
			if len(land.host.opens) != 1 || !strings.HasSuffix(land.host.opens[0].Body, row.card) || strings.Count(land.host.opens[0].Body, "Card: ") != 1 {
				t.Fatalf("opens %+v, want the line %q", land.host.opens, row.card)
			}
		})
	}
}

// Where the bound cards are not taken, --closes without --card has nothing to finish: refused
// before the plan, with no `bound cards:` line, naming what turned them off and both ways on. Both
// flags together are refused too.
func TestClosesWithTheBoundCardsOff(t *testing.T) {
	for _, row := range []struct {
		name, more string
		args       []string
		says       []string
	}{
		{"the key", bindingOff, nil, []string{"`cards.binding_defaults` is false on refs/", "--card ID", "--binding-defaults"}},
		{"the flag", "", []string{"--no-binding-defaults"}, []string{"(--no-binding-defaults)", "--card ID", "or --binding-defaults"}},
		{"both flags", "", []string{"--no-binding-defaults", "--binding-defaults"}, []string{"give one"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			land := newBoundRepo(t, bindingSettings(row.more))
			_, stderr := land.says(2, "invalid", "", 0, append([]string{"--title", "a feature", "--closes"}, row.args...)...)
			for _, part := range row.says {
				contains(t, stderr, part)
			}
			if land.remoteBranch("feat") != "" || len(land.host.opens) != 0 {
				t.Fatal("pushed or opened")
			}
		})
	}
}

// An open change request and a --body-file keep their description without --closes, so no bound
// card is taken; with --closes they are.
func TestTheBoundCardsOnADescriptionThatIsThere(t *testing.T) {
	const body = "What it does.\n\nCard: APP-2\n"
	t.Run("open", func(t *testing.T) {
		land := newBoundRepo(t, bindingSettings(""))
		land.openedWith(body)
		land.says(0, "landed", land.boundLine("none", "main"), 2)
		if len(land.host.descriptions) != 0 {
			t.Fatalf("the description was changed: %q", land.host.descriptions)
		}
	})
	t.Run("open with --closes", func(t *testing.T) {
		land := newBoundRepo(t, bindingSettings(""))
		land.bind("APP-2")
		land.openedWith(body)
		land.says(0, "landed", land.boundLine("APP-2", "main"), 2, "--closes")
		if want := "What it does.\n\nCard: APP-2 (closes)\n"; len(land.host.descriptions) != 1 || land.host.descriptions[0] != want {
			t.Fatalf("descriptions %q, want one %q", land.host.descriptions, want)
		}
	})
	t.Run("--body-file", func(t *testing.T) {
		land := newBoundRepo(t, bindingSettings(""))
		land.bind("APP-2")
		given := filepath.Join(t.TempDir(), "body.md")
		if err := os.WriteFile(given, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		land.says(0, "planned", land.boundLine("APP-2", "main"), 1, "--title", "a feature", "--body-file", given, "--closes", "--plan")
		land.says(0, "landed", land.boundLine("none", "main"), 2, "--title", "a feature", "--body-file", given)
		if len(land.host.opens) != 1 || land.host.opens[0].Body != body {
			t.Fatalf("opens %+v", land.host.opens)
		}
	})
}

// Where the base's cards.unit is commit the Card lines are the commits': no bound card is written
// into a description, and --closes has none to finish. The key is read all the same.
func TestTheBoundCardsWhereTheLinesAreInTheCommits(t *testing.T) {
	commits := func(more string) string {
		return strings.Replace(bindingSettings(more), `"unit": "pr"`, `"unit": "commit"`, 1)
	}
	land := newBoundRepo(t, commits(""))
	_, stderr := land.says(2, "invalid", "", 0, "--title", "a feature", "--closes")
	contains(t, stderr, "`cards.unit` is commit")
	land.says(0, "landed", land.boundLine("none", "main"), 2, "--title", "a feature")
	if len(land.host.opens) != 1 || strings.Contains(land.host.opens[0].Body, "APP-1") {
		t.Fatalf("opens %+v", land.host.opens)
	}

	land = newBoundRepo(t, commits(bindingOff))
	_, stderr = land.says(2, "invalid", "", 0, "--title", "a feature", "--closes")
	contains(t, stderr, "`cards.binding_defaults` is false")
}

// Nothing is said, and nothing taken, when the base has no `cards` section, or the branch has no
// binding and the call no flag; a flag on a branch with no binding is answered.
func TestWhenTheBoundCardsLineIsLeftOut(t *testing.T) {
	land := newBoundRepo(t, greenSettings)
	land.says(0, "landed", "", 0, "--title", "a feature", "--binding-defaults")
	if len(land.host.opens) != 1 || strings.Contains(land.host.opens[0].Body, "APP-1") {
		t.Fatalf("opens %+v", land.host.opens)
	}

	land = newBoundRepo(t, bindingSettings(""))
	land.bind()
	land.says(0, "planned", "", 0, "--title", "a feature", "--plan")
	for _, flag := range []string{"--binding-defaults", "--no-binding-defaults"} {
		land.says(0, "planned", land.boundLine("none", "main"), 1, "--title", "a feature", "--plan", flag)
	}
}

// A binding that cannot be read, or a card policy that cannot, stops only a call that would take
// the bound cards: --card and --no-binding-defaults land without them.
func TestAnUnreadableBindingStopsOnlyACallThatTakesIt(t *testing.T) {
	land := newBoundRepo(t, bindingSettings(""))
	places, err := filepath.Glob(filepath.Join(land.Root, ".git", "jackstay", "bindings", "*.json"))
	if err != nil || len(places) != 1 {
		t.Fatalf("the binding's file: %q, %v", places, err)
	}
	if err := os.WriteFile(places[0], []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, stderr := land.says(2, "invalid", "", 0, "--title", "a feature", "--plan")
	contains(t, stderr, places[0])
	land.says(0, "planned", land.boundLine("none", "main"), 1, "--title", "a feature", "--plan", "--card", "APP-2")
	land.says(0, "planned", land.boundLine("none", "main"), 1, "--title", "a feature", "--plan", "--no-binding-defaults")

	land = newBoundRepo(t, strings.Replace(bindingSettings(""), `"branch": "main"`, `"branch": "elsewhere"`, 1))
	_, stderr = land.says(2, "invalid", "", 0, "--title", "a feature", "--plan")
	contains(t, stderr, "there is no branch elsewhere here (cards.branch)")
	contains(t, stderr, "--no-binding-defaults")
	land.says(0, "planned", "", 0, "--title", "a feature", "--plan", "--card", "APP-2")
	land.says(0, "planned", "", 0, "--title", "a feature", "--plan", "--no-binding-defaults")
}

// The checks' output may be longer than the end of a run's log a program reads (64 KiB): the line
// is said after it, whether the landing succeeds or a check fails.
func TestTheBoundCardsLineIsSaidAfterLongCheckOutput(t *testing.T) {
	const tail = 64 << 10
	for state, ends := range map[hosting.State]struct {
		code int
		word string
	}{hosting.Pass: {0, "landed"}, hosting.Fail: {1, "refused"}} {
		land := newBoundRepo(t, bindingSettings(""))
		long := check("test", state)
		long.Note = strings.Repeat("a line of a long log\n", tail/16)
		land.host.checks = passing(long)
		line := land.boundLine("APP-1", "main")
		stdout, _ := land.says(ends.code, ends.word, line, 2, "--title", "a feature")
		if first := strings.Index(stdout, line); len(stdout)-first <= tail {
			t.Fatalf("%s: the plan's line is within the last %d bytes: the output is too short to tell", ends.word, tail)
		}
		if !strings.Contains(stdout[len(stdout)-tail:], line) {
			t.Errorf("%s: the last %d bytes lack %q", ends.word, tail, line)
		}
	}
}

// pushElsewhere commits this jackstay.json on origin's branch from another clone, and gives the commit.
func (land *landRepo) pushElsewhere(branch, settings string) string {
	land.T.Helper()
	place := land.side()
	land.GitIn(place, "fetch", "-q", "origin")
	land.GitIn(place, "checkout", "-q", "-B", branch, "origin/"+branch)
	if err := os.WriteFile(filepath.Join(place, "jackstay.json"), []byte(settings), 0o600); err != nil {
		land.T.Fatal(err)
	}
	land.GitIn(place, "commit", "-q", "-am", "the policy changes")
	land.GitIn(place, "push", "-q", "origin", branch)
	return land.remoteBranch(branch)
}

// The key is the base's as jst land fetched it: one the remote changed after the last local fetch
// holds for --plan and a full run, whatever the branch's own file says. The line names its commit.
func TestTheBindingPolicyIsReadAfterTheFetch(t *testing.T) {
	for _, args := range [][]string{{"--title", "a feature", "--plan"}, {"--title", "a feature"}} {
		land := newBoundRepo(t, bindingSettings(""))
		land.host.template.BaseSHA = land.pushElsewhere("main", bindingSettings(bindingOff))
		state, times := "landed", 2
		if len(args) == 3 {
			state, times = "planned", 1
		}
		line := "bound cards: none (policy at " + land.host.template.BaseSHA[:10] + ")"
		land.says(0, state, line, times, args...)
		if times == 2 && (len(land.host.opens) != 1 || strings.Contains(land.host.opens[0].Body, "APP-1")) {
			t.Fatalf("opens %+v", land.host.opens)
		}
	}
}

// A cards.branch that is not the base is read as last fetched: jst land fetches only the base.
func TestAnotherCardsBranchIsReadAsLastFetched(t *testing.T) {
	settings := func(more string) string {
		return strings.Replace(bindingSettings(more), `"branch": "main"`, `"branch": "cards"`, 1)
	}
	land := newBoundRepo(t, settings(""))
	land.Git("push", "-q", "origin", "main:refs/heads/cards")
	land.pushElsewhere("cards", settings(bindingOff))
	land.Git("fetch", "-q", "origin")
	fetched := land.remoteBranch("cards")
	later := land.pushElsewhere("cards", settings(""))
	if fetched == later {
		t.Fatal("cards did not move")
	}
	land.says(0, "landed", "bound cards: none (policy at "+fetched[:10]+")", 2, "--title", "a feature")
	if len(land.host.opens) != 1 || strings.Contains(land.host.opens[0].Body, "APP-1") {
		t.Fatalf("opens %+v", land.host.opens)
	}
}

// A batch in a worktree made without jst (`git worktree add`, then the empty commit `Batch: B`)
// lands like any other; its cards are those of its member commits.
func TestABatchInAWorktreeMadeWithoutJstIsPlanned(t *testing.T) {
	land := newBoundRepo(t, bindingSettings(""))
	place := filepath.Join(filepath.Dir(land.Root), "harness")
	land.Git("worktree", "add", "-q", "-b", "gathered", place, "origin/main")
	land.GitIn(place, "commit", "-q", "--allow-empty", "-m", "Batch: gathered")
	land.GitIn(place, "commit", "-q", "--allow-empty", "-m", "the feature",
		"-m", "Card: APP-1\nBatch-member: feat@"+land.Git("rev-parse", "feat"))
	land.dir = place
	stdout, _ := land.says(0, "planned", "", 0, "--title", "a batch", "--plan")
	contains(t, stdout, "push gathered (new upstream)")
}

// boundLines runs jst land and gives its exit code and its `bound cards:` lines in order.
func (land *landRepo) boundLines(args ...string) (int, string) {
	land.T.Helper()
	code, stdout, stderr := land.run(args...)
	if strings.Contains(stderr, "bound cards:") {
		land.T.Fatalf("on standard error:\n%s", stderr)
	}
	var found []string
	for _, each := range strings.Split(stdout, "\n") {
		if strings.HasPrefix(each, "bound cards:") {
			found = append(found, each)
		}
	}
	return code, strings.Join(found, "\n")
}

// With two remotes for one repository, the policy is the one on the remote jst land fetched the base
// from (the branch's own), not an older copy another remote left; a local branch ahead still wins.
func TestTheBindingPolicyIsReadFromTheRemoteThatWasFetched(t *testing.T) {
	land := newBoundRepo(t, bindingSettings(""))
	land.Git("remote", "add", "mirror", "git@github.com:owner/checkout.git")
	land.Git("fetch", "-q", "mirror")
	land.Git("config", "branch.feat.remote", "mirror")
	moved := land.pushElsewhere("main", bindingSettings(bindingOff))
	land.host.template.BaseSHA = moved
	land.says(0, "planned", "bound cards: none (policy at "+moved[:10]+")", 1, "--title", "a feature", "--plan")
	if land.Git("rev-parse", "origin/main") == moved {
		t.Fatal("origin was fetched too: the remotes' copies do not differ")
	}

	place := filepath.Join(filepath.Dir(land.Root), "ahead")
	land.Git("worktree", "add", "-q", place, "main")
	land.GitIn(place, "merge", "-q", "--ff-only", "mirror/main")
	if err := os.WriteFile(filepath.Join(place, "jackstay.json"), []byte(bindingSettings("")), 0o600); err != nil {
		t.Fatal(err)
	}
	land.GitIn(place, "commit", "-q", "-am", "on again")
	land.says(0, "planned", land.boundLine("APP-1", "main"), 1, "--title", "a feature", "--plan")
}

// A creation that failed because someone else opened the request leaves their description: the last
// line names the bound cards it holds, and the landing goes on.
func TestTheLastLineIsOfTheDescriptionARecoveredChangeHas(t *testing.T) {
	for body, names := range map[string]string{"Theirs.\n\nCard: APP-2\n": "none", "Theirs.\n\nCard: APP-1, APP-2\n": "APP-1"} {
		land := newBoundRepo(t, bindingSettings(""))
		land.host.openErr = errors.New("one is open already")
		land.host.onRules = func(int) { // between the look for an open request and the creation
			if !land.host.opened {
				land.host.change = land.host.template
				land.host.change.Body = body
				land.host.opened = true
			}
		}
		code, lines := land.boundLines("--title", "a feature")
		if want := land.boundLine("APP-1", "main") + "\n" + land.boundLine(names, "main"); code != 0 || lines != want {
			t.Errorf("%q: exit %d, says\n%s\nwant\n%s", body, code, lines, want)
		}
	}
}

// An open request whose landing fails before its description is written still ends with the line,
// which names no card the description lacks.
func TestTheLastLineAfterAnEarlyFailureOnAnOpenChange(t *testing.T) {
	for _, fails := range []string{"the update", "the push"} {
		land := newBoundRepo(t, bindingSettings(""))
		land.bind("APP-2")
		land.openedWith("What it does.\n\nCard: APP-2\n")
		if fails == "the update" {
			land.host.describeErr = errors.New("the host said no")
		} else {
			land.Git("commit", "-q", "--allow-empty", "-m", "more work")
			hook := filepath.Join(land.origin, "hooks", "pre-receive")
			if err := os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		code, lines := land.boundLines("--closes")
		if want := land.boundLine("APP-2", "main") + "\n" + land.boundLine("none", "main"); code == 0 || lines != want {
			t.Errorf("%s fails: exit %d, says\n%s\nwant\n%s", fails, code, lines, want)
		}
	}
}

// A policy that cannot be read does not stop a call whose description takes no bound card anyway.
func TestAnUnreadablePolicyWhereNoBoundCardWouldBeTaken(t *testing.T) {
	elsewhere := strings.Replace(bindingSettings(""), `"branch": "main"`, `"branch": "elsewhere"`, 1)
	t.Run("open", func(t *testing.T) {
		land := newBoundRepo(t, elsewhere)
		land.openedWith("Card: APP-2\n")
		land.says(0, "planned", "", 0, "--plan")
		_, stderr := land.says(2, "invalid", "", 0, "--plan", "--closes")
		contains(t, stderr, "there is no branch elsewhere here")
	})
	t.Run("--body-file", func(t *testing.T) {
		land := newBoundRepo(t, elsewhere)
		given := filepath.Join(t.TempDir(), "body.md")
		if err := os.WriteFile(given, []byte("Card: APP-2\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		land.says(0, "planned", "", 0, "--title", "a feature", "--body-file", given, "--plan")
	})
	t.Run("lines in the commits", func(t *testing.T) {
		land := newBoundRepo(t, strings.Replace(elsewhere, `"unit": "pr"`, `"unit": "commit"`, 1))
		land.says(0, "planned", "", 0, "--title", "a feature", "--plan")
	})
}
