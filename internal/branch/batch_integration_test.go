//go:build integration

package branch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/cardbinding"
	"github.com/zima-oss/jackstay/internal/hosting"
)

// batchFixture is a fixture whose pushed main has cards T-1 and T-2 (active), a path set `ci`
// that land.alone names, and a batch `int` made by jst batch new in its own worktree.
type batchFixture struct {
	*fixture
	batch string
}

func newBatchFixture(t *testing.T) *batchFixture {
	t.Helper()
	return newBatchFixtureWith(t, `"paths": {"sets": {"ci": [".github/**"]}}, "land": {"autonomy": "prepare", "alone": ["ci"]}`)
}

// newBatchFixtureWith is newBatchFixture with these keys of jackstay.json in place of its paths and
// land.
func newBatchFixtureWith(t *testing.T, keys string) *batchFixture {
	t.Helper()
	fix := newFixture(t, "origin")
	fix.commitHere("cards", map[string]string{
		"jackstay.json":       `{"jackstay_schema": 6, "cards": {"dir": "docs/cards", "id": "T-[0-9]+", "unit": "pr", "since": "2026-01-01"}, ` + keys + `}`,
		"docs/cards/T-1-a.md": "---\n{\"id\": \"T-1\", \"state\": \"active\"}\n---\n# One\n",
		"docs/cards/T-2-b.md": "---\n{\"id\": \"T-2\", \"state\": \"active\"}\n---\n# Two\n",
	})
	fix.git(fix.root, "push", "-q", "origin", "main")
	saved := openPulls
	t.Cleanup(func() { openPulls = saved })
	openPulls = func(context.Context, string, string) ([]hosting.Change, error) {
		return nil, errors.New("no host in this test")
	}
	batch := filepath.Join(fix.base, "int")
	fix.in(fix.root, runBatchNew, "int", "--no-fetch", "--path", batch).want(t, 0, "Batch: int: its first commit", "worktree "+batch)
	return &batchFixture{fixture: fix, batch: batch}
}

// in runs a command in dir.
func (fix *fixture) in(dir string, run func([]string, io.Reader, io.Writer, io.Writer) int, args ...string) outcome {
	fix.t.Helper()
	fix.t.Chdir(dir)
	var stdout, stderr bytes.Buffer
	code := run(args, nil, &stdout, &stderr)
	return outcome{code: code, stdout: stdout.String(), stderr: stderr.String()}
}

func (fix *batchFixture) add(args ...string) outcome {
	fix.t.Helper()
	return fix.in(fix.batch, runBatchAdd, args...)
}

// slice starts a branch from main (bound to cards) in a worktree of its own, with one commit per
// message, each writing its files.
func (fix *batchFixture) slice(name string, bound []string, commits ...sliceCommit) string {
	fix.t.Helper()
	place := filepath.Join(fix.base, "slice-"+name)
	args := []string{name, "--no-fetch", "--path", place}
	for _, id := range bound {
		args = append(args, "--card", id)
	}
	fix.in(fix.root, runStart, args...).want(fix.t, 0)
	fix.commitIn(place, commits...)
	return place
}

type sliceCommit struct {
	message string
	files   map[string]string
}

func (fix *fixture) commitIn(place string, commits ...sliceCommit) string {
	fix.t.Helper()
	for _, commit := range commits {
		for file, text := range commit.files {
			fix.write(place, file, text)
		}
		fix.git(place, "add", "-A")
		fix.git(place, "commit", "-qm", commit.message)
	}
	return fix.git(place, "rev-parse", "HEAD")
}

func (fix *fixture) message(dir, revision string) string {
	fix.t.Helper()
	return fix.git(dir, "log", "-1", "--format=%B", revision)
}

