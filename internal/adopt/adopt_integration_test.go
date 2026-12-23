//go:build integration

package adopt

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/sandbox"
)

// A git work tree with no jackstay.json: the project is the tree's top, and jst adopt starts its jackstay.json.
func TestAGitProjectWithNoJackstayJSONGetsOne(t *testing.T) {
	root := project(t, map[string]string{"src/main.txt": "x\n"})
	if output, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, output)
	}
	options := optionsFor(root)
	options.Dir = filepath.Join(root, "src")
	made := plan(t, options)
	if got := changeIDs(made.Changes); !slices.Equal(got, []string{"agents-block", "claude-md", "hook:guard", "jackstay.json"}) {
		t.Fatalf("changes %v", got)
	}
	if made.Project != filepath.Base(root) {
		t.Fatalf("project %q", made.Project)
	}
	applyTwice(t, options)
	text := read(t, root, "jackstay.json")
	if strings.Contains(text, `"$schema":`) || !strings.Contains(text, `"jackstay_schema": 2`) || !strings.Contains(text, `"project": "`+filepath.Base(root)+`"`) {
		t.Fatalf("a jackstay before 0.6.0 wrote:\n%s", text)
	}
	if err := os.Remove(filepath.Join(root, "jackstay.json")); err != nil {
		t.Fatal(err)
	}
	options.Version = "0.6.0"
	applyTwice(t, options)
	text = read(t, root, "jackstay.json")
	if !strings.Contains(text, `"$schema": "https://raw.githubusercontent.com/zima-oss/jackstay/v0.6.0/schemas/jackstay.schema.json"`) ||
		!strings.Contains(text, `"jackstay_schema": 3`) {
		t.Fatalf("jackstay 0.6.0 wrote:\n%s", text)
	}
	for version, schema := range map[string]string{"0.6.3": "3", "0.7.0": "4"} {
		if err := os.Remove(filepath.Join(root, "jackstay.json")); err != nil {
			t.Fatal(err)
		}
		options.Version = version
		applyTwice(t, options)
		if text = read(t, root, "jackstay.json"); !strings.Contains(text, `"jackstay_schema": `+schema) ||
			!strings.Contains(text, "/v"+version+"/schemas/jackstay.schema.json") {
			t.Fatalf("jackstay %s wrote:\n%s", version, text)
		}
	}
}

func TestAFolderInNoProjectIsAUsageError(t *testing.T) {
	options := optionsFor(t.TempDir())
	if _, err := Make(options); err == nil || !strings.Contains(err.Error(), "in no project") {
		t.Fatalf("got %v", err)
	}
}

// A relative adopt.profile is the main checkout's: from a linked worktree under .claude/worktrees/
// it names the same file, and a --profile given in the worktree is recorded relative to the main
// checkout, so the value is one in every checkout (found when a project adopted 0.5.1).
func TestARecordedProfileIsTheMainCheckoutsInALinkedWorktree(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	exampleProfile(t, filepath.Join(top, "hub"), `{}`, nil)
	main := filepath.Join(top, "main")
	recorded := "../hub/profiles/profile.json"
	writeFiles(t, main, map[string]string{
		"jackstay.json": `{"jackstay_schema": 2, "project": "p", "adopt": {"profile": "` + recorded + `"}}`,
		".gitignore":    ".claude/worktrees/\n",
	})
	worktree := filepath.Join(main, ".claude", "worktrees", "x")
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "-A"}, {"commit", "-q", "-m", "start"},
		{"worktree", "add", "-q", "-b", "x", worktree}} {
		command := exec.Command("git", append([]string{"-C", main}, args...)...)
		command.Env = append(command.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, output)
		}
	}
	for _, folder := range []string{main, worktree} {
		made := plan(t, optionsFor(folder))
		if made.ProfileName != "ours" || made.Profile != recorded {
			t.Fatalf("%s: profile %q named %q", folder, made.Profile, made.ProfileName)
		}
	}
	given := optionsFor(worktree)
	given.Profile = filepath.Join("..", "..", "..", "..", "hub", "profiles", "profile.json")
	if made := plan(t, given); made.Profile != recorded {
		t.Fatalf("a --profile given in the worktree recorded as %q, not %q", made.Profile, recorded)
	}
	// --block reads the same profile: recorded, and given in the worktree.
	for _, options := range []Options{optionsFor(worktree), given} {
		text, err := BlockOf(options)
		if err != nil || !strings.Contains(text, "Our rule.") {
			t.Fatalf("--block in the worktree (profile %q): %v\n%s", options.Profile, err, text)
		}
	}
}

