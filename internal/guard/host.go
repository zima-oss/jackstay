package guard

import (
	"context"
	"time"

	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/gitcli"
	"github.com/zima-oss/jackstay/internal/githubapi"
	"github.com/zima-oss/jackstay/internal/remote"
)

// hostBudget bounds the one question the guard asks the host (guard.md section 6): asked only
// when a branch or worktree deletion would be refused, so the hook stays fast where it allows.
const hostBudget = 1500 * time.Millisecond

// MergedOnHost is the number of a pull request merged on GitHub whose head was the branch's tip
// in the folder (branch "": the branch checked out there); 0 when there is none, or when GitHub
// cannot say within hostBudget (no github.account, not signed in, offline).
func MergedOnHost(folder, branch string) int {
	ctx, cancel := context.WithTimeout(context.Background(), hostBudget)
	defer cancel()
	git := gitcli.Git{Dir: folder}
	if branch == "" {
		found, err := git.Line(ctx, "symbolic-ref", "--quiet", "--short", "HEAD")
		if err != nil || found == "" {
			return 0
		}
		branch = found
	}
	tip, err := git.Line(ctx, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch+"^{commit}")
	if err != nil || tip == "" {
		return 0
	}
	_, loaded, err := config.Load(folder, []string{"github"})
	if err != nil {
		return 0
	}
	repository, err := remote.RepositoryOf(ctx, git, loaded.Section("github"))
	if err != nil {
		return 0
	}
	github, _ := loaded.GitHub()
	once := githubapi.DefaultRetry()
	once.Attempts = 1
	client, _, err := githubapi.Connect(ctx, githubapi.OSEnvironment(), github.Account, repository.String(), githubapi.WithRetry(once))
	if err != nil {
		return 0
	}
	pulls, err := client.PullRequestsByHead(ctx, repository.Owner+":"+branch, "closed")
	if err != nil {
		return 0
	}
	for _, pull := range pulls {
		if pull.Merged && pull.HeadSHA == tip {
			return pull.Number
		}
	}
	return 0
}
