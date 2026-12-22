// Package stage is the board of a project's cards (docs/design/implementation.md, section 4.6): each
// card as `cards.branch` has it, with the branches bound to it, who holds it, the batches that take
// it in and what landed for it. It reads git and the clone's bindings only, fetches nothing and
// writes nothing in the repository. `jst stage show`, `jst cards next`, `jst cards show` and the stage rows of
// `jst status` print it.
package stage

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/zima-oss/jackstay/internal/cardbinding"
	"github.com/zima-oss/jackstay/internal/cards"
	"github.com/zima-oss/jackstay/internal/config"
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
	// State is the file's `state` ("" when it has none).
	State string `json:"state"`
	Stage string `json:"stage"`
	// DependsOn are the cards of `depends_on`; Unreadable are its items that are no text, as JSON.
	// They name no card, so a card with one is never ready.
	DependsOn  []string `json:"depends_on"`
	Unreadable []string `json:"depends_on_unreadable,omitempty"`
	// BlockedOn is the file's `blocked_on`, whatever its shape (nil: none).
	BlockedOn any `json:"blocked_on,omitempty"`
	// File is the card file's path.
	File string `json:"file"`
	// Branches are the branches bound to the card; HeldBy those of them checked out in a worktree.
	Branches []string `json:"bound_branches"`
	HeldBy   []Holder `json:"held_by"`
	// Batches are the batch branches here with a member commit whose Card lines name the card.
	Batches []string `json:"batches"`
	// Landings counts what landed for the card on cards.branch; ClosedBy is the commit of a closing
	// landing no revert cancelled ("" when there is none).
	Landings int    `json:"landings"`
	ClosedBy string `json:"closed_by,omitempty"`
}

// Closed says the card is finished: its state is `done` or `verified`, or a closing landing of it
// is on cards.branch.
func (card Card) Closed() bool { return cards.Closed(card.State) || card.ClosedBy != "" }

// Open says the card is still to do: not closed and not dropped.
func (card Card) Open() bool { return !card.Closed() && card.State != "dropped" }

// Blocked says an open card waits: its state is `blocked`, or it says on what (`blocked_on`).
func (card Card) Blocked() bool {
	return card.Open() && (card.State == "blocked" || card.BlockedOn != nil)
}

// Board is every card file of cards.branch, by ID, as the commit Commit of Ref has it (Ref is
// cards.branch as `jst cards` resolves it).
type Board struct {
	Ref    string
	Commit string
	Cards  []Card
}

// Card is the card id on the board.
func (board Board) Card(id string) (Card, bool) {
	index, found := slices.BinarySearchFunc(board.Cards, id, func(card Card, id string) int { return strings.Compare(card.ID, id) })
	if !found {
		return Card{}, false
	}
	return board.Cards[index], true
}

// Stage are the cards whose file says `"stage": name`, by ID.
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

