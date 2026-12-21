//go:build integration

package stage

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/testrepo"
)

var update = flag.Bool("update", false, "write the golden files anew")

const settings = `{"jackstay_schema": 6, "cards": {"dir": "docs/cards", "id": "T-[0-9]+", "unit": "pr", "since": "2026-01-01"}}`

func card(fields string) string { return "---\n{" + fields + "}\n---\n" }

// fixture is a repository whose main has stage S's cards T-1 (done, closed by a landing), T-2
// (verified), T-3 (ready, after T-1), T-4 (ready on main; blocked on the unlanded bound branch b-4,
// checked out), T-5 (ready, after T-3), T-6 (active, its bound branch b-6 checked out and a member
// of batch bat) and T-7 of another stage; and T-8 of stage S only on the bound branch b-8, which no
// worktree holds.
func fixture(t *testing.T) *testrepo.Repo {
	t.Helper()
	repo := testrepo.New(t, map[string]string{
		"jackstay.json":           settings,
		"docs/cards/T-1-one.md":   card(`"state": "done", "stage": "S", "title": "One"`),
		"docs/cards/T-2-two.md":   card(`"state": "verified", "stage": "S", "depends_on": ["T-1"]`) + "# Two\n",
		"docs/cards/T-3-three.md": card(`"state": "ready", "stage": "S", "depends_on": ["T-1"], "title": "Three"`),
		"docs/cards/T-4-four.md":  card(`"state": "ready", "stage": "S", "title": "Four"`),
		"docs/cards/T-5-five.md":  card(`"state": "ready", "stage": "S", "depends_on": ["T-3"], "title": "Five"`),
		"docs/cards/T-6-six.md":   card(`"state": "active", "stage": "S", "title": "Six"`),
		"docs/cards/T-7-seven.md": card(`"state": "ready", "stage": "other", "title": "Seven"`),
	})
	commit(repo, repo.Root, map[string]string{"src/one.txt": "one\n"}, "One\n\nCard: T-1 (closes)")
	commit(repo, repo.Root, map[string]string{"src/two.txt": "two\n"}, "Two\n\nCard: T-2")
	base := filepath.Dir(repo.Root)

	four := filepath.Join(base, "w-4")
	repo.Git("worktree", "add", "-q", "-b", "b-4", four, "main")
	repo.Git("config", "branch.b-4.jstCard", "T-4")
	commit(repo, four, map[string]string{"docs/cards/T-4-four.md": card(`"state": "blocked", "stage": "S", "title": "Four", ` +
		`"blocked_on": {"owner": "Keep the old format?", "since": "2026-01-01", "was": "ready"}`)}, "Ask\n\nCard: T-4")

	six := filepath.Join(base, "w-6")
	repo.Git("worktree", "add", "-q", "-b", "b-6", six, "main")
	repo.Git("config", "branch.b-6.jstCard", "T-6")
	commit(repo, six, map[string]string{"src/six.txt": "six\n"}, "Six\n\nCard: T-6")
	tip := strings.TrimSpace(repo.Git("rev-parse", "b-6"))

	batch := filepath.Join(base, "w-bat")
	repo.Git("worktree", "add", "-q", "-b", "bat", batch, "main")
	repo.GitIn(batch, "commit", "-q", "--allow-empty", "-m", "Batch: bat")
	commit(repo, batch, map[string]string{"src/six.txt": "six\n"}, "Six\n\nCard: T-6\nBatch-member: b-6@"+tip)

	eight := filepath.Join(base, "w-8")
	repo.Git("worktree", "add", "-q", "-b", "b-8", eight, "main")
	repo.Git("config", "branch.b-8.jstCard", "T-8")
	commit(repo, eight, map[string]string{"docs/cards/T-8-eight.md": card(`"state": "active", "stage": "S", "title": "Eight"`)}, "New\n\nCard: T-8")
	repo.Git("worktree", "remove", eight)
	return repo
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

func run(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := runShow(args, nil, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestStageShowGolden(t *testing.T) {
	golden, err := filepath.Abs(filepath.Join("testdata", "show.json"))
	if err != nil {
		t.Fatal(err)
	}
	repo := fixture(t)
	code, stdout, stderr := run(t, "S", "--json")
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

func TestStageShowOverlaysTheBoundBranchesCopies(t *testing.T) {
	fixture(t)
	_, stdout, _ := run(t, "S", "--json")
	var shown Shown
	if err := json.Unmarshal([]byte(stdout), &shown); err != nil {
		t.Fatal(err)
	}
	rows := map[string]Row{}
	for _, row := range shown.Cards {
		rows[row.ID] = row
	}
	if _, has := rows["T-7"]; has || len(rows) != 7 {
		t.Fatalf("stage S has T-1 to T-6 and T-8, got %v", shown.Cards)
	}
	// main says ready; the unlanded bound branch's copy says blocked.
	if four := rows["T-4"]; four.State != "blocked" || four.From != "b-4" || len(four.HeldBy) != 1 || four.HeldBy[0].Branch != "b-4" {
		t.Errorf("T-4: %+v", four)
	}
	if eight := rows["T-8"]; eight.State != "active" || eight.From != "b-8" || eight.HeldBy != nil || eight.File != "docs/cards/T-8-eight.md" {
		t.Errorf("T-8, only on a bound branch with no worktree: %+v", eight)
	}
	if six := rows["T-6"]; six.From != "cards.branch" || len(six.Batches) != 1 || six.Batches[0] != "bat" || len(six.HeldBy) != 1 {
		t.Errorf("T-6: %+v", six)
	}
	if one := rows["T-1"]; one.Landings != 1 || one.ClosedBy == "" || rows["T-2"].Landings != 1 || rows["T-2"].ClosedBy != "" {
		t.Errorf("landings: T-1 %+v, T-2 %+v", one, rows["T-2"])
	}
	if rows["T-2"].Title != "Two" {
		t.Errorf("T-2's title is its heading: %q", rows["T-2"].Title)
	}
	waves := map[string]int{}
	for id, row := range rows {
		waves[id] = row.Wave
	}
	if waves["T-1"] != 1 || waves["T-3"] != 2 || waves["T-5"] != 3 || waves["T-2"] != 2 {
		t.Errorf("waves %v", waves)
	}
	if strings.Join(shown.Next, ",") != "T-3" || strings.Join(shown.Blocked, ",") != "T-4" {
		t.Errorf("next %v, blocked %v", shown.Next, shown.Blocked)
	}
}

func TestStageShowText(t *testing.T) {
	fixture(t)
	code, stdout, stderr := run(t, "S")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	for _, want := range []string{"stage S: 7 cards, cards.branch read from refs/heads/main", "next: T-3",
		"blocked: T-4 (owner: Keep the old format?)", "bat", "closed by "} {
		if !strings.Contains(stdout, want) {
			t.Errorf("no %q in:\n%s", want, stdout)
		}
	}
}

func TestALandedOrOverwrittenBranchCopyDoesNotOverlay(t *testing.T) {
	repo := fixture(t)
	// b-3 changed T-3 and was merged into main: its tip is the merge base, so main's copy stands
	// once main moves the card on.
	three := filepath.Join(filepath.Dir(repo.Root), "w-3")
	repo.Git("worktree", "add", "-q", "-b", "b-3", three, "main")
	repo.Git("config", "branch.b-3.jstCard", "T-3")
	commit(repo, three, map[string]string{"docs/cards/T-3-three.md": card(`"state": "active", "stage": "S", "depends_on": ["T-1"]`)}, "Start\n\nCard: T-3")
	repo.Git("merge", "-q", "--no-ff", "-m", "Three\n\nCard: T-3", "b-3")
	commit(repo, repo.Root, map[string]string{"docs/cards/T-3-three.md": card(`"state": "done", "stage": "S", "depends_on": ["T-1"]`)}, "Done\n\nCard: T-3")
	// b-5 changed T-5, landed as a squash (the same file on main), then main moved it on: both sides
	// changed it since their merge base, and main's copy stands.
	five := filepath.Join(filepath.Dir(repo.Root), "w-5")
	repo.Git("worktree", "add", "-q", "-b", "b-5", five, "main")
	repo.Git("config", "branch.b-5.jstCard", "T-5")
	finished := card(`"state": "done", "stage": "S", "depends_on": ["T-3"]`)
	commit(repo, five, map[string]string{"docs/cards/T-5-five.md": finished}, "Five\n\nCard: T-5 (closes)")
	commit(repo, repo.Root, map[string]string{"docs/cards/T-5-five.md": finished}, "Five (#9)\n\nCard: T-5 (closes)")
	commit(repo, repo.Root, map[string]string{"docs/cards/T-5-five.md": card(`"state": "verified", "stage": "S", "depends_on": ["T-3"]`)}, "Verify\n\nCard: T-5")
	_, stdout, _ := run(t, "S", "--json")
	var shown Shown
	if err := json.Unmarshal([]byte(stdout), &shown); err != nil {
		t.Fatal(err)
	}
	for _, row := range shown.Cards {
		switch row.ID {
		case "T-3":
			if row.State != "done" || row.From != "cards.branch" {
				t.Errorf("T-3: %+v", row)
			}
		case "T-5":
			if row.State != "verified" || row.From != "cards.branch" || row.ClosedBy == "" {
				t.Errorf("T-5: %+v", row)
			}
		}
	}
}

func TestStageShowRefusals(t *testing.T) {
	repo := fixture(t)
	if code, _, stderr := run(t, "R9"); code != 2 || !strings.Contains(stderr, "the stages it has: S, other") {
		t.Errorf("an unknown stage: exit %d, %s", code, stderr)
	}
	if code, _, _ := run(t); code != 2 {
		t.Errorf("no stage: exit %d", code)
	}
	if code, _, _ := run(t, "S", "--all"); code != 2 {
		t.Errorf("an unknown option: exit %d", code)
	}
	commit(repo, repo.Root, map[string]string{
		"docs/cards/T-1-one.md": card(`"state": "done", "stage": "S", "depends_on": ["T-2"]`),
	}, "Loop\n\nCard: T-1")
	code, stdout, stderr := run(t, "S")
	if code != 1 || !strings.Contains(stderr, "cycle: T-1, T-2") || !strings.Contains(stdout, "T-6") {
		t.Errorf("a cycle: exit %d, %s\n%s", code, stderr, stdout)
	}
}

func TestTheHoldingBranchCopyComesFirst(t *testing.T) {
	repo := fixture(t)
	// a-4 sorts before b-4 and is bound to T-4 too, with no worktree: b-4, which holds the card, wins.
	other := filepath.Join(filepath.Dir(repo.Root), "w-a4")
	repo.Git("worktree", "add", "-q", "-b", "a-4", other, "main")
	repo.Git("config", "branch.a-4.jstCard", "T-4")
	commit(repo, other, map[string]string{"docs/cards/T-4-four.md": card(`"state": "active", "stage": "S"`)}, "Old\n\nCard: T-4")
	repo.Git("worktree", "remove", other)
	_, stdout, _ := run(t, "S", "--json")
	var shown Shown
	if err := json.Unmarshal([]byte(stdout), &shown); err != nil {
		t.Fatal(err)
	}
	for _, row := range shown.Cards {
		if row.ID == "T-4" && (row.From != "b-4" || row.State != "blocked" || strings.Join(row.Branches, ",") != "a-4,b-4") {
			t.Errorf("T-4: %+v", row)
		}
	}
}
