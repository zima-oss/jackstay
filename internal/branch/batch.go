package branch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/zima-oss/jackstay/internal/cardbinding"
	"github.com/zima-oss/jackstay/internal/cards"
	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/gh"
	"github.com/zima-oss/jackstay/internal/gitcli"
	"github.com/zima-oss/jackstay/internal/hosting"
	"github.com/zima-oss/jackstay/internal/landed"
	"github.com/zima-oss/jackstay/internal/lint"
	"github.com/zima-oss/jackstay/internal/remote"
)

// A batch (docs/design/implementation.md section 8.7) is a branch that gathers slices, each as one
// squash commit carrying the slice's Card lines and `Batch-member: SLICE@TIP`; it lands through
// one change request. Its state is git's: the branch, its first commit `Batch: NAME`, and the
// members' lines in its commits. A slice is never rebased: its first add is a squash merge, a later
// add applies only what the slice gained since the tip its last member line names.
const (
	batchNewUsage   = "usage: jst batch new NAME [--from REF] [--path DIR] [--no-fetch]"
	batchAddUsage   = "usage: jst batch add SLICE [--closes] [--binding-defaults | --no-binding-defaults] [--subject TEXT]"
	batchShowUsage  = "usage: jst batch show [NAME] [--json]"
	batchBlameUsage = "usage: jst batch blame CHECK [NAME] [--json]"
	// batchPrefix begins a batch's first commit, `Batch: NAME`, and the subject of a re-add,
	// `Batch: update SLICE`.
	batchPrefix  = cards.BatchMarker
	memberPrefix = "Batch-member: "
)

func runBatchNew(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	var request startRequest
	positional, err := parseArgs(args, map[string]*bool{"--no-fetch": &request.noFetch},
		map[string]*string{"--from": &request.from, "--path": &request.path}, nil)
	switch {
	case errors.Is(err, errHelp):
		fmt.Fprintln(stdout, batchNewUsage)
		return 0
	case err == nil && len(positional) != 1:
		err = fmt.Errorf("one batch name, not %d", len(positional))
	}
	if err != nil {
		fmt.Fprintf(stderr, "jst batch new: %v\n%s\n", err, batchNewUsage)
		return 2
	}
	request.name = positional[0]
	request.marker = batchPrefix + request.name
	workDir, err := os.Getwd()
	if err != nil {
		return finish("batch new", refused("%v", err), stderr)
	}
	return finish("batch new", start(request, workDir, stdout), stderr)
}

// addRequest is what `jst batch add` was asked.
type addRequest struct {
	slice, subject string
	closes         bool
	// takeBound is --binding-defaults and leaveBound --no-binding-defaults: whether the cards the
	// slice is bound to are taken (neither: `cards.binding_defaults` says).
	takeBound, leaveBound bool
}

func runBatchAdd(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	var request addRequest
	positional, err := parseArgs(args, map[string]*bool{"--closes": &request.closes,
		"--binding-defaults": &request.takeBound, "--no-binding-defaults": &request.leaveBound},
		map[string]*string{"--subject": &request.subject}, nil)
	switch {
	case errors.Is(err, errHelp):
		fmt.Fprintln(stdout, batchAddUsage)
		return 0
	case err == nil && len(positional) != 1:
		err = fmt.Errorf("one slice branch, not %d", len(positional))
	case err == nil && strings.ContainsAny(request.subject, "\r\n"):
		err = errors.New("--subject is one line")
	case err == nil && request.takeBound && request.leaveBound:
		err = errors.New("--binding-defaults takes the bound cards and --no-binding-defaults leaves them: give one")
	}
	if err != nil {
		fmt.Fprintf(stderr, "jst batch add: %v\n%s\n", err, batchAddUsage)
		return 2
	}
	request.slice = positional[0]
	workDir, err := os.Getwd()
	if err != nil {
		return finish("batch add", refused("%v", err), stderr)
	}
	return finish("batch add", batchAdd(request, workDir, stdout, stderr), stderr)
}

// member is a slice in a batch at the tip its latest `Batch-member:` line names, and the batch
// commit that carries that line.
type member struct {
	branch, tip, recordedBy string
}

// batchState is a batch read from git: its commits over the default branch, oldest first, and its
// members in the order first added.
type batchState struct {
	name, base string
	commits    []cards.Commit
	members    []member
}

