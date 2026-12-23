package doctor

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/zima-oss/jackstay/internal/adopt"
	"github.com/zima-oss/jackstay/internal/choices"
	"github.com/zima-oss/jackstay/internal/clonestate"
	"github.com/zima-oss/jackstay/internal/sandbox"
)

const setupUsage = "usage: jst setup [--plan] [--json] [--chat] [--prefix DIR] | jst setup --yes --select path|sandbox [--prefix DIR] | jst setup --autonomy MODE | jst setup --reviewer WHO"

const setupHelp = setupUsage + `

Plan repairs from doctor findings. Available repairs add the installed bin folder to a supported
POSIX shell profile, and let Claude Code's sandbox, where it is on, write only the folders jst
writes from it: of the jackstay home the journal, the lock, chat, jobs, the brief, the trash and
this project's ids and known clones, and this clone's .git/jackstay. Evidence (receipts, review
rounds, the run log) stays read-only to the sandbox; jst test and jst review run outside it.

The sandbox repair is per project: run it once in each clone, from any folder or worktree of it.
It writes .claude/settings.local.json of the clone's main checkout, replacing an entry there that
names the whole home, and adds that file to .git/info/exclude when git does not ignore it. It
refuses a file git tracks. It never writes ~/.claude/settings.json and never turns the sandbox on.
  --plan          print the plan without changing files (also the nonterminal default)
  --json          print the plan as JSON; implies --plan
  --prefix DIR    inspect an install under DIR (default: this binary's own prefix)
  --chat          show session chat and agent-engine setup steps
  --yes           apply only explicitly selected repair IDs; requires --select
  --select ID     select path or sandbox; repeat to select both
  --autonomy MODE keep merge-when-green or prepare as this machine's answer to who merges
  --reviewer WHO  keep codex, claude-code or codex,claude-code as this machine's reviewer

Once per machine, a terminal is also asked who merges a project's changes (the agent when the
required checks pass, or a person) and which reviewer runs jst review (Codex recommended).
` + "`jst adopt`" + ` offers these answers first; the project's jackstay.json decides.

Mail steps report detected engines and their current integration limits. They are guidance only;
setup does not install an unverified bridge or claim active-turn delivery. Without options, a
terminal offers apply, show and skip. An existing profile is copied to a unique backup beside it
before replacement, an existing settings file to one in .git/info; it keeps its keys in order. A profile
or settings file that is a symbolic link is named and left for the owner, as are unsupported
shells and conflicting profiles. Open a new shell after applying a PATH repair.

exit: 0 planned or applied; 1 an applicable repair failed; 2 the request is wrong.

example: jst setup --plan --json
`

// SetupItem is a doctor finding and the action, if jackstay can safely apply one.
type SetupItem struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Text   string `json:"text"`
	Fix    string `json:"fix"`
	Path   string `json:"path,omitempty"`
	Add    string `json:"add,omitempty"`
	Diff   string `json:"diff,omitempty"`
	// edit is a sandbox repair's change of the settings, and exclude its change of the clone's
	// info/exclude (nil for none).
	edit    fileEdit
	exclude *fileEdit
	// grants are the paths a sandbox repair makes before it writes the settings.
	grants []string
	// clone is the clone setup runs in, added to the known clones of stateHome when the sandbox
	// repair is applied.
	stateHome string
	clone     clonestate.Clone
}

// fileEdit is the planned change of one file: its content and mode when planned (none when it is
// absent), and its content after.
type fileEdit struct {
	path                  string
	original, replacement []byte
	mode                  os.FileMode
}

// SetupPlan retains doctor's manual findings; setup never guesses repairs for them.
type SetupPlan struct {
	Items []SetupItem `json:"items"`
}

func checkPath(report *Report, inputs Inputs) {
	if !inputs.CheckPath {
		return
	}
	installed := filepath.Join(inputs.Prefix, "bin", "jst")
	if sameExecutableFolder(inputs.ActiveJst, installed) {
		report.Facts["path_jst"] = inputs.ActiveJst
		return
	}
	active := "no jst on PATH"
	if inputs.ActiveJst != "" {
		active = inputs.ActiveJst + " comes first on PATH"
	}
	report.problem("path-not-first", active+"; this install is "+installed+".",
		"put "+filepath.Join(inputs.Prefix, "bin")+" first on PATH in your shell profile; `jst setup --plan` shows an applicable repair")
}

