package scopes

import (
	"context"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/zima-oss/jackstay/internal/receipts"
	"github.com/zima-oss/jackstay/internal/testcache"
)

// PinnedGate runs the gate in a clean copy of an exact commit for the merge queue.
// It returns the recorded gate ID only when tracked inputs stayed pinned and the gate passed.
func PinnedGate(commit string, stdout, stderr io.Writer) (gateRunID string, status int) {
	base, err := newTester(stdout, stderr)
	if err != nil {
		receipts.Say(stderr, "the working folder cannot be read: %v", err)
		return "", statusRefused
	}
	return base.pinnedGate(commit)
}

func (base *tester) pinnedGate(commit string) (string, int) {
	base.pin = &gatePin{commit: commit}
	status := base.scope([]string{"gate", "--commit", commit})
	return base.pin.runID, status
}

// gatePin belongs to one pinned gate: the exact commit, and the run that vouches for it.
type gatePin struct {
	commit string
	runID  string
}

// treeGuard watches the tree of one run on a clean copy: as a graph run starts, after each node's
// command, and at the end. The copy must stay at its commit with nothing changed, staged or
// untracked (what .gitignore hides aside), or the run proves nothing about the commit. A pinned
// gate also checks that every tracked entry is plain and keeps every tracked file's stamps, which
// catch a file rewritten and restored to the same bytes. The first problem found stays: the run
// is unjudged, and nothing starts after it.
type treeGuard struct {
	commit  string
	pinned  bool
	stamps  map[string]unix.Stat_t
	problem string
}

// treeProblem is why the clean copy's tree no longer stands for its commit, or "" (also without a
// clean copy). after names the node that just ran, for the words of a problem found now.
func (proj *project) treeProblem(after string) string {
	if proj.guard == nil {
		return ""
	}
	if proj.guard.problem == "" {
		if why := proj.checkTree(); why != "" {
			proj.guard.problem = "clean copy: " + why
			if after != "" {
				proj.guard.problem = "clean copy, after step " + after + ": " + why
			}
		}
	}
	return proj.guard.problem
}

// knownTreeProblem is the problem the guard has found so far, without looking again: what keeps
// a node from starting.
func (proj *project) knownTreeProblem() string {
	if proj.guard == nil {
		return ""
	}
	return proj.guard.problem
}

// treeBudget bounds each git question of the guard, as the run log's own questions are bounded.
const treeBudget = 120 * time.Second

func (proj *project) checkTree() string {
	ctx, cancel := context.WithTimeout(proj.ctx, treeBudget)
	defer cancel()
	head, err := proj.git(ctx, proj.root, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	if err != nil || strings.TrimSpace(string(head)) != proj.guard.commit {
		return "HEAD differs from the selected commit or cannot be read"
	}
	// `normal` names an untracked folder once instead of walking it: one is enough to fail.
	status, err := proj.git(ctx, proj.root, "-c", "core.fsmonitor=false", "-c", "core.fileMode=true",
		"status", "--porcelain=v1", "--untracked-files=normal", "--ignore-submodules=none", "-z")
	if err != nil {
		return "Git status could not be read"
	}
	if changes := zeroSeparated(status); len(changes) != 0 {
		return fmt.Sprintf("a step changed the tree or the index (%s)", changes[0])
	}
	if !proj.guard.pinned {
		return ""
	}
	listed, err := proj.git(ctx, proj.root, "ls-files", "-v", "-z")
	if err != nil {
		return "Git could not list the tracked files"
	}
	var names []string
	for _, entry := range zeroSeparated(listed) {
		tag, name, ok := strings.Cut(entry, " ")
		if !ok || tag != "H" || !filepath.IsLocal(name) {
			return "Git did not verify every tracked entry"
		}
		names = append(names, name)
	}
	stamps, err := testcache.Stamps(proj.root, names)
	if err != nil {
		return "tracked file " + err.Error()
	}
	if proj.guard.stamps == nil {
		proj.guard.stamps = stamps
	} else if !maps.Equal(proj.guard.stamps, stamps) {
		return "a tracked file was rewritten during the gate"
	}
	return ""
}
