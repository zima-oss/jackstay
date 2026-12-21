package records

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/review"
	"github.com/zima-oss/jackstay/internal/testrepo"
)

const fromReviewConfig = `{"jackstay_schema": 6, "project": "demo",
  "cards": {"dir": "docs/tasks", "id": "T-[0-9]{3,}", "unit": "pr", "branch": "main", "since": "2026-01-01",
    "series": "T", "template": "docs/t/card.md"},
  "ids": {"T": {"files": "docs/tasks/T-{n}-*.md", "width": 3}}}`

const cardTemplate = "---\n{\"id\": \"\", \"state\": \"open\", \"commits\": []}\n---\n# What to do\n"

func cardsNewCmd(args []string, _ any, out, errs *bytes.Buffer) int {
	return runCardsNew(args, nil, out, errs)
}

// writeRound puts a round with two findings into the project's review store.
func writeRound(t *testing.T, task string, round int) {
	t.Helper()
	store, err := review.StoreFor(review.Defaults(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	record := review.RoundRecord{Task: task, Round: round, Attempt: round, Outcome: review.Outcome{Ledger: []review.LedgerFinding{
		{ID: "r2-codex-F1", Place: "internal/a.go:10", Severity: "minor", Likelihood: "realistic", Consequence: "mild",
			Title: "Retry loses the error", Detail: "The loop drops the first error.\n\nKeep it.", Status: review.StatusOpen},
		{ID: "r2-codex-F2", Place: "internal/b.go", Severity: "major", Likelihood: "unusual", Consequence: "severe",
			Title: "Lock held across a network call!", Detail: "Slow peers stall every writer.", OrdinaryPath: "a slow mirror",
			Status: review.StatusDeferred},
	}}}
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(store.TaskPath(task), "round-2")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, review.RecordName), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// A deferred finding becomes a card: the number from `jst id next T`, the file from cards.template,
// from_review set and the finding quoted after the template's text.
func TestCardsNewFromReview(t *testing.T) {
	repo := testrepo.New(t, map[string]string{"jackstay.json": fromReviewConfig, "docs/t/card.md": cardTemplate,
		"docs/tasks/T-170-old.md": cardTemplate})
	writeRound(t, "fix-login", 2)
	out, errs, code := call(t, cardsNewCmd, "--from-review", "fix-login", "2", "--finding", "r2-codex-F2")
	if code != 0 || strings.TrimSpace(out) != "docs/tasks/T-171-lock-held-across-a-network-call.md" {
		t.Fatalf("new: %q %q %d", out, errs, code)
	}
	written, err := os.ReadFile(filepath.Join(repo.Root, "docs/tasks/T-171-lock-held-across-a-network-call.md"))
	if err != nil {
		t.Fatal(err)
	}
	want := "---\n{\"id\": \"T-171\", \"state\": \"open\", \"commits\": [], " +
		"\"from_review\": {\"finding\": \"r2-codex-F2\", \"round\": 2, \"task\": \"fix-login\"}}\n---\n# What to do\n\n" +
		"From review fix-login, round 2, finding r2-codex-F2 (major, unusual, severe), at `internal/b.go`:\n\n" +
		"> Lock held across a network call!\n>\n> Slow peers stall every writer.\n>\n> Ordinary-work path: a slow mirror\n"
	if string(written) != want {
		t.Errorf("written:\n%s\nwant:\n%s", written, want)
	}
	out, errs, code = call(t, cardsNewCmd, "--json", "--finding", "r2-codex-F1", "--from-review", "fix-login", "2", "--slug", "retry-error")
	var answer map[string]any
	if code != 0 || json.Unmarshal([]byte(out), &answer) != nil || answer["id"] != "T-172" || answer["path"] != "docs/tasks/T-172-retry-error.md" {
		t.Fatalf("json: %q %q %d", out, errs, code)
	}
	written, _ = os.ReadFile(filepath.Join(repo.Root, "docs/tasks/T-172-retry-error.md"))
	if !strings.HasSuffix(string(written), "> Retry loses the error\n>\n> The loop drops the first error.\n>\n> Keep it.\n") {
		t.Errorf("quoted detail:\n%s", written)
	}
}

// Without cards.series or cards.template the command is refused naming what is unset, and a
// request it cannot serve is exit 2 with no file and no number handed out.
func TestCardsNewFromReviewRefusals(t *testing.T) {
	unset := strings.Replace(fromReviewConfig, `"series": "T", "template": "docs/t/card.md"`, `"template": "docs/t/card.md"`, 1)
	repo := testrepo.New(t, map[string]string{"jackstay.json": unset, "docs/t/card.md": cardTemplate, "docs/tasks/T-170-old.md": cardTemplate})
	writeRound(t, "fix-login", 2)
	if out, errs, code := call(t, cardsNewCmd, "--from-review", "fix-login", "2", "--finding", "r2-codex-F1"); code != 2 || out != "" ||
		!strings.Contains(errs, "unset `cards.series`:") {
		t.Errorf("series unset: %q %q %d", out, errs, code)
	}
	repo.Write(map[string]string{"jackstay.json": strings.Replace(unset, `"template": "docs/t/card.md"`, `"snapshots": "docs/landed"`, 1)})
	if _, errs, code := call(t, cardsNewCmd, "--from-review", "fix-login", "2", "--finding", "r2-codex-F1"); code != 2 ||
		!strings.Contains(errs, "unset `cards.series` and `cards.template`") {
		t.Errorf("both unset: %q %d", errs, code)
	}
	repo.Write(map[string]string{"jackstay.json": fromReviewConfig})
	for _, args := range [][]string{{}, {"--from-review", "fix-login", "2"}, {"--from-review", "fix-login", "0", "--finding", "x"},
		{"--from-review", "fix-login", "2", "--finding", "r2-codex-F1", "--slug", "Bad"},
		{"--from-review", "fix-login", "2", "--finding", "r2-codex-F1", "--other"},
		{"--from-review", "fix-login", "2", "--finding", "a", "--finding", "b"}} {
		if out, errs, code := call(t, cardsNewCmd, args...); code != 2 || out != "" || errs == "" {
			t.Errorf("%v: %q %q %d", args, out, errs, code)
		}
	}
	if _, errs, code := call(t, cardsNewCmd, "--from-review", "fix-login", "2", "--finding", "r9-x"); code != 2 ||
		!strings.Contains(errs, "has no finding r9-x (its findings: r2-codex-F1, r2-codex-F2)") {
		t.Errorf("unknown finding: %q %d", errs, code)
	}
	if _, errs, code := call(t, cardsNewCmd, "--from-review", "fix-login", "3", "--finding", "r2-codex-F1"); code != 2 ||
		!strings.Contains(errs, `task "fix-login" has no round 3`) {
		t.Errorf("no round: %q %d", errs, code)
	}
	repo.Write(map[string]string{"jackstay.json": strings.Replace(fromReviewConfig, `"T-[0-9]{3,}"`, `"T-[0-9]{4,}"`, 1)})
	if _, errs, code := call(t, cardsNewCmd, "--from-review", "fix-login", "2", "--finding", "r2-codex-F1"); code != 2 ||
		!strings.Contains(errs, "the next number of `ids.T` is T-171, which is no card ID") {
		t.Errorf("an id cards.id does not read: %q %d", errs, code)
	}
	// T-171 is an ID, but the card readers find T-17 at the start of T-171-….md and no ID there.
	repo.Write(map[string]string{"jackstay.json": strings.Replace(fromReviewConfig, `"T-[0-9]{3,}"`, `"T-[0-9]{2}|T-[0-9]{3}"`, 1)})
	if out, errs, code := call(t, cardsNewCmd, "--from-review", "fix-login", "2", "--finding", "r2-codex-F1"); code != 2 || out != "" ||
		!strings.Contains(errs, "T-171-retry-loses-the-error.md is no card file the card readers find") {
		t.Errorf("a file name the readers do not read: %q %q %d", out, errs, code)
	}
	repo.Write(map[string]string{"jackstay.json": fromReviewConfig})
	if out, errs, code := call(t, cardsNewCmd, "--from-review", "fix-login", "2", "--finding", "r2-codex-F1"); code != 0 ||
		strings.TrimSpace(out) != "docs/tasks/T-171-retry-loses-the-error.md" {
		t.Errorf("no number was spent by the refusals: %q %q %d", out, errs, code)
	}
}

func TestSlugOf(t *testing.T) {
	for title, want := range map[string]string{
		"Lock held across a network call!": "lock-held-across-a-network-call",
		"  ***  ":                          "review-finding",
		strings.Repeat("abcde ", 20):       "abcde-abcde-abcde-abcde-abcde-abcde-abcde-abcde-abcde-abcde",
	} {
		if got := slugOf(title); got != want || !slugPattern.MatchString(got) {
			t.Errorf("slugOf(%q) = %q, want %q", title, got, want)
		}
	}
}
