package stage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/zima-oss/jackstay/internal/cli"
	"github.com/zima-oss/jackstay/internal/landed"
	"github.com/zima-oss/jackstay/internal/project"
)

const showUsage = "usage: jst stage show STAGE [--json]"

const showHelp = showUsage + `

The cards whose file says "stage": "STAGE", one row each: ID, state, wave, the branch that holds
it, the batches that take it in, what landed for it, where its file was read, and its title; then
next: (the cards to start) and blocked:. Files and git only: nothing is fetched or written.

A card's file is cards.branch's (the remote-tracking copy unless the local branch is ahead), unless
a branch bound to it (jst start --card) has not landed and changed the file since it left
cards.branch while cards.branch did not: then that branch's copy is shown, and a card file only on
such a branch too. A card is held while a bound branch is checked out in a worktree of this clone.
Its wave is 1, or one more than the highest wave of the stage's cards in its depends_on. next: are
the cards ready, not blocked_on anything, not held, every depends_on done, verified or closed by a
landing, by wave and then ID.

  --json   as JSON: stage, ref, cards (each with wave, from, held_by with the worktree,
           batches, landings and closed_by), next and blocked

exit: 0 shown; 1 the stage's depends_on go round in a cycle (the cards are shown without waves);
2 the request, jackstay.json (no cards section), a card file or git cannot be used, or no card
names STAGE (the stages it finds are named); 5 git gave output of an unexpected shape.

example: jst stage show 0.8.0
`

// readTimeout bounds the whole read; history is read by landed with its own bound.
const readTimeout = 5 * time.Minute

func init() {
	cli.Register(cli.Command{Name: "stage show", Summary: "a stage's cards as their branches have them, with next and blocked",
		Usage: showHelp, Run: runShow})
}

// Row is a card of the stage with its wave (0 when the waves cannot be told).
type Row struct {
	Card
	Wave int `json:"wave"`
}

// Shown is `jst stage show --json`.
type Shown struct {
	Stage   string   `json:"stage"`
	Ref     string   `json:"ref"`
	Cards   []Row    `json:"cards"`
	Next    []string `json:"next"`
	Blocked []string `json:"blocked"`
}

func runShow(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	var asJSON bool
	var words []string
	for _, arg := range args {
		switch {
		case arg == "--help" || arg == "-h":
			fmt.Fprintln(stdout, showUsage)
			return 0
		case arg == "--json":
			asJSON = true
		case strings.HasPrefix(arg, "-"):
			fmt.Fprintf(stderr, "jst stage show: %s is not an option\n%s\n", arg, showUsage)
			return 2
		default:
			words = append(words, arg)
		}
	}
	if len(words) != 1 || strings.TrimSpace(words[0]) == "" {
		fmt.Fprintf(stderr, "jst stage show: one stage, not %d words\n%s\n", len(words), showUsage)
		return 2
	}
	shown, cycle, err := show(words[0])
	if err != nil {
		var failure *project.Problem
		if errors.As(err, &failure) {
			fmt.Fprintf(stderr, "jst stage show: %s\n", failure.Message)
			return failure.Code
		}
		fmt.Fprintf(stderr, "jst stage show: %v\n", err)
		return 2
	}
	if asJSON {
		encoder := json.NewEncoder(stdout)
		encoder.SetEscapeHTML(false)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(shown); err != nil {
			fmt.Fprintf(stderr, "jst stage show: %v\n", err)
			return 2
		}
	} else {
		shown.write(stdout)
	}
	if cycle != nil {
		fmt.Fprintf(stderr, "jst stage show: %v\n", cycle)
		return 1
	}
	return 0
}

// show reads the board of the project around the working folder and keeps the stage's cards; a
// cycle of their depends_on is returned apart, with the cards shown without waves.
func show(name string) (Shown, *CycleError, error) {
	proj, err := project.Here([]string{"cards"})
	if err != nil {
		return Shown{}, nil, project.Fail("%v", err)
	}
	section, err := landed.SectionOf(proj)
	if err != nil {
		return Shown{}, nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), readTimeout)
	defer cancel()
	board, err := Read(ctx, proj.Root, section)
	if err != nil {
		return Shown{}, nil, err
	}
	chosen := board.Stage(name)
	if len(chosen) == 0 {
		stages := "none"
		if names := board.Stages(); len(names) > 0 {
			stages = strings.Join(names, ", ")
		}
		return Shown{}, nil, project.Fail("no card of %s says \"stage\": %q (the stages it has: %s)", board.Ref, name, stages)
	}
	shown := Shown{Stage: name, Ref: board.Ref, Cards: []Row{}, Next: []string{}, Blocked: []string{}}
	waves, err := Waves(chosen)
	var cycle *CycleError
	if err != nil && !errors.As(err, &cycle) {
		return Shown{}, nil, err
	}
	for _, card := range chosen {
		shown.Cards = append(shown.Cards, Row{Card: card, Wave: waves[card.ID]})
		if card.Blocked() {
			shown.Blocked = append(shown.Blocked, card.ID)
		}
	}
	if cycle == nil {
		next, _ := board.Next(chosen)
		for _, card := range next {
			shown.Next = append(shown.Next, card.ID)
		}
	}
	return shown, cycle, nil
}

// write is the stage for a person.
func (shown Shown) write(out io.Writer) {
	fmt.Fprintf(out, "stage %s: %d cards, cards.branch read from %s\n", shown.Stage, len(shown.Cards), shown.Ref)
	table := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "ID\tSTATE\tWAVE\tHELD BY\tBATCH\tLANDED\tFROM\tTITLE")
	for _, row := range shown.Cards {
		wave := "-"
		if row.Wave > 0 {
			wave = fmt.Sprint(row.Wave)
		}
		var holders []string
		for _, holder := range row.HeldBy {
			holders = append(holders, holder.Branch)
		}
		landings := "-"
		switch {
		case row.ClosedBy != "":
			landings = fmt.Sprintf("%d, closed by %s", row.Landings, row.ClosedBy[:min(10, len(row.ClosedBy))])
		case row.Landings > 0:
			landings = fmt.Sprint(row.Landings)
		}
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", row.ID, orDash(row.State), wave, orDash(strings.Join(holders, ", ")),
			orDash(strings.Join(row.Batches, ", ")), landings, row.From, row.Title)
	}
	_ = table.Flush()
	fmt.Fprintf(out, "next: %s\n", orNone(shown.Next))
	var blocked []string
	for _, id := range shown.Blocked {
		for _, row := range shown.Cards {
			if row.ID == id {
				blocked = append(blocked, id+blockedText(row.BlockedOn))
			}
		}
	}
	fmt.Fprintf(out, "blocked: %s\n", orNone(blocked))
}

// blockedText is what a `blocked_on` says, in brackets after the card ("" without one).
func blockedText(blockedOn map[string]any) string {
	for _, kind := range []string{"owner", "card", "external"} {
		if value, has := blockedOn[kind]; has {
			return fmt.Sprintf(" (%s: %v)", kind, value)
		}
	}
	return ""
}

func orDash(text string) string {
	if text == "" {
		return "-"
	}
	return text
}

func orNone(items []string) string {
	if len(items) == 0 {
		return "none"
	}
	return strings.Join(items, ", ")
}
