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
	if work.branch, err = work.currentBranch(); err != nil {
		return 0, err
	}
	if err := work.connect(); err != nil {
		return 0, err
	}
	if work.base, err = work.host.DefaultBranch(work.ctx); err != nil {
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
		return 0, failf(exitRefused, "%s is at %s, not %s, which the person approved: a push is outstanding, and an approved "+
			"merge never pushes; land it with `jst land`, then ask the person again", work.branch, short(local, 8), short(approved, 8))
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
