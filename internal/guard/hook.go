package guard

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/zima-oss/jackstay/internal/cli"
	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/durable"
	"github.com/zima-oss/jackstay/internal/homedir"
	"github.com/zima-oss/jackstay/internal/procs"
	"github.com/zima-oss/jackstay/internal/trash"
)

func init() {
	cli.Register(cli.Command{Name: "guard", Summary: "the Claude Code hook that refuses destructive commands",
		Usage: help, Run: command})
}

// The hook's bounds (guard.md section 7).
const (
	maxInputBytes  = 4 << 20
	maxConfigBytes = 1 << 20
)

// hookBudgets are the hook's time bounds (sections 3 and 7). They are passed by value to each run,
// so a test can give real work room on a loaded machine without a shared setting.
var hookBudgets = budgets{answer: 5 * time.Second, exit: 8 * time.Second, reading: readingDeadline,
	question: questionBudget, call: callBudget}

// budgets: answer and exit bound the hook, reading the reading of the command, question and call
// the questions to git.
type budgets struct {
	answer, exit, reading, question, call time.Duration
}

const askTheOwner = "If the owner really wants exactly this, ask them to run it in their own terminal. " +
	"Do not rephrase the command to get around the guard."

func command(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "check" {
		return check(args[1:], stdout, stderr)
	}
	if len(args) > 0 {
		fmt.Fprintln(stderr, "usage: jst guard                          the hook: a tool call on standard input\n"+
			"       jst guard check [--cwd DIR] -- COMMAND   exit 0 allowed, 2 refused (the reason on standard error)")
		return 64
	}
	return Hook(stdin, stdout, stderr)
}

// A project is what the hook knows of the project a call runs in.
type project struct {
	name     string
	root     string
	guard    map[string]any
	classes  config.PathClasses
	cards    map[string]any
	broken   bool     // it declares `cards` and the section cannot be used
	branches []string // its configured default branches, which a push may not delete
	problem  string   // why its jackstay.json cannot be used, or ""
	stamp    string   // the path, size and time of an unusable jackstay.json, "" when it changed while it was read
}

// projectOf reads the project around a folder: a broken section the guard does not read takes
// nothing away; a jackstay.json that cannot be used takes the project's own rules away, not the built-in ones.
func projectOf(folder string) project {
	found := project{}
	before := stampOf(folder)
	root, loaded, err := config.Load(folder, []string{"guard"})
	if err != nil {
		var problem *config.Error
		if errors.As(err, &problem) {
			found.problem = problem.Message
		} else {
			found.problem = err.Error()
		}
		root, _ = config.Find(folder)
		loaded = config.Config{}
	}
	if found.problem != "" && stampOf(folder) == before {
		found.stamp = before // the file did not change while it was read: its problem is of this state
	}
	found.root = root
	if root != "" {
		// Outside an adopted project there is no project: the journal goes under `.all`, and no
		// folder of the jackstay home is made for the directory (#183).
		found.name = config.ProjectName(root, loaded, folder)
	}
	// In schema 6 a rule's path exceptions name path sets: the guard reads their globs.
	found.guard = loaded.GuardSection()
	// A jackstay.json whose classes cannot be established gives none: nothing is deleted by class.
	found.classes, _, _, _ = config.ClassesAt(folder)
	found.cards, found.broken = CardsOf(folder)
	found.branches = branchesIn(found.cards, loaded.Section("release"))
	return found
}

// BranchesOf are the configured default branches of the project around a folder (`cards.branch`,
// `release.base`); none outside a project, and only those of its sections that can be used.
func BranchesOf(folder string) []string {
	_, loaded, err := config.Load(folder, []string{})
	if err != nil {
		return nil
	}
	return branchesIn(loaded.Section("cards"), loaded.Section("release"))
}

func branchesIn(cards, release map[string]any) []string {
	var found []string
	for _, branch := range []any{cards["branch"], release["base"]} {
		if name, _ := branch.(string); name != "" && !slices.Contains(found, name) {
			found = append(found, name)
		}
	}
	return found
}

