package guard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/telemetry"
	"github.com/zima-oss/jackstay/internal/telemetry/telemetrytest"
)

// outputProject is a project folder whose jackstay.json sets guard (schema 6), with a 4 KiB
// big.txt, a small.txt and a folder src.
func outputProject(t *testing.T, guard string) string {
	t.Helper()
	folder := realFolder(t)
	writeConfig(t, folder, `{"jackstay_schema": 6, "guard": `+guard+`}`)
	for name, size := range map[string]int{"big.txt": 4096, "small.txt": 10} {
		if err := os.WriteFile(filepath.Join(folder, name), []byte(strings.Repeat("x\n", size/2)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(folder, "src"), 0o700); err != nil {
		t.Fatal(err)
	}
	return folder
}

// warnedOf runs the hook on a command and gives the rules it warned of and its hookSpecificOutput.
func warnedOf(t *testing.T, home, command, folder string) (map[string]any, string) {
	t.Helper()
	out, _ := runHook(t, home, bashCall(command, folder), "")
	specific, _ := out["hookSpecificOutput"].(map[string]any)
	context, _ := specific["additionalContext"].(string)
	return specific, context
}

// Without guard.output the guard says nothing of a large output: the answer is what it was.
func TestNoGuardOutputNoHint(t *testing.T) {
	folder := outputProject(t, `{}`)
	for _, command := range []string{"cat big.txt", "git log", "grep -rn x"} {
		if out, _ := runHook(t, t.TempDir(), bashCall(command, folder), ""); out != nil {
			t.Errorf("%s: %v", command, out)
		}
	}
}

func TestLargeOutputHint(t *testing.T) {
	folder := outputProject(t, `{"output": {"mode": "hint", "limit_kb": 1}}`)
	for command, hinted := range map[string]bool{
		"cat big.txt":                 true,
		"cat small.txt big.txt":       true,
		"sed s/x/y/ big.txt":          true,
		"grep -rn needle":             true,
		"grep -r needle .":            true,
		"rg needle":                   true,
		"git log":                     true,
		"git --no-pager show HEAD":    true,
		"git diff":                    true,
		"cat small.txt":               false,
		"sed -n 1,40p big.txt":        false,
		"sed -i s/x/y/ big.txt":       false,
		"cat big.txt | head -n 5":     false,
		"cat big.txt > copy.txt":      false,
		"cat big.txt && ls":           false,
		"(cat big.txt)":               false,
		"A=1 cat big.txt":             false,
		"cat \"$FILE\"":               false,
		"grep -rn needle src":         false,
		"grep -rl needle":             false,
		"grep -rc needle .":           false,
		"grep -rn -m 3 needle":        false,
		"grep -n needle big.txt":      false,
		"rg --files-with-matches x":   false,
		"git log -n 20":               false,
		"git log -5":                  false,
		"git log --stat":              false,
		"git show --name-only HEAD":   false,
		"git log -- big.txt":          false,
		"git log big.txt":             false,
		"git show HEAD:big.txt":       false,
		"git status":                  false,
		"jst out -- cat big.txt":      false,
		"head -n 100 big.txt":         false,
		"git log --oneline -n 50 src": false,
	} {
		specific, context := warnedOf(t, t.TempDir(), command, folder)
		if got := strings.Contains(context, "["+config.LargeOutputRule+"]"); got != hinted {
			t.Errorf("%s: hinted %v, want %v (%q)", command, got, hinted, context)
		}
		if specific["permissionDecision"] != nil || specific["updatedInput"] != nil {
			t.Errorf("%s: %v", command, specific)
		}
	}
	_, context := warnedOf(t, t.TempDir(), "cat big.txt", folder)
	if !strings.Contains(context, "more than the project's output limit (1 KiB)") || !strings.Contains(context, "`sed -n 1,200p big.txt`") {
		t.Errorf("the hint: %q", context)
	}
	quiet := outputProject(t, `{"output": {"mode": "hint", "limit_kb": 1}, "rules": {"large-output": {"level": "off"}}}`)
	if _, context := warnedOf(t, t.TempDir(), "cat big.txt", quiet); context != "" {
		t.Errorf("level off: %q", context)
	}
}

func TestLargeOutputRewrite(t *testing.T) {
	folder := outputProject(t, `{"output": {"mode": "rewrite"}}`)
	home := t.TempDir()
	call := bashCall("git log", folder)
	call["tool_input"].(map[string]any)["description"] = "Show history"
	out, _ := runHook(t, home, call, "")
	specific, _ := out["hookSpecificOutput"].(map[string]any)
	updated, _ := specific["updatedInput"].(map[string]any)
	if updated["command"] != "jst out -- git log" || updated["description"] != "Show history" {
		t.Fatalf("updatedInput: %v", out)
	}
	if _, decided := specific["permissionDecision"]; decided || specific["hookEventName"] != "PreToolUse" {
		t.Fatalf("a permission decision, or no event name: %v", specific)
	}
	if context, _ := specific["additionalContext"].(string); !strings.Contains(context, "jst out show ID --lines A-B") {
		t.Errorf("the agent is not told: %q", context)
	}
	var noted bool
	for _, span := range telemetrytest.Named(telemetrytest.Spans(t, home), "jst guard") {
		for _, event := range span.Events {
			noted = noted || event.Name == telemetry.EventOutRewrite
		}
	}
	if !noted {
		t.Error("the rewrite is not in the journal")
	}
	for _, command := range []string{"git log | head", "git log && ls", "git log > log.txt", "(git log)", "git log &",
		"git log -n 5", "cat small.txt", "git reset --hard"} {
		out, _ := runHook(t, t.TempDir(), bashCall(command, folder), "")
		specific, _ := out["hookSpecificOutput"].(map[string]any)
		if specific["updatedInput"] != nil {
			t.Errorf("%s rewritten: %v", command, specific)
		}
	}
	// A leading comment stays before the command, so the command is what jst out runs (r1-codex-F5).
	for command, want := range map[string]string{
		"# inspect history\ngit log": "# inspect history\njst out -- git log",
		"git log # all of it":        "jst out -- git log # all of it",
		"  git log":                  "jst out -- git log",
	} {
		out, _ := runHook(t, t.TempDir(), bashCall(command, folder), "")
		specific, _ := out["hookSpecificOutput"].(map[string]any)
		updated, _ := specific["updatedInput"].(map[string]any)
		if updated["command"] != want {
			t.Errorf("%q rewritten as %v, want %q", command, updated["command"], want)
		}
	}
	// In mode rewrite the hint is not given: the rewrite is the answer.
	if _, context := warnedOf(t, t.TempDir(), "cat big.txt", folder); strings.Contains(context, "["+config.LargeOutputRule+"]") {
		t.Errorf("a hint in mode rewrite: %q", context)
	}
}

// A hint is a warned decision with the rule large-output in the journal.
func TestLargeOutputHintIsInTheJournal(t *testing.T) {
	folder := outputProject(t, `{"output": {"mode": "hint", "limit_kb": 1}}`)
	home := t.TempDir()
	runHook(t, home, bashCall("cat big.txt", folder), "")
	records := readLog(t, home)
	if len(records) != 1 || records[0]["event"] != "warned" || records[0]["rule"] != config.LargeOutputRule {
		t.Fatalf("journal: %v", records)
	}
}
