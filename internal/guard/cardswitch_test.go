package guard

import (
	"strings"
	"testing"
)

// card-worktree-switch: a branch made by git in a checkout whose branch is bound to a card is
// hinted at with `jst start NAME --card ID --here`; a checkout with no binding is told nothing, and
// the rule's level is the project's to set.
func TestCardWorktreeSwitchHintsInABoundCheckoutOnly(t *testing.T) {
	folder := realFolder(t)
	gitIn(t, folder, "init", "-q", "-b", "main")
	gitIn(t, folder, "commit", "-q", "--allow-empty", "-m", "first")
	gitIn(t, folder, "switch", "-q", "-c", "work")
	gitIn(t, folder, "config", "branch.work.jstCard", "T-1,T-2")
	settings := Settings{Folder: folder, Home: "/Users/someone", Git: testGit(), Deadline: testBudget}
	for _, command := range []string{"git switch -c next", "git switch --create next main", "git switch --create=next",
		"git checkout -b next", "git -C " + folder + " checkout -q -b next main"} {
		decision := Decide(command, settings)
		if len(decision.Findings) != 0 || len(decision.Warned) != 1 || decision.Warned[0].Rule != hintCardSwitch {
			t.Fatalf("%q: %+v", command, decision)
		}
		if found := decision.Warned[0]; !strings.Contains(found.Instead, "`jst start next --card ID --here`") ||
			!strings.Contains(found.Why, "branch work is work for T-1, T-2") {
			t.Errorf("%q: %+v", command, found)
		}
	}
	for _, command := range []string{"git switch main", "git checkout main", "git switch --detach", "git switch -c", "git switch -h"} {
		if decision := Decide(command, settings); len(decision.Warned)+len(decision.Findings) != 0 {
			t.Errorf("%q: %+v", command, decision)
		}
	}

	settings.Guard = map[string]any{"rules": withLevel(nil, hintCardSwitch, "off")}
	if decision := Decide("git switch -c next", settings); len(decision.Warned)+len(decision.Findings) != 0 {
		t.Errorf("off: %+v", decision)
	}
	settings.Guard = map[string]any{"rules": withLevel(nil, hintCardSwitch, "refuse")}
	if got := Decide("git switch -c next", settings).Rules(); len(got) != 1 || got[0] != hintCardSwitch {
		t.Errorf("refuse: %v", got)
	}

	settings.Guard = nil
	gitIn(t, folder, "config", "--unset", "branch.work.jstCard")
	if decision := Decide("git switch -c next", settings); len(decision.Warned)+len(decision.Findings) != 0 {
		t.Errorf("unbound: %+v", decision)
	}
}

// Through the hook, as Claude Code calls it: the project's jackstay.json sets the level.
func TestCardWorktreeSwitchThroughTheHook(t *testing.T) {
	folder := realFolder(t)
	gitIn(t, folder, "init", "-q", "-b", "main")
	gitIn(t, folder, "commit", "-q", "--allow-empty", "-m", "first")
	gitIn(t, folder, "switch", "-q", "-c", "work")
	gitIn(t, folder, "config", "branch.work.jstCard", "T-1")
	out, _ := runHook(t, t.TempDir(), bashCall("git switch -c next", folder), "")
	specific, _ := out["hookSpecificOutput"].(map[string]any)
	if context, _ := specific["additionalContext"].(string); !strings.Contains(context, "["+hintCardSwitch+"]") || decisionOf(out) == "deny" {
		t.Fatalf("default: %v", out)
	}
	writeConfig(t, folder, `{"jackstay_schema": 6, "guard": {"rules": {"`+hintCardSwitch+`": {"level": "off"}}}}`)
	out, _ = runHook(t, t.TempDir(), bashCall("git switch -c next", folder), "")
	specific, _ = out["hookSpecificOutput"].(map[string]any)
	if context, _ := specific["additionalContext"].(string); strings.Contains(context, hintCardSwitch) {
		t.Fatalf("off: %v", out)
	}
}
