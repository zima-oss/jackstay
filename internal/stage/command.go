package stage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/zima-oss/jackstay/internal/cli"
	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/gitcli"
	"github.com/zima-oss/jackstay/internal/project"
)

// readTimeout bounds one command's read of git.
const readTimeout = 5 * time.Minute

func init() {
	cli.Register(
		cli.Command{Name: "stage show", Summary: "a stage's cards: state, wave, holders, batches and landings, with next and blocked",
			Usage: stageHelp, Run: runStage},
		cli.Command{Name: "cards next", Summary: "the ready cards whose dependencies are closed, with who holds each",
			Usage: nextHelp, Run: runNext},
		cli.Command{Name: "cards show", Summary: "one card: its fields, bound branches, holders, batches and landings",
			Usage: showHelp, Run: runCard},
	)
}

// errHelp is a request for the usage line alone.
var errHelp = errors.New("help")

// parse reads args: switches and values by their option, and the other words.
func parse(args []string, switches map[string]*bool, values map[string]*string) ([]string, error) {
	var words []string
	for index := 0; index < len(args); index++ {
		arg := args[index]
		if arg == "--help" || arg == "-h" {
			return nil, errHelp
		}
		if given := switches[arg]; given != nil {
			*given = true
			continue
		}
		if value := values[arg]; value != nil {
			index++
			if index >= len(args) || strings.TrimSpace(args[index]) == "" || strings.HasPrefix(args[index], "-") {
				return nil, fmt.Errorf("%s needs a value", arg)
			}
			*value = args[index]
			continue
		}
		if strings.HasPrefix(arg, "-") {
			return nil, fmt.Errorf("%s is not an option", arg)
		}
		words = append(words, arg)
	}
	return words, nil
}

// misused reports a parse error of command (0 for help asked for).
func misused(command, usage string, err error, stdout, stderr io.Writer) int {
	if errors.Is(err, errHelp) {
		fmt.Fprintln(stdout, usage)
		return 0
	}
	fmt.Fprintf(stderr, "jst %s: %v\n%s\n", command, err, usage)
	return 2
}

// finish reports err, a command's end, and gives its exit status.
func finish(command string, err error, stderr io.Writer) int {
	if err == nil {
		return 0
	}
	fmt.Fprintf(stderr, "jst %s: %v\n", command, err)
	var cycle *CycleError
	var failure *project.Problem
	switch {
	case errors.As(err, &cycle):
		return 1
	case errors.As(err, &failure):
		return failure.Code
	}
	return 2
}

// here is the git of the project around the working folder and its jackstay.json, for the readers.
func here() (gitcli.Git, config.Config, error) {
	// github.remote says which copy of cards.branch is read.
	proj, err := project.Here([]string{"cards", "github"})
	if err != nil {
		return gitcli.Git{}, nil, project.Fail("%v", err)
	}
	return gitcli.Git{Dir: proj.Root}, proj.Config, nil
}

// boardHere is the board of the project around the working folder.
func boardHere() (Board, error) {
	git, checkout, err := here()
	if err != nil {
		return Board{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), readTimeout)
	defer cancel()
	return Read(ctx, git, checkout)
}

// named are the stage's cards; an error naming the stages there are when it has none.
func (board Board) named(stage string) ([]Card, error) {
	chosen := board.Stage(stage)
	if len(chosen) == 0 {
		stages := "none"
		if names := board.Stages(); len(names) > 0 {
			stages = strings.Join(names, ", ")
		}
		return nil, project.Fail("no card on %s says \"stage\": %q (the stages there: %s)", board.Ref, stage, stages)
	}
	return chosen, nil
}