// A batch gathers each slice as one commit carrying its Card lines and its member line; adding a
// slice the batch holds at its tip adds nothing; show lists the members, cards and commits.
func TestBatchAddSquashesEachSliceIntoOneCommit(t *testing.T) {
	fix := newBatchFixture(t)
	first := fix.slice("parser", []string{"T-1"},
		sliceCommit{"parser: read the header\n\nCard: T-1", map[string]string{"parser.txt": "header\n"}},
		sliceCommit{"parser: read the body", map[string]string{"parser.txt": "header\nbody\n"}})
	firstTip := fix.git(first, "rev-parse", "HEAD")
	second := fix.slice("docs", nil,
		sliceCommit{"docs: the parser\n\nCard: T-2 (closes)", map[string]string{"docs.txt": "parser\n", "docs/cards/T-2-b.md": "---\n{\"id\": \"T-2\", \"state\": \"done\"}\n---\n# Two\n"}})
	secondTip := fix.git(second, "rev-parse", "HEAD")

	// Two commits of its own: the first one's subject would name only part of the slice.
	fix.add("parser").want(t, 2, "parser has 2 commits of its own, merges aside", "--subject")
	fix.add("parser", "--subject", "parser: read the header and the body").want(t, 0, "parser at "+firstTip[:10]+" added to batch int")
	got := fix.message(fix.batch, "HEAD")
	if want := "parser: read the header and the body\n\nCard: T-1\nBatch-member: parser@" + firstTip; got != want {
		t.Fatalf("message %q, want %q", got, want)
	}
	// One commit: its subject is the slice's.
	fix.add("docs").want(t, 0)
	if got, want := fix.message(fix.batch, "HEAD"), "docs: the parser\n\nCard: T-2 (closes)\nBatch-member: docs@"+secondTip; got != want {
		t.Fatalf("message %q, want %q", got, want)
	}
	if count := fix.git(fix.batch, "rev-list", "--count", "origin/main..HEAD"); count != "3" {
		t.Fatalf("%s commits on the batch, want the mark and one per slice", count)
	}
	if data, err := os.ReadFile(filepath.Join(fix.batch, "parser.txt")); err != nil || string(data) != "header\nbody\n" {
		t.Fatalf("parser.txt in the batch: %q, %v", data, err)
	}
	fix.add("parser").want(t, 0, "nothing to add")

	shown := fix.in(fix.batch, runBatchShow, "--json")
	shown.want(t, 0)
	var view batchView
	if err := json.Unmarshal([]byte(shown.stdout), &view); err != nil {
		t.Fatal(err)
	}
	if len(view.Members) != 2 || view.Members[0].Branch != "parser" || view.Members[0].Tip != firstTip ||
		view.Members[1].Branch != "docs" || view.Members[1].Tip != secondTip || *view.Members[0].Newer != 0 {
		t.Fatalf("members %+v", view.Members)
	}
	if view.Card != "Card: T-1, T-2 (closes)" || len(view.Cards) != 2 || view.Cards[0] != (cardView{ID: "T-1"}) ||
		view.Cards[1] != (cardView{ID: "T-2", Closes: true}) {
		t.Fatalf("cards %q %+v", view.Card, view.Cards)
	}
	if view.Ahead != 3 || view.Behind != 0 || len(view.Commits) != 3 || view.Commits[0].Subject != "Batch: int" {
		t.Fatalf("ahead %d behind %d commits %+v", view.Ahead, view.Behind, view.Commits)
	}
	if view.PullRequest != nil || !strings.HasPrefix(view.PullRequestNote, "unknown: no host") {
		t.Fatalf("pull request %+v %q", view.PullRequest, view.PullRequestNote)
	}
	openPulls = func(context.Context, string, string) ([]hosting.Change, error) {
		return []hosting.Change{{Number: 7, URL: "https://example.invalid/pull/7"}}, nil
	}
	fix.in(fix.root, runBatchShow, "int").want(t, 0, "parser at "+firstTip[:10]+" (up to date)", "cards: Card: T-1, T-2 (closes)",
		"pull request: #7 https://example.invalid/pull/7")
}