func sameExecutableFolder(active, installed string) bool {
	if active == "" || filepath.Base(active) != "jst" {
		return false
	}
	activeFolder, activeErr := filepath.EvalSymlinks(filepath.Dir(active))
	installedFolder, installedErr := filepath.EvalSymlinks(filepath.Dir(installed))
	return activeErr == nil && installedErr == nil && activeFolder == installedFolder
}

func shellProfile(home, shell string) string {
	return shellProfileForOS(home, shell, runtime.GOOS)
}

func shellProfileForOS(home, shell, operatingSystem string) string {
	switch filepath.Base(shell) {
	case "zsh":
		return filepath.Join(home, ".zshrc")
	case "bash":
		if operatingSystem == "darwin" {
			for _, name := range []string{".bash_profile", ".bash_login", ".profile"} {
				path := filepath.Join(home, name)
				if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
					return path
				}
			}
			return filepath.Join(home, ".bash_profile")
		}
		return filepath.Join(home, ".bashrc")
	case "sh", "dash", "ksh":
		return filepath.Join(home, ".profile")
	default:
		return ""
	}
}

func quotedShellWord(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

func planSetup(report Report, home, shell string) SetupPlan {
	plan := SetupPlan{Items: []SetupItem{}}
	sandboxPlanned := false
	for _, finding := range report.Problems {
		item := SetupItem{ID: finding.Kind, Status: "manual", Text: finding.Text, Fix: finding.Fix}
		if finding.Kind == "path-not-first" {
			item.ID = "path"
			item.Path = shellProfile(home, shell)
			if item.Path != "" {
				prefix, _ := report.Facts["prefix"].(string)
				launcher := filepath.Join(prefix, "bin", "jst")
				launcherInfo, launcherErr := os.Stat(launcher)
				if launcherErr != nil || !launcherInfo.Mode().IsRegular() || launcherInfo.Mode().Perm()&0o111 == 0 {
					item.Fix = "repair the installed jst launcher before changing PATH: " + launcher
					plan.Items = append(plan.Items, item)
					continue
				}
				item.Add = "export PATH=" + quotedShellWord(filepath.Join(prefix, "bin")) + ":\"$PATH\""
				item.Status = "ready"
				item.Fix = "append the shown line to " + item.Path + "; open a new shell"
				if content, _, err := readProfile(item.Path); err != nil {
					item.Status = "manual"
					item.Fix = "inspect " + item.Path + ": " + err.Error()
				} else if bytes.Contains(content, []byte("# jackstay setup: PATH\n"+item.Add+"\n")) {
					item.Status = "done"
					item.Fix = "this profile already has the PATH entry; open a new shell"
				} else if bytes.Contains(content, []byte("# jackstay setup: PATH")) {
					item.Status = "manual"
					item.Fix = "this profile has a different jackstay PATH entry; inspect it"
				}
			} else {
				item.Fix = "put the install's bin folder first on PATH in your shell's configuration"
			}
		}
		if finding.Kind == "sandbox-blocks-state" || finding.Kind == "sandbox-blocks-clone-state" || finding.Kind == "sandbox-writes-evidence" {
			if sandboxPlanned {
				continue
			}
			sandboxPlanned = true
			item = planSandbox(report, finding)
		}
		plan.Items = append(plan.Items, item)
	}
	return plan
}

// planSandbox is the one sandbox repair for doctor's sandbox findings: the project's local settings
// get the grants (sandbox.Scope.Grants) and lose entries naming the whole jackstay home.
func planSandbox(report Report, finding Finding) SetupItem {
	scope := report.sandbox
	item := SetupItem{ID: "sandbox", Status: "manual", Text: finding.Text, Fix: finding.Fix, Path: scope.Local}
	if !scope.InProject() {
		return item
	}
	refused := func(err error) SetupItem {
		item.Fix = finding.Fix + "; setup cannot apply it: " + err.Error()
		return item
	}
	folder := filepath.Dir(item.Path)
	if info, err := os.Lstat(folder); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return refused(fmt.Errorf("%s is a symbolic link: setup does not write through a link", folder))
	}
	original, mode, err := readProfile(item.Path)
	if err != nil {
		return refused(err)
	}
	replacement, change, err := scope.Prepare(original)
	if errors.Is(err, sandbox.ErrNothingToChange) {
		return item
	}
	if err != nil {
		return refused(err)
	}
	exclude, err := planExclude(report.clone)
	if err != nil {
		return refused(err)
	}
	item.Status = "ready"
	item.Text = "let Claude Code's sandbox, in this project's sessions, write only the jackstay folders jst writes from it (the journal, " +
		"the lock, chat, jobs, the brief, the trash, this project's ids and known clones, this clone's folder); receipts, review " +
		"rounds and the run log stay read-only there, so `jst test` and `jst review`, which record them, run outside the sandbox"
	item.Fix = "change sandbox.filesystem.allowWrite in " + item.Path
	item.Add = strings.Join(change.Added, "\n")
	item.Diff = sandboxDiff(item.Path, change)
	if exclude != nil {
		item.Fix += "; add " + excludeLine + " to " + exclude.path + ", since git does not ignore that file yet"
		item.Diff += fmt.Sprintf("  --- %s\n  +++ %s\n  +%s\n", exclude.path, exclude.path, excludeLine)
	}
	if len(change.Kept) > 0 {
		item.Fix += "; still lets the sandbox write evidence: narrow " + strings.Join(change.Kept, ", ") + " yourself"
	}
	item.edit = fileEdit{item.Path, original, replacement, mode}
	item.exclude, item.grants, item.stateHome, item.clone = exclude, scope.Grants(), report.home, report.clone
	return item
}

