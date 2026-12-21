package tidy

import (
	"context"
	"errors"
	"fmt"

	"github.com/zima-oss/jackstay/internal/branchdone"
	"github.com/zima-oss/jackstay/internal/githubapi"
)

// The identifiers of the verdicts, the reasons an item is kept and the notes (the --json facts).
const (
	whyMerged          = branchdone.Merged
	whyAddsNothing     = branchdone.AddsNothing
	whyBatchLanded     = "batch-landed"
	whyBatchUnknown    = "batch-landing-unknown"
	whyBatchUndone     = "batch-landing-undone"
	whyPullMerged      = "pr-merged"
	whyDetachedOnMain  = "detached-on-default"
	whyDetachedHeld    = "detached-held"
	whyDefault         = "default-branch"
	whyNoBranch        = "no-such-branch"
	whyPullOpen        = "pr-open"
	whySearchOpen      = "pr-search-open"
	whyGitHubUnknown   = "github-unknown"
	whySearchUnknown   = "github-search-unknown"
	whyAfterMerged     = "commits-after-merged-pr"
	whyOwnWork         = "own-work"
	whyCheckedOut      = "checked-out"
	whyDetachedUnheld  = "detached-unheld"
	whyNoCommit        = "no-commit"
	whyLocked          = "locked"
	whyHiddenEdits     = "hidden-edits"
	whyUncommitted     = "uncommitted"
	whyClassKeep       = "class-keep"
	whyClassesUnknown  = "classes-unknown"
	whySalvageLimit    = "salvage-over-limit"
	whyStatusFailed    = "git-status-failed"
	whyInUse           = "in-use"
	whyProcessPartial  = "process-view-partial"
	whyProcessUnusable = "process-table-unreadable"

	noteFetchFailed     = "fetch-failed"
	noteNoRemote        = "no-remote"
	noteRemoteUnclear   = "remote-unclear"
	noteNoDefault       = "no-default-branch"
	noteConfig          = "config-unusable"
	noteGitHubOff       = "github-not-asked"
	noteGitHubMissing   = "github-unavailable"
	noteGitHubToken     = "github-token"
	noteGitHubFailed    = "github-failed"
	noteSearchFailed    = "github-search-failed"
	noteSearchRefused   = "github-search-refused"
	noteProcessUnusable = "process-table-unreadable"
	noteBatchUnknown    = "batch-landing-unknown"
)

// A reason is a verdict or a reason to keep an item: an identifier and its words.
type reason struct {
	ID     string `json:"id"`
	Detail string `json:"detail"`
}

// A note is something the report says about the whole run.
type note = reason

// pullRequests is what tidy asks GitHub (internal/githubapi.Client, or githubfake in tests).
type pullRequests interface {
	PullRequestsByHead(ctx context.Context, head, state string) ([]githubapi.PullRequest, error)
	SearchPullRequestsBySHA(ctx context.Context, sha string) ([]githubapi.PullRequest, error)
}

// hub is GitHub for the project's repository.
type hub struct {
	client pullRequests
	// owner is the repository's owner, for REST's `owner:branch` head filter.
	owner string
}

// ancestry is what the verdict asks git about commits.
type ancestry interface {
	// ahead is how many commits of tip are not on ref (false: git cannot say).
	ahead(ctx context.Context, ref, tip string) (int, bool)
	// addsNothing is the guard's test of tip against the default ref base.
	addsNothing(ctx context.Context, base, tip string) bool
	// holds says whether commit head is here and holds tip.
	holds(ctx context.Context, head, tip string) bool
	// fetchPull fetches the head of pull request number from remote when commit head is not here
	// (a head GitHub moved on, by a conflict fix or an update of the branch there, and nobody
	// fetched); it says whether head is here afterwards.
	fetchPull(ctx context.Context, remote string, number int, head string) bool
	// landedByMerge are the slices of the batches merged into ref since tip that landed with
	// them: `SLICE@TIP` → the batch's name (landedByMerge in batches.go).
	landedByMerge(ctx context.Context, ref, tip string) map[string]string
}

