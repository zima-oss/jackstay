package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/zima-oss/jackstay/internal/cardbinding"
	"github.com/zima-oss/jackstay/internal/gitcli"
	"github.com/zima-oss/jackstay/internal/review"
	"github.com/zima-oss/jackstay/internal/telemetry"
)

// The operations' names: stable, `group.verb` (docs/reference/mcp.md).
const (
	opStatusRepository = "status.repository"
	opStatusDoctor     = "status.doctor"
	opTestList         = "test.list"
	opTestLast         = "test.last"
	opTestRun          = "test.run"
	opChecksStatus     = "checks.status"
	opChecksWait       = "checks.wait"
	opReviewRun        = "review.run"
	opReviewCheck      = "review.check"
	opLandStatus       = "land.status"
	opLandPlan         = "land.plan"
	opLandRun          = "land.run"
	opLandConfirm      = "land.confirm"
	opRunsStatus       = "runs.status"
	opRunsList         = "runs.list"
	opBranchStart      = "branch.start"
	opCardsFromReview  = "cards.new_from_review"
	opCardsHeld        = "cards.held"
	opCardsAssign      = "cards.assign"
	opCardsUnassign    = "cards.unassign"
	opCardsShow        = "cards.show"
	opCardsNext        = "cards.next"
	opStageShow        = "stage.show"
	opBatchNew         = "batch.new"
	opBatchAdd         = "batch.add"
	opBatchShow        = "batch.show"
	opBatchBlame       = "batch.blame"
)

// keyLand is the busy key of every landing: one at a time in a worktree.
const keyLand = "land"

// arguments are every operation's arguments; an operation reads its own.
type arguments struct {
	Repo      string   `json:"repo"`
	ID        string   `json:"id"`
	Lines     int      `json:"lines"`
	Limit     int      `json:"limit"`
	Since     string   `json:"since"`
	Scope     string   `json:"scope"`
	Range     string   `json:"range"`
	Commit    string   `json:"commit"`
	Base      string   `json:"base"`
	Change    int      `json:"change"`
	Timeout   int      `json:"timeout"`
	Task      string   `json:"task"`
	Reviewers []string `json:"reviewers"`
	Focus     string   `json:"focus"`
	Title     string   `json:"title"`
	Body      string   `json:"body"`
	Cards     []string `json:"cards"`
	ClosesAll bool     `json:"closes_all"`
	Closes    []string `json:"closes"`
	Reason    string   `json:"reason"`
	Prepare   bool     `json:"prepare"`
	Head      string   `json:"head"`
	Name      string   `json:"name"`
	From      string   `json:"from"`
	Round     int      `json:"round"`
	Finding   string   `json:"finding"`
	Slug      string   `json:"slug"`
	NoFetch   bool     `json:"no_fetch"`
	Slice     string   `json:"slice"`
	Subject   string   `json:"subject"`
	Check     string   `json:"check"`
	Card      string   `json:"card"`
	Branch    string   `json:"branch"`
	Stage     string   `json:"stage"`
	Free      bool     `json:"free"`
	Exclusive bool     `json:"exclusive"`
	Shared    bool     `json:"shared"`
	// BindingDefaults is nil when not given: the project's cards.binding_defaults decides.
	BindingDefaults *bool `json:"binding_defaults"`
	// RequestKey is a key of the client's own that lets the call be repeated and run once (requests.go).
	RequestKey string `json:"request_key"`
	// span is the call's (mcp.call): what the call runs goes under it.
	span *telemetry.Span
	// request is the call's once its request key was found unused, else nil.
	request *request
}

// operation is one tool.
type operation struct {
	name, title, description string
	properties               map[string]field
	required                 []string
	// output are the result's properties besides error.
	output                                       map[string]any
	readOnly, destructive, idempotent, openWorld bool
	handle                                       func(server *Server, input arguments) (any, string, *opError)
}

// Input patterns: a value never starts with "-", so it is never read as a flag.
var (
	namePattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)
	revisionPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._/@^~{}-]{0,199}$`)
	durationPattern = regexp.MustCompile(`^[0-9][0-9.hms]{0,15}$`)
	// fullCommitPattern is a full commit id, SHA-1 or SHA-256.
	fullCommitPattern = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)
	// branchPattern is a branch name's shape; git's own check-ref-format judges the rest.
	branchPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,199}$`)
	// anyBranchPattern is the name of a branch jackstay need not have made, as free as git's own rules
	// that matter here: no flag, no space, no control character.
	anyBranchPattern = regexp.MustCompile(`^[^\s-][^\x00-\x20\x7f]{0,243}$`)
	// stagePattern is a stage's name, any text a card's `stage` can hold that is no flag.
	stagePattern = regexp.MustCompile(`^[^\s-][^\x00-\x1f\x7f]{0,199}$`)
	// taskPattern is a review task's name: a branch's shape, as `jst review` files the rounds of a
	// branch (feat/parser) under its name; git's check judges the rest.
	taskPattern = branchPattern
	// slugPattern is a record file name's words (internal/records).
	slugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,79}$`)
)

var (
	repoField   = stringField("the checkout's absolute path (default: the server's --repo, else its working folder)", 4096)
	changeField = integerField("the change request's number (default: the one open from this branch)", 1, math.MaxInt32)
	rangeField  = field{kind: "string", pattern: regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._/@^~{}-]*\.\.[A-Za-z0-9_][A-Za-z0-9._/@^~{}-]*$`),
		maxLength: 401, description: "BASE..REV"}
	taskField    = patternField("the task the review rounds belong to (a card id, or a branch's name)", taskPattern)
	timeoutField = integerField("seconds to wait for the checks (default github.wait.timeout_seconds, else 1800)", 1, 6*3600)
	cardIDField  = patternField("a card id", namePattern)
	stageField   = patternField("the stage, as the cards' files name it", stagePattern)
	// exclusiveField and sharedField are the call's word on a held card, before cards.exclusive.
	exclusiveField = booleanField("refuse a card another branch holds (exit 3), whatever cards.exclusive says (not with shared)")
	sharedField    = booleanField("bind a held card and name its holders, whatever cards.exclusive says (not with exclusive)")
	bindingBranch  = patternField("the branch (default: the one checked out in repo; a detached HEAD needs it)", anyBranchPattern)
)

