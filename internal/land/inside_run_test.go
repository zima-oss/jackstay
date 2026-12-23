package land

import (
	"os"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/procs"
)

func TestInsideRunJudgesEveryAncestorAndTheEnvironment(t *testing.T) {
	cases := []struct {
		name string
		// above are the ancestors' program and arguments, nearest first; no arguments: unreadable.
		above    [][]string
		variable string
		want     string // "" is allowed
	}{
		{"a terminal", [][]string{{"zsh", "-zsh"}, {"login"}}, "", ""},
		{"jst mcp and jst bg", [][]string{{"jst", "jst", "mcp"}, {"client", "client"}, {"jst", "/opt/jst", "bg", "--", "client"}}, "", ""},
		{"a shell under jst lock", [][]string{{"sh", "sh"}, {"jst", "jst", "lock", "--", "sh"}}, "", ""},
		{"another program's test", [][]string{{"go", "go", "test"}}, "", ""},
		{"a test", [][]string{{"sh", "sh"}, {"jst", "/opt/jst", "test", "gate"}}, "", "under `jst test`"},
		{"a test under a client", [][]string{{"jst", "jst", "mcp"}, {"client", "client"}, {"jst", "jst", "test"}, {"zsh", "zsh"}}, "", "under `jst test`"},
		{"a review", [][]string{{"reviewer", "reviewer"}, {"jst", "jst", "review", "a..b"}}, "", "under `jst review`"},
		{"a landing's hook", [][]string{{"sh", "sh", "pre-push"}, {"git", "git", "push"}, {"jst", "jst", "land"}}, "", "under `jst land`"},
		{"a batch's hook", [][]string{{"git", "git", "commit"}, {"jackstay", "jackstay", "batch", "add"}}, "", "under `jst batch`"},
		{"another first argument", [][]string{{"jst", "tool", "test"}}, "", "under `jst test`"},
		{"another program name", [][]string{{"linked", "jst", "test"}}, "", "under `jst test`"},
		{"an unreadable jst", [][]string{{"jst"}}, "", "cannot be told"},
		{"a run's variable", nil, "JACKSTAY_RUN_ID", "JACKSTAY_RUN_ID is set"},
		{"an outer run's variable", nil, "JACKSTAY_TEST_RUN_ID", "JACKSTAY_TEST_RUN_ID is set"},
	}
	for _, each := range cases {
		t.Run(each.name, func(t *testing.T) {
			table := map[int]procs.Process{100: {PID: 100, Parent: 101, Name: "jst"}}
			for index, above := range each.above {
				table[101+index] = procs.Process{PID: 101 + index, Parent: 102 + index, Name: above[0]}
			}
			arguments := func(process procs.Process) []string { return each.above[process.PID-101][1:] }
			err := insideRun(table, 100, arguments, func(name string) string { return map[string]string{each.variable: "id"}[name] })
			if (err == nil) != (each.want == "") || err != nil && !strings.Contains(err.Error(), each.want) {
				t.Fatalf("%v, want %q", err, each.want)
			}
		})
	}
	container := map[int]procs.Process{100: {PID: 100, Parent: 1, Name: "jst"}, 1: {PID: 1, Name: "jst"}}
	review := func(procs.Process) []string { return []string{"jst", "review", "a..b"} }
	if err := insideRun(container, 100, review, func(string) string { return "" }); err == nil || !strings.Contains(err.Error(), "under `jst review`") {
		t.Fatalf("a review that is process 1 of a container: %v", err)
	}
	if err := insideRun(nil, 100, nil, os.Getenv); err == nil || !strings.Contains(err.Error(), "cannot be told") {
		t.Fatalf("no table: %v", err)
	}
}

// A process id given to another process since the table was read says nothing of the ancestor.
func TestTheArgumentsOfAnotherStartAreNotRead(t *testing.T) {
	self, found, err := procs.Row(os.Getpid())
	if err != nil || !found {
		t.Fatal(found, err)
	}
	if words := argumentsOf(self); len(words) == 0 {
		t.Fatal("this process's arguments were not read")
	}
	self.StartMicros--
	if words := argumentsOf(self); words != nil {
		t.Fatalf("read %v", words)
	}
}
