package land

import (
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/config"
)

func TestHumanPathMatches(t *testing.T) {
	cases := []struct {
		pattern, file string
		want          bool
	}{
		{"jackstay.json", "jackstay.json", true},
		{"jackstay.json", "sub/jackstay.json", false},
		{".github/workflows/**", ".github/workflows/ci.yml", true},
		{".github/workflows/**", ".github/workflows/sub/x.yml", true},
		{".github/workflows/**", ".github/dependabot.yml", false},
		{"**/secrets.txt", "a/b/secrets.txt", true},
		{"**/secrets.txt", "secrets.txt", true},
		{"deploy/*.yaml", "deploy/prod.yaml", true},
		{"deploy/*.yaml", "deploy/x/prod.yaml", false},
		{".claude/settings.json", ".claude/settings.local.json", false},
	}
	for _, each := range cases {
		if got := humanPathMatches(each.pattern, each.file); got != each.want {
			t.Errorf("%s ~ %s: %v", each.pattern, each.file, got)
		}
	}
}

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