// Ready says the card's state is `ready`, no landing closed it, it has no `blocked_on` and every card
// of its `depends_on` is closed (one without a card file, or an item that is no text, is not). Who holds it is not judged.
func (board Board) Ready(card Card) bool {
	if card.State != "ready" || !card.Open() || card.BlockedOn != nil || len(card.Unreadable) > 0 {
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

// facts are what is known of the cards beside their files, by card: the branches bound to it, its
// holders, its batches and what landed for it.
type facts struct {
	branches map[string][]string
	held     map[string][]Holder
	batches  map[string][]string
	landings map[string][]landed.Entry
}

// readFacts reads the facts of the cards of the repository git asks; what landed, and what of a
// batch has not, is judged at policy's commit.
func readFacts(ctx context.Context, git gitcli.Git, policy landed.Policy) (facts, error) {
	known := facts{branches: map[string][]string{}, held: map[string][]Holder{},
		landings: map[string][]landed.Entry{}}
	bound, err := cardbinding.Bound(ctx, git)
	if err != nil {
		return facts{}, project.Fail("%v", err)
	}
	for _, binding := range bound {
		for _, id := range binding.Cards {
			known.branches[id] = append(known.branches[id], binding.Branch)
		}
	}
	holdings, err := cardbinding.Held(ctx, git)
	if err != nil {
		return facts{}, project.Fail("%v", err)
	}
	for _, holding := range holdings {
		known.held[holding.Card] = append(known.held[holding.Card], Holder{Branch: holding.Branch, Worktree: holding.Worktree})
	}
	if known.batches, err = batchesOf(ctx, git, policy.Rules, policy.Commit); err != nil {
		return facts{}, err
	}
	entries, err := policy.Landings(ctx, git)
	if err != nil {
		return facts{}, err
	}
	for _, entry := range entries {
		if entry.Kind == "landed" {
			known.landings[entry.Card] = append(known.landings[entry.Card], entry)
		}
	}
	return known, nil
}

// card is card id with its file at path, whose front matter is matter.
func (known facts) card(id, path string, matter series.FrontMatter) Card {
	card := Card{ID: id, Title: cardbinding.Title(matter), State: text(matter, "state"), Stage: text(matter, "stage"),
		DependsOn: []string{}, BlockedOn: member(matter, "blocked_on"), File: path,
		Branches: orEmpty(known.branches[id]), HeldBy: orEmpty(known.held[id]), Batches: orEmpty(known.batches[id]),
		Landings: len(known.landings[id])}
	depends := member(matter, "depends_on")
	listed, isList := depends.([]any)
	if !isList && depends != nil {
		listed = []any{depends}
	}
	for _, item := range listed {
		if dependency, isText := item.(string); isText {
			card.DependsOn = append(card.DependsOn, dependency)
			continue
		}
		written, _ := json.Marshal(item) // read from JSON: it encodes
		card.Unreadable = append(card.Unreadable, string(written))
	}
	for _, entry := range known.landings[id] {
		if entry.Closing() {
			card.ClosedBy = entry.Hash
			if card.ClosedBy == "" && entry.HashThen != nil {
				card.ClosedBy = *entry.HashThen
			}
			break
		}
	}
	return card
}

// localOnly is git that never fetches: in a partial clone git would ask the remote for an object it
// lacks, and here its absence is an error instead.
func localOnly(git gitcli.Git) gitcli.Git {
	env := git.Env
	if env == nil {
		env = gitcli.WithoutRepository(os.Environ())
	}
	git.Env = append(slices.Clone(env), "GIT_NO_LAZY_FETCH=1")
	return git
}

// readPolicy is the card policy of the repository git asks. A shallow clone is refused: which cards
// landed is told by a history it does not have.
func readPolicy(ctx context.Context, git gitcli.Git, checkout config.Config) (landed.Policy, error) {
	policy, err := landed.ReadPolicyWithin(ctx, git, checkout)
	if err != nil {
		return landed.Policy{}, err
	}
	switch answer, err := git.Line(ctx, "rev-parse", "--is-shallow-repository"); {
	case err != nil:
		return landed.Policy{}, project.Fail("whether this clone is shallow cannot be read: %v", err)
	case answer == "true":
		return landed.Policy{}, project.Fail("this clone is shallow: its history is cut short, so what landed for a card cannot be told; " +
			"`git fetch --unshallow` completes it")
	case answer != "false":
		return landed.Policy{}, &project.Problem{Code: 5, Message: fmt.Sprintf("git rev-parse --is-shallow-repository gave %q", answer)}
	}
	return policy, nil
}

// Read is the board of the repository git asks: every card file of cards.branch as last fetched,
// with its facts. checkout is the caller's jackstay.json, loaded with `cards` and `github` needed.
// An error is a project.Problem: exit 2 for what cannot be read, 5 for git output of an unexpected
// shape.
func Read(ctx context.Context, git gitcli.Git, checkout config.Config) (Board, error) {
	git = localOnly(git)
	policy, err := readPolicy(ctx, git, checkout)
	if err != nil {
		return Board{}, err
	}
	files, err := cardFiles(ctx, git, policy)
	if err != nil {
		return Board{}, err
	}
	texts, err := contents(ctx, git, files)
	if err != nil {
		return Board{}, err
	}
	known, err := readFacts(ctx, git, policy)
	if err != nil {
		return Board{}, err
	}
	board := Board{Ref: policy.Ref, Commit: policy.Commit}
	for _, id := range sortedKeys(files) {
		matter, err := series.ReadFrontMatter(texts[files[id].object])
		if err != nil {
			return Board{}, project.Fail("%s on %s: %v", files[id].path, policy.Ref, err)
		}
		board.Cards = append(board.Cards, known.card(id, files[id].path, matter))
	}
	return board, nil
}

// fromCardsBranch is Detail.Source for a card whose file is on cards.branch.
const fromCardsBranch = "cards.branch"

// Landing is one landing of a card; Reverted says that it closed the card and a revert cancelled it.
type Landing struct {
	landed.Entry
	Reverted bool `json:"reverted"`
}

// Detail is one card with all that is known of it here.
type Detail struct {
	Card
	// Ref and Commit are where the file was read: cards.branch, or the branch Source names. What
	// landed for the card is what landed on cards.branch either way.
	Ref    string `json:"ref"`
	Commit string `json:"commit"`
	// Source is where the file was read: `cards.branch`, or `branch B` for a card whose file is only
	// on B, a branch bound to it.
	Source string `json:"source"`
	// Landings, the landings themselves, stand in place of Card's count in the JSON.
	Landings []Landing `json:"landings"`
	// FrontMatter is the file's whole front matter, its members in their order.
	FrontMatter json.RawMessage `json:"front_matter"`
}

// ReadCard is card id of the repository git asks, as Read reads the board; a card whose file is not
// on cards.branch is read from a branch bound to it, one that holds it first, then by name. An
// error is a project.Problem, exit 2 for an ID with no file on either.
func ReadCard(ctx context.Context, git gitcli.Git, checkout config.Config, id string) (Detail, error) {
	git = localOnly(git)
	policy, err := readPolicy(ctx, git, checkout)
	if err != nil {
		return Detail{}, err
	}
	if !policy.Rules.ID.MatchString(id) {
		return Detail{}, project.Fail("%s is not a card ID of this project (cards.id on %s)", id, policy.Ref)
	}
	known, err := readFacts(ctx, git, policy)
	if err != nil {
		return Detail{}, err
	}
	source, ref, commit := fromCardsBranch, policy.Ref, policy.Commit
	found, err := policy.CardFiles(git, "", []string{id})
	if err != nil {
		return Detail{}, err
	}
	branches := make([]string, 0, len(known.held[id])+len(known.branches[id]))
	for _, holder := range known.held[id] {
		branches = append(branches, holder.Branch)
	}
	slices.Sort(branches)
	for _, branch := range append(branches, known.branches[id]...) {
		if len(found) > 0 {
			break
		}
		source, ref = "branch "+branch, "refs/heads/"+branch
		if commit, err = git.Line(ctx, "rev-parse", "--verify", "--quiet", ref+"^{commit}"); err != nil {
			return Detail{}, project.Fail("branch %s cannot be read: %v", branch, err)
		}
		if found, err = policy.CardFiles(git, commit, []string{id}); err != nil {
			return Detail{}, err
		}
	}
	file, has := found[id]
	if !has {
		return Detail{}, project.Fail("%s has no card file on %s, nor on a branch bound to it", id, policy.Ref)
	}
	data, err := git.Run(ctx, "show", file.Commit+":"+file.Path)
	if err != nil {
		return Detail{}, project.Fail("%s cannot be read: %v", file.Path, err)
	}
	matter, err := series.ReadFrontMatter(string(data))
	if err != nil {
		return Detail{}, project.Fail("%s (%s): %v", file.Path, source, err)
	}
	detail := Detail{Card: known.card(id, file.Path, matter), Ref: ref, Commit: commit, Source: source,
		Landings: []Landing{}, FrontMatter: object(matter)}
	for _, entry := range known.landings[id] {
		detail.Landings = append(detail.Landings, Landing{Entry: entry, Reverted: entry.Closes && !entry.Closing()})
	}
	return detail, nil
}

// object is a front matter as one JSON object.
func object(matter series.FrontMatter) json.RawMessage {
	text := bytes.NewBufferString("{")
	for index, one := range matter.Members {
		if index > 0 {
			text.WriteByte(',')
		}
		name, _ := json.Marshal(one.Name) // a string always encodes
		text.Write(name)
		text.WriteByte(':')
		text.Write(one.Value)
	}
	text.WriteByte('}')
	return text.Bytes()
}

// orEmpty is items, an empty list for none: the JSON has a list either way.
func orEmpty[Item any](items []Item) []Item {
	if items == nil {
		return []Item{}
	}
	return items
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

// cardFiles are the card files of policy's commit, by ID (the first path where an ID has more than
// one file).
func cardFiles(ctx context.Context, git gitcli.Git, policy landed.Policy) (map[string]blob, error) {
	args := []string{"ls-tree", "-z", "--full-tree", policy.Commit, "--"}
	if policy.Rules.Dir != "." {
		args = append(args, policy.Rules.Dir+"/")
	}
	out, err := git.Run(ctx, args...)
	if err != nil {
		return nil, project.Fail("the card files of %s cannot be listed: %v", policy.Ref, err)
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
	for id, named := range policy.Rules.Files(paths) {
		found[id] = blob{path: named[0], object: objects[named[0]]}
	}
	return found, nil
}

// contents are the texts of the card files, by object name, read by one `git cat-file --batch`.
func contents(ctx context.Context, git gitcli.Git, files map[string]blob) (map[string]string, error) {
	var input bytes.Buffer
	var objects []string
	paths := map[string]string{}
	for _, id := range sortedKeys(files) {
		object := files[id].object
		if !slices.Contains(objects, object) {
			objects = append(objects, object)
			paths[object] = files[id].path
			input.WriteString(object + "\n")
		}
	}
	found := map[string]string{}
	if len(objects) == 0 {
		return found, nil
	}
	out, err := git.RunInput(ctx, input.Bytes(), "cat-file", "--batch")
	if err != nil {
		return nil, project.Fail("the card files cannot be read: %v", err)
	}
	for _, object := range objects {
		header, rest, cut := bytes.Cut(out, []byte("\n"))
		parts := strings.Fields(string(header))
		if cut && len(parts) == 2 && parts[0] == object && parts[1] == "missing" {
			return nil, project.Fail("%s cannot be read: its content is not in this clone (a partial clone?), and nothing is fetched here", paths[object])
		}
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
		// show-ref answers 1 for a name no branch can have too: the subject may be any commit's.
		_, err := git.Run(ctx, "show-ref", "--verify", "--quiet", "refs/heads/"+name)
		var exitErr *gitcli.ExitError
		switch {
		case err == nil:
			names = append(names, name)
		case !errors.As(err, &exitErr) || exitErr.Code != 1:
			return nil, project.Fail("whether batch %s has a branch cannot be read: %v", name, err)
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
