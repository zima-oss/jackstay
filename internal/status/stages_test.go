package status

import (
	"bytes"
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/cardbinding"
	"github.com/zima-oss/jackstay/internal/gitcli"
	"github.com/zima-oss/jackstay/internal/stage"
)

func commitAll(t *testing.T, root, message string) {
	t.Helper()
	git(t, root, "add", "-A")
	git(t, root, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", message)
}

// detail is `jst status` of root: its report, exit status, and text.
func detail(t *testing.T, root string) (StagesStatus, int, string) {
	t.Helper()
	board := readBoard(root)
	var output, diagnostics bytes.Buffer
	code := run([]string{root}, nil, &output, &diagnostics)
	if board.Partial != (code == 1) {
		t.Errorf("partial %v, exit %d: %s", board.Partial, code, &diagnostics)
	}
	return board.Repositories[0].Stages, code, output.String()
}

func TestAStageWithOpenCardsIsARow(t *testing.T) {
	t.Setenv("JACKSTAY_HOME", t.TempDir())
	parent := t.TempDir()
	root := repository(t, parent, "staged")
	write(t, filepath.Join(root, "cards", "T-3-a.md"), "---\n{\"state\":\"done\",\"stage\":\"S\"}\n---\n")
	write(t, filepath.Join(root, "cards", "T-4-b.md"), "---\n{\"state\":\"ready\",\"stage\":\"S\",\"depends_on\":[\"T-3\"]}\n---\n")
	write(t, filepath.Join(root, "cards", "T-5-c.md"), "---\n{\"state\":\"ready\",\"stage\":\"S\"}\n---\n")
	write(t, filepath.Join(root, "cards", "T-6-d.md"), "---\n{\"state\":\"blocked\",\"stage\":\"S\",\"blocked_on\":{\"card\":\"T-5\"}}\n---\n")
	// Stage R has only closed or dropped cards: no row.
	write(t, filepath.Join(root, "cards", "T-7-e.md"), "---\n{\"state\":\"verified\",\"stage\":\"R\"}\n---\n")
	write(t, filepath.Join(root, "cards", "T-8-f.md"), "---\n{\"state\":\"dropped\",\"stage\":\"R\"}\n---\n")
	// T-9 still says ready, and a landing closed it: it is not open.
	write(t, filepath.Join(root, "cards", "T-9-g.md"), "---\n{\"state\":\"ready\",\"stage\":\"S\"}\n---\n")
	commitAll(t, root, "stages\n\nCard: T-9 (closes)")
	// T-5 is held, and done on the branch that holds it alone: it is ready and held here.
	worktree := filepath.Join(parent, "w-5")
	git(t, root, "worktree", "add", "-q", "-b", "b-5", worktree, "main")
	if err := cardbinding.Set(context.Background(), gitcli.Git{Dir: root}, "b-5", []string{"T-5"}); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(worktree, "cards", "T-5-c.md"), "---\n{\"state\":\"done\",\"stage\":\"S\"}\n---\n")
	commitAll(t, worktree, "five")

	stages, code, text := detail(t, root)
	want := StagesStatus{Status: "ok", Stages: []StageRow{{Stage: "S", Open: 3, States: map[string]int{"ready": 2, "blocked": 1},
		Next: []string{"T-5", "T-4"}, Held: []string{"T-5"}, Blocked: []string{"T-6"}}}}
	if code != 0 || !reflect.DeepEqual(stages, want) {
		t.Fatalf("exit %d, stages %+v, want %+v", code, stages, want)
	}
	if line := "  stage      S: 3 open (1 blocked, 2 ready); next T-5, T-4; held T-5; blocked T-6\n"; !strings.Contains(text, line) {
		t.Fatalf("no %q in:\n%s", line, text)
	}
	var rows, diagnostics bytes.Buffer
	if code := run([]string{root, worktree}, nil, &rows, &diagnostics); code != 0 || strings.Count(rows.String(), "; stages S 3 open\n") != 2 {
		t.Fatalf("rows, exit %d: %s%s", code, &rows, &diagnostics)
	}
}

func TestWithoutAStageThereIsNoRow(t *testing.T) {
	t.Setenv("JACKSTAY_HOME", t.TempDir())
	root := repository(t, t.TempDir(), "plain")
	if stages, code, text := detail(t, root); code != 0 || stages.Status != stateNone || !strings.Contains(text, "  stages     none\n") {
		t.Errorf("no stage: exit %d, %+v\n%s", code, stages, text)
	}
	// A project whose cards.branch has no cards section keeps no cards, whatever a checkout adds.
	settings := `{"jackstay_schema":3,"project":"shared"}`
	write(t, filepath.Join(root, "jackstay.json"), settings)
	commitAll(t, root, "no cards")
	for _, checkout := range []string{settings, `{"jackstay_schema":3,"project":"shared","cards":{"dir":"cards","id":"T-[0-9]+","unit":"pr","since":"2026-01-01"}}`} {
		write(t, filepath.Join(root, "jackstay.json"), checkout)
		if stages, code, text := detail(t, root); code != 0 || !reflect.DeepEqual(stages, StagesStatus{Status: stateDisabled}) || strings.Contains(text, "stage") {
			t.Errorf("no cards section: exit %d, %+v\n%s", code, stages, text)
		}
	}
}

