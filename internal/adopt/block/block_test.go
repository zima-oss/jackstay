package block

import (
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite the golden files")

func everyCommand(string) bool { return true }

var everySection = map[string]any{
	"jackstay_schema": 3, "project": "sample",
	"lock":     map[string]any{"enabled": true},
	"guard":    map[string]any{"rules": map[string]any{}},
	"github":   map[string]any{"account": "someone"},
	"cards":    map[string]any{"unit": "pr", "branch": "trunk", "series": "S", "template": "docs/card.md"},
	"ids":      map[string]any{"S": map[string]any{}},
	"records":  map[string]any{"S": map[string]any{}},
	"changes":  map[string]any{},
	"release":  map[string]any{},
	"review":   map[string]any{},
	"receipts": map[string]any{},
	"adopt":    map[string]any{},
	"chat":     map[string]any{"enabled": true, "codex_bridge": map[string]any{"enabled": true}, "claude_code": map[string]any{"enabled": true}},
	"land":     map[string]any{"autonomy": "merge-when-green"},
	"test": map[string]any{"scopes": map[string]any{"gate": map[string]any{}, "quick": map[string]any{},
		"x-unit": map[string]any{"run": []any{"swift", "test"}, "focus": []any{"--filter", "{pattern}"}}},
		"selection": map[string]any{"order": []string{"quick", "gate"}}},
}

// splitScopes are scopes CI covers on Linux and macOS, x-build through x-go's deps.
func splitScopes() map[string]any {
	return map[string]any{
		"x-build": map[string]any{"run": []any{"just", "build"}},
		"x-go":    map[string]any{"run": []any{"just", "go"}, "deps": []any{"x-build"}, "ci": []any{"linux"}},
		"x-docs":  map[string]any{"run": []any{"just", "docs"}, "ci": []any{"linux"}},
		"x-ui":    map[string]any{"run": []any{"just", "ui"}, "ci": []any{"darwin", "linux"}},
		"x-ios":   map[string]any{"run": []any{"just", "ios"}, "deps": []any{"x-build"}, "systems": []any{"darwin"}},
		"gate":    map[string]any{"deps": []any{"x-docs", "x-go", "x-ui", "x-ios"}}}
}

func TestTheBlockGolden(t *testing.T) {
	cases := map[string]Inputs{
		"every-section": {Config: everySection, Has: everyCommand},
		"land-prepare": {Config: map[string]any{"jackstay_schema": 3, "github": map[string]any{"account": "someone"},
			"land": map[string]any{"autonomy": "prepare"}}, Has: everyCommand},
		// land.alone names path sets: a refused batch is landed slice by slice, in either mode.
		"land-alone-green": {Config: map[string]any{"jackstay_schema": 6, "github": map[string]any{"account": "someone"},
			"paths": map[string]any{"sets": map[string]any{"ci": []any{".github/**"}}},
			"land":  map[string]any{"autonomy": "merge-when-green", "alone": []any{"ci"}}}, Has: everyCommand},
		"land-alone-prepare": {Config: map[string]any{"jackstay_schema": 6, "github": map[string]any{"account": "someone"},
			"paths": map[string]any{"sets": map[string]any{"ci": []any{".github/**"}}},
			"land":  map[string]any{"autonomy": "prepare", "alone": []any{"ci"}}}, Has: everyCommand},
		"lock-repository": {Config: map[string]any{"jackstay_schema": 3, "lock": map[string]any{"enabled": true, "scope": "repository"}},
			Has: everyCommand},
		// The Card line's judge follows cards.unit: here each commit carries one, above the description.
		"cards-commit": {Config: map[string]any{"jackstay_schema": 3, "cards": map[string]any{"unit": "commit", "branch": "trunk"}},
			Has: everyCommand},
		"no-section": {Config: map[string]any{"jackstay_schema": 1, "project": "bare"}, Has: everyCommand},
		// CI covers x-build as x-go's dep; `jst test changed` is named only with a selection.
		"test-split": {Config: map[string]any{"jackstay_schema": 3, "test": map[string]any{"scopes": splitScopes(),
			"selection": map[string]any{"order": []any{"gate"}}}}, Has: everyCommand},
		"test-split-no-selection": {Config: map[string]any{"jackstay_schema": 3, "test": map[string]any{"scopes": splitScopes()}},
			Has: everyCommand},
		"scopes-no-gate": {Config: map[string]any{"test": map[string]any{"scopes": map[string]any{"quick": map[string]any{}}}},
			Has: everyCommand},
		// The top scope is the last of the order, x-all here; no scope is named gate.
		"selection-top": {Config: map[string]any{"jackstay_schema": 5, "test": map[string]any{
			"scopes": map[string]any{"x-docs": map[string]any{}, "x-all": map[string]any{}},
			"selection": map[string]any{"order": []any{"x-docs", "x-all"},
				"rules": []any{map[string]any{"glob": "docs/**", "scope": "x-docs"}}}}}, Has: everyCommand},
		// A scope named gate below the top: the advice names the top.
		"selection-gate-below-top": {Config: map[string]any{"jackstay_schema": 5, "test": map[string]any{
			"scopes":    map[string]any{"gate": map[string]any{}, "x-all": map[string]any{}},
			"selection": map[string]any{"order": []any{"gate", "x-all"}}}}, Has: everyCommand},
		"profile": {Config: everySection, Has: everyCommand,
			Rules: []string{"`just gate` is the gate.", "Ask before merging."}, LeaveOut: []string{"owner", "review"}},
	}
	for name, inputs := range cases {
		t.Run(name, func(t *testing.T) {
			got := Render(inputs)
			path := filepath.Join("testdata", name+".md")
			if *update {
				if err := os.WriteFile(path, []byte(got), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path) // #nosec G304 -- the test's own golden file
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Fatalf("%s differs from the golden file (go test -run TestTheBlockGolden -update):\n%s", path, got)
			}
		})
	}
}

func TestAnItemNamingACommandThisJackstayLacksIsLeftOut(t *testing.T) {
	withoutLog := func(command string) bool { return command != "log" }
	if text := Render(Inputs{Config: everySection, Has: withoutLog}); strings.Contains(text, "jst log") {
		t.Fatal("the block names `jst log`, which this jackstay does not have")
	}
	if text := Render(Inputs{Config: everySection, Has: everyCommand}); !strings.Contains(text, "jst log") {
		t.Fatal("with `jst log` and `jst stats` present, their item is missing")
	}
}

func TestEveryItemIsPrintedForSomeConfig(t *testing.T) {
	text := Render(Inputs{Config: everySection, Has: everyCommand})
	for _, word := range []string{"jst test gate", "jst wait", "jst bg", "jst lock", "jst start", "jst discard", "the guard refuses",
		"jst land --title", "jst checks run-wait", "jst review", "jst lint pr", "jst id next", "jst new", "jst changes new", "jst release prepare",
		"jst log", "jst status", "jst brief save", "jst receipts export", "jst profile export", "jst owner", "jst adopt --plan",
		"jst setup --plan", "jst setup --chat", "returns in jackstay 1", "jst hook claude", "jst test plan changed", "jst cards new --from-review",
		"jst cards show ID", "jst cards next", "jst stage show STAGE"} {
		if !strings.Contains(text, word) {
			t.Errorf("the block lacks %q", word)
		}
	}
	if len(ItemIDs()) != len(items) {
		t.Fatal("ItemIDs")
	}
}

// The block is a reference of commands: no item prescribes an order of work, how a harness makes
// its worktrees, or what a card's branch is for.
func TestTheBlockPrescribesNoOrderOfWork(t *testing.T) {
	order := regexp.MustCompile(`(?i)work for a card|starts with|work there|files the rounds under|ask the owner to run|to start|next step|` +
		`after a compaction|as their branches have them|, then in its worktree|once per slice|then land|land the batch with|instead of .git worktree|before pushing`)
	text := strings.Join(strings.Fields(Render(Inputs{Config: everySection, Has: everyCommand})), " ")
	commit := Render(Inputs{Config: map[string]any{"cards": map[string]any{"unit": "commit"}}, Has: everyCommand})
	for unit, block := range map[string]string{"pr": text, "commit": strings.Join(strings.Fields(commit), " ")} {
		if found := order.FindAllString(block, -1); len(found) > 0 {
			t.Errorf("unit %s: the block prescribes: %q", unit, found)
		}
	}
	if !strings.Contains(strings.ToLower(text), "never rebase a slice that is in a batch") {
		t.Error("the batch item lost its rebase constraint")
	}
}

// In a `pr` project a branch's commits carry no Card line, so `jst lint range` fails there by
// design: the block names `jst lint pr` for that unit, and the range only where commits carry it.
func TestTheCardsItemNamesTheJudgeOfItsUnit(t *testing.T) {
	for unit, want := range map[string][2]string{
		"pr":     {"`jst lint pr` judges", "jst lint range"},
		"commit": {"`jst lint range origin/trunk..HEAD` judges", "jst lint pr"},
	} {
		text := Render(Inputs{Config: map[string]any{"cards": map[string]any{"unit": unit, "branch": "trunk"}}, Has: everyCommand})
		if !strings.Contains(text, want[0]) || strings.Contains(text, want[1]) {
			t.Errorf("unit %s: want %q and no %q in:\n%s", unit, want[0], want[1], text)
		}
	}
}

func TestTheLandItemFollowsAutonomy(t *testing.T) {
	render := func(autonomy string) string {
		config := map[string]any{"land": map[string]any{"autonomy": autonomy}}
		return Render(Inputs{Config: config, Has: everyCommand})
	}
	if text := render("merge-when-green"); !strings.Contains(text, "waits for the required\n  checks and merges") {
		t.Fatalf("merge-when-green does not say the agent merges:\n%s", text)
	}
	if text := render("prepare"); !strings.Contains(text, "a person merges") || strings.Contains(text, "checks and merges") {
		t.Fatalf("prepare does not say a person merges:\n%s", text)
	}
	if text := Render(Inputs{Config: map[string]any{}, Has: everyCommand}); strings.Contains(text, "jst land") {
		t.Fatal("a project without a land section is told about `jst land`")
	}
}

func lines(text string) []string { return strings.Split(text, "\n") }

func TestLocateFindsAMarkedBlockAndWhetherItWasEdited(t *testing.T) {
	body := "## jackstay\n\n- an item\n"
	text := "# Title\n\nintro\n\n" + Marked(body) + "\n## Next\n"
	found := Locate(lines(text))
	if found.Kind != Current || !found.Intact || found.Body != body || found.Start != 4 || found.Stop != 8 {
		t.Fatalf("got %+v", found)
	}
	edited := strings.Replace(text, "an item", "an item, edited", 1)
	if found := Locate(lines(edited)); found.Kind != Current || found.Intact {
		t.Fatalf("an edit was not seen: %+v", found)
	}
}

func TestLocateRefusesMarkersThatMakeNoBlock(t *testing.T) {
	body := "x\n"
	for name, text := range map[string]string{
		"two begins":   Begin(body) + "\n" + Begin(body) + "\n" + End + "\n",
		"end first":    End + "\n" + Begin(body) + "\n",
		"begin no end": Begin(body) + "\nx\n",
	} {
		if found := Locate(lines(text)); found.Kind != Malformed {
			t.Errorf("%s: got %+v", name, found)
		}
	}
	if found := Locate(lines("# nothing here\n")); found.Kind != None {
		t.Fatalf("got %+v", found)
	}
}

// The discard item promises an undo only when the project keeps what it drops (trash.keep on).
func TestTheDiscardItemFollowsTrashKeep(t *testing.T) {
	off := Render(Inputs{Config: map[string]any{}, Has: everyCommand})
	if !strings.Contains(off, "it drops the changes and logs it") || strings.Contains(off, "trash restore") {
		t.Fatalf("keep off:\n%s", off)
	}
	on := Render(Inputs{Config: map[string]any{"trash": map[string]any{"keep": "on"}}, Has: everyCommand})
	if !strings.Contains(on, "`jst trash restore` brings the changes back") {
		t.Fatalf("keep on:\n%s", on)
	}
}

// The out item appears only with output shortening on, and says what its mode does.
func TestTheOutItemFollowsGuardOutput(t *testing.T) {
	if text := Render(Inputs{Config: everySection, Has: everyCommand}); strings.Contains(text, "jst out") {
		t.Fatalf("without guard.output:\n%s", text)
	}
	hint := Render(Inputs{Config: map[string]any{"guard": map[string]any{"output": map[string]any{"mode": "hint"}}}, Has: everyCommand})
	if !strings.Contains(hint, "the guard warns of a command that may print more than 8 KiB") {
		t.Fatalf("hint:\n%s", hint)
	}
	rewrite := Render(Inputs{Config: map[string]any{"guard": map[string]any{"output": map[string]any{"mode": "rewrite", "limit_kb": float64(16)}}},
		Has: everyCommand})
	if !strings.Contains(rewrite, "more than 16 KiB runs as\n  `jst out -- COMMAND`") || !strings.Contains(rewrite, "jst out show ID --lines A-B") {
		t.Fatalf("rewrite:\n%s", rewrite)
	}
}
