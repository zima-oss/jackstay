// Package cards reads the `Card:` lines of a message and judges them (docs/design/implementation.md,
// section 4.1): which cards a change is work for, and whether its lines keep the convention. It is
// pure: the caller says which card files exist (from a tree, a checkout or a fake), so the guard's
// push rule and `jst lint` judge the same way and neither needs a second copy.
package cards

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// Rule ids of what a message can break. They are what callers and the differential check
// compare; the sentences that go with them are each caller's own.
const (
	NoLine     = "card-line-missing"    // no line starts with "Card: "
	Unreadable = "card-line-unreadable" // a line that does not keep the form
	NoReason   = "card-none-reason"     // `none` without a reason in brackets, or not alone
	Unknown    = "card-unknown"         // an ID with no card file
	// ClosesOpen is a `(closes)` item whose card file, in the tree judged, is not `done` or
	// `verified`: the change says it finishes the card, and the card says it is not finished.
	ClosesOpen = "card-closes-open"
	// Incomplete is a description that lacks a card, a `(closes)` or a `Batch-member:` line one of
	// the change's commits gives: the description is what lands, so the commits' lines must be in it.
	Incomplete = "card-line-incomplete"
)

// batchMemberPrefix starts the line a batch's commit carries for each slice it took in.
const batchMemberPrefix = "Batch-member: "

// BatchMarker begins a batch's first commit, `Batch: NAME` (docs/design/implementation.md section
// 8.7): `jst batch` writes it, and `jst tidy` reads it to know a batch branch.
const BatchMarker = "Batch: "

// Closed says whether a card's `state` is a finished one: `done` or `verified`.
func Closed(state any) bool { return state == "done" || state == "verified" }

// Rules are a project's `cards` section as far as the lines need it.
type Rules struct {
	Dir string         // the folder of the card files, relative to the repository
	ID  *regexp.Regexp // a card's ID, matched whole
	// start matches an ID at the start of a file name.
	start *regexp.Regexp
	// anywhere matches an ID with what may stand before and after it (group 1).
	anywhere *regexp.Regexp
}

// New is the rules of a `cards` section's dir and id (an RE2 pattern).
func New(dir, id string) (Rules, error) {
	if dir == "" || id == "" {
		return Rules{}, errors.New("cards needs dir and id")
	}
	whole, err := regexp.Compile(`^(?:` + id + `)$`)
	if err != nil {
		return Rules{}, fmt.Errorf("cards.id: %w", err)
	}
	if whole.MatchString("") {
		return Rules{}, errors.New("cards.id must match a nonempty ID")
	}
	return Rules{Dir: strings.Trim(path.Clean(dir), "/"), ID: whole, start: regexp.MustCompile(`^(?:` + id + `)`),
		anywhere: regexp.MustCompile(`[^A-Za-z0-9-](` + id + `)(?:[^A-Za-z0-9]|$)`)}, nil
}

// FromSection is the rules of a `cards` section as internal/config returns it.
func FromSection(section map[string]any) (Rules, error) {
	dir, _ := section["dir"].(string)
	id, _ := section["id"].(string)
	return New(dir, id)
}

// IDOfFile is the card ID a file name starts with ("APP-140" of "APP-140-empty-state.md"), or "".
// The ID must be followed by "-" or "." (so APP-1400 is not APP-140's) and the name must end in
// ".md": a card is a Markdown file.
func (rules Rules) IDOfFile(name string) string {
	if !strings.HasSuffix(name, ".md") {
		return ""
	}
	for _, loc := range rules.start.FindAllStringIndex(name, -1) {
		if loc[0] != 0 {
			continue
		}
		rest := name[loc[1]:]
		if rest != "" && (rest[0] == '-' || rest[0] == '.') {
			return name[:loc[1]]
		}
	}
	return ""
}

// Files are the card files among paths (from the repository's root), by ID: a Markdown file
// directly in the cards folder whose name starts with an ID.
func (rules Rules) Files(paths []string) map[string][]string {
	out := map[string][]string{}
	for _, name := range paths {
		if path.Dir(name) != rules.Dir {
			continue
		}
		if id := rules.IDOfFile(path.Base(name)); id != "" {
			out[id] = append(out[id], name)
		}
	}
	return out
}

// Known is the set of card IDs among paths (from the repository's root): the IDs of Files.
func (rules Rules) Known(paths []string) map[string]bool {
	out := map[string]bool{}
	for id := range rules.Files(paths) {
		out[id] = true
	}
	return out
}

