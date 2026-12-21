package tidy

import (
	"context"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/zima-oss/jackstay/internal/branchdone"
	"github.com/zima-oss/jackstay/internal/cards"
	"github.com/zima-oss/jackstay/internal/gitcli"
	"github.com/zima-oss/jackstay/internal/remote"
)

// gitTimeout bounds each call to git (a fetch or a worktree removal over a slow disk included).
const gitTimeout = 5 * time.Minute

// repo asks git about one folder.
type repo struct {
	dir string
}

func (here repo) git() gitcli.Git { return gitcli.Git{Dir: here.dir} }

func (here repo) run(ctx context.Context, args ...string) ([]byte, error) {
	bounded, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	return here.git().Run(bounded, args...)
}

// line is git's answer without its surrounding space ("" with the error when git refused). Never
// for a NUL-separated list of paths: a name may begin with a space.
func (here repo) line(ctx context.Context, args ...string) (string, error) {
	out, err := here.run(ctx, args...)
	return strings.TrimSpace(string(out)), err
}

func (here repo) succeeds(ctx context.Context, args ...string) bool {
	_, err := here.run(ctx, args...)
	return err == nil
}

// gitSaid is what git said on its standard error when it refused, cut to limit characters.
func gitSaid(err error, limit int) string {
	var exitErr *gitcli.ExitError
	said := err.Error()
	if errors.As(err, &exitErr) {
		said = exitErr.Diagnostic()
	}
	if len(said) > limit {
		said = said[:limit] + " …"
	}
	return said
}

// tipOf is the commit a local branch points to, "" when there is no such branch.
func (here repo) tipOf(ctx context.Context, branch string) string {
	tip, err := here.line(ctx, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch+"^{commit}")
	if err != nil {
		return ""
	}
	return tip
}

// defaultRefs are the refs a branch may be finished against (branchdone.Repo.Defaults).
func (here repo) defaultRefs(ctx context.Context, named remote.Default) []string {
	return branchdone.Repo{Dir: here.dir}.Defaults(ctx, named)
}

// ahead is how many commits of tip are not on ref; false when git cannot say.
func (here repo) ahead(ctx context.Context, ref, tip string) (int, bool) {
	return branchdone.Repo{Dir: here.dir}.Ahead(ctx, ref, tip)
}

// holds says whether commit head is here and has tip among its ancestors (or is it).
func (here repo) holds(ctx context.Context, head, tip string) bool {
	kind, err := here.line(ctx, "cat-file", "-t", head)
	if err != nil || kind != "commit" {
		return false
	}
	return here.succeeds(ctx, "merge-base", "--is-ancestor", tip, head)
}

// fetchPull makes the head of a pull request present here when it is not: GitHub keeps
// refs/pull/N/head of a merged pull request, whatever became of its branch. Only objects are
// fetched, no ref and no FETCH_HEAD is written.
func (here repo) fetchPull(ctx context.Context, remote string, number int, head string) bool {
	if remote == "" || head == "" || number <= 0 || strings.HasPrefix(remote, "-") {
		return false
	}
	if here.succeeds(ctx, "cat-file", "-e", head+"^{commit}") {
		return false
	}
	if !here.succeeds(ctx, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", remote, "refs/pull/"+strconv.Itoa(number)+"/head") {
		return false
	}
	return here.succeeds(ctx, "cat-file", "-e", head+"^{commit}")
}

// commits are the commits of a revision range (git log's options before it) with their whole
// messages, a child before its parents; none when git cannot list them.
func (here repo) commits(ctx context.Context, revisions string, options ...string) []cards.Commit {
	if strings.HasPrefix(revisions, "-") {
		return nil
	}
	arguments := append(append([]string{"log", "-z", "--topo-order", "--format=%H%x1f%B"}, options...), revisions, "--")
	out, err := here.run(ctx, arguments...)
	if err != nil {
		return nil
	}
	var found []cards.Commit
	for _, record := range strings.Split(string(out), "\x00") {
		if hash, message, ok := strings.Cut(record, "\x1f"); ok {
			found = append(found, cards.Commit{Hash: strings.TrimSpace(hash), Message: message})
		}
	}
	return found
}

// addsNothing is the guard's test asked of a given default ref and the tip tidy judged
// (branchdone.Repo.AddsNothing); any doubt is false.
func (here repo) addsNothing(ctx context.Context, base, tip string) bool {
	return branchdone.Repo{Dir: here.dir}.AddsNothing(ctx, base, tip)
}

// realPath is where a path really leads: the links of its longest existing part followed (a
// worktree whose folder is gone is still named by its parent's real path).
func realPath(target string) string {
	absolute, err := filepath.Abs(target)
	if err != nil {
		return filepath.Clean(target)
	}
	if resolved, err := filepath.EvalSymlinks(absolute); err == nil {
		return resolved
	}
	parent := filepath.Dir(absolute)
	if parent == absolute {
		return absolute
	}
	return filepath.Join(realPath(parent), filepath.Base(absolute))
}

// inside says whether place is folder or inside it (both real paths).
func inside(place, folder string) bool {
	return place == folder || strings.HasPrefix(place, strings.TrimSuffix(folder, "/")+"/")
}
