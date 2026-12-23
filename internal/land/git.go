package land

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/zima-oss/jackstay/internal/cardbinding"
	"github.com/zima-oss/jackstay/internal/cards"
	"github.com/zima-oss/jackstay/internal/hosting"
	"github.com/zima-oss/jackstay/internal/lint"
	"github.com/zima-oss/jackstay/internal/remote"
)

// withoutReplacements runs every git call of a landing with `git replace` refs ignored: the host
// merges the real commits, so the policy, the batch and the Card lines are judged on them.
type withoutReplacements struct{ Git }

func (git withoutReplacements) Run(ctx context.Context, args ...string) ([]byte, error) {
	return git.Git.Run(ctx, append([]string{"--no-replace-objects"}, args...)...)
}

// currentBranch is the checked-out branch: the full ref less exactly `refs/heads/` (git's short
// name of a branch a tag shares its name with is `heads/NAME`).
func (work *session) currentBranch() (string, error) {
	if _, err := work.gitLine("rev-parse", "--verify", "--quiet", "HEAD"); err != nil {
		return "", failf(exitInvalid, "this is not a checkout with a branch (%v)", err)
	}
	ref, err := work.gitLine("symbolic-ref", "--quiet", "HEAD")
	branch, ok := strings.CutPrefix(ref, "refs/heads/")
	if err != nil || !ok {
		return "", failf(exitInvalid, "this checkout is on no branch (a detached HEAD)")
	}
	return branch, nil
}

func (work *session) clean() (bool, error) {
	status, err := work.gitLine("status", "--porcelain")
	if err != nil {
		return false, failf(exitInvalid, "the work tree's state cannot be read: %v", err)
	}
	return status == "", nil
}

// pushRemote is the remote the branch's work goes to: its own upstream remote, else the rule
// sync, start and tidy share (github.remote, origin, the remote main tracks, the only one).
func (work *session) pushRemote() (string, error) {
	listed, err := work.git.Run(work.ctx, "remote")
	if err != nil {
		return "", failf(exitInvalid, "the remotes cannot be listed: %v", err)
	}
	tracked, err := work.gitLine("config", "--get", "branch."+work.branch+".remote")
	if err == nil && slices.Contains(strings.Fields(string(listed)), tracked) {
		return tracked, nil
	}
	name, err := remote.Name(work.ctx, work.git, work.settings.Remote)
	if err != nil {
		return "", failf(exitInvalid, "%v", err)
	}
	return name, nil
}

// verifyPushRemote checks every destination git will push to, including pushurl and URL
// rewrites. The URL itself stays out of the error, since it can hold a credential.
func (work *session) verifyPushRemote(remoteName string) error {
	addresses, err := work.git.Run(work.ctx, "remote", "get-url", "--push", "--all", "--", remoteName)
	if err != nil {
		return failf(exitInvalid, "cannot verify the push destinations of remote %q for %s", remoteName, work.repository)
	}
	for index, address := range strings.Split(strings.TrimSuffix(string(addresses), "\n"), "\n") {
		repository, err := remote.ParseURL(address)
		if err != nil {
			return failf(exitInvalid, "cannot verify push destination %d of remote %q as %s", index+1, remoteName, work.repository)
		}
		if !strings.EqualFold(repository.String(), work.repository) {
			return failf(exitInvalid, "push destination %d of remote %q names %s, but this change is in %s",
				index+1, remoteName, repository, work.repository)
		}
	}
	return nil
}

// ahead is how many commits of the branch its remote copy lacks; -1 when there is no remote copy.
func (work *session) ahead() int {
	count, err := work.gitLine("rev-list", "--count", "refs/remotes/"+work.remoteName+"/"+work.branch+"..refs/heads/"+work.branch)
	if err != nil {
		return -1
	}
	number, err := strconv.Atoi(count)
	if err != nil {
		return -1
	}
	return number
}

func (work *session) push(newUpstream bool) error {
	if err := work.verifyPushRemote(work.remoteName); err != nil {
		return err
	}
	args := []string{"push"}
	if newUpstream {
		args = append(args, "-u")
	}
	args = append(args, "--", work.remoteName, "refs/heads/"+work.branch+":refs/heads/"+work.branch)
	if _, err := work.git.Run(work.ctx, args...); err != nil {
		return failf(exitRefused, "the push of %s to %s: %v", work.branch, work.remoteName, err)
	}
	work.say("pushed %s", work.branch)
	return nil
}