// CardsOf is the `cards` section of the project around a folder, and whether it is declared and
// cannot be used (C3: the Card rule then stays on and refuses what it cannot judge).
func CardsOf(folder string) (map[string]any, bool) {
	_, loaded, err := config.Load(folder, []string{"cards"})
	if err == nil {
		return loaded.Section("cards"), false
	}
	return nil, declaresCards(folder)
}

var cardsMember = regexp.MustCompile(`"cards"\s*:`)

// declaresCards says whether the jackstay.json around a folder has a `cards` section, or cannot be read
// far enough to say (a merge conflict in it: decided by its text).
func declaresCards(folder string) bool {
	_, place := config.Find(folder)
	if place == "" {
		return false
	}
	data, err := readBounded(place, maxConfigBytes)
	if err != nil {
		return true
	}
	parsed, err := config.Parse(data)
	if err != nil {
		return cardsMember.Match(data)
	}
	if _, extends := parsed["extends"]; extends {
		if parsed, _, err = config.ResolveData(data, config.DiskReader(filepath.Dir(place))); err != nil {
			return true // an extended file that cannot be read may declare it
		}
	}
	_, ok := parsed["cards"]
	return ok
}

func readBounded(place string, limit int64) ([]byte, error) {
	file, err := os.Open(place) // #nosec G304 -- the project's own jackstay.json
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("jackstay.json is larger than the guard reads")
	}
	return data, nil
}

func environment() map[string]string {
	found := map[string]string{}
	for _, pair := range os.Environ() {
		if name, given, ok := strings.Cut(pair, "="); ok {
			found[name] = given
		}
	}
	return found
}

func (found project) settingsFor(folder string, scratch []string, within budgets) Settings {
	return Settings{Folder: folder, Environ: environment(), Scratch: scratch, Home: homedir.AccountHome(),
		ProjectRoot: found.root, Guard: found.guard, Classes: &found.classes, Cards: found.cards, CardsBroken: found.broken, CardsAt: CardsOf,
		Branches: found.branches, BranchesAt: BranchesOf, Git: NewGitWithBudget(CardRange, within.question, within.call), TrashKeep: trash.Keeps(folder),
		Deadline: within.reading, Merged: MergedOnHost}
}

// HookWithin is Hook with every budget set to within, for tests of other packages that run the hook
// with real work and must not fail open on a loaded machine; Hook keeps the production budgets.
func HookWithin(within time.Duration, stdin io.Reader, stdout, stderr io.Writer) int {
	return hookWith(budgets{answer: within, exit: within, reading: within, question: within, call: within}, stdin, stdout, stderr)
}

// Refusal is the text a refusal gives the agent.
func Refusal(findings []Finding) string {
	lines := []string{"jst guard refused this command; nothing was run."}
	corrections := true
	for _, finding := range findings {
		lines = append(lines, fmt.Sprintf("- `%s`: %s. Instead: %s.", finding.Command, finding.Why, finding.Instead))
		if finding.Rule != "zsh-glob" {
			corrections = false
		}
	}
	if corrections {
		lines = append(lines, "Quote the pattern and run the command again; this is about a pattern zsh would misread, "+
			"not about anything it destroys.")
	} else {
		lines = append(lines, askTheOwner)
	}
	return strings.Join(lines, "\n")
}

// Warned is the text a warned command gives the agent (W-053): it runs, and this says what may
// be wrong with it.
func Warned(findings []Finding) string {
	lines := []string{"jst guard let this command run, with a warning (the project's level for these rules is `warn`):"}
	for _, finding := range findings {
		lines = append(lines, fmt.Sprintf("- [%s] `%s`: %s. Instead: %s.", finding.Rule, finding.Command, finding.Why, finding.Instead))
	}
	return strings.Join(lines, "\n")
}

func warningIDs(warnings []Warning) []string {
	found := make([]string, 0, len(warnings))
	for _, warning := range warnings {
		found = append(found, warning.ID)
	}
	return found
}

