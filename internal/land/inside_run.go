package land

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/zima-oss/jackstay/internal/procs"
	"github.com/zima-oss/jackstay/internal/supervise"
	"github.com/zima-oss/jackstay/internal/telemetry"
	scopes "github.com/zima-oss/jackstay/internal/testing"
)

// runCommands are the commands whose child processes run a project's code or a reviewer: tests,
// and the hooks of a landing's and a batch's git.
var runCommands = []string{"test", "review", "land", "batch"}

// InsideRun is the refusal of a person's merge asked by a process started from one of runCommands,
// nil outside them (docs/design/land.md section 3.3). It reads the ancestors from the kernel, whose
// command lines a child can change no more than its ancestry; every record jackstay keeps of its
// runs is a file the child can remove or look for elsewhere, and none holds them all.
func InsideRun() error {
	table, err := procs.ReadTable()
	if err != nil {
		return cannotTell(err.Error())
	}
	return insideRun(table, os.Getpid(), argumentsOf, os.Getenv)
}

func insideRun(table map[int]procs.Process, pid int, argumentsOf func(procs.Process) []string, getenv func(string) string) error {
	if _, found := table[pid]; !found {
		return cannotTell("this process is not in the process table")
	}
	// Not procs.Ancestors, which leaves out process 1: in a container that may be the run itself.
	seen := map[int]bool{pid: true}
	for current := table[pid].Parent; !seen[current]; current = table[current].Parent {
		above, found := table[current]
		if !found {
			break
		}
		seen[current] = true
		words := argumentsOf(above)
		if !isJst(above.Name) && (len(words) == 0 || !isJst(words[0])) {
			continue
		}
		if len(words) == 0 {
			return cannotTell(fmt.Sprintf("the arguments of the jst process %d above this one cannot be read", above.PID))
		}
		if len(words) > 1 && slices.Contains(runCommands, words[1]) {
			return fmt.Errorf("this process runs under `jst %s` (process %d), and a person's merge is not taken from there: "+
				"merge from outside that run, or on the host's page", words[1], above.PID)
		}
	}
	for _, name := range []string{scopes.RunIDVariable, supervise.RunIDVariable} {
		if getenv(name) != "" {
			return fmt.Errorf("%s is set, as in a command of a `jst test` run, and a person's merge is not taken from there: "+
				"merge from outside that run, or on the host's page", name)
		}
	}
	return nil
}

func cannotTell(why string) error {
	return fmt.Errorf("whether this process runs under a test or a review cannot be told (%s), so a person's merge is not "+
		"taken from it: merge on the host's page", why)
}

func isJst(program string) bool {
	name := filepath.Base(program)
	return name == "jst" || name == "jackstay"
}

// argumentsOf are a process's arguments, nil when they cannot be read or its id has gone to another
// process since the table was read.
func argumentsOf(process procs.Process) []string {
	words := telemetry.CallerArgv(process.PID)
	if now, found, err := procs.Row(process.PID); err != nil || !found || now.StartMicros != process.StartMicros {
		return nil
	}
	return words
}
