package gh

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/githubapi"
	"github.com/zima-oss/jackstay/internal/hosting"
)

// settled are the buckets of a finished check; pending is not one of them.
var settled = map[githubapi.Bucket]bool{githubapi.Pass: true, githubapi.Fail: true, githubapi.Skipping: true, githubapi.Cancel: true}

// failing are the settled buckets that are not a pass: a cancelled check is red too.
func failing(bucket githubapi.Bucket) bool {
	return bucket == githubapi.Fail || bucket == githubapi.Cancel
}

// waitOptions are wait's flags.
type waitOptions struct {
	timeout  time.Duration
	interval time.Duration
	lines    int
	anyHead  bool
}

func (work *session) waitFlags(name string, args []string, most int) ([]string, waitOptions, error) {
	timeoutDefault, intervalDefault, linesDefault := work.waitDefaults()
	flags := commandFlags(work.name+" "+name, work.deps.Stderr)
	timeout := flags.Float64("timeout", timeoutDefault, "seconds to wait for every check to settle")
	interval := flags.Float64("interval", intervalDefault, "seconds between looks")
	lines := flags.Int("lines", linesDefault, "log lines to show per failed check")
	anyHead := flags.Bool("any-head", false, "follow the pull request's head when it moves (do not stop with exit 4)")
	positional, err := parseFlags(flags, args, most)
	if err != nil {
		return nil, waitOptions{}, err
	}
	options := waitOptions{lines: *lines, anyHead: *anyHead}
	if options.timeout, err = duration("timeout", *timeout, false); err != nil {
		return nil, waitOptions{}, err
	}
	if options.interval, err = duration("interval", *interval, true); err != nil {
		return nil, waitOptions{}, err
	}
	if options.lines < 1 {
		return nil, waitOptions{}, failf(exitRequest, "--lines must be above 0")
	}
	return positional, options, nil
}

func runCIWait(work *session, args []string) (int, error) {
	positional, options, err := work.waitFlags("wait", args, 1)
	if err != nil {
		return 0, err
	}
	target, _, err := parsePullTarget(firstOf(positional))
	if err != nil {
		return 0, err
	}
	return work.withCIWaitBudget(options.timeout, func(started, deadline time.Time) (int, error) {
		number, err := work.resolvePull(target)
		if err != nil {
			return 0, err
		}
		return work.ciWaitUntil(number, options, started, deadline)
	})
}

func runCIStatus(work *session, args []string) (int, error) {
	positional, err := parseFlags(commandFlags(work.name+" status", work.deps.Stderr), args, 1)
	if err != nil {
		return 0, err
	}
	target, _, err := parsePullTarget(firstOf(positional))
	if err != nil {
		return 0, err
	}
	number, err := work.resolvePull(target)
	if err != nil {
		return 0, err
	}
	return work.ciStatus(number)
}

func firstOf(words []string) string {
	if len(words) == 0 {
		return ""
	}
	return words[0]
}

// checkEvidence binds the result to the pull request and the commits whose checks were read.
type checkEvidence struct {
	repository string
	pull       githubapi.PullRequest
}

func (seen checkEvidence) confirm(repository string, now githubapi.PullRequest) error {
	before := seen.pull
	switch {
	case !strings.EqualFold(seen.repository, repository), before.Number != now.Number, before.Head != now.Head,
		!strings.EqualFold(before.HeadRepository, now.HeadRepository), !strings.EqualFold(before.BaseRepository, now.BaseRepository):
		return failf(exitMoved, "the identity of #%d changed after its checks were read; run it again", before.Number)
	case before.HeadSHA != now.HeadSHA:
		return failf(exitMoved, "the head of #%d changed from %s to %s after its checks were read; run it again",
			before.Number, short(before.HeadSHA, 8), short(now.HeadSHA, 8))
	case before.Base != now.Base:
		return failf(exitMoved, "the base of #%d changed from %s to %s after its checks were read; run it again",
			before.Number, before.Base, now.Base)
	case before.BaseSHA != "" && before.BaseSHA != now.BaseSHA:
		return failf(exitMoved, "the base commit of #%d changed after its checks were read (checked %s); run it again",
			before.Number, short(before.BaseSHA, 8))
	}
	return nil
}

