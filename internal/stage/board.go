// Package stage is the board of a project's cards (docs/design/implementation.md, section 4.6): each
// card as `cards.branch` has it, overlaid by the copy a bound branch that has not landed carries,
// with who holds it, the batches that take it in and what landed for it. It reads files and git
// only, and writes nothing. `jst stage show` and the stage rows of `jst status` print it.
package stage

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/zima-oss/jackstay/internal/cardbinding"
	"github.com/zima-oss/jackstay/internal/cards"
	"github.com/zima-oss/jackstay/internal/gitcli"
	"github.com/zima-oss/jackstay/internal/landed"
	"github.com/zima-oss/jackstay/internal/project"
	"github.com/zima-oss/jackstay/internal/series"
)

// Holder is a branch checked out in a worktree of this clone that holds a card.
type Holder struct {
	Branch   string `json:"branch"`
	Worktree string `json:"worktree"`
}

// Card is one card on the board.
type Card struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// State is the `state` of the copy shown ("" when it has none).
	State     string         `json:"state"`
	Stage     string         `json:"stage,omitempty"`
	DependsOn []string       `json:"depends_on,omitempty"`
	BlockedOn map[string]any `json:"blocked_on,omitempty"`
	// File is the card file's path in the copy shown; From says where that copy was read:
	// `cards.branch`, or the bound branch whose copy overlays it.
	File string `json:"file"`
	From string `json:"from"`
	// Branches are the branches bound to the card; HeldBy those of them checked out in a worktree.
	Branches []string `json:"branches,omitempty"`
	HeldBy   []Holder `json:"held_by,omitempty"`
	// Batches are the batch branches here whose member commits name the card or a branch bound to it.
	Batches []string `json:"batches,omitempty"`
	// Landings counts what landed for the card on cards.branch; ClosedBy is the commit of a closing
	// landing no revert cancelled ("" when there is none).
	Landings int    `json:"landings"`
	ClosedBy string `json:"closed_by,omitempty"`
	// Matter is the whole front matter of the copy shown.
	Matter series.FrontMatter `json:"-"`
}

// Closed says the card is finished: its state is `done` or `verified`, or a closing landing of it
// is on cards.branch.
func (card Card) Closed() bool { return cards.Closed(card.State) || card.ClosedBy != "" }

// Open says the card is still to do: not closed and not dropped.
func (card Card) Open() bool { return !card.Closed() && card.State != "dropped" }

// Blocked says the card waits: its state is `blocked`, or it says on what (`blocked_on`).
func (card Card) Blocked() bool {
	return !card.Closed() && (card.State == "blocked" || card.BlockedOn != nil)
}

// Board is every card of the project, read from Ref (cards.branch as `jst cards` resolves it),
// by ID.
type Board struct {
	Ref   string
	Cards []Card
}

// Card is the card id on the board.
func (board Board) Card(id string) (Card, bool) {
	index, found := slices.BinarySearchFunc(board.Cards, id, func(card Card, id string) int { return strings.Compare(card.ID, id) })
	if !found {
		return Card{}, false
	}
	return board.Cards[index], true
}

// Stage are the cards whose copy shown says `"stage": name`, by ID.
func (board Board) Stage(name string) []Card {
	var found []Card
	for _, card := range board.Cards {
		if card.Stage == name {
			found = append(found, card)
		}
	}
	return found
}

// Stages are the names the cards' `stage` fields give, sorted.
func (board Board) Stages() []string {
	var found []string
	for _, card := range board.Cards {
		if card.Stage != "" && !slices.Contains(found, card.Stage) {
			found = append(found, card.Stage)
		}
	}
	slices.Sort(found)
	return found
}

// Ready says the card can be started: state `ready`, no `blocked_on`, not held, and every card of
// its `depends_on` closed (one without a card file is not).
func (board Board) Ready(card Card) bool {
	if card.State != "ready" || card.BlockedOn != nil || len(card.HeldBy) > 0 {
		return false
	}
	for _, id := range card.DependsOn {
		if other, found := board.Card(id); !found || !other.Closed() {
			return false
		}
	}
	return true
}

// Next are the chosen cards that are Ready, by wave and then ID; an error when their `depends_on`
// go round in a cycle (a CycleError).
func (board Board) Next(chosen []Card) ([]Card, error) {
	waves, err := Waves(chosen)
	if err != nil {
		return nil, err
	}
	var found []Card
	for _, card := range chosen {
		if board.Ready(card) {
			found = append(found, card)
		}
	}
	slices.SortFunc(found, func(one, other Card) int {
		return cmp.Or(cmp.Compare(waves[one.ID], waves[other.ID]), strings.Compare(one.ID, other.ID))
	})
	return found, nil
}