// Line is one `Card:` line read.
type Line struct {
	Number int      // the line's number in the message, from 1
	Text   string   // the line as written
	IDs    []string // the cards it names
	Closes []string // the cards among IDs written `ID (closes)`: the change finishes them
	None   string   // the reason of `none (…)`, when the line says none
	IsNone bool     // the line says none
}

// Finding is a rule a message breaks, with the line it is about (0 for the message as a whole)
// and the ID when it is about one card.
type Finding struct {
	Rule string
	Line int
	ID   string
	Text string
}

// Lines are the message's lines that start with "Card: " at the first column, line ends
// normalised first (a description edited on GitHub may carry carriage returns).
func Lines(message string) []Line {
	var out []Line
	message = strings.ReplaceAll(strings.ReplaceAll(message, "\r\n", "\n"), "\r", "\n")
	for index, text := range strings.Split(message, "\n") {
		if strings.HasPrefix(text, "Card: ") {
			out = append(out, Line{Number: index + 1, Text: text})
		}
	}
	return out
}

var (
	noneLine = regexp.MustCompile(`^none\s*\((.*)\)\s*\.?$`)
	// closing is an item written `CARD (closes)`, a full stop after it allowed.
	closing = regexp.MustCompile(`^(.*\S)\s+\(closes\)\s*\.?$`)
)

// Parse reads one line's value strictly: one or more cards separated by commas, each an ID or the
// path of its file in Dir, backquotes around it and a full stop after it allowed, and ` (closes)`
// after it when the change finishes the card; or `none (REASON)` alone. Each problem of the line
// is a finding.
func (rules Rules) Parse(line Line) (Line, []Finding) {
	value := strings.TrimSpace(strings.TrimPrefix(line.Text, "Card: "))
	// A line that ends in `(closes)` names a card, so `none (a), APP-1 (closes)` is not read as
	// `none` with the reason `a), APP-1 (closes`.
	if strings.HasPrefix(value, "none") && !closing.MatchString(value) {
		match := noneLine.FindStringSubmatch(value)
		if match == nil || strings.TrimSpace(match[1]) == "" {
			return line, []Finding{{Rule: NoReason, Line: line.Number, Text: line.Text}}
		}
		line.None, line.IsNone = strings.TrimSpace(match[1]), true
		return line, nil
	}
	if value == "" {
		return line, []Finding{{Rule: Unreadable, Line: line.Number, Text: line.Text}}
	}
	var found []Finding
	for _, item := range strings.Split(value, ",") {
		trimmed := strings.TrimSpace(item)
		if trimmed == "" || strings.HasPrefix(trimmed, "none") {
			rule := Unreadable
			if trimmed != "" {
				rule = NoReason
			}
			found = append(found, Finding{Rule: rule, Line: line.Number, Text: line.Text})
			continue
		}
		closes := false
		if match := closing.FindStringSubmatch(trimmed); match != nil {
			trimmed, closes = match[1], true
		}
		id := rules.item(trimmed)
		if id == "" {
			found = append(found, Finding{Rule: Unreadable, Line: line.Number, Text: line.Text})
			continue
		}
		if !slices.Contains(line.IDs, id) {
			line.IDs = append(line.IDs, id)
		}
		if closes && !slices.Contains(line.Closes, id) {
			line.Closes = append(line.Closes, id)
		}
	}
	return line, found
}

// Closing are the cards a message finishes: every ID one of its `Card:` lines writes `ID
// (closes)`, in order and once each. A card written bare on one line and `(closes)` on another is
// closed. Lines that do not parse close nothing (Check reports them).
func (rules Rules) Closing(message string) []string {
	var found []string
	for _, line := range Lines(message) {
		read, _ := rules.Parse(line)
		for _, id := range read.Closes {
			if !slices.Contains(found, id) {
				found = append(found, id)
			}
		}
	}
	return found
}

var (
	// revertsCommit is git's line in a revert's message (`git revert`).
	revertsCommit = regexp.MustCompile(`^[ \t]*This reverts commit ([0-9a-f]{7,64})\b`)
	// revertsPull is the line GitHub's revert button writes in the revert's description.
	revertsPull = regexp.MustCompile(`^[ \t]*Reverts [A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+#([0-9]+)\b`)
)