// A review fix on a slice goes in as one commit holding only the delta since the tip the batch
// holds; a rewritten slice is refused; a delta that conflicts changes nothing.
func TestBatchReAddAppliesOnlyTheNewCommits(t *testing.T) {
	fix := newBatchFixture(t)
	place := fix.slice("parser", []string{"T-1"},
		sliceCommit{"parser: first\n\nCard: T-1", map[string]string{"parser.txt": "one\ntwo\nthree\n"}})
	before := fix.git(place, "rev-parse", "HEAD")
	fix.add("parser").want(t, 0)
	// The batch moves on: another slice edits the line the delta does not touch.
	fix.slice("other", nil, sliceCommit{"other: edit", map[string]string{"other.txt": "x\n"}})
	fix.add("other").want(t, 0)
	fix.in(fix.root, runBatchShow, "int").want(t, 0, "parser at "+before[:10]+" (up to date)")

	tip := fix.commitIn(place, sliceCommit{"parser: review fix\n\nCard: T-2", map[string]string{"parser.txt": "one\ntwo\nthree\nfour\n"}})
	fix.in(fix.root, runBatchShow, "int").want(t, 0, "1 newer commits: jst batch add parser")
	fix.add("parser", "--subject", "x").want(t, 2, "re-add is `Batch: update parser`")
	fix.add("parser").want(t, 0, "Batch: update parser")
	if got, want := fix.message(fix.batch, "HEAD"), "Batch: update parser\n\nCard: T-1, T-2\nBatch-member: parser@"+tip; got != want {
		t.Fatalf("message %q, want %q", got, want)
	}
	if got := fix.git(fix.batch, "diff", "--name-only", "HEAD~1", "HEAD"); got != "parser.txt" {
		t.Fatalf("the update changed %q, want parser.txt only", got)
	}
	if got := fix.git(fix.batch, "diff", "--numstat", "HEAD~1", "HEAD"); got != "1\t0\tparser.txt" {
		t.Fatalf("the update is not the delta (one line added): %q", got)
	}

	// The batch edits the slice's line; the slice's next fix edits it too: nothing changes.
	fix.write(fix.batch, "parser.txt", "one\nTWO\nthree\nfour\n")
	fix.git(fix.batch, "commit", "-qam", "batch: fix by hand")
	head := fix.git(fix.batch, "rev-parse", "HEAD")
	fix.commitIn(place, sliceCommit{"parser: another fix", map[string]string{"parser.txt": "one\n2\nthree\nfour\n"}})
	fix.add("parser").want(t, 1, `"parser.txt"`, "nothing changed")
	if fix.git(fix.batch, "rev-parse", "HEAD") != head || fix.git(fix.batch, "status", "--porcelain") != "" {
		t.Fatal("a conflicting re-add changed the batch")
	}

	// The advised recovery: the slice merges the batch and resolves the conflict there, here by
	// restoring the line the batch changed; the re-add brings that resolution in.
	if out, err := fix.gitMay(place, "merge", "-q", "--no-edit", "int"); err == nil {
		t.Fatalf("the merge of the batch into the slice did not conflict:\n%s", out)
	}
	resolved := fix.commitIn(place, sliceCommit{"parser: merge the batch", map[string]string{"parser.txt": "one\ntwo\nthree\nfour\n"}})
	fix.add("parser").want(t, 0, "Batch: update parser")
	if data, err := os.ReadFile(filepath.Join(fix.batch, "parser.txt")); err != nil || string(data) != "one\ntwo\nthree\nfour\n" {
		t.Fatalf("parser.txt after the recovery: %q, %v", data, err)
	}
	if got := fix.git(fix.batch, "diff", "--name-only", "HEAD~1", "HEAD"); got != "parser.txt" {
		t.Fatalf("the recovery changed %q, want parser.txt only", got)
	}
	fix.add("parser").want(t, 0, "nothing to add")
	head = fix.git(fix.batch, "rev-parse", "HEAD")

	// The slice is rewritten: its new commits cannot be told apart.
	fix.git(place, "reset", "-q", "--hard", before)
	fix.commitIn(place, sliceCommit{"parser: again", map[string]string{"parser.txt": "rewritten\n"}})
	fix.add("parser").want(t, 1, "does not descend from "+resolved[:10], "rewritten")
	if fix.git(fix.batch, "rev-parse", "HEAD") != head {
		t.Fatal("a rewritten slice changed the batch")
	}
}

