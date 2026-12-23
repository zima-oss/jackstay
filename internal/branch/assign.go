package branch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/zima-oss/jackstay/internal/cardbinding"
	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/flock"
	"github.com/zima-oss/jackstay/internal/gitcli"
	"github.com/zima-oss/jackstay/internal/landed"
	"github.com/zima-oss/jackstay/internal/project"
)

const (
	assignUsage   = "usage: jst cards assign ID... [--branch NAME] [--exclusive | --shared] [--json]"
	unassignUsage = "usage: jst cards unassign [ID...] [--branch NAME] [--json]"
)

// How long a command waits for its locks, all of them together. A start may wait for another whose
// checkout or `post-checkout` hook takes long; an assign answers within an MCP call.
const (
	startLockTime = gitTimeout
	bindLockTime  = 30 * time.Second
)

// exitHeld is a card another branch holds, refused; exitBusy a lock not free in time.
const (
	exitHeld = 3
	exitBusy = 4
)

// errorCodes are the exit statuses as the `code` of the JSON error object.
var errorCodes = map[int]string{1: "failed", 2: "invalid", exitHeld: "held", exitBusy: "busy", 5: "unexpected"}

// errBothModes is a call that says both what a held card means.
var errBothModes = errors.New("--exclusive or --shared, not both")

// bindRequest is what `jst cards assign` or `jst cards unassign` was asked.
type bindRequest struct {
	ids []string
	// branch is --branch's; "" for the checked-out one.
	branch            string
	exclusive, shared bool
}

// bindResult is how a binding stands after the command, or who holds the cards when it was refused.
type bindResult struct {
	branch string
	// cards are all the branch is bound to now, and removed those unassign took out.
	cards, removed []string
	held           []cardbinding.Holding
	// unreadable are the binding files that may hide a holder.
	unreadable []string
	// notes are what else to say: on stdout, or on stderr with --json.
	notes []string
}

// bindError is the JSON object of a command that did not do it; the members beside error go with
// `held`.
type bindError struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
	Branch string                `json:"branch,omitempty"`
	Held   []cardbinding.Holding `json:"held,omitempty"`
	// Unreadable as in an assign that was done.
	Unreadable []string `json:"unreadable,omitempty"`
}

// bindingCommand is what differs between `jst cards assign` and `jst cards unassign`.
type bindingCommand struct {
	name, usage string
	needsID     bool
	do          func(request bindRequest, workDir string) (bindResult, error)
	// report is the --json object of a result, and say prints it as lines.
	report func(result bindResult) any
	say    func(result bindResult, stdout io.Writer)
}

func runAssign(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	return bindingCommand{name: "cards assign", usage: assignUsage, needsID: true, do: assign,
		report: func(result bindResult) any {
			return struct {
				Branch     string                `json:"branch"`
				Cards      []string              `json:"cards"`
				Held       []cardbinding.Holding `json:"held"`
				Unreadable []string              `json:"unreadable,omitempty"`
			}{result.branch, listOf(result.cards), listOf(result.held), result.unreadable}
		},
		say: func(result bindResult, stdout io.Writer) {
			sayBound(stdout, result.branch, result.cards, result.held)
		}}.run(args, stdout, stderr)
}

func runUnassign(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	return bindingCommand{name: "cards unassign", usage: unassignUsage, do: unassign,
		report: func(result bindResult) any {
			return struct {
				Branch  string   `json:"branch"`
				Cards   []string `json:"cards"`
				Removed []string `json:"removed"`
			}{result.branch, listOf(result.cards), listOf(result.removed)}
		},
		say: func(result bindResult, stdout io.Writer) {
			if len(result.removed) > 0 {
				fmt.Fprintf(stdout, "branch %s is no longer bound to %s\n", result.branch, strings.Join(result.removed, ", "))
			}
			if len(result.cards) > 0 {
				sayBound(stdout, result.branch, result.cards, nil)
			}
		}}.run(args, stdout, stderr)
}

