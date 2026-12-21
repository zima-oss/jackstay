package cardbinding

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/zima-oss/jackstay/internal/gitcli"
)

func newRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, arguments := range [][]string{{"init", "--quiet", "-b", "feat", root},
		{"-C", root, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--quiet", "--allow-empty", "-m", "initial"}} {
		if output, err := exec.Command("git", arguments...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s: %v", arguments, output, err)
		}
	}
	return root
}

func TestSetCardsAndCurrent(t *testing.T) {
	ctx := context.Background()
	git := gitcli.Git{Dir: newRepo(t)}
	if branch, ids, err := Current(ctx, git); err != nil || branch != "feat" || ids != nil {
		t.Fatalf("unbound: %q %q %v", branch, ids, err)
	}
	if err := Set(ctx, git, "feat", []string{"T-1", "T-2", "T-1"}); err != nil {
		t.Fatal(err)
	}
	if _, ids, err := Current(ctx, git); err != nil || !slices.Equal(ids, []string{"T-1", "T-2"}) {
		t.Fatalf("bound: %q %v", ids, err)
	}
	if err := Set(ctx, git, "feat", []string{"T-3"}); err != nil {
		t.Fatal(err)
	}
	if ids, err := Cards(ctx, git, "feat"); err != nil || !slices.Equal(ids, []string{"T-3"}) {
		t.Fatalf("set again: %q %v", ids, err)
	}
	if err := Set(ctx, git, "feat", nil); err != nil {
		t.Fatal(err)
	}
	if err := Set(ctx, git, "feat", nil); err != nil {
		t.Fatalf("unset twice: %v", err)
	}
	if ids, err := Cards(ctx, git, "feat"); err != nil || ids != nil {
		t.Fatalf("unbound again: %q %v", ids, err)
	}
	if _, err := git.Run(ctx, "checkout", "--quiet", "--detach"); err != nil {
		t.Fatal(err)
	}
	if branch, ids, err := Current(ctx, git); err != nil || branch != "" || ids != nil {
		t.Fatalf("detached: %q %q %v", branch, ids, err)
	}
}

func TestDescribe(t *testing.T) {
	root := t.TempDir()
	folder := filepath.Join(root, "docs", "cards")
	if err := os.MkdirAll(folder, 0o750); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"T-1-a.md": "---\n{\"id\": \"T-1\", \"title\": \"Parse dates\", \"state\": \"active\"}\n---\n# Other\n",
		"T-2-b.md": "---\n{\"id\": \"T-2\", \"state\": \"done\"}\n---\nText.\n# Empty state\n",
		"T-3-c.md": "no front matter\n",
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(folder, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	section := map[string]any{"dir": "docs/cards", "id": "T-[0-9]+"}
	cases := map[string]string{
		"T-1": "Card: T-1 — Parse dates (active)",
		"T-2": "Card: T-2 — Empty state (done)",
		"T-3": "Card: T-3",
		"T-4": "Card: T-4 (no card file)",
	}
	for id, want := range cases {
		if got := Describe(root, section, id); got != want {
			t.Errorf("%s: got %q, want %q", id, got, want)
		}
	}
	if got := Describe(root, nil, "T-1"); got != "Card: T-1" {
		t.Errorf("no cards section: %q", got)
	}
}