// A slice touching a path of a set land.alone names is refused; --closes warns of a card not done
// and writes it (closes); a first add's conflict is left with the message ready.
func TestBatchAddRefusesAloneWarnsOpenCardsAndLeavesAConflict(t *testing.T) {
	fix := newBatchFixture(t)
	fix.slice("ci", nil, sliceCommit{"ci: a workflow", map[string]string{".github/workflows/ci.yml": "on: push\n"}})
	head := fix.git(fix.batch, "rev-parse", "HEAD")
	fix.add("ci").want(t, 1, "set `ci`", ".github/workflows/ci.yml", "land it by itself")
	if fix.git(fix.batch, "rev-parse", "HEAD") != head {
		t.Fatal("a refused slice changed the batch")
	}

	fix.slice("open", []string{"T-1"}, sliceCommit{"open: work", map[string]string{"a.txt": "open\n"}})
	got := fix.add("open", "--closes")
	got.want(t, 0, "warning: T-1 is written `(closes)`")
	if message := fix.message(fix.batch, "HEAD"); !strings.Contains(message, "\nCard: T-1 (closes)\n") {
		t.Fatalf("message %q", message)
	}
	fix.slice("plain", nil, sliceCommit{"plain: work", map[string]string{"b.txt": "b\n"}})
	fix.add("plain", "--closes").want(t, 2, "bound to none")

	fix.slice("clash", nil, sliceCommit{"clash: a.txt\n\nCard: T-2", map[string]string{"a.txt": "clash\n"}})
	clash := fix.git(filepath.Join(fix.base, "slice-clash"), "rev-parse", "HEAD")
	fix.add("clash").want(t, 1, `conflict in: "a.txt"`, "git commit --no-edit --cleanup=strip")
	squash := fix.git(fix.batch, "rev-parse", "--path-format=absolute", "--git-path", "SQUASH_MSG")
	want := "clash: a.txt\n\nCard: T-2\nBatch-member: clash@" + clash
	if data, err := os.ReadFile(squash); err != nil || strings.TrimSpace(string(data)) != want {
		t.Fatalf("SQUASH_MSG %q, %v", data, err)
	}
	fix.add("plain").want(t, 2, "uncommitted")
	// The advised commit after resolving keeps the prepared message and none of git's `#` lines.
	fix.write(fix.batch, "a.txt", "resolved\n")
	fix.git(fix.batch, "add", "a.txt")
	fix.git(fix.batch, "commit", "-q", "--no-edit", "--cleanup=strip")
	if got := fix.message(fix.batch, "HEAD"); got != want {
		t.Fatalf("the resolved member's message %q, want %q", got, want)
	}

	// The default branch moves on with a change to an alone path; a slice started from it touches
	// none: it is added, the default branch's change not counted as its own.
	fix.git(fix.other, "pull", "-q", "--ff-only", "origin", "main")
	fix.advanceMain(".github/workflows/later.yml", "on: push\n")
	fix.git(fix.root, "fetch", "-q", "origin")
	fix.slice("fresh", nil, sliceCommit{"fresh: work", map[string]string{"fresh.txt": "f\n"}})
	fix.add("fresh").want(t, 0, "fresh at")

	// One commit of its own and a merge of the default branch (`jst sync`): the commit's subject
	// is the slice's, the merge not counted.
	synced := fix.slice("synced", nil, sliceCommit{"synced: work", map[string]string{"synced.txt": "s\n"}})
	fix.git(fix.other, "pull", "-q", "--ff-only", "origin", "main")
	fix.advanceMain("elsewhere.txt", "e\n")
	fix.git(fix.root, "fetch", "-q", "origin")
	fix.git(synced, "merge", "-q", "--no-edit", "origin/main")
	fix.add("synced").want(t, 0, "synced: work")
	if subject := fix.git(fix.batch, "log", "-1", "--format=%s"); subject != "synced: work" {
		t.Fatalf("subject %q", subject)
	}
}

// Only a batch takes members; a plain branch is shown as none; a member line of another shape is
// exit 5.
func TestBatchCommandsRefuseWhatIsNotABatch(t *testing.T) {
	fix := newBatchFixture(t)
	place := fix.slice("plain", nil, sliceCommit{"plain: work", map[string]string{"b.txt": "b\n"}})
	fix.in(place, runBatchAdd, "int").want(t, 2, "plain is not a batch", "jst batch new plain")
	fix.in(fix.root, runBatchShow, "plain").want(t, 2, "plain is not a batch")
	fix.in(fix.root, runBatchShow, "nowhere").want(t, 2, "no branch nowhere")
	fix.add("nowhere").want(t, 2, "no branch nowhere")
	fix.add("int").want(t, 2, "not a slice")
	fix.add("a", "b").want(t, 2, "one slice branch")
	// A member whose recorded tip this clone lacks, its branch here: the count fails, said.
	fix.git(fix.batch, "commit", "-q", "--allow-empty", "-m", "by hand\n\nBatch-member: plain@"+strings.Repeat("0", 40))
	fix.in(fix.batch, runBatchShow).want(t, 1, "commits of plain past 0000000000", "cannot be counted")
	fix.git(fix.batch, "commit", "-q", "--allow-empty", "-m", "by hand\n\nBatch-member: nothing")
	fix.in(fix.batch, runBatchShow).want(t, 5, "another shape")
}

