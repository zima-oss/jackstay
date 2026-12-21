package branch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/zima-oss/jackstay/internal/cardbinding"
)

const heldUsage = "usage: jst cards held [--json]"

func runHeld(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	var asJSON bool
	positional, err := parseArgs(args, map[string]*bool{"--json": &asJSON}, nil, nil)
	switch {
	case errors.Is(err, errHelp):
		fmt.Fprintln(stdout, heldUsage)
		return 0
	case err == nil && len(positional) > 0:
		err = fmt.Errorf("no words, not %q", positional[0])
	}
	if err != nil {
		fmt.Fprintf(stderr, "jst cards held: %v\n%s\n", err, heldUsage)
		return 2
	}
	return finish("cards held", held(asJSON, stdout), stderr)
}

// held lists the cards held in the clone around the working folder (cardbinding.Held).
func held(asJSON bool, stdout io.Writer) error {
	workDir, err := os.Getwd()
	if err != nil {
		return refused("%v", err)
	}
	where, err := at(workDir).line("rev-parse", "--show-toplevel")
	if err != nil {
		return refused("%s is not in a git repository a worktree list can be read from: %s", workDir, gitSaid(err, 300))
	}
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	holdings, err := cardbinding.Held(ctx, at(where).git)
	if err != nil {
		return refused("%v", err)
	}
	if asJSON {
		if holdings == nil {
			holdings = []cardbinding.Holding{}
		}
		encoder := json.NewEncoder(stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(holdings)
	}
	if len(holdings) == 0 {
		fmt.Fprintln(stdout, "no card is held in this clone")
		return nil
	}
	for _, holding := range holdings {
		fmt.Fprintf(stdout, "%s\tbranch %s\t%s\n", holding.Card, holding.Branch, holding.Worktree)
	}
	return nil
}