// sandboxElsewhere is the item of a setup run outside a project whose sandbox can be repaired: the
// grants are written per project, so there is none to write here.
func sandboxElsewhere() SetupItem {
	return SetupItem{ID: "sandbox", Status: "manual",
		Text: "what Claude Code's sandbox may write for jst is kept in each project's " + sandbox.LocalSettings + ", and this folder is in no such project",
		Fix:  "run `jst setup` in an adopted project (a jackstay.json, in a git repository with a main checkout)"}
}

// RunSetup is jst setup. Mutations require an interactive choice or --yes with a selected ID.
func RunSetup(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	planOnly, asJSON, yes, chat, prefix, autonomy, reviewer := false, false, false, false, "", "", ""
	reviewerGiven := false
	selected := map[string]bool{}
	for index := 0; index < len(args); index++ {
		switch args[index] {
		case "--plan":
			planOnly = true
		case "--json":
			asJSON, planOnly = true, true
		case "--yes":
			yes = true
		case "--chat":
			chat = true
		case "--select", "--prefix", "--autonomy", "--reviewer":
			option, rest := args[index], args[index+1:]
			if len(rest) == 0 {
				fmt.Fprintln(stderr, setupUsage)
				return 2
			}
			value := rest[0]
			index++
			switch option {
			case "--select":
				selected[value] = true
			case "--prefix":
				prefix = value
			case "--reviewer":
				reviewer, reviewerGiven = value, true
			default:
				autonomy = value
			}
		default:
			fmt.Fprintln(stderr, setupUsage)
			return 2
		}
	}
	if (yes && len(selected) == 0) || (!yes && len(selected) != 0) || (planOnly && yes) || (chat && yes) {
		fmt.Fprintln(stderr, setupUsage)
		return 2
	}
	if reviewerGiven {
		if len(args) != 2 {
			fmt.Fprintln(stderr, setupUsage)
			return 2
		}
		if err := choices.Reviewer.Check(reviewer); err != nil {
			fmt.Fprintf(stderr, "jst setup: %v\n", err)
			return 2
		}
		if err := choices.SaveMachineAnswers(choices.Defaults{choices.Reviewer.ID: reviewer}); err != nil {
			fmt.Fprintf(stderr, "jst setup: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "jst setup: jst adopt offers review.use %s first on this machine\n", reviewer)
		return 0
	}
	if autonomy != "" {
		if len(args) != 2 {
			fmt.Fprintln(stderr, setupUsage)
			return 2
		}
		if err := adopt.SaveMachineAutonomy(autonomy); err != nil {
			fmt.Fprintf(stderr, "jst setup: %v\n", err)
			return 2
		}
		fmt.Fprintf(stdout, "jst setup: jst adopt offers land.autonomy %s first on this machine\n", autonomy)
		return 0
	}
	for identifier := range selected {
		if identifier != "path" && identifier != "sandbox" {
			fmt.Fprintf(stderr, "jst setup: unknown repair %q\n", identifier)
			return 2
		}
	}
	if prefix != "" {
		var err error
		prefix, err = filepath.Abs(prefix)
		if err != nil {
			fmt.Fprintf(stderr, "jst setup: prefix: %v\n", err)
			return 2
		}
	}
	inputs := RealInputs(prefix)
	if inputs.CurrentCloneErr != nil {
		fmt.Fprintf(stderr, "jst setup: this checkout's clone cannot be found: %v\n", inputs.CurrentCloneErr)
	}
	report := Diagnose(inputs)
	// Settings lives under ~/.claude; the profile belongs directly under account home.
	plan := planSetup(report, filepath.Dir(filepath.Dir(inputs.Settings)), os.Getenv("SHELL"))
	if inputs.HomeErr != nil {
		plan.Items = append([]SetupItem{{ID: "sandbox", Status: "manual", Text: inputs.HomeErr.Error(),
			Fix: "set JACKSTAY_HOME to an absolute folder, or unset it"}}, plan.Items...)
	} else if !report.sandbox.InProject() && (selected["sandbox"] || report.sandbox.Enabled()) {
		plan.Items = append([]SetupItem{sandboxElsewhere()}, plan.Items...)
	}
	plan.Items = append(plan.Items, autonomyItem(adopt.MachineAutonomy()), reviewerItem(choices.MachineAnswers()))
	if chat {
		plan.Items = append(plan.Items, chatEngineSetupItems(exec.LookPath)...)
	}
	if asJSON {
		encoder := json.NewEncoder(stdout)
		encoder.SetIndent("", "  ")
		_ = encoder.Encode(plan)
		return 0
	}
	printSetupPlan(stdout, plan)
	if planOnly || (!yes && (!terminalInput(stdin) || !terminalOutput(stdout))) {
		return 0
	}
	return applySetup(plan, yes, chat, selected, stdin, stdout, stderr)
}

// applySetup asks and applies a plan: the questions at a terminal; with --yes only the selected
// repairs, unattended, asking nothing.
func applySetup(plan SetupPlan, yes, chat bool, selected map[string]bool, stdin io.Reader, stdout, stderr io.Writer) int {
	reader := bufio.NewReader(stdin)
	if !yes {
		if err := askMachineAutonomy(plan, reader, stdout, adopt.SaveMachineAutonomy); err != nil {
			fmt.Fprintf(stderr, "jst setup: autonomy: %v\n", err)
			return 1
		}
		if err := askMachineReviewer(plan, reader, stdout); err != nil {
			fmt.Fprintf(stderr, "jst setup: reviewer: %v\n", err)
			return 1
		}
	}
	if chat {
		promptChatEngineSetup(plan, reader, stdout)
	}
	return executeSetup(plan, yes, selected, reader, stdout, stderr)
}

// autonomyItem is this machine's answer to who merges (docs/design/land.md section 5): asked once,
// then offered first by `jst adopt`.
// reviewerItem is this machine's reviewer (W-090): asked once, offered first by `jst adopt`.
func reviewerItem(saved choices.Defaults, err error) SetupItem {
	item := SetupItem{ID: "reviewer", Status: "ask", Text: "which reviewer runs `jst review`, offered first by `jst adopt`: not answered on this machine",
		Fix: "answer the question at a terminal (`jst setup`), or `jst setup --reviewer codex|claude-code|codex,claude-code`"}
	switch {
	case err != nil:
		item.Status, item.Text = "manual", "this machine's reviewer cannot be read: "+err.Error()
		item.Fix = "fix or remove the file named, then `jst setup --reviewer codex|claude-code|codex,claude-code`"
	case saved[choices.Reviewer.ID] != "":
		item.Status, item.Text = "done", "`jst adopt` offers review.use "+saved[choices.Reviewer.ID]+" first on this machine"
		item.Fix = "`jst setup --reviewer codex|claude-code|codex,claude-code` changes it; a project's jackstay.json decides"
	}
	return item
}

// askMachineReviewer asks the reviewer question when the plan says it is not answered, and keeps it.
func askMachineReviewer(plan SetupPlan, reader *bufio.Reader, stdout io.Writer) error {
	for _, item := range plan.Items {
		if item.ID != "reviewer" || item.Status != "ask" {
			continue
		}
		answer, err := choices.TerminalAsker{In: reader, Out: stdout}.Ask(choices.Reviewer, choices.Reviewer.Recommended())
		if err != nil {
			return err
		}
		if err := choices.SaveMachineAnswers(choices.Defaults{choices.Reviewer.ID: answer}); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "jst setup: jst adopt offers review.use %s first on this machine\n", answer)
	}
	return nil
}

func autonomyItem(saved string, err error) SetupItem {
	item := SetupItem{ID: "autonomy", Status: "ask", Text: "who merges a project's changes, offered first by `jst adopt`: not answered on this machine",
		Fix: "answer the question at a terminal (`jst setup`), or `jst setup --autonomy merge-when-green|prepare`"}
	switch {
	case err != nil:
		item.Status, item.Text = "manual", "this machine's answer to who merges cannot be read: "+err.Error()
		item.Fix = "fix or remove the file named, then `jst setup --autonomy merge-when-green|prepare`"
	case saved != "":
		item.Status, item.Text = "done", "`jst adopt` offers land.autonomy "+saved+" first on this machine"
		item.Fix = "`jst setup --autonomy merge-when-green|prepare` changes it; a project's jackstay.json decides"
	}
	return item
}

// askMachineAutonomy asks adopt's question when the plan says it is not answered, and keeps the answer.
func askMachineAutonomy(plan SetupPlan, reader *bufio.Reader, stdout io.Writer, save func(string) error) error {
	for _, item := range plan.Items {
		if item.ID != "autonomy" || item.Status != "ask" {
			continue
		}
		answer, err := adopt.AskAutonomy(reader, stdout, "")
		if err != nil {
			return err
		}
		if err := save(answer); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "jst setup: jst adopt offers land.autonomy %s first on this machine\n", answer)
	}
	return nil
}