// With no cards section and no main, there is no cards.branch to read: the project keeps no cards.
func TestAProjectWithNeitherCardsNorMainHasNoStages(t *testing.T) {
	t.Setenv("JACKSTAY_HOME", t.TempDir())
	root := repository(t, t.TempDir(), "trunk")
	git(t, root, "branch", "-m", "main", "trunk")
	stages, code, text := detail(t, root)
	if code != 0 || stages.Status != stateUnknown || !strings.Contains(text, "  stages: there is no branch main here (cards.branch)") {
		t.Errorf("a cards section whose branch is gone: exit %d, %+v\n%s", code, stages, text)
	}
	write(t, filepath.Join(root, "jackstay.json"), `{"jackstay_schema":3,"project":"shared"}`)
	if stages, code, text := detail(t, root); code != 0 || !reflect.DeepEqual(stages, StagesStatus{Status: stateDisabled}) || strings.Contains(text, "stage") {
		t.Errorf("no cards section: exit %d, %+v\n%s", code, stages, text)
	}
}

// What is wrong with a stage is said beside it, and never makes the report partial.
func TestAStageProblemLeavesTheReportComplete(t *testing.T) {
	t.Setenv("JACKSTAY_HOME", t.TempDir())
	root := repository(t, t.TempDir(), "loop")
	write(t, filepath.Join(root, "cards", "T-3-a.md"), "---\n{\"state\":\"ready\",\"stage\":\"S\",\"depends_on\":[\"T-4\"]}\n---\n")
	write(t, filepath.Join(root, "cards", "T-4-b.md"), "---\n{\"state\":\"ready\",\"stage\":\"S\",\"depends_on\":[\"T-3\"]}\n---\n")
	write(t, filepath.Join(root, "cards", "T-5-c.md"), "---\n{\"state\":\"ready\",\"stage\":\"Z\"}\n---\n")
	commitAll(t, root, "loop")
	stages, code, text := detail(t, root)
	if code != 0 || stages.Status != "ok" || len(stages.Stages) != 2 || !strings.Contains(stages.Stages[0].Error, "cycle: T-3, T-4") ||
		!strings.Contains(text, "  stage      Z: 1 open (1 ready); next T-5\n") || !strings.Contains(text, "in a cycle: T-3, T-4\n") {
		t.Fatalf("a cycle: exit %d, %+v\n%s", code, stages, text)
	}
	// main's card file is broken, the checkout's is not.
	write(t, filepath.Join(root, "cards", "T-3-a.md"), "no front matter\n")
	commitAll(t, root, "broken")
	git(t, root, "switch", "-q", "-c", "work", "HEAD~1")
	stages, code, text = detail(t, root)
	if code != 0 || stages.Status != stateUnknown || !strings.Contains(text, "  stages: cards/T-3-a.md on refs/heads/main: ") {
		t.Fatalf("a broken card: exit %d, %+v\n%s", code, stages, text)
	}
	// It is said in a checkout without a cards section too: main has one.
	write(t, filepath.Join(root, "jackstay.json"), `{"jackstay_schema":3,"project":"shared"}`)
	stages, code, text = detail(t, root)
	if code != 0 || stages.Status != stateUnknown || !strings.Contains(text, "  stages: cards/T-3-a.md on refs/heads/main: ") {
		t.Fatalf("a broken card, no cards section here: exit %d, %+v\n%s", code, stages, text)
	}
}

// The read of the stages ends with its context.
func TestTheReadOfTheStagesIsBounded(t *testing.T) {
	t.Setenv("JACKSTAY_HOME", t.TempDir())
	root := repository(t, t.TempDir(), "late")
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	loaded := map[string]any{"cards": map[string]any{"dir": "cards", "id": "T-[0-9]+"}}
	if stages := readStages(ended, gitcli.Git{Dir: root}, loaded); stages.Status != stateUnknown || !strings.Contains(stages.Error, "in time") {
		t.Fatalf("stages: %+v", stages)
	}
}

// endsAfter is a context that is over once it was asked count times.
type endsAfter struct {
	context.Context
	count int
}

func (ending *endsAfter) Err() error {
	if ending.count--; ending.count < 0 {
		return context.DeadlineExceeded
	}
	return nil
}

// A read that ends late is unknown, whether the time ran out in the read or between two stages.
func TestStagesReadTooLateAreUnknown(t *testing.T) {
	board := stage.Board{Cards: []stage.Card{{ID: "T-1", State: "ready", Stage: "R"}, {ID: "T-2", State: "ready", Stage: "S"}}}
	for count := range 2 {
		for name, read := range map[string]stage.Board{"two stages": board, "no stage": {}} {
			if name == "no stage" && count > 0 {
				continue
			}
			stages := stagesOf(&endsAfter{context.Background(), count}, read)
			if stages.Status != stateUnknown || len(stages.Stages) != 0 || !strings.Contains(stages.Error, "in time") {
				t.Errorf("%s, over at look %d: %+v", name, count+1, stages)
			}
		}
	}
	if stages := stagesOf(context.Background(), board); stages.Status != "ok" || len(stages.Stages) != 2 {
		t.Errorf("in time: %+v", stages)
	}
}

// The stages of a shallow clone cannot be told, and the report is complete all the same.
func TestTheStagesOfAShallowCloneAreUnknown(t *testing.T) {
	t.Setenv("JACKSTAY_HOME", t.TempDir())
	parent := t.TempDir()
	root := repository(t, parent, "whole")
	write(t, filepath.Join(root, "cards", "T-3-a.md"), "---\n{\"state\":\"ready\",\"stage\":\"S\"}\n---\n")
	commitAll(t, root, "stage")
	git(t, parent, "clone", "-q", "--depth=1", "file://"+root, "shallow")
	stages, code, text := detail(t, filepath.Join(parent, "shallow"))
	if code != 0 || stages.Status != stateUnknown || !strings.Contains(stages.Error, "git fetch --unshallow") || !strings.Contains(text, "  stages: this clone is shallow") {
		t.Fatalf("exit %d, %+v\n%s", code, stages, text)
	}
}