// CycleError is cards whose `depends_on` go round in a cycle.
type CycleError struct {
	Cards []string
}

func (cycle *CycleError) Error() string {
	return "`depends_on` goes round in a cycle: " + strings.Join(cycle.Cards, ", ")
}

// Waves are the chosen cards' waves, by ID: 1 for a card that depends on no chosen card, else one
// more than the highest wave of the chosen cards it depends on (the longest path over
// `depends_on`). Cards that are not chosen are left out of the paths. A cycle is a CycleError
// naming its cards.
func Waves(chosen []Card) (map[string]int, error) {
	byID := map[string]Card{}
	for _, card := range chosen {
		byID[card.ID] = card
	}
	waves := map[string]int{}
	visiting := map[string]bool{}
	var trail []string
	var visit func(id string) error
	visit = func(id string) error {
		if waves[id] > 0 {
			return nil
		}
		if visiting[id] {
			start := slices.Index(trail, id)
			cycle := slices.Clone(trail[start:])
			slices.Sort(cycle)
			return &CycleError{Cards: cycle}
		}
		visiting[id] = true
		trail = append(trail, id)
		wave := 1
		for _, dependency := range byID[id].DependsOn {
			if _, chosen := byID[dependency]; !chosen {
				continue
			}
			if err := visit(dependency); err != nil {
				return err
			}
			wave = max(wave, waves[dependency]+1)
		}
		trail = trail[:len(trail)-1]
		visiting[id] = false
		waves[id] = wave
		return nil
	}
	ids := make([]string, 0, len(byID))
	for id := range byID {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		if err := visit(id); err != nil {
			return nil, err
		}
	}
	return waves, nil
}

// fromCardsBranch is Card.From for the copy cards.branch has.
const fromCardsBranch = "cards.branch"

// Read is the board of the checkout at root, by its `cards` section: the card files of
// cards.branch, each overlaid by a bound branch's copy (overlay), and a card file only on a bound
// branch too; who holds each card (cardbinding.Held); the batches here; what landed for each card
// (landed.Landings). An error is a project.Problem: exit 2 for what cannot be read, 5 for git
// output of an unexpected shape.
func Read(ctx context.Context, root string, section landed.Section) (Board, error) {
	git := gitcli.Git{Dir: root}
	ref, err := landed.ResolveBranch(root, section.Branch)
	if err != nil {
		return Board{}, err
	}
	reader := treeReader{ctx: ctx, git: git, rules: section.Rules}
	onBranch, err := reader.files(ref)
	if err != nil {
		return Board{}, err
	}
	bound, err := bindings(ctx, git)
	if err != nil {
		return Board{}, err
	}
	holdings, err := cardbinding.Held(ctx, git)
	if err != nil {
		return Board{}, project.Fail("%v", err)
	}
	held := map[string][]Holder{}
	for _, holding := range holdings {
		held[holding.Card] = append(held[holding.Card], Holder{Branch: holding.Branch, Worktree: holding.Worktree})
	}
	chosen := map[string]copyOf{}
	for id, blob := range onBranch {
		chosen[id] = copyOf{blob: blob, from: fromCardsBranch}
	}
	branchesOf := map[string][]string{}
	for _, branch := range sortedKeys(bound) {
		for _, id := range bound[branch] {
			branchesOf[id] = append(branchesOf[id], branch)
		}
	}
	for _, id := range sortedKeys(branchesOf) {
		// The copy of a branch that holds the card first, then by the branch's name.
		branches := slices.Clone(branchesOf[id])
		slices.SortStableFunc(branches, func(one, other string) int {
			return -cmp.Compare(holds(held[id], one), holds(held[id], other))
		})
		for _, branch := range branches {
			blob, overlays, err := reader.overlay(ref, branch, id, onBranch[id])
			if err != nil {
				return Board{}, err
			}
			if overlays {
				chosen[id] = copyOf{blob: blob, from: branch}
				break
			}
		}
	}
	texts, err := reader.contents(chosen)
	if err != nil {
		return Board{}, err
	}
	batches, err := batchesOf(ctx, git, section.Rules, ref)
	if err != nil {
		return Board{}, err
	}
	entries, err := landed.Landings(root, section, ref)
	if err != nil {
		return Board{}, err
	}
	board := Board{Ref: ref}
	for _, id := range sortedKeys(chosen) {
		one := chosen[id]
		matter, err := series.ReadFrontMatter(texts[one.blob.object])
		if err != nil {
			return Board{}, project.Fail("%s (from %s): %v", one.blob.path, one.from, err)
		}
		card := Card{ID: id, Title: cardbinding.Title(matter), File: one.blob.path, From: one.from, Matter: matter,
			Branches: branchesOf[id], HeldBy: held[id], Batches: batches[id]}
		card.State = text(matter, "state")
		card.Stage = text(matter, "stage")
		if listed, isList := member(matter, "depends_on").([]any); isList {
			for _, item := range listed {
				if dependency, isText := item.(string); isText {
					card.DependsOn = append(card.DependsOn, dependency)
				}
			}
		}
		card.BlockedOn, _ = member(matter, "blocked_on").(map[string]any)
		for _, entry := range entries {
			if entry.Card != id || entry.Kind != "landed" {
				continue
			}
			card.Landings++
			if entry.Closing() && card.ClosedBy == "" {
				card.ClosedBy = entry.Hash
				if card.ClosedBy == "" && entry.HashThen != nil {
					card.ClosedBy = *entry.HashThen
				}
			}
		}
		board.Cards = append(board.Cards, card)
	}
	return board, nil
}