// Two adds in one batch checkout run one after the other: the second waits for the first's lock,
// so each slice is its own commit with its own member line and only its own files.
func TestTwoAddsOfOneBatchRunOneAfterTheOther(t *testing.T) {
	fix := newBatchFixture(t)
	fix.slice("left", nil, sliceCommit{"left: work", map[string]string{"left.txt": "l\n"}})
	fix.slice("right", nil, sliceCommit{"right: work", map[string]string{"right.txt": "r\n"}})
	savedLocked, savedWaiting := batchLocked, cardbinding.LockWaiting
	t.Cleanup(func() { batchLocked, cardbinding.LockWaiting = savedLocked, savedWaiting })
	waiting := make(chan string, 1)
	cardbinding.LockWaiting = func(name string) {
		select {
		case waiting <- name:
		default:
		}
	}
	second := make(chan outcome, 1)
	started := false
	batchLocked = func(string) {
		if started {
			return
		}
		started = true
		go func() {
			var out bytes.Buffer
			err := batchAdd(addRequest{slice: "right"}, fix.batch, &out, &out)
			second <- outcome{code: finish("batch add", err, &out), stdout: out.String()}
		}()
		// The first add goes on only once the second waits for its lock.
		if name := <-waiting; name != "int" {
			t.Errorf("the second add waits for %q, want the batch's name", name)
		}
	}
	var out bytes.Buffer
	if code := finish("batch add", batchAdd(addRequest{slice: "left"}, fix.batch, &out, &out), &out); code != 0 {
		t.Fatalf("the first add: exit %d\n%s", code, out.String())
	}
	if got := <-second; got.code != 0 {
		t.Fatalf("the second add: exit %d\n%s", got.code, got.stdout)
	}
	for revision, slice := range map[string]string{"HEAD~1": "left", "HEAD": "right"} {
		if got := fix.git(fix.batch, "diff", "--name-only", revision+"~1", revision); got != slice+".txt" {
			t.Errorf("%s (%s) changed %q", revision, slice, got)
		}
		if message := fix.message(fix.batch, revision); !strings.Contains(message, "Batch-member: "+slice+"@") ||
			strings.Count(message, "Batch-member:") != 1 {
			t.Errorf("%s: %q", revision, message)
		}
	}
}

// When the prepared message cannot be put where git commit takes it, the conflict says so and
// prints the message to commit with.
func TestAConflictWhoseMessageCannotBeWrittenSaysSo(t *testing.T) {
	fix := newBatchFixture(t)
	fix.slice("one", nil, sliceCommit{"one: a.txt", map[string]string{"a.txt": "uno\n"}})
	fix.add("one").want(t, 0)
	fix.slice("two", nil, sliceCommit{"two: a.txt", map[string]string{"a.txt": "dos\n"}})
	saved := writeMessage
	t.Cleanup(func() { writeMessage = saved })
	writeMessage = func(string, string) error { return errors.New("disk full") }
	fix.add("two").want(t, 1, "could not be written to SQUASH_MSG (disk full)", "two: a.txt\n\nBatch-member: two@")
}