// Reverted are what a message says it reverts: commits (`This reverts commit H`, H full or a
// prefix of at least 7 characters) and pull requests (`Reverts OWNER/REPO#N`).
func Reverted(message string) (commits []string, pulls []int) {
	for _, text := range RevertLines(message) {
		if match := revertsCommit.FindStringSubmatch(text); match != nil {
			commits = append(commits, match[1])
		} else if match := revertsPull.FindStringSubmatch(text); match != nil {
			if number, err := strconv.Atoi(match[1]); err == nil {
				pulls = append(pulls, number)
			}
		}
	}
	return commits, pulls
}

// Reverts are what commits say they revert (Reverted): commits, in full or by a prefix, and pull
// requests.
type Reverts struct {
	Commits []string
	Pulls   []int
}

// Names says whether one of them names a landing, by any hash its commit has had or by the pull
// request it landed (nil: none). It matches by hash or number, not by position.
func (reverts Reverts) Names(hashes []string, pull *int) bool {
	return pull != nil && slices.Contains(reverts.Pulls, *pull) || slices.ContainsFunc(reverts.Commits, func(prefix string) bool {
		return slices.ContainsFunc(hashes, func(hash string) bool { return strings.HasPrefix(hash, prefix) })
	})
}

var pullNumber = regexp.MustCompile(`\(#([0-9]+)\)\s*$`)

// PullOf is the pull request a landed commit's subject ends with, `(#N)`, or nil.
func PullOf(subject string) *int {
	match := pullNumber.FindStringSubmatch(subject)
	if match == nil {
		return nil
	}
	number, err := strconv.Atoi(match[1])
	if err != nil {
		return nil
	}
	return &number
}

// RevertLines are a message's lines that say what it reverts (Reverted's), trimmed, in order; the
// revert of a merge keeps the line git continues it with (`This reverts commit H, reversing` /
// `changes made to P.`).
func RevertLines(message string) []string {
	var found []string
	previous := ""
	for _, text := range strings.Split(strings.ReplaceAll(message, "\r", ""), "\n") {
		if revertsCommit.MatchString(text) || revertsPull.MatchString(text) || ContinuesRevert(previous, text) {
			found = append(found, strings.TrimSpace(text))
		}
		previous = text
	}
	return found
}

// ContinuesRevert says whether line is the second line of a merge's revert, `changes made to P.`,
// right after previous, `This reverts commit H, reversing`.
func ContinuesRevert(previous, line string) bool {
	return revertsCommit.MatchString(previous) && strings.HasSuffix(strings.TrimSpace(previous), ", reversing") &&
		strings.HasPrefix(strings.TrimSpace(line), "changes made to ")
}

// BatchMembers are a message's `Batch-member: BRANCH@SHA` lines (at the first column), trimmed, in
// order and once each.
func BatchMembers(message string) []string {
	var found []string
	for _, text := range strings.Split(strings.ReplaceAll(message, "\r", ""), "\n") {
		if !strings.HasPrefix(text, batchMemberPrefix) {
			continue
		}
		if text = strings.TrimSpace(text); !slices.Contains(found, text) {
			found = append(found, text)
		}
	}
	return found
}

// fullCommit is a whole commit name: SHA-1 or SHA-256.
var fullCommit = regexp.MustCompile(`^[0-9a-f]{40}(?:[0-9a-f]{24})?$`)

// BatchMember splits a `Batch-member: BRANCH@SHA` line (as BatchMembers gives it) into the slice's
// branch and the whole commit name of its tip; false for a line of another shape. A branch name
// may hold `@` (not `@{`): the commit follows the last one.
func BatchMember(line string) (branch, tip string, ok bool) {
	value, found := strings.CutPrefix(strings.TrimSpace(line), batchMemberPrefix)
	split := strings.LastIndex(value, "@")
	if !found || split <= 0 || !fullCommit.MatchString(value[split+1:]) {
		return "", "", false
	}
	return value[:split], value[split+1:], true
}

// Union is what the lines of several messages (a branch's commits) add up to.
type Union struct {
	// Card is one `Card:` line naming every card any message's Card line names, in the order first
	// named, each `ID (closes)` when any message closes it; without a card, the last `Card: none (…)`
	// line; "" without either.
	Card         string
	BatchMembers []string // every `Batch-member:` line, once each
	Reverts      []string // every line that says what a message reverts (RevertLines)
}