// judge decides whether a branch is finished (docs/design/implementation.md section 8.4, the first table).
type judge struct {
	git ancestry
	// hub is nil when GitHub is not asked; the report says why.
	hub          *hub
	defaultRef   string
	defaultShort string
	// defaults are the refs a branch may be finished against: the default ref and the local branch
	// of its name (merged into a local main that one session pushes later).
	defaults []string
	// remote is the remote the pull requests live on ("" when there is none).
	remote string
	// landedBatches are the members of the local batch branches that landed: `SLICE@TIP` → the
	// batch's name (read before any branch is judged).
	landedBatches map[string]string
	// unknownBatches are the members of the local batch branches only GitHub could show landed,
	// when it could not be asked: `SLICE@TIP` → why.
	unknownBatches map[string]string
	// verdicts are the verdicts given, by `NAME@TIP`: a batch branch is judged before its slices
	// and once more in the report, and GitHub is asked once.
	verdicts map[string]verdict
	notes    []note
}

type verdict struct {
	finished bool
	why      reason
	// pull is the merged pull request a pr-merged verdict rests on (0 for the others).
	pull int
}

func finished(id, format string, values ...any) verdict {
	return verdict{finished: true, why: reason{ID: id, Detail: fmt.Sprintf(format, values...)}}
}

func kept(id, format string, values ...any) verdict {
	return verdict{why: reason{ID: id, Detail: fmt.Sprintf(format, values...)}}
}

func (judge *judge) say(id, format string, values ...any) {
	judge.notes = append(judge.notes, note{ID: id, Detail: fmt.Sprintf(format, values...)})
}

// branch is the verdict on a local branch at tip ("" when there is no such branch). Every question
// is asked of that one commit. An open pull request keeps it whatever git says, so GitHub is asked
// first: for pull requests from a branch of its name and, when there is none, for those that hold
// its tip.
func (judge *judge) branch(ctx context.Context, name, tip string) verdict {
	if given, ok := judge.verdicts[name+"@"+tip]; ok {
		return given
	}
	given := judge.decide(ctx, name, tip)
	if judge.verdicts == nil {
		judge.verdicts = map[string]verdict{}
	}
	judge.verdicts[name+"@"+tip] = given
	return given
}

// keep sets the verdict on branch name at tip, before it is judged: a batch branch whose landing is
// undone or unknown stays, whatever git or GitHub would say of it.
func (judge *judge) keep(name, tip, id, format string, values ...any) {
	if judge.verdicts == nil {
		judge.verdicts = map[string]verdict{}
	}
	judge.verdicts[name+"@"+tip] = kept(id, format, values...)
}

// decide is branch's verdict, asked once.
func (judge *judge) decide(ctx context.Context, name, tip string) verdict {
	if name == judge.defaultShort || "refs/heads/"+name == judge.defaultRef {
		return kept(whyDefault, "the default branch")
	}
	if tip == "" {
		return kept(whyNoBranch, "no such branch")
	}
	var pulls, held []githubapi.PullRequest
	if judge.hub != nil {
		found, err := judge.hub.client.PullRequestsByHead(ctx, judge.hub.owner+":"+name, "all")
		if err != nil {
			judge.say(noteGitHubFailed, "GitHub could not list the pull requests of %s (%v): it is kept", name, err)
			return kept(whyGitHubUnknown, "GitHub could not say whether a pull request from it is open")
		}
		pulls = found
		if open, ok := firstOpen(pulls); ok {
			return kept(whyPullOpen, "pull request #%d is open", open.Number)
		}
		if len(pulls) == 0 {
			// No pull request from a branch of this name: the same commits may have gone up under
			// another name (`pr-235` fetched from #235, a branch renamed before the push), and an
			// open one keeps the branch even when git calls it merged (docs/design/implementation.md section 8.4).
			if held, err = judge.hub.client.SearchPullRequestsBySHA(ctx, tip); err != nil {
				var limited *githubapi.RateLimitedError
				if errors.As(err, &limited) {
					judge.say(noteSearchRefused, "GitHub refused the search for %s's tip (%v): it is kept", name, err)
				} else {
					judge.say(noteSearchFailed, "GitHub could not search the pull requests that hold %s's tip (%v): it is kept", name, err)
				}
				return kept(whySearchUnknown, "no pull request from it, and GitHub could not say which ones hold its tip")
			}
			if open, ok := firstOpen(held); ok {
				return kept(whySearchOpen, "pull request #%d holds this tip and is open", open.Number)
			}
		}
	}
	if found, ok := judge.byGit(ctx, tip); ok {
		return found
	}
	if found, ok := judge.landedInBatch(ctx, name, tip); ok {
		return found
	}
	if found, ok := judge.mergedHolding(ctx, tip, pulls); ok {
		return found
	}
	for _, pull := range pulls {
		if pull.Merged {
			return kept(whyAfterMerged, "#%d was merged at %s, and this branch has commits that are not in it",
				pull.Number, short(pull.HeadSHA))
		}
	}
	if found, ok := judge.mergedHolding(ctx, tip, held); ok {
		return found
	}
	if why, ok := judge.unknownBatches[name+"@"+tip]; ok {
		return kept(whyBatchUnknown, "%s", why)
	}
	return kept(whyOwnWork, "work of its own that is not on the default branch and not in a merged pull request")
}