// readBatch reads the batch name over base: refused (exit 2) when no commit of base..name is its
// first commit `Batch: NAME`; exit 5 for a member line of another shape.
func (here repo) readBatch(name, base string) (batchState, error) {
	commits, err := here.commitsOf(name, "^"+base)
	if err != nil {
		return batchState{}, err
	}
	state := batchState{name: name, base: base, commits: commits}
	marked := false
	for _, commit := range commits {
		subject, _, _ := strings.Cut(commit.Message, "\n")
		marked = marked || strings.TrimSpace(subject) == batchPrefix+name
		for _, line := range cards.BatchMembers(commit.Message) {
			slice, tip, ok := cards.BatchMember(line)
			if !ok {
				return batchState{}, unexpected("commit %s has a `Batch-member:` line of another shape: %q (BRANCH@COMMIT)", short(commit.Hash), line)
			}
			if index := slices.IndexFunc(state.members, func(each member) bool { return each.branch == slice }); index >= 0 {
				state.members[index].tip, state.members[index].recordedBy = tip, commit.Hash
			} else {
				state.members = append(state.members, member{branch: slice, tip: tip, recordedBy: commit.Hash})
			}
		}
	}
	if !marked {
		return batchState{}, refused("%s is not a batch: no commit `%s%s` in %s..%s (`jst batch new %s` makes one)",
			name, batchPrefix, name, base, name, name)
	}
	return state, nil
}

// memberOf is the member slice (zero when it is no member).
func (state batchState) memberOf(slice string) member {
	for _, each := range state.members {
		if each.branch == slice {
			return each
		}
	}
	return member{}
}

// commitsOf are the commits git log lists for the revisions, oldest first, with whole messages.
func (here repo) commitsOf(revisions ...string) ([]cards.Commit, error) {
	out, err := here.run(append([]string{"log", "--reverse", "--format=%H%x1f%B%x1e"}, append(revisions, "--")...)...)
	if err != nil {
		return nil, failed("git log %s failed: %s", strings.Join(revisions, " "), gitSaid(err, 300))
	}
	var commits []cards.Commit
	for _, record := range strings.Split(string(out), "\x1e") {
		if record = strings.TrimLeft(record, "\n"); record == "" {
			continue
		}
		hash, message, found := strings.Cut(record, "\x1f")
		if !found || !treeID.MatchString(hash) {
			return nil, unexpected("a git log record of another shape: %q", record)
		}
		commits = append(commits, cards.Commit{Hash: hash, Message: message})
	}
	return commits, nil
}

// batchLocked runs once an add holds its batch's lock (a test starts another add there).
var batchLocked = func(string) {}

