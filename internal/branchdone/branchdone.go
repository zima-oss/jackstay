// Package branchdone is the rule by which git alone shows a branch's work done: every commit of
// its tip is on a default ref, or merging the tip into one would change no file
// (docs/design/implementation.md section 8.4, the first table). `jst tidy` asks it before batches
// and pull requests; `jst start --here` asks only it before it leaves a branch (section 4.1).
package branchdone

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/zima-oss/jackstay/internal/gitcli"
	"github.com/zima-oss/jackstay/internal/guard"
	"github.com/zima-oss/jackstay/internal/remote"
)

// The verdicts' identifiers (tidy's --json `why.id`).
const (
	Merged      = "merged"
	AddsNothing = "adds-nothing"
)

// Git is what the rule asks git (Repo asks the real one).
type Git interface {
	// Ahead is how many commits of tip are not on ref (false: git cannot say).
	Ahead(ctx context.Context, ref, tip string) (int, bool)
	// AddsNothing is the guard's test of tip against the default ref base.
	AddsNothing(ctx context.Context, base, tip string) bool
}

// ByGit is the verdict on tip against defaults, the refs it may be finished against (Defaults):
// its identifier and words, and false when git does not show it done.
func ByGit(ctx context.Context, git Git, defaults []string, tip string) (string, string, bool) {
	for _, ref := range defaults {
		if count, known := git.Ahead(ctx, ref, tip); known && count == 0 {
			return Merged, fmt.Sprintf("merged: every commit is on %s", ref), true
		}
	}
	for _, ref := range defaults {
		if git.AddsNothing(ctx, ref, tip) {
			return AddsNothing, fmt.Sprintf("adds nothing: merging it into %s would change no file", ref), true
		}
	}
	return "", "", false
}

// gitTimeout bounds each call to git.
const gitTimeout = 5 * time.Minute

// Repo is Git asked of the repository at Dir.
type Repo struct {
	Dir string
}

func (here Repo) line(ctx context.Context, args ...string) (string, error) {
	bounded, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	out, err := gitcli.Git{Dir: here.Dir}.Run(bounded, args...)
	return strings.TrimSpace(string(out)), err
}

// Ahead is how many commits of tip are not on ref; false when git cannot say.
func (here Repo) Ahead(ctx context.Context, ref, tip string) (int, bool) {
	text, err := here.line(ctx, "rev-list", "--count", ref+".."+tip)
	if err != nil {
		return 0, false
	}
	count, err := strconv.Atoi(text)
	return count, err == nil
}

// AddsNothing is the guard's test (docs/design/guard.md section 0, "A branch that adds nothing"),
// asked of a given default ref and tip; any doubt is false.
func (here Repo) AddsNothing(_ context.Context, base, tip string) bool {
	return guard.NewGit(nil).AddsNothingAt(here.Dir, base, tip)
}

// Defaults are the refs a branch may be finished against: the default ref named and the local
// branch of its name when that is another ref (merged into a local main that one session pushes
// later).
func (here Repo) Defaults(ctx context.Context, named remote.Default) []string {
	refs := []string{named.Ref}
	if local := "refs/heads/" + named.Short; local != named.Ref {
		if _, err := here.line(ctx, "rev-parse", "--verify", "--quiet", local+"^{commit}"); err == nil {
			refs = append(refs, local)
		}
	}
	return refs
}