func warningText(warnings []Warning) string {
	parts := make([]string, 0, len(warnings))
	for _, warning := range warnings {
		parts = append(parts, "["+warning.ID+"] "+warning.Text)
	}
	return "jst guard: " + strings.Join(parts, "; ")
}

// call is the tool call a hook is given.
type call struct {
	fields map[string]any
}

func (given call) text(key string) string {
	text, _ := given.fields[key].(string)
	return text
}

// markSeen marks `<jackstay home>/<project>/guard-seen` for an adopted project: by its time `jst doctor`
// tells a quiet guard from one that is off; its text is the checkout the guard was called in, by
// which `jst doctor` and `jst setup` know the folder is an adopted project's (#183).
func markSeen(projectName, root string) {
	if projectName == "" || root == "" {
		return
	}
	place, err := homedir.ProjectPath(projectName, "guard-seen")
	if err != nil {
		return
	}
	if err := os.MkdirAll(dirOf(place), 0o700); err != nil {
		return
	}
	if current, err := os.ReadFile(place); err != nil || string(current) != root { // #nosec G304 -- jackstay's own mark
		if err := durable.WriteAtomic(place, []byte(root), 0o600, 0); err != nil {
			return
		}
	}
	now := time.Now()
	_ = os.Chtimes(place, now, now)
}

func dirOf(place string) string {
	if cut := strings.LastIndexByte(place, '/'); cut > 0 {
		return place[:cut]
	}
	return "/"
}

var throughBg = regexp.MustCompile(`(?:^|[\s;&|(])(?:jst|jackstay)\s+bg\b`)

// A reply is what the hook writes on standard output, once.
type reply struct {
	deny    string
	message string         // shown to the person
	context string         // given to the agent (additionalContext); with a refusal it joins the reason
	updated map[string]any // the tool input the call runs with instead (updatedInput), nil to keep it
}

// write writes the answer; it says whether all of it was written (an empty answer is).
func (given reply) write(stdout io.Writer) bool {
	fields := map[string]any{}
	if given.message != "" {
		fields["systemMessage"] = given.message
	}
	switch {
	case given.deny != "":
		reason := given.deny
		if given.context != "" {
			reason += "\n" + given.context
		}
		fields["hookSpecificOutput"] = map[string]any{"hookEventName": "PreToolUse", "permissionDecision": "deny",
			"permissionDecisionReason": reason}
	case given.context != "" || given.updated != nil:
		// No permissionDecision: the call goes through the person's own permission flow unchanged;
		// additionalContext reaches the agent, and updatedInput replaces the whole tool input before
		// the permission rules judge it (code.claude.com/docs/en/hooks, read 2026-11-17 and 2026-12-21).
		specific := map[string]any{"hookEventName": "PreToolUse"}
		if given.context != "" {
			specific["additionalContext"] = given.context
		}
		if given.updated != nil {
			specific["updatedInput"] = given.updated
		}
		fields["hookSpecificOutput"] = specific
	}
	if len(fields) == 0 {
		return true
	}
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if encoder.Encode(fields) != nil {
		return false
	}
	_, err := stdout.Write(buffer.Bytes())
	return err == nil
}

const failedOpen = "jst guard failed and did NOT check this command (%s). The command runs unchecked; tell the jackstay project."

// Hook is the PreToolUse hook: a tool call on standard input, a decision on standard output, exit
// 0 always. Input it cannot read is refused; evidence it cannot get makes the rule that needed it
// refuse; only a fault of its own fails open (section 7).
func Hook(stdin io.Reader, stdout, stderr io.Writer) int {
	return hookWith(hookBudgets, stdin, stdout, stderr)
}