// batchAdd is `jst batch add`, run in the batch's checkout.
func batchAdd(request addRequest, workDir string, stdout, stderr io.Writer) error {
	where, err := locate(workDir)
	if err != nil {
		return err
	}
	here := at(where.root)
	name, err := here.line("symbolic-ref", "--short", "-q", "HEAD")
	if err != nil || name == "" {
		return refused("HEAD is detached: run jst batch add in the batch's checkout")
	}
	// One add of a batch at a time, from its first look at the batch to its commit or conflict:
	// two adds in one checkout share its index, so one could commit the other's slice. The lock is
	// the batch name's (`jst start` and `jst tidy --fix` take the same one).
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	held, err := lockName(ctx, here.git, name)
	if err != nil {
		return failed("%v", err)
	}
	defer held.Release()
	batchLocked(name)
	base, err := where.defaultBranch(false)
	if err != nil {
		return refused("%v", err)
	}
	state, err := here.readBatch(name, base.Ref)
	if err != nil {
		return err
	}
	if err := here.readyToMerge(); err != nil {
		return err
	}
	slice := request.slice
	switch {
	case slice == name || slice == base.Short:
		return refused("%s is the batch or the default branch, not a slice", slice)
	case strings.HasPrefix(slice, "-"):
		return refused("there is no branch %s here", slice)
	}
	if err := here.hasBranch(slice); err != nil { // by its exact name, which its binding is kept under
		return err
	}
	ends, err := here.pin("refs/heads/" + slice)
	if err != nil {
		return err
	}
	head, tip := ends.head, ends.base
	recorded := state.memberOf(slice)
	previous := recorded.tip
	switch {
	case previous == tip:
		fmt.Fprintf(stdout, "%s is in batch %s at %s already: nothing to add\n", slice, name, short(tip))
		return nil
	case previous != "" && request.subject != "":
		return refused("--subject names a slice's first add; a re-add is `%supdate %s`", batchPrefix, slice)
	case previous != "" && !here.succeeds("merge-base", "--is-ancestor", previous, tip):
		return failed("%s at %s does not descend from %s, the tip batch %s holds: the slice was rewritten, so its new "+
			"commits cannot be told apart. Revert its commit on the batch and add the slice again under a new branch name",
			slice, short(tip), short(previous), name)
	}
	_, loaded, err := config.Load(where.root, []string{"github", "land", "cards", "paths"})
	if err != nil {
		return refused("%v", err)
	}
	taken, err := here.takeBound(ctx, request, loaded)
	if err != nil {
		return err
	}
	rules, bound := taken.rules, taken.ids
	settings, _ := loaded.Land()
	// The slice's own commits: neither in the batch, nor on the default branch, nor (re-added) in
	// the tip the batch holds.
	exclude := []string{tip, "^" + head, "^" + base.Ref}
	if previous != "" {
		exclude = append(exclude, "^"+previous)
	}
	commits, err := here.commitsOf(exclude...)
	if err != nil {
		return err
	}
	if err := here.judgeAloneSlice(settings.Alone, exclude, slice); err != nil {
		return err
	}
	// The slice's work, its merges (a `jst sync`, say) left out: what --subject must name.
	var work []cards.Commit
	if previous == "" && request.subject == "" {
		if work, err = here.commitsOf(append([]string{"--no-merges"}, exclude...)...); err != nil {
			return err
		}
	}
	subject := request.subject
	switch {
	case previous != "":
		subject = batchPrefix + "update " + slice
	case len(commits) == 0:
		return failed("%s has no commit of its own that batch %s or %s lacks: nothing to add", slice, name, base.Ref)
	case subject == "" && len(work) != 1:
		// The first commit's subject would name only part of the slice.
		return refused("%s has %d commits of its own, merges aside: say what the slice does in one line with --subject", slice, len(work))
	case subject == "":
		subject, _, _ = strings.Cut(work[0].Message, "\n")
	}
	message := memberMessage(rules, subject, commits, bound, request.closes, slice, tip)
	if request.closes {
		if err := here.warnOpenCards(ctx, rules, tip, bound, stderr); err != nil {
			return err
		}
	}
	if taken.shown != "" {
		fmt.Fprintln(stdout, taken.shown)
	}
	if previous == "" {
		err = here.squashSlice(head, tip, slice, message)
	} else {
		var from string
		if from, err = here.deltaBase(recorded, head, tip); err == nil {
			err = here.applyDelta(head, from, tip, slice, message)
		}
	}
	if err != nil {
		return err
	}
	made, _ := here.line("rev-parse", "--short", "HEAD")
	fmt.Fprintf(stdout, "%s at %s added to batch %s as %s: %s\n", slice, short(tip), name, made, subject)
	return nil
}

// boundToSlice is what an add takes from its slice's binding.
type boundToSlice struct {
	// rules are the card rules of the policy (the zero rules without one: items as written).
	rules cards.Rules
	// ids are the bound cards the member commit names.
	ids []string
	// shown is the `bound cards: …` line, which names ids, or none, and the commit the card policy was
	// read at; "" when there is nothing to say (no binding and no flag, or no card policy).
	shown string
}

// takeBound decides whether the cards the slice is bound to go into its member commit: a flag of
// the call, else `cards.binding_defaults` of the committed policy on cards.branch as last fetched
// (landed.ReadPolicy), whatever the batch's checkout or the slice says. checkout is the batch
// checkout's jackstay.json. A project with no card policy there has no bound card to take.
func (here repo) takeBound(ctx context.Context, request addRequest, checkout config.Config) (boundToSlice, error) {
	slice := request.slice
	bound, unread := cardbinding.Cards(ctx, here.git, slice)
	unbound := unread == nil && len(bound) == 0
	if request.closes && unbound {
		return boundToSlice{}, refused("--closes finishes the cards %s is bound to (`jst start --card`, `jst cards bind`), and it is bound to none", slice)
	}
	policy, err := landed.ReadPolicy(here.git, checkout)
	if err != nil {
		if unbound || (request.leaveBound && !request.closes) {
			return boundToSlice{}, nil
		}
		return boundToSlice{}, refused("whether the cards %s is bound to are taken cannot be told: %v; --no-binding-defaults "+
			"adds the slice without them", slice, err)
	}
	taken := boundToSlice{rules: policy.Rules}
	if !request.takeBound && (request.leaveBound || !policy.BindingDefaults) {
		if request.closes {
			because := "--no-binding-defaults"
			if !request.leaveBound {
				because = fmt.Sprintf("`cards.binding_defaults` is false on %s at %s", policy.Ref, short(policy.Commit))
			}
			return boundToSlice{}, refused("--closes finishes the cards %s is bound to, and they are not taken (%s): "+
				"--binding-defaults takes them", slice, because)
		}
	} else {
		if unread != nil {
			return boundToSlice{}, refused("%v", unread)
		}
		for _, id := range bound {
			// The union would drop it, and a closure --closes asks for with it.
			if !policy.Rules.ID.MatchString(id) {
				return boundToSlice{}, refused("%s is bound to %s, which is no card ID by `cards.id` on %s at %s: "+
					"--no-binding-defaults adds the slice without its bound cards", slice, id, policy.Ref, short(policy.Commit))
			}
		}
		taken.ids = bound
	}
	if !unbound || request.takeBound || request.leaveBound {
		names := "none"
		if len(taken.ids) > 0 {
			names = strings.Join(taken.ids, ", ")
		}
		taken.shown = fmt.Sprintf("bound cards: %s (policy at %s)", names, short(policy.Commit))
	}
	return taken, nil
}

