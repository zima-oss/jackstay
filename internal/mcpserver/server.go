// Package mcpserver is `jst mcp` (docs/guide/mcp-server.md): jackstay's commands as MCP tools for an
// agent, over the stdio transport internal/mcpstdio shares with `jst chat serve`. Each operation
// runs the `jst` binary itself in the checkout, as a person would at a terminal, so the commands'
// own rules hold unchanged; the server adds no policy. A long command runs under `jst bg` and is
// read back by its run id. land.confirm is the one operation run inside the server: a person's
// approval in the client stands for the number typed at a terminal (internal/land, RunApproved).
package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"github.com/zima-oss/jackstay/internal/cli"
	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/durable"
	"github.com/zima-oss/jackstay/internal/flock"
	"github.com/zima-oss/jackstay/internal/gitcli"
	"github.com/zima-oss/jackstay/internal/homedir"
	"github.com/zima-oss/jackstay/internal/land"
	"github.com/zima-oss/jackstay/internal/mcpstdio"
	"github.com/zima-oss/jackstay/internal/project"
	"github.com/zima-oss/jackstay/internal/strictjson"
	"github.com/zima-oss/jackstay/internal/supervise"
	"github.com/zima-oss/jackstay/internal/telemetry"
	"github.com/zima-oss/jackstay/internal/version"
)

const usage = `usage: jst mcp [--repo PATH]

Serve jackstay's commands to an agent over stdio MCP (docs/guide/mcp-server.md): tests, checks, review,
status, doctor, starting a branch, batches, what is known of cards and stages, binding a branch to its
cards, cards from review findings and landing, each run as the CLI runs it in the checkout. A command's
own refusal is a result with its exit status and an outcome word. A long operation returns a run id at
once and runs.status reads it. land.confirm merges on the host: the client must have a
person approve each call. Each call reads the checkout's jackstay.json as it is then: while the file
cannot be used, a call that needs it is refused with what is wrong in it.
  --repo PATH   the checkout a call uses when it names none (default: the working folder)

exit: 0 end of input; 2 invalid arguments, a --repo that is not a checkout, or a broken transport.

example: jst mcp --repo /home/you/src/my-service
`

func init() {
	cli.Register(cli.Command{Name: "mcp", Summary: "serve jackstay's commands to an agent over MCP", Usage: usage, Run: Run})
}

// syncBound bounds an operation that answers in the call: under a client's usual 60-second wait.
const syncBound = 50 * time.Second

// Bounds of what an answer carries.
const (
	// streamBytes is the most of a command's standard output or error an answer keeps (its end).
	streamBytes = 32 << 10
	// reportBytes is the most a command's JSON report may hold to be given as structured content.
	reportBytes = 256 << 10
	// textBytes is the most of the output the text content repeats.
	textBytes = 8 << 10
)

// Server is one connection of `jst mcp`.
type Server struct {
	// repo is the checkout a call uses when it names none; "" makes repo required.
	repo string
	// executable is the jst binary the operations run.
	executable string
	// confirm runs `jst land --confirm` with a person's approval (land.RunApproved; tests replace it).
	confirm func(args []string, dir string, number int, head string, stdout, stderr io.Writer) int
	// insideRun refuses that merge to a server started from inside a run (land.InsideRun).
	insideRun func() error
	// bound is syncBound unless a test gave its own.
	bound time.Duration
	// holder is the command a launched run lives in (`jst mcp hold`), and holdWait how long it may
	// take to report.
	holder   []string
	holdWait time.Duration
	now      func() time.Time

	mutex sync.Mutex
	// started are the runs this server started, for the bound on running ones.
	started []startedRun
}

type startedRun struct {
	store runStore
	id    string
}