// hookWith is Hook under the given budgets.
func hookWith(within budgets, stdin io.Reader, stdout, stderr io.Writer) int {
	started := time.Now()
	answerBy, exitBy := within.answer, within.exit
	done := make(chan func(), 1)
	go func() {
		var after func()
		defer func() {
			if fault := recover(); fault != nil {
				stack := debug.Stack()
				after = func() {
					recordFault(fault, stack)
				}
				message := fmt.Sprintf(failedOpen, fmt.Sprint(fault))
				reply{message: message}.write(stdout)
				fmt.Fprintln(stderr, message)
			}
			done <- after
		}()
		after = decideCall(within, stdin, stdout, stderr)
	}()
	var after func()
	select {
	case after = <-done:
	case <-time.After(answerBy):
		message := fmt.Sprintf(failedOpen, "internal-error: it took longer than "+answerBy.String())
		reply{message: message}.write(stdout)
		fmt.Fprintln(stderr, message)
		record(call{fields: map[string]any{}}, "", "", judged{outcome: outcomeFailedOpen, why: "it took longer than " + answerBy.String()})
		return 0
	}
	answeredIn := time.Since(started)
	if after != nil {
		finished := make(chan struct{})
		go func() {
			defer close(finished)
			defer func() { _ = recover() }() // a log or a mark is never worth failing the hook for
			recordAnswerTime(answeredIn)
			after()
		}()
		select {
		case <-finished:
		case <-time.After(exitBy - time.Since(started)):
		}
	}
	return 0
}

// decideCall reads the call, writes the answer, and gives what is to be logged after it.
func decideCall(within budgets, stdin io.Reader, stdout, stderr io.Writer) func() {
	data, err := io.ReadAll(io.LimitReader(stdin, maxInputBytes+1))
	given := call{fields: map[string]any{}}
	if err == nil && len(data) > maxInputBytes {
		reply{deny: "jst guard: the call is larger than the guard reads, so the command cannot be judged; nothing was run."}.write(stdout)
		return func() {
			record(given, "", "", judged{outcome: outcomeRefused, rules: []string{ruleUnreadable}, why: "the call is too large"})
		}
	}
	if err != nil || json.Unmarshal(data, &given.fields) != nil || given.fields == nil {
		message := fmt.Sprintf(failedOpen, "standard input is not a JSON object")
		reply{message: message}.write(stdout)
		fmt.Fprintln(stderr, message)
		return func() {
			record(given, "", "", judged{outcome: outcomeFailedOpen,
				why: fmt.Sprintf("standard input is not a JSON object (%d bytes)", len(data))})
		}
	}
	folder := given.text("cwd")
	if folder == "" {
		folder, _ = os.Getwd()
	}
	found := projectOf(folder)
	var later []func()
	if given.text("session_id") != "" {
		later = append(later, func() { markSeen(found.name, found.root) })
	}
	run := func() {
		for _, step := range later {
			step()
		}
	}
	if given.fields["tool_name"] != "Bash" {
		later = append(later, func() {
			record(given, found.name, found.root, judged{outcome: outcomeIgnoredTool})
		})
		return run
	}
	input := given.fields["tool_input"]
	if text, ok := input.(string); ok {
		var parsed any
		if json.Unmarshal([]byte(text), &parsed) == nil {
			input = parsed
		} else {
			input = nil
		}
	}
	fields, isObject := input.(map[string]any)
	commandValue, hasCommand := fields["command"]
	commandText, isText := commandValue.(string)
	unreadable := (!isObject && given.fields["tool_input"] != nil && given.fields["tool_input"] != "") ||
		(hasCommand && !isText)
	if unreadable {
		reply{deny: "jst guard: the call's tool_input cannot be read, so the command cannot be judged; nothing was run."}.write(stdout)
		later = append(later, func() {
			record(given, found.name, found.root, judged{outcome: outcomeRefused, rules: []string{ruleUnreadable},
				why: "the call's tool_input cannot be read"})
		})
		return run
	}
	if strings.TrimSpace(commandText) == "" {
		later = append(later, func() { record(given, found.name, found.root, judged{outcome: outcomeAllowed}) })
		return run
	}
	later = append(later, func() {
		procs.NoteSession(given.text("session_id"), procs.Table())
	})
	var scratch []string
	if place := given.text("scratchpad_dir"); place != "" {
		scratch = []string{place}
	}
	settings := found.settingsFor(folder, scratch, within)
	decision := Decide(commandText, settings)
	toldMark, toldConfig := "", found.problem != ""
	if toldConfig {
		toldMark, toldConfig = configNews(given.text("session_id"), found, time.Now())
	}
	if toldConfig {
		decision.Warnings = append([]Warning{{ID: "config-unusable", Text: configUnusable}}, decision.Warnings...)
	}
	answered := reply{}
	var told []string
	if len(decision.Warnings) > 0 {
		answered.message = warningText(decision.Warnings)
		told = append(told, answered.message)
	}
	if len(decision.Warned) > 0 {
		told = append(told, Warned(decision.Warned))
		if answered.message != "" {
			answered.message += "; "
		}
		answered.message += "jst guard warned: " + strings.Join(warnedRules(decision.Warned), ", ")
	}
	rewritten := ""
	if len(decision.Findings) == 0 {
		rewritten = outputRewrite(commandText, settings)
	}
	if rewritten != "" {
		answered.updated = map[string]any{}
		for key, value := range fields {
			answered.updated[key] = value
		}
		answered.updated["command"] = rewritten
		told = append(told, rewroteText(rewritten))
	}
	answered.context = strings.Join(told, "\n")
	if len(decision.Findings) > 0 {
		answered.deny = Refusal(decision.Findings)
	}
	if answered.write(stdout) && toldMark != "" {
		later = append(later, func() { markTold(toldMark, time.Now()) })
	}
	later = append(later, func() {
		others := len(decision.Warnings)
		if toldConfig {
			others--
		}
		decided := judged{outcome: outcomeAllowed, command: commandText, warnings: warningIDs(decision.Warnings), configError: found.problem,
			rewritten:  rewritten != "",
			background: fields["run_in_background"] == true && !throughBg.MatchString(commandText)}
		switch {
		case len(decision.Findings) > 0:
			decided.outcome, decided.rules = outcomeRefused, decision.Rules()
		case others > 0 || len(decision.Warned) > 0:
			decided.outcome, decided.rules = outcomeWarned, warnedRules(decision.Warned)
		}
		record(given, found.name, found.root, decided)
	})
	return run
}