// UnionOf is the union of the messages' lines. With the zero Rules (a project with no `cards`
// section) an item is kept as written, a full stop and backquotes aside; else a card is its ID,
// written as such whether a message gives the ID or its file's path, and an item that names no
// card of the project is left out.
func (rules Rules) UnionOf(messages []string) Union {
	var union Union
	var items []string
	closes := map[string]bool{}
	none := ""
	for _, message := range messages {
		for _, line := range Lines(message) {
			value := strings.TrimSpace(strings.TrimPrefix(line.Text, "Card: "))
			if strings.HasPrefix(value, "none") && !closing.MatchString(value) {
				none = strings.TrimSpace(line.Text)
				continue
			}
			for _, item := range strings.Split(value, ",") {
				item = strings.TrimSpace(item)
				closed := false
				if match := closing.FindStringSubmatch(item); match != nil {
					item, closed = match[1], true
				}
				if item = rules.key(item); item == "" {
					continue
				}
				if !slices.Contains(items, item) {
					items = append(items, item)
				}
				closes[item] = closes[item] || closed
			}
		}
		for _, member := range BatchMembers(message) {
			if !slices.Contains(union.BatchMembers, member) {
				union.BatchMembers = append(union.BatchMembers, member)
			}
		}
		union.Reverts = append(union.Reverts, RevertLines(message)...)
	}
	if len(items) == 0 {
		union.Card = none
		return union
	}
	written := make([]string, 0, len(items))
	for _, item := range items {
		if closes[item] {
			item += " (closes)"
		}
		written = append(written, item)
	}
	union.Card = "Card: " + strings.Join(written, ", ")
	return union
}

// key is how UnionOf tells one item from another: the card's ID, or with the zero Rules the item
// as written, a full stop and backquotes aside ("" for an item that names nothing).
func (rules Rules) key(item string) string {
	if rules.ID != nil {
		return rules.item(item)
	}
	item = strings.TrimSpace(strings.TrimSuffix(item, "."))
	if len(item) >= 2 && strings.HasPrefix(item, "`") && strings.HasSuffix(item, "`") {
		item = strings.TrimSpace(item[1 : len(item)-1])
	}
	if strings.HasPrefix(item, "none") {
		return ""
	}
	return item
}

// Commit is one commit of a change: its hash and whole message. Subject is git's (`%s`, a wrapped
// one joined), for who judges a landing by it; "" where it is not read.
type Commit struct {
	Hash    string
	Subject string
	Message string
}

// Missing is rule card-line-incomplete on a description: one finding for each card a commit's
// Card line names that no Card line of the description names, each card a commit closes that the
// description names but does not write `(closes)`, and each `Batch-member:` line a commit carries
// that the description lacks, in the commits' order, each once; Finding.Text says which commit
// brought it. Items that do not parse give nothing here (Check reports them).
func (rules Rules) Missing(description string, commits []Commit) []Finding {
	named, closed := map[string]bool{}, map[string]bool{}
	for _, line := range Lines(description) {
		read, _ := rules.Parse(line)
		for _, id := range read.IDs {
			named[id] = true
		}
		for _, id := range read.Closes {
			closed[id] = true
		}
	}
	members := BatchMembers(description)
	var found []Finding
	reported := map[string]bool{}
	add := func(key, id, text string) {
		if !reported[key] {
			reported[key] = true
			found = append(found, Finding{Rule: Incomplete, ID: id, Text: text})
		}
	}
	for _, commit := range commits {
		for _, line := range Lines(commit.Message) {
			read, _ := rules.Parse(line)
			for _, id := range read.IDs {
				if !named[id] {
					add("card "+id, id, fmt.Sprintf("%s, named by commit %s", id, shortHash(commit.Hash)))
				}
			}
			for _, id := range read.Closes {
				if named[id] && !closed[id] {
					add("closes "+id, id, fmt.Sprintf("%s (closes), so written by commit %s", id, shortHash(commit.Hash)))
				}
			}
		}
		for _, member := range BatchMembers(commit.Message) {
			if !slices.Contains(members, member) {
				add(member, "", fmt.Sprintf("%q, carried by commit %s", member, shortHash(commit.Hash)))
			}
		}
	}
	return found
}

