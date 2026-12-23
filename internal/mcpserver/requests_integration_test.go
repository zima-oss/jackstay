//go:build integration

package mcpserver

import (
	"encoding/json"
	"io"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/zima-oss/jackstay/internal/cardbinding"
	"github.com/zima-oss/jackstay/internal/gitcli"
	"github.com/zima-oss/jackstay/internal/procs"
	"github.com/zima-oss/jackstay/internal/testrepo"
)

// runID is the id of the run a call answered with.
func (connection *client) runID(operation string, arguments map[string]any) string {
	connection.t.Helper()
	answered, isError := connection.call(operation, arguments)
	if isError {
		connection.t.Fatalf("%s %v: %v", operation, arguments, answered)
	}
	return answered["run"].(map[string]any)["id"].(string)
}

// runs is how many runs the project has.
func (connection *client) runs() int {
	connection.t.Helper()
	listed, isError := connection.call(opRunsList, map[string]any{"limit": runsKept})
	if isError {
		connection.t.Fatalf("runs.list: %v", listed)
	}
	return len(listed["runs"].([]any))
}

// eventually waits until found says so.
func eventually(t *testing.T, what string, found func() bool) {
	t.Helper()
	for limit := time.Now().Add(time.Minute); !found(); {
		if time.Now().After(limit) {
			t.Fatalf("never: %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A call repeated with its request key is answered by the first one, by another server too: the same run
// as it stands now, or the first answer; with anything else asked, the key is refused.
func TestACallRepeatedWithItsKeyRunsOnce(t *testing.T) {
	cards := &harness{repo: testrepo.New(t, cardFiles(""))}
	root, two := cards.repo.Root, cards.branch("two")
	server := startProcess(t, "--repo", root)

	start := map[string]any{"name": "one", "cards": []string{"T-1"}, "request_key": "start-1"}
	id := server.runID(opBranchStart, start)
	if again := server.runID(opBranchStart, start); again != id {
		t.Fatalf("the repeat started run %s, the first is %s", again, id)
	}
	server.runUntilEnded(id)
	bind := map[string]any{"cards": []string{"T-2"}, "branch": "two", "request_key": "bind-1"}
	first, isError := server.call(opCardsAssign, bind)
	if isError || first["outcome"] != "bound" {
		t.Fatalf("cards.assign: %v", first)
	}
	if _, isError := server.call(opCardsUnassign, map[string]any{"branch": "two"}); isError {
		t.Fatal("cards.unassign")
	}

	server.end()
	server = startProcess(t, "--repo", root)
	again, isError := server.call(opBranchStart, map[string]any{"repo": root, "request_key": "start-1", "cards": []string{"T-1"}, "name": "one"})
	run, _ := again["run"].(map[string]any)
	if made, _ := run["start"].(map[string]any); isError || run["id"] != id || run["state"] != stateEnded || run["outcome"] != "started" || made["branch"] != "one" {
		t.Fatalf("the repeat once the run ended: %v", again)
	}
	if again, isError := server.call(opCardsAssign, bind); isError || !reflect.DeepEqual(again, first) {
		t.Fatalf("the repeated cards.assign: %v, want %v", again, first)
	}
	if bound := cards.bound("two"); len(bound) != 0 {
		t.Fatalf("the repeated cards.assign ran: two is bound to %v", bound)
	}
	for name, other := range map[string]struct {
		operation string
		arguments map[string]any
	}{
		"other arguments":   {opBranchStart, map[string]any{"name": "three", "cards": []string{"T-1"}, "request_key": "start-1"}},
		"another operation": {opBatchNew, map[string]any{"name": "one", "request_key": "start-1"}},
		"another checkout":  {opCardsAssign, map[string]any{"repo": two, "cards": []string{"T-2"}, "branch": "two", "request_key": "bind-1"}},
	} {
		if code, _ := server.refusal(other.operation, other.arguments); code != codeRequestKeyReused {
			t.Errorf("the key with %s: %s", name, code)
		}
	}
	if runs := server.runs(); runs != 1 {
		t.Errorf("%d runs, want the first alone", runs)
	}
	// Without a key each call is one of its own.
	if other := server.runID(opBranchStart, map[string]any{"name": "one", "cards": []string{"T-1"}}); other == id {
		t.Error("a call without a key was taken for a repeat")
	} else if ended := server.runUntilEnded(other); ended["outcome"] != "refused" {
		t.Errorf("a second start of one: %v", ended)
	}
}

// The same call from several clients at once starts one run, and each is told of it.
func TestCallsWithOneKeyAtOnceStartOneRun(t *testing.T) {
	repo := testrepo.New(t, cardFiles(""))
	var servers []*process
	for range 4 {
		servers = append(servers, startProcess(t, "--repo", repo.Root))
	}
	for _, server := range servers {
		server.send("tools/call", map[string]any{"name": opBranchStart, "arguments": map[string]any{"name": "one", "request_key": "k"}})
	}
	ids := map[any]bool{}
	for _, server := range servers {
		structured := server.receive("tools/call")["structuredContent"].(map[string]any)
		run, _ := structured["run"].(map[string]any)
		if run == nil || run["state"] == stateLost {
			t.Fatalf("a call: %v", structured)
		}
		ids[run["id"]] = true
	}
	if runs := servers[0].runs(); len(ids) != 1 || runs != 1 {
		t.Fatalf("answered with the runs %v; %d were started", ids, runs)
	}
	for id := range ids {
		if ended := servers[0].runUntilEnded(id.(string)); ended["outcome"] != "started" {
			t.Fatalf("the run: %v", ended)
		}
	}
}

// A repeat while the first call is still under way runs nothing and says so. When the first call's
// server is killed before it recorded an answer, a repeat says that the outcome is unknown, and
// the key never runs again.
func TestARepeatOfACallUnderWayAndOfOneWhoseServerDied(t *testing.T) {
	cards := &harness{repo: testrepo.New(t, cardFiles(""))}
	cards.branch("two")
	other := startProcess(t, "--repo", cards.repo.Root)
	store := runStore{folder: filepath.Join(cards.repo.Home, "fixture", "mcp-runs"), now: time.Now}
	// started sends server a cards.assign that waits for the lock of the branch's name, held here, and
	// returns once the command runs, with its process id.
	started := func(server *process, bind map[string]any) (child int, release func()) {
		t.Helper()
		held, err := cardbinding.Lock(t.Context(), gitcli.Git{Dir: cards.repo.Root}, "two")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(held.Release)
		server.send("tools/call", map[string]any{"name": opCardsAssign, "arguments": bind})
		eventually(t, "the call is claimed and its command runs", func() bool {
			if _, found, err := store.askedWith(bind["request_key"].(string)); err != nil || !found {
				return false
			}
			for id, row := range procs.Table() {
				if row.Parent == server.command.Process.Pid {
					child = id
				}
			}
			return child != 0
		})
		return child, held.Release
	}

	first := startProcess(t, "--repo", cards.repo.Root)
	bind := map[string]any{"cards": []string{"T-1"}, "branch": "two", "request_key": "k-1"}
	_, release := started(first, bind)
	if code, _ := other.refusal(opCardsAssign, bind); code != codeRequestInProgress {
		t.Fatalf("a repeat while the first runs: %s", code)
	}
	// The project's other keyed calls do not wait for it.
	if code, _ := other.refusal(opTestRun, map[string]any{"scope": "none", "request_key": "k-0"}); code != codeUnknownScope {
		t.Fatalf("another keyed call meanwhile: %s", code)
	}
	release()
	answered := first.receive("tools/call")["structuredContent"].(map[string]any)
	if answered["outcome"] != "bound" {
		t.Fatalf("the first call: %v", answered)
	}
	if again, isError := other.call(opCardsAssign, bind); isError || !reflect.DeepEqual(again, answered) {
		t.Fatalf("a repeat once it ended: %v, want %v", again, answered)
	}

	bind = map[string]any{"cards": []string{"T-2"}, "branch": "two", "request_key": "k-2"}
	child, release := started(first, bind)
	if err := first.command.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = first.command.Wait()
	for range 2 {
		if code, message := other.refusal(opCardsAssign, bind); code != codeOutcomeUnknown || !strings.Contains(message, "jst cards assign T-2") {
			t.Fatalf("a repeat after the server died: %s: %s", code, message)
		}
	}
	_ = syscall.Kill(child, syscall.SIGKILL) // it outlived the server; its bind waits still
	eventually(t, "the command is gone", func() bool { return syscall.Kill(child, 0) != nil })
	release()
	if bound := cards.bound("two"); !reflect.DeepEqual(bound, []string{"T-1"}) {
		t.Fatalf("two is bound to %v: a repeat ran", bound)
	}
	bind["request_key"] = "k-3"
	if again, isError := other.call(opCardsAssign, bind); isError || again["outcome"] != "bound" {
		t.Fatalf("with a new key: %v", again)
	}
}

// A server that died between a run's record and its start leaves a run whose outcome is unknown: a
// repeat gives that run, lost, and starts none.
func TestARepeatOfARunThatWasOnlyRecordedIsLost(t *testing.T) {
	harness := newHarness(t)
	asked := map[string]any{"scope": "x-fast", "request_key": "k"}
	raw, err := json.Marshal(asked)
	if err != nil {
		t.Fatal(err)
	}
	place, problem := harness.server.checkout("")
	if problem != nil {
		t.Fatal(problem)
	}
	place.request = &request{key: "k", sum: requestSum(opTestRun, place.dir, raw)}
	_, record, problem := harness.server.record(place, opTestRun, "test x-fast", func(runStore, string) ([]string, error) {
		return []string{"jst", "test", "x-fast"}, nil
	})
	if problem != nil {
		t.Fatal(problem)
	}
	again, isError := connect(t, harness.secondServer()).initialized().call(opTestRun, asked)
	if run, _ := again["run"].(map[string]any); isError || run["id"] != record.ID || run["state"] != stateLost || run["exit_status"] != nil {
		t.Fatalf("the repeat: %v", again)
	}
	if runs := harness.client.runs(); runs != 1 {
		t.Fatalf("%d runs, want 1", runs)
	}
}

// initialized is the connection once the client said hello.
func (connection *client) initialized() *client {
	connection.t.Helper()
	connection.request("initialize", map[string]any{"protocolVersion": "2025-06-18"})
	return connection
}

// A call refused before anything ran leaves its key free: a malformed call, a scope the project lacks,
// settings that cannot be used, a kind of run that is busy.
func TestARefusedCallLeavesItsKeyFree(t *testing.T) {
	harness := newHarness(t)
	fast := map[string]any{"scope": "x-fast", "request_key": "fast"}
	if code := harness.client.errorCode(opTestRun, map[string]any{"scope": "x-fast", "range": "main..HEAD", "request_key": "fast"}); code != codeInvalidArgument {
		t.Fatalf("a malformed call: %s", code)
	}
	if code := harness.client.errorCode(opTestRun, map[string]any{"scope": "x-none", "request_key": "fast"}); code != codeUnknownScope {
		t.Fatalf("an unknown scope: %s", code)
	}
	settings := harness.repo.Git("show", "HEAD:jackstay.json")
	writeSettings(t, harness.repo, `{"jackstay_schema": 6, "project": "fixture", "tset": {}}`)
	if code := harness.client.errorCode(opTestRun, fast); code != codeInvalidSettings {
		t.Fatalf("with settings that cannot be used: %s", code)
	}
	writeSettings(t, harness.repo, settings)
	if ended := harness.client.runUntilEnded(harness.client.runID(opTestRun, fast)); ended["outcome"] != "passed" {
		t.Fatalf("the call once it can run: %v", ended)
	}

	slow := harness.client.runID(opTestRun, map[string]any{"scope": "x-slow", "request_key": "slow-1"})
	waiting := map[string]any{"scope": "x-slow", "request_key": "slow-2"}
	if code := harness.client.errorCode(opTestRun, waiting); code != codeBusy {
		t.Fatalf("a second x-slow: %s", code)
	}
	harness.releaseSlow(t)
	second := harness.client.runID(opTestRun, waiting)
	if second == slow {
		t.Fatal("another key gave the first run")
	}
	harness.client.runUntilEnded(second)
}

// A call with a key is judged and recorded in the project it was asked in, though jackstay.json names
// another by the time its turn comes: its claim and its run are one record.
func TestAKeyedCallKeepsTheProjectItWasAskedIn(t *testing.T) {
	harness := newHarness(t)
	settings := harness.repo.Git("show", "HEAD:jackstay.json")
	server := harness.secondServer()
	changed := false
	// The clock is read first once the call has the lock it waited for: the file changes before that.
	server.now = func() time.Time {
		if !changed {
			changed = true
			writeSettings(t, harness.repo, strings.Replace(settings, `"fixture"`, `"renamed"`, 1))
		}
		return time.Now()
	}
	client := connect(t, server).initialized()
	asked := map[string]any{"scope": "x-fast", "request_key": "k"}
	id := client.runID(opTestRun, asked)
	if !changed {
		t.Fatal("the settings did not change during the call")
	}
	if runs := client.runs(); runs != 0 {
		t.Errorf("%d runs in the project the file names now", runs)
	}
	writeSettings(t, harness.repo, settings)
	client.runUntilEnded(id)
	if again := client.runID(opTestRun, asked); again != id {
		t.Errorf("the repeat started run %s, the first is %s", again, id)
	}
}

// An answer that is an error is remembered once the command ran: what the command did before it was
// stopped is not done again.
func TestATimeoutIsRemembered(t *testing.T) {
	harness := newHarness(t)
	asked := map[string]any{"task": "t", "round": 2, "finding": "r2-codex-F1", "request_key": "k"}
	harness.server.bound = time.Nanosecond
	code, message := harness.client.refusal(opCardsFromReview, asked)
	harness.server.bound = syncBound
	if again, said := harness.client.refusal(opCardsFromReview, asked); again != code || said != message {
		t.Fatalf("the repeat: %s: %s, want %s: %s", again, said, code, message)
	}
	asked["request_key"] = "another"
	if card, isError := harness.client.call(opCardsFromReview, asked); isError || card["id"] != "T-7" {
		t.Fatalf("with a new key: %v", card)
	}
}

// A repeated land.confirm merges once, asked by the client that lost its connection to another server.
func TestARepeatedConfirmMergesOnce(t *testing.T) {
	harness := newHarness(t)
	finish := make(chan struct{})
	var merges atomic.Int32
	merge := func([]string, string, int, string, io.Writer, io.Writer) int {
		merges.Add(1)
		<-finish
		return 0
	}
	second := harness.secondServer()
	harness.server.confirm, second.confirm = merge, merge
	other := connect(t, second).initialized()
	approved := map[string]any{"change": 7, "head": strings.Repeat("ab", 20), "request_key": "approval-7"}
	id := harness.client.runID(opLandConfirm, approved)
	again, _ := other.call(opLandConfirm, approved)
	if run, _ := again["run"].(map[string]any); run["id"] != id || run["state"] != stateRunning {
		t.Errorf("a repeat while it merges: %v, want run %s", again, id)
	}
	close(finish)
	harness.client.runUntilEnded(id)
	if again := other.runID(opLandConfirm, approved); again != id || merges.Load() != 1 {
		t.Fatalf("run %s and %d merges, want %s and 1", again, merges.Load(), id)
	}
}