func chatEngineSetupItems(lookPath func(string) (string, error)) []SetupItem {
	engines := []struct {
		name, identifier, capability, steps string
	}{
		{"codex", "chat-codex", "poll-only", "Register jst chat serve as a local MCP server of Codex, with a JACKSTAY_CHAT_SESSION_TOKEN of its own; Codex reads its inbox with chat.inbox. The Codex bridge's push returns in jackstay 1. Remove the server registration to roll back."},
		{"claude", "chat-claude", "doorbell with hooks", "Register jst chat serve as a local MCP server. In Claude Code settings, add a command hook that runs jst hook claude for SessionStart, UserPromptSubmit, PostToolBatch, Stop, StopFailure and SessionEnd. The hooks ring when messages wait and hold a turn for an urgent one; an idle session on a verified Claude Code version is rung on its messaging socket. Claude reads with chat.inbox. Remove the hooks to roll back."},
	}
	items := make([]SetupItem, 0, len(engines)+1)
	for _, engine := range engines {
		_, err := lookPath(engine.name)
		detection := "not found on PATH"
		if err == nil {
			detection = "detected on PATH"
		}
		items = append(items, SetupItem{
			ID: engine.identifier, Status: "manual",
			Text: fmt.Sprintf("%s session chat (%s; current capability: %s)", engine.name, detection, engine.capability),
			Fix:  engine.steps,
		})
	}
	items = append(items, SetupItem{
		ID: "chat-other", Status: "manual",
		Text: "other MCP host session chat (current capability: poll-only)",
		Fix:  "Register jst chat serve as a local stdio server through an owner-controlled launcher, with a JACKSTAY_CHAT_SESSION_TOKEN of its own; the session reads its inbox with chat.inbox. Remove that local server registration and restore the saved host configuration to roll back.",
	})
	return items
}