// deltaBase is where a re-add's delta starts: the tip the batch holds, unless the slice has merged
// the batch since that tip was added (the merge base of the batch and the slice holds the commit
// that recorded it); then that merge base, so what the slice resolved in the merge goes in where it
// differs from the batch.
func (here repo) deltaBase(recorded member, head, tip string) (string, error) {
	mergeBase, err := here.line("merge-base", head, tip)
	if err != nil || !treeID.MatchString(mergeBase) {
		return "", failed("the merge base of the batch and %s cannot be found: %s", recorded.branch, gitSaid(orNoAnswer(err), 200))
	}
	if here.succeeds("merge-base", "--is-ancestor", recorded.recordedBy, mergeBase) {
		return mergeBase, nil
	}
	return recorded.tip, nil
}

// orNoAnswer is err, or for none an error saying git gave no usable answer.
func orNoAnswer(err error) error {
	if err == nil {
		return errors.New("git gave no commit")
	}
	return err
}

// memberMessage is the message of a member commit: the subject, the union of the slice's Card
// lines and its bound cards (each `(closes)` with closes), the slice's revert lines, and
// `Batch-member: SLICE@TIP`.
func memberMessage(rules cards.Rules, subject string, commits []cards.Commit, bound []string, closes bool, slice, tip string) string {
	// The bound cards first: the slice is work for them.
	messages := make([]string, 0, len(commits)+1)
	if len(bound) > 0 {
		items := slices.Clone(bound)
		for index := range items {
			if closes {
				items[index] += " (closes)"
			}
		}
		messages = append(messages, "Card: "+strings.Join(items, ", "))
	}
	for _, commit := range commits {
		messages = append(messages, commit.Message)
	}
	union := rules.UnionOf(messages)
	lines := []string{subject, ""}
	if union.Card != "" {
		lines = append(lines, union.Card)
	}
	lines = append(lines, union.Reverts...)
	lines = append(lines, memberPrefix+slice+"@"+tip)
	return strings.Join(lines, "\n") + "\n"
}

// judgeAloneSlice refuses (exit 1) a slice whose own commits (the revisions: the slice's tip
// without the batch, the default branch and, on a re-add, the tip the batch holds) touch a path of
// a set `land.alone` names: such a slice lands by itself. Commits the slice took from the default
// branch, or merges, are not its own.
func (here repo) judgeAloneSlice(alone []config.PathSet, revisions []string, slice string) error {
	if len(alone) == 0 {
		return nil
	}
	named, err := here.setsTouched(alone, revisions, slice)
	if err != nil || len(named) == 0 {
		return err
	}
	return failed("%s touches paths that land alone (`land.alone`):\n- %s\nland it by itself with `jst land`, not in a batch",
		slice, strings.Join(setLines(named), "\n- "))
}

// touchedSet is a path set and the touched paths that match it.
type touchedSet struct {
	Set   string   `json:"set"`
	Paths []string `json:"paths"`
}

// setLines are a line for each set, naming it and its paths.
func setLines(touched []touchedSet) []string {
	lines := make([]string, len(touched))
	for index, each := range touched {
		lines[index] = fmt.Sprintf("set `%s`: %s", each.Set, listed(each.Paths))
	}
	return lines
}

// setsTouched are those of the sets that a path the commits of revisions touch matches, each with
// those paths. A merge's commit is not looked at: what it brings is another
// branch's.
func (here repo) setsTouched(sets []config.PathSet, revisions []string, slice string) ([]touchedSet, error) {
	out, err := here.run(append([]string{"log", "--no-relative", "--name-only", "--no-renames", "-z", "--format="}, append(revisions, "--")...)...)
	if err != nil {
		return nil, failed("the paths %s touches cannot be listed: %s", slice, gitSaid(err, 200))
	}
	touched := splitNames(out)
	slices.Sort(touched)
	touched = slices.Compact(touched)
	var named []touchedSet
	for _, set := range sets {
		var paths []string
		for _, file := range touched {
			if set.Matches(file) {
				paths = append(paths, file)
			}
		}
		if len(paths) > 0 {
			named = append(named, touchedSet{Set: set.Name, Paths: paths})
		}
	}
	return named, nil
}