// batch blame names the members whose own diff touches a set test.checks maps the check to: a slice
// touching .github/** in its first add, and one touching it only in a re-add (its newest member line,
// every commit the batch holds); not a slice that took the batch's .github commit by a merge, nor one
// touching nothing of the sets. No member named is exit 1; an unmapped check exit 2 naming the key.
func TestBatchBlameNamesTheMembersTouchingTheCheckSets(t *testing.T) {
	fix := newBatchFixtureWith(t, `"paths": {"sets": {"ci": [".github/**"], "notes": ["notes/**"]}}, `+
		`"test": {"checks": {"ci-ok": ["ci"], "notes": ["notes"]}}, "land": {"autonomy": "prepare"}`)
	workflow := fix.slice("workflow", nil, sliceCommit{"ci: a workflow", map[string]string{".github/workflows/x.yml": "on: push\n"}})
	late := fix.slice("late", nil, sliceCommit{"late: a file", map[string]string{"late.txt": "one\n"}})
	parser := fix.slice("parser", nil, sliceCommit{"parser: a file", map[string]string{"parser.txt": "one\n"}})
	fix.add("workflow").want(t, 0)
	fix.add("late").want(t, 0)
	fix.commitIn(late, sliceCommit{"late: its workflow", map[string]string{".GitHub/late.yml": "on: push\n"}})
	fix.add("late").want(t, 0)
	// parser takes the batch, workflow's .github commit with it, by a merge: not its own.
	fix.git(parser, "merge", "-q", "--no-edit", "int")
	fix.add("parser", "--subject", "parser: a file").want(t, 0)

	blamed := fix.in(fix.batch, runBatchBlame, "ci-ok")
	blamed.want(t, 0, "the members of batch int whose own diff touches `ci`, the sets `test.checks` maps \"ci-ok\" to:",
		"  workflow at "+fix.git(workflow, "rev-parse", "HEAD")[:10]+": set `ci`: \".github/workflows/x.yml\"",
		"  late at "+fix.git(late, "rev-parse", "HEAD")[:10]+": set `ci`: \".GitHub/late.yml\"")
	if strings.Contains(blamed.stdout, "parser") {
		t.Errorf("parser named: %s", blamed.stdout)
	}
	// Named from another checkout too.
	fix.in(fix.root, runBatchBlame, "ci-ok", "int").want(t, 0, "workflow at")

	// As JSON, with whole tips.
	named := fix.in(fix.batch, runBatchBlame, "ci-ok", "--json")
	named.want(t, 0)
	want := fmt.Sprintf(`{"check":"ci-ok","batch":"int","members":[`+
		`{"branch":"workflow","tip":%q,"sets":[{"set":"ci","paths":[".github/workflows/x.yml"]}]},`+
		`{"branch":"late","tip":%q,"sets":[{"set":"ci","paths":[".GitHub/late.yml"]}]}]}`,
		fix.git(workflow, "rev-parse", "HEAD"), fix.git(late, "rev-parse", "HEAD"))
	if got := compactJSON(t, named.stdout); got != want {
		t.Errorf("batch blame --json: %s, want %s", got, want)
	}

	// No member named is an answer with an exit of its own.
	fix.in(fix.batch, runBatchBlame, "notes").want(t, 3, "no member of batch int touches a path of `notes`")
	none := fix.in(fix.batch, runBatchBlame, "notes", "int", "--json")
	none.want(t, 3)
	if got := compactJSON(t, none.stdout); got != `{"check":"notes","batch":"int","members":[]}` || none.stderr != "" {
		t.Errorf("batch blame --json naming none: %s %s", got, none.stderr)
	}
	fix.in(fix.batch, runBatchBlame, "lint").want(t, 2, "`test.checks` has no entry for the check \"lint\" (the checks it maps: \"ci-ok\", \"notes\")")
	fix.in(fix.root, runBatchBlame, "ci-ok").want(t, 2, "main is not a batch")
	fix.in(fix.batch, runBatchBlame).want(t, 2, "usage: jst batch blame CHECK [NAME] [--json]")

	// A member whose tip this clone lacks: nothing can be said of it, so no answer is given.
	fix.git(fix.batch, "commit", "-q", "--allow-empty", "-m", "by hand\n\nBatch-member: parser@"+strings.Repeat("0", 40))
	for _, check := range []string{"ci-ok", "notes"} {
		missing := fix.in(fix.batch, runBatchBlame, check, "--json")
		missing.want(t, 1)
		if missing.stdout != "" || !strings.Contains(missing.stderr, "jst batch blame: the paths parser touches cannot be listed") {
			t.Errorf("batch blame of %s with a missing tip: stdout %q stderr %q", check, missing.stdout, missing.stderr)
		}
	}
}

