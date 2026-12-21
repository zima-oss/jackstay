package status

import (
	"bytes"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestAStageWithOpenCardsIsARow(t *testing.T) {
	t.Setenv("JACKSTAY_HOME", t.TempDir())
	parent := t.TempDir()
	root := repository(t, parent, "staged")
	write(t, filepath.Join(root, "cards", "T-3-a.md"), "---\n{\"state\":\"done\",\"stage\":\"S\"}\n---\n")
	write(t, filepath.Join(root, "cards", "T-4-b.md"), "---\n{\"state\":\"ready\",\"stage\":\"S\",\"depends_on\":[\"T-3\"]}\n---\n")
	write(t, filepath.Join(root, "cards", "T-5-c.md"), "---\n{\"state\":\"ready\",\"stage\":\"S\"}\n---\n")
	write(t, filepath.Join(root, "cards", "T-6-d.md"), "---\n{\"state\":\"ready\",\"stage\":\"S\",\"depends_on\":[\"T-5\"]}\n---\n")
	// Stage R has only closed or dropped cards: no row.
	write(t, filepath.Join(root, "cards", "T-7-e.md"), "---\n{\"state\":\"verified\",\"stage\":\"R\"}\n---\n")
	write(t, filepath.Join(root, "cards", "T-8-f.md"), "---\n{\"state\":\"dropped\",\"stage\":\"R\"}\n---\n")
	commitAll(t, root, "stages")
	// T-5 is blocked on the bound branch's copy, checked out in a worktree: blocked and held.
	worktree := filepath.Join(parent, "w-5")
	git(t, root, "worktree", "add", "-q", "-b", "b-5", worktree, "main")
	git(t, root, "config", "branch.b-5.jstCard", "T-5")
	write(t, filepath.Join(worktree, "cards", "T-5-c.md"),
		"---\n{\"state\":\"blocked\",\"stage\":\"S\",\"blocked_on\":{\"owner\":\"which?\",\"since\":\"2026-01-01\"}}\n---\n")
	commitAll(t, worktree, "ask")

	board := readBoard(root)
	if board.Partial {
		t.Fatalf("partial: %+v", board.Repositories[0].Stages)
	}
	stages := board.Repositories[0].Stages
	want := StagesStatus{Status: "ok", Stages: []StageRow{{Stage: "S", Open: 3, States: map[string]int{"ready": 2, "blocked": 1},
		Next: []string{"T-4"}, Blocked: []string{"T-5"}}}}
	if !reflect.DeepEqual(stages, want) {
		t.Fatalf("stages %+v, want %+v", stages, want)
	}

	t.Chdir(root)
	var output, diagnostics bytes.Buffer
	if code := run(nil, nil, &output, &diagnostics); code != 0 {
		t.Fatalf("exit %d: %s", code, &diagnostics)
	}
	if line := "  stage      S: 3 open (1 blocked, 2 ready); next T-4; blocked T-5\n"; !strings.Contains(output.String(), line) {
		t.Fatalf("no %q in:\n%s", line, &output)
	}
}

func TestStagesWithoutAStageFieldAreNone(t *testing.T) {
	t.Setenv("JACKSTAY_HOME", t.TempDir())
	root := repository(t, t.TempDir(), "plain")
	board := readBoard(root, root)
	if board.Partial || board.Repositories[0].Stages.Status != stateNone {
		t.Fatalf("stages: %+v", board.Repositories[0].Stages)
	}
}

func TestAStageCycleLeavesTheSourceUnknown(t *testing.T) {
	t.Setenv("JACKSTAY_HOME", t.TempDir())
	root := repository(t, t.TempDir(), "loop")
	write(t, filepath.Join(root, "cards", "T-3-a.md"), "---\n{\"state\":\"ready\",\"stage\":\"S\",\"depends_on\":[\"T-4\"]}\n---\n")
	write(t, filepath.Join(root, "cards", "T-4-b.md"), "---\n{\"state\":\"ready\",\"stage\":\"S\",\"depends_on\":[\"T-3\"]}\n---\n")
	commitAll(t, root, "loop")
	board := readBoard(root)
	stages := board.Repositories[0].Stages
	if !board.Partial || stages.Status != stateUnknown || !strings.Contains(stages.Error, "cycle: T-3, T-4") {
		t.Fatalf("stages: %+v", stages)
	}
}

func commitAll(t *testing.T, root, message string) {
	t.Helper()
	git(t, root, "add", "-A")
	git(t, root, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", message)
}