// open opens the change request. A write is not retried: an answer lost after it is settled by
// looking for the change again.
func (work *session) open(body string) (hosting.Change, error) {
	created, err := work.host.Open(work.ctx, hosting.NewChange{Head: work.branch, Base: work.base, Title: work.options.title, Body: body})
	if err != nil {
		found, open, lookErr := work.host.Change(work.ctx, hosting.ChangeRef{Head: work.branch})
		if lookErr != nil || !open || found.Base != work.base {
			return hosting.Change{}, fmt.Errorf("the change request could not be opened: %w", err)
		}
		created = found
	}
	work.say("opened #%d %s", created.Number, created.URL)
	return created, nil
}

// haveCommit makes sure the checkout has the commit (the head may have been made elsewhere: an
// update of the branch on the host, another checkout): fetched by the change's ref, then the
// branch.
func (work *session) haveCommit(number int, commit string) error {
	present := func() bool {
		_, err := work.git.Run(work.ctx, "cat-file", "-e", commit+"^{commit}")
		return err == nil
	}
	if present() {
		return nil
	}
	_, _ = work.git.Run(work.ctx, "fetch", "--quiet", "--", work.remoteName, fmt.Sprintf("refs/pull/%d/head", number))
	if present() {
		return nil
	}
	_, _ = work.git.Run(work.ctx, "fetch", "--quiet", "--", work.remoteName, "refs/heads/"+work.branch)
	if present() {
		return nil
	}
	return failf(exitRefused, "#%d: the commit %s cannot be fetched from %s", number, short(commit, 10), work.remoteName)
}

// haveBase fetches the change's base into its remote-tracking ref and makes sure the base commit
// the host names is here.
func (work *session) haveBase(change hosting.Change) error {
	if _, err := work.git.Run(work.ctx, "fetch", "--quiet", "--", work.remoteName,
		"refs/heads/"+change.Base+":refs/remotes/"+work.remoteName+"/"+change.Base); err != nil {
		return failf(exitRefused, "#%d: %s cannot be fetched from %s: %v", change.Number, change.Base, work.remoteName, err)
	}
	if _, err := work.git.Run(work.ctx, "cat-file", "-e", change.BaseSHA+"^{commit}"); err != nil {
		return failf(exitMoved, "#%d: the host's base commit %s is not on %s/%s as just fetched; run it again",
			change.Number, short(change.BaseSHA, 10), work.remoteName, change.Base)
	}
	return nil
}

// newDescription is the new change request's description: --body-file's, with the --card line
// added; without either, one from the branch's commits, whose Card line is then the commits'.
// Its Card line (where the base's file puts it in the description; refused only when neither the
// flags nor the commits give one) and its changelog line (where the base has `changes`) are judged
// before anything is pushed, on the merge with the base's tip.
// For an open change, --card gives its description with the Card line replaced ("" without
// --card: the description stays as it is).
// bound is the Card line of the cards the branch is bound to, when they stand in for --card
// (boundCards): it joins the commits' lines in their union, so a card or a `(closes)` a commit
// gives is kept; with --body-file it is added as --card's line is.
func (work *session) newDescription(open bool, line, bound string, baseFile []byte, baseTip string, current string) (string, error) {
	cardsSection := cardsSectionOf(baseFile)
	// A base with no usable `cards` section reads the commits' items as written.
	rules, _ := cards.FromSection(cardsSection)
	if err := work.boundFits(rules, bound); err != nil {
		return "", err
	}
	if open {
		if line == "" && bound != "" {
			_, _, messages := work.branchCommits()
			line = rules.UnionOf(append([]string{bound}, messages...)).Card
		}
		if line == "" {
			return "", nil
		}
		if work.options.bodyFile != "" {
			return "", failf(exitInvalid, "--body-file is for a new change request; this one is open already: "+
				"--card alone replaces its Card line")
		}
		body := withLine(withoutCardLines(current), line)
		if cardsSection != nil && !cardExempt(cardsSection, work.branch) {
			if err := work.judgeDescription(cardsSection, baseTip, "refs/heads/"+work.branch, body); err != nil {
				return "", err
			}
		}
		return body, nil
	}
	body, given := "", false
	if work.options.bodyFile != "" {
		data, err := os.ReadFile(work.options.bodyFile)
		if err != nil {
			return "", failf(exitInvalid, "cannot read %s: %v", work.options.bodyFile, err)
		}
		body, given = string(data), true
	}
	if line == "" && given {
		line = bound
	}
	if line != "" {
		if !given {
			// The given Card line stands for the commits' Card lines; what they revert and the
			// batch members they carry are kept beside it, so `jst cards --check` sees the revert
			// and the description keeps every `Batch-member:` line.
			_, _, messages := work.branchCommits()
			union := rules.UnionOf(messages)
			body = strings.Join(union.Reverts, "\n")
			line = strings.TrimSpace(line + "\n" + strings.Join(union.BatchMembers, "\n"))
		}
		body, given = withLine(body, line), true
	}
	if !given {
		body = work.filled(rules, bound)
	}
	if cardsSection != nil && !cardExempt(cardsSection, work.branch) {
		if !given && len(cards.Lines(body)) == 0 {
			return "", failf(exitRefused, "the base asks for a `Card:` line in the description, and no commit of the branch "+
				"has one: pass --card ID (or --card none --reason TEXT), or a --body-file that has one")
		}
		if err := work.judgeDescription(cardsSection, baseTip, "refs/heads/"+work.branch, body); err != nil {
			return "", err
		}
	}
	if err := work.judgeChangesLine(baseFile, baseTip, "refs/heads/"+work.branch, body); err != nil {
		return "", err
	}
	return body, nil
}