// parse reads the command's words. asJSON is right whatever else is wrong with them, so that an
// error is answered in the form the caller reads.
func (command bindingCommand) parse(args []string) (request bindRequest, asJSON bool, err error) {
	asJSON = slices.Contains(args, "--json")
	switches := map[string]*bool{"--json": new(bool)}
	if command.needsID {
		switches["--exclusive"], switches["--shared"] = &request.exclusive, &request.shared
	}
	var branches []string
	positional, err := parseArgs(args, switches, nil, map[string]*[]string{"--branch": &branches})
	switch {
	case err != nil:
		return request, asJSON, err
	case command.needsID && len(positional) == 0:
		return request, asJSON, errors.New("no card ID is given")
	case len(branches) > 1:
		return request, asJSON, errors.New("--branch names one branch")
	case len(branches) == 1 && branches[0] == "":
		// A caller's unset variable must not mean the checked-out branch.
		return request, asJSON, errors.New("--branch is empty")
	case len(branches) == 1 && strings.HasPrefix(branches[0], "-"):
		// The name was left out and the next option taken for it; git names no branch so.
		return request, asJSON, fmt.Errorf("--branch needs a branch's name, not %s", branches[0])
	case request.exclusive && request.shared:
		return request, asJSON, errBothModes
	}
	request.ids = unique(positional)
	if len(branches) == 1 {
		request.branch = branches[0]
	}
	return request, asJSON, nil
}

// run does the command and answers: with --json as one JSON object on stdout, else in lines. An
// error is said on stderr either way.
func (command bindingCommand) run(args []string, stdout, stderr io.Writer) int {
	request, asJSON, err := command.parse(args)
	if errors.Is(err, errHelp) {
		fmt.Fprintln(stdout, command.usage)
		return 0
	}
	var result bindResult
	usage := ""
	if err != nil {
		usage = command.usage + "\n"
	} else {
		var workDir string
		if workDir, err = os.Getwd(); err == nil {
			result, err = command.do(request, workDir)
		}
	}
	if err != nil {
		code := codeOf(err)
		if asJSON {
			var said bindError
			said.Error.Code, said.Error.Message = errorCodes[code], err.Error()
			if code == exitHeld {
				said.Branch, said.Held, said.Unreadable = result.branch, result.held, result.unreadable
			}
			writeObject(stdout, said)
		} else if code == exitHeld {
			sayHeld(stdout, result.held)
		}
		fmt.Fprintf(stderr, "jst %s: %v\n%s", command.name, err, usage)
		return code
	}
	notes := stdout
	if asJSON {
		writeObject(stdout, command.report(result))
		notes = stderr
	} else {
		command.say(result, stdout)
	}
	for _, note := range result.notes {
		fmt.Fprintln(notes, note)
	}
	return 0
}

// writeObject writes value as the one JSON object of a --json answer.
func writeObject(stdout io.Writer, value any) {
	encoder := json.NewEncoder(stdout)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	_ = encoder.Encode(value) // a reader that is gone does not undo what was done
}

// listOf is items, empty in place of nil: a JSON list, never null.
func listOf[Item any](items []Item) []Item {
	if items == nil {
		return []Item{}
	}
	return items
}

// unique are ids, each once, first seen first.
func unique(ids []string) []string {
	var found []string
	for _, id := range ids {
		if !slices.Contains(found, id) {
			found = append(found, id)
		}
	}
	return found
}