// byGit is the merged or adds-nothing verdict, git's alone (branchdone.ByGit).
func (judge *judge) byGit(ctx context.Context, tip string) (verdict, bool) {
	if id, detail, done := branchdone.ByGit(ctx, askAncestry{judge.git}, judge.defaults, tip); done {
		return finished(id, "%s", detail), true
	}
	return verdict{}, false
}

// askAncestry asks branchdone's questions of the judge's git.
type askAncestry struct{ git ancestry }

func (ask askAncestry) Ahead(ctx context.Context, ref, tip string) (int, bool) {
	return ask.git.ahead(ctx, ref, tip)
}

func (ask askAncestry) AddsNothing(ctx context.Context, base, tip string) bool {
	return ask.git.addsNothing(ctx, base, tip)
}

// landedInBatch is the batch-landed verdict when a batch that landed took this branch at this very
// tip (docs/design/implementation.md section 8.7): a local batch branch merged into a default ref
// or adding nothing to it (landedBatches), or a batch merged into a default ref (landedByMerge).
// Overlapping slices whose conflicts the batch resolved do not merge cleanly into the default
// branch, so adds-nothing cannot find them finished. Only commits are read, never the member lines
// of a squash's message: a revert there names no commit that can be judged.
func (judge *judge) landedInBatch(ctx context.Context, name, tip string) (verdict, bool) {
	line := name + "@" + tip
	if batch, ok := judge.landedBatches[line]; ok {
		return finished(whyBatchLanded, "landed in batch %s (Batch-member: %s), whose branch landed",
			batch, line), true
	}
	for _, ref := range judge.defaults {
		if batch, ok := judge.git.landedByMerge(ctx, ref, tip)[line]; ok {
			return finished(whyBatchLanded, "landed in batch %s, merged into %s (Batch-member: %s)", batch, ref, line), true
		}
	}
	return verdict{}, false
}

func firstOpen(pulls []githubapi.PullRequest) (githubapi.PullRequest, bool) {
	for _, pull := range pulls {
		if pull.State == "open" {
			return pull, true
		}
	}
	return githubapi.PullRequest{}, false
}

// mergedHolding is the pr-merged verdict when one of pulls was merged with tip as its head or with
// a head that holds tip.
func (judge *judge) mergedHolding(ctx context.Context, tip string, pulls []githubapi.PullRequest) (verdict, bool) {
	for _, pull := range pulls {
		if !pull.Merged || pull.HeadSHA == "" {
			continue
		}
		source := ""
		if pull.Head != "" {
			source = " (from " + pull.Head + ")"
		}
		if pull.HeadSHA == tip {
			found := finished(whyPullMerged, "pr-merged: #%d%s was merged with this very tip", pull.Number, source)
			found.pull = pull.Number
			return found, true
		}
		if judge.git.holds(ctx, pull.HeadSHA, tip) ||
			(judge.git.fetchPull(ctx, judge.remote, pull.Number, pull.HeadSHA) && judge.git.holds(ctx, pull.HeadSHA, tip)) {
			found := finished(whyPullMerged, "pr-merged: #%d%s was merged at %s, which holds this tip",
				pull.Number, source, short(pull.HeadSHA))
			found.pull = pull.Number
			return found, true
		}
	}
	return verdict{}, false
}

func short(sha string) string {
	if len(sha) > 8 {
		return sha[:8]
	}
	return sha
}