// compactJSON is text's one JSON value without its spaces.
func compactJSON(t *testing.T, text string) string {
	t.Helper()
	var out bytes.Buffer
	if err := json.Compact(&out, []byte(text)); err != nil {
		t.Fatalf("%v: %q", err, text)
	}
	return strings.TrimSpace(out.String())
}

// batchKeys are the keys newBatchFixtureWith takes besides the cards section.
const batchKeys = `"land": {"autonomy": "prepare"}`

// cardsFile is a jackstay.json whose cards section has more members.
func cardsFile(unit, more string) string {
	return `{"jackstay_schema": 6, "cards": {"dir": "docs/cards", "id": "T-[0-9]+", "unit": "` + unit + `", "since": "2026-01-01"` + more + `}, ` + batchKeys + `}`
}

// policy pushes a jackstay.json to main, the cards branch, and gives its commit.
func (fix *batchFixture) policy(text string) string {
	fix.t.Helper()
	fix.write(fix.root, "jackstay.json", text)
	fix.git(fix.root, "add", "jackstay.json")
	fix.git(fix.root, "commit", "-qm", "the policy", "--allow-empty")
	fix.git(fix.root, "push", "-q", "origin", "main")
	return fix.git(fix.root, "rev-parse", "HEAD")
}

// Whether a slice's bound cards go into its member commit: a flag of the call, then
// cards.binding_defaults of the committed file on cards.branch (default on, whatever cards.unit
// says). The line on standard output says which were taken.
func TestBatchAddTakesTheBoundCardsByFlagAndKey(t *testing.T) {
	const off = `, "binding_defaults": false`
	for _, row := range []struct {
		name, unit, key string
		args            []string
		card, names     string
	}{
		{"unset", "pr", "", nil, "Card: T-1, T-2", "T-1"},
		{"false", "pr", off, nil, "Card: T-2", "none"},
		{"false and --binding-defaults", "pr", off, []string{"--binding-defaults"}, "Card: T-1, T-2", "T-1"},
		{"unset and --no-binding-defaults", "pr", "", []string{"--no-binding-defaults"}, "Card: T-2", "none"},
		{"lines in the commits, unset", "commit", "", nil, "Card: T-1, T-2", "T-1"},
		{"lines in the commits, false", "commit", off, nil, "Card: T-2", "none"},
	} {
		t.Run(row.name, func(t *testing.T) {
			fix := newBatchFixtureWith(t, batchKeys)
			commit := fix.policy(cardsFile(row.unit, row.key))
			place := fix.slice("one", []string{"T-1"}, sliceCommit{"one: work\n\nCard: T-2", map[string]string{"one.txt": "1\n"}})
			tip := fix.git(place, "rev-parse", "HEAD")
			got := fix.add(append([]string{"one"}, row.args...)...)
			got.want(t, 0)
			line := "bound cards: " + row.names + " (policy at " + commit[:10] + ")\n"
			if strings.Count(got.stdout, "bound cards:") != 1 || !strings.Contains(got.stdout, line) || strings.Contains(got.stderr, "bound cards:") {
				t.Errorf("stdout %q, stderr %q, want one %q on stdout", got.stdout, got.stderr, line)
			}
			if message, want := fix.message(fix.batch, "HEAD"), "one: work\n\n"+row.card+"\nBatch-member: one@"+tip; message != want {
				t.Errorf("message %q, want %q", message, want)
			}
		})
	}
}

// --closes with the bound cards off is refused naming --binding-defaults, and so are both flags
// together: the batch is left as it was. An unbound slice says nothing without a flag.
func TestBatchAddWithTheBoundCardsOff(t *testing.T) {
	fix := newBatchFixtureWith(t, batchKeys)
	fix.policy(cardsFile("pr", `, "binding_defaults": false`))
	fix.slice("one", []string{"T-1"}, sliceCommit{"one: work", map[string]string{"one.txt": "1\n"}})
	fix.slice("two", nil, sliceCommit{"two: work", map[string]string{"two.txt": "2\n"}})
	head := fix.git(fix.batch, "rev-parse", "HEAD")
	fix.add("one", "--closes").want(t, 2, "`cards.binding_defaults` is false", "--binding-defaults takes them")
	fix.add("one", "--closes", "--no-binding-defaults").want(t, 2, "(--no-binding-defaults)", "--binding-defaults takes them")
	fix.add("one", "--binding-defaults", "--no-binding-defaults").want(t, 2, "give one")
	if fix.git(fix.batch, "rev-parse", "HEAD") != head {
		t.Fatal("a refused add changed the batch")
	}
	got := fix.add("two")
	got.want(t, 0)
	if strings.Contains(got.stdout, "bound cards:") {
		t.Errorf("an unbound slice without a flag: %q", got.stdout)
	}
	fix.add("one", "--closes", "--binding-defaults").want(t, 0, "bound cards: T-1 (policy at ")
	if message := fix.message(fix.batch, "HEAD"); !strings.Contains(message, "\nCard: T-1 (closes)\n") {
		t.Errorf("message %q", message)
	}
}