func promptChatEngineSetup(plan SetupPlan, stdin io.Reader, stdout io.Writer) {
	reader := bufio.NewReader(stdin)
	for _, item := range plan.Items {
		if !strings.HasPrefix(item.ID, "chat-") {
			continue
		}
		fmt.Fprintf(stdout, "%s: [s]how integration steps, s[k]ip? ", item.ID)
		answer, _ := reader.ReadString('\n')
		if strings.EqualFold(strings.TrimSpace(answer), "s") || strings.EqualFold(strings.TrimSpace(answer), "show") {
			fmt.Fprintf(stdout, "%s: %s\n", item.ID, item.Fix)
		}
	}
}

func executeSetup(plan SetupPlan, yes bool, selected map[string]bool, stdin io.Reader, stdout, stderr io.Writer) int {
	reader := bufio.NewReader(stdin)
	for _, item := range plan.Items {
		if item.Status == "done" {
			continue
		}
		if item.Status != "ready" {
			if selected[item.ID] {
				fmt.Fprintf(stderr, "jst setup: %s needs manual attention: %s\n", item.ID, item.Fix)
				return 1
			}
			continue
		}
		apply := selected[item.ID]
		if !yes {
			apply = promptSetup(reader, stdout, item)
		}
		if apply {
			var backup string
			var err error
			if item.ID == "sandbox" {
				backup, err = applySandbox(item)
			} else {
				backup, err = applyProfile(item.Path, item.Add)
			}
			if err != nil {
				fmt.Fprintf(stderr, "jst setup: %s: %v\n", item.ID, err)
				return 1
			}
			if backup != "" {
				fmt.Fprintf(stdout, "jst setup: saved the previous %s at %s\n", filepath.Base(item.Path), backup)
			}
			if item.exclude != nil {
				fmt.Fprintf(stdout, "jst setup: added %s to %s\n", excludeLine, item.exclude.path)
			}
			fmt.Fprintf(stdout, "jst setup: updated %s; open a new shell or Claude Code session\n", item.Path)
		}
	}
	return 0
}

