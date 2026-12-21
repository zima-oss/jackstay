package land

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/zima-oss/jackstay/internal/hosting"
)

// finish is steps 5 to 7 for a change through step 4, in one fixed order:
//
//  1. a change for a person (and no --confirm) is rechecked and handed over (exit 6);
//  2. otherwise the local checks run (nothing left behind, the Card line, the method);
//  3. the recheck (step 5) reads the change, the rules, the required checks and, last, the base
//     branch's tip on the host, and nothing local runs between it and the write;
//  4. the one write (step 6): a merge or an enqueue at the rechecked head, its answer settled by
//     reading the change, never by a second request;
//  5. the remote branch deleted under its lease (step 7).
func (work *session) finish(landing ready, deadline time.Time) (int, error) {
	if !landing.agentMay && !work.options.confirm {
		// A hand-over is judged as a merge would be: a description that fails its rules is refused,
		// not handed to a person to merge on a check result read by commit.
		if err := work.judgeDescriptionSent(landing); err != nil {
			return 0, err
		}
		if _, err := work.recheck(landing); err != nil {
			return 0, err
		}
		work.say("\n#%d is ready for a person: merge it on the host's page, or run `jst land --confirm` at a terminal "+
			"and type its number", landing.change.Number)
		work.say("head %s", landing.change.HeadSHA)
		return exitForPerson, nil
	}
	body, err := work.localChecks(landing)
	if err != nil {
		return 0, err
	}
	change, err := work.recheck(landing)
	if err != nil {
		return 0, err
	}
	return work.write(landing, change, body, deadline)
}

// localChecks are what this checkout judges before the recheck: no commit here left behind, a merge
// method the repository allows (and, where the base's Card line is in the description, one that
// lands it), and the description's Card line and changelog line. It returns the merge commit's
// message.
func (work *session) localChecks(landing ready) (string, error) {
	change := landing.change
	if err := work.nothingLeftBehind(change.Number, change.HeadSHA); err != nil {
		return "", err
	}
	method := methodOf(landing.base)
	if err := cardsNeedAMergeCommit(method, landing.cards != nil); err != nil {
		return "", err
	}
	if landing.rules.MethodsRead && !slices.Contains(landing.rules.Methods, method) {
		return "", failf(exitRefused, "the repository does not allow a %s merge (`land.method`); it allows: %v", method, landing.rules.Methods)
	}
	if err := work.judgeDescriptionSent(landing); err != nil {
		return "", err
	}
	if landing.hasBase && changedPassRequired(landing.base, landing.baseFile) {
		if err := work.requireChangedPass(change.HeadSHA, change.Base, change.BaseSHA); err != nil {
			return "", err
		}
	}
	return change.Body, nil
}

// judgeDescriptionSent judges the description that is the merge commit's message, exactly as it
// is sent, by the base's file: its Card line and its changelog line, on the merge with the judged
// base. The recheck after it stops if the description changes before the write.
func (work *session) judgeDescriptionSent(landing ready) error {
	change := landing.change
	if err := work.judgeDescription(landing.cards, change.BaseSHA, change.HeadSHA, change.Body); err != nil {
		return err
	}
	return work.judgeChangesLine(landing.baseFile, change.BaseSHA, change.HeadSHA, change.Body)
}

// recheck is step 5: the change, the rules and the required checks read again, the base branch's
// tip as the host has it now, and last the change once more. Anything moved stops with
// `moved`; the next run starts at step 2. It returns the change as last read: the write uses it.
func (work *session) recheck(landing ready) (hosting.Change, error) {
	now, err := work.readChange(landing.change.Number)
	if err != nil {
		return hosting.Change{}, err
	}
	if !sameIdentity(landing.change, now) {
		return hosting.Change{}, movedError(landing.change, now)
	}
	rules, err := work.host.Rules(work.ctx, now.Base)
	if err != nil {
		return hosting.Change{}, fmt.Errorf("the rules of %s: %w", now.Base, err)
	}
	if !sameRules(landing.rules, rules) {
		return hosting.Change{}, failf(exitMoved, "the rules of %s changed while #%d was judged; run it again", now.Base, now.Number)
	}
	if landing.gate == "" {
		if err := work.requiredStillPass(now, landing.required); err != nil {
			return hosting.Change{}, err
		}
	}
	tip, err := work.host.BranchTip(work.ctx, now.Base)
	if err != nil {
		return hosting.Change{}, fmt.Errorf("the tip of %s: %w", now.Base, err)
	}
	if tip != landing.change.BaseSHA {
		return hosting.Change{}, failf(exitMoved, "%s is at %s on the host, not at %s where #%d was judged: "+
			"merge it into the branch (`jst sync` does that for the default branch), run the gate again, then jst land again",
			now.Base, short(tip, 8), short(landing.change.BaseSHA, 8), now.Number)
	}
	// The last read before the write: its base, head and description are what the write binds to.
	last, err := work.readChange(now.Number)
	if err != nil {
		return hosting.Change{}, err
	}
	if !sameIdentity(now, last) {
		return hosting.Change{}, movedError(now, last)
	}
	return last, nil
}

