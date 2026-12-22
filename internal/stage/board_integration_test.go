//go:build integration

package stage

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/cardbinding"
	"github.com/zima-oss/jackstay/internal/cli"
	"github.com/zima-oss/jackstay/internal/gitcli"
	"github.com/zima-oss/jackstay/internal/landed"
	"github.com/zima-oss/jackstay/internal/testrepo"
)

var update = flag.Bool("update", false, "write the golden files anew")

const settings = `{"jackstay_schema": 6, "cards": {"dir": "docs/cards", "id": "T-[0-9]+", "unit": "pr", "since": "2026-01-01"}}`

func card(fields string) string { return "---\n{" + fields + "}\n---\n" }

// bind binds branch to cards, as a start of it does.
func bind(repo *testrepo.Repo, branch string, ids ...string) {
	repo.T.Helper()
	if err := cardbinding.Set(context.Background(), gitcli.Git{Dir: repo.Root}, branch, ids); err != nil {
		repo.T.Fatal(err)
	}
}

// branch makes a branch off main, bound to cards, in a worktree, whose path it gives.
func branch(repo *testrepo.Repo, name string, ids ...string) string {
	repo.T.Helper()
	folder := filepath.Join(filepath.Dir(repo.Root), "w-"+name)
	repo.Git("worktree", "add", "-q", "-b", name, folder, "main")
	bind(repo, name, ids...)
	return folder
}

func commit(repo *testrepo.Repo, folder string, files map[string]string, message string) {
	repo.T.Helper()
	for name, content := range files {
		place := filepath.Join(folder, name)
		if err := os.MkdirAll(filepath.Dir(place), 0o750); err != nil {
			repo.T.Fatal(err)
		}
		if err := os.WriteFile(place, []byte(content), 0o600); err != nil {
			repo.T.Fatal(err)
		}
	}
	repo.GitIn(folder, "add", "-A")
	repo.GitIn(folder, "commit", "-q", "-m", message)
}

// fixture is a repository whose main has stage S's cards T-1 (active, closed by a landing), T-2
// (verified), T-3 (ready, after T-1), T-4 (ready, after T-1; its bound branch b-4 checked out, where
// the card says done), T-5 (ready, after T-4), T-6 (active, its bound branch b-6 checked out and a
// member of batch bat) and T-9 (blocked), and T-7 of another stage; T-8 of stage S is only on the
// bound branch b-8, which no worktree holds.
func fixture(t *testing.T) *testrepo.Repo {
	t.Helper()
	repo := testrepo.New(t, map[string]string{
		"jackstay.json":           settings,
		"docs/cards/T-1-one.md":   card(`"state": "active", "stage": "S", "title": "One"`),
		"docs/cards/T-2-two.md":   card(`"state": "verified", "stage": "S", "depends_on": ["T-1"]`) + "# Two\n",
		"docs/cards/T-3-three.md": card(`"state": "ready", "stage": "S", "depends_on": ["T-1"], "title": "Three"`),
		"docs/cards/T-4-four.md":  card(`"state": "ready", "stage": "S", "depends_on": ["T-1"], "title": "Four"`),
		"docs/cards/T-5-five.md":  card(`"state": "ready", "stage": "S", "depends_on": ["T-4"], "title": "Five"`),
		"docs/cards/T-6-six.md":   card(`"state": "active", "stage": "S", "title": "Six"`),
		"docs/cards/T-7-seven.md": card(`"state": "ready", "stage": "other", "title": "Seven"`),
		"docs/cards/T-9-nine.md": card(`"state": "blocked", "stage": "S", "title": "Nine", ` +
			`"blocked_on": {"owner": "Keep the old format?", "since": "2026-01-01"}`),
	})
	commit(repo, repo.Root, map[string]string{"src/one.txt": "one\n"}, "One\n\nCard: T-1 (closes)")
	commit(repo, repo.Root, map[string]string{"src/two.txt": "two\n"}, "Two\n\nCard: T-2")

	four := branch(repo, "b-4", "T-4")
	commit(repo, four, map[string]string{"docs/cards/T-4-four.md": card(`"state": "done", "stage": "S", "title": "Four"`)}, "Four\n\nCard: T-4 (closes)")
	six := branch(repo, "b-6", "T-6")
	commit(repo, six, map[string]string{"src/six.txt": "six\n"}, "Six\n\nCard: T-6")
	tip := strings.TrimSpace(repo.Git("rev-parse", "b-6"))
	batch := branch(repo, "bat")
	repo.GitIn(batch, "commit", "-q", "--allow-empty", "-m", "Batch: bat")
	commit(repo, batch, map[string]string{"src/six.txt": "six\n"}, "Six\n\nCard: T-6\nBatch-member: b-6@"+tip)
	eight := branch(repo, "b-8", "T-8")
	commit(repo, eight, map[string]string{"docs/cards/T-8-eight.md": card(`"state": "ready", "stage": "S", "title": "Eight"`)}, "New\n\nCard: T-8")
	repo.Git("worktree", "remove", eight)
	return repo
}