func terminalInput(input io.Reader) bool {
	file, ok := input.(*os.File)
	return ok && terminalFile(file)
}

func terminalOutput(output io.Writer) bool {
	file, ok := output.(*os.File)
	return ok && terminalFile(file)
}

func terminalFile(file *os.File) bool {
	return isTerminal(file.Fd())
}

func printSetupPlan(output io.Writer, plan SetupPlan) {
	if len(plan.Items) == 0 {
		fmt.Fprintln(output, "jst setup: nothing to change")
		return
	}
	for _, item := range plan.Items {
		fmt.Fprintf(output, "%s [%s]: %s\n  fix: %s\n", item.ID, item.Status, item.Text, item.Fix)
		if item.Status == "ready" {
			if item.Diff != "" {
				fmt.Fprint(output, item.Diff)
			} else {
				fmt.Fprintf(output, "  --- %s\n  +++ %s\n  +# jackstay setup: PATH\n  +%s\n", item.Path, item.Path, item.Add)
			}
		}
	}
}

func promptSetup(reader *bufio.Reader, output io.Writer, item SetupItem) bool {
	for {
		fmt.Fprintf(output, "%s: [a]pply, [s]how, s[k]ip? ", item.ID)
		answer, err := reader.ReadString('\n')
		if err != nil && answer == "" {
			return false
		}
		switch strings.TrimSpace(strings.ToLower(answer)) {
		case "a", "apply":
			return true
		case "s", "show":
			if item.Diff != "" {
				fmt.Fprint(output, item.Diff)
			} else {
				fmt.Fprintf(output, "--- %s\n+++ %s\n+# jackstay setup: PATH\n+%s\n", item.Path, item.Path, item.Add)
			}
		case "k", "skip":
			return false
		}
	}
}