// Run is `jst mcp`.
func Run(args []string, input io.Reader, output, diagnostics io.Writer) int {
	if len(args) > 0 && args[0] == "hold" {
		return holdMain(args[1:], diagnostics)
	}
	flags := flag.NewFlagSet("jst mcp", flag.ContinueOnError)
	flags.SetOutput(diagnostics)
	repo := flags.String("repo", "", "the checkout a call uses when it names none")
	if err := flags.Parse(args); err != nil || flags.NArg() > 0 {
		fmt.Fprint(diagnostics, usage)
		return 2
	}
	executable, err := os.Executable()
	if err != nil {
		fmt.Fprintf(diagnostics, "jst mcp: %v\n", err)
		return 2
	}
	server := NewServer(executable)
	if *repo != "" {
		absolute, err := filepath.Abs(*repo)
		if err != nil {
			fmt.Fprintf(diagnostics, "jst mcp: %v\n", err)
			return 2
		}
		// A jackstay.json that cannot be used stops the calls that need it, not the server.
		if _, problem := server.checkout(absolute); problem != nil {
			fmt.Fprintf(diagnostics, "jst mcp: --repo: %s\n", problem.Message)
			return 2
		}
		server.repo = absolute
	} else if here, err := os.Getwd(); err == nil {
		server.repo = here
	}
	return server.Serve(input, output, diagnostics)
}

// NewServer is a server that runs executable, with no default checkout.
func NewServer(executable string) *Server {
	return &Server{executable: executable, confirm: land.RunApproved, insideRun: land.InsideRun, bound: syncBound, now: time.Now,
		holder: []string{executable, "mcp", "hold"}, holdWait: holdWait}
}

// Serve answers one stdio connection.
func (server *Server) Serve(input io.Reader, output, diagnostics io.Writer) int {
	return mcpstdio.Serve(input, output, diagnostics, mcpstdio.Handler{Label: "jst mcp", Name: "jackstay", Version: version.Version,
		Instructions: instructions,
		Tools:        func() any { return definitions() },
		Call:         func(params json.RawMessage) (any, func()) { return server.call(params), nil }})
}

const instructions = "jackstay's commands for this checkout, run as the jst CLI runs them. " +
	"test.run, checks.wait, review.run, branch.start, batch.new, batch.add, land.run and land.confirm start a run and answer with its id at once: " +
	"call runs.status with that id until its state is not running; its outcome_line is the line the CLI ends with. " +
	"An operation that changes something takes a request_key: with it, a call whose answer was lost can be repeated and runs once. " +
	"land.confirm merges the change on the host: call it only after a person approved that merge."

// opError is an operation's refusal: a stable code and what went wrong.
type opError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// The error codes (docs/reference/mcp.md).
const (
	codeInvalidArgument  = "invalid_argument"
	codeUnknownOperation = "unknown_operation"
	codeNotACheckout     = "not_a_checkout"
	codeInvalidSettings  = "invalid_settings"
	codeUnknownScope     = "unknown_scope"
	codeRunNotFound      = "run_not_found"
	codeBusy             = "busy"
	codeTimeout          = "timeout"
	codeInsideRun        = "inside_run"
	codeFailed           = "failed"
	// The refusals of a call with a request key (requests.go).
	codeRequestKeyReused  = "request_key_reused"
	codeRequestInProgress = "request_in_progress"
	codeOutcomeUnknown    = "outcome_unknown"
)

var errorCodes = []string{codeInvalidArgument, codeUnknownOperation, codeNotACheckout, codeInvalidSettings, codeUnknownScope, codeRunNotFound,
	codeBusy, codeTimeout, codeInsideRun, codeFailed, codeRequestKeyReused, codeRequestInProgress, codeOutcomeUnknown}

func refuse(code, format string, values ...any) *opError {
	return &opError{Code: code, Message: fmt.Sprintf(format, values...)}
}

// failure is an operation's refusal as a tool's answer.
func failure(problem *opError) map[string]any {
	return map[string]any{"content": []map[string]string{{"type": "text", "text": "error " + problem.Code + ": " + problem.Message}},
		"structuredContent": map[string]any{"error": problem}, "isError": true}
}

