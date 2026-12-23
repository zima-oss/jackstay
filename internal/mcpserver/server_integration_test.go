//go:build integration

package mcpserver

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
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	_ "github.com/zima-oss/jackstay/internal/branch" // the real jst batch and jst cards held
	"github.com/zima-oss/jackstay/internal/cardbinding"
	"github.com/zima-oss/jackstay/internal/cli"
	"github.com/zima-oss/jackstay/internal/flock"
	"github.com/zima-oss/jackstay/internal/gitcli"
	_ "github.com/zima-oss/jackstay/internal/procs/background" // the real jst bg
	"github.com/zima-oss/jackstay/internal/telemetry"
	"github.com/zima-oss/jackstay/internal/telemetry/journal"
	"github.com/zima-oss/jackstay/internal/telemetry/mask"
	"github.com/zima-oss/jackstay/internal/telemetry/telemetrytest"
	"github.com/zima-oss/jackstay/internal/testrepo"
)

// fakeJst stands for the jst binary: `bg ... -- COMMAND` runs COMMAND, and each command the test
// asks for prints what the real one would end with.
const fakeJst = `#!/bin/sh
if [ "$1" = bg ]; then
	while [ "$1" != -- ]; do shift; done
	shift
	echo "jst bg: 1-2 (mcp) started"
	echo "jst bg: traceparent $TRACEPARENT"
	"$@"
	exit $?
fi
case "$*" in
	"test list") echo "scopes: x-fast" ;;
	"test x-fast") echo "step one"; echo "jst test: outcome=passed scope=x-fast" >&2 ;;
	"test x-slow") echo "step one"; while [ ! -s "$JST_TEST_GO" ]; do sleep 0.05; done; echo "jst test: outcome=failed scope=x-slow" >&2; exit 1 ;;
	"status --json") echo '{"schema":1,"kind":"repository"}' ;;
	"checks status"|"checks status 7") echo "1 check pending"; exit 3 ;;
	"start feat/x --card T-1") echo "branch feat/x on origin/main (abc1234)"; echo "branch feat/x is work for T-1 (jst land reads it)"; echo "worktree /w/feat-x"; echo "cd /w/feat-x" ;;
	"start feat/x --card T-404") echo "jst start: card T-404 has no file" >&2; exit 2 ;;
	"start feat/y") echo "branch feat/y on origin/main (abc1234)"; echo "worktree /w/feat-y"; echo "cd /w/feat-y" ;;
	"cards new --from-review t 2 --finding r2-codex-F1 --json") echo '{"id":"T-7","path":"cards/T-7-a-finding.md","from_review":{"task":"t","round":2,"finding":"r2-codex-F1"}}' ;;
	"cards new --from-review feat/parser 2 --finding r2-codex-F1 --json") echo '{"id":"T-8","path":"cards/T-8-a-finding.md"}' ;;
	"review check --task feat/parser main..HEAD") echo "clear" ;;
	"land --card T-1 --closes T-1 --plan") echo "plan: closes T-1" ;;
	"land --title a secret title --card T-1 --plan") echo "plan: open" ;;
	"land --plan") echo "jst land: a new change request needs --title" >&2; echo "jst land: invalid" >&2; exit 2 ;;
	"land --title late --plan") echo "jst land: asking the host: context deadline exceeded" >&2; echo "jst land: pending" >&2; exit 3 ;;
	"land status") echo "pr      none open for this branch" ;;
	"land status --change 7") echo "pr      #7 CLEAN"; echo "1 check failing"; exit 1 ;;
	*) echo "unexpected: $*" >&2; exit 64 ;;
esac
`

// client drives one in-process connection of the server.
type client struct {
	t       *testing.T
	input   io.WriteCloser
	answers *bufio.Scanner
	next    int
	ended   chan int
}

func connect(t *testing.T, server *Server) *client {
	t.Helper()
	inputReader, inputWriter := io.Pipe()
	outputReader, outputWriter := io.Pipe()
	ended := make(chan int, 1)
	go func() {
		ended <- server.Serve(inputReader, outputWriter, io.Discard)
		_ = outputWriter.Close()
	}()
	answers := bufio.NewScanner(outputReader)
	answers.Buffer(make([]byte, 0, 1<<20), 2<<20)
	connection := &client{t: t, input: inputWriter, answers: answers, ended: ended}
	t.Cleanup(func() {
		_ = inputWriter.Close()
		<-ended
	})
	return connection
}

func (connection *client) request(method string, params any) map[string]any {
	connection.t.Helper()
	connection.send(method, params)
	return connection.receive(method)
}

// send asks without waiting for the answer, which receive reads.
func (connection *client) send(method string, params any) {
	connection.t.Helper()
	connection.next++
	data, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": connection.next, "method": method, "params": params})
	if err != nil {
		connection.t.Fatal(err)
	}
	if _, err := connection.input.Write(append(data, '\n')); err != nil {
		connection.t.Fatal(err)
	}
}

func (connection *client) receive(method string) map[string]any {
	connection.t.Helper()
	if !connection.answers.Scan() {
		connection.t.Fatalf("%s: no answer", method)
	}
	var answer map[string]any
	if err := json.Unmarshal(connection.answers.Bytes(), &answer); err != nil {
		connection.t.Fatal(err)
	}
	if answer["error"] != nil {
		connection.t.Fatalf("%s: %v", method, answer["error"])
	}
	return answer["result"].(map[string]any)
}

// call is a tools/call's structured content, and whether it is an error.
func (connection *client) call(name string, arguments map[string]any) (map[string]any, bool) {
	connection.t.Helper()
	result := connection.request("tools/call", map[string]any{"name": name, "arguments": arguments})
	structured, _ := result["structuredContent"].(map[string]any)
	content, _ := result["content"].([]any)
	if structured == nil || len(content) == 0 {
		connection.t.Fatalf("%s: no structured content and text: %v", name, result)
	}
	return structured, result["isError"] == true
}

// errorCode is a refused call's code.
func (connection *client) errorCode(name string, arguments map[string]any) string {
	connection.t.Helper()
	structured, isError := connection.call(name, arguments)
	if !isError {
		connection.t.Fatalf("%s %v was not refused: %v", name, arguments, structured)
	}
	return structured["error"].(map[string]any)["code"].(string)
}