func readProfile(path string) ([]byte, os.FileMode, error) {
	root, err := os.OpenRoot(filepath.Dir(path))
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0o600, nil
	}
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = root.Close() }()
	if info, err := root.Lstat(filepath.Base(path)); err == nil && info.Mode()&os.ModeSymlink != 0 {
		target, _ := root.Readlink(filepath.Base(path))
		return nil, 0, fmt.Errorf("%s is a symbolic link (to %s): setup does not write through a link; make the change in the file it names yourself", path, target)
	}
	file, err := root.OpenFile(filepath.Base(path), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0o600, nil
	}
	if err != nil {
		return nil, 0, fmt.Errorf("%s: %w", path, err)
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return nil, 0, err
	}
	const limit = 1 << 20
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, 0, fmt.Errorf("%s is not a regular file smaller than 1 MiB", path)
	}
	content, err := io.ReadAll(io.LimitReader(file, limit+1))
	if len(content) > limit {
		return nil, 0, fmt.Errorf("profile exceeded 1 MiB while reading")
	}
	return content, info.Mode().Perm(), err
}

func applyProfile(path, line string) (string, error) {
	original, mode, err := readProfile(path)
	if err != nil {
		return "", err
	}
	if bytes.Contains(original, []byte("# jackstay setup: PATH")) {
		return "", fmt.Errorf("profile already contains a jackstay PATH entry; inspect it")
	}
	previous := append([]byte(nil), original...)
	if !bytes.Equal(previous, []byte{}) && previous[len(previous)-1] != '\n' {
		previous = append(previous, '\n')
	}
	updated := append(append([]byte(nil), previous...), []byte("# jackstay setup: PATH\n"+line+"\n")...)
	return replaceFile(fileEdit{path, original, updated, mode}, filepath.Dir(path), filepath.Dir(path))
}

// rename puts a staged file in its place (a test stands in for it).
var rename = os.Rename

// replaceFile swaps one regular user file only if it still matches the planned bytes, after copying an
// existing one into the folder backups ("" for no copy). The new content is staged in the folder
// stage, which must be on the file's own file system.
func replaceFile(edit fileEdit, backups, stage string) (string, error) {
	path, original, updated, mode := edit.path, edit.original, edit.replacement, edit.mode
	current, currentMode, err := readProfile(path)
	if err != nil || !bytes.Equal(current, original) || currentMode != mode {
		return "", fmt.Errorf("file changed while planning; inspect it and run setup again")
	}
	backup := ""
	_, existsErr := os.Lstat(path)
	if existsErr == nil && backups != "" {
		file, err := os.CreateTemp(backups, filepath.Base(path)+".jackstay-backup-")
		if err != nil {
			return "", err
		}
		backup = file.Name()
		if err = file.Chmod(0o600); err == nil {
			_, err = file.Write(original)
		}
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return backup, err
		}
	}
	file, err := os.CreateTemp(stage, filepath.Base(path)+".jackstay-new-")
	if err != nil {
		return backup, err
	}
	defer func() { _ = os.Remove(file.Name()) }()
	if err = file.Chmod(mode); err == nil {
		_, err = file.Write(updated)
	}
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return backup, err
	}
	current, currentMode, err = readProfile(path)
	if err != nil || !bytes.Equal(current, original) || currentMode != mode {
		return backup, fmt.Errorf("profile changed while planning; inspect it and run setup again")
	}
	if err := rename(file.Name(), path); errors.Is(err, syscall.EXDEV) {
		return backup, fmt.Errorf("%s is on another file system than %s, where setup stages its new content: make the change yourself", path, stage)
	} else if err != nil {
		return backup, err
	}
	return backup, nil
}
