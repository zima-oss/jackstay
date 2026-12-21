//go:build integration

package lint

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/gitcli"
	"github.com/zima-oss/jackstay/internal/githubapi"
)

// A commit a pull request names that is not here is fetched from the configured remote
// (`github.remote`), not from `origin` by name.
func TestAMissingCommitIsFetchedFromTheConfiguredRemote(t *testing.T) {
	ctx := context.Background()
	gitAt := func(dir string, args ...string) string {
		t.Helper()
		out, err := (gitcli.Git{Dir: dir, Env: append(gitcli.WithoutRepository(os.Environ()), "GIT_CONFIG_GLOBAL=/dev/null",
			"GIT_CONFIG_NOSYSTEM=1")}).Run(ctx, append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid",
			"-c", "commit.gpgsign=false"}, args...)...)
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return strings.TrimSpace(string(out))
	}
	upstream, empty, root := t.TempDir(), t.TempDir(), t.TempDir()
	gitAt(upstream, "init", "-q")
	gitAt(upstream, "commit", "-q", "--allow-empty", "-m", "only upstream has this")
	commit := gitAt(upstream, "rev-parse", "HEAD")
	gitAt(empty, "init", "-q")
	gitAt(root, "init", "-q")
	gitAt(root, "remote", "add", "origin", empty)
	gitAt(root, "remote", "add", "upstream", upstream)
	notInActions := githubapi.Environment{Getenv: func(string) string { return "" }, Environ: func() []string { return nil }}
	for _, each := range []struct {
		github string
		fetch  bool
	}{
		{``, false}, // first: once fetched, the commit is here
		{`, "github": {"account": "someone", "remote": "upstream"}`, true},
	} {
		if err := os.WriteFile(filepath.Join(root, "jackstay.json"), []byte(`{"jackstay_schema": 5`+each.github+`}`), 0o644); err != nil {
			t.Fatal(err)
		}
		space := workspace{root: root, git: gitcli.Git{Dir: root, Env: gitcli.WithoutRepository(os.Environ())}, gitHubEnv: notInActions}
		err := space.ensureCommits(commit)
		if each.fetch && err != nil {
			t.Fatalf("with %s: %v", each.github, err)
		}
		if !each.fetch && err == nil {
			t.Fatalf("without github.remote the commit came from origin, which lacks it")
		}
	}
}