// Unlanded is a commit with only the lines that none of landed gives: each card, `(closes)` and
// `Batch-member:` line that a commit of landed carries is taken out of its message. A commit of landed
// that another of them reverts gives nothing, and neither does one that reverts something itself: its
// lines are those of what it undoes. A card written `(closes)` stays while they only name it.
func (rules Rules) Unlanded(commit Commit, landed []Commit) Commit {
	var undone Reverts
	for _, each := range landed {
		commits, pulls := Reverted(each.Message)
		undone.Commits, undone.Pulls = append(undone.Commits, commits...), append(undone.Pulls, pulls...)
	}
	named, closed, members := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, each := range landed {
		if len(RevertLines(each.Message)) > 0 || undone.Names([]string{each.Hash}, PullOf(each.Subject)) {
			continue
		}
		for _, line := range Lines(each.Message) {
			read, _ := rules.Parse(line)
			for _, id := range read.IDs {
				named[id] = true
			}
			for _, id := range read.Closes {
				closed[id] = true
			}
		}
		for _, member := range BatchMembers(each.Message) {
			members[member] = true
		}
	}
	var left []string
	for _, line := range Lines(commit.Message) {
		read, _ := rules.Parse(line)
		for _, id := range read.IDs {
			switch closes := slices.Contains(read.Closes, id); {
			case closes && !closed[id]:
				left = append(left, "Card: "+id+" (closes)")
			case !closes && !named[id]:
				left = append(left, "Card: "+id)
			}
		}
	}
	for _, member := range BatchMembers(commit.Message) {
		if !members[member] {
			left = append(left, member)
		}
	}
	return Commit{Hash: commit.Hash, Message: strings.Join(left, "\n")}
}

// shortHash is a commit's hash as a reader sees it.
func shortHash(hash string) string {
	if len(hash) > 10 {
		return hash[:10]
	}
	return hash
}

// item is the ID one comma-separated item names, or "" when it is not a card of this project.
func (rules Rules) item(candidate string) string {
	if strings.HasSuffix(candidate, ".") {
		candidate = strings.TrimRightFunc(candidate[:len(candidate)-1], unicode.IsSpace)
	}
	if len(candidate) >= 2 && strings.HasPrefix(candidate, "`") && strings.HasSuffix(candidate, "`") {
		candidate = strings.TrimSpace(candidate[1 : len(candidate)-1])
	}
	if rules.ID.MatchString(candidate) {
		return candidate
	}
	if !strings.Contains(candidate, "/") && !strings.HasSuffix(candidate, ".md") {
		return ""
	}
	folder, name := path.Split(candidate)
	folder = strings.Trim(folder, "/")
	folder = strings.TrimPrefix(folder, "./")
	if folder != rules.Dir {
		return ""
	}
	return rules.IDOfFile(name)
}

// Check judges a message: at least one `Card:` line, each read strictly, every ID with a card
// file among known, and `none` alone. The findings are in the order of the lines.
func (rules Rules) Check(message string, known map[string]bool) []Finding {
	lines := Lines(message)
	if len(lines) == 0 {
		return []Finding{{Rule: NoLine}}
	}
	var out []Finding
	var named []string
	nones := 0
	for _, line := range lines {
		read, problems := rules.Parse(line)
		out = append(out, problems...)
		if read.IsNone {
			nones++
		}
		for _, id := range read.IDs {
			if !slices.Contains(named, id) {
				named = append(named, id)
				if !known[id] {
					out = append(out, Finding{Rule: Unknown, Line: line.Number, ID: id, Text: line.Text})
				}
			}
		}
	}
	if nones > 0 && len(named) > 0 {
		out = append(out, Finding{Rule: NoReason, Text: "`Card: none (…)` stands alone: this message also names " + strings.Join(named, ", ")})
	}
	return out
}

// Anywhere are the IDs of this project written anywhere in text (a line from before adoption, a
// subject), in order and once each: an ID not glued to a letter, digit or dash before it, nor to
// a letter or digit after it.
func (rules Rules) Anywhere(text string) []string {
	var found []string
	// A space before the text stands for its start; each later search starts at the last character
	// of the previous ID, which then stands for what is before the next.
	rest := " " + text
	for {
		match := rules.anywhere.FindStringSubmatchIndex(rest)
		if match == nil {
			return found
		}
		id := rest[match[2]:match[3]]
		if id == "" {
			rest = rest[match[3]:]
			continue
		}
		if !slices.Contains(found, id) {
			found = append(found, id)
		}
		rest = rest[match[3]-1:]
	}
}
