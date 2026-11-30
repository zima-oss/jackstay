package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/adopt"
	"github.com/zima-oss/jackstay/internal/adopt/templates"
	"github.com/zima-oss/jackstay/internal/cli"
	"github.com/zima-oss/jackstay/internal/config"
)

// jackstay adopts itself first (docs/design/adopt.md section 13): its own checkout, planned with the real
// command table, has nothing to change and no conflict. When a command is added or an item of the
// block changes, this fails until `jst adopt --apply` is run in jackstay's checkout and its AGENTS.md
// committed with the change. The checkout is managed by its pinned release, not by the version being
// built (W-108): the plan is made as that release would make it, so a version bump asks for nothing
// until the configuration that adopts the new release moves the pin.
func TestJackstayIsAdoptedByItself(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	for _, problem := range selfAdoptionProblems(t, root) {
		t.Error(problem)
	}
}

// selfAdoptionProblems plans the adoption of root at its pinned release and names what is left to do.
func selfAdoptionProblems(t *testing.T, root string) []string {
	t.Helper()
	_, loaded, err := config.Load(root, []string{"adopt"})
	if err != nil {
		t.Fatal(err)
	}
	pin, _ := loaded.Section("adopt")["pin"].(string)
	if pin == "" {
		t.Fatal("jackstay.json has no adopt.pin: the release that manages this checkout must be declared (W-108)")
	}
	plan, err := adopt.Make(adopt.Options{Dir: root, WorkingDir: root, Home: t.TempDir(), Has: cli.Has,
		Version: strings.TrimPrefix(pin, "v")})
	if err != nil {
		t.Fatal(err)
	}
	var problems []string
	for _, change := range plan.Changes {
		if isPinOnlyRewrite(root, plan, change) {
			continue
		}
		problems = append(problems, fmt.Sprintf("pending: %s %s: %s (run `jst adopt --apply` in jackstay's checkout and commit the result)", change.ID, change.Path, change.What))
	}
	for _, conflict := range plan.Conflicts {
		problems = append(problems, fmt.Sprintf("conflict: %s: %s", conflict.ID, conflict.What))
	}
	for _, blocker := range plan.Blockers {
		problems = append(problems, fmt.Sprintf("blocker: %s (an adoption at the pin left part way)", blocker))
	}
	return problems
}

// copyAdoptedFiles copies what the plan reads from jackstay's checkout into a temporary project.
func copyAdoptedFiles(t *testing.T) string {
	t.Helper()
	source, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	target := t.TempDir()
	copyTree := func(relative string) {
		err := filepath.WalkDir(filepath.Join(source, relative), func(path string, entry os.DirEntry, walkErr error) error {
			if walkErr != nil || entry.IsDir() {
				return walkErr
			}
			inside, err := filepath.Rel(source, path)
			if err != nil {
				return err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(filepath.Join(target, inside)), 0o755); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(target, inside), data, 0o644)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, relative := range []string{"jackstay.json", "AGENTS.md", "CLAUDE.md", ".claude/settings.json", ".github/workflows"} {
		copyTree(relative)
	}
	return target
}

func rewriteInCopy(t *testing.T, root, relative string, change func(string) string) {
	t.Helper()
	path := filepath.Join(root, relative)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(change(string(data))), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The pin moves in a settings-only pull request; the workflows that carry it follow in the next.
func TestSelfAdoptionAcceptsAPinOnlyWorkflowRewrite(t *testing.T) {
	root := copyAdoptedFiles(t)
	if problems := selfAdoptionProblems(t, root); len(problems) != 0 {
		t.Fatalf("nothing pending, yet: %v", problems)
	}
	rewriteInCopy(t, root, "jackstay.json", func(text string) string {
		return pinPattern.ReplaceAllString(text, `${1}v9.9.9${2}`)
	})
	if problems := selfAdoptionProblems(t, root); len(problems) != 0 {
		t.Fatalf("a rewrite of the pin alone was refused: %v", problems)
	}
}

func TestSelfAdoptionRefusesAnyOtherPendingRewrite(t *testing.T) {
	root := copyAdoptedFiles(t)
	rewriteInCopy(t, root, "jackstay.json", func(text string) string {
		return pinPattern.ReplaceAllString(text, `${1}v9.9.9${2}`)
	})
	// A workflow whose body differs by more than the version, with a header that still matches it.
	rewriteInCopy(t, root, ".github/workflows/card-line.yml", func(text string) string {
		_, body, _ := strings.Cut(text, "\n")
		return templates.Marked("card-line", body+"# something else\n")
	})
	problems := selfAdoptionProblems(t, root)
	if len(problems) != 1 || !strings.Contains(problems[0], "pending: workflow:card-line") {
		t.Fatalf("problems %v, want the card-line rewrite", problems)
	}
}

var pinPattern = regexp.MustCompile(`("pin":\s*")[^"]*(")`)

var pinnedVersionLine = regexp.MustCompile(`(JACKSTAY_VERSION: ")[^"]*(")`)

// isPinOnlyRewrite says a pending workflow rewrite differs from the checked-in file only by the
// pinned version: the JACKSTAY_VERSION value and the header's hash. Moving the pin is a
// settings-only pull request (rule D0 of `jst lint pr`), so that rewrite lands in the next one.
func isPinOnlyRewrite(root string, plan *adopt.Plan, change adopt.Change) bool {
	if !strings.HasPrefix(change.ID, "workflow:") || change.What != "rewrite" {
		return false
	}
	planned, ok := plan.PlannedText(change.Path)
	if !ok {
		return false
	}
	current, err := os.ReadFile(filepath.Join(root, change.Path))
	if err != nil {
		return false
	}
	return withoutPin(string(current)) == withoutPin(planned)
}

func withoutPin(workflow string) string {
	_, body, _ := strings.Cut(workflow, "\n")
	return pinnedVersionLine.ReplaceAllString(body, "${1}${2}")
}
