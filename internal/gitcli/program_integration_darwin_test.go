//go:build integration

package gitcli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// gitItself puts Apple's stub first on PATH. It gives the git found behind it and the whole
// environment for the git a test runs: nothing of the developer's environment or git configuration.
func gitItself(t *testing.T) (string, []string) {
	t.Helper()
	const path = "/usr/bin:/bin"
	t.Setenv("PATH", path)
	env := []string{
		"PATH=" + path, "HOME=" + t.TempDir(), "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid", "GIT_AUTHOR_DATE=2026-01-01T00:00:00Z",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid", "GIT_COMMITTER_DATE=2026-01-01T00:00:00Z",
	}
	itself := gitProgram(env)
	if itself == "git" {
		t.Skip("no developer folder with a git here")
	}
	return itself, env
}

func TestTheGitFoundIsTheOneAppleStarts(t *testing.T) {
	itself, env := gitItself(t)
	dir := t.TempDir()
	for _, args := range [][]string{{"--version"}, {"--exec-path"}, {"config", "--show-origin", "--get-all", "credential.helper"}} {
		var said [2][]byte
		for i, program := range []string{appleStub, itself} {
			out, err := Git{Dir: dir, Env: env, Git: program}.Run(context.Background(), args...)
			var exitErr *ExitError
			if err != nil && !errors.As(err, &exitErr) {
				t.Fatal(err)
			}
			said[i] = out
		}
		if !bytes.Equal(said[0], said[1]) {
			t.Errorf("git %s: Apple's stub and %s answer differently", strings.Join(args, " "), itself)
		}
	}
}

// A Git that names no program runs git itself, whose hooks get what the hooks of the stub's git get,
// less what xcrun adds. Only names are reported.
func TestAHookGetsTheSameEnvironmentLessXcruns(t *testing.T) {
	_, env := gitItself(t)
	env = append(env, "GIT_CONFIG_NOSYSTEM=1")
	dir := t.TempDir()
	ctx := context.Background()
	if _, err := (Git{Dir: dir, Env: env}).Run(ctx, "init", "-q", "-b", "main"); err != nil {
		t.Fatal(err)
	}
	hooks := filepath.Join(dir, "hooks")
	if err := os.Mkdir(hooks, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hooks, "pre-commit"), []byte("#!/bin/sh\n/usr/bin/env >seen\n"), 0o700); err != nil { // #nosec G306 -- a hook is executable
		t.Fatal(err)
	}
	seen := func(program string) map[string]string {
		if _, err := (Git{Dir: dir, Env: env, Git: program}).Run(ctx, "-c", "core.hooksPath="+hooks,
			"commit", "-q", "--allow-empty", "-m", "x"); err != nil {
			t.Fatal(err)
		}
		text, err := os.ReadFile(filepath.Join(dir, "seen"))
		if err != nil {
			t.Fatal(err)
		}
		variables := map[string]string{}
		for _, line := range strings.Split(string(text), "\n") {
			if name, value, found := strings.Cut(line, "="); found {
				variables[name] = value
			}
		}
		return variables
	}
	stub, chosen := seen(appleStub), seen("")
	if _, set := chosen["SDKROOT"]; set {
		t.Error("SDKROOT is set in a hook: git was started through Apple's stub")
	}
	if chosen["GIT_EXEC_PATH"] == "" {
		t.Error("the hook saw no GIT_EXEC_PATH: its environment was not read")
	}
	for name, value := range chosen {
		if other, set := stub[name]; !set {
			t.Errorf("%s is not set in a hook of the stub's git", name)
		} else if other != value {
			t.Errorf("%s has another value in a hook of the stub's git", name)
		}
	}
}