// The result schemas.
var (
	errorSchema = map[string]any{"type": "object", "description": "why the operation was refused (isError is true)",
		"properties": map[string]any{
			"code":    map[string]any{"type": "string", "enum": errorCodes},
			"message": map[string]any{"type": "string"}},
		"required": []string{"code", "message"}}
	commandOutput = map[string]any{
		"command":     map[string]any{"type": "string", "description": "the jst command that ran"},
		"exit_status": map[string]any{"type": "integer", "description": "its exit status, as the CLI documents it"},
		"outcome":     map[string]any{"type": "string", "description": "the exit status as a word (`exit N` for one that is not the command's own)"},
		"stdout":      map[string]any{"type": "string", "description": "the end of its standard output (when it is no report)"},
		"stderr":      map[string]any{"type": "string", "description": "the end of its standard error"},
		"truncated":   map[string]any{"type": "boolean", "description": "some output was left out"},
		"report":      map[string]any{"description": "its --json report"},
	}
	holdingSchema = map[string]any{"type": "object", "properties": map[string]any{
		"card":     map[string]any{"type": "string"},
		"branch":   map[string]any{"type": "string", "description": "the branch bound to it"},
		"worktree": map[string]any{"type": "string", "description": "the worktree that branch is checked out in"}},
		"required": []string{"card", "branch", "worktree"}}
	boundCardsSchema = map[string]any{"type": "array", "items": map[string]any{"type": "string"},
		"description": "the cards the command said it takes from the branch's binding, as its last `bound cards:` line says (empty: it said none; absent: it printed no such line)"}
	runSchema = map[string]any{"type": "object", "properties": map[string]any{
		"id":           map[string]any{"type": "string"},
		"operation":    map[string]any{"type": "string"},
		"worktree":     map[string]any{"type": "string"},
		"command":      map[string]any{"type": "string"},
		"state":        map[string]any{"type": "string", "enum": []string{stateRunning, stateEnded, stateLost}},
		"started":      map[string]any{"type": "string"},
		"ended":        map[string]any{"type": "string"},
		"exit_status":  map[string]any{"type": "integer"},
		"outcome":      map[string]any{"type": "string"},
		"outcome_line": map[string]any{"type": "string"},
		"lines":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		"log":          map[string]any{"type": "string"},
		"start": map[string]any{"type": "object", "description": "what a branch.start or batch.new run made, once it ended with exit status 0; at exit status 3 (branch.start) nothing was made, and held says why",
			"properties": map[string]any{
				"branch":   map[string]any{"type": "string", "description": "the branch made (absent: none was)"},
				"worktree": map[string]any{"type": "string", "description": "its worktree's absolute path (absent: none was made)"},
				"cards":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "the cards it is bound to (empty: none)"},
				"held":     map[string]any{"type": "array", "description": "who else holds the cards asked for (empty: no holder was found; a binding that could not be read is said in the output)", "items": holdingSchema}},
			"required": []string{"cards", "held"}},
		"bound_cards": boundCardsSchema,
		"batch_add": map[string]any{"type": "object", "description": "how a batch.add run ended, once it ended",
			"properties": map[string]any{
				"outcome": map[string]any{"type": "string",
					"description": "added, nothing to add, conflict, not added, refused or unexpected (exit N for a status the command does not document)"},
				"conflict": map[string]any{"type": "object", "description": "a first add that stopped at a conflict: the checkout is mid-squash",
					"properties": map[string]any{
						"files": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "the files still unmerged"},
						"next":  map[string]any{"type": "string", "description": "what to run to finish the add, or to drop it"}},
					"required": []string{"files", "next"}}},
			"required": []string{"outcome"}},
	}, "required": []string{"id", "operation", "worktree", "command", "state", "started", "log"}}
	runOutput = map[string]any{"run": runSchema}
)

func withOutput(more map[string]any) map[string]any {
	merged := map[string]any{}
	for name, schema := range commandOutput {
		merged[name] = schema
	}
	for name, schema := range more {
		merged[name] = schema
	}
	return merged
}

// withReport is a command's result whose report is an object with these members, or, when the command
// did not do it, error, its code one of codes.
func withReport(codes []string, reported map[string]any) map[string]any {
	properties := map[string]any{"error": map[string]any{"type": "object",
		"description": "why the command did not do it: `code` (`" + strings.Join(codes, "`, `") + "`) and `message`; absent at exit 0",
		"properties": map[string]any{
			"code":    map[string]any{"type": "string", "enum": codes},
			"message": map[string]any{"type": "string"}},
		"required": []string{"code", "message"}}}
	for name, schema := range reported {
		properties[name] = schema
	}
	return withOutput(map[string]any{"report": map[string]any{"type": "object", "description": "its --json report", "properties": properties}})
}

func cardListSchema(description string) map[string]any {
	return map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": description}
}

