package land

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/zima-oss/jackstay/internal/cardbinding"
	"github.com/zima-oss/jackstay/internal/cards"
	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/gitcli"
	"github.com/zima-oss/jackstay/internal/hosting"
	"github.com/zima-oss/jackstay/internal/landed"
	"github.com/zima-oss/jackstay/internal/lint"
	"github.com/zima-oss/jackstay/internal/release"
)

// The Card line is pr-land's safety check, kept: jst land judges the exact description it writes
// or merges with, against the files of the in-memory merge of the head with the base, by the
// base's `cards` section (as `jst lint pr` does). CI's lint judges the tree's rules; it is read by
// commit, so it cannot vouch for one version of the description: this judgement can.

// closesFlag is --closes: bare, every card is finished; --closes ID (repeatable), that one.
type closesFlag struct {
	all bool
	ids []string
}

func (closes *closesFlag) String() string { return strings.Join(closes.ids, ",") }

func (closes *closesFlag) IsBoolFlag() bool { return true }

// namedID marks a value closesWithItsID passed as an ID: no argument holds a NUL, so only a bare
// --closes reaches Set as "true", and an ID named `true` or `false` stays an ID.
const namedID = "\x00"

func (closes *closesFlag) Set(value string) error {
	if id, named := strings.CutPrefix(value, namedID); named {
		closes.ids = append(closes.ids, id)
	} else {
		closes.all = true
	}
	return nil
}

// closesWithItsID writes `--closes ID` and `--closes=ID` as `--closes=` with the ID marked, which
// the flag package reads as a value: jst land takes no words besides its flags, so a word after
// --closes that is not a flag is its ID.
func closesWithItsID(args []string) []string {
	out := make([]string, 0, len(args))
	for index := 0; index < len(args); index++ {
		word := args[index]
		if word == "--" {
			return append(out, args[index:]...)
		}
		if (word == "--closes" || word == "-closes") && index+1 < len(args) && !strings.HasPrefix(args[index+1], "-") {
			out = append(out, "--closes="+namedID+args[index+1])
			index++
			continue
		}
		for _, prefix := range []string{"--closes=", "-closes="} {
			if value, given := strings.CutPrefix(word, prefix); given {
				word = "--closes=" + namedID + value
				break
			}
		}
		out = append(out, word)
	}
	return out
}

// closing says whether --closes was given, bare or with an ID.
func (chosen options) closing() bool { return chosen.closesAll || len(chosen.closesIDs) > 0 }

// closesAmong refuses a --closes ID that is not among ids (whose they are, for the message).
func (chosen options) closesAmong(ids []string, whose string) error {
	for _, id := range chosen.closesIDs {
		if !slices.Contains(ids, id) {
			return failf(exitInvalid, "--closes %s: %s are %s, and it is not one of them", id, whose, strings.Join(ids, ", "))
		}
	}
	return nil
}

// marked are ids with those --closes finishes written `ID (closes)`.
func (chosen options) marked(ids []string) []string {
	written := make([]string, 0, len(ids))
	for _, id := range ids {
		if chosen.closesAll || slices.Contains(chosen.closesIDs, id) {
			id += " (closes)"
		}
		written = append(written, id)
	}
	return written
}

// boundCards is what a call takes from the branch's binding (`jst start --card`, `jst cards bind`,
// internal/cardbinding).
type boundCards struct {
	// line is the Card line of the bound cards this call writes into the description ("": none).
	line string
	// ids are the cards line names.
	ids []string
	// policy is the commit the card policy was read at; "" when there is nothing to say (no binding
	// and no flag, or no policy to read).
	policy string
}

// sayBound says ids as the bound cards taken, on standard output; nothing without a policy.
func (work *session) sayBound(bound boundCards, ids []string) {
	if bound.policy == "" {
		return
	}
	names := "none"
	if len(ids) > 0 {
		names = strings.Join(ids, ", ")
	}
	work.say("bound cards: %s (policy at %s)", names, short(bound.policy, 10))
}

// boundIn are those of the bound cards this call takes that a description names as asked: the card,
// and `(closes)` with it where --closes finishes it. rules read the description's Card lines.
func (chosen options) boundIn(bound boundCards, rules cards.Rules, description string) []string {
	items := strings.Split(strings.TrimPrefix(rules.UnionOf([]string{description}).Card, "Card: "), ", ")
	var held []string
	for _, id := range bound.ids {
		asked := chosen.marked([]string{id})[0]
		if slices.Contains(items, asked) || slices.Contains(items, id+" (closes)") {
			held = append(held, id)
		}
	}
	return held
}

// bindingWanted is what the call itself says of the bound cards: off with --card, which wins, or
// with --no-binding-defaults; on with --binding-defaults; nil leaves it to cards.binding_defaults.
func (chosen options) bindingWanted() *bool {
	if len(chosen.cards) > 0 {
		off := false
		return &off
	}
	return chosen.bindingDefaults
}