// holds is 1 when one of holders is branch.
func holds(holders []Holder, branch string) int {
	if slices.ContainsFunc(holders, func(holder Holder) bool { return holder.Branch == branch }) {
		return 1
	}
	return 0
}

func member(matter series.FrontMatter, name string) any {
	value, _ := matter.Get(name)
	return value
}

func text(matter series.FrontMatter, name string) string {
	value, _ := member(matter, name).(string)
	return value
}

func sortedKeys[Value any](members map[string]Value) []string {
	keys := make([]string, 0, len(members))
	for key := range members {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

// blob is a card file in a tree: its path and object name.
type blob struct {
	path, object string
}

// copyOf is the copy of a card the board shows and where it was read.
type copyOf struct {
	blob blob
	from string
}

// treeReader reads card files out of git's trees.
type treeReader struct {
	ctx   context.Context
	git   gitcli.Git
	rules cards.Rules
}

// files are the card files of revision's cards folder, by ID (the first path where an ID has more
// than one file).
func (reader treeReader) files(revision string) (map[string]blob, error) {
	folder := reader.rules.Dir
	args := []string{"ls-tree", "-z", "--full-tree", revision, "--"}
	if folder != "." {
		args = append(args, folder+"/")
	}
	out, err := reader.git.Run(reader.ctx, args...)
	if err != nil {
		return nil, project.Fail("the card files of %s cannot be listed: %v", revision, err)
	}
	objects := map[string]string{}
	var paths []string
	for _, record := range strings.Split(string(out), "\x00") {
		if record == "" {
			continue
		}
		fields, name, found := strings.Cut(record, "\t")
		parts := strings.Fields(fields)
		if !found || len(parts) != 3 {
			return nil, &project.Problem{Code: 5, Message: fmt.Sprintf("git ls-tree gave a record of another shape: %q", record)}
		}
		if parts[1] == "blob" {
			objects[name] = parts[2]
			paths = append(paths, name)
		}
	}
	found := map[string]blob{}
	for id, named := range reader.rules.Files(paths) {
		slices.Sort(named)
		found[id] = blob{path: named[0], object: objects[named[0]]}
	}
	return found, nil
}

// overlay says whether branch's copy of card id overlays onBranch, cards.branch's copy (zero when
// it has none), and gives that copy: when branch has a copy that differs from cards.branch's, and
// cards.branch's copy is the one at their merge base (cards.branch has not changed it since). A
// card file only on the branch is shown so. A branch merged into ref is its own merge base: its
// copy is the base's, so cards.branch's stands. When both changed the file (a squash landing, then
// a later edit on cards.branch), cards.branch's copy stands.
func (reader treeReader) overlay(ref, branch, id string, onBranch blob) (blob, bool, error) {
	tip := "refs/heads/" + branch
	theirs, err := reader.files(tip)
	if err != nil {
		return blob{}, false, err
	}
	copied, has := theirs[id]
	if !has || copied.object == onBranch.object {
		return blob{}, false, nil
	}
	base := blob{}
	if out, err := reader.git.Run(reader.ctx, "merge-base", tip, ref); err == nil {
		atBase, err := reader.files(strings.TrimSpace(string(out)))
		if err != nil {
			return blob{}, false, err
		}
		base = atBase[id]
	}
	if onBranch.object != base.object {
		return blob{}, false, nil
	}
	return copied, true, nil
}

// contents are the texts of the chosen copies, by object name, read by one `git cat-file --batch`.
func (reader treeReader) contents(chosen map[string]copyOf) (map[string]string, error) {
	var input bytes.Buffer
	var objects []string
	for _, id := range sortedKeys(chosen) {
		object := chosen[id].blob.object
		if !slices.Contains(objects, object) {
			objects = append(objects, object)
			input.WriteString(object + "\n")
		}
	}
	found := map[string]string{}
	if len(objects) == 0 {
		return found, nil
	}
	out, err := reader.git.RunInput(reader.ctx, input.Bytes(), "cat-file", "--batch")
	if err != nil {
		return nil, project.Fail("the card files cannot be read: %v", err)
	}
	for _, object := range objects {
		header, rest, cut := bytes.Cut(out, []byte("\n"))
		parts := strings.Fields(string(header))
		if !cut || len(parts) != 3 || parts[0] != object {
			return nil, &project.Problem{Code: 5, Message: fmt.Sprintf("git cat-file gave a header of another shape: %q", header)}
		}
		size, err := strconv.Atoi(parts[2])
		if err != nil || size < 0 || len(rest) < size+1 {
			return nil, &project.Problem{Code: 5, Message: fmt.Sprintf("git cat-file gave a header of another shape: %q", header)}
		}
		found[object] = string(rest[:size])
		out = rest[size+1:]
	}
	return found, nil
}

// bindings are the cards each local branch is bound to (cardbinding.Cards), by branch: every
// branch that has a binding and exists.
func bindings(ctx context.Context, git gitcli.Git) (map[string][]string, error) {
	out, err := git.Run(ctx, "config", "-z", "--get-regexp", `^branch\..*\.`+strings.ToLower(cardbinding.Key)+`$`)
	var exitErr *gitcli.ExitError
	if errors.As(err, &exitErr) && exitErr.Code == 1 {
		return map[string][]string{}, nil // no branch is bound
	}
	if err != nil {
		return nil, project.Fail("the bindings of the branches cannot be read: %v", err)
	}
	found := map[string][]string{}
	for _, record := range strings.Split(string(out), "\x00") {
		key, _, _ := strings.Cut(record, "\n")
		branch, isBranch := strings.CutPrefix(key, "branch.")
		branch, isBinding := strings.CutSuffix(branch, "."+strings.ToLower(cardbinding.Key))
		if !isBranch || !isBinding || found[branch] != nil {
			continue
		}
		if _, err := git.Run(ctx, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch+"^{commit}"); err != nil {
			continue // a binding left behind by a branch that is gone
		}
		ids, err := cardbinding.Cards(ctx, git, branch)
		if err != nil {
			return nil, project.Fail("%v", err)
		}
		found[branch] = ids
	}
	return found, nil
}

// batchesOf are, by card, the batch branches here (a local branch NAME one of whose commits past
// ref has the subject `Batch: NAME`) with a member commit (one that carries a `Batch-member:`
// line) whose Card lines name the card: `jst batch add` writes the slice's bound cards there.
func batchesOf(ctx context.Context, git gitcli.Git, rules cards.Rules, ref string) (map[string][]string, error) {
	pending, err := commitsOf(ctx, git, "--branches", "--not", ref)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, commit := range pending {
		subject, _, _ := strings.Cut(commit.Message, "\n")
		name, marked := strings.CutPrefix(strings.TrimSpace(subject), cards.BatchMarker)
		if !marked || slices.Contains(names, name) {
			continue
		}
		if _, err := git.Run(ctx, "rev-parse", "--verify", "--quiet", "refs/heads/"+name+"^{commit}"); err == nil {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	found := map[string][]string{}
	add := func(id, name string) {
		if !slices.Contains(found[id], name) {
			found[id] = append(found[id], name)
		}
	}
	for _, name := range names {
		commits, err := commitsOf(ctx, git, "refs/heads/"+name, "--not", ref)
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(commits, func(commit cards.Commit) bool {
			subject, _, _ := strings.Cut(commit.Message, "\n")
			return strings.TrimSpace(subject) == cards.BatchMarker+name
		}) {
			continue
		}
		for _, commit := range commits {
			if len(cards.BatchMembers(commit.Message)) == 0 {
				continue
			}
			for _, line := range cards.Lines(commit.Message) {
				read, _ := rules.Parse(line)
				for _, id := range read.IDs {
					add(id, name)
				}
			}
		}
	}
	return found, nil
}

// commitsOf are the commits `git log` lists for the revisions, with whole messages.
func commitsOf(ctx context.Context, git gitcli.Git, revisions ...string) ([]cards.Commit, error) {
	out, err := git.Run(ctx, append([]string{"log", "--format=%H%x1f%B%x1e"}, append(revisions, "--")...)...)
	if err != nil {
		return nil, project.Fail("git log %s failed: %v", strings.Join(revisions, " "), err)
	}
	var found []cards.Commit
	for _, record := range strings.Split(string(out), "\x1e") {
		if record = strings.TrimLeft(record, "\n"); record == "" {
			continue
		}
		hash, message, cut := strings.Cut(record, "\x1f")
		if !cut {
			return nil, &project.Problem{Code: 5, Message: fmt.Sprintf("git log gave a record of another shape: %q", record)}
		}
		found = append(found, cards.Commit{Hash: hash, Message: message})
	}
	return found, nil
}