// operations are the tools, in the order tools/list gives them.
var operations = []operation{
	{name: opStatusRepository, title: "Repository status",
		description: "`jst status --json`: this repository's worktrees, agent sessions, recent events, chat counts, brief, background jobs, last gate and receipt. Reads local state only.",
		properties:  map[string]field{"repo": repoField, "since": patternField("the window, back from now, as a Go duration (default 24h, at most 720h)", durationPattern), "limit": integerField("the newest events kept (default 20)", 1, 1000)},
		output:      commandOutput, readOnly: true, idempotent: true,
		handle: func(server *Server, input arguments) (any, string, *opError) {
			words := []string{"status", "--json"}
			if input.Since != "" {
				if _, err := time.ParseDuration(input.Since); err != nil || !durationPattern.MatchString(input.Since) {
					return nil, "", refuse(codeInvalidArgument, "since %q is not a duration", input.Since)
				}
				words = append(words, "--since", input.Since)
			}
			if input.Limit > 0 {
				words = append(words, "--limit", strconv.Itoa(input.Limit))
			}
			return server.run(input, opStatusRepository, words, true)
		}},
	{name: opStatusDoctor, title: "jackstay health",
		description: "`jst doctor --json`: is jackstay alive on this machine and in this project; with a land section it asks the host for the branch rules. Never fixes anything.",
		properties:  map[string]field{"repo": repoField},
		output:      commandOutput, readOnly: true, idempotent: true, openWorld: true,
		handle: func(server *Server, input arguments) (any, string, *opError) {
			place, problem := server.anyPlace(input)
			if problem != nil {
				return nil, "", problem
			}
			return server.command(place, opStatusDoctor, []string{"doctor", "--json"}, true)
		}},
	{name: opTestList, title: "Test scopes",
		description: "`jst test list`: the project's test scopes, what each runs and when it is due; scopes holds their names.",
		properties:  map[string]field{"repo": repoField},
		output:      withOutput(map[string]any{"scopes": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}}),
		readOnly:    true, idempotent: true,
		handle: func(server *Server, input arguments) (any, string, *opError) {
			place, problem := server.place(input)
			if problem != nil {
				return nil, "", problem
			}
			result, text, problem := server.command(place, opTestList, []string{"test", "list"}, false)
			if problem != nil {
				return nil, "", problem
			}
			result.Scopes = scopesOf(place)
			return result, text, nil
		}},
	{name: opTestLast, title: "Last test run",
		description: "`jst test last --json`: the project's last run (or scope's): its outcome, what went wrong, where its output is. Runs nothing.",
		properties:  map[string]field{"repo": repoField, "scope": patternField("only this scope's last run", namePattern)},
		output:      commandOutput, readOnly: true, idempotent: true,
		handle: func(server *Server, input arguments) (any, string, *opError) {
			words := []string{"test", "last", "--json"}
			if input.Scope != "" {
				words = append(words, "--scope", input.Scope)
			}
			return server.runScoped(input, opTestLast, words, true)
		}},
	{name: opTestRun, title: "Run a test scope",
		description: "Start `jst test SCOPE` (or `jst test changed [RANGE]`, `jst test uncovered`) as a run and answer with its id at once; runs.status gives its lines and, at the end, the `jst test: outcome=...` line. Only outcome passed is a pass.",
		properties: map[string]field{"repo": repoField, "scope": patternField("a scope test.list names, changed, or uncovered", namePattern),
			"range":  rangeField,
			"commit": patternField("run on a clean copy of this commit", revisionPattern),
			"base":   patternField("the scope's {base}, or the base for automatic selection", revisionPattern)},
		required: []string{"scope"}, output: runOutput, openWorld: true,
		handle: func(server *Server, input arguments) (any, string, *opError) {
			place, problem := server.place(input)
			if problem != nil {
				return nil, "", problem
			}
			if problem := knownScope(place, input.Scope, true); problem != nil {
				return nil, "", problem
			}
			words := []string{"test", input.Scope}
			if input.Scope == "uncovered" {
				if input.Range != "" || input.Base != "" {
					return nil, "", refuse(codeInvalidArgument, "uncovered takes only commit")
				}
			} else if input.Range != "" {
				if input.Scope != "changed" {
					return nil, "", refuse(codeInvalidArgument, "range is for scope changed")
				}
				if problem := checkRange(input.Range); problem != nil {
					return nil, "", problem
				}
				words = append(words, input.Range)
			}
			for _, option := range [][2]string{{"--commit", input.Commit}, {"--base", input.Base}} {
				if option[1] != "" {
					if !revisionPattern.MatchString(option[1]) || strings.Contains(option[1], "..") {
						return nil, "", refuse(codeInvalidArgument, "%s %q is not a revision", option[0], option[1])
					}
					words = append(words, option[0], option[1])
				}
			}
			return server.start(place, opTestRun, "test "+input.Scope, words, 0, nil)
		}},
	{name: opChecksStatus, title: "Checks now",
		description: "`jst checks status`: a pull request's checks as they are now on the host (default: this branch's); nothing is waited for.",
		properties:  map[string]field{"repo": repoField, "change": changeField},
		output:      commandOutput, readOnly: true, idempotent: true, openWorld: true,
		handle: func(server *Server, input arguments) (any, string, *opError) {
			return server.run(input, opChecksStatus, append([]string{"checks", "status"}, changeWords(input.Change, false)...), false)
		}},
	{name: opChecksWait, title: "Wait for checks",
		description: "Start `jst checks wait` as a run: wait until a pull request's checks settle (default: this branch's). Answers with the run's id at once; runs.status reads it.",
		properties:  map[string]field{"repo": repoField, "change": changeField, "timeout": timeoutField},
		output:      runOutput, openWorld: true,
		handle: func(server *Server, input arguments) (any, string, *opError) {
			place, problem := server.place(input)
			if problem != nil {
				return nil, "", problem
			}
			words := append([]string{"checks", "wait"}, changeWords(input.Change, false)...)
			if input.Timeout > 0 {
				words = append(words, "--timeout", strconv.Itoa(input.Timeout))
			}
			return server.start(place, opChecksWait, "checks "+strconv.Itoa(input.Change), words, waitMinutes(place, input.Timeout), nil)
		}},
	{name: opReviewRun, title: "Review a change",
		description: "Start `jst review BASE..REV --task TASK` as a run: a cold review round by the project's reviewers (or those named), recorded. Answers with the run's id at once; runs.status gives the outcome (clear, blocks, ...).",
		properties: map[string]field{"repo": repoField, "range": rangeField, "task": taskField,
			"reviewers": arrayField("the reviewers (default: review.use)", field{kind: "string", enum: []string{"codex", "claude-code"}}, 1, 2),
			"focus":     stringField("where to look hardest (it never narrows the round)", 500)},
		required: []string{"range", "task"}, output: runOutput, openWorld: true,
		handle: func(server *Server, input arguments) (any, string, *opError) {
			place, problem := server.place(input)
			if problem != nil {
				return nil, "", problem
			}
			if problem := checkReview(input); problem != nil {
				return nil, "", problem
			}
			words := []string{"review", input.Range, "--task", input.Task}
			if len(input.Reviewers) > 0 {
				for _, name := range input.Reviewers {
					if name != "codex" && name != "claude-code" {
						return nil, "", refuse(codeInvalidArgument, "no reviewer %q: codex or claude-code", name)
					}
				}
				words = append(words, "--reviewer", strings.Join(input.Reviewers, ","))
			}
			if input.Focus != "" {
				if problem := checkText("focus", input.Focus); problem != nil {
					return nil, "", problem
				}
				words = append(words, "--focus", input.Focus)
			}
			minutes := 0
			if settings, problems := review.SettingsOf(place.config); len(problems) == 0 {
				names := input.Reviewers
				if len(names) == 0 {
					names = settings.Use
				}
				minutes = settings.Budget(names) + 1
			}
			return server.start(place, opReviewRun, "review "+input.Task, words, minutes, nil)
		}},
	{name: opReviewCheck, title: "Is the change reviewed",
		description: "`jst review check --task TASK BASE..REV`: is this change reviewed and clear; each reason named when not.",
		properties:  map[string]field{"repo": repoField, "range": rangeField, "task": taskField},
		required:    []string{"range", "task"}, output: commandOutput, readOnly: true, idempotent: true,
		handle: func(server *Server, input arguments) (any, string, *opError) {
			if problem := checkReview(input); problem != nil {
				return nil, "", problem
			}
			return server.run(input, opReviewCheck, []string{"review", "check", "--task", input.Task, input.Range}, false)
		}},
	{name: opBranchStart, title: "Start a branch",
		description: "Start `jst start NAME` as a run: a new branch from the default branch as fetched (or from), bound to the cards it is work for, in a worktree of its own. Answers with the run's id at once (a fetch, a wait for the name's lock or a post-checkout hook may take long); once it ended with exit status 0, runs.status gives `start`: the branch, its worktree's path and the cards bound. A call whose repo is that path runs in the new worktree. A branch that is already there is refused (exit 2), and so is a card with no file. A held card (bound to a branch checked out in a worktree of this clone; cards.held lists them) is bound all the same, and `start.held` names the branch and the worktree that hold it; with exclusive, or where the project sets `cards.exclusive` and shared is not given, it is refused instead: exit 3 (`held`), nothing is made, and `start.held` names the holders. Exit 4 (`busy`): another command held the lock of the name or of a card for five minutes, and nothing was made.",
		properties: map[string]field{"repo": repoField, "name": patternField("the new branch's name", branchPattern),
			"cards":     arrayField("the cards the branch is work for (jst land reads them)", cardIDField, 0, 16),
			"from":      patternField("the commit or branch to start from (default: the default branch as fetched)", revisionPattern),
			"exclusive": exclusiveField, "shared": sharedField},
		required: []string{"name"}, output: runOutput, openWorld: true,
		handle: func(server *Server, input arguments) (any, string, *opError) {
			place, problem := server.place(input)
			if problem != nil {
				return nil, "", problem
			}
			words, problem := startWords(input)
			if problem != nil {
				return nil, "", problem
			}
			return server.start(place, opBranchStart, "start "+input.Name, words, 0, nil)
		}},
	{name: opCardsFromReview, title: "A card from a review finding",
		description: "`jst cards new --from-review TASK ROUND --finding ID --json`: a card made of a finding of a review's round (a finding left for later, say), its number from cards.series and its file from cards.template. Answers with the card's id and path (from the repository's root). Each call spends a number.",
		properties: map[string]field{"repo": repoField, "task": taskField,
			"round":   integerField("the review's round", 1, 100000),
			"finding": patternField("the finding's id in that round (r2-codex-F1)", namePattern),
			"slug":    patternField("the file name's words after the number (default: from the finding's title)", slugPattern)},
		required: []string{"task", "round", "finding"},
		output: withOutput(map[string]any{
			"id":   map[string]any{"type": "string", "description": "the new card's id"},
			"path": map[string]any{"type": "string", "description": "its file, from the repository's root"}}),
		handle: func(server *Server, input arguments) (any, string, *opError) {
			if !taskPattern.MatchString(input.Task) || !namePattern.MatchString(input.Finding) {
				return nil, "", refuse(codeInvalidArgument, "task %q or finding %q is not a name", input.Task, input.Finding)
			}
			words := []string{"cards", "new", "--from-review", input.Task, strconv.Itoa(input.Round), "--finding", input.Finding}
			if input.Slug != "" {
				if !slugPattern.MatchString(input.Slug) {
					return nil, "", refuse(codeInvalidArgument, "slug %q is not lowercase letters, digits and dashes", input.Slug)
				}
				words = append(words, "--slug", input.Slug)
			}
			place, problem := server.place(input)
			if problem != nil {
				return nil, "", problem
			}
			result, text, problem := server.command(place, opCardsFromReview, append(words, "--json"), true)
			if problem != nil {
				return nil, "", problem
			}
			var card struct {
				ID   string `json:"id"`
				Path string `json:"path"`
			}
			if result.ExitStatus == 0 && result.Report != nil && json.Unmarshal(result.Report, &card) == nil {
				result.ID, result.Path = card.ID, card.Path
			}
			return result, text, nil
		}},
	{name: opCardsHeld, title: "Held cards",
		description: "`jst cards held --json`: the cards held in this clone, each bound to a branch checked out in a worktree of it (branch.start and cards.assign of a held card bind it and name the holder, or refuse it when exclusive); held lists them as card, branch and worktree. Reads local git state only.",
		properties:  map[string]field{"repo": repoField},
		output: withOutput(map[string]any{"held": map[string]any{"type": "array", "description": "the held cards (empty: none), once listed",
			"items": holdingSchema}}),
		readOnly: true, idempotent: true,
		handle: func(server *Server, input arguments) (any, string, *opError) {
			place, problem := server.anyPlace(input)
			if problem != nil {
				return nil, "", problem
			}
			result, text, problem := server.command(place, opCardsHeld, []string{"cards", "held", "--json"}, true)
			if problem != nil {
				return nil, "", problem
			}
			listed := heldResult{commandResult: result}
			if result.ExitStatus == 0 && result.Report != nil && json.Unmarshal(result.Report, &listed.Held) == nil && listed.Held == nil {
				listed.Held = []cardbinding.Holding{}
			}
			return listed, text, nil
		}},
	{name: opCardsAssign, title: "Assign cards to a branch",
		description: "`jst cards assign ID... --json`: bind a branch of this clone to cards, beside those it is bound to already; land.plan, land.run and batch.add take the bound cards. Exit 0 (`bound`, bound already too): report gives `branch`, `cards` (all it is bound to now) and `held`, the other branches that hold a card asked for. With exclusive, or where the project sets `cards.exclusive` and shared is not given, a held card is refused: exit 3 (`held`), nothing is written, and report gives `error`, `branch` and `held`. `unreadable`, beside held, lists binding files that could not be read and may hide a holder. At any other exit report gives `error`, and nothing was written: `failed` (1), `invalid` (2: no such branch, a detached HEAD without branch, `cards.branch` or `release.base`, a card with no file, a project with no `cards` section), `busy` (4: a lock not free in 30 seconds), `unexpected` (5). Local git only; nothing is fetched.",
		properties: map[string]field{"repo": repoField, "cards": arrayField("the cards the branch is work for", cardIDField, 1, 16),
			"branch": bindingBranch, "exclusive": exclusiveField, "shared": sharedField},
		required: []string{"cards"}, output: withReport([]string{"failed", "invalid", "held", "busy", "unexpected"}, map[string]any{
			"branch": map[string]any{"type": "string", "description": "the branch"}, "cards": cardListSchema("all the branch is bound to now"),
			"held": map[string]any{"type": "array", "items": holdingSchema, "description": "the other branches that hold a card asked for (empty: none)"},
			"unreadable": map[string]any{"type": "array", "items": map[string]any{"type": "string"},
				"description": "binding files that could not be read and may hide a holder"}}),
		idempotent: true,
		handle: func(server *Server, input arguments) (any, string, *opError) {
			words, problem := assignWords("assign", input)
			if problem != nil {
				return nil, "", problem
			}
			return server.run(input, opCardsAssign, words, true)
		}},
	{name: opCardsUnassign, title: "Unassign a branch's cards",
		description: "`jst cards unassign [ID...] --json`: take cards, or without cards all, out of a branch's binding; the branch may be deleted already. Exit 0 (`unbound`, a card it was not bound to included): report gives `branch`, `cards` (those it is still bound to) and `removed`. At any other exit report gives `error`, and nothing was written: `failed` (1), `invalid` (2: a detached HEAD without branch, a project with no `cards` section), `busy` (4: a lock not free in 30 seconds), `unexpected` (5). Local git only.",
		properties: map[string]field{"repo": repoField, "cards": arrayField("the cards to take out (default: all)", cardIDField, 1, 16),
			"branch": bindingBranch},
		output: withReport([]string{"failed", "invalid", "busy", "unexpected"}, map[string]any{"branch": map[string]any{"type": "string", "description": "the branch"},
			"cards": cardListSchema("those the branch is still bound to"), "removed": cardListSchema("those taken out")}),
		destructive: true, idempotent: true,
		handle: func(server *Server, input arguments) (any, string, *opError) {
			words, problem := assignWords("unassign", input)
			if problem != nil {
				return nil, "", problem
			}
			return server.run(input, opCardsUnassign, words, true)
		}},
	{name: opCardsShow, title: "A card",
		description: "`jst cards show ID --json`: report gives one card: `state`, `stage`, `depends_on`, `blocked_on`, `bound_branches`, `held_by`, `batches`, `landings` (a list, each with `closes`), `front_matter`, and `source`: `cards.branch` as last fetched, or `branch B` for a card whose file is only on a branch bound to it. `depends_on_unreadable`, items of `depends_on` that are no text, is there only when there are any. Exit 2 (`invalid`): no such card, a project with no `cards` section, or a shallow clone. Local git only; the host is not asked.",
		properties:  map[string]field{"repo": repoField, "card": cardIDField},
		required:    []string{"card"}, output: commandOutput, readOnly: true, idempotent: true,
		handle: func(server *Server, input arguments) (any, string, *opError) {
			return server.run(input, opCardsShow, []string{"cards", "show", input.Card, "--json"}, true)
		}},
	{name: opCardsNext, title: "Ready cards",
		description: "`jst cards next --json`: report gives `cards`, the cards whose state is ready, that no landing closed, with no `blocked_on` and every card of `depends_on` closed, by wave and id, each as in stage.show, with its `held_by` (free leaves the held ones out), and the `ref` and `commit` they were read at: `cards.branch` as last fetched. An empty list is exit 0. Exit 1 (`cycle`): the `depends_on` go round, `cycle` names the cards and none is listed. Exit 2 (`invalid`): no card names stage, a project with no `cards` section, or a shallow clone. Local git only.",
		properties:  map[string]field{"repo": repoField, "stage": stageField, "free": booleanField("leave out the cards a branch holds")},
		output:      commandOutput, readOnly: true, idempotent: true,
		handle: func(server *Server, input arguments) (any, string, *opError) {
			words := []string{"cards", "next"}
			if input.Stage != "" {
				words = append(words, "--stage", input.Stage)
			}
			if input.Free {
				words = append(words, "--free")
			}
			return server.run(input, opCardsNext, append(words, "--json"), true)
		}},
	{name: opStageShow, title: "A stage's cards",
		description: "`jst stage show STAGE --json`: report gives the stage's `cards` (each with `state`, `wave`, `depends_on`, `bound_branches`, `held_by`, `batches`, `landings` as a count, `closed_by`, and `depends_on_unreadable` only when an item of `depends_on` is no text), `next` (the ids of the ready ones), `blocked`, and the `ref` and `commit` they were read at: `cards.branch` as last fetched. Exit 1 (`cycle`): the `depends_on` go round, `cycle` names the cards, and `next` is empty. Exit 2 (`invalid`): no card names stage, a project with no `cards` section, or a shallow clone. Local git only.",
		properties:  map[string]field{"repo": repoField, "stage": stageField},
		required:    []string{"stage"}, output: commandOutput, readOnly: true, idempotent: true,
		handle: func(server *Server, input arguments) (any, string, *opError) {
			return server.run(input, opStageShow, []string{"stage", "show", input.Stage, "--json"}, true)
		}},
	{name: opBatchNew, title: "Start a batch",
		description: "Start `jst batch new NAME` as a run: `jst start NAME` whose branch begins with the empty commit `Batch: NAME`, in a worktree of its own, from the default branch as fetched (or from). A batch gathers slices, one commit each, and lands through one change request. Answers with the run's id at once; once it ended with exit status 0, runs.status gives `start`: the branch and its worktree's path (cards empty). batch.add, with that worktree as its repo, adds a slice. A branch or folder that is already there is refused (exit 2).",
		properties: map[string]field{"repo": repoField, "name": patternField("the batch's branch name", branchPattern),
			"from":     patternField("the commit or branch to start from (default: the default branch as fetched)", revisionPattern),
			"no_fetch": booleanField("do not fetch the remote first")},
		required: []string{"name"}, output: runOutput, openWorld: true,
		handle: func(server *Server, input arguments) (any, string, *opError) {
			place, problem := server.place(input)
			if problem != nil {
				return nil, "", problem
			}
			words, problem := batchNewWords(input)
			if problem != nil {
				return nil, "", problem
			}
			return server.start(place, opBatchNew, "start "+input.Name, words, 0, nil)
		}},
	{name: opBatchAdd, title: "Add a slice to a batch",
		description: "`jst batch add SLICE`, in the batch's checkout (repo), clean: the slice's first add squashes it into one commit (never a rebase) with its Card lines and `Batch-member: SLICE@TIP`; an add after review fixes applies only its new commits, as `Batch: update SLICE`. Local git only, but it runs the commit hooks and waits for the batch's lock, so it is a run: it answers with the run's id at once; one add of a batch runs at a time (busy). Once it ended, runs.status gives `batch_add`: its outcome, `added`, `nothing to add` (the batch holds the slice at its tip), `conflict` (a first add stopped at a conflict: the checkout is mid-squash, conflict names the files still unmerged and what to run), `not added` (exit 1: a slice touching land.alone paths, a rewritten slice, nothing of its own, a re-add's conflict, which changes nothing, or git refused), `refused` (exit 2: not a batch, uncommitted work, no such branch, closes_all with no bound card, or whose bound cards are not taken, a slice of several commits without subject) or `unexpected` (exit 5). `bound_cards` are the slice's bound cards the command took for the member commit.",
		properties: map[string]field{"repo": repoField, "slice": patternField("the slice's branch", branchPattern),
			"closes_all":       booleanField("write the cards the slice is bound to as (closes): the batch finishes them (`--closes`)"),
			"binding_defaults": booleanField("whether the cards the slice is bound to are taken (default: the project's cards.binding_defaults)"),
			"subject":          stringField("the first add's subject, one line; needed unless the slice has one commit of its own (never recorded in the journal)", 200)},
		required: []string{"slice"}, output: runOutput,
		handle: func(server *Server, input arguments) (any, string, *opError) {
			words, problem := batchAddWords(input)
			if problem != nil {
				return nil, "", problem
			}
			place, problem := server.place(input)
			if problem != nil {
				return nil, "", problem
			}
			// One add of a batch at a time: the key names the batch checkout's branch (the lock is
			// this worktree's already; a detached HEAD, which jst batch add refuses, has none).
			key := "batch add"
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if branch, err := (gitcli.Git{Dir: place.dir}).Line(ctx, "symbolic-ref", "--short", "-q", "HEAD"); err == nil && branch != "" {
				key += " " + branch
			}
			return server.start(place, opBatchAdd, key, words, 0, nil)
		}},
	{name: opBatchShow, title: "A batch",
		description: "`jst batch show [NAME] --json`: the batch NAME (default: the checkout's branch) over the default branch as it is here: commits ahead and behind, each member at the tip the batch holds and how many newer commits its branch has, the cards its commits name (closes marked), its commits, and its open pull request (best effort: the host is asked; pull_request_note says why it is not known). A branch with no `Batch: NAME` commit is refused (exit 2).",
		properties:  map[string]field{"repo": repoField, "name": patternField("the batch's branch (default: the checkout's)", branchPattern)},
		output:      commandOutput, readOnly: true, idempotent: true, openWorld: true,
		handle: func(server *Server, input arguments) (any, string, *opError) {
			words := []string{"batch", "show"}
			if input.Name != "" {
				if !branchPattern.MatchString(input.Name) {
					return nil, "", refuse(codeInvalidArgument, "name %q is not a branch name", input.Name)
				}
				words = append(words, input.Name)
			}
			return server.run(input, opBatchShow, append(words, "--json"), true)
		}},
	{name: opBatchBlame, title: "Members behind a failed check",
		description: "`jst batch blame CHECK [NAME] --json`: the members of batch NAME (default: the checkout's branch) whose own diff touches a path of the sets `test.checks` maps CHECK to: report gives `check`, `batch` and `members`, each with its `branch`, `tip` and `sets` (`set`, `paths`). Its outcome is `named`, `none` (exit 3: no member touches those sets, `members` empty; the failure lies in how the members meet, or on the default branch), `failed` (exit 1: git refused, a member's tip is not in this clone, say, so nothing is known), `refused` (exit 2: a check `test.checks` does not map, no such branch, not a batch) or `unexpected` (exit 5). Reads local git only.",
		properties: map[string]field{"repo": repoField, "check": stringField("the CI check that failed, as the host names it (a key of test.checks)", 200),
			"name": patternField("the batch's branch (default: the checkout's)", branchPattern)},
		required: []string{"check"}, output: commandOutput, readOnly: true, idempotent: true,
		handle: func(server *Server, input arguments) (any, string, *opError) {
			words, problem := batchBlameWords(input)
			if problem != nil {
				return nil, "", problem
			}
			return server.run(input, opBatchBlame, words, true)
		}},
	{name: opLandStatus, title: "Landing status",
		description: "`jst land status`: where this branch and its change request stand on the host, with the change's `head` commit.",
		properties:  map[string]field{"repo": repoField, "change": changeField},
		output:      commandOutput, readOnly: true, idempotent: true, openWorld: true,
		handle: func(server *Server, input arguments) (any, string, *opError) {
			return server.run(input, opLandStatus, append([]string{"land", "status"}, changeWords(input.Change, true)...), false)
		}},
	{name: opLandPlan, title: "Landing plan",
		description: "`jst land --plan`: what land.run would do with these arguments (push, open, wait, merge or stop for a person), printed and stopped before any push. `bound_cards` are the cards of the branch's binding the plan writes into the description.",
		properties:  landProperties(), output: withOutput(map[string]any{"bound_cards": boundCardsSchema}), readOnly: true, idempotent: true, openWorld: true,
		handle: func(server *Server, input arguments) (any, string, *opError) {
			if input.Body != "" {
				return nil, "", refuse(codeInvalidArgument, "land.plan takes no body")
			}
			place, problem := server.place(input)
			if problem != nil {
				return nil, "", problem
			}
			words, problem := landWords(input)
			if problem != nil {
				return nil, "", problem
			}
			result, text, problem := server.command(place, opLandPlan, append(append([]string{"land"}, words...), "--plan"), false)
			if problem != nil {
				return nil, "", problem
			}
			result.BoundCards = boundBy(strings.Split(result.Stdout, "\n"))
			return result, text, nil
		}},
	{name: opLandRun, title: "Land the change",
		description: "Start `jst land` as a run: push the branch, open the change request, wait for its required checks, and merge only when the project's policy lets the agent (land.autonomy, no land.human_paths touched); otherwise it stops at `jst land: ready for a person`, which is where an agent stops, with the `head SHA` line a person approves land.confirm at. Answers with the run's id at once; runs.status gives the `jst land: STATE` line and `bound_cards`, the cards taken from the branch's binding.",
		properties:  landProperties(), output: runOutput, destructive: true, openWorld: true,
		handle: func(server *Server, input arguments) (any, string, *opError) {
			place, problem := server.place(input)
			if problem != nil {
				return nil, "", problem
			}
			words, problem := landWords(input)
			if problem != nil {
				return nil, "", problem
			}
			var prepare func(store runStore, id string) ([]string, error)
			if input.Body != "" {
				prepare = func(store runStore, id string) ([]string, error) {
					return []string{"--body-file", store.bodyPath(id)}, os.WriteFile(store.bodyPath(id), []byte(input.Body), 0o600)
				}
			}
			return server.start(place, opLandRun, keyLand, append([]string{"land"}, words...), waitMinutes(place, input.Timeout), prepare)
		}},
	{name: opLandConfirm, title: "Merge the change (a person's approval)",
		description: "MERGES THE CHANGE REQUEST ON THE HOST. This is `jst land --confirm`: the merge a person makes for a change that stopped ready for a person (land.human_paths, land.autonomy). Call it only after a person approved merging this change at this head: show them the change number and the head commit that land.run's hand-over (`head SHA`) or land.status (`head    SHA`) reported. The client's approval stands for the number typed at a terminal. jackstay refuses a server started under a test, a review, a landing or a batch (inside_run), and unless the change is open at exactly that head and this branch is at it (it never pushes), judges the policy and checks again, merges at that head and deletes the remote branch. Answers with a run id at once; runs.status gives the `jst land: STATE` line. It runs inside this server: closing the connection stops it.",
		properties: map[string]field{"repo": repoField, "change": integerField("the number of the change request the person approved merging", 1, math.MaxInt32),
			"head":    patternField("the full commit id of the head the person approved", fullCommitPattern),
			"timeout": timeoutField},
		required: []string{"change", "head"}, output: runOutput, destructive: true, openWorld: true,
		handle: func(server *Server, input arguments) (any, string, *opError) {
			place, problem := server.place(input)
			if problem != nil {
				return nil, "", problem
			}
			if !fullCommitPattern.MatchString(input.Head) {
				return nil, "", refuse(codeInvalidArgument, "head %q is not a full commit id", input.Head)
			}
			args := []string{"--change", strconv.Itoa(input.Change)}
			if input.Timeout > 0 {
				args = append(args, "--timeout", strconv.Itoa(input.Timeout))
			}
			return server.startConfirm(place, input.Change, input.Head, args)
		}},
	{name: opRunsStatus, title: "A run's state",
		description: "A run's state (running, ended, lost), its last output lines and, once it ended, its exit status, outcome and the outcome line its command ended with. running: its kind's lock is held for it; lost: no end was recorded and the lock is no longer held for it.",
		properties:  map[string]field{"repo": repoField, "id": stringField("the run's id", 64), "lines": integerField("how many of its last lines (default 40)", 0, 200)},
		required:    []string{"id"}, output: runOutput, readOnly: true, idempotent: true,
		handle: func(server *Server, input arguments) (any, string, *opError) {
			place, problem := server.anyPlace(input)
			if problem != nil {
				return nil, "", problem
			}
			store, problem := server.store(place)
			if problem != nil {
				return nil, "", problem
			}
			record, found, err := store.read(input.ID)
			if err != nil {
				return nil, "", refuse(codeFailed, "%v", err)
			}
			if !found || record.answered() {
				return nil, "", refuse(codeRunNotFound, "no run %q in %s's runs (kept: the newest %d, for %d days)", input.ID, place.name, runsKept, int(runsMaxAge.Hours()/24))
			}
			lines := input.Lines
			if lines == 0 {
				lines = 40
			}
			view := store.view(record, lines)
			text := fmt.Sprintf("run %s: %s", view.ID, view.State)
			if view.OutcomeLine != "" {
				text += "\n" + view.OutcomeLine
			} else if len(view.Lines) > 0 {
				text += "\n" + view.Lines[len(view.Lines)-1]
			}
			if view.BatchAdd != nil && view.BatchAdd.Conflict != nil {
				text += "\nthe checkout is mid-squash: " + squashNext
			}
			return map[string]any{"run": view}, text, nil
		}},
	{name: opRunsList, title: "Recent runs",
		description: "The project's recent runs, newest first, without their lines.",
		properties:  map[string]field{"repo": repoField, "limit": integerField("how many (default 20)", 1, runsKept)},
		output:      map[string]any{"runs": map[string]any{"type": "array", "items": runSchema}}, readOnly: true, idempotent: true,
		handle: func(server *Server, input arguments) (any, string, *opError) {
			place, problem := server.anyPlace(input)
			if problem != nil {
				return nil, "", problem
			}
			store, problem := server.store(place)
			if problem != nil {
				return nil, "", problem
			}
			ids, err := store.ids()
			if err != nil {
				return nil, "", refuse(codeFailed, "the run store cannot be read: %v", err)
			}
			limit := input.Limit
			if limit == 0 {
				limit = 20
			}
			views := []runView{}
			var text []string
			for index := len(ids) - 1; index >= 0 && len(views) < limit; index-- {
				if record, found, err := store.read(ids[index]); err == nil && found && !record.answered() {
					view := store.view(record, 0)
					views = append(views, view)
					text = append(text, fmt.Sprintf("%s %s %s %s", view.ID, view.State, view.Outcome, view.Command))
				}
			}
			return map[string]any{"runs": views}, fmt.Sprintf("%d runs\n%s", len(views), strings.Join(text, "\n")), nil
		}},
}