func writeJSON(out io.Writer, value any) error {
	encoder := json.NewEncoder(out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

// Row is a card with its wave among the cards asked about (0 when a cycle leaves it untold).
type Row struct {
	Card
	Wave int `json:"wave"`
}

// Shown is `jst stage show --json`.
type Shown struct {
	Stage   string   `json:"stage"`
	Ref     string   `json:"ref"`
	Commit  string   `json:"commit"`
	Cards   []Row    `json:"cards"`
	Next    []string `json:"next"`
	Blocked []string `json:"blocked"`
	Cycle   []string `json:"cycle,omitempty"`
}

func runStage(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	var asJSON bool
	words, err := parse(args, map[string]*bool{"--json": &asJSON}, nil)
	if err == nil && (len(words) != 1 || strings.TrimSpace(words[0]) == "") {
		err = fmt.Errorf("one stage, not %d words", len(words))
	}
	if err != nil {
		return misused("stage show", stageUsage, err, stdout, stderr)
	}
	return finish("stage show", showStage(words[0], asJSON, stdout), stderr)
}

// showStage prints the stage; a cycle of its cards' depends_on is returned once they are shown.
func showStage(name string, asJSON bool, stdout io.Writer) error {
	board, err := boardHere()
	if err != nil {
		return err
	}
	chosen, err := board.named(name)
	if err != nil {
		return err
	}
	shown := Shown{Stage: name, Ref: board.Ref, Commit: board.Commit, Cards: []Row{}, Next: []string{}, Blocked: []string{}}
	waves, looped := Waves(chosen)
	var cycle *CycleError
	if errors.As(looped, &cycle) {
		shown.Cycle = cycle.Cards
	}
	for _, card := range chosen {
		shown.Cards = append(shown.Cards, Row{Card: card, Wave: waves[card.ID]})
		if card.Blocked() {
			shown.Blocked = append(shown.Blocked, card.ID)
		}
	}
	if looped == nil {
		next, err := board.Next(chosen)
		if err != nil {
			return err
		}
		for _, card := range next {
			shown.Next = append(shown.Next, card.ID)
		}
	}
	if asJSON {
		if err := writeJSON(stdout, shown); err != nil {
			return err
		}
	} else {
		shown.write(stdout)
	}
	return looped
}

// write is the stage for a person.
func (shown Shown) write(out io.Writer) {
	fmt.Fprintf(out, "stage %s: %d cards, read from %s (%s)\n", shown.Stage, len(shown.Cards), shown.Ref, short(shown.Commit))
	table := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "ID\tSTATE\tWAVE\tHELD BY\tBATCH\tLANDED\tTITLE")
	for _, row := range shown.Cards {
		wave := "-"
		if row.Wave > 0 {
			wave = fmt.Sprint(row.Wave)
		}
		landings := "-"
		switch {
		case row.ClosedBy != "":
			landings = fmt.Sprintf("%d, closed by %s", row.Landings, short(row.ClosedBy))
		case row.Landings > 0:
			landings = fmt.Sprint(row.Landings)
		}
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", row.ID, orDash(row.State), wave, orDash(holders(row.HeldBy)),
			orDash(strings.Join(row.Batches, ", ")), landings, row.Title)
	}
	_ = table.Flush()
	listed := func(ids []string, note func(Card) string) string {
		var items []string
		for _, id := range ids {
			index := slices.IndexFunc(shown.Cards, func(row Row) bool { return row.ID == id })
			items = append(items, id+note(shown.Cards[index].Card))
		}
		if len(items) == 0 {
			return "none"
		}
		return strings.Join(items, ", ")
	}
	if shown.Cycle == nil {
		fmt.Fprintf(out, "next: %s\n", listed(shown.Next, func(card Card) string {
			if len(card.HeldBy) == 0 {
				return ""
			}
			return " (held by " + holders(card.HeldBy) + ")"
		}))
	}
	fmt.Fprintf(out, "blocked: %s\n", listed(shown.Blocked, func(card Card) string {
		if waits := blockedText(card.BlockedOn); waits != "" {
			return " (" + waits + ")"
		}
		return ""
	}))
}

// Ready is `jst cards next --json`.
type Ready struct {
	Ref    string   `json:"ref"`
	Commit string   `json:"commit"`
	Stage  string   `json:"stage,omitempty"`
	Cards  []Row    `json:"cards"`
	Cycle  []string `json:"cycle,omitempty"`
}

func runNext(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	var asJSON, free bool
	var stage string
	words, err := parse(args, map[string]*bool{"--json": &asJSON, "--free": &free}, map[string]*string{"--stage": &stage})
	if err == nil && len(words) > 0 {
		err = fmt.Errorf("no words, not %q", words[0])
	}
	if err != nil {
		return misused("cards next", nextUsage, err, stdout, stderr)
	}
	return finish("cards next", showNext(stage, free, asJSON, stdout), stderr)
}