// warnOpenCards says, for --closes, which bound cards the slice's tip does not mark done or
// verified: the batch is added, and `jst land` refuses it until the card file says so.
func (here repo) warnOpenCards(ctx context.Context, rules cards.Rules, tip string, bound []string, stderr io.Writer) error {
	listed, err := here.run("ls-tree", "-r", "-z", "--name-only", "--full-tree", tip, "--", rules.Dir)
	if err != nil {
		return failed("the card files at %s cannot be read: %s", short(tip), gitSaid(err, 300))
	}
	closing := make([]string, len(bound))
	for index, id := range bound {
		closing[index] = id + " (closes)"
	}
	found, err := lint.ClosingCards(rules, lint.RevisionFiles(ctx, tip, here.git), splitNames(listed), "Card: "+strings.Join(closing, ", "))
	if err != nil {
		return refused("%v", err)
	}
	for _, finding := range found {
		fmt.Fprintf(stderr, "jst batch add: warning: %s (jst land refuses the batch until it does)\n", finding.Text)
	}
	return nil
}

// squashSlice is a slice's first add: `git merge --squash` of its tip, then one commit. A conflict
// is left in place with the message ready, exit 1.
func (here repo) squashSlice(head, tip, slice, message string) error {
	merged, err := here.mergeTree(head, tip, "")
	if err != nil {
		return err
	}
	if err := here.nothingInTheWay(head, merged.tree, slice); err != nil {
		return err
	}
	if _, err := here.run("merge", "--squash", "--quiet", "--no-overwrite-ignore", tip); err != nil {
		unmerged, listErr := here.run("diff", "-z", "--name-only", "--diff-filter=U")
		conflicted := splitNames(unmerged)
		if listErr != nil || len(conflicted) == 0 {
			if overwritten := inTheWaySaid(err, slice); overwritten != nil {
				return overwritten
			}
			return failed("git merge --squash %s failed: %s", slice, gitSaid(err, 300))
		}
		// git commit takes SQUASH_MSG as the message: the slice's lines go in with the resolution.
		place, pathErr := here.line("rev-parse", "--path-format=absolute", "--git-path", "SQUASH_MSG")
		if pathErr == nil {
			pathErr = writeMessage(place, message)
		}
		if pathErr != nil {
			return failed("the squash of %s stopped at a conflict in: %s, and its message could not be written to "+
				"SQUASH_MSG (%v). Resolve, `git add` them and commit with this message (`git commit -F FILE`), not "+
				"git's, or `git reset --merge`:\n%s", slice, strings.Join(quoteAll(conflicted), ", "), pathErr, message)
		}
		return failed("the squash of %s stopped at a conflict in: %s. Resolve, `git add` them and "+
			"`git commit --no-edit --cleanup=strip` (the message with the slice's lines is ready; --cleanup=strip drops the "+
			"`# Conflicts:` lines git adds); or `git reset --merge`", slice, strings.Join(quoteAll(conflicted), ", "))
	}
	return here.commitMember(message)
}

// writeMessage writes the prepared message where git commit takes it (a test makes it fail).
var writeMessage = func(place, message string) error { return os.WriteFile(place, []byte(message), 0o600) }

// applyDelta is a re-add: only what the slice gained from `from` (deltaBase) to tip, merged into the batch
// in memory (`git merge-tree --merge-base`), written to the index and the files, then one commit.
// A conflict changes nothing, exit 1.
func (here repo) applyDelta(head, from, tip, slice, message string) error {
	merged, err := here.mergeTree(head, tip, from)
	if err != nil {
		return err
	}
	if len(merged.conflicted) > 0 {
		return failed("the commits of %s since %s conflict with the batch in: %s; nothing changed. Merge the batch into %s, "+
			"resolve there, and add it again", slice, short(from), strings.Join(quoteAll(merged.conflicted), ", "), slice)
	}
	if err := here.nothingInTheWay(head, merged.tree, slice); err != nil {
		return err
	}
	if now, err := here.line("rev-parse", "--verify", "--quiet", "HEAD^{commit}"); err != nil || now != head {
		return failed("HEAD moved while jst batch add looked at it (from %s): nothing added; run it again", head)
	}
	if _, err := here.run("read-tree", "-u", "-m", head, merged.tree); err != nil {
		return failed("git read-tree of the new commits of %s failed: %s", slice, gitSaid(err, 300))
	}
	return here.commitMember(message)
}

