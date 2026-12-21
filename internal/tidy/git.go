package tidy

import (
	"context"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/zima-oss/jackstay/internal/cards"
	"github.com/zima-oss/jackstay/internal/gitcli"
	"github.com/zima-oss/jackstay/internal/guard"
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

// ahead is how many commits of tip are not on ref; false when git cannot say.
func (here repo) ahead(ctx context.Context, ref, tip string) (int, bool) {
	text, err := here.line(ctx, "rev-list", "--count", ref+".."+tip)
	if err != nil {
		return 0, false
	}
	count, err := strconv.Atoi(text)
	return count, err == nil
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

// commitsSince are the commits on ref that tip lacks (those since their merge base), newest first;
// none when git cannot say.
func (here repo) commitsSince(ctx context.Context, ref, tip string) []cards.Commit {
	return here.commits(ctx, tip+".."+ref)
}

// changeIn says whether tip's own change is still in ref. With B the merge base of tip and ref,
// B..tip is taken back out of ref in memory (`git merge-tree --write-tree --merge-base tip ref B`);
// the change is there when that changes a path of ref that does not conflict. A path that
// conflicts tells nothing: a later change rewrote it, whether the slice's change is under it (a
// batch that resolved overlapping slices) or was taken out (a slice reverted from such a batch).
// So a slice whose every path conflicts is kept, the safe direction. Any doubt is false.
func (here repo) changeIn(ctx context.Context, ref, tip string) bool {
	base, err := here.line(ctx, "merge-base", tip, ref)
	if err != nil || base == "" {
		return false
	}
	bounded, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	// --stdin answers "<clean 1|0>\0<tree>\0<conflicted path>\0…\0" for a clean and a conflicted
	// merge alike.
	answer, err := here.git().RunInput(bounded, []byte(tip+" -- "+ref+" "+base+"\n"),
		"merge-tree", "--write-tree", "--stdin", "-z", "--name-only", "--no-messages")
	words := strings.Split(string(answer), "\x00")
	if err != nil || len(words) < 2 || (words[0] != "0" && words[0] != "1") || words[1] == "" {
		return false
	}
	conflicted := map[string]bool{}
	for _, name := range words[2:] {
		if name == "" {
			break
		}
		conflicted[name] = true
	}
	changed, err := here.run(ctx, "diff-tree", "-r", "-z", "--name-only", "--no-renames", ref+"^{tree}", words[1])
	if err != nil {
		return false
	}
	for _, name := range strings.Split(string(changed), "\x00") {
		if name != "" && !conflicted[name] {
			return true
		}
	}
	return false
}

// commits are the commits of a revision range with their whole messages, newest first; none when
// git cannot list them.
func (here repo) commits(ctx context.Context, revisions string) []cards.Commit {
	if strings.HasPrefix(revisions, "-") {
		return nil
	}
	out, err := here.run(ctx, "log", "-z", "--format=%H%x1f%B", revisions, "--")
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

// addsNothing is the guard's test (docs/design/guard.md section 0, "A branch that adds nothing"),
// asked of a given default ref and the tip tidy judged; any doubt is false.
func (here repo) addsNothing(_ context.Context, base, tip string) bool {
	return guard.NewGit(nil).AddsNothingAt(here.dir, base, tip)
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