// ciWait blocks until every check on the pull request's head has settled: 0 all passed or
// skipped, 1 one failed or was cancelled (and why is printed), 3 the deadline passed with checks
// pending or none registered, 4 the head moved.
func (work *session) ciWait(number int, options waitOptions) (int, error) {
	return work.withCIWaitBudget(options.timeout, func(started, deadline time.Time) (int, error) {
		return work.ciWaitUntil(number, options, started, deadline)
	})
}

// withCIWaitBudget bounds the GitHub requests of a wait, including authentication and branch
// lookup; the session's original context is restored after it.
func (work *session) withCIWaitBudget(timeout time.Duration, wait func(started, deadline time.Time) (int, error)) (int, error) {
	started := work.deps.Clock.Now()
	budget := timeout
	if budget == 0 {
		budget = 10 * time.Second // one immediate look may still need several requests
	}
	original := work.ctx
	ctx, cancel := context.WithTimeout(original, budget)
	work.ctx = ctx
	defer func() {
		work.ctx = original
		cancel()
	}()
	code, err := wait(started, started.Add(timeout))
	if errors.Is(ctx.Err(), context.DeadlineExceeded) && (code != exitNotFine || err != nil) {
		return 0, failf(exitPending, "the check wait reached its deadline after %s while asking GitHub", humanSeconds(budget))
	}
	return code, err
}

