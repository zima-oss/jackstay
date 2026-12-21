//go:build integration

package mcpserver

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zima-oss/jackstay/internal/testrepo"
)

// fakeJst stands for the jst binary: `bg ... -- COMMAND` runs COMMAND, and each command the test
// asks for prints what the real one would end with.
const fakeJst = `#!/bin/sh
if [ "$1" = bg ]; then
	while [ "$1" != -- ]; do shift; done
	shift
	echo "jst bg: 1-2 (mcp) started"
	"$@"
	exit $?
fi
case "$*" in
	"test list") echo "scopes: x-fast" ;;
	"test x-fast") echo "step one"; echo "jst test: outcome=passed scope=x-fast" >&2 ;;
	"test x-slow") echo "step one"; while [ ! -s "$JST_TEST_GO" ]; do sleep 0.05; done; echo "jst test: outcome=failed scope=x-slow" >&2; exit 1 ;;
	"status --json") echo '{"schema":1,"kind":"repository"}' ;;
	"checks status") echo "1 check pending"; exit 3 ;;
	*) echo "unexpected: $*" >&2; exit 64 ;;
esac
`

// client drives one in-process connection of the server.
type client struct {
	t       *testing.T
	input   *io.PipeWriter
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
	connection.next++
	data, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": connection.next, "method": method, "params": params})
	if err != nil {
		connection.t.Fatal(err)
	}
	if _, err := connection.input.Write(append(data, '\n')); err != nil {
		connection.t.Fatal(err)
	}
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
	server := NewServer(executable)
	server.repo = repo.Root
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
	}
	for _, each := range cases {
		if code := harness.client.errorCode(each.name, each.arguments); code != each.code {
			t.Errorf("%s %v: %s, want %s", each.name, each.arguments, code, each.code)
		}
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

// Two servers (two clients) reserving the same operation at once: one starts, the other is busy.
func TestTwoServersNeverBothReserveOneOperation(t *testing.T) {
	harness := newHarness(t)
	place, problem := harness.server.checkout("")
	if problem != nil {
		t.Fatal(problem)
	}
	servers := []*Server{harness.server, NewServer(harness.server.executable)}
	results := make(chan *opError, 2*len(servers))
	for range 2 {
		for _, server := range servers {
			go func() {
				_, _, problem := server.reserve(place, opLandRun, keyLand, func(runStore, string) ([]string, error) {
					return []string{"jst", "land"}, nil
				}, nil)
				results <- problem
			}()
		}
	}
	reserved, busy := 0, 0
	for range 2 * len(servers) {
		switch problem := <-results; {
		case problem == nil:
			reserved++
		case problem.Code == codeBusy:
			busy++
		default:
			t.Fatal(problem)
		}
	}
	if reserved != 1 || busy != 3 {
		t.Fatalf("%d reserved and %d busy, want 1 and 3", reserved, busy)
	}
}

// The launcher publishes its process before the command runs, so a run outlives its server's record.
func TestALaunchedRunPublishesItsProcess(t *testing.T) {
	harness := newHarness(t)
	started, isError := harness.client.call(opTestRun, map[string]any{"scope": "x-fast"})
	if isError {
		t.Fatal(started)
	}
	id := started["run"].(map[string]any)["id"].(string)
	harness.client.runUntilEnded(id)
	place, _ := harness.server.checkout("")
	store, _ := harness.server.store(place)
	if data, err := os.ReadFile(store.pidPath(id)); err != nil || strings.TrimSpace(string(data)) == "" {
		t.Fatalf("no process published: %q %v", data, err)
	}
}

// A launcher that never publishes its process is stopped within the bound; its run is ended, not
// left reserved, and the key is free again.
func TestALauncherThatNeverPublishesIsStoppedAndItsRunEnded(t *testing.T) {
	harness := newHarness(t)
	harness.server.script = `sleep 30`
	harness.server.publishWait = 300 * time.Millisecond
	if code := harness.client.errorCode(opTestRun, map[string]any{"scope": "x-fast"}); code != codeFailed {
		t.Fatalf("code %s", code)
	}
	runs, _ := harness.client.call(opRunsList, map[string]any{})
	list := runs["runs"].([]any)
	if len(list) != 1 {
		t.Fatalf("runs %v", list)
	}
	run := list[0].(map[string]any)
	if run["state"] != stateEnded || run["exit_status"] != float64(125) {
		t.Fatalf("run %v", run)
	}
	harness.server.script = endScript
	harness.server.publishWait = publishWait
	if started, isError := harness.client.call(opTestRun, map[string]any{"scope": "x-fast"}); isError {
		t.Fatalf("the key is still held: %v", started)
	}
}