// jst runs a command of the table and gives its exit status, stdout and stderr.
func jst(args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := cli.Dispatch(args, nil, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

// decoded is what jst prints as JSON, read into into; it must exit 0.
func decoded(t *testing.T, into any, args ...string) {
	t.Helper()
	code, stdout, stderr := jst(append(args, "--json")...)
	if code != 0 {
		t.Fatalf("jst %v: exit %d: %s", args, code, stderr)
	}
	if err := json.Unmarshal([]byte(stdout), into); err != nil {
		t.Fatalf("jst %v: %v\n%s", args, err, stdout)
	}
}

func ids(rows []Row) string {
	var found []string
	for _, row := range rows {
		found = append(found, row.ID)
	}
	return strings.Join(found, ",")
}

func TestStageShowGolden(t *testing.T) {
	golden, err := filepath.Abs(filepath.Join("testdata", "show.json"))
	if err != nil {
		t.Fatal(err)
	}
	repo := fixture(t)
	code, stdout, stderr := jst("stage", "show", "S", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	got := strings.ReplaceAll(stdout, filepath.Dir(repo.Root), "<BASE>")
	if *update {
		if err := os.WriteFile(golden, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatalf("stage show --json differs from %s (go test -tags integration ./internal/stage -update):\n%s", golden, got)
	}
}

func TestStageShowText(t *testing.T) {
	fixture(t)
	code, stdout, stderr := jst("stage", "show", "S")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	for _, want := range []string{"stage S: 7 cards, read from refs/heads/main (", "\nnext: T-3, T-4 (held by b-4)\n",
		"\nblocked: T-9 (owner: Keep the old format?)\n", "  bat  ", "1, closed by "} {
		if !strings.Contains(stdout, want) {
			t.Errorf("no %q in:\n%s", want, stdout)
		}
	}
}

// A held card is listed with who holds it, and --free leaves it out. T-5 waits for T-4, which is
// done on its unlanded branch alone; T-8 has a file only on a bound branch.
func TestNextListsAHeldCardWithItsHolder(t *testing.T) {
	repo := fixture(t)
	var ready Ready
	decoded(t, &ready, "cards", "next", "--stage", "S")
	holder := []Holder{{Branch: "b-4", Worktree: filepath.Join(filepath.Dir(repo.Root), "w-b-4")}}
	if ids(ready.Cards) != "T-3,T-4" || !reflect.DeepEqual(ready.Cards[1].HeldBy, holder) || len(ready.Cards[0].HeldBy) != 0 || ready.Cards[0].Wave != 2 {
		t.Errorf("next of S: %+v", ready.Cards)
	}
	for _, row := range []struct {
		args []string
		want string
	}{
		{[]string{"cards", "next"}, "T-7,T-3,T-4"},
		{[]string{"cards", "next", "--free"}, "T-7,T-3"},
		{[]string{"cards", "next", "--free", "--stage", "S"}, "T-3"},
	} {
		var ready Ready
		decoded(t, &ready, row.args...)
		if ids(ready.Cards) != row.want {
			t.Errorf("jst %v: %s, want %s", row.args, ids(ready.Cards), row.want)
		}
	}
	code, stdout, _ := jst("cards", "next")
	if code != 0 || !strings.Contains(stdout, "b-4 in "+holder[0].Worktree) {
		t.Errorf("exit %d:\n%s", code, stdout)
	}
	bind(repo, "b-6", "T-6", "T-3")
	code, stdout, stderr := jst("cards", "next", "--stage", "S", "--free")
	if code != 0 || !strings.HasPrefix(stdout, "no free ready card on refs/heads/main (") {
		t.Errorf("none: exit %d: %s%s", code, stdout, stderr)
	}
	var none map[string]any
	decoded(t, &none, "cards", "next", "--stage", "S", "--free")
	if list, isList := none["cards"].([]any); !isList || len(list) != 0 {
		t.Errorf("none as JSON: %v", none)
	}
}

func TestCardsShow(t *testing.T) {
	repo := fixture(t)
	repo.Git("branch", "a-4", "main")
	bind(repo, "a-4", "T-4")
	var four Detail
	decoded(t, &four, "cards", "show", "T-4")
	// main says ready; the branch that says done is not read.
	if four.State != "ready" || four.Source != "cards.branch" || strings.Join(four.Branches, ",") != "a-4,b-4" ||
		len(four.HeldBy) != 1 || four.HeldBy[0].Branch != "b-4" || four.File != "docs/cards/T-4-four.md" {
		t.Errorf("T-4: %+v", four)
	}
	var matter map[string]any
	if err := json.Unmarshal(four.FrontMatter, &matter); err != nil || matter["title"] != "Four" || len(matter) != 4 {
		t.Errorf("T-4's front matter: %v (%v)", matter, err)
	}
	var eight Detail
	decoded(t, &eight, "cards", "show", "T-8")
	if eight.Source != "branch b-8" || eight.Title != "Eight" || strings.Join(eight.Branches, ",") != "b-8" || len(eight.HeldBy) != 0 {
		t.Errorf("T-8, only on a bound branch: %+v", eight)
	}
	if tip := repo.Git("rev-parse", "b-8"); eight.Ref != "refs/heads/b-8" || eight.Commit != tip {
		t.Errorf("T-8 was read at %s %s, not b-8's tip %s", eight.Ref, eight.Commit, tip)
	}
	if main := repo.Git("rev-parse", "main"); four.Ref != "refs/heads/main" || four.Commit != main {
		t.Errorf("T-4 was read at %s %s, not main's tip %s", four.Ref, four.Commit, main)
	}
	if _, stdout, _ := jst("cards", "show", "T-8"); !strings.Contains(stdout, "source      branch b-8 (refs/heads/b-8, "+eight.Commit[:10]+")\n") {
		t.Errorf("T-8's source:\n%s", stdout)
	}
	var shown Shown
	decoded(t, &shown, "stage", "show", "S")
	if ids(shown.Cards) != "T-1,T-2,T-3,T-4,T-5,T-6,T-9" {
		t.Errorf("the stage: %s", ids(shown.Cards))
	}
	var six Detail
	decoded(t, &six, "cards", "show", "T-6")
	if strings.Join(six.Batches, ",") != "bat" {
		t.Errorf("T-6's batches: %v", six.Batches)
	}
	var one Detail
	decoded(t, &one, "cards", "show", "T-1")
	if len(one.Landings) != 1 || !one.Landings[0].Closes || one.Landings[0].Reverted || one.ClosedBy != one.Landings[0].Hash || one.ClosedBy == "" {
		t.Errorf("T-1's landings: %+v", one)
	}
	// A revert cancels the closing landing: the card is open, and T-3 waits for it again.
	repo.Commit("Revert\n\nThis reverts commit "+one.ClosedBy+".\n\nCard: none (it broke)", nil)
	decoded(t, &one, "cards", "show", "T-1")
	var again struct {
		ClosedBy string `json:"closed_by"`
	}
	decoded(t, &again, "cards", "show", "T-1")
	if !one.Landings[0].Reverted || again.ClosedBy != "" {
		t.Errorf("T-1 after a revert: %+v", one)
	}
	var ready Ready
	decoded(t, &ready, "cards", "next", "--stage", "S")
	if ids(ready.Cards) != "" {
		t.Errorf("next after the revert: %s", ids(ready.Cards))
	}
	code, stdout, stderr := jst("cards", "show", "T-4")
	for _, want := range []string{"T-4  Four\n", "bound to    a-4, b-4\n", "held by     b-4 in ", "source      cards.branch (refs/heads/main, "} {
		if code != 0 || !strings.Contains(stdout, want) {
			t.Errorf("exit %d, no %q in:\n%s%s", code, want, stdout, stderr)
		}
	}
}

// A card only on several bound branches is read from the one that holds it.
func TestCardsShowReadsTheHoldingBranchFirst(t *testing.T) {
	repo := fixture(t)
	repo.Git("branch", "a-8", "b-8")
	bind(repo, "a-8", "T-8")
	holder := branch(repo, "z-8", "T-8")
	commit(repo, holder, map[string]string{"docs/cards/T-8-eight.md": card(`"state": "active", "stage": "S"`)}, "Eight\n\nCard: T-8")
	var eight Detail
	decoded(t, &eight, "cards", "show", "T-8")
	if eight.Source != "branch z-8" || eight.State != "active" {
		t.Errorf("T-8: %+v", eight)
	}
	// Of two holders the first by branch name, wherever its worktree is.
	repo.Git("worktree", "add", "-q", "-b", "y-8", filepath.Join(filepath.Dir(repo.Root), "w-zz"), "b-8")
	bind(repo, "y-8", "T-8")
	decoded(t, &eight, "cards", "show", "T-8")
	if eight.Source != "branch y-8" {
		t.Errorf("T-8, held by y-8 and z-8: %s", eight.Source)
	}
}

func TestRefusals(t *testing.T) {
	repo := fixture(t)
	for _, row := range []struct {
		args []string
		want string
	}{
		{[]string{"stage", "show", "R9"}, "the stages there: S, other"},
		{[]string{"cards", "next", "--stage", "R9"}, "the stages there: S, other"},
		{[]string{"cards", "show", "T-99"}, "T-99 has no card file on refs/heads/main"},
		{[]string{"cards", "show", "X-1"}, "X-1 is not a card ID"},
		{[]string{"stage", "show"}, "usage: jst stage show"},
		{[]string{"stage", "show", "S", "--all"}, "--all is not an option"},
		{[]string{"cards", "next", "T-1"}, "usage: jst cards next"},
		{[]string{"cards", "next", "--stage"}, "--stage needs a value"},
		{[]string{"cards", "show", "T-1", "T-2"}, "usage: jst cards show"},
	} {
		if code, stdout, stderr := jst(row.args...); code != 2 || stdout != "" || !strings.Contains(stderr, row.want) {
			t.Errorf("jst %v: exit %d, %s%s", row.args, code, stdout, stderr)
		}
	}
	// A binding that cannot be read is named, never read as none.
	place, err := cardbinding.Path(context.Background(), gitcli.Git{Dir: repo.Root}, "b-4")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(place, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"stage", "show", "S"}, {"cards", "next"}, {"cards", "show", "T-1"}} {
		if code, _, stderr := jst(args...); code != 2 || !strings.Contains(stderr, place) {
			t.Errorf("jst %v with a broken binding: exit %d, %s", args, code, stderr)
		}
	}
}

func TestACycleExits1(t *testing.T) {
	repo := fixture(t)
	commit(repo, repo.Root, map[string]string{
		"docs/cards/T-1-one.md": card(`"state": "done", "stage": "S", "depends_on": ["T-2"]`),
	}, "Loop\n\nCard: T-1")
	code, stdout, stderr := jst("stage", "show", "S")
	if code != 1 || !strings.Contains(stderr, "cycle: T-1, T-2") || !strings.Contains(stdout, "T-6") || strings.Contains(stdout, "next:") {
		t.Errorf("stage show: exit %d, %s\n%s", code, stderr, stdout)
	}
	if code, stdout, stderr := jst("cards", "next"); code != 1 || stdout != "" || !strings.Contains(stderr, "cycle: T-1, T-2") {
		t.Errorf("cards next: exit %d, %s\n%s", code, stderr, stdout)
	}
	var ready Ready
	if code, stdout, _ := jst("cards", "next", "--json"); code != 1 || json.Unmarshal([]byte(stdout), &ready) != nil ||
		strings.Join(ready.Cycle, ",") != "T-1,T-2" {
		t.Errorf("cards next --json: exit %d\n%s", code, stdout)
	}
	if code, _, stderr := jst("cards", "next", "--stage", "other"); code != 0 {
		t.Errorf("a stage beside the cycle: exit %d, %s", code, stderr)
	}
	if code, _, stderr := jst("cards", "show", "T-1"); code != 0 {
		t.Errorf("cards show: exit %d, %s", code, stderr)
	}
}

func TestAProjectWithoutCards(t *testing.T) {
	testrepo.New(t, map[string]string{"jackstay.json": `{"jackstay_schema": 6}`})
	for _, args := range [][]string{{"stage", "show", "S"}, {"cards", "next"}, {"cards", "show", "T-1"}} {
		if code, stdout, stderr := jst(args...); code != 2 || stdout != "" || !strings.Contains(stderr, "has no `cards` section") {
			t.Errorf("jst %v: exit %d, %s%s", args, code, stdout, stderr)
		}
	}
}

// The commands read one copy of cards.branch, the one `jst cards` reads: the local branch when it is
// ahead of the remote's, the remote's when they went apart.
func TestTheCommandsAgreeOnTheCopyOfCardsBranch(t *testing.T) {
	repo := testrepo.New(t, map[string]string{"jackstay.json": settings,
		"docs/cards/T-1-one.md": card(`"state": "ready", "stage": "S"`)})
	base := repo.Git("rev-parse", "HEAD")
	repo.Git("remote", "add", "origin", repo.Root)
	repo.Git("update-ref", "refs/remotes/origin/main", base)
	agree := func(what, want, subject string) {
		t.Helper()
		var listed []struct {
			Card   string         `json:"card"`
			Landed []landed.Entry `json:"landed"`
		}
		decoded(t, &listed, "cards", "--stage", "S")
		var names []string
		for _, one := range listed {
			names = append(names, one.Card)
		}
		var shown Shown
		decoded(t, &shown, "stage", "show", "S")
		var ready Ready
		decoded(t, &ready, "cards", "next")
		if got := strings.Join(names, ","); got != want || ids(shown.Cards) != want || ids(ready.Cards) != want {
			t.Errorf("%s: jst cards %s, stage show %s, cards next %s, want %s", what, got, ids(shown.Cards), ids(ready.Cards), want)
		}
		var detail Detail
		decoded(t, &detail, "cards", "show", "T-1")
		if len(detail.Landings) != 1 || detail.Landings[0].Subject != subject || len(listed[0].Landed) != 1 || listed[0].Landed[0].Subject != subject {
			t.Errorf("%s: cards show %+v, jst cards %+v, want %q landed", what, detail.Landings, listed[0].Landed, subject)
		}
	}
	repo.Commit("local\n\nCard: T-1", map[string]string{"docs/cards/T-2-two.md": card(`"state": "ready", "stage": "S"`)})
	agree("local ahead", "T-1,T-2", "local")
	repo.Git("checkout", "-q", "--detach", base)
	apart := repo.Commit("remote\n\nCard: T-1", map[string]string{"docs/cards/T-3-three.md": card(`"state": "ready", "stage": "S"`)})
	repo.Git("update-ref", "refs/remotes/origin/main", apart)
	agree("gone apart", "T-1,T-3", "remote")

	// The checkout's files, committed or not, are not read: only cards.branch's.
	repo.Write(map[string]string{"docs/cards/T-1-one.md": card(`"state": "done"`), "jackstay.json": strings.Replace(settings, "T-", "X-", 1)})
	var shown Shown
	decoded(t, &shown, "stage", "show", "S")
	if ids(shown.Cards) != "T-1,T-3" || shown.Commit != apart || shown.Ref != "refs/remotes/origin/main" {
		t.Errorf("with other files in the checkout: %+v", shown)
	}
}

// What a snapshot on cards.branch keeps counts as landed, the checkout's own snapshots do not.
func TestLandingsOfASnapshotOnCardsBranch(t *testing.T) {
	snapshot := `{"format": "jackstay-cards-snapshot", "version": 1, "entries": [{"card": "T-1", "kind": "landed", "closes": true,` +
		` "author_date": "2026-01-01", "author": "t", "subject": "Before", "pr": 7, "hash_then": "1234567890abcdef"}]}`
	repo := testrepo.New(t, map[string]string{
		"jackstay.json":                         strings.Replace(settings, `"unit"`, `"snapshots": "docs/snapshots", "unit"`, 1),
		"docs/cards/T-1-one.md":                 card(`"state": "active", "stage": "S"`),
		"docs/snapshots/landed-2026-01-02.json": snapshot,
	})
	repo.Write(map[string]string{"docs/snapshots/landed-2026-01-03.json": strings.Replace(snapshot, `"pr": 7`, `"pr": 8`, 1)})
	var one Detail
	decoded(t, &one, "cards", "show", "T-1")
	if len(one.Landings) != 1 || one.ClosedBy != "1234567890abcdef" || !strings.Contains(one.Landings[0].Source, "landed-2026-01-02.json") {
		t.Errorf("T-1: %+v", one)
	}
}

// tree is every file under folder with its content, the worktrees' index included.
func tree(t *testing.T, folder string) map[string]string {
	t.Helper()
	found := map[string]string{}
	err := filepath.WalkDir(folder, func(place string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		found[place] = entry.Type().String()
		if entry.Type().IsRegular() {
			data, err := os.ReadFile(place)
			if err != nil {
				return err
			}
			found[place] = string(data)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// The three commands change no file of the work trees or of .git (its config, refs and jackstay's
// folder among them) and ask no remote: origin's address runs a command that leaves a mark.
func TestTheCommandsOnlyReadAndAskNoRemote(t *testing.T) {
	repo := fixture(t)
	base := filepath.Dir(repo.Root)
	mark := filepath.Join(t.TempDir(), "asked")
	repo.Git("config", "protocol.ext.allow", "always")
	repo.Git("remote", "add", "origin", "ext::touch "+mark)
	before := tree(t, base)
	for _, args := range [][]string{{"stage", "show", "S"}, {"stage", "show", "S", "--json"}, {"cards", "next"}, {"cards", "next", "--free"},
		{"cards", "show", "T-4"}, {"cards", "show", "T-8", "--json"}} {
		if code, _, stderr := jst(args...); code != 0 {
			t.Fatalf("jst %v: exit %d: %s", args, code, stderr)
		}
	}
	after := tree(t, base)
	for place, content := range after {
		if before[place] != content {
			t.Errorf("%s was written", place)
		}
	}
	if len(after) != len(before) {
		t.Errorf("%d files, %d before", len(after), len(before))
	}
	if _, err := os.Stat(mark); err == nil {
		t.Error("the remote was asked")
	}
	ask := exec.Command("git", "-C", repo.Root, "ls-remote", "origin")
	ask.Stdout, ask.Stderr = io.Discard, io.Discard
	_ = ask.Run() // it fails: touch is no server
	if _, err := os.Stat(mark); err != nil {
		t.Fatalf("asking the remote leaves no mark, so this test sees nothing: %v", err)
	}
}

// A closing landing closes a card whose file still says ready, until a revert cancels it.
func TestAReadyCardThatLandedClosedIsNotNext(t *testing.T) {
	repo := testrepo.New(t, map[string]string{"jackstay.json": settings,
		"docs/cards/T-1-one.md": card(`"state": "ready", "stage": "S"`),
		"docs/cards/T-2-two.md": card(`"state": "blocked", "stage": "S", "blocked_on": {"card": "T-1"}`)})
	hash := repo.Commit("Both\n\nCard: T-1 (closes), T-2 (closes)", nil)
	check := func(what, next, blocked string) {
		t.Helper()
		var ready Ready
		decoded(t, &ready, "cards", "next")
		var shown Shown
		decoded(t, &shown, "stage", "show", "S")
		if ids(ready.Cards) != next || strings.Join(shown.Next, ",") != next || strings.Join(shown.Blocked, ",") != blocked {
			t.Errorf("%s: cards next %q, stage show next %v blocked %v, want %q and %q", what, ids(ready.Cards), shown.Next, shown.Blocked, next, blocked)
		}
	}
	check("landed", "", "")
	repo.Commit("Back\n\nThis reverts commit "+hash+".\n\nCard: none (it broke)", nil)
	check("reverted", "T-1", "T-2")
}

// In a partial clone a file git does not have yet is reported; git does not fetch it from the
// remote, whose address here leaves a mark when it is asked.
func TestAMissingBlobIsReportedNotFetched(t *testing.T) {
	for missing, content := range map[string]string{
		"docs/cards/T-1-one.md": card(`"state": "active", "stage": "S"`),
		"jackstay.json":         strings.Replace(settings, "{", "{ ", 1),
	} {
		t.Run(missing, func(t *testing.T) {
			repo := testrepo.New(t, map[string]string{"jackstay.json": settings,
				"docs/cards/T-1-one.md": card(`"state": "ready", "stage": "S"`)})
			repo.Git("config", "uploadpack.allowFilter", "true")
			clone, mark := filepath.Join(t.TempDir(), "clone"), filepath.Join(t.TempDir(), "asked")
			repo.Git("clone", "-q", "--filter=blob:none", "file://"+repo.Root, clone)
			repo.Commit("later", map[string]string{missing: content})
			repo.GitIn(clone, "fetch", "-q", "origin")
			repo.GitIn(clone, "config", "protocol.ext.allow", "always")
			repo.GitIn(clone, "remote", "set-url", "origin", "ext::touch "+mark)
			t.Chdir(clone)
			for _, args := range [][]string{{"stage", "show", "S"}, {"cards", "next"}, {"cards", "show", "T-1"}} {
				if code, stdout, stderr := jst(args...); code != 2 || stdout != "" || !strings.Contains(stderr, missing) {
					t.Errorf("jst %v: exit %d, %s%s", args, code, stdout, stderr)
				}
				if _, err := os.Stat(mark); err == nil {
					t.Fatalf("jst %v asked the remote", args)
				}
			}
			ask := exec.Command("git", "-C", clone, "show", "origin/main:"+missing)
			_ = ask.Run() // it fails: touch is no server
			if _, err := os.Stat(mark); err != nil {
				t.Fatalf("git's own lazy fetch leaves no mark, so this test sees nothing: %v", err)
			}
		})
	}
}

// A shallow clone lacks the history that says which cards landed: the commands refuse, and complete
// nothing themselves.
func TestAShallowCloneIsRefused(t *testing.T) {
	repo := testrepo.New(t, map[string]string{"jackstay.json": settings,
		"docs/cards/T-1-one.md": card(`"state": "ready", "stage": "S"`)})
	repo.Commit("One\n\nCard: T-1 (closes)", nil)
	repo.Commit("Two\n\nCard: none (later)", nil)
	clone := filepath.Join(t.TempDir(), "clone")
	repo.Git("clone", "-q", "--depth=1", "file://"+repo.Root, clone)
	t.Chdir(clone)
	for _, args := range [][]string{{"stage", "show", "S"}, {"cards", "next"}, {"cards", "show", "T-1"}} {
		if code, stdout, stderr := jst(args...); code != 2 || stdout != "" || !strings.Contains(stderr, "shallow") || !strings.Contains(stderr, "git fetch --unshallow") {
			t.Errorf("jst %v: exit %d, %s%s", args, code, stdout, stderr)
		}
	}
	if still := repo.GitIn(clone, "rev-parse", "--is-shallow-repository"); still != "true" {
		t.Errorf("shallow: %s", still)
	}
	repo.GitIn(clone, "fetch", "-q", "--unshallow")
	var ready Ready
	decoded(t, &ready, "cards", "next")
	if len(ready.Cards) != 0 {
		t.Errorf("with its history: next %s", ids(ready.Cards))
	}
}

// A batch branch git cannot look up is an error, not a batch that is gone; a commit whose subject
// only looks like a batch's is none.
func TestAFailedBatchLookupIsAnError(t *testing.T) {
	repo := fixture(t)
	repo.GitIn(filepath.Join(filepath.Dir(repo.Root), "w-b-6"), "commit", "-q", "--allow-empty", "-m", "Batch: fix: a..b")
	where, checkout, err := here()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Read(context.Background(), where, checkout); err != nil {
		t.Fatalf("a subject that names no branch: %v", err)
	}
	where.Git = filepath.Join(t.TempDir(), "git")
	script := "#!/bin/sh\ncase \"$*\" in\n*'refs/heads/bat^{commit}' | show-ref*refs/heads/bat) echo 'disk trouble' >&2; exit 128 ;;\nesac\nexec git \"$@\"\n"
	if err := os.WriteFile(where.Git, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(context.Background(), where, checkout); err == nil || !strings.Contains(err.Error(), "disk trouble") {
		t.Errorf("a failed lookup: %v", err)
	}
}
