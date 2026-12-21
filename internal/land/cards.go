package land

import (
	"fmt"
	"slices"
	"strings"

	"github.com/zima-oss/jackstay/internal/cardbinding"
	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/hosting"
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

// boundLine is the Card line of the cards the branch is bound to (`jst start --card`, git config
// `branch.NAME.jstCard`), standing in for --card when none is given: "" when the branch is bound
// to none. A bare --closes finishes them all, --closes ID one of them. Without --closes, an open
// change request or --body-file keeps the description it has: a second call (after a pending
// wait, say) must not undo the `(closes)` an earlier one wrote.
func (work *session) boundLine(open bool) (string, error) {
	ids, err := cardbinding.Cards(work.ctx, work.git, work.branch)
	if err != nil {
		return "", err
	}
	if len(ids) == 0 {
		if work.options.closing() {
			return "", failf(exitInvalid, "--closes marks cards finished: give --card ID, or bind the branch "+
				"to its cards with `jst start NAME --card ID`")
		}
		return "", nil
	}
	if err := work.options.closesAmong(ids, "the cards branch "+work.branch+" is bound to"); err != nil {
		return "", err
	}
	if !work.options.closing() && (open || work.options.bodyFile != "") {
		return "", nil
	}
	work.say("branch %s is work for %s (git config branch.%s.%s)", work.branch, strings.Join(ids, ", "), work.branch, cardbinding.Key)
	return "Card: " + strings.Join(work.options.marked(ids), ", "), nil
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

// cardsSectionOf is the `cards` section of a jackstay.json (as bytes) when it puts the Card line
// in the change request's description (`cards.unit` `pr`, the default), else nil.
func cardsSectionOf(data []byte) map[string]any {
	loaded, err := config.Parse(data)
	if err != nil {
		return nil
	}
	section := loaded.Section("cards")
	if section == nil {
		return nil
	}
	if unit, _ := section["unit"].(string); unit != "" && unit != "pr" {
		return nil
	}
	return section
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