// boundFits refuses a bound Card line naming a card whose ID the base's `cards.id` does not match
// (the zero rules match any): the union would drop it, and with it a closure --closes asks for.
func (work *session) boundFits(rules cards.Rules, bound string) error {
	if bound == "" || rules.ID == nil {
		return nil
	}
	for _, item := range strings.Split(strings.TrimPrefix(bound, "Card: "), ", ") {
		if id := strings.TrimSuffix(item, " (closes)"); !rules.ID.MatchString(id) {
			return failf(exitInvalid, "branch %s is bound to %s, which is no card ID by the base's `cards.id` (%s): "+
				"give --card ID, or --no-binding-defaults, or change the binding: `jst cards assign ID --branch %s`, `%s`",
				work.branch, id, strings.TrimSuffix(strings.TrimPrefix(rules.ID.String(), "^(?:"), ")$"),
				work.branch, cardbinding.UnassignCommand(work.branch, id))
		}
	}
	return nil
}

// filled is a description from the branch's commits the base lacks, one path for one commit or
// several: the prose (one commit's body, or a list of the commits' subjects) with its metadata
// lines taken out, then one block of metadata read from the commits' whole messages, never from
// the prose: every line that says what a commit reverts (`This reverts commit H`,
// `Reverts OWNER/REPO#N`, so that `jst cards --check` sees the revert), the newest `Changes:` line,
// and the union of their lines (rules' UnionOf): one Card line naming every card any of them names,
// `(closes)` where any closes it, and every `Batch-member:` line. Metadata lines are those the
// readers read: at the first column (a revert line as cards.RevertLines reads it); an indented
// line is prose and stays. bound, when not "", is the branch's bound Card line, read first in the
// union.
func (work *session) filled(rules cards.Rules, bound string) string {
	subjects, bodies, messages := work.branchCommits()
	if len(subjects) == 0 {
		return ""
	}
	prose := bodies[0]
	if len(subjects) > 1 {
		var list []string
		for _, subject := range subjects {
			list = append(list, "- "+subject)
		}
		prose = strings.Join(list, "\n")
	}
	changes := ""
	for _, message := range messages {
		for _, line := range strings.Split(message, "\n") {
			if strings.HasPrefix(line, "Changes: ") {
				changes = strings.TrimSpace(line)
			}
		}
	}
	if bound != "" {
		messages = append([]string{bound}, messages...)
	}
	union := rules.UnionOf(messages)
	body := withoutMetadata(prose)
	body = withLine(body, strings.Join(union.Reverts, "\n"))
	var block []string
	for _, line := range append([]string{changes, union.Card}, union.BatchMembers...) {
		if line != "" {
			block = append(block, line)
		}
	}
	return withLine(body, strings.Join(block, "\n"))
}

// withoutMetadata is prose with the lines filled reads as metadata taken out (`Card: `,
// `Batch-member: ` and `Changes: ` at the first column, and revert lines with a merge revert's
// continuation), and the blank lines
// left around it.
func withoutMetadata(prose string) string {
	var kept []string
	previous := ""
	for _, line := range strings.Split(prose, "\n") {
		dropped := strings.HasPrefix(line, "Card: ") || strings.HasPrefix(line, "Batch-member: ") || strings.HasPrefix(line, "Changes: ") ||
			len(cards.RevertLines(line)) > 0 || cards.ContinuesRevert(previous, line)
		previous = line
		if !dropped {
			kept = append(kept, line)
		}
	}
	return strings.Trim(strings.Join(kept, "\n"), "\r\n")
}

