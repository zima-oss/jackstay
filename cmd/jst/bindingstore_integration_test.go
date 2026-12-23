//go:build integration

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestABindingIsNotInGitsConfiguration runs the built jst. With the clone's config locked, git
// refuses every write of it, as a harness's sandbox does, and starting, binding, unbinding,
// listing and tidying branches all work; with it writable, they still leave no binding there.
func TestABindingIsNotInGitsConfiguration(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	binary, home, project := filepath.Join(base, "jst"), filepath.Join(base, "home"), filepath.Join(base, "project")
	if out, err := exec.Command("go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	environment := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "JACKSTAY_HOME=" + filepath.Join(home, ".jackstay"),
		"GIT_CONFIG_NOSYSTEM=1", "TMPDIR=" + os.TempDir()}
	run := func(want int, program string, args ...string) string {
		t.Helper()
		command := exec.Command(program, args...)
		command.Dir, command.Env = project, environment
		out, err := command.CombinedOutput()
		if err != nil && command.ProcessState == nil {
			t.Fatal(err)
		}
		if code := command.ProcessState.ExitCode(); code != want {
			t.Fatalf("%s %v: exit %d, want %d\n%s", filepath.Base(program), args, code, want, out)
		}
		return string(out)
	}
	for name, text := range map[string]string{
		"home/.gitconfig":             "[user]\n\tname = t\n\temail = t@example.invalid\n",
		"project/jackstay.json":       `{"jackstay_schema": 6, "cards": {"dir": "cards", "id": "T-[0-9]+", "unit": "pr", "since": "2026-01-01"}}`,
		"project/cards/T-1-parser.md": "---\n{\"id\": \"T-1\", \"state\": \"active\"}\n---\n# Parser\n",
	} {
		place := filepath.Join(base, name)
		if err := os.MkdirAll(filepath.Dir(place), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(place, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run(0, "git", "init", "-q", "-b", "main")
	run(0, "git", "add", ".")
	run(0, "git", "commit", "-q", "-m", "start")
	run(0, "git", "init", "-q", "--bare", "-b", "main", filepath.Join(base, "remote.git"))
	run(0, "git", "remote", "add", "origin", filepath.Join(base, "remote.git"))
	run(0, "git", "push", "-q", "origin", "main")

	tree := func(name string) string { return filepath.Join(base, name) }
	noBinding := func() {
		t.Helper()
		config, err := os.ReadFile(filepath.Join(project, ".git", "config"))
		if err != nil || strings.Contains(strings.ToLower(string(config)), "card") {
			t.Fatalf("a binding in the git config (%v):\n%s", err, config)
		}
	}
	run(0, binary, "start", "writable", "--card", "T-1", "--path", tree("writable"))
	noBinding()

	lock := filepath.Join(project, ".git", "config.lock")
	if err := os.WriteFile(lock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if out := run(255, "git", "config", "a.b", "c"); !strings.Contains(out, "could not lock config file") {
		t.Fatalf("git's config can be written: %s", out)
	}
	run(0, binary, "start", "plain", "--path", tree("plain"))
	run(0, binary, "start", "blocked", "--card", "T-1", "--path", tree("blocked"))
	if out := run(0, binary, "cards", "held"); !strings.Contains(out, "T-1\tbranch blocked\t"+tree("blocked")+"\n") {
		t.Fatalf("held: %s", out)
	}
	if out := run(0, binary, "cards", "show", "T-1"); !strings.Contains(out, "bound to    blocked, writable\n") ||
		!strings.Contains(out, "held by     blocked in "+tree("blocked")+"\n") {
		t.Fatalf("show: %s", out)
	}
	run(0, binary, "cards", "unassign", "--branch", "blocked")
	if out := run(0, binary, "cards", "held"); strings.Contains(out, "blocked") {
		t.Fatalf("held after the unassign: %s", out)
	}
	run(0, binary, "cards", "assign", "T-1", "--branch", "blocked")
	if out := run(0, binary, "cards", "held"); !strings.Contains(out, "T-1\tbranch blocked\t"+tree("blocked")+"\n") {
		t.Fatalf("held after the assign: %s", out)
	}
	run(0, "git", "worktree", "remove", tree("blocked"))
	if out := run(0, binary, "tidy", "--fix", "--no-github", "--branch", "blocked"); !strings.Contains(out, "deleted branch blocked") {
		t.Fatalf("tidy did not delete the branch: %s", out)
	}
	run(1, "git", "rev-parse", "--verify", "--quiet", "refs/heads/blocked")
	run(0, "git", "branch", "blocked")
	run(0, "git", "worktree", "add", "-q", tree("blocked"), "blocked")
	if out := run(0, binary, "cards", "held"); strings.Contains(out, "blocked") {
		t.Fatalf("the binding outlived its branch: %s", out)
	}
	noBinding()
}
