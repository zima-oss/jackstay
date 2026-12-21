package land

import (
	"regexp"
	"strconv"
	"strings"
)

// fullCommit is a full commit id (SHA-1 or SHA-256).
var fullCommit = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// runApproved is the merge a person approved in an MCP client (`jst mcp`'s land.confirm): change
// Deps.Approval at Deps.ApprovedHead. It changes nothing before the merge: no push, no change
// request opened, no description rewritten, no branch updated on the host. The change must be open
// at exactly the approved head and this branch at it; the policy and the required checks are
// judged at that head, then rechecked, and the host is asked to merge with that head as the
// expected one, so a head that moves in between makes the host refuse.
func (work *session) runApproved() (int, error) {
	number, err := strconv.Atoi(work.deps.Approval)
	if err != nil || number <= 0 {
		return 0, failf(exitInvalid, "the approved change %q is not a number", work.deps.Approval)
	}
	approved := work.deps.ApprovedHead
	if err := work.openCheckout(); err != nil {
		return 0, err
	}
	change, open, err := work.selectChange()
	if err != nil {
		return 0, err
	}
	if !open {
		return 0, failf(exitRefused, "no change request is open from %s: a person approves an open one", work.branch)
	}
	if change.Number != number {
		return 0, failf(exitRefused, "#%d was approved, but the change from %s is #%d: not merging", number, work.branch, change.Number)
	}
	work.base = change.Base
	if work.remoteName, err = work.pushRemote(); err != nil {
		return 0, err
	}
	if err := work.verifyPushRemote(work.remoteName); err != nil {
		return 0, err
	}
	if change.HeadSHA != approved {
		return 0, failf(exitMoved, "the head of #%d is %s, not %s, which the person approved: show them the new head",
			number, short(change.HeadSHA, 8), short(approved, 8))
	}
	local, err := work.gitLine("rev-parse", "refs/heads/"+work.branch)
	if err != nil {
		return 0, failf(exitRefused, "%s cannot be read: %v", work.branch, err)
	}
	if local != approved {
		return 0, work.localNotApproved(number, local, approved)
	}
	work.say("a person approved merging #%d at %s in the MCP client: judging it at that head, then merging", number, approved)
	deadline := work.deps.Clock.Now().Add(work.options.timeout)
	ready, code, err := work.prepareLanding(number, approved, deadline)
	if err != nil || code != exitLanded {
		return code, err
	}
	for _, reason := range ready.reasons {
		work.say("for a person: %s", strings.TrimSpace(reason))
	}
	return work.finish(ready, deadline)
}

// localNotApproved is the refusal for this branch at local, not at the approved head: behind it
// (the host updated the branch: fast-forward), ahead of it (commits not pushed), or apart.
func (work *session) localNotApproved(number int, local, approved string) error {
	if err := work.haveCommit(number, approved); err != nil {
		return err
	}
	ancestor := func(older, newer string) bool {
		_, err := work.git.Run(work.ctx, "merge-base", "--is-ancestor", older, newer)
		return err == nil
	}
	switch {
	case ancestor(local, approved):
		return failf(exitRefused, "%s is at %s, behind %s, the approved head (the host updated the branch): fast-forward it "+
			"with `git merge --ff-only %s`, then call land.confirm again with the same approval", work.branch, short(local, 8),
			short(approved, 8), approved)
	case ancestor(approved, local):
		return failf(exitRefused, "%s is at %s, with commits after %s, the approved head, not pushed: an approved merge never "+
			"pushes; land them with `jst land`, then ask the person again", work.branch, short(local, 8), short(approved, 8))
	default:
		return failf(exitRefused, "%s is at %s, apart from %s, the approved head: bring them together with `jst sync` or "+
			"`git pull`, land with `jst land`, then ask the person again", work.branch, short(local, 8), short(approved, 8))
	}
}