func (work *session) ciWaitUntil(number int, options waitOptions, started, deadline time.Time) (int, error) {
	work.notePull(number, "")
	pull, err := work.github.PullRequest(work.ctx, number)
	if err != nil {
		return 0, fmt.Errorf("pull request #%d: %w", number, err)
	}
	head := pull.HeadSHA
	work.say("PR #%d (%s) head %s in %s", number, pull.Head, short(head, 8), work.repository)
	nextLook := func() (bool, error) {
		more, err := work.sleepUntil(deadline, options.interval)
		return more && work.deps.Clock.Now().Before(deadline), err
	}
	announced := false
	expected := &expectations{}
	// based is the pull request as last read: the base its required checks are read for.
	based := pull
	for {
		work.notePull(number, head)
		// The evidence is read in one order on every look: what the rows are judged against (the
		// base's required checks, the head's workflow runs in flight), then the rows, then the
		// head. A run that finishes after it was listed shows in the rows; the head compared last
		// means everything read is that head's.
		seen, err := work.readEvidence(expected, based, head)
		if err != nil {
			return 0, err
		}
		rows, err := work.github.Checks(work.ctx, head)
		if err != nil {
			return 0, fmt.Errorf("the checks of %s: %w", short(head, 8), err)
		}
		now, err := work.github.PullRequest(work.ctx, number)
		if err != nil {
			return 0, fmt.Errorf("pull request #%d: %w", number, err)
		}
		if now.HeadSHA != head {
			if !options.anyHead {
				return 0, failf(exitMoved, "the head of #%d moved from %s to %s while waiting. Checks for the old commit say "+
					"nothing about the new one; re-run against the new head.", number, short(head, 8), short(now.HeadSHA, 8))
			}
			work.say("the head of #%d moved from %s to %s; following it (--any-head)", number, short(head, 8), short(now.HeadSHA, 8))
			head, based = now.HeadSHA, now
			if !work.deps.Clock.Now().Before(deadline) {
				return 0, failf(exitPending, "the head of #%d was still moving after %s", number, humanSeconds(options.timeout))
			}
			continue
		}
		if now.Base != based.Base || now.BaseSHA != based.BaseSHA {
			// The required checks were read for another base: read them again before judging.
			based = now
			if !work.deps.Clock.Now().Before(deadline) {
				return 0, failf(exitPending, "the base of #%d was still moving after %s", number, humanSeconds(options.timeout))
			}
			continue
		}
		if len(rows) == 0 {
			// Queued but nothing registered: the state four hand-rolled loops took for "finished".
			if !announced {
				work.say("no checks registered for this commit yet — waiting for the run to appear (this is not a pass)")
				announced = true
			}
			more, err := nextLook()
			if err != nil {
				return 0, err
			}
			if !more {
				return 0, failf(exitPending, "no check ever registered for %s within %s. Either no workflow matches this branch, "+
					"or a `runs-on` label matches no runner — a mistyped label is a job that queues for ever.",
					short(head, 8), humanSeconds(options.timeout))
			}
			continue
		}
		rows, replacements, err := work.reconcileCancelled(rows, head, number)
		if err != nil {
			return 0, err
		}
		if len(replacements) > 0 {
			confirmed, err := work.github.PullRequest(work.ctx, number)
			if err != nil {
				return 0, fmt.Errorf("pull request #%d: %w", number, err)
			}
			if err := (checkEvidence{repository: work.repository, pull: now}).confirm(work.repository, confirmed); err != nil {
				return 0, err
			}
		}
		for _, replacement := range replacements {
			work.say("%s", replacement)
		}
		weighed := weigh(rows)
		pending := append(weighed.pending, seen.pending(rows, head)...)
		if len(pending) > 0 && len(weighed.failed) == 0 {
			names := strings.Join(pending[:min(4, len(pending))], ", ")
			if len(pending) > 4 {
				names += fmt.Sprintf(" (+%d)", len(pending)-4)
			}
			work.say("  %s: %d pending — %s", humanSeconds(work.deps.Clock.Now().Sub(started)), len(pending), names)
			more, err := nextLook()
			if err != nil {
				return 0, err
			}
			if !more {
				work.say("\n%s", summarise(rows))
				return 0, failf(exitPending, "still pending after %s: %s", humanSeconds(options.timeout), strings.Join(pending, ", "))
			}
			continue
		}
		work.say("\n%s", summarise(rows))
		work.say("\n(%d check runs attached to %s)", checkRuns(rows), short(head, 8))
		for _, line := range weighed.notes() {
			work.say("%s", line)
		}
		if len(weighed.failed) > 0 {
			work.say("%s", work.failureDetail(weighed.failed, options.lines))
			work.say("\nRED: %d of %d checks did not pass.", len(weighed.failed), weighed.judged)
			return exitNotFine, nil
		}
		work.say("\nGREEN: %d checks, %s waiting.", weighed.judged, humanSeconds(work.deps.Clock.Now().Sub(started)))
		return exitFine, nil
	}
}