func operationNamed(name string) (operation, bool) {
	index := slices.IndexFunc(operations, func(each operation) bool { return each.name == name })
	if index < 0 {
		return operation{}, false
	}
	return operations[index], true
}

// definitions are the tools/list answer.
func definitions() []map[string]any {
	tools := make([]map[string]any, 0, len(operations))
	for _, each := range operations {
		properties := map[string]any{}
		for name, input := range each.properties {
			properties[name] = input.schema()
		}
		input := map[string]any{"type": "object", "properties": properties, "additionalProperties": false}
		if len(each.required) > 0 {
			input["required"] = each.required
		}
		output := map[string]any{}
		for name, schema := range each.output {
			output[name] = schema
		}
		output["error"] = errorSchema
		tools = append(tools, map[string]any{"name": each.name, "title": each.title, "description": each.description,
			"inputSchema": input, "outputSchema": map[string]any{"type": "object", "properties": output},
			"annotations": map[string]any{"title": each.title, "readOnlyHint": each.readOnly, "destructiveHint": each.destructive,
				"idempotentHint": each.idempotent, "openWorldHint": each.openWorld}})
	}
	return tools
}

// run is an operation that answers in the call, in the checkout input names.
func (server *Server) run(input arguments, operation string, words []string, report bool) (any, string, *opError) {
	place, problem := server.place(input)
	if problem != nil {
		return nil, "", problem
	}
	return server.command(place, operation, words, report)
}