// answer is a result as a tool's answer: structured, with a short text.
func answer(result any, text string) map[string]any {
	encoded, err := json.Marshal(result)
	if err != nil || len(encoded) > mcpstdio.MaxResultBytes {
		return failure(refuse(codeFailed, "the result exceeds its size limit"))
	}
	return map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "structuredContent": result}
}

func (server *Server) call(params json.RawMessage) any {
	_, span := telemetry.Start(context.Background(), "mcp.call", telemetry.Options{}) // under the command span
	var refused *opError
	defer func() { endCall(span, refused) }()
	refusal := func(problem *opError) map[string]any {
		refused = problem
		return failure(problem)
	}
	var asked struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if strictjson.UnmarshalOpen(params, &asked) != nil {
		return refusal(refuse(codeInvalidArgument, "the call's parameters cannot be read"))
	}
	operation, found := operationNamed(asked.Name)
	if !found {
		return refusal(refuse(codeUnknownOperation, "no operation %q; tools/list names them", asked.Name))
	}
	recordCall(span, operation.name, arguments{})
	input, problem := readArguments(operation, asked.Arguments)
	if problem != nil {
		return refusal(problem)
	}
	recordCall(span, operation.name, input)
	input.span = span
	var result any
	var text string
	if input.RequestKey != "" {
		result, text, problem = server.once(operation, input, asked.Arguments)
	} else {
		result, text, problem = operation.handle(server, input)
	}
	if problem != nil {
		return refusal(problem)
	}
	switch made := result.(type) {
	case commandResult:
		span.Set(attribute.Int(telemetry.AttrExitCode, made.ExitStatus))
	case heldResult:
		span.Set(attribute.Int(telemetry.AttrExitCode, made.ExitStatus))
	case map[string]any:
		if run, found := made["run"].(runView); found {
			span.Set(attribute.String(telemetry.AttrMCPRunID, run.ID))
		}
	}
	return answer(result, text)
}

// recordCall puts a call's operation and its safe arguments on its span: names, numbers and ids,
// never free text (title, body, reason, focus, subject, a stage or a check), the environment or a token. The checkout is
// recorded by place, once it is one: a refused repo is never written.
func recordCall(span *telemetry.Span, operation string, input arguments) {
	attributes := []attribute.KeyValue{attribute.String(telemetry.AttrMCPOperation, operation)}
	for _, text := range [][2]string{{telemetry.AttrMCPScope, input.Scope}, {telemetry.AttrMCPTask, input.Task}} {
		if text[1] != "" {
			attributes = append(attributes, attribute.String(text[0], text[1]))
		}
	}
	if input.Change > 0 {
		attributes = append(attributes, attribute.Int(telemetry.AttrMCPChange, input.Change))
	}
	named := append(slices.Clone(input.Cards), input.Closes...)
	if input.Card != "" {
		named = append(named, input.Card)
	}
	if cards := slices.Compact(slices.Sorted(slices.Values(named))); len(cards) > 0 {
		attributes = append(attributes, attribute.StringSlice(telemetry.AttrMCPCards, cards))
	}
	span.Set(attributes...)
}

// endCall ends a call's span: ok, refused with its code, or failed (the code failed or timeout:
// the server could not do what was asked; only that is an error).
func endCall(span *telemetry.Span, problem *opError) {
	switch {
	case problem == nil:
		span.End("ok")
	case problem.Code == codeFailed || problem.Code == codeTimeout:
		span.Set(attribute.String(telemetry.AttrMCPErrorCode, problem.Code))
		span.Fail(problem.Code, "the operation failed") // its message may quote a command's words
		span.End("failed")
	default:
		span.Set(attribute.String(telemetry.AttrMCPErrorCode, problem.Code))
		span.End("refused")
	}
}