// The key, and the rule an ID is read by, are those of cards.branch: what the slice and the batch's
// checkout say, committed or not, changes neither.
func TestBatchAddReadsThePolicyFromCardsBranch(t *testing.T) {
	const off = `, "binding_defaults": false`
	for _, row := range []struct{ name, main, elsewhere, names string }{
		{"on there", "", off, "T-1"},
		{"off there", off, `, "binding_defaults": true`, "none"},
	} {
		t.Run(row.name, func(t *testing.T) {
			fix := newBatchFixtureWith(t, batchKeys)
			commit := fix.policy(cardsFile("pr", row.main))
			said := cardsFile("pr", row.elsewhere)
			fix.commitIn(fix.batch, sliceCommit{"the batch's own file", map[string]string{"jackstay.json": said}})
			place := fix.slice("one", []string{"T-1"},
				sliceCommit{"one: work", map[string]string{"one.txt": "1\n", "jackstay.json": said}})
			fix.write(place, "jackstay.json", said+"\n")
			fix.add("one").want(t, 0, "bound cards: "+row.names+" (policy at "+commit[:10]+")")
			if message := fix.message(fix.batch, "HEAD"); strings.Contains(message, "Card: T-1") != (row.names == "T-1") {
				t.Errorf("message %q", message)
			}
		})
	}
}

// A bound card cards.id does not match would be dropped from the line: refused, unless the call
// leaves the bound cards.
func TestBatchAddRefusesABoundCardThePolicyCannotRead(t *testing.T) {
	fix := newBatchFixtureWith(t, batchKeys)
	fix.slice("one", []string{"T-1"}, sliceCommit{"one: work", map[string]string{"one.txt": "1\n"}})
	fix.bind("one", "OLD-1")
	fix.add("one").want(t, 2, "OLD-1, which is no card ID", "--no-binding-defaults")
	fix.add("one", "--no-binding-defaults").want(t, 0, "bound cards: none (policy at ")
}

// A project without a card policy on cards.branch gathers slices all the same, its commits' lines
// as written.
func TestBatchAddWithoutACardPolicy(t *testing.T) {
	fix := newBatchFixtureWith(t, batchKeys)
	fix.policy(`{"jackstay_schema": 6, ` + batchKeys + `}`)
	fix.slice("one", nil, sliceCommit{"one: work\n\nCard: ANY-1", map[string]string{"one.txt": "1\n"}})
	got := fix.add("one", "--no-binding-defaults")
	got.want(t, 0)
	if message := fix.message(fix.batch, "HEAD"); strings.Contains(got.stdout, "bound cards:") || !strings.Contains(message, "\nCard: ANY-1\n") {
		t.Errorf("stdout %q, message %q", got.stdout, message)
	}
}

// A batch needs no jst batch new: a worktree a harness made with git, whose first commit is
// `Batch: NAME`, takes members and is shown.
func TestABatchInAWorktreeMadeWithoutJst(t *testing.T) {
	fix := newBatchFixtureWith(t, batchKeys)
	fix.slice("one", []string{"T-1"}, sliceCommit{"one: work", map[string]string{"one.txt": "1\n"}})
	place := filepath.Join(fix.base, "harness")
	fix.git(fix.root, "worktree", "add", "-q", "-b", "gathered", place, "origin/main")
	fix.git(place, "commit", "-q", "--allow-empty", "-m", "Batch: gathered")
	fix.in(place, runBatchAdd, "one").want(t, 0, "bound cards: T-1 (policy at ", "added to batch gathered")
	fix.in(place, runBatchShow).want(t, 0, "one", "T-1")
}