// runScoped is run with input's scope, when given, one the project knows.
func (server *Server) runScoped(input arguments, operation string, words []string, report bool) (any, string, *opError) {
	place, problem := server.place(input)
	if problem != nil {
		return nil, "", problem
	}
	if input.Scope != "" {
		if problem := knownScope(place, input.Scope, false); problem != nil {
			return nil, "", problem
		}
	}
	return server.command(place, operation, words, report)
}

// scopesOf are the scopes of the checkout's jackstay.json, by name.
func scopesOf(place checkout) []string {
	scopes, _ := place.config.Section("test")["scopes"].(map[string]any)
	names := make([]string, 0, len(scopes))
	for name := range scopes {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// knownScope refuses a scope the project does not declare; changed and uncovered (with
// subcommands, for a run) are jst test's own.
func knownScope(place checkout, scope string, run bool) *opError {
	if !namePattern.MatchString(scope) {
		return refuse(codeInvalidArgument, "scope %q is not a scope name", scope)
	}
	scopes := scopesOf(place)
	if slices.Contains(scopes, scope) || scope == "changed" || (run && scope == "uncovered") {
		return nil
	}
	return refuse(codeUnknownScope, "%q is not a scope of %s; its scopes: %s", scope, place.name, strings.Join(scopes, ", "))
}

func checkRange(text string) *opError {
	base, revision, found := strings.Cut(text, "..")
	if !found || !revisionPattern.MatchString(base) || !revisionPattern.MatchString(revision) || strings.Contains(revision, "..") ||
		strings.HasPrefix(revision, ".") {
		return refuse(codeInvalidArgument, "range %q is not BASE..REV", text)
	}
	return nil
}

func checkReview(input arguments) *opError {
	if problem := checkRange(input.Range); problem != nil {
		return problem
	}
	if !taskPattern.MatchString(input.Task) {
		return refuse(codeInvalidArgument, "task %q is not a task name", input.Task)
	}
	return nil
}

// checkText refuses free text that would read as a flag or holds a control character.
func checkText(name, text string) *opError {
	if strings.HasPrefix(text, "-") || strings.ContainsFunc(text, func(letter rune) bool { return letter < ' ' || letter == 0x7f }) {
		return refuse(codeInvalidArgument, "%s may not start with - or hold a control character", name)
	}
	return nil
}

// changeWords are the words naming a change request, none for the branch's own.
func changeWords(change int, flag bool) []string {
	switch {
	case change == 0:
		return nil
	case flag:
		return []string{"--change", strconv.Itoa(change)}
	}
	return []string{strconv.Itoa(change)}
}

// waitMinutes is the deadline of a run that waits for checks: their wait and five minutes.
func waitMinutes(place checkout, timeout int) int {
	seconds := 1800
	if settings, found := place.config.GitHub(); found && settings.Wait.TimeoutSeconds > 0 {
		seconds = int(settings.Wait.TimeoutSeconds)
	}
	if timeout > 0 {
		seconds = timeout
	}
	return (seconds+59)/60 + 5
}

func landProperties() map[string]field {
	return map[string]field{"repo": repoField, "change": integerField("an existing open change request from this branch", 1, math.MaxInt32),
		"title":      stringField("the new change request's title", 200),
		"body":       stringField("its description (default: one from the branch's commits)", 64<<10),
		"cards":      arrayField("the cards the change is for", patternField("a card id, or none with reason", namePattern), 0, 16),
		"closes_all": booleanField("the change finishes every card: cards, else those the branch is bound to (not with closes)"),
		"closes": arrayField("the cards, among cards (else those the branch is bound to), the change finishes (not with closes_all)",
			cardIDField, 1, 16),
		"reason":           stringField("why the change is no card's work (with cards [none])", 500),
		"prepare":          booleanField("stop ready for a person, whatever land.autonomy says"),
		"binding_defaults": booleanField("without cards, whether those the branch is bound to are taken (default: the project's cards.binding_defaults); cards go before it"),
		"timeout":          timeoutField}
}

// landWords are `jst land`'s flags for input (no --body-file: a run writes it).
func landWords(input arguments) ([]string, *opError) {
	var words []string
	if input.Change > 0 {
		words = append(words, "--change", strconv.Itoa(input.Change))
	}
	for _, text := range [][2]string{{"title", input.Title}, {"reason", input.Reason}} {
		if text[1] == "" {
			continue
		}
		if problem := checkText(text[0], text[1]); problem != nil {
			return nil, problem
		}
		words = append(words, "--"+text[0], text[1])
	}
	for _, card := range input.Cards {
		if !namePattern.MatchString(card) {
			return nil, refuse(codeInvalidArgument, "card %q is not a card id", card)
		}
		words = append(words, "--card", card)
	}
	if input.ClosesAll && len(input.Closes) > 0 {
		return nil, refuse(codeInvalidArgument, "closes_all finishes every card and closes names some: give one")
	}
	if input.ClosesAll {
		words = append(words, "--closes")
	}
	for _, card := range input.Closes {
		if !namePattern.MatchString(card) {
			return nil, refuse(codeInvalidArgument, "closes %q is not a card id", card)
		}
		words = append(words, "--closes", card)
	}
	if problem := checkCloses(input); problem != nil {
		return nil, problem
	}
	words = append(words, bindingWords(input)...)
	if input.Prepare {
		words = append(words, "--prepare")
	}
	if input.Timeout > 0 {
		words = append(words, "--timeout", strconv.Itoa(input.Timeout))
	}
	return words, nil
}

// checkCloses refuses a call that contradicts itself: closes_all or closes with cards [none], and a
// closes id that is not among cards. Whether the branch's binding has a card to finish is jst land's
// to say.
func checkCloses(input arguments) *opError {
	if len(input.Cards) == 0 || (!input.ClosesAll && len(input.Closes) == 0) {
		return nil
	}
	if slices.Contains(input.Cards, "none") {
		return refuse(codeInvalidArgument, "closes marks cards finished, and cards [none] names none")
	}
	for _, id := range input.Closes {
		if !slices.Contains(input.Cards, id) {
			return refuse(codeInvalidArgument, "closes %s: cards are %s, and it is not one of them", id, strings.Join(input.Cards, ", "))
		}
	}
	return nil
}

// startWords are `jst start`'s words for input.
func startWords(input arguments) ([]string, *opError) {
	if !branchPattern.MatchString(input.Name) {
		return nil, refuse(codeInvalidArgument, "name %q is not a branch name", input.Name)
	}
	words := []string{"start", input.Name}
	for _, card := range input.Cards {
		if !namePattern.MatchString(card) || card == "none" {
			return nil, refuse(codeInvalidArgument, "card %q is not a card id", card)
		}
		words = append(words, "--card", card)
	}
	if input.From != "" {
		if !revisionPattern.MatchString(input.From) || strings.Contains(input.From, "..") {
			return nil, refuse(codeInvalidArgument, "from %q is not a revision", input.From)
		}
		words = append(words, "--from", input.From)
	}
	held, problem := heldWords(input)
	return append(words, held...), problem
}

// batchNewWords are `jst batch new`'s words for input.
func batchNewWords(input arguments) ([]string, *opError) {
	words, problem := startWords(arguments{Name: input.Name, From: input.From})
	if problem != nil {
		return nil, problem
	}
	words = append([]string{"batch", "new"}, words[1:]...)
	if input.NoFetch {
		words = append(words, "--no-fetch")
	}
	return words, nil
}

// batchAddWords are `jst batch add`'s words for input.
func batchAddWords(input arguments) ([]string, *opError) {
	if !branchPattern.MatchString(input.Slice) {
		return nil, refuse(codeInvalidArgument, "slice %q is not a branch name", input.Slice)
	}
	words := []string{"batch", "add", input.Slice}
	if input.ClosesAll {
		words = append(words, "--closes")
	}
	words = append(words, bindingWords(input)...)
	if input.Subject != "" {
		if problem := checkText("subject", input.Subject); problem != nil {
			return nil, problem
		}
		words = append(words, "--subject", input.Subject)
	}
	return words, nil
}

// batchBlameWords are `jst batch blame`'s words for input.
func batchBlameWords(input arguments) ([]string, *opError) {
	if problem := checkText("check", input.Check); problem != nil {
		return nil, problem
	}
	words := []string{"batch", "blame", input.Check}
	if input.Name != "" {
		if !branchPattern.MatchString(input.Name) {
			return nil, refuse(codeInvalidArgument, "name %q is not a branch name", input.Name)
		}
		words = append(words, input.Name)
	}
	return append(words, "--json"), nil
}

// bindingWords is the flag of `jst land` and `jst batch add` for binding_defaults, none when it was not
// given.
func bindingWords(input arguments) []string {
	switch {
	case input.BindingDefaults == nil:
		return nil
	case *input.BindingDefaults:
		return []string{"--binding-defaults"}
	}
	return []string{"--no-binding-defaults"}
}

// heldWords is the flag of `jst start` and `jst cards assign` for a held card.
func heldWords(input arguments) ([]string, *opError) {
	switch {
	case input.Exclusive && input.Shared:
		return nil, refuse(codeInvalidArgument, "exclusive and shared are opposite answers to a held card: give one")
	case input.Exclusive:
		return []string{"--exclusive"}, nil
	case input.Shared:
		return []string{"--shared"}, nil
	}
	return nil, nil
}

// assignWords are the words of `jst cards VERB`, assign or unassign, for input.
func assignWords(verb string, input arguments) ([]string, *opError) {
	words := append([]string{"cards", verb}, input.Cards...)
	if input.Branch != "" {
		words = append(words, "--branch", input.Branch)
	}
	held, problem := heldWords(input)
	return append(append(words, held...), "--json"), problem
}

// heldResult is cards.held's answer: the command's result and the cards it listed.
type heldResult struct {
	commandResult
	// Held is nil (left out) unless the command listed them; empty when none is held.
	Held []cardbinding.Holding `json:"held,omitzero"`
}

// squashConflict is a first batch add stopped at a conflict, the checkout mid-squash.
type squashConflict struct {
	Files []string `json:"files"`
	Next  string   `json:"next"`
}

// squashNext is what finishes, or drops, a batch add stopped at a conflict (jst batch add --help).
const squashNext = "resolve the conflicted files, `git add` them and `git commit --no-edit --cleanup=strip` " +
	"(the message with the slice's lines is ready), or drop the add with `git reset --merge`"

// unmergedFiles are the conflicted files of the checkout at dir, at most 100 (none when git cannot
// say).
func unmergedFiles(dir string) []string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	files := []string{}
	listed, err := (gitcli.Git{Dir: dir}).Run(ctx, "diff", "-z", "--name-only", "--diff-filter=U")
	if err != nil {
		return files
	}
	for _, name := range strings.Split(string(listed), "\x00") {
		if name != "" && len(files) < 100 {
			files = append(files, name)
		}
	}
	return files
}
