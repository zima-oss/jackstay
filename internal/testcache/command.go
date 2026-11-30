package testcache

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/zima-oss/jackstay/internal/cli"
	"github.com/zima-oss/jackstay/internal/homedir"
	"github.com/zima-oss/jackstay/internal/runstate"
)

func init() {
	cli.Register(cli.Command{Name: "cache", Summary: "what the test cache and the run-state folders hold: show a pass's material, prune by age and size",
		Usage: help, Run: run})
}

const usage = "usage: jst cache show [HASH] [--json] | jst cache prune [--json]"

// Machine is the cache root's two kinds of state, with the clock and sizes they are read by.
type Machine struct {
	Store *Store
	State runstate.Folders
}

// Pruned is what PruneMachine removed.
type Pruned struct {
	// Files are the entries, failure markers and leftovers removed from `test/`.
	Files    int             `json:"files"`
	RunState runstate.Pruned `json:"run_state"`
}

// OpenMachine is the machine's cache root, read by the real clock and the real sizes.
func OpenMachine() (Machine, error) {
	store, err := Open(nil, 0)
	if err != nil {
		return Machine{}, err
	}
	return Machine{Store: store}, nil
}

// PruneMachine removes what is old or over its bound: in `test/` the entries untouched for 30 days
// and the stale markers; in `run-state/` the folders untouched for 30 days and then the oldest of
// each project over 2 GiB. Both are tried; the first error is returned with what was done.
func PruneMachine(machine Machine) (Pruned, error) {
	var pruned Pruned
	var failures []error
	var err error
	if pruned.Files, err = machine.Store.Prune(); err != nil {
		failures = append(failures, err)
	}
	if pruned.RunState, err = machine.State.Prune(); err != nil {
		failures = append(failures, err)
	}
	return pruned, errors.Join(failures...)
}

