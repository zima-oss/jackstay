package guard

import (
	"bytes"
	"fmt"
	"path"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// The hint rows (issue #79) warn by default: the command is harmless, and jst has a command that
// does the same with evidence or a deadline. A command already given to jst (`jst test -- …`,
// `jst bg -- …`) is jst's own words, which the guard does not read into, so it is never hinted.
const (
	hintSleep      = "sleep-wait"
	hintPollLoop   = "poll-loop"
	hintTestRunner = "test-runner"
	hintWorktree   = "git-worktree"
	hintGhWatch    = "gh-watch"
	hintCardSwitch = "card-worktree-switch"
)

const waitAdvice = "`jst wait … --timeout S` returns as soon as what you wait for happens: " +
	"`--pid PID` (a process ends), `--file PATH` (a file appears), `--line RE --in FILE` (a log line matches), " +
	"`--quiet S --in FILE` (a log stops growing)"

// ghRunWaitAdvice and ghChecksWaitAdvice are what `gh run watch` and `gh pr checks --watch` are told.
const (
	ghRunWaitAdvice    = "`jst checks run-wait WORKFLOW [--ref BRANCH|SHA] --timeout S` waits for a workflow run to complete, with a deadline"
	ghChecksWaitAdvice = "`jst checks wait [PR] --timeout S` waits until a pull request's checks settle, with a deadline " +
		"(`jst checks status` reads them once)"
)

// testRunnerAdvice is what a raw test runner is told; testRunnerInstead adds the command itself,
// given to jst.
const testRunnerAdvice = "`jst test SCOPE` (`jst test list` names the project's scopes and what each runs); " +
	"for some of its tests, `jst test SCOPE --filter PATTERN` with the pattern the runner's filter takes"

func testRunnerInstead(shown string) string {
	return testRunnerAdvice + "; for this exact command, `jst test -- " + shown + "`"
}

// sleepHint warns of a plain `sleep N`; one inside a `while` or `until` loop is the loop's hint.
func (process *shell) sleepHint(inv *invocation) {
	if process.polls > 0 || len(inv.args) < 2 {
		return
	}
	process.reader.refuse(hintSleep, inv.shown(), "", "")
}

// pollLoop warns of a `while` or `until` loop that polls: it runs `sleep`, or it runs `jst wait`
// or `jst procs` and throws the exit status away (`|| true`, `|| :`, `!`), so the loop cannot tell
// a wait that ended from one that failed.
func (reader *reader) pollLoop(node *syntax.WhileClause) {
	sleeps, discarded := false, false
	var driving *syntax.Stmt // the condition's last command: its status, negated or not, drives the loop
	if len(node.Cond) > 0 {
		driving = node.Cond[len(node.Cond)-1]
	}
	visit := func(found syntax.Node) bool {
		switch typed := found.(type) {
		case *syntax.CallExpr:
			sleeps = sleeps || callName(typed) == "sleep"
		case *syntax.Stmt:
			discarded = discarded || (typed != driving && typed.Negated && jstWaits(typed.Cmd))
		case *syntax.BinaryCmd:
			discarded = discarded || (typed.Op == syntax.OrStmt && jstWaits(typed.X.Cmd) && alwaysSucceeds(typed.Y.Cmd))
		}
		return true
	}
	for _, stmt := range slices.Concat(node.Cond, node.Do) {
		syntax.Walk(stmt, visit)
	}
	if !sleeps && !discarded {
		return
	}
	why := rowOf(hintPollLoop).Why
	if discarded {
		why = "it calls `jst wait` or `jst procs` in a loop and throws its exit status away, so a wait that cannot succeed " +
			"(a wrong flag, a process that is gone) repeats without end"
	}
	var printed bytes.Buffer
	if syntax.NewPrinter(syntax.SingleLine(true)).Print(&printed, node) != nil {
		printed.Reset()
		printed.WriteString("while …")
	}
	reader.refuse(hintPollLoop, truncate(oneLine(printed.String()), 200), why, "")
}

// callName is the program a simple command names as written, or "".
func callName(call *syntax.CallExpr) string {
	if len(call.Args) == 0 {
		return ""
	}
	return path.Base(call.Args[0].Lit())
}

// jstWaits says whether a command is `jst wait …` or `jst procs …`.
func jstWaits(command syntax.Command) bool {
	call, ok := command.(*syntax.CallExpr)
	if !ok || len(call.Args) < 2 {
		return false
	}
	name := callName(call)
	return (name == "jst" || name == "jackstay") && slices.Contains([]string{"wait", "procs"}, call.Args[1].Lit())
}

func alwaysSucceeds(command syntax.Command) bool {
	call, ok := command.(*syntax.CallExpr)
	return ok && (callName(call) == "true" || callName(call) == ":")
}

// testRunner warns of a test runner run raw, outside `jst test`.
func (reader *reader) testRunner(inv *invocation) {
	words := make([]string, 0, len(inv.args))
	for _, one := range inv.args[1:] {
		text, _ := one.single() // a word only known when the command runs is no runner's word
		words = append(words, text)
	}
	if runsTests(inv.program(), words) {
		reader.refuse(hintTestRunner, inv.shown(), "", testRunnerInstead(inv.shown()))
	}
}

// Options that take a value, by program: the word after one is not a subcommand or a task.
var runnerValued = map[string][]string{
	"go":         {"-C"},
	"swift":      {"--package-path", "--scratch-path", "-C", "--configuration", "-c"},
	"cargo":      {"--config", "-Z", "-C"},
	"dotnet":     {},
	"npm":        {"--prefix", "-w", "--workspace"},
	"pnpm":       {"-C", "--dir", "--filter", "-F"},
	"yarn":       {"--cwd"},
	"bun":        {"--cwd"},
	"xcodebuild": {"-project", "-workspace", "-scheme", "-target", "-configuration", "-destination", "-sdk", "-arch", "-xcconfig", "-toolchain", "-testPlan", "-only-testing", "-skip-testing", "-derivedDataPath", "-resultBundlePath", "-testProductsPath", "-xctestrun", "-destination-timeout", "-parallel-testing-worker-count", "-maximum-concurrent-test-simulator-destinations"},
	"mvn":        {"-f", "--file", "-pl", "--projects", "-P", "--activate-profiles", "-s", "--settings", "-gs", "-T", "--threads", "-rf", "--resume-from", "-D"},
	"gradle":     {"-p", "--project-dir", "-x", "--exclude-task", "-b", "--build-file", "-c", "--settings-file", "-g", "--gradle-user-home", "-D", "-P"},
}

// operands are the words that are not options or an option's value.
func operands(words []string, valued []string) []string {
	var found []string
	for index := 0; index < len(words); index++ {
		text := words[index]
		switch {
		case slices.Contains(valued, text):
			index++
		case strings.HasPrefix(text, "-") || strings.HasPrefix(text, "+"):
		default:
			found = append(found, text)
		}
	}
	return found
}

// runsTests says whether a program, given these words, runs a project's tests.
func runsTests(program string, words []string) bool {
	if slices.Contains(words, "--help") || slices.Contains(words, "--version") {
		return false
	}
	switch program {
	case "mvnw":
		program = "mvn"
	case "gradlew":
		program = "gradle"
	case "py.test":
		program = "pytest"
	}
	first := ""
	given := operands(words, runnerValued[program])
	if len(given) > 0 {
		first = given[0]
	}
	switch program {
	case "pytest", "vitest":
		return true
	case "go", "swift", "cargo", "dotnet":
		return first == "test"
	case "python", "python3":
		at := slices.Index(words, "-m")
		return at >= 0 && at+1 < len(words) && words[at+1] == "pytest"
	case "npm", "pnpm", "yarn", "bun":
		switch {
		case first == "test" || (first == "t" && program == "npm") || first == "vitest":
			return true
		case first == "run" || first == "run-script" || first == "exec":
			return len(given) > 1 && (given[1] == "test" || given[1] == "vitest")
		}
		return false
	case "npx":
		return first == "vitest"
	case "xcodebuild":
		return slices.Contains(given, "test") || slices.Contains(given, "test-without-building")
	case "mvn", "gradle":
		return slices.ContainsFunc(given, func(task string) bool { return task == "test" || strings.HasSuffix(task, ":test") })
	}
	return false
}

// worktreeHint warns of `git worktree add` and `git worktree remove`: jst start and jst tidy
// make and remove a worktree with its branch, and tidy removes only what is finished.
func (job *gitJob) worktreeHint(found report) {
	if len(job.call.rest) == 0 || slices.ContainsFunc(job.call.rest, func(one arg) bool {
		return one.value() == "-h" || one.value() == "--help"
	}) {
		return
	}
	sub, _ := job.call.rest[0].single()
	switch sub {
	case "add":
		found("", "`jst start NAME` makes the branch and its worktree on the default branch as fetched")
	case "remove":
		if parseOptions(job.call.rest[1:], gitOptions["worktree"]).on("--force") {
			return // git-worktree-force's row, which names jst tidy, judges a forced remove
		}
		found("", "`jst tidy --fix --worktree PATH` (or `--branch NAME`) removes a worktree and its branch once its work is merged")
	}
}

// cardSwitchHint warns of `git switch -c`/`--create NAME` and `git checkout -b NAME` in a checkout
// whose branch is bound to a card (`jst start --card`): the new branch is bound to none, and git
// does not ask whether the old branch's work is done. `jst start NAME --card ID --here` does both.
// A checkout with no binding, or one git cannot read, is told nothing.
func (job *gitJob) cardSwitchHint(found report) {
	option := "--create"
	if job.call.sub == "checkout" {
		option = "-b"
	}
	name, creating := job.opts.value(option)
	if !creating || name == "" || job.opts.any("-h", "--help") {
		return // git itself refuses a create with no name
	}
	if strings.HasPrefix(name, "-") || strings.ContainsAny(name, " `") {
		name = "NAME"
	}
	for _, where := range job.wheres {
		if where == "" {
			continue
		}
		branch, cards, ok := job.reader.questions.branchCards(where)
		if !ok || len(cards) == 0 {
			continue
		}
		found(fmt.Sprintf("this checkout's branch %s is work for %s (jst start --card): a branch git makes is bound to no card, "+
			"so jst land, jst review and jst brief do not know its card, and git does not ask whether %s's work is done",
			branch, strings.Join(cards, ", "), branch),
			fmt.Sprintf("`jst start %s --card ID --here` makes it from the default branch as fetched, bound to card ID, once %s "+
				"is landed or has no commits and the checkout is clean; `jst start %s --card ID` makes it in a new worktree",
				name, branch, name))
		return
	}
}

// ghWatch warns of `gh run watch` and of `gh pr checks` with `--watch`, found as gh-pr-merge finds
// its command; `--watch=false` does not watch.
func (reader *reader) ghWatch(inv *invocation) {
	words, options, help := hostWords(inv)
	if help || len(words) < 2 {
		return
	}
	switch {
	case words[0] == "run" && words[1] == "watch":
		reader.refuse(hintGhWatch, inv.shown(), "", ghRunWaitAdvice)
	case words[0] == "pr" && words[1] == "checks" && slices.ContainsFunc(options, func(text string) bool {
		return text == "--watch" || text == "--watch=true"
	}):
		reader.refuse(hintGhWatch, inv.shown(), "", ghChecksWaitAdvice)
	}
}