// nothingInTheWay refuses (exit 1) when moving from head to tree would write over files here git
// does not track.
func (here repo) nothingInTheWay(head, tree, slice string) error {
	found, err := here.obstaclesTo(head, tree)
	if err != nil {
		return err
	}
	if len(found) > 0 {
		return failed("%d files here that git does not track would be written over by %s: %s — move them aside first",
			len(found), slice, listed(found))
	}
	return nil
}

// commitMember commits what is staged, empty or not (a re-add may bring no file), with message.
func (here repo) commitMember(message string) error {
	if _, err := here.runInput([]byte(message), "commit", "--quiet", "--allow-empty", "-F", "-"); err != nil {
		return failed("git commit failed: %s; the slice is staged: commit it with this message, or `git reset --merge`:\n%s",
			gitSaid(err, 300), message)
	}
	return nil
}

func runBatchShow(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	var asJSON bool
	positional, err := parseArgs(args, map[string]*bool{"--json": &asJSON}, nil, nil)
	switch {
	case errors.Is(err, errHelp):
		fmt.Fprintln(stdout, batchShowUsage)
		return 0
	case err == nil && len(positional) > 1:
		err = fmt.Errorf("one batch at most, not %d", len(positional))
	}
	if err != nil {
		fmt.Fprintf(stderr, "jst batch show: %v\n%s\n", err, batchShowUsage)
		return 2
	}
	workDir, err := os.Getwd()
	if err != nil {
		return finish("batch show", refused("%v", err), stderr)
	}
	name := ""
	if len(positional) == 1 {
		name = positional[0]
	}
	shown, err := showBatch(name, workDir)
	if err != nil {
		return finish("batch show", err, stderr)
	}
	if asJSON {
		encoder := json.NewEncoder(stdout)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(shown); err != nil {
			return finish("batch show", failed("%v", err), stderr)
		}
		return 0
	}
	shown.write(stdout)
	return 0
}

// batchView is `jst batch show`'s answer (--json writes it as is).
type batchView struct {
	Batch   string       `json:"batch"`
	Base    string       `json:"base"`
	Ahead   int          `json:"ahead"`
	Behind  int          `json:"behind"`
	Members []memberView `json:"members"`
	// Card is the union of the commits' Card lines, as `jst land` writes it in the description.
	Card    string       `json:"card"`
	Cards   []cardView   `json:"cards"`
	Commits []commitView `json:"commits"`
	// PullRequest is the open change request from the batch, when the host said; PullRequestNote
	// says why it is not known.
	PullRequest     *pullView `json:"pull_request"`
	PullRequestNote string    `json:"pull_request_note,omitempty"`
}

type memberView struct {
	Branch string `json:"branch"`
	Tip    string `json:"tip"`
	// Newer counts the slice's commits past Tip, to add again; nil when the branch is gone.
	Newer *int `json:"newer_commits"`
}

type cardView struct {
	ID     string `json:"id"`
	Closes bool   `json:"closes"`
}

type commitView struct {
	Hash    string `json:"hash"`
	Subject string `json:"subject"`
}

type pullView struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
}

// openPulls are the open change requests from branch on the host of the checkout at root (a test
// gives its own).
var openPulls = func(ctx context.Context, root, branch string) ([]hosting.Change, error) {
	_, loaded, err := config.Load(root, []string{"github"})
	if err != nil {
		return nil, err
	}
	repository, err := remote.RepositoryOf(ctx, gitcli.Git{Dir: root}, loaded.Section("github"))
	if err != nil {
		return nil, err
	}
	settings, _ := loaded.GitHub()
	host, _, err := gh.Connect(ctx, settings.Account, repository.String())
	if err != nil {
		return nil, err
	}
	return host.OpenChanges(ctx, branch)
}

