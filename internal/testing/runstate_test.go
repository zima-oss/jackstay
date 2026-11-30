package scopes

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runStateSection() map[string]any {
	section := cleanSection()
	section = with(section, "scopes", "x-state", map[string]any{"steps": argv("state")})
	section = with(section, "scopes", "x-gate-state", map[string]any{"steps": argv("state")})
	// The step reports what it saw outside the checkout, which no cache hash covers.
	return with(section, "steps", "state", map[string]any{"cache": false, "run": argv("sh", "-c",
		`echo "${JACKSTAY_RUN_STATE-unset}" >> "$SIDE/state"`)})
}

func newRunStateWorld(t *testing.T) *world {
	t.Helper()
	t.Setenv("JACKSTAY_CACHE", t.TempDir())
	w := newWorld(t, runStateSection(), nil)
	w.commit()
	return w
}

func (w *world) stateLines() []string {
	return strings.Fields(w.seen("state"))
}

func TestACommitRunSeesTheSameRunStateFolderOnEachCopy(t *testing.T) {
	w := newRunStateWorld(t)
	commit := w.repo.Git("rev-parse", "HEAD")
	w.expectStatus(w.jst("x-state", "--commit", "HEAD"), 0)
	w.expectStatus(w.jst("x-state", "--commit", "HEAD"), 0)
	lines := w.stateLines()
	if len(lines) != 2 || lines[0] != lines[1] || filepath.Base(lines[0]) != commit || filepath.Base(filepath.Dir(lines[0])) != "demo" {
		t.Fatalf("saw %v", lines)
	}
	if strings.Contains(lines[0], "clean-copies") {
		t.Fatalf("the folder is inside the copy: %s", lines[0])
	}
	if entries, _ := os.ReadDir(filepath.Join(lines[0], "owners")); len(entries) != 0 {
		t.Fatalf("owner files left: %v", entries)
	}
	for _, record := range w.records("") {
		if record.Text("run_state") != lines[0] {
			t.Fatalf("a line without run_state: %v", record)
		}
	}
}

func TestACheckoutRunHasNoRunStateAndAnInheritedOneIsDropped(t *testing.T) {
	w := newRunStateWorld(t)
	w.env["JACKSTAY_RUN_STATE"] = "/somewhere"
	w.expectStatus(w.jst("x-state"), 0)
	if lines := w.stateLines(); len(lines) != 1 || lines[0] != "unset" {
		t.Fatalf("saw %v", lines)
	}
	for _, record := range w.records("") {
		if record.Text("run_state") != "" {
			t.Fatalf("run_state on a checkout run: %v", record)
		}
	}
}

func TestThePinnedGateGetsNoRunStateFolder(t *testing.T) {
	w := newRunStateWorld(t)
	commit := w.repo.Git("rev-parse", "HEAD")
	_, status := w.tester().pinnedGate(commit)
	_ = status
	for _, line := range w.stateLines() {
		if line != "unset" {
			t.Fatalf("the pinned gate saw %q", line)
		}
	}
	if entries, _ := os.ReadDir(filepath.Join(os.Getenv("JACKSTAY_CACHE"), "run-state")); len(entries) != 0 {
		t.Fatalf("a folder was made: %v", entries)
	}
}

func TestAnUnwritableCacheRootLeavesTheVariableUnsetAndSaysSo(t *testing.T) {
	w := newRunStateWorld(t)
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("JACKSTAY_CACHE", file)
	w.expectStatus(w.jst("x-state", "--commit", "HEAD"), 0)
	if lines := w.stateLines(); len(lines) != 1 || lines[0] != "unset" {
		t.Fatalf("saw %v", lines)
	}
	w.expectSaid("no run-state folder")
	for _, record := range w.records("") {
		if record.Text("run_state") != "" {
			t.Fatalf("run_state recorded: %v", record)
		}
	}
}