// showNext prints the ready cards of stage ("" for all), the held ones left out when free.
func showNext(stage string, free, asJSON bool, stdout io.Writer) error {
	board, err := boardHere()
	if err != nil {
		return err
	}
	chosen := board.Cards
	if stage != "" {
		if chosen, err = board.named(stage); err != nil {
			return err
		}
	}
	ready := Ready{Ref: board.Ref, Commit: board.Commit, Stage: stage, Cards: []Row{}}
	waves, looped := Waves(chosen)
	var cycle *CycleError
	if errors.As(looped, &cycle) {
		ready.Cycle = cycle.Cards
	} else {
		next, err := board.Next(chosen)
		if err != nil {
			return err
		}
		for _, card := range next {
			if !free || len(card.HeldBy) == 0 {
				ready.Cards = append(ready.Cards, Row{Card: card, Wave: waves[card.ID]})
			}
		}
	}
	switch {
	case asJSON:
		if err := writeJSON(stdout, ready); err != nil {
			return err
		}
	case looped != nil:
	case len(ready.Cards) == 0:
		which := "ready card"
		if free {
			which = "free ready card"
		}
		fmt.Fprintf(stdout, "no %s on %s (%s)\n", which, ready.Ref, short(ready.Commit))
	default:
		table := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(table, "ID\tSTAGE\tWAVE\tHELD BY\tTITLE")
		for _, row := range ready.Cards {
			var held []string
			for _, holder := range row.HeldBy {
				held = append(held, holder.Branch+" in "+holder.Worktree)
			}
			fmt.Fprintf(table, "%s\t%s\t%d\t%s\t%s\n", row.ID, orDash(row.Stage), row.Wave, orDash(strings.Join(held, ", ")), row.Title)
		}
		_ = table.Flush()
	}
	return looped
}

func runCard(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	var asJSON bool
	words, err := parse(args, map[string]*bool{"--json": &asJSON}, nil)
	if err == nil && len(words) != 1 {
		err = fmt.Errorf("one card ID, not %d words", len(words))
	}
	if err != nil {
		return misused("cards show", showUsage, err, stdout, stderr)
	}
	return finish("cards show", showCard(words[0], asJSON, stdout), stderr)
}

func showCard(id string, asJSON bool, stdout io.Writer) error {
	git, checkout, err := here()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), readTimeout)
	defer cancel()
	detail, err := ReadCard(ctx, git, checkout, id)
	if err != nil {
		return err
	}
	if asJSON {
		return writeJSON(stdout, detail)
	}
	detail.write(stdout)
	return nil
}

// write is the card for a person.
func (detail Detail) write(out io.Writer) {
	fmt.Fprintln(out, strings.TrimSpace(detail.ID+"  "+detail.Title))
	line := func(name, value string) { fmt.Fprintf(out, "  %-11s %s\n", name, orDash(value)) }
	line("state", detail.State)
	line("stage", detail.Stage)
	line("depends on", strings.Join(detail.DependsOn, ", "))
	if len(detail.Unreadable) > 0 {
		line("", "unreadable, no card's ID: "+strings.Join(detail.Unreadable, ", "))
	}
	line("blocked on", blockedText(detail.BlockedOn))
	line("file", detail.File)
	line("source", fmt.Sprintf("%s (%s, %s)", detail.Source, detail.Ref, short(detail.Commit)))
	line("bound to", strings.Join(detail.Branches, ", "))
	for _, holder := range detail.HeldBy {
		line("held by", holder.Branch+" in "+holder.Worktree)
	}
	if len(detail.HeldBy) == 0 {
		line("held by", "")
	}
	line("batches", strings.Join(detail.Batches, ", "))
	line("landings", fmt.Sprint(len(detail.Landings)))
	for _, landing := range detail.Landings {
		fmt.Fprintln(out, "  "+landing.Text())
	}
}

// holders are the holding branches, in a row.
func holders(held []Holder) string {
	branches := make([]string, 0, len(held))
	for _, holder := range held {
		branches = append(branches, holder.Branch)
	}
	return strings.Join(branches, ", ")
}

// blockedText is what a `blocked_on` says ("" without one).
func blockedText(blockedOn any) string {
	members, isObject := blockedOn.(map[string]any)
	if !isObject {
		if blockedOn == nil {
			return ""
		}
		return fmt.Sprint(blockedOn)
	}
	for _, kind := range []string{"owner", "card", "external"} {
		if value, has := members[kind]; has {
			return fmt.Sprintf("%s: %v", kind, value)
		}
	}
	return "it does not say what"
}

func short(hash string) string { return hash[:min(10, len(hash))] }

func orDash(text string) string {
	if text == "" {
		return "-"
	}
	return text
}