// ciStatus is one look, no waiting: 0 green, 1 a check failed, 3 pending or nothing registered,
// 4 the head moved while the checks were read.
func (work *session) ciStatus(number int) (int, error) {
	work.notePull(number, "")
	pull, err := work.github.PullRequest(work.ctx, number)
	if err != nil {
		return 0, fmt.Errorf("pull request #%d: %w", number, err)
	}
	work.notePull(number, pull.HeadSHA)
	// As in ciWait: the evidence, then the rows, then the head, so all of it is that head's.
	seen, err := work.readEvidence(&expectations{}, pull, pull.HeadSHA)
	if err != nil {
		return 0, err
	}
	rows, err := work.github.Checks(work.ctx, pull.HeadSHA)
	if err != nil {
		return 0, fmt.Errorf("the checks of %s: %w", short(pull.HeadSHA, 8), err)
	}
	now, err := work.github.PullRequest(work.ctx, number)
	if err != nil {
		return 0, fmt.Errorf("pull request #%d: %w", number, err)
	}
	if now.HeadSHA != pull.HeadSHA {
		return 0, failf(exitMoved, "the head of #%d moved from %s to %s while its checks were read. Checks for the old "+
			"commit say nothing about the new one; run it again.", number, short(pull.HeadSHA, 8), short(now.HeadSHA, 8))
	}
	if now.Base != pull.Base || now.BaseSHA != pull.BaseSHA {
		return 0, failf(exitMoved, "the base of #%d changed from %s at %s to %s at %s while its checks were read; run it again",
			number, pull.Base, short(pull.BaseSHA, 8), now.Base, short(now.BaseSHA, 8))
	}
	rows, replacements, err := work.reconcileCancelled(rows, pull.HeadSHA, number)
	if err != nil {
		return 0, err
	}
	if len(replacements) > 0 {
		confirmed, err := work.github.PullRequest(work.ctx, number)
		if err != nil {
			return 0, fmt.Errorf("pull request #%d: %w", number, err)
		}
		if err := (checkEvidence{repository: work.repository, pull: now}).confirm(work.repository, confirmed); err != nil {
			return 0, err
		}
	}
	if len(rows) == 0 {
		work.say("no checks registered for this ref yet")
		return exitPending, nil
	}
	work.say("%s", summarise(rows))
	for _, replacement := range replacements {
		work.say("%s", replacement)
	}
	weighed := weigh(rows)
	for _, line := range weighed.notes() {
		work.say("%s", line)
	}
	if len(weighed.failed) > 0 {
		return exitNotFine, nil
	}
	expected := seen.pending(rows, pull.HeadSHA)
	for _, name := range expected {
		work.say("  %s", name)
	}
	if len(weighed.pending) > 0 || len(expected) > 0 {
		return exitPending, nil
	}
	return exitFine, nil
}

// expectations are what a head's checks are judged against besides the rows attached to it: the
// checks its base requires, read once per base commit, and whether the head's workflow runs can
// be listed.
type expectations struct {
	base, baseSHA string
	read          bool
	required      []hosting.RequiredCheck
	runsRefused   bool
}

// evidence is what a head's rows are judged against, read before them: the checks its base
// requires (its rules', and `land.checks` in its jackstay.json, as `jst land` judges them) and the
// pull request's own workflow runs on the head not finished yet.
type evidence struct {
	required []hosting.RequiredCheck
	running  []string
}

func (work *session) readEvidence(expected *expectations, pull githubapi.PullRequest, head string) (evidence, error) {
	required, err := work.requiredOf(expected, pull)
	if err != nil {
		return evidence{}, err
	}
	running, err := work.runsInFlight(expected, pull, head)
	if err != nil {
		return evidence{}, err
	}
	return evidence{required: required, running: running}, nil
}

// pending are the names still waited for that no attached row shows: each required check not
// registered yet, and each run in flight. Rows that are attached are weighed by weigh.
func (seen evidence) pending(rows []githubapi.Check, head string) []string {
	checks := make([]hosting.Check, 0, len(rows))
	for _, row := range rows {
		checks = append(checks, hostingCheck(row, head, false))
	}
	return append(hosting.Judge(checks, seen.required).Missing, seen.running...)
}

// requiredOf are the checks the pull request's base requires, read again only when its base
// moves. When neither the rules nor `land.checks` can name one, the attached checks are judged
// alone, as before, and a line says so.
func (work *session) requiredOf(expected *expectations, pull githubapi.PullRequest) ([]hosting.RequiredCheck, error) {
	if expected.read && expected.base == pull.Base && expected.baseSHA == pull.BaseSHA {
		return expected.required, nil
	}
	rules, err := branchRulesOf(work.ctx, work.github, pull.Base)
	if err != nil {
		return nil, fmt.Errorf("the rules of %s: %w", pull.Base, err)
	}
	listed, err := work.listedChecks(pull)
	if err != nil {
		return nil, err
	}
	required, gate := hosting.RequiredChecks(rules, listed)
	if !rules.ChecksRead && len(required) == 0 {
		work.say("%s: judging the checks attached to the head", gate)
	}
	*expected = expectations{base: pull.Base, baseSHA: pull.BaseSHA, read: true, required: required, runsRefused: expected.runsRefused}
	return required, nil
}