// showBatch reads batch name (this checkout's branch when "") over the default branch as it is here.
func showBatch(name, workDir string) (batchView, error) {
	where, err := locate(workDir)
	if err != nil {
		return batchView{}, err
	}
	here := at(where.root)
	if name == "" {
		if name, err = here.line("symbolic-ref", "--short", "-q", "HEAD"); err != nil || name == "" {
			return batchView{}, refused("HEAD is detached: name the batch")
		}
	}
	if strings.HasPrefix(name, "-") || !here.succeeds("rev-parse", "--verify", "--quiet", "refs/heads/"+name) {
		return batchView{}, refused("there is no branch %s here", name)
	}
	base, err := where.defaultBranch(false)
	if err != nil {
		return batchView{}, refused("%v", err)
	}
	state, err := here.readBatch(name, base.Ref)
	if err != nil {
		return batchView{}, err
	}
	view := batchView{Batch: name, Base: base.Ref, Members: []memberView{}, Cards: []cardView{}, Commits: []commitView{}}
	counts, err := here.line("rev-list", "--left-right", "--count", "refs/heads/"+name+"..."+base.Ref)
	ahead, behind, found := strings.Cut(counts, "\t")
	if err != nil || !found {
		return batchView{}, unexpected("git rev-list --left-right --count gave %q", counts)
	}
	view.Ahead, _ = strconv.Atoi(ahead)
	view.Behind, _ = strconv.Atoi(behind)
	for _, each := range state.members {
		shown := memberView{Branch: each.branch, Tip: each.tip}
		if here.succeeds("rev-parse", "--verify", "--quiet", "refs/heads/"+each.branch) {
			newer, err := here.line("rev-list", "--count", each.tip+"..refs/heads/"+each.branch)
			if err != nil {
				return batchView{}, failed("the commits of %s past %s, the tip the batch holds, cannot be counted: %s",
					each.branch, short(each.tip), gitSaid(err, 200))
			}
			count, err := strconv.Atoi(newer)
			if err != nil {
				return batchView{}, unexpected("git rev-list --count gave %q", newer)
			}
			shown.Newer = &count
		}
		view.Members = append(view.Members, shown)
	}
	_, loaded, err := config.Load(where.root, []string{"cards"})
	if err != nil {
		return batchView{}, refused("%v", err)
	}
	rules := cards.Rules{}
	if section := loaded.Section("cards"); section != nil {
		if rules, err = cards.FromSection(section); err != nil {
			return batchView{}, refused("cards: %v", err)
		}
	}
	messages := make([]string, len(state.commits))
	for index, commit := range state.commits {
		messages[index] = commit.Message
		subject, _, _ := strings.Cut(commit.Message, "\n")
		view.Commits = append(view.Commits, commitView{Hash: commit.Hash, Subject: subject})
	}
	view.Card = rules.UnionOf(messages).Card
	if value, isCards := strings.CutPrefix(view.Card, "Card: "); isCards && !strings.HasPrefix(value, "none") {
		for _, item := range strings.Split(value, ", ") {
			id, closes := strings.CutSuffix(item, " (closes)")
			view.Cards = append(view.Cards, cardView{ID: id, Closes: closes})
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pulls, err := openPulls(ctx, where.root, name)
	switch {
	case err != nil:
		view.PullRequestNote = "unknown: " + err.Error()
	case len(pulls) == 0:
		view.PullRequestNote = "none open"
	default:
		view.PullRequest = &pullView{Number: pulls[0].Number, URL: pulls[0].URL}
	}
	return view, nil
}

// write is the view for a person.
func (view batchView) write(out io.Writer) {
	fmt.Fprintf(out, "batch %s: %d commits ahead of %s, %d behind\n", view.Batch, view.Ahead, view.Base, view.Behind)
	if len(view.Members) == 0 {
		fmt.Fprintln(out, "members: none yet (jst batch add SLICE)")
	} else {
		fmt.Fprintln(out, "members:")
	}
	for _, each := range view.Members {
		state := "the branch is gone"
		switch {
		case each.Newer == nil:
		case *each.Newer == 0:
			state = "up to date"
		default:
			state = fmt.Sprintf("%d newer commits: jst batch add %s", *each.Newer, each.Branch)
		}
		fmt.Fprintf(out, "  %s at %s (%s)\n", each.Branch, short(each.Tip), state)
	}
	if view.Card != "" {
		fmt.Fprintf(out, "cards: %s\n", view.Card)
	}
	fmt.Fprintln(out, "commits:")
	for _, commit := range view.Commits {
		fmt.Fprintf(out, "  %s %s\n", short(commit.Hash), commit.Subject)
	}
	if view.PullRequest != nil {
		fmt.Fprintf(out, "pull request: #%d %s\n", view.PullRequest.Number, view.PullRequest.URL)
	} else {
		fmt.Fprintf(out, "pull request: %s\n", view.PullRequestNote)
	}
}

// exitNoneNamed is `jst batch blame` naming no member: an answer, apart from git refusing (exit 1).
const exitNoneNamed = 3

func runBatchBlame(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	var asJSON bool
	positional, err := parseArgs(args, map[string]*bool{"--json": &asJSON}, nil, nil)
	switch {
	case errors.Is(err, errHelp):
		fmt.Fprintln(stdout, batchBlameUsage)
		return 0
	case err == nil && (len(positional) == 0 || len(positional) > 2):
		err = fmt.Errorf("a check and at most one batch, not %d words", len(positional))
	}
	if err != nil {
		fmt.Fprintf(stderr, "jst batch blame: %v\n%s\n", err, batchBlameUsage)
		return 2
	}
	workDir, err := os.Getwd()
	if err != nil {
		return finish("batch blame", refused("%v", err), stderr)
	}
	name := ""
	if len(positional) == 2 {
		name = positional[1]
	}
	blamed, err := blameBatch(positional[0], name, workDir)
	if err != nil {
		return finish("batch blame", err, stderr)
	}
	if asJSON {
		encoder := json.NewEncoder(stdout)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(blamed); err != nil {
			return finish("batch blame", failed("%v", err), stderr)
		}
	} else {
		blamed.write(stdout)
	}
	if len(blamed.Members) == 0 {
		return exitNoneNamed
	}
	return 0
}

// blameView is `jst batch blame`'s answer (--json writes it as is).
type blameView struct {
	Check string `json:"check"`
	Batch string `json:"batch"`
	// Members are those named, in the order first added; empty when none is.
	Members []blamedMember `json:"members"`
	// sets are the names of the sets the check maps to, and base the default branch, for the text.
	sets []string
	base string
}

// blamedMember is a member whose own diff touches the sets, at the tip the batch holds.
type blamedMember struct {
	Branch string       `json:"branch"`
	Tip    string       `json:"tip"`
	Sets   []touchedSet `json:"sets"`
}

// blameBatch is what `jst batch blame` answers: the members of batch name (this checkout's branch
// when "") whose own diff touches a path of a set `test.checks` maps check to. A member's own diff
// is that of the commits of the tip its newest member line names, without the batch and the default
// branch: every commit of it the batch holds, re-adds included, and none it took from them.
func blameBatch(check, name, workDir string) (blameView, error) {
	where, err := locate(workDir)
	if err != nil {
		return blameView{}, err
	}
	_, loaded, err := config.Load(where.root, []string{"test", "paths"})
	if err != nil {
		return blameView{}, refused("%v", err)
	}
	sets, mapped := loaded.CheckSets(check)
	if !mapped {
		known := "none"
		if checks := loaded.CheckNames(); len(checks) > 0 {
			known = strings.Join(quoteAll(checks), ", ")
		}
		return blameView{}, refused("`test.checks` has no entry for the check %q (the checks it maps: %s): map it to the path sets it judges", check, known)
	}
	here := at(where.root)
	if name == "" {
		if name, err = here.line("symbolic-ref", "--short", "-q", "HEAD"); err != nil || name == "" {
			return blameView{}, refused("HEAD is detached: name the batch")
		}
	}
	if strings.HasPrefix(name, "-") || !here.succeeds("rev-parse", "--verify", "--quiet", "refs/heads/"+name) {
		return blameView{}, refused("there is no branch %s here", name)
	}
	base, err := where.defaultBranch(false)
	if err != nil {
		return blameView{}, refused("%v", err)
	}
	state, err := here.readBatch(name, base.Ref)
	if err != nil {
		return blameView{}, err
	}
	view := blameView{Check: check, Batch: name, Members: []blamedMember{}, base: base.Ref}
	for _, set := range sets {
		view.sets = append(view.sets, "`"+set.Name+"`")
	}
	for _, each := range state.members {
		touched, err := here.setsTouched(sets, []string{each.tip, "^refs/heads/" + name, "^" + base.Ref}, each.branch)
		if err != nil {
			return blameView{}, err
		}
		if len(touched) > 0 {
			view.Members = append(view.Members, blamedMember{Branch: each.branch, Tip: each.tip, Sets: touched})
		}
	}
	return view, nil
}

// write is the view for a person.
func (view blameView) write(out io.Writer) {
	sets := strings.Join(view.sets, ", ")
	if len(view.Members) == 0 {
		fmt.Fprintf(out, "no member of batch %s touches a path of %s, the sets `test.checks` maps %q to: "+
			"look at how the members meet, or at %s\n", view.Batch, sets, view.Check, view.base)
		return
	}
	fmt.Fprintf(out, "the members of batch %s whose own diff touches %s, the sets `test.checks` maps %q to:\n", view.Batch, sets, view.Check)
	for _, each := range view.Members {
		fmt.Fprintf(out, "  %s at %s: %s\n", each.Branch, short(each.Tip), strings.Join(setLines(each.Sets), "; "))
	}
}