// assign adds the request's cards to the binding of its branch. A card another branch holds is told
// or, when the binding is exclusive, refused (exit 3) with nothing written.
func assign(request bindRequest, workDir string) (bindResult, error) {
	here, policy, branch, err := bindingOf(request, workDir)
	if err != nil {
		return bindResult{}, err
	}
	result := bindResult{branch: branch}
	if branch, err = here.listed(branch); err != nil {
		return result, err
	}
	if err := here.mayBind(policy, branch); err != nil {
		return result, err
	}
	exclusive := refusesHeld(policy, request.exclusive, request.shared)
	var judged []string // the cards no other exclusive assign, and no start, may take meanwhile
	if exclusive {
		judged = request.ids
	}
	locks, err := takeLocks(bindLockTime, here.git, branch, judged)
	if err != nil {
		return result, err
	}
	defer release(locks)
	// What held the name may have deleted the branch or made it again elsewhere: its tip is read, and
	// the cards judged by it, only now.
	if branch, err = here.listed(branch); err != nil {
		return result, err
	}
	result.branch = branch
	tip, err := here.line("rev-parse", "--verify", "--quiet", "refs/heads/"+branch+"^{commit}")
	if err != nil {
		return result, failed("the tip of branch %s cannot be read: %s", branch, gitSaid(err, 300))
	}
	if !treeID.MatchString(tip) {
		return result, unexpected("git rev-parse gave %q for branch %s, not a commit", tip, branch)
	}
	if err := bindable(policy, here, branch, tip, request.ids); err != nil {
		return result, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	before, err := cardbinding.Cards(ctx, here.git, branch)
	if err != nil {
		return result, failed("%v", err)
	}
	holders, unread, err := holdersOf(ctx, here, branch, request.ids)
	if err != nil {
		return result, err
	}
	result.held = holders
	if unread != nil {
		result.unreadable = unread.Files
	}
	if exclusive {
		if err := refuseHeld(request.ids, holders, unread); err != nil {
			return result, err
		}
	}
	if unread != nil {
		result.notes = append(result.notes, unreadHolders(request.ids, unread))
	}
	result.cards = unique(append(slices.Clone(before), request.ids...))
	if len(result.cards) > len(before) {
		if err := bindCards(ctx, here.git, branch, result.cards); err != nil {
			return result, failed("%v", err)
		}
	}
	return result, nil
}

// unassign takes the request's cards, or all, out of the binding of its branch, which need not be
// there any more. Without cards it removes the binding's file whatever it holds; when it cannot look
// for the file, it removes nothing.
func unassign(request bindRequest, workDir string) (bindResult, error) {
	here, _, branch, err := bindingOf(request, workDir)
	if err != nil {
		return bindResult{}, err
	}
	result := bindResult{branch: branch}
	locks, err := takeLocks(bindLockTime, here.git, branch, nil)
	if err != nil {
		return result, err
	}
	defer release(locks)
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	if listed, err := cardbinding.Listed(ctx, here.git, branch); err != nil {
		return result, failed("%v", err)
	} else if listed != "" {
		branch = listed
	}
	result.branch = branch
	all := len(request.ids) == 0
	before, err := cardbinding.Cards(ctx, here.git, branch)
	var unread *cardbinding.UnreadableError
	switch {
	case err != nil && (!all || !errors.As(err, &unread)):
		return result, failed("%v", err)
	case err != nil:
		result.notes = append(result.notes, fmt.Sprintf("the binding of branch %s could not be read, and is removed", branch))
	case all && len(before) == 0:
		result.notes = append(result.notes, fmt.Sprintf("branch %s is bound to no card", branch))
	}
	for _, id := range request.ids {
		if !slices.Contains(before, id) {
			result.notes = append(result.notes, fmt.Sprintf("branch %s is not bound to %s", branch, id))
		}
	}
	for _, id := range before {
		if all || slices.Contains(request.ids, id) {
			result.removed = append(result.removed, id)
		} else {
			result.cards = append(result.cards, id)
		}
	}
	if all || len(result.removed) > 0 {
		if err := bindCards(ctx, here.git, branch, result.cards); err != nil {
			return result, failed("%v", err)
		}
	}
	return result, nil
}

// bindingOf is what assign and unassign judge first: the checkout around workDir, its project's card
// policy, card IDs a binding can hold, and the branch: --branch's, else the checked-out one.
func bindingOf(request bindRequest, workDir string) (here repo, policy landed.Policy, branch string, err error) {
	root, err := at(workDir).line("rev-parse", "--show-toplevel")
	var exitErr *gitcli.ExitError
	switch {
	case errors.Is(err, gitcli.ErrNotRepository), errors.As(err, &exitErr) && strings.Contains(exitErr.Stderr, "must be run in a work tree"):
		return here, policy, "", refused("%s is not in a checkout of a git repository", workDir)
	case err != nil:
		return here, policy, "", failed("the checkout around %s cannot be read: %s", workDir, gitSaid(err, 300))
	}
	if !filepath.IsAbs(root) {
		return here, policy, "", unexpected("git rev-parse gave %q for the checkout's folder", root)
	}
	here = at(root)
	if policy, err = cardPolicy(root); err != nil {
		return here, policy, "", err
	}
	if err := wellFormed(request.ids); err != nil {
		return here, policy, "", err
	}
	if request.branch != "" {
		return here, policy, request.branch, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	branch, err = cardbinding.CheckedOut(ctx, here.git)
	switch {
	case err != nil:
		return here, policy, "", failed("%v", err)
	case branch == "":
		return here, policy, "", refused("HEAD is detached: name the branch with --branch NAME")
	}
	return here, policy, branch, nil
}

// listed is the name git lists for branch (cardbinding.Listed): refused (exit 2) when this clone has no
// such branch.
func (here repo) listed(branch string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	name, err := cardbinding.Listed(ctx, here.git, branch)
	switch {
	case err != nil:
		return "", failed("%v", err)
	case name == "":
		return "", refused("there is no branch %s in this clone", branch)
	}
	return name, nil
}

// cardPolicy is the card policy of the project of the checkout at root (landed.ReadPolicy): never the
// checkout's own rules.
func cardPolicy(root string) (landed.Policy, error) {
	_, loaded, err := config.Load(root, []string{"github", "cards"})
	if err != nil {
		return landed.Policy{}, refused("%v", err)
	}
	policy, err := landed.ReadPolicy(at(root).git, loaded)
	return policy, gitFailed(err)
}

// gitFailed is err, with git failing to answer the landed package as exit 1.
func gitFailed(err error) error {
	if landed.GitFailed(err) {
		return failed("%v", err)
	}
	return err
}

// mayBind refuses (exit 2) a binding of cards.branch or release.base.
func (here repo) mayBind(policy landed.Policy, branch string) error {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	spelling, err := cardbinding.SpellingOf(ctx, here.git)
	if err != nil {
		return failed("%v", err)
	}
	for name, key := range policy.Unbindable {
		if spelling.Key(name) == spelling.Key(branch) {
			return refused("branch %s is the project's `%s`, which is bound to no card", branch, key)
		}
	}
	return nil
}

// wellFormed refuses (exit 2) an ID a binding cannot hold: an empty one, or one with a comma or a
// space.
func wellFormed(ids []string) error {
	for _, id := range ids {
		if id == "" {
			return refused("a card ID is empty")
		}
		if strings.ContainsFunc(id, func(char rune) bool { return char == ',' || unicode.IsSpace(char) }) {
			return refused("card %q has a comma or a space, which a binding cannot hold (a `Card:` line joins IDs by commas)", id)
		}
	}
	return nil
}

// bindable refuses (exit 2) a binding of cards.branch or release.base, an ID a binding cannot hold,
// and a card with no card file by the policy, at commit (the branch's tip, or where it starts) or on
// cards.branch.
func bindable(policy landed.Policy, here repo, branch, commit string, ids []string) error {
	if err := here.mayBind(policy, branch); err != nil {
		return err
	}
	if err := wellFormed(ids); err != nil {
		return err
	}
	found, err := policy.CardFiles(here.git, commit, ids)
	if err != nil {
		return gitFailed(err)
	}
	for _, id := range ids {
		if _, known := found[id]; !known {
			return refused("card %q has no card file in %s, at %s or on %s", id, policy.Rules.Dir, short(commit), policy.Ref)
		}
	}
	return nil
}

// refusesHeld says whether a held card is refused: the call's flag, else cards.exclusive.
func refusesHeld(policy landed.Policy, exclusive, shared bool) bool {
	return !shared && (exclusive || policy.Exclusive)
}

// holdersOf are the branches other than branch, checked out in a worktree of this clone, that are
// bound to a card of ids (cardbinding.Held). unread says which bindings could not be read, and so
// may hide a holder; git failing to say is an error (exit 1).
func holdersOf(ctx context.Context, here repo, branch string, ids []string) (holders []cardbinding.Holding, unread *cardbinding.UnreadableError, err error) {
	holdings, err := cardbinding.Held(ctx, here.git)
	if err != nil && !errors.As(err, &unread) {
		return nil, nil, failed("%v", err)
	}
	return slices.DeleteFunc(holdings, func(holding cardbinding.Holding) bool {
		return holding.Branch == branch || !slices.Contains(ids, holding.Card)
	}), unread, nil
}

// refuseHeld is the refusal of an exclusive binding of ids: exit 3 when another branch holds one,
// naming the command that ends each hold; exit 1 when a binding that cannot be read may.
func refuseHeld(ids []string, holders []cardbinding.Holding, unread *cardbinding.UnreadableError) error {
	if len(holders) > 0 {
		said := make([]string, 0, len(holders))
		for _, holding := range holders {
			said = append(said, fmt.Sprintf("card %s is held by branch %s, checked out in %s (`%s` ends that)",
				holding.Card, holding.Branch, holding.Worktree, cardbinding.UnassignCommand(holding.Branch, holding.Card)))
		}
		if unread != nil {
			said = append(said, unreadHolders(ids, unread))
		}
		return &project.Problem{Code: exitHeld, Message: strings.Join(said, "; ")}
	}
	if unread != nil {
		return failed("%s, and an exclusive binding must know", unreadHolders(ids, unread))
	}
	return nil
}

// unreadHolders says that a binding that cannot be read may hide a holder of ids.
func unreadHolders(ids []string, unread *cardbinding.UnreadableError) string {
	return fmt.Sprintf("whether another branch holds %s could not be read: %v", strings.Join(ids, ", "), unread)
}

// sayBound prints what branch is bound to and its cards' other holders. `jst mcp` reads these lines
// from the end of a start's output.
func sayBound(stdout io.Writer, branch string, ids []string, holders []cardbinding.Holding) {
	fmt.Fprintf(stdout, "branch %s is work for %s (jst land reads it)\n", branch, strings.Join(ids, ", "))
	sayHeld(stdout, holders)
}

// sayHeld prints a line per holder: `card held`, the card, the branch and its worktree, separated by
// tabs.
func sayHeld(stdout io.Writer, holders []cardbinding.Holding) {
	for _, holding := range holders {
		fmt.Fprintf(stdout, "card held\t%s\t%s\t%s\n", holding.Card, holding.Branch, holding.Worktree)
	}
}

// lockTime bounds the wait for a command's locks (a test ends it without a clock).
var lockTime = func(limit time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), limit)
}

// lockName is cardbinding.Lock (a test runs another start before it).
var lockName = cardbinding.Lock

// bindCards writes the binding (a test makes it stop).
var bindCards = cardbinding.Set

// takeLocks takes the lock of a branch's name and then those of the cards ids (cardbinding.LockCards),
// waiting at most limit for all of them together: exit 4 when another command held one longer.
func takeLocks(limit time.Duration, git cardbinding.Git, name string, ids []string) ([]*flock.File, error) {
	ctx, cancel := lockTime(limit)
	defer cancel()
	refusal := func(err error) error {
		if errors.Is(err, cardbinding.ErrBusy) {
			return &project.Problem{Code: exitBusy, Message: err.Error()}
		}
		return failed("%v", err)
	}
	held, err := lockName(ctx, git, name)
	if err != nil {
		return nil, refusal(err)
	}
	cardLocks, err := cardbinding.LockCards(ctx, git, ids)
	if err != nil {
		held.Release()
		return nil, refusal(err)
	}
	return append([]*flock.File{held}, cardLocks...), nil
}

// release gives locks back.
func release(locks []*flock.File) {
	for _, one := range locks {
		one.Release()
	}
}