// listedChecks are `land.checks` in jackstay.json at the pull request's base commit (none when
// the file or the section is not there). A file GitHub refuses to show, or one whose `land`
// section cannot be used, lists none, and a line says so.
func (work *session) listedChecks(pull githubapi.PullRequest) ([]string, error) {
	ref := pull.BaseSHA
	if ref == "" {
		ref = pull.Base
	}
	data, err := work.github.File(work.ctx, config.Name, ref)
	switch {
	case githubapi.StatusOf(err) == http.StatusNotFound:
		return nil, nil
	case refused(err):
		work.say("GitHub refused to show %s at %s (%v): its `land.checks` are not counted", config.Name, short(ref, 8), err)
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("%s at %s: %w", config.Name, short(ref, 8), err)
	}
	land, _, err := config.LandOf(data)
	if err != nil {
		work.say("the `land` section of %s at %s cannot be used (%v): its `land.checks` are not counted", config.Name, short(ref, 8), err)
		return nil, nil
	}
	return land.Checks, nil
}

// inFlight are the statuses of a workflow run not finished yet.
var inFlight = map[string]bool{"queued": true, "in_progress": true, "waiting": true, "requested": true, "pending": true}

// runsInFlight are the pull request's own workflow runs on head not finished yet, one name for
// each workflow and status ("workflow CI (in progress)"). Its own are the runs of its events:
// pull_request and pull_request_target naming it (or naming none, as for a fork), and push to its
// head branch; any other event (a dynamic run such as a Dependabot update, a schedule) is not
// waited for. When the token cannot list runs, none are, and a line says so once. Only the newest
// 100 runs on the head are read (one page of githubapi.WorkflowRuns): a head with more is judged by
// those.
func (work *session) runsInFlight(expected *expectations, pull githubapi.PullRequest, head string) ([]string, error) {
	if expected.runsRefused {
		return nil, nil
	}
	runs, err := work.github.WorkflowRuns(work.ctx, githubapi.RunFilter{HeadSHA: head})
	switch {
	case refused(err):
		expected.runsRefused = true
		work.say("GitHub refused to list the workflow runs of %s (%v): runs that have not attached a check yet are not waited for",
			short(head, 8), err)
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("workflow runs of %s: %w", short(head, 8), err)
	}
	var names []string
	for _, run := range runs {
		if run.HeadSHA != head || !inFlight[run.Status] || !ownRun(run, pull) {
			continue
		}
		name := fmt.Sprintf("workflow %s (%s)", run.Name, strings.ReplaceAll(run.Status, "_", " "))
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names, nil
}

// ownRun reports whether a workflow run is one of the pull request's own events.
func ownRun(run githubapi.WorkflowRun, pull githubapi.PullRequest) bool {
	switch run.Event {
	case "pull_request", "pull_request_target":
		return len(run.PullRequests) == 0 || slices.Contains(run.PullRequests, pull.Number)
	case "push":
		return run.HeadBranch == pull.Head
	}
	return false
}

// reconcileCancelled is supersede for the session's pull request: the rows, and a line for each
// replacement.
func (work *session) reconcileCancelled(rows []githubapi.Check, commit string, pullNumber int) ([]githubapi.Check, []string, error) {
	result, err := supersede(work.ctx, work.github, rows, commit, pullNumber)
	if err != nil {
		return nil, nil, err
	}
	return result.rows, result.said, nil
}

// superseded is supersede's answer: the rows, the line said for each replacement in order, and
// each row's own line (aligned with rows; "" for a row nothing replaced).
type superseded struct {
	rows     []githubapi.Check
	said     []string
	rowNotes []string
}

// supersede replaces a cancelled job of a commit's rows only when the repository's run listing
// proves a newer run of the same workflow and commit. Pull request runs must also name this pull
// request in both runs. A replacement without this job's result stays pending; the workflow's
// success alone cannot satisfy a required check.
func supersede(ctx context.Context, client GitHub, rows []githubapi.Check, commit string, pullNumber int) (superseded, error) {
	needsLookup := false
	for _, row := range rows {
		needsLookup = needsLookup || (row.Bucket() == githubapi.Cancel && row.RunID > 0)
	}
	if !needsLookup || commit == "" {
		return superseded{rows: rows, rowNotes: make([]string, len(rows))}, nil
	}
	listed, err := client.WorkflowRuns(ctx, githubapi.RunFilter{HeadSHA: commit})
	if err != nil {
		return superseded{}, fmt.Errorf("workflow runs of %s: %w", short(commit, 8), err)
	}
	result := superseded{rows: make([]githubapi.Check, 0, len(rows))}
	// noteOfRow is the line of a replacement whose own job is among the rows already.
	type jobKey struct {
		run  int64
		name string
		app  int64
	}
	noteOfRow := map[jobKey]string{}
	for _, row := range rows {
		if row.Bucket() != githubapi.Cancel || row.RunID == 0 {
			result.rows, result.rowNotes = append(result.rows, row), append(result.rowNotes, "")
			continue
		}
		var original, replacement githubapi.WorkflowRun
		for _, run := range listed {
			if run.ID == row.RunID && run.HeadSHA == commit && run.WorkflowID > 0 {
				original = run
				break
			}
		}
		if original.ID != 0 {
			for _, run := range listed {
				if run.WorkflowID != original.WorkflowID || run.HeadSHA != commit ||
					(original.Event != "" && run.Event != original.Event) ||
					(original.HeadBranch != "" && run.HeadBranch != original.HeadBranch) ||
					!samePullRequestRun(original, run, pullNumber) ||
					!newerWorkflowRun(run, original) {
					continue
				}
				if replacement.ID == 0 || newerWorkflowRun(run, replacement) {
					replacement = run
				}
			}
		}
		if replacement.ID == 0 {
			result.rows, result.rowNotes = append(result.rows, row), append(result.rowNotes, "")
			continue
		}
		note := fmt.Sprintf("run %d supersedes cancelled run %d of %s for %s", replacement.ID, row.RunID, row.Workflow, row.Name)
		result.said = append(result.said, note)
		found := false
		for _, current := range rows {
			if current.RunID == replacement.ID && current.Kind == githubapi.CheckRun && current.Name == row.Name && current.AppID == row.AppID {
				found = true
				break
			}
		}
		if found {
			noteOfRow[jobKey{run: replacement.ID, name: row.Name, app: row.AppID}] = note
			continue
		}
		if replacement.Status == "completed" {
			// The newer run finished without a job of this name: the cancellation stands. A
			// run's overall conclusion never decides a check.
			note = fmt.Sprintf("run %d, which superseded cancelled run %d of %s, finished without %s: the cancellation stands",
				replacement.ID, row.RunID, row.Workflow, row.Name)
			result.said[len(result.said)-1] = note
			result.rows, result.rowNotes = append(result.rows, row), append(result.rowNotes, note)
			continue
		}
		// While the newer run has no result for this job, the check is pending.
		row.RunID = replacement.ID
		row.Status, row.Conclusion = "IN_PROGRESS", ""
		result.rows, result.rowNotes = append(result.rows, row), append(result.rowNotes, note)
	}
	for index, row := range result.rows {
		if note, found := noteOfRow[jobKey{run: row.RunID, name: row.Name, app: row.AppID}]; found && row.Kind == githubapi.CheckRun {
			result.rowNotes[index] = note
		}
	}
	return result, nil
}

func samePullRequestRun(original, candidate githubapi.WorkflowRun, pullNumber int) bool {
	if original.Event != "pull_request" && original.Event != "pull_request_target" {
		return true
	}
	return slices.Contains(original.PullRequests, pullNumber) && slices.Contains(candidate.PullRequests, pullNumber)
}

func newerWorkflowRun(candidate, previous githubapi.WorkflowRun) bool {
	if candidate.ID <= previous.ID {
		return false
	}
	if !candidate.CreatedAt.IsZero() && !previous.CreatedAt.IsZero() && candidate.CreatedAt.Before(previous.CreatedAt) {
		return false
	}
	return true
}

// weighed is a head's checks judged: the ones still to wait for and the ones that did not pass.
type weighed struct {
	pending []string          // names waited for: not settled
	failed  []githubapi.Check // failed or cancelled checks
	judged  int               // how many checks count
}

// weigh judges rows: every check counts.
func weigh(rows []githubapi.Check) weighed {
	var out weighed
	for _, row := range rows {
		bucket := row.Bucket()
		switch {
		case !settled[bucket]:
			out.pending = append(out.pending, row.Name)
		case failing(bucket):
			out.failed = append(out.failed, row)
		}
		out.judged++
	}
	return out
}

// notes are the lines that say a cancelled check counts (a cancellation, not a failure).
func (judged weighed) notes() []string {
	var lines []string
	for _, row := range judged.failed {
		if row.Bucket() == githubapi.Cancel {
			lines = append(lines, fmt.Sprintf("cancelled: %s (run %d of %s): a cancellation is not a pass", row.Name, row.RunID, row.Workflow))
		}
	}
	return lines
}

// checkRuns is how many of the rows are check runs (the rest are commit statuses), counted over
// every page of the rollup.
func checkRuns(rows []githubapi.Check) int {
	count := 0
	for _, row := range rows {
		if row.Kind == githubapi.CheckRun {
			count++
		}
	}
	return count
}

var bucketOrder = map[githubapi.Bucket]int{githubapi.Fail: 0, githubapi.Cancel: 1, githubapi.Pending: 2, githubapi.Pass: 3, githubapi.Skipping: 4}

// summarise is one line per check: red first, then pending, then green.
func summarise(rows []githubapi.Check) string {
	sorted := append([]githubapi.Check(nil), rows...)
	sort.SliceStable(sorted, func(left, right int) bool {
		leftOrder, rightOrder := bucketOrder[sorted[left].Bucket()], bucketOrder[sorted[right].Bucket()]
		if leftOrder != rightOrder {
			return leftOrder < rightOrder
		}
		return sorted[left].Name < sorted[right].Name
	})
	width := 0
	for _, row := range sorted {
		width = max(width, len(row.Name))
	}
	lines := make([]string, 0, len(sorted))
	for _, row := range sorted {
		lines = append(lines, strings.TrimRight(fmt.Sprintf("  %-*s  %-8s %s", width, row.Name, row.Bucket(), row.Workflow), " "))
	}
	return strings.Join(lines, "\n")
}

// failureDetail is, for each failed check, its failed step's log: a red result that does not say
// why is a red result someone has to go and ask about.
func (work *session) failureDetail(rows []githubapi.Check, lines int) string {
	return failureDetail(work.ctx, work.github, rows, lines)
}

func failureDetail(ctx context.Context, client GitHub, rows []githubapi.Check, lines int) string {
	var out []string
	for _, row := range rows {
		if row.Bucket() != githubapi.Fail {
			continue
		}
		out = append(out, fmt.Sprintf("\n--- %s — %s", row.Name, row.Link))
		if row.RunID == 0 {
			out = append(out, "    (no workflow run behind this check; open its link by hand)")
			continue
		}
		jobs, err := client.Jobs(ctx, row.RunID)
		if err != nil {
			out = append(out, fmt.Sprintf("    (the jobs of run %d cannot be read: %v)", row.RunID, err))
			continue
		}
		failedJobs := failedJobsOf(jobs, row.Name)
		if len(failedJobs) == 0 {
			out = append(out, "    (no failed job in its run; the job may have been cancelled during setup, which reads as a failure here)")
			continue
		}
		for _, job := range failedJobs {
			out = append(out, jobDetail(ctx, client, job, lines)...)
		}
	}
	return strings.Join(out, "\n")
}

// failedJobsOf are the run's failed jobs named as the check (an Actions check run is its job),
// else every failed job of the run.
func failedJobsOf(jobs []githubapi.Job, name string) []githubapi.Job {
	var named, all []githubapi.Job
	for _, job := range jobs {
		if job.Conclusion != "failure" && job.Conclusion != "timed_out" {
			continue
		}
		all = append(all, job)
		if job.Name == name {
			named = append(named, job)
		}
	}
	if len(named) > 0 {
		return named
	}
	return all
}

// jobDetail is a failed job's failed step, cut from the job's log by the step's start and end; when
// it cannot be cut, the log's last lines, saying so.
func jobDetail(ctx context.Context, client GitHub, job githubapi.Job, lines int) []string {
	log, err := client.JobLog(ctx, job.ID)
	if err != nil {
		return []string{fmt.Sprintf("    (the log of job %q cannot be read: %v)", job.Name, err)}
	}
	var step *githubapi.Step
	for index := range job.Steps {
		if job.Steps[index].Conclusion == "failure" || job.Steps[index].Conclusion == "timed_out" {
			step = &job.Steps[index]
			break
		}
	}
	if step != nil {
		if cut := cutLog(log, step.StartedAt, step.CompletedAt); len(cut) > 0 {
			out := []string{fmt.Sprintf("    [%s / %s]", job.Name, step.Name)}
			return append(out, indent(tail(cut, lines))...)
		}
	}
	whole := tail(stripStamps(log), lines)
	if len(whole) == 0 {
		return []string{fmt.Sprintf("    (job %q has an empty log; it may have been cancelled during setup)", job.Name)}
	}
	reason := "no step is marked failed"
	if step != nil {
		reason = fmt.Sprintf("the step %q could not be cut from it", step.Name)
	}
	out := []string{fmt.Sprintf("    [%s] (%s: the job log's last %d lines)", job.Name, reason, len(whole))}
	return append(out, indent(whole)...)
}

// stamped splits a job log's line into its timestamp and its text.
func stamped(line string) (time.Time, string, bool) {
	stamp, text, found := strings.Cut(line, " ")
	if !found {
		stamp, text = line, ""
	}
	stampedAt, err := time.Parse(time.RFC3339Nano, strings.TrimPrefix(stamp, "\ufeff"))
	if err != nil {
		return time.Time{}, line, false
	}
	return stampedAt, text, true
}

// cutLog is the log's lines inside a step's span. The step's times are whole seconds and its
// lines are not, so the span is widened to the seconds it touches; a line without a stamp goes
// with the line before it.
func cutLog(log string, started, completed time.Time) []string {
	if started.IsZero() || completed.IsZero() {
		return nil
	}
	from, until := started.Truncate(time.Second), completed.Truncate(time.Second).Add(time.Second)
	var out []string
	inside := false
	for _, line := range strings.Split(strings.ReplaceAll(log, "\r\n", "\n"), "\n") {
		lineAt, text, ok := stamped(line)
		if ok {
			inside = !lineAt.Before(from) && lineAt.Before(until)
		}
		if inside {
			out = append(out, text)
		}
	}
	return out
}

func stripStamps(log string) []string {
	var out []string
	for _, line := range strings.Split(strings.ReplaceAll(log, "\r\n", "\n"), "\n") {
		_, text, _ := stamped(line)
		out = append(out, text)
	}
	return out
}

// tail is the last count lines that are not blank.
func tail(lines []string, count int) []string {
	var kept []string
	for _, line := range lines {
		if strings.TrimSpace(line) != "" {
			kept = append(kept, line)
		}
	}
	return kept[max(0, len(kept)-count):]
}

func indent(lines []string) []string {
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		out = append(out, "    "+line)
	}
	return out
}