// boundCards decides whether the bound cards stand in for --card, once the base is fetched: a flag
// of the call, else `cards.binding_defaults` of the committed policy on cards.branch
// (landed.ReadPolicyFetched). A bare --closes finishes them all, --closes ID one of them. Without --closes,
// an open change request or --body-file keeps the description it has: a second call (after a pending
// wait, say) must not undo the `(closes)` an earlier one wrote. A base without a `cards` section
// takes none, and one whose `cards.unit` is commit has its Card lines in the commits.
func (work *session) boundCards(open bool, baseFile []byte) (boundCards, error) {
	chosen := work.options
	// The closures only a binding could give: --card's are written with --card.
	closing := chosen.closing() && len(chosen.cards) == 0
	section, inDescription := cardsOf(baseFile)
	if section == nil {
		if closing {
			return boundCards{}, failf(exitInvalid, "--closes marks cards finished, and %s has no `cards` section: give --card ID", work.base)
		}
		return boundCards{}, nil
	}
	ids, unread := cardbinding.Cards(work.ctx, work.git, work.branch)
	if unread == nil && len(ids) == 0 {
		if closing {
			return boundCards{}, failf(exitInvalid, "--closes marks cards finished: give --card ID, or bind the branch "+
				"to its cards with `jst cards bind ID` or `jst start NAME --card ID`")
		}
		if chosen.bindingDefaults == nil {
			return boundCards{}, nil
		}
	}
	wanted := chosen.bindingWanted()
	// left says the description takes no bound card, whatever the policy says.
	left := !closing && ((wanted != nil && !*wanted) || !inDescription || open || chosen.bodyFile != "")
	policy, err := landed.ReadPolicyFetched(work.realGit(), work.config, work.remoteName, work.base)
	switch {
	case err != nil && (left || (unread == nil && len(ids) == 0)):
		return boundCards{}, nil
	case err != nil:
		return boundCards{}, failf(exitInvalid, "whether branch %s's bound cards are taken cannot be told: %v; give --card ID, "+
			"or --no-binding-defaults", work.branch, err)
	case wanted == nil:
		wanted = &policy.BindingDefaults
	}
	none := boundCards{policy: policy.Commit}
	switch {
	case left:
		return none, nil
	case !*wanted && closing:
		return boundCards{}, failf(exitInvalid, "--closes marks cards finished, and the cards branch %s is bound to are not taken "+
			"(%s): give --card ID, or --binding-defaults", work.branch, offBecause(chosen, policy))
	case !*wanted:
		return none, nil
	case !inDescription:
		return boundCards{}, failf(exitInvalid, "--closes marks cards finished in the description, and the Card lines of %s are "+
			"in the commits (`cards.unit` is commit): write `Card: ID (closes)` in a commit, or give --card ID", work.base)
	case unread != nil:
		return boundCards{}, failf(exitInvalid, "%v", unread)
	case len(ids) == 0:
		return none, nil
	}
	if err := chosen.closesAmong(ids, "the cards branch "+work.branch+" is bound to"); err != nil {
		return boundCards{}, err
	}
	return boundCards{line: "Card: " + strings.Join(chosen.marked(ids), ", "), ids: ids, policy: policy.Commit}, nil
}

// offBecause says what turned the bound cards off: the call's flag, else the policy's key.
func offBecause(chosen options, policy landed.Policy) string {
	if chosen.bindingDefaults != nil {
		return "--no-binding-defaults"
	}
	return fmt.Sprintf("`cards.binding_defaults` is false on %s at %s", policy.Ref, short(policy.Commit, 10))
}

// realGit is git in the checkout for the readers of other packages, which ignores `git replace`
// refs as every git call of a landing does (withoutReplacements).
func (work *session) realGit() gitcli.Git {
	return gitcli.Git{Dir: work.deps.Dir, Env: append(gitcli.WithoutRepository(os.Environ()), "GIT_NO_REPLACE_OBJECTS=1")}
}

// cardLine is the `Card:` line --card asks for ("" without one).
func cardLine(ids []string, reason string) (string, error) {
	reason = strings.TrimSpace(reason)
	if len(ids) == 0 {
		if reason != "" {
			return "", failf(exitInvalid, "--reason goes with --card none")
		}
		return "", nil
	}
	if slices.Contains(ids, "none") {
		if len(ids) > 1 || reason == "" {
			return "", failf(exitInvalid, "--card none stands alone and needs --reason TEXT")
		}
		return "Card: none (" + reason + ")", nil
	}
	if reason != "" {
		return "", failf(exitInvalid, "--reason goes with --card none")
	}
	var unique []string
	for _, id := range ids {
		if !slices.Contains(unique, id) {
			unique = append(unique, id)
		}
	}
	return "Card: " + strings.Join(unique, ", "), nil
}

// withLine is body with the line added as its last paragraph.
func withLine(body, line string) string {
	if line == "" {
		return body
	}
	if strings.TrimSpace(body) == "" {
		return line + "\n"
	}
	return strings.TrimRight(body, "\n") + "\n\n" + line + "\n"
}