// write is step 6, then step 7: one merge or enqueue at the rechecked head.
func (work *session) write(landing ready, change hosting.Change, body string, deadline time.Time) (int, error) {
	headSHA := change.HeadSHA
	if approved := work.deps.ApprovedHead; work.deps.Approval != "" && headSHA != approved {
		return 0, movedError(hosting.Change{Number: change.Number, HeadSHA: approved}, change)
	}
	queued := landing.rules.QueueRead && landing.rules.Queue
	var answer hosting.Merged
	var asked error
	if queued {
		if asked = work.host.Enqueue(work.ctx, change, headSHA); asked == nil {
			work.say("#%d is in the host's merge queue at %s", change.Number, short(headSHA, 10))
		}
	} else {
		answer, asked = work.host.Merge(work.ctx, change, hosting.MergeRequest{Method: methodOf(landing.base), ExpectedHead: headSHA, Body: body})
	}
	landed, err := work.readChange(change.Number)
	if err != nil {
		return 0, fmt.Errorf("whether #%d merged: %w", change.Number, err)
	}
	for queued && asked == nil && !landed.Merged() && landed.State == "open" {
		more, err := work.sleepUntil(deadline, work.options.interval)
		if err != nil {
			return 0, err
		}
		if !more {
			return 0, failf(exitPending, "#%d is still in the merge queue at the deadline; the remote branch is kept", change.Number)
		}
		if landed, err = work.readChange(change.Number); err != nil {
			return 0, err
		}
	}
	if !landed.Merged() {
		if asked != nil {
			return 0, fmt.Errorf("the host did not merge #%d at %s: %w", change.Number, short(headSHA, 10), asked)
		}
		if landed.State != "open" {
			return 0, failf(exitRefused, "#%d is %s, not merged", change.Number, landed.State)
		}
		return 0, failf(exitPending, "#%d is not merged yet (the host holds it); the remote branch is kept", change.Number)
	}
	if landed.HeadSHA != headSHA {
		return 0, failf(exitUnexpected, "#%d merged at %s, not at %s, the head that was checked; inspect it before cleaning up",
			change.Number, short(landed.HeadSHA, 10), short(headSHA, 10))
	}
	switch {
	case asked != nil:
		work.say("#%d: the answer to the merge was lost (%v); the host says it merged at %s", change.Number, asked, short(headSHA, 10))
	case answer.SHA != "":
		work.say("merged #%d into %s (%s)", change.Number, landed.Base, short(answer.SHA, 10))
	default:
		work.say("merged #%d into %s", change.Number, landed.Base)
	}
	work.deleteRemoteBranch(landed, headSHA)
	work.say("this checkout is left as it is: still on %s. `jst tidy --fix --branch %s` removes the branch once nothing would "+
		"be lost.", work.branch, work.branch)
	return exitLanded, nil
}

// requiredStillPass reads the checks afresh: a required check no longer passing means moved.
func (work *session) requiredStillPass(now hosting.Change, required []hosting.RequiredCheck) error {
	checks, err := work.host.Checks(work.ctx, now)
	if err != nil {
		return fmt.Errorf("the checks of #%d: %w", now.Number, err)
	}
	judged := hosting.Judge(checks, required)
	if len(judged.Failed) > 0 || len(judged.Pending) > 0 {
		return failf(exitMoved, "a required check of #%d no longer passes (%s); run it again", now.Number,
			strings.Join(append(names(judged.Failed), judged.Pending...), ", "))
	}
	return nil
}