// readArguments are a call's arguments, refused when one is not the operation's or is missing.
func readArguments(operation operation, raw json.RawMessage) (arguments, *opError) {
	var input arguments
	if len(raw) == 0 { // left out; an explicit null is no object, refused below
		raw = json.RawMessage("{}")
	}
	members, err := strictjson.Members(raw)
	if err != nil {
		return input, refuse(codeInvalidArgument, "the arguments are not one JSON object")
	}
	given := map[string]bool{}
	for _, member := range members {
		field, known := operation.properties[member.Name]
		if !known {
			return input, refuse(codeInvalidArgument, "%s takes no argument %q", operation.name, member.Name)
		}
		if problem := field.check(member.Name, member.Value); problem != nil {
			return input, problem
		}
		given[member.Name] = true
	}
	for _, name := range operation.required {
		if !given[name] {
			return input, refuse(codeInvalidArgument, "%s needs %q", operation.name, name)
		}
	}
	if err := strictjson.Unmarshal(raw, &input); err != nil {
		return input, refuse(codeInvalidArgument, "an argument has the wrong type: %v", err)
	}
	// A card named twice is one card, as a binding and a Card: line hold it: first seen first.
	input.Cards, input.Closes = firstSeen(input.Cards), firstSeen(input.Closes)
	return input, nil
}

// firstSeen is values without repeats, in the order they first came.
func firstSeen(values []string) []string {
	var kept []string
	for _, value := range values {
		if !slices.Contains(kept, value) {
			kept = append(kept, value)
		}
	}
	return kept
}

// place is the checkout input names, its settings usable, carrying the call's span.
func (server *Server) place(input arguments) (checkout, *opError) {
	place, problem := server.anyPlace(input)
	if problem == nil {
		problem = place.unusable
	}
	return place, problem
}

// anyPlace is place for an operation that needs no settings: its jackstay.json may be unusable. A call
// with a request key was given its checkout already (once).
func (server *Server) anyPlace(input arguments) (checkout, *opError) {
	if input.request != nil {
		place := input.request.place
		place.request = input.request
		return place, nil
	}
	place, problem := server.checkout(input.Repo)
	if problem == nil && input.span != nil {
		input.span.Set(attribute.String(telemetry.AttrMCPRepo, place.dir))
	}
	place.span = input.span
	return place, problem
}

// checkout is the repository a call runs in.
type checkout struct {
	// span is the call's (nil outside one): the commands it runs go under it.
	span *telemetry.Span
	// request is the call's when it gave a request key, else nil: what it runs is recorded under it.
	request *request
	// dir is the folder commands run in; top is its git checkout's top.
	dir, top string
	// name is the project's; "" when an unusable jackstay.json does not say it.
	name   string
	config config.Config
	// unusable is the refusal of a call that needs the settings while jackstay.json cannot be used,
	// else nil; config is then empty.
	unusable *opError
}

// checkout is the checkout repo names (the server's own when ""): a git checkout or worktree with a
// jackstay.json inside it, read as it is now, usable or not.
func (server *Server) checkout(repo string) (checkout, *opError) {
	path := repo
	if path == "" {
		path = server.repo
	}
	if path == "" {
		return checkout{}, refuse(codeNotACheckout, "no repository: give repo, or start jst mcp in a checkout or with --repo")
	}
	if !filepath.IsAbs(path) {
		return checkout{}, refuse(codeNotACheckout, "%s is not an absolute path", path)
	}
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		return checkout{}, refuse(codeNotACheckout, "%s is not a folder", path)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	top, err := (gitcli.Git{Dir: path}).Line(ctx, "rev-parse", "--show-toplevel")
	if err != nil || top == "" {
		return checkout{}, refuse(codeNotACheckout, "%s is not in a git checkout", path)
	}
	root, file := config.Find(path)
	if file == "" || !inside(top, root) {
		return checkout{}, refuse(codeNotACheckout, "%s has no %s inside its checkout %s", path, config.Name, top)
	}
	found, err := project.Open(path, nil)
	if err != nil {
		return checkout{dir: path, top: top, name: nameIn(root, file, path),
			unusable: refuse(codeInvalidSettings, "%v (`jst check` judges the file)", err)}, nil
	}
	return checkout{dir: path, top: top, name: found.Name, config: found.Config}, nil
}