// withoutCardLines is a description with its `Card:` lines taken out (those cards.Lines reads:
// `Card: ` at the first column; an indented line is prose and stays), and the blank lines they
// leave at its end.
func withoutCardLines(body string) string {
	lines := strings.Split(body, "\n")
	kept := lines[:0]
	for _, each := range lines {
		if !strings.HasPrefix(each, "Card: ") {
			kept = append(kept, each)
		}
	}
	return strings.TrimRight(strings.Join(kept, "\n"), "\n \t")
}

// cardsOf is the `cards` section of a jackstay.json (as bytes; nil without one), and whether it
// puts the Card line in the change request's description (`cards.unit` `pr`, the default).
func cardsOf(data []byte) (section map[string]any, inDescription bool) {
	loaded, err := config.Parse(data)
	if err != nil {
		return nil, false
	}
	section = loaded.Section("cards")
	unit, _ := section["unit"].(string)
	return section, section != nil && (unit == "" || unit == "pr")
}

// cardsSectionOf is the `cards` section of a jackstay.json when it puts the Card line in the
// change request's description, else nil.
func cardsSectionOf(data []byte) map[string]any {
	if section, inDescription := cardsOf(data); inDescription {
		return section
	}
	return nil
}

func cardExempt(section map[string]any, branch string) bool {
	exempt, _ := section["exempt_branches"].([]any)
	return slices.ContainsFunc(exempt, func(item any) bool { return item == branch })
}

// judgeDescription judges a description's Card line by a base's `cards` section (nil: none to
// judge) against the files of the in-memory merge of head with base.
func (work *session) judgeDescription(section map[string]any, base, head, body string) error {
	if section == nil || cardExempt(section, work.branch) {
		return nil
	}
	out, err := work.git.Run(work.ctx, "merge-tree", "--write-tree", base, head)
	tree, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	if err != nil || tree == "" {
		return failf(exitRefused, "the merge of %s with %s cannot be made here to judge the Card line (%v)", short(head, 10), short(base, 10), err)
	}
	found, err := lint.CardLines(section, lint.RevisionFiles(work.ctx, tree, work.git), body)
	if err != nil {
		return failf(exitRefused, "the Card line cannot be checked: %v", err)
	}
	commits, err := lint.CommitsBetween(work.ctx, work.git, base, head)
	if err != nil {
		return failf(exitRefused, "the commits' Card lines cannot be read: %v", err)
	}
	incomplete, err := lint.IncompleteLines(section, body, commits)
	if err != nil {
		return failf(exitRefused, "the Card line cannot be checked: %v", err)
	}
	found = append(found, incomplete...)
	if len(found) == 0 {
		return nil
	}
	problems := make([]string, 0, len(found))
	for _, finding := range found {
		problems = append(problems, fmt.Sprintf("[%s] %s", finding.Rule, finding.Text))
	}
	return failf(exitRefused, "the description fails the Card line's rules:\n- %s\n"+
		"(--card ID adds the line; --card none --reason TEXT for a change that is no card's work; "+
		"--body-file for lines --card cannot write)", strings.Join(problems, "\n- "))
}

// judgeChangesLine judges D1 (a changelog entry, or a `Changes: none (reason)` line) on a
// description by the base's file (W-047), with lint's shared rule: the diff from the merge base and
// the description, never the release history. CI's lint is read by commit, so it cannot vouch for
// one version of the description; this judgement can.
func (work *session) judgeChangesLine(baseFile []byte, base, head, body string) error {
	baseConfig, err := config.Parse(baseFile)
	if err != nil || baseConfig.Section("changes") == nil {
		return nil
	}
	root, err := work.gitLine("rev-parse", "--show-toplevel")
	if err != nil {
		return failf(exitRefused, "not a checkout: %v", err)
	}
	mergeBase, err := work.gitLine("merge-base", base, head)
	if err != nil {
		return failf(exitRefused, "the merge base of %s and %s cannot be found: %v", short(base, 10), short(head, 10), err)
	}
	found, err := lint.ChangelogLine(release.NewRepo(root), baseConfig, lint.Change{Base: base, Head: head, MergeBase: mergeBase,
		HeadBranch: work.branch, Body: body})
	if err != nil {
		return failf(exitRefused, "the changelog line cannot be checked: %v", err)
	}
	if len(found) == 0 {
		return nil
	}
	problems := make([]string, 0, len(found))
	for _, finding := range found {
		problems = append(problems, fmt.Sprintf("[%s] %s", finding.Rule, finding.Text))
	}
	return failf(exitRefused, "the description fails the changelog rule:\n- %s", strings.Join(problems, "\n- "))
}

// cardsNeedAMergeCommit refuses `land.method: rebase` where the base's file puts the Card line in
// the description: a rebase writes no merge commit, so the line would not land.
func cardsNeedAMergeCommit(method hosting.Method, inDescription bool) error {
	if method == hosting.Rebase && inDescription {
		return failf(exitInvalid, "`land.method` is rebase, and the base's Card line is in the change request's "+
			"description, which a rebase does not land: use squash or merge")
	}
	return nil
}
