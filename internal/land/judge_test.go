package land

import (
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/config"
)

func TestOptions(t *testing.T) {
	var stderr strings.Builder
	if _, err := parseOptions([]string{"--prepare", "--confirm"}, config.GitHub{}, &stderr); codeOf(err) != exitInvalid {
		t.Fatalf("--prepare with --confirm: %v", err)
	}
	if _, err := parseOptions([]string{"word"}, config.GitHub{}, &stderr); codeOf(err) != exitInvalid {
		t.Fatalf("a word: %v", err)
	}
	if _, err := parseOptions([]string{"--interval", "0"}, config.GitHub{}, &stderr); codeOf(err) != exitInvalid {
		t.Fatalf("--interval 0: %v", err)
	}
	chosen, err := parseOptions(nil, config.GitHub{Wait: config.GitHubWait{TimeoutSeconds: 60}}, &stderr)
	if err != nil || chosen.timeout.Seconds() != 60 || chosen.lines != 25 {
		t.Fatalf("defaults: %+v %v", chosen, err)
	}
}

func TestCardLine(t *testing.T) {
	if line, err := cardLine([]string{"W-1", "W-2", "W-1"}, ""); err != nil || line != "Card: W-1, W-2" {
		t.Fatalf("%q %v", line, err)
	}
	if line, err := cardLine([]string{"none"}, "a typo"); err != nil || line != "Card: none (a typo)" {
		t.Fatalf("%q %v", line, err)
	}
	if _, err := cardLine([]string{"none"}, ""); codeOf(err) != exitInvalid {
		t.Fatalf("none without a reason: %v", err)
	}
}

// Only the lines cards.Lines reads are taken out: an indented `Card:` is prose and stays.
func TestWithoutCardLines(t *testing.T) {
	got := withoutCardLines("What.\n\n  Card: kept as prose\nCard: APP-1\r\nBatch-member: s@abc1234\nCard: APP-2\n\n")
	if want := "What.\n\n  Card: kept as prose\nBatch-member: s@abc1234"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// A bare --closes finishes every card; an ID named `true` or `false`, given as a word or after `=`,
// is that card, never the bare flag or nothing.
func TestClosesTellsTheBareFlagFromAnID(t *testing.T) {
	var stderr strings.Builder
	for _, each := range []struct {
		args []string
		all  bool
		ids  []string
	}{
		{[]string{"--card", "true", "--closes"}, true, nil},
		{[]string{"--card", "true", "--closes", "true"}, false, []string{"true"}},
		{[]string{"--card", "true", "--closes=true"}, false, []string{"true"}},
		{[]string{"--card", "false", "--closes", "false"}, false, []string{"false"}},
		{[]string{"--card", "false", "-closes=false"}, false, []string{"false"}},
	} {
		chosen, err := parseOptions(each.args, config.GitHub{}, &stderr)
		if err != nil || chosen.closesAll != each.all || strings.Join(chosen.closesIDs, ",") != strings.Join(each.ids, ",") {
			t.Errorf("%v: all %v ids %q %v", each.args, chosen.closesAll, chosen.closesIDs, err)
		}
	}
	if _, err := parseOptions([]string{"--card", "APP-1", "--closes", "false"}, config.GitHub{}, &stderr); codeOf(err) != exitInvalid {
		t.Errorf("--closes false with another card: %v", err)
	}
}