// nameIn is the project's name as a jackstay.json that cannot be used still says it; "" when the
// file is not JSON, or its `project` is no name: the folder's name may then be another project's.
func nameIn(root, file, start string) string {
	data, err := os.ReadFile(file) // #nosec G304 -- the checkout's own jackstay.json
	if err != nil {
		return ""
	}
	parsed, err := config.Parse(data)
	if err != nil {
		return ""
	}
	if name, given := parsed["project"]; given {
		if text, _ := name.(string); strings.TrimSpace(text) == "" {
			return ""
		}
	}
	return config.ProjectName(root, parsed, start)
}

// inside says whether path is folder or below it, links resolved.
func inside(folder, path string) bool {
	if resolved, err := filepath.EvalSymlinks(folder); err == nil {
		folder = resolved
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	relative, err := filepath.Rel(folder, path)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

// store is the project's run store. It needs the project's name alone, so runs are read while
// jackstay.json cannot be used, unless the file does not even say that.
func (server *Server) store(place checkout) (runStore, *opError) {
	if place.name == "" {
		return runStore{}, place.unusable
	}
	folder, err := homedir.ProjectPath(place.name, "mcp-runs")
	if err == nil {
		err = durable.MakeFolder(folder, 0o700)
	}
	if err != nil {
		return runStore{}, refuse(codeFailed, "the run store cannot be used: %v", err)
	}
	return runStore{folder: folder, now: server.now}, nil
}

// environment is jackstay's own, less the chat session's token, which no operation needs.
func environment() []string {
	return slices.DeleteFunc(os.Environ(), func(pair string) bool {
		return strings.HasPrefix(pair, "JACKSTAY_CHAT_SESSION_TOKEN=")
	})
}

// commandResult is what an operation that answers in the call gives.
type commandResult struct {
	Command    string          `json:"command"`
	ExitStatus int             `json:"exit_status"`
	Outcome    string          `json:"outcome"`
	Stdout     string          `json:"stdout,omitempty"`
	Stderr     string          `json:"stderr,omitempty"`
	Truncated  bool            `json:"truncated,omitempty"`
	Report     json.RawMessage `json:"report,omitempty"`
	Scopes     []string        `json:"scopes,omitempty"`
	// ID and Path are cards.new_from_review's.
	ID   string `json:"id,omitempty"`
	Path string `json:"path,omitempty"`
	// BoundCards are land.plan's (boundBy).
	BoundCards []string `json:"bound_cards,omitzero"`
}

// command runs `jst WORDS` in the checkout within the server's bound. With report, standard
// output that is one JSON value is given as the report.
func (server *Server) command(place checkout, operation string, words []string, report bool) (commandResult, string, *opError) {
	parent := context.Background()
	if place.span != nil {
		parent = place.span.Context() // the command's exec span goes under the call's
	}
	if place.request != nil {
		if problem := place.request.claim(place, operation, words); problem != nil {
			return commandResult{}, "", problem
		}
	}
	ctx, cancel := context.WithTimeout(parent, server.bound)
	defer cancel()
	// The exec span keeps the command as `jst WORDS`, whatever the executable's file is called: the
	// masks know jst's free-text flags by that name.
	captured, err := supervise.CaptureTraced(ctx, append([]string{server.executable}, words...), append([]string{"jst"}, words...),
		place.dir, environment(), nil)
	if errors.Is(err, supervise.ErrDeadline) {
		return commandResult{}, "", refuse(codeTimeout, "jst %s did not end within %s", strings.Join(words, " "), server.bound)
	}
	if err != nil {
		return commandResult{}, "", refuse(codeFailed, "jst %s could not run: %v", strings.Join(words, " "), err)
	}
	status := captured.Status
	result := commandResult{Command: "jst " + strings.Join(words, " "), ExitStatus: status}
	stdout, cutOut := tailText(captured.Stdout, streamBytes)
	stderr, cutErr := tailText(captured.Stderr, streamBytes)
	result.Stderr, result.Truncated = stderr, cutOut || cutErr || captured.Incomplete != ""
	trimmed := strings.TrimSpace(string(captured.Stdout))
	if report && trimmed != "" && len(trimmed) <= reportBytes && json.Valid([]byte(trimmed)) {
		result.Report = json.RawMessage(trimmed)
	} else {
		result.Stdout = stdout
	}
	result.Outcome = outcomeOf(operation, &status, lastLine(stderr))
	text := fmt.Sprintf("%s: exit %d (%s)", result.Command, status, result.Outcome)
	shown := result.Stdout
	if result.Report != nil {
		shown = trimmed
	}
	if shown = strings.TrimSpace(shown + "\n" + stderr); shown != "" {
		if cut, _ := tailText([]byte(shown), textBytes); cut != "" {
			text += "\n\n" + cut
		}
	}
	return result, text, nil
}

// tailText is the end of data as text, at most limit bytes from a line's start, cleaned of
// escape sequences; cut says some was left out.
func tailText(data []byte, limit int) (string, bool) {
	cut := false
	if len(data) > limit {
		data, cut = data[len(data)-limit:], true
		if index := strings.IndexByte(string(data), '\n'); index >= 0 {
			data = data[index+1:]
		}
	}
	var lines []string
	for line := range strings.Lines(string(data)) {
		lines = append(lines, supervise.Clean(line))
	}
	return strings.Join(lines, "\n"), cut
}

func lastLine(text string) string {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	return lines[len(lines)-1]
}

// start begins `jst WORDS` in the checkout as a run under `jst bg` (minutes its deadline; 0 is
// jst bg's default) and answers with the run. prepare, when not nil, writes what the words need (a
// description file) and gives more words. The run's holder takes the lock of key in this worktree
// before anything runs; when another process holds it, the answer is busy and nothing ran.
func (server *Server) start(place checkout, operation, key string, words []string, minutes int,
	prepare func(store runStore, id string) ([]string, error)) (any, string, *opError) {
	store, record, problem := server.record(place, operation, key, func(store runStore, id string) ([]string, error) {
		command := append([]string{"jst"}, words...)
		if prepare == nil {
			return command, nil
		}
		more, err := prepare(store, id)
		return append(command, more...), err
	})
	if problem != nil {
		return nil, "", problem
	}
	argv := []string{server.executable, "bg"}
	if minutes > 0 {
		argv = append(argv, "--for", strconv.Itoa(minutes))
	}
	argv = append(append(argv, "--name", "mcp-"+record.ID, "--", server.executable), record.Command[1:]...)
	env := environment()
	if place.span != nil {
		env = telemetry.ChildEnv(env, place.span) // the run's processes go under the call's span
	}
	pid, report, err := store.launch(record.ID, server.holder, argv, store.lockFile(place.top, key), place.dir, env, server.holdWait)
	switch {
	case err != nil:
		store.remove(record.ID) // nothing ran
		return nil, "", refuse(codeFailed, "the run could not start: %v", err)
	case report == reportBusy:
		store.remove(record.ID) // nothing ran
		return nil, "", refuse(codeBusy, "a %s run is still running in this worktree; runs.list names it", key)
	case report != reportHeld:
		_ = syscall.Kill(-pid, syscall.SIGKILL) // its own process group (Setsid)
		_ = store.writeEnd(record.ID, exitNotRun)
		return nil, "", refuse(codeFailed, "the run's holder did not start within %s; it was stopped", server.holdWait)
	}
	record.PID = pid
	_ = store.write(record)
	return server.answerRun(store, record)
}

// record keeps a new run for status and listing, naming this server's process until its holder
// does; it is no lock (the holder's is). It refuses a run past runsRunning of this server's.
// command gives the run's words once its id is known.
func (server *Server) record(place checkout, operation, key string,
	command func(store runStore, id string) ([]string, error)) (runStore, runRecord, *opError) {
	store, problem := server.store(place)
	if problem != nil {
		return runStore{}, runRecord{}, problem
	}
	store.prune()
	server.mutex.Lock()
	defer server.mutex.Unlock()
	running := server.started[:0]
	for _, each := range server.started {
		if record, found, err := each.store.read(each.id); err == nil && found && each.store.running(record) {
			running = append(running, each)
		}
	}
	server.started = running
	if len(running) >= runsRunning {
		return runStore{}, runRecord{}, refuse(codeBusy, "this server has %d runs running, the most it starts at once", len(running))
	}
	id, err := store.newID()
	if err != nil {
		return runStore{}, runRecord{}, refuse(codeFailed, "a run id cannot be made: %v", err)
	}
	words, err := command(store, id)
	if err != nil {
		store.remove(id)
		return runStore{}, runRecord{}, refuse(codeFailed, "the run cannot be prepared: %v", err)
	}
	record := runRecord{ID: id, Operation: operation, Key: key, Worktree: place.top, Command: words,
		Started: server.now().UTC().Format(time.RFC3339), PID: os.Getpid()}
	if place.request != nil {
		record.RequestKey, record.Request = place.request.key, place.request.sum
	}
	if err := store.write(record); err != nil {
		store.remove(id)
		return runStore{}, runRecord{}, refuse(codeFailed, "the run cannot be recorded: %v", err)
	}
	server.started = append(server.started, startedRun{store: store, id: id})
	return store, record, nil
}

// answerRun is a started run as the operation's answer.
func (server *Server) answerRun(store runStore, record runRecord) (any, string, *opError) {
	view := store.view(record, 0)
	text := fmt.Sprintf("run %s started: %s\ncall runs.status with id %q until its state is not running", record.ID, view.Command, record.ID)
	return map[string]any{"run": view}, text, nil
}

// startConfirm runs `jst land --confirm` inside the server with the number and head a person
// approved, as a run read like any other. It holds the landing's lock in this worktree itself, as
// a land.run's holder does, until the merge ends; it lives as long as the server.
func (server *Server) startConfirm(place checkout, number int, head string, args []string) (any, string, *opError) {
	if err := server.insideRun(); err != nil {
		return nil, "", refuse(codeInsideRun, "%v", err)
	}
	store, problem := server.store(place)
	if problem != nil {
		return nil, "", problem
	}
	held, err := takeLock(store.lockFile(place.top, keyLand))
	if errors.Is(err, flock.ErrBusy) {
		return nil, "", refuse(codeBusy, "a %s run is still running in this worktree; runs.list names it", keyLand)
	}
	if err != nil {
		return nil, "", refuse(codeFailed, "the landing's lock cannot be taken: %v", err)
	}
	store, record, problem := server.record(place, opLandConfirm, keyLand, func(runStore, string) ([]string, error) {
		return append([]string{"jst", "land", "--confirm"}, args...), nil
	})
	if problem != nil {
		held.Release()
		return nil, "", problem
	}
	if err := nameHolder(held, record.ID); err != nil {
		held.Release()
		_ = store.writeEnd(record.ID, exitNotRun)
		return nil, "", refuse(codeFailed, "the landing's lock cannot name the run: %v", err)
	}
	log, err := os.OpenFile(store.logPath(record.ID), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600) // #nosec G304 -- the run's own log
	if err != nil {
		held.Release()
		_ = store.writeEnd(record.ID, exitNotRun)
		return nil, "", refuse(codeFailed, "the run's log cannot be written: %v", err)
	}
	go func() {
		defer held.Release()
		defer func() { _ = log.Close() }()
		status := server.confirm(args, place.dir, number, head, log, log)
		_ = store.writeEnd(record.ID, status)
	}()
	return server.answerRun(store, record)
}