// branchCommits are the branch's commits the base lacks, oldest first, read as CommitsBetween
// reads them for card-line-incomplete (none when they cannot be read): each commit's subject (its
// first line), its body (the rest, without the line ends around it; indentation kept, so an
// indented line stays prose), and its whole message, which the lines a description carries are
// read from.
func (work *session) branchCommits() (subjects, bodies, messages []string) {
	remoteName, err := work.pushRemote()
	if err != nil {
		return nil, nil, nil
	}
	commits, err := lint.CommitsBetween(work.ctx, work.git, "refs/remotes/"+remoteName+"/"+work.base, "refs/heads/"+work.branch)
	if err != nil {
		return nil, nil, nil
	}
	for _, commit := range commits {
		subject, body, _ := strings.Cut(commit.Message, "\n")
		subjects = append(subjects, subject)
		bodies = append(bodies, strings.Trim(body, "\r\n"))
		messages = append(messages, commit.Message)
	}
	return subjects, bodies, messages
}

// nothingLeftBehind refuses a merge when this checkout's branch has commits the change's head
// lacks: they would not land. A head that moved past the checkout (an update on the host) is fine.
func (work *session) nothingLeftBehind(number int, landing string) error {
	local, err := work.gitLine("rev-parse", "--verify", "--quiet", "refs/heads/"+work.branch)
	if err != nil || local == "" || local == landing {
		return nil
	}
	if err := work.haveCommit(number, landing); err != nil {
		return err
	}
	if _, err := work.git.Run(work.ctx, "merge-base", "--is-ancestor", local, landing); err != nil {
		return failf(exitRefused, "#%d: this checkout's %s is at %s and the change at %s: commits here would not land. "+
			"Bring them together first (push, or merge what was pushed elsewhere)", number, work.branch, short(local, 10), short(landing, 10))
	}
	return nil
}

// deleteRemoteBranch is step 7: the change's branch deleted on the remote only while it is still
// at the head that was merged (a lease), no other open change uses it, and every push destination
// is this repository. A failure is said, since the merge is what was asked for.
func (work *session) deleteRemoteBranch(landed hosting.Change, landing string) {
	if landed.Head != work.branch || !strings.EqualFold(landed.HeadRepository, work.repository) || landed.HeadSHA != landing {
		work.say("the remote branch is not deleted: the host did not confirm that %s's %s merged at %s",
			work.repository, work.branch, short(landing, 10))
		return
	}
	open, err := work.host.OpenChanges(work.ctx, work.branch)
	if err != nil {
		work.say("the remote branch is not deleted: the open changes from %s cannot be confirmed", work.branch)
		return
	}
	for _, sibling := range open {
		if sibling.Number != landed.Number {
			work.say("the remote branch is not deleted: change #%d into %s is still open", sibling.Number, sibling.Base)
			return
		}
	}
	if err := work.verifyPushRemote(work.remoteName); err != nil {
		work.say("the remote branch is not deleted: %v", err)
		return
	}
	ref := "refs/heads/" + work.branch
	_, err = work.git.Run(work.ctx, "push", "--quiet", "--force-with-lease="+ref+":"+landing, "--", work.remoteName, ":"+ref)
	if err == nil {
		work.say("deleted %s/%s", work.remoteName, work.branch)
		return
	}
	// The host may have deleted it already: asked, not guessed. ls-remote reads from the fetch
	// URL, which can point to a different repository.
	fetchURL, fetchErr := work.gitLine("remote", "get-url", "--", work.remoteName)
	fetchRepository, parseErr := remote.ParseURL(fetchURL)
	if fetchErr == nil && parseErr == nil && strings.EqualFold(fetchRepository.String(), work.repository) {
		there, lsErr := work.git.Run(work.ctx, "ls-remote", "--heads", "--", work.remoteName, ref)
		if lsErr == nil && strings.TrimSpace(string(there)) == "" {
			work.say("%s/%s is already deleted", work.remoteName, work.branch)
			return
		}
	}
	reason := err.Error()
	if len(reason) > 300 {
		reason = reason[:300]
	}
	work.say("the remote branch %s/%s is not deleted: %s", work.remoteName, work.branch, reason)
}