// check is `jst guard check [--cwd DIR] -- COMMAND`: exit 0 allowed, 2 refused.
func check(args []string, stdout, stderr io.Writer) int {
	return checkWith(hookBudgets, args, stdout, stderr)
}

// checkWith is check under the given budgets.
func checkWith(within budgets, args []string, stdout, stderr io.Writer) int {
	folder, _ := os.Getwd()
	if len(args) >= 2 && args[0] == "--cwd" {
		folder, args = args[1], args[2:]
	}
	if len(args) != 2 || args[0] != "--" {
		fmt.Fprintln(stderr, "usage: jst guard check [--cwd DIR] -- 'COMMAND'")
		return 64
	}
	found := projectOf(folder)
	decision := Decide(args[1], found.settingsFor(folder, nil, within))
	if found.problem != "" {
		fmt.Fprintln(stderr, "jst guard: jackstay.json cannot be used, so only the built-in rules are applied ("+found.problem+")")
	}
	for _, warning := range decision.Warnings {
		fmt.Fprintln(stderr, "jst guard: ["+warning.ID+"] "+warning.Text)
	}
	if len(decision.Warned) > 0 {
		fmt.Fprintln(stderr, Warned(decision.Warned))
	}
	if len(decision.Findings) > 0 {
		fmt.Fprintln(stderr, Refusal(decision.Findings))
		return 2
	}
	_ = stdout
	return 0
}

// warnedRules are the rule ids of warned findings, each once.
func warnedRules(findings []Finding) []string {
	found := make([]string, 0, len(findings))
	for _, finding := range findings {
		if !slices.Contains(found, finding.Rule) {
			found = append(found, finding.Rule)
		}
	}
	return found
}