// In a linked worktree, presets are chosen also by the main checkout's folders: the git-ignored
// agent folders are only there, and tidy reads the classes from there.
func TestPresetsInALinkedWorktreeSeeTheMainCheckout(t *testing.T) {
	saved := hostOS
	t.Cleanup(func() { hostOS = saved })
	hostOS = "linux"
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("JACKSTAY_HOME", t.TempDir())
	main := filepath.Join(top, "main")
	writeFiles(t, main, map[string]string{
		".gitignore":      ".claude/worktrees/\n.omc/\n.omx/\n",
		".omc/notepad.md": "x",
		".omx/state":      "x",
		"README.md":       "x\n",
	})
	worktree := filepath.Join(main, ".claude", "worktrees", "x")
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "-A"}, {"commit", "-q", "-m", "start"},
		{"worktree", "add", "-q", "-b", "x", worktree}} {
		command := exec.Command("git", append([]string{"-C", main}, args...)...)
		command.Env = append(command.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, output)
		}
	}
	options := optionsFor(worktree)
	options.Version = "0.7.2"
	applyTwice(t, options)
	text := strings.Join(strings.Fields(read(t, worktree, "jackstay.json")), "")
	if want := `"extends":["jackstay:agents/claude@1","jackstay:agents/omc@1","jackstay:agents/omx@1"]`; !strings.Contains(text, want) {
		t.Errorf("%s not in:\n%s", want, text)
	}
}

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// An apply ends by naming `jst setup` while Claude Code's sandbox is on and may not write what jst needs
// in the project, and writes no local settings itself.
func TestAnApplyNamesTheSandboxRepairWhileItIsNeeded(t *testing.T) {
	root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema": 2, "project": "p"}`})
	if output, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, output)
	}
	account, local := filepath.Join(t.TempDir(), "settings.json"), filepath.Join(root, ".claude", "settings.local.json")
	saved := sandbox.AccountSettings
	t.Cleanup(func() { sandbox.AccountSettings = saved })
	sandbox.AccountSettings = func() string { return account }
	apply := func() string {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if code := Run([]string{"--apply", "--autonomy", "prepare", root}, strings.NewReader(""), &stdout, &stderr); code != 0 {
			t.Fatalf("exit %d: %s%s", code, stdout.String(), stderr.String())
		}
		return stdout.String()
	}
	if said := apply(); strings.Contains(said, "jst setup") {
		t.Fatalf("the sandbox is off:\n%s", said)
	}
	if err := os.WriteFile(account, []byte(`{"sandbox": {"enabled": true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if said := apply(); !strings.Contains(said, "`jst setup`, run in this project outside the sandbox") || !strings.Contains(said, local) {
		t.Fatalf("the repair is not named:\n%s", said)
	}
	if _, err := os.Lstat(local); err == nil {
		t.Fatal("adopt wrote the local settings")
	}
	if err := os.WriteFile(local, []byte(`{"sandbox": {"filesystem": {"allowWrite": ["`+os.Getenv("JACKSTAY_HOME")+`", "`+root+`/.git/jackstay"]}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if said := apply(); strings.Contains(said, "jst setup") {
		t.Fatalf("the grants are there:\n%s", said)
	}
}