func run(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	asJSON := slices.Contains(args, "--json")
	args = slices.DeleteFunc(slices.Clone(args), func(arg string) bool { return arg == "--json" })
	if len(args) == 0 || (args[0] != "show" && args[0] != "prune") || (args[0] == "prune" && len(args) != 1) || len(args) > 2 {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	machine, err := OpenMachine()
	if err != nil {
		fmt.Fprintf(stderr, "jst cache: %v\n", err)
		return 2
	}
	if args[0] == "prune" {
		return prune(machine, asJSON, stdout, stderr)
	}
	if len(args) == 2 {
		return show(machine.Store, args[1], asJSON, stdout, stderr)
	}
	return sizes(machine, asJSON, stdout, stderr)
}

func printJSON(stdout io.Writer, value any) {
	encoder := json.NewEncoder(stdout)
	encoder.SetIndent("", "  ")
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(value)
}

func prune(machine Machine, asJSON bool, stdout, stderr io.Writer) int {
	pruned, err := PruneMachine(machine)
	if asJSON {
		printJSON(stdout, pruned)
	} else {
		fmt.Fprintf(stdout, "test: removed %d files\n", pruned.Files)
		fmt.Fprintf(stdout, "run-state: removed %d folders untouched for %d days and %d over the %s a project may hold (%s)\n",
			pruned.RunState.Aged, runstate.KeepDays, pruned.RunState.Capped, Size(runstate.ProjectCap), Size(pruned.RunState.Bytes))
		for _, project := range pruned.RunState.Over {
			fmt.Fprintf(stdout, "run-state: %s is still over the cap: its remaining folders have a live owner\n", project)
		}
	}
	if err != nil {
		fmt.Fprintf(stderr, "jst cache: %v\n", err)
		return 1
	}
	return 0
}

// sizesReport is `jst cache show --json`.
type sizesReport struct {
	Root     string            `json:"root"`
	Test     []KindUsage       `json:"test"`
	RunState []runstate.Usage  `json:"run_state"`
	Bounds   map[string]any    `json:"bounds"`
	Errors   map[string]string `json:"errors,omitempty"`
}

func sizes(machine Machine, asJSON bool, stdout, stderr io.Writer) int {
	root, err := homedir.CacheRoot()
	if err != nil {
		fmt.Fprintf(stderr, "jst cache: %v\n", err)
		return 2
	}
	report := sizesReport{Root: root, Bounds: map[string]any{"test_entries": Bound, "keep_days": KeepDays,
		"run_state_commit_folders": runstate.MaxCommitFolders, "run_state_project_bytes": runstate.ProjectCap}}
	failed := false
	report.Test, err = machine.Store.Usage()
	if err != nil {
		report.Errors = map[string]string{"test": err.Error()}
		failed = true
	}
	report.RunState, err = machine.State.Measure()
	if err != nil {
		if report.Errors == nil {
			report.Errors = map[string]string{}
		}
		report.Errors["run_state"] = err.Error()
		failed = true
	}
	if asJSON {
		printJSON(stdout, report)
	} else {
		fmt.Fprintf(stdout, "cache: %s\n", report.Root)
		for _, kind := range report.Test {
			fmt.Fprintf(stdout, "test: %d %s, %s\n", kind.Files, kind.Kind, Size(kind.Bytes))
		}
		for _, project := range report.RunState {
			fmt.Fprintf(stdout, "run-state: %s: %d folders, %s\n", project.Project, project.Folders, Size(project.Bytes))
		}
		if len(report.RunState) == 0 {
			fmt.Fprintln(stdout, "run-state: no folders")
		}
		for _, which := range []string{"test", "run_state"} {
			if report.Errors[which] != "" {
				fmt.Fprintf(stderr, "jst cache: %s: %s\n", which, report.Errors[which])
			}
		}
	}
	if failed {
		return 1
	}
	return 0
}

func show(store *Store, hash string, asJSON bool, stdout, stderr io.Writer) int {
	found, err := store.Inspect(hash)
	if errors.Is(err, ErrNotFound) {
		fmt.Fprintf(stderr, "jst cache: %s: %v\n", hash, err)
		return 1
	}
	if err != nil {
		fmt.Fprintf(stderr, "jst cache: %v\n", err)
		return 2
	}
	if asJSON {
		printJSON(stdout, found)
		return 0
	}
	fmt.Fprintf(stdout, "hash: %s\n", hash)
	if entry := found.Entry; entry != nil {
		fmt.Fprintf(stdout, "outcome: %s in %.1fs\n", entry.Outcome, entry.Seconds)
		fmt.Fprintf(stdout, "jackstay: %s\nrun: %s\nhead: %s\nworktree: %s\n", entry.Jackstay, entry.RunID, entry.Head, entry.Worktree)
		fmt.Fprintf(stdout, "started: %s\nended: %s\n", stamp(entry.Started), stamp(entry.Ended))
		if found.Why != "" {
			fmt.Fprintf(stdout, "not usable: %s\n", found.Why)
		}
		if entry.Material != nil {
			fmt.Fprintln(stdout, "material:")
			encoded, _ := json.MarshalIndent(entry.Material, "  ", "  ")
			fmt.Fprintf(stdout, "  %s\n", encoded)
		}
	}
	if !found.Failed.IsZero() {
		fmt.Fprintf(stdout, "failure: %s in run %s\n", stamp(found.Failed), found.FailedRun)
	}
	return 0
}

func stamp(at time.Time) string { return at.Format("2006-01-02T15:04:05-0700") }

// Size is a byte count in the largest binary unit that keeps it above 1 (`1.5 GiB`).
func Size(bytes int64) string {
	units := []string{"B", "KiB", "MiB", "GiB", "TiB"}
	value, unit := float64(bytes), 0
	for value >= 1024 && unit < len(units)-1 {
		value /= 1024
		unit++
	}
	if unit == 0 {
		return fmt.Sprintf("%d B", bytes)
	}
	return fmt.Sprintf("%.1f %s", value, units[unit])
}