// runUntilEnded reads a run until it is no longer running.
func (connection *client) runUntilEnded(id string) map[string]any {
	connection.t.Helper()
	limit := time.Now().Add(2 * time.Minute)
	for {
		structured, isError := connection.call(opRunsStatus, map[string]any{"id": id})
		if isError {
			connection.t.Fatalf("runs.status: %v", structured)
		}
		run := structured["run"].(map[string]any)
		if run["state"] != stateRunning {
			return run
		}
		if time.Now().After(limit) {
			connection.t.Fatalf("run %s still running: %v", id, run)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

type harness struct {
	repo   *testrepo.Repo
	server *Server
	client *client
	// release lets the x-slow scope end.
	release string
	// confirmed are the calls of land --confirm.
	confirmed chan string
}

// bind binds main to cards, as `jst start --card` binds the branch it makes; none unbinds it.
func (harness *harness) bind(ids ...string) {
	harness.repo.T.Helper()
	if err := cardbinding.Set(harness.repo.T.Context(), gitcli.Git{Dir: harness.repo.Root}, "main", ids); err != nil {
		harness.repo.T.Fatal(err)
	}
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	t.Setenv("JACKSTAY_HOME", t.TempDir())
	repo := testrepo.New(t, map[string]string{"jackstay.json": `{"jackstay_schema": 6, "project": "fixture", "test": {"scopes": {` +
		`"x-fast": {"run": ["true"]}, "x-slow": {"run": ["true"]}}}}`})
	bin := t.TempDir()
	executable := filepath.Join(bin, "jst")
	if err := os.WriteFile(executable, []byte(fakeJst), 0o700); err != nil {
		t.Fatal(err)
	}
	release := filepath.Join(bin, "go")
	t.Setenv("JST_TEST_GO", release)
	// A test that fails before it lets x-slow end leaves none waiting.
	t.Cleanup(func() { _ = os.WriteFile(release, []byte("go\n"), 0o600) })
	server := NewServer(executable)
	server.repo = repo.Root
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MCP_TEST_HOLDER", "1")
	t.Setenv("MCP_TEST_FAKE_JST", executable)
	server.holder = []string{self}
	server.insideRun = func() error { return nil }
	confirmed := make(chan string, 1)
	server.confirm = func(args []string, dir string, number int, head string, stdout, stderr io.Writer) int {
		fmt.Fprintln(stdout, "plan: merge")
		fmt.Fprintln(stderr, "jst land: landed")
		confirmed <- fmt.Sprintf("%s %d %s %s", strings.Join(args, " "), number, head, dir)
		return 0
	}
	harness := &harness{repo: repo, server: server, release: release, confirmed: confirmed}
	harness.client = connect(t, server)
	harness.client.request("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "test", "version": "1"}})
	return harness
}

func TestAClientListsTheOperationsAndRunsAScopeToItsOutcome(t *testing.T) {
	harness := newHarness(t)
	listed := harness.client.request("tools/list", map[string]any{})["tools"].([]any)
	var names []string
	for _, tool := range listed {
		names = append(names, tool.(map[string]any)["name"].(string))
	}
	for _, name := range []string{opTestRun, opRunsStatus, opLandConfirm, opStatusRepository, opChecksStatus} {
		if !slices.Contains(names, name) {
			t.Fatalf("tools/list lacks %s: %v", name, names)
		}
	}

	status, isError := harness.client.call(opStatusRepository, map[string]any{})
	if isError || status["exit_status"] != 0.0 || status["outcome"] != "complete" || status["report"].(map[string]any)["kind"] != "repository" {
		t.Fatalf("status.repository: %v", status)
	}
	checks, isError := harness.client.call(opChecksStatus, map[string]any{})
	if isError || checks["exit_status"] != 3.0 || checks["outcome"] != "pending" || !strings.Contains(checks["stdout"].(string), "pending") {
		t.Fatalf("checks.status: %v", checks)
	}
	scopes, _ := harness.client.call(opTestList, map[string]any{})
	if fmt.Sprint(scopes["scopes"]) != "[x-fast x-slow]" {
		t.Fatalf("test.list: %v", scopes)
	}

	started, isError := harness.client.call(opTestRun, map[string]any{"scope": "x-fast"})
	if isError {
		t.Fatalf("test.run: %v", started)
	}
	run := started["run"].(map[string]any)
	if run["command"] != "jst test x-fast" || run["id"] == "" {
		t.Fatalf("the run: %v", run)
	}
	ended := harness.client.runUntilEnded(run["id"].(string))
	if ended["state"] != stateEnded || ended["exit_status"] != 0.0 || ended["outcome"] != "passed" ||
		ended["outcome_line"] != "jst test: outcome=passed scope=x-fast" {
		t.Fatalf("the ended run: %v", ended)
	}
	listedRuns, _ := harness.client.call(opRunsList, map[string]any{})
	if runs := listedRuns["runs"].([]any); len(runs) != 1 || runs[0].(map[string]any)["id"] != run["id"] {
		t.Fatalf("runs.list: %v", listedRuns)
	}
}

func TestARunningScopeIsBusyUntilItEndsAndIsReadByAnotherConnection(t *testing.T) {
	harness := newHarness(t)
	started, isError := harness.client.call(opTestRun, map[string]any{"scope": "x-slow"})
	if isError {
		t.Fatalf("test.run: %v", started)
	}
	id := started["run"].(map[string]any)["id"].(string)
	if code := harness.client.errorCode(opTestRun, map[string]any{"scope": "x-slow"}); code != codeBusy {
		t.Fatalf("a second x-slow: %s", code)
	}
	running, _ := harness.client.call(opRunsStatus, map[string]any{"id": id})
	if running["run"].(map[string]any)["state"] != stateRunning {
		t.Fatalf("not running: %v", running)
	}
	if err := os.WriteFile(harness.release, []byte("go\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	other := connect(t, harness.server)
	other.request("initialize", map[string]any{"protocolVersion": "2025-11-25"})
	ended := other.runUntilEnded(id)
	if ended["exit_status"] != 1.0 || ended["outcome"] != "failed" {
		t.Fatalf("the ended run: %v", ended)
	}
}

func TestRefusalsCarryTheirCodes(t *testing.T) {
	harness := newHarness(t)
	notAProject := t.TempDir()
	cases := []struct {
		name      string
		arguments map[string]any
		code      string
	}{
		{opTestRun, map[string]any{"scope": "x-none"}, codeUnknownScope},
		{opTestRun, map[string]any{"scope": "x-fast", "repo": notAProject}, codeNotACheckout},
		{opTestRun, map[string]any{"scope": "x-fast", "repo": "relative/path"}, codeNotACheckout},
		{opTestRun, map[string]any{"scope": "x-fast", "range": "main..HEAD"}, codeInvalidArgument},
		{opRunsStatus, map[string]any{"id": "20261221T120000-abcdef"}, codeRunNotFound},
		{opReviewRun, map[string]any{"range": "--exec..HEAD", "task": "t"}, codeInvalidArgument},
		{"land.merge", map[string]any{}, codeUnknownOperation},
		{opLandConfirm, map[string]any{}, codeInvalidArgument},
		{opLandConfirm, map[string]any{"change": 7, "head": "HEAD"}, codeInvalidArgument},
		{opLandConfirm, map[string]any{"change": -7, "head": strings.Repeat("a", 40)}, codeInvalidArgument},
		{opRunsStatus, map[string]any{"id": "20261221T120000-abcdef", "lines": -1}, codeInvalidArgument},
		{opCardsFromReview, map[string]any{"task": "-x", "round": 2, "finding": "r2-codex-F1"}, codeInvalidArgument},
		{opCardsFromReview, map[string]any{"task": "feat/a\nb", "round": 2, "finding": "r2-codex-F1"}, codeInvalidArgument},
		{opReviewCheck, map[string]any{"range": "main..HEAD", "task": "/feat"}, codeInvalidArgument},
	}
	for _, each := range cases {
		if code := harness.client.errorCode(each.name, each.arguments); code != each.code {
			t.Errorf("%s %v: %s, want %s", each.name, each.arguments, code, each.code)
		}
	}
}

func TestConfirmInsideARunIsRefusedAndRecordsNoRun(t *testing.T) {
	harness := newHarness(t)
	harness.server.insideRun = func() error { return errors.New("under a run") }
	if code := harness.client.errorCode(opLandConfirm, map[string]any{"change": 7, "head": strings.Repeat("ab", 20)}); code != codeInsideRun {
		t.Fatalf("refused with %s", code)
	}
	runs, _ := harness.client.call(opRunsList, map[string]any{})
	if list := runs["runs"].([]any); len(list) != 0 || len(harness.confirmed) != 0 {
		t.Fatalf("a run was made: %v", list)
	}
}

func TestConfirmRunsTheLandingWithTheApprovedNumber(t *testing.T) {
	harness := newHarness(t)
	head := strings.Repeat("ab", 20)
	started, isError := harness.client.call(opLandConfirm, map[string]any{"change": 7, "head": head})
	if isError {
		t.Fatalf("land.confirm: %v", started)
	}
	run := started["run"].(map[string]any)
	if run["command"] != "jst land --confirm --change 7" {
		t.Fatalf("the run: %v", run)
	}
	if got, want := <-harness.confirmed, "--change 7 7 "+head+" "+harness.repo.Root; got != want {
		t.Fatalf("confirmed %q, want %q", got, want)
	}
	ended := harness.client.runUntilEnded(run["id"].(string))
	if ended["outcome"] != "landed" || ended["outcome_line"] != "jst land: landed" {
		t.Fatalf("the ended run: %v", ended)
	}
	var log bytes.Buffer
	data, err := os.ReadFile(ended["log"].(string))
	if err != nil {
		t.Fatal(err)
	}
	log.Write(data)
	if !strings.Contains(log.String(), "plan: merge") {
		t.Fatalf("the log: %q", log.String())
	}
}

// TestMain lets this test binary stand for `jst mcp hold`, the holder a launched run lives in,
// and, given as the server's jst, for the real `jst bg` with the fake for every other command
// (with MCP_TEST_REAL, the real command).
func TestMain(m *testing.M) {
	if os.Getenv("MCP_TEST_HOLDER") == "1" {
		switch {
		case len(os.Args) > 1 && strings.HasPrefix(os.Args[1], "--"):
			os.Exit(holdMain(os.Args[1:], os.Stderr))
		case len(os.Args) > 1 && (os.Args[1] == "bg" || os.Getenv("MCP_TEST_REAL") == "1"):
			os.Exit(cli.Dispatch(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
		default:
			fake := os.Getenv("MCP_TEST_FAKE_JST")
			err := syscall.Exec("/bin/sh", append([]string{"sh", fake}, os.Args[1:]...), os.Environ()) // #nosec G204 -- the test's fake
			fmt.Fprintln(os.Stderr, err)
			os.Exit(127)
		}
	}
	status := m.Run()
	if builtFolder != "" {
		_ = os.RemoveAll(builtFolder)
	}
	os.Exit(status)
}

// startSlow starts x-slow through server as an operation would, without a connection.
func startSlow(t *testing.T, server *Server) (string, *opError) {
	t.Helper()
	place, problem := server.checkout("")
	if problem != nil {
		t.Fatal(problem)
	}
	answer, _, problem := server.start(place, opTestRun, "test x-slow", []string{"test", "x-slow"}, 0, nil)
	if problem != nil {
		return "", problem
	}
	return answer.(map[string]any)["run"].(runView).ID, nil
}

// secondServer is another server of the same checkout and holder: another client.
func (harness *harness) secondServer() *Server {
	server := NewServer(harness.server.executable)
	server.repo, server.holder = harness.server.repo, harness.server.holder
	return server
}

// Two servers (two clients) starting the same kind of run at once: one runs, the others are busy.
func TestTwoServersNeverBothRunOneKindOfRun(t *testing.T) {
	harness := newHarness(t)
	servers := []*Server{harness.server, harness.secondServer()}
	results := make(chan *opError, 2*len(servers))
	for range 2 {
		for _, server := range servers {
			go func() {
				_, problem := startSlow(t, server)
				results <- problem
			}()
		}
	}
	running, busy := 0, 0
	for range 2 * len(servers) {
		switch problem := <-results; {
		case problem == nil:
			running++
		case problem.Code == codeBusy:
			busy++
		default:
			t.Fatal(problem)
		}
	}
	if running != 1 || busy != 3 {
		t.Fatalf("%d running and %d busy, want 1 and 3", running, busy)
	}
	harness.releaseSlow(t)
}

// The server that started a run is gone (its holder lives on): another client is busy while it
// runs and runs once it ended; never both.
func TestARunOutlivesItsServerAndKeepsItsKindBusy(t *testing.T) {
	harness := newHarness(t)
	id, problem := startSlow(t, harness.server)
	if problem != nil {
		t.Fatal(problem)
	}
	other := harness.secondServer()
	if _, problem := startSlow(t, other); problem == nil || problem.Code != codeBusy {
		t.Fatalf("a second x-slow from another server: %v", problem)
	}
	harness.releaseSlow(t)
	harness.client.runUntilEnded(id)
	if _, problem := startSlow(t, other); problem != nil {
		t.Fatalf("x-slow after the first ended: %v", problem)
	}
	harness.releaseSlow(t)
}

// A holder that dies gives its lock back: the next run of its kind runs, and the dead one is lost.
func TestAHolderThatDiesReleasesItsKind(t *testing.T) {
	harness := newHarness(t)
	id, problem := startSlow(t, harness.server)
	if problem != nil {
		t.Fatal(problem)
	}
	place, _ := harness.server.checkout("")
	store, _ := harness.server.store(place)
	record, _, _ := store.read(id)
	if err := syscall.Kill(-record.PID, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	limit := time.Now().Add(10 * time.Second)
	for store.running(record) && time.Now().Before(limit) {
		time.Sleep(20 * time.Millisecond)
	}
	if _, problem := startSlow(t, harness.server); problem != nil {
		t.Fatalf("x-slow after its holder died: %v", problem)
	}
	if view := store.view(record, 0); view.State != stateLost {
		t.Fatalf("the killed run: %+v", view)
	}
	harness.releaseSlow(t)
}

// land.confirm takes the landing's lock itself: while another process holds it, it is busy.
func TestConfirmIsBusyWhileTheLandingsLockIsHeld(t *testing.T) {
	harness := newHarness(t)
	place, _ := harness.server.checkout("")
	store, _ := harness.server.store(place)
	held, err := flock.TryFile(store.lockFile(place.top, keyLand))
	if err != nil {
		t.Fatal(err)
	}
	head := strings.Repeat("ab", 20)
	if code := harness.client.errorCode(opLandConfirm, map[string]any{"change": 7, "head": head}); code != codeBusy {
		t.Fatalf("code %s", code)
	}
	held.Release()
	started, isError := harness.client.call(opLandConfirm, map[string]any{"change": 7, "head": head})
	if isError {
		t.Fatal(started)
	}
	<-harness.confirmed
	harness.client.runUntilEnded(started["run"].(map[string]any)["id"].(string))
}

// A holder that never reports is stopped within the bound; its run is ended, and the kind is free.
func TestAHolderThatNeverReportsIsStoppedAndItsRunEnded(t *testing.T) {
	harness := newHarness(t)
	holder := harness.server.holder
	harness.server.holder = []string{"/bin/sh", "-c", "sleep 30", "sh"}
	harness.server.holdWait = 300 * time.Millisecond
	if code := harness.client.errorCode(opTestRun, map[string]any{"scope": "x-fast"}); code != codeFailed {
		t.Fatalf("code %s", code)
	}
	runs, _ := harness.client.call(opRunsList, map[string]any{})
	list := runs["runs"].([]any)
	if len(list) != 1 {
		t.Fatalf("runs %v", list)
	}
	if run := list[0].(map[string]any); run["state"] != stateEnded || run["exit_status"] != float64(exitNotRun) {
		t.Fatalf("run %v", run)
	}
	harness.server.holder, harness.server.holdWait = holder, holdWait
	started, isError := harness.client.call(opTestRun, map[string]any{"scope": "x-fast"})
	if isError {
		t.Fatalf("the kind is still held: %v", started)
	}
	harness.client.runUntilEnded(started["run"].(map[string]any)["id"].(string))
}

// releaseSlow lets every x-slow run end, and waits until every run in the store is over.
func (harness *harness) releaseSlow(t *testing.T) {
	t.Helper()
	if err := os.WriteFile(harness.release, []byte("go\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	place, _ := harness.server.checkout("")
	store, _ := harness.server.store(place)
	for limit := time.Now().Add(10 * time.Second); ; {
		ids, _ := store.ids()
		running := false
		for _, id := range ids {
			if record, found, _ := store.read(id); found && store.running(record) {
				running = true
			}
		}
		if !running {
			return
		}
		if time.Now().After(limit) {
			t.Fatal("runs still running after x-slow was released")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// The lock outlives the holder: the real `jst bg` and the command it starts in a session of its
// own inherit the locked file, so killing the holder after the command started leaves its kind
// busy until the command ends, and free after.
func TestKillingTheHolderLeavesTheKindBusyUntilTheCommandEnds(t *testing.T) {
	harness := newHarness(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	harness.server.executable = self // the real jst bg; the fake for the test commands
	id, problem := startSlow(t, harness.server)
	if problem != nil {
		t.Fatal(problem)
	}
	place, _ := harness.server.checkout("")
	store, _ := harness.server.store(place)
	for limit := time.Now().Add(10 * time.Second); ; {
		if data, _ := os.ReadFile(store.logPath(id)); strings.Contains(string(data), "step one") {
			break
		}
		if time.Now().After(limit) {
			data, _ := os.ReadFile(store.logPath(id))
			t.Fatalf("the command did not start:\n%s", data)
		}
		time.Sleep(20 * time.Millisecond)
	}
	record, _, _ := store.read(id)
	if err := syscall.Kill(record.PID, syscall.SIGKILL); err != nil { // the holder alone
		t.Fatal(err)
	}
	for limit := time.Now().Add(10 * time.Second); syscall.Kill(record.PID, 0) == nil; {
		if time.Now().After(limit) {
			t.Fatal("the holder did not end")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, problem := startSlow(t, harness.server); problem == nil || problem.Code != codeBusy {
		t.Fatalf("x-slow with the first command still running: %v", problem)
	}
	if view := store.view(record, 0); view.State != stateRunning {
		t.Fatalf("the run whose command still runs: %+v", view)
	}
	if err := os.WriteFile(harness.release, []byte("go\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for limit := time.Now().Add(15 * time.Second); store.running(record); {
		if time.Now().After(limit) {
			t.Fatal("the run still runs after its command was released")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if view := store.view(record, 0); view.State != stateLost || view.ExitStatus != nil {
		t.Fatalf("the run whose holder died, after its command ended: %+v", view)
	}
	for limit := time.Now().Add(15 * time.Second); ; {
		second, problem := startSlow(t, harness.server)
		if problem == nil {
			harness.client.runUntilEnded(second)
			return
		}
		if problem.Code != codeBusy || time.Now().After(limit) {
			t.Fatalf("x-slow after the first command ended: %v", problem)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestStartAndACardFromReviewAnswerWithWhatTheyMade(t *testing.T) {
	harness := newHarness(t)
	// branch.start is a run (a fetch, a lock wait or a hook may take long); once it ended with exit
	// status 0, runs.status gives what it made, `cards` empty for a branch bound to none.
	ended := func(arguments map[string]any) map[string]any {
		t.Helper()
		started, isError := harness.client.call(opBranchStart, arguments)
		if isError {
			t.Fatalf("branch.start %v: %v", arguments, started)
		}
		return harness.client.runUntilEnded(started["run"].(map[string]any)["id"].(string))
	}
	run := ended(map[string]any{"name": "feat/x", "cards": []string{"T-1", "T-1"}})
	made, _ := run["start"].(map[string]any)
	if run["exit_status"] != 0.0 || run["outcome"] != "started" || made["branch"] != "feat/x" || made["worktree"] != "/w/feat-x" ||
		fmt.Sprint(made["cards"]) != "[T-1]" {
		t.Fatalf("branch.start: %v", run)
	}
	run = ended(map[string]any{"name": "feat/y"})
	if made, _ := run["start"].(map[string]any); run["outcome"] != "started" || made["branch"] != "feat/y" || made["cards"] == nil ||
		len(made["cards"].([]any)) != 0 {
		t.Fatalf("branch.start bound to no card: %v", run)
	}
	run = ended(map[string]any{"name": "feat/x", "cards": []string{"T-404"}})
	if run["exit_status"] != 2.0 || run["outcome"] != "refused" || run["start"] != nil {
		t.Fatalf("branch.start with a card with no file: %v", run)
	}
	card, isError := harness.client.call(opCardsFromReview, map[string]any{"task": "t", "round": 2, "finding": "r2-codex-F1"})
	if isError || card["outcome"] != "written" || card["id"] != "T-7" || card["path"] != "cards/T-7-a-finding.md" {
		t.Fatalf("cards.new_from_review: %v", card)
	}
	// A branch's review rounds are filed under the branch's name, slashes and all.
	card, isError = harness.client.call(opCardsFromReview, map[string]any{"task": "feat/parser", "round": 2, "finding": "r2-codex-F1"})
	if isError || card["id"] != "T-8" {
		t.Fatalf("cards.new_from_review of a branch's task: %v", card)
	}
	checked, isError := harness.client.call(opReviewCheck, map[string]any{"range": "main..HEAD", "task": "feat/parser"})
	if isError || checked["exit_status"] != 0.0 {
		t.Fatalf("review.check of a branch's task: %v", checked)
	}
}

// land.plan and land.status answer in the call, each exit status with its word: a printed plan is
// planned, a status with nothing against it reported.
func TestALandingsPlanAndStatusAnswerWithWords(t *testing.T) {
	harness := newHarness(t)
	cases := []struct {
		operation string
		arguments map[string]any
		status    float64
		outcome   string
	}{
		{opLandPlan, map[string]any{"title": "a secret title", "cards": []string{"T-1"}}, 0, "planned"},
		{opLandPlan, map[string]any{}, 2, "invalid"},
		{opLandPlan, map[string]any{"title": "late"}, 3, "pending"},
		{opLandStatus, map[string]any{}, 0, "reported"},
		{opLandStatus, map[string]any{"change": 7}, 1, "not green"},
	}
	for _, each := range cases {
		answered, isError := harness.client.call(each.operation, each.arguments)
		if isError || answered["exit_status"] != each.status || answered["outcome"] != each.outcome {
			t.Errorf("%s %v: %v, want exit %v %s", each.operation, each.arguments, answered, each.status, each.outcome)
		}
	}
}

// closes with a card that is not among cards, and other calls that contradict themselves, are refused
// before anything runs.
func TestClosesIsCheckedAgainstTheCards(t *testing.T) {
	harness := newHarness(t)
	planned, isError := harness.client.call(opLandPlan, map[string]any{"cards": []string{"T-1"}, "closes": []string{"T-1"}})
	if isError || planned["exit_status"] != 0.0 {
		t.Fatalf("land.plan: %v", planned)
	}
	cases := []map[string]any{
		{"cards": []string{"T-1"}, "closes": []string{"T-9"}},
		{"cards": []string{"none"}, "reason": "docs", "closes_all": true},
		{"closes_all": true, "closes": []string{"T-1"}},
	}
	for _, arguments := range cases {
		for _, operation := range []string{opLandPlan, opLandRun} {
			if code := harness.client.errorCode(operation, arguments); code != codeInvalidArgument {
				t.Errorf("%s %v: %s", operation, arguments, code)
			}
		}
	}
	if code := harness.client.errorCode(opBranchStart, map[string]any{"name": "x", "exclusive": true, "shared": true}); code != codeInvalidArgument {
		t.Errorf("branch.start exclusive and shared: %s", code)
	}
	runs, _ := harness.client.call(opRunsList, map[string]any{})
	if list := runs["runs"].([]any); len(list) != 0 {
		t.Fatalf("a refused landing ran: %v", list)
	}
}

// Each tools/call is an mcp.call span: a refusal before anything ran carries its code, and what a
// call runs (a command's exec span, a run's processes through TRACEPARENT) goes under it.
func TestEachCallIsASpanAndWhatItRunsGoesUnderIt(t *testing.T) {
	harness := newHarness(t)
	home := telemetrytest.Begin(t, "mcp", nil, nil)
	if code := harness.client.errorCode(opTestRun, map[string]any{"scope": "x-none"}); code != codeUnknownScope {
		t.Fatalf("code %s", code)
	}
	harness.client.call(opChecksStatus, map[string]any{"change": 7})
	started, isError := harness.client.call(opTestRun, map[string]any{"scope": "x-fast"})
	if isError {
		t.Fatal(started)
	}
	run := harness.client.runUntilEnded(started["run"].(map[string]any)["id"].(string))
	harness.client.call(opLandPlan, map[string]any{"title": "a secret title", "cards": []string{"T-1"}, "closes": []string{"T-9"}})
	planned, isError := harness.client.call(opLandPlan, map[string]any{"title": "a secret title", "cards": []string{"T-1"}})
	if isError || planned["exit_status"] != 0.0 {
		t.Fatalf("land.plan with a title: %v", planned)
	}
	// A repo that is no checkout is never written, a credential in it least of all.
	credential := "https://user:tok3n@example.invalid/x"
	if code := harness.client.errorCode(opTestRun, map[string]any{"scope": "x-fast", "repo": credential}); code != codeNotACheckout {
		t.Fatalf("code %s", code)
	}
	telemetry.Finish(0)
	spans := telemetrytest.Spans(t, home)
	calls := telemetrytest.Named(spans, "mcp.call")
	attribute := func(span journal.Span, name string) string { return fmt.Sprint(span.Attributes[name]) }
	byOperation := map[string]journal.Span{}
	for _, call := range calls {
		if _, seen := byOperation[attribute(call, telemetry.AttrMCPOperation)]; !seen {
			byOperation[attribute(call, telemetry.AttrMCPOperation)] = call
		}
	}
	refused := byOperation[opTestRun]
	if attribute(refused, telemetry.AttrOutcome) != "refused" || attribute(refused, telemetry.AttrMCPErrorCode) != codeUnknownScope ||
		attribute(refused, telemetry.AttrMCPScope) != "x-none" || refused.StatusCode == 2 {
		t.Fatalf("the refused call: %+v", refused)
	}
	checks := byOperation[opChecksStatus]
	if attribute(checks, telemetry.AttrOutcome) != "ok" || attribute(checks, telemetry.AttrExitCode) != "3" ||
		attribute(checks, telemetry.AttrMCPChange) != "7" {
		t.Fatalf("the checks call: %+v", checks)
	}
	var children []string
	for _, span := range spans {
		if span.ParentID == refused.SpanID {
			t.Fatalf("a refused call ran %s", span.Name)
		}
		if span.ParentID == checks.SpanID {
			children = append(children, span.Name)
		}
	}
	if !slices.Equal(children, []string{"exec jst"}) {
		t.Fatalf("under the checks call: %v", children)
	}
	var startCall journal.Span
	for _, call := range calls {
		if attribute(call, telemetry.AttrMCPRunID) == run["id"] && attribute(call, telemetry.AttrMCPOperation) == opTestRun {
			startCall = call
		}
	}
	data, err := os.ReadFile(run["log"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if startCall.SpanID == "" || !strings.Contains(string(data), "traceparent 00-"+startCall.TraceID+"-"+startCall.SpanID+"-") {
		t.Fatalf("the run's TRACEPARENT is not its call's span %+v:\n%s", startCall, data)
	}
	plan := byOperation[opLandPlan]
	if attribute(plan, telemetry.AttrMCPErrorCode) != codeInvalidArgument || attribute(plan, telemetry.AttrMCPCards) != "[T-1 T-9]" {
		t.Fatalf("the land.plan call: %+v", plan)
	}
	// No span holds the title: not the calls, not a successful landing's exec span below its call.
	var landed journal.Span
	for _, span := range calls {
		if attribute(span, telemetry.AttrMCPOperation) == opLandPlan && attribute(span, telemetry.AttrOutcome) == "ok" {
			landed = span
		}
	}
	under := 0
	for _, span := range spans {
		if span.ParentID == landed.SpanID {
			under++
			if !strings.Contains(attribute(span, telemetry.AttrChildArgv), "--title <14 bytes>") {
				t.Fatalf("the landing's exec span: %v", span.Attributes)
			}
		}
		for name, value := range span.Attributes {
			if strings.Contains(fmt.Sprint(value), "secret") {
				t.Fatalf("%s carries free text: %s=%v", span.Name, name, value)
			}
		}
	}
	if landed.SpanID == "" || under != 1 {
		t.Fatalf("the successful land.plan call %+v, %d spans under it", landed, under)
	}
	// The checkout's path is kept part by part, each masked as free text (a test's long folder name
	// reads as a secret's shape).
	parts := strings.Split(harness.repo.Root, "/")
	for index, part := range parts {
		parts[index] = mask.Text(part)
	}
	if attribute(checks, telemetry.AttrMCPRepo) != strings.Join(parts, "/") {
		t.Fatalf("the checkout of the checks call: %v", checks.Attributes)
	}
	folders, _ := filepath.Glob(filepath.Join(home, "*", telemetry.FolderName))
	for _, folder := range folders {
		_ = filepath.WalkDir(folder, func(path string, entry os.DirEntry, err error) error {
			if err == nil && !entry.IsDir() {
				if data, _ := os.ReadFile(path); strings.Contains(string(data), "tok3n") { // #nosec G304 -- the test's journal
					t.Errorf("%s holds the credential", path)
				}
			}
			return nil
		})
	}
	if len(folders) == 0 {
		t.Fatal("no journal written")
	}
}

// A jst whose file has another name is still jst to the masks: a land.plan's exec span keeps its
// title masked.
func TestARenamedExecutableKeepsTheCommandMasked(t *testing.T) {
	harness := newHarness(t)
	renamed := filepath.Join(filepath.Dir(harness.server.executable), "jackstay-0.8.0-dev")
	if err := os.Rename(harness.server.executable, renamed); err != nil {
		t.Fatal(err)
	}
	harness.server.executable = renamed
	home := telemetrytest.Begin(t, "mcp", nil, nil)
	planned, isError := harness.client.call(opLandPlan, map[string]any{"title": "a secret title", "cards": []string{"T-1"}})
	if isError || planned["exit_status"] != 0.0 {
		t.Fatalf("land.plan: %v", planned)
	}
	telemetry.Finish(0)
	found := false
	for _, span := range telemetrytest.Spans(t, home) {
		for name, value := range span.Attributes {
			if strings.Contains(fmt.Sprint(value), "secret") {
				t.Fatalf("%s carries the title: %s=%v", span.Name, name, value)
			}
		}
		found = found || strings.Contains(fmt.Sprint(span.Attributes[telemetry.AttrChildArgv]), "--title <14 bytes>")
	}
	if !found {
		t.Fatal("no exec span of the landing")
	}
}

// branch.start runs the real `jst start`: runs.status reads the branch, its worktree and its cards
// from what that command prints, a held card's warning included.
func TestBranchStartReadsTheRealCommandsOutput(t *testing.T) {
	harness := newHarness(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	harness.server.executable = self
	t.Setenv("MCP_TEST_REAL", "1")
	harness.repo.Commit("cards", map[string]string{"cards/T-1-a.md": "---\n{\"id\": \"T-1\"}\n---\n# One\n",
		"jackstay.json": `{"jackstay_schema": 6, "project": "fixture", "cards": {"dir": "cards", "id": "T-[0-9]+", "unit": "pr", "since": "2026-01-01"}}`})
	holders := []any{}
	for _, name := range []string{"one", "two"} {
		started, isError := harness.client.call(opBranchStart, map[string]any{"name": name, "cards": []string{"T-1"}})
		if isError {
			t.Fatalf("branch.start %s: %v", name, started)
		}
		run := harness.client.runUntilEnded(started["run"].(map[string]any)["id"].(string))
		made, _ := run["start"].(map[string]any)
		worktree, _ := made["worktree"].(string)
		if _, err := os.Stat(worktree); err != nil || run["outcome"] != "started" || made["branch"] != name || fmt.Sprint(made["cards"]) != "[T-1]" ||
			fmt.Sprint(made["held"]) != fmt.Sprint(holders) {
			t.Fatalf("branch.start %s: %v", name, run)
		}
		holders = append(holders, map[string]any{"card": "T-1", "branch": name, "worktree": worktree})
	}
}

// What a real start says last is read from a run's log whose beginning is past the bound of what is
// read; and of an exclusive start that made nothing, who holds the card.
func TestTheEndOfALongLogSaysWhatAStartMade(t *testing.T) {
	harness := newHarness(t)
	harness.repo.Commit("cards", map[string]string{"cards/T-1-a.md": "---\n{\"id\": \"T-1\"}\n---\n# One\n",
		"jackstay.json": `{"jackstay_schema": 6, "project": "fixture", "cards": {"dir": "cards", "id": "T-[0-9]+", "unit": "pr", "since": "2026-01-01"}}`})
	harness.bind("T-1") // main, checked out in the repository's root, holds it
	holder := []cardbinding.Holding{{Card: "T-1", Branch: "main", Worktree: harness.repo.Root}}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	start := func(want int, words ...string) *startMade {
		t.Helper()
		command := exec.Command(self, append([]string{"start"}, words...)...) // #nosec G204 -- this test's own binary
		command.Dir, command.Env = harness.repo.Root, append(os.Environ(), "MCP_TEST_HOLDER=1", "MCP_TEST_REAL=1")
		said, err := command.Output()
		if command.ProcessState == nil || command.ProcessState.ExitCode() != want {
			t.Fatalf("jst start %v: %v, want exit %d\n%s", words, err, want, said)
		}
		log := filepath.Join(t.TempDir(), "run.log")
		const first = "the first line of the log"
		text := first + "\n" + strings.Repeat("a line of a hook\n", tailBytes/8) + string(said)
		if err := os.WriteFile(log, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		lines := logTail(log)
		if slices.Contains(lines, first+"\n") || slices.Contains(lines, first) || len(lines) == 0 {
			t.Fatalf("the log was read from its beginning: %d lines", len(lines))
		}
		return madeBy(lines)
	}
	base, err := filepath.EvalSymlinks(t.TempDir()) // as git names the worktree
	if err != nil {
		t.Fatal(err)
	}
	tree, none := filepath.Join(base, "tree"), filepath.Join(base, "none")
	if made := start(0, "shared", "--card", "T-1", "--shared", "--path", tree); made.Branch != "shared" || made.Worktree != tree ||
		!slices.Equal(made.Cards, []string{"T-1"}) || !slices.Equal(made.Held, holder) {
		t.Fatalf("a shared start: %+v", made)
	}
	// shared holds the card as well now.
	holder = append(holder, cardbinding.Holding{Card: "T-1", Branch: "shared", Worktree: tree})
	slices.SortFunc(holder, func(one, other cardbinding.Holding) int { return strings.Compare(one.Worktree, other.Worktree) })
	if made := start(3, "refused", "--card", "T-1", "--exclusive", "--path", none); made.Branch != "" || made.Worktree != "" || !slices.Equal(made.Held, holder) {
		t.Fatalf("an exclusive start: %+v, want held %v", made, holder)
	}
	if _, err := os.Stat(none); err == nil {
		t.Fatal("a refused start made a worktree")
	}
	if listed, err := cardbinding.Listed(t.Context(), gitcli.Git{Dir: harness.repo.Root}, "refused"); err != nil || listed != "" {
		t.Fatalf("a refused start made a branch (%v)", err)
	}
}

// The batch operations and cards.held run the real commands in a repository: batch.new is a run
// that answers with the batch's worktree, batch.add is a run that squashes a slice there, read
// through runs.status (nothing to add the second time, refused without a subject for several
// commits, a conflict left mid-squash and said so), batch.show reads the batch, and no span or
// journal holds a subject.
func TestBatchOperationsRunTheRealCommands(t *testing.T) {
	harness := newHarness(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	harness.server.executable = self
	t.Setenv("MCP_TEST_REAL", "1")
	home := telemetrytest.Begin(t, "mcp", nil, nil)
	client := harness.client

	held, isError := client.call(opCardsHeld, map[string]any{})
	if list, isList := held["held"].([]any); isError || held["outcome"] != "listed" || !isList || len(list) != 0 {
		t.Fatalf("cards.held with none held: %v", held)
	}
	harness.bind("T-1")
	held, isError = client.call(opCardsHeld, map[string]any{})
	if list, _ := held["held"].([]any); isError || len(list) != 1 ||
		fmt.Sprint(list[0]) != fmt.Sprint(map[string]any{"card": "T-1", "branch": "main", "worktree": harness.repo.Root}) {
		t.Fatalf("cards.held with main bound to T-1: %v", held)
	}
	harness.bind()

	started, isError := client.call(opBatchNew, map[string]any{"name": "int", "no_fetch": true})
	if isError {
		t.Fatalf("batch.new: %v", started)
	}
	run := client.runUntilEnded(started["run"].(map[string]any)["id"].(string))
	made, _ := run["start"].(map[string]any)
	if run["outcome"] != "started" || made["branch"] != "int" || made["worktree"] == "" || fmt.Sprint(made["cards"]) != "[]" {
		t.Fatalf("batch.new: %v", run)
	}
	batch := made["worktree"].(string)

	slice := func(name string, commits ...map[string]string) {
		t.Helper()
		place := filepath.Join(t.TempDir(), name)
		harness.repo.Git("worktree", "add", "-q", "-b", name, place, "main")
		for index, files := range commits {
			for file, text := range files {
				if err := os.WriteFile(filepath.Join(place, file), []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			harness.repo.GitIn(place, "add", "-A")
			harness.repo.GitIn(place, "commit", "-q", "-m", fmt.Sprintf("%s: step %d", name, index+1))
		}
	}
	// add starts a batch.add run and reads it through runs.status until it ended: its exit status,
	// its batch_add (outcome, conflict) and its lines.
	add := func(arguments map[string]any) (float64, string, map[string]any, string) {
		t.Helper()
		arguments["repo"] = batch
		started, isError := client.call(opBatchAdd, arguments)
		if isError {
			t.Fatalf("batch.add %v: %v", arguments, started)
		}
		run := client.runUntilEnded(started["run"].(map[string]any)["id"].(string))
		added, _ := run["batch_add"].(map[string]any)
		if run["state"] != stateEnded || added == nil || run["outcome"] != added["outcome"] {
			t.Fatalf("batch.add %v: %v", arguments, run)
		}
		status, _ := run["exit_status"].(float64)
		conflict, _ := added["conflict"].(map[string]any)
		return status, added["outcome"].(string), conflict, fmt.Sprint(run["lines"])
	}
	slice("one", map[string]string{"shared.txt": "one\n"})
	if status, outcome, _, lines := add(map[string]any{"slice": "one"}); status != 0 || outcome != "added" {
		t.Fatalf("batch.add one: exit %v %s %s", status, outcome, lines)
	}
	if status, outcome, _, lines := add(map[string]any{"slice": "one"}); status != 0 || outcome != "nothing to add" {
		t.Fatalf("batch.add one again: exit %v %s %s", status, outcome, lines)
	}
	slice("two", map[string]string{"two.txt": "a\n"}, map[string]string{"two.txt": "a\nb\n"})
	if status, outcome, _, lines := add(map[string]any{"slice": "two"}); status != 2 || outcome != "refused" || !strings.Contains(lines, "--subject") {
		t.Fatalf("batch.add of two commits without a subject: exit %v %s %s", status, outcome, lines)
	}
	if status, outcome, _, lines := add(map[string]any{"slice": "two", "subject": "two: a secret subject"}); outcome != "added" {
		t.Fatalf("batch.add two with a subject: exit %v %s %s", status, outcome, lines)
	}
	if got := harness.repo.GitIn(batch, "log", "-1", "--format=%s"); got != "two: a secret subject" {
		t.Fatalf("the member's subject %q", got)
	}

	shown, isError := client.call(opBatchShow, map[string]any{"repo": batch})
	report, _ := shown["report"].(map[string]any)
	if isError || shown["outcome"] != "shown" || report["batch"] != "int" || len(report["members"].([]any)) != 2 {
		t.Fatalf("batch.show: %v", shown)
	}
	if code := client.errorCode(opBatchShow, map[string]any{"name": "-x"}); code != codeInvalidArgument {
		t.Fatalf("batch.show of -x: %s", code)
	}
	if shown, _ := client.call(opBatchShow, map[string]any{"name": "main"}); shown["exit_status"] != 2.0 || shown["outcome"] != "refused" {
		t.Fatalf("batch.show of a branch that is no batch: %v", shown)
	}

	slice("three", map[string]string{"shared.txt": "three\n"})
	status, outcome, conflict, lines := add(map[string]any{"slice": "three"})
	if status != 1 || outcome != "conflict" || fmt.Sprint(conflict["files"]) != "[shared.txt]" ||
		!strings.Contains(fmt.Sprint(conflict["next"]), "git commit --no-edit --cleanup=strip") {
		t.Fatalf("batch.add of a conflicting slice: exit %v %s %v %s", status, outcome, conflict, lines)
	}
	// A second add while the checkout is mid-squash is refused by the command, not lost.
	if status, outcome, _, lines := add(map[string]any{"slice": "three"}); status != 2 || outcome != "refused" {
		t.Fatalf("batch.add while mid-squash: exit %v %s %s", status, outcome, lines)
	}
	if unmerged := harness.repo.GitIn(batch, "diff", "--name-only", "--diff-filter=U"); unmerged != "shared.txt" {
		t.Fatalf("the batch's checkout is not mid-squash: %q", unmerged)
	}

	telemetry.Finish(0)
	adds := 0
	for _, span := range telemetrytest.Spans(t, home) {
		for name, value := range span.Attributes {
			if strings.Contains(fmt.Sprint(value), "secret") {
				t.Fatalf("%s carries the subject: %s=%v", span.Name, name, value)
			}
		}
		if span.Name == "mcp.call" && span.Attributes[telemetry.AttrMCPOperation] == opBatchAdd && span.Attributes[telemetry.AttrMCPRunID] != nil {
			adds++
		}
	}
	if adds != 6 {
		t.Fatalf("%d batch.add calls with a run id, want 6", adds)
	}
	folders, _ := filepath.Glob(filepath.Join(home, "*", telemetry.FolderName))
	for _, folder := range folders {
		_ = filepath.WalkDir(folder, func(path string, entry os.DirEntry, err error) error {
			if err == nil && !entry.IsDir() {
				if data, _ := os.ReadFile(path); strings.Contains(string(data), "secret") { // #nosec G304 -- the test's journal
					t.Errorf("%s holds the subject", path)
				}
			}
			return nil
		})
	}
}

// batch.blame runs the real command and tells its answers apart: members named, none (exit 3 with
// an empty list), a member whose tip the clone lacks (failed, naming it) and a check with no entry
// (refused). A call's span holds the operation and the exit status, not the check's name.
func TestBatchBlameTellsNoneFromAFailure(t *testing.T) {
	harness := newHarness(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	harness.server.executable = self
	t.Setenv("MCP_TEST_REAL", "1")
	harness.repo.Commit("checks", map[string]string{"jackstay.json": `{"jackstay_schema": 6, "project": "fixture",
 "paths": {"sets": {"code": ["src/**"], "notes": ["notes/**"]}}, "test": {"checks": {"nightly build": ["code"], "nightly notes": ["notes"]}}}`})
	harness.repo.Git("checkout", "-q", "-b", "parser")
	harness.repo.Commit("parser: a file", map[string]string{"src/parser.txt": "one\n"})
	tip := harness.repo.Git("rev-parse", "HEAD")
	harness.repo.Git("checkout", "-q", "-b", "int", "main")
	harness.repo.Git("commit", "-q", "--allow-empty", "-m", "Batch: int")
	harness.repo.Git("commit", "-q", "--allow-empty", "-m", "parser: a file\n\nBatch-member: parser@"+tip)
	home := telemetrytest.Begin(t, "mcp", nil, nil)

	blame := func(check string, status float64, outcome string) map[string]any {
		t.Helper()
		blamed, isError := harness.client.call(opBatchBlame, map[string]any{"check": check, "name": "int"})
		if isError || blamed["exit_status"] != status || blamed["outcome"] != outcome {
			t.Fatalf("batch.blame of %s: %v, want exit %v %s", check, blamed, status, outcome)
		}
		return blamed
	}
	report := func(blamed map[string]any) string {
		t.Helper()
		data, err := json.Marshal(blamed["report"])
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	named := `{"batch":"int","check":"nightly build","members":[{"branch":"parser","sets":[{"paths":["src/parser.txt"],"set":"code"}],"tip":"` + tip + `"}]}`
	if got := report(blame("nightly build", 0, "named")); got != named {
		t.Errorf("the members named: %s, want %s", got, named)
	}
	if got := report(blame("nightly notes", 3, "none")); got != `{"batch":"int","check":"nightly notes","members":[]}` {
		t.Errorf("none named: %s", got)
	}
	blame("nightly lint", 2, "refused")
	harness.repo.Git("commit", "-q", "--allow-empty", "-m", "by hand\n\nBatch-member: parser@"+strings.Repeat("0", 40))
	failed := blame("nightly notes", 1, "failed")
	if said, _ := failed["stderr"].(string); failed["report"] != nil || !strings.Contains(said, "parser") {
		t.Errorf("a member whose tip is missing: %v", failed)
	}

	telemetry.Finish(0)
	var statuses []string
	for _, span := range telemetrytest.Named(telemetrytest.Spans(t, home), "mcp.call") {
		if span.Attributes[telemetry.AttrMCPOperation] != opBatchBlame {
			t.Errorf("a call of another operation: %v", span.Attributes)
		}
		statuses = append(statuses, fmt.Sprint(span.Attributes[telemetry.AttrExitCode]))
		for name, value := range span.Attributes {
			if strings.Contains(fmt.Sprint(value), "nightly") {
				t.Errorf("the call's span holds the check's name: %s=%v", name, value)
			}
		}
	}
	slices.Sort(statuses)
	if !slices.Equal(statuses, []string{"0", "1", "2", "3"}) {
		t.Errorf("the exit statuses of the calls' spans: %v", statuses)
	}
}

// The checkout a call names is the caller's text: a token-shaped folder in its path reaches no span.
func TestACallsRepoIsMaskedLikeFreeText(t *testing.T) {
	harness := newHarness(t)
	const token = "ghp_abcdefghijklmnopqrstuvwxyz0123456789"
	place := filepath.Join(t.TempDir(), token)
	harness.repo.Git("worktree", "add", "-q", "--detach", place)
	home := telemetrytest.Begin(t, "mcp", nil, nil)
	if checked, isError := harness.client.call(opChecksStatus, map[string]any{"repo": place}); isError {
		t.Fatalf("checks.status: %v", checked)
	}
	telemetry.Finish(0)
	calls := telemetrytest.Named(telemetrytest.Spans(t, home), "mcp.call")
	if len(calls) != 1 {
		t.Fatalf("calls %v", calls)
	}
	for name, value := range calls[0].Attributes {
		if strings.Contains(fmt.Sprint(value), token) {
			t.Errorf("the call keeps the token: %s=%v", name, value)
		}
	}
}
