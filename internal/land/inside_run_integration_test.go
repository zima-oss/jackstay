//go:build integration

package land

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// The confirming merge, asked of the built jst by a real process against a GitHub served on this
// machine: refused under `jst test`, made anywhere else. Each case starts from a process whose
// parent has ended, so a run these tests are in themselves (`jst test gate`) is no ancestor of it.

// Variables of the client these tests start: this test binary, in one of clientModes.
const (
	clientVariable = "LAND_TEST_CLIENT"
	jstVariable    = "LAND_TEST_JST"
	headVariable   = "LAND_TEST_HEAD"
	answerVariable = "LAND_TEST_ANSWER"
	binaryVariable = "LAND_TEST_BINARY"
	// innerVariable is the client the x-client scope starts; unsetVariable has the client drop the
	// variables a run gives its command.
	innerVariable = "LAND_TEST_INNER"
	unsetVariable = "LAND_TEST_UNSET"
)

// clientModes ask for the merge, or start the scope that asks for it, and give the answer.
var clientModes = map[string]func() (string, error){
	"mcp": func() (string, error) {
		return callOverMCP("land.confirm", map[string]any{"change": 7, "head": os.Getenv(headVariable)})
	},
	"command": func() (string, error) {
		command := exec.Command(os.Getenv(jstVariable), "land", "--confirm")
		command.Stdin = strings.NewReader("7\n")
		output, err := command.CombinedOutput()
		return string(output), err
	},
	"scope": func() (string, error) {
		run, err := callOverMCP("test.run", map[string]any{"scope": "x-client"})
		answer, _ := os.ReadFile(os.Getenv(answerVariable)) // the scope's client's
		return run + "\n" + string(answer), err
	},
}

// init makes this test binary the client when it is started as one.
func init() {
	mode, client := os.LookupEnv(clientVariable)
	if !client {
		return
	}
	if os.Getenv(unsetVariable) != "" {
		_ = os.Unsetenv("JACKSTAY_RUN_ID")
		_ = os.Unsetenv("JACKSTAY_TEST_RUN_ID")
	}
	answer, err := clientModes[mode]()
	if err != nil {
		answer += "\nclient: " + err.Error()
	}
	if os.WriteFile(os.Getenv(answerVariable), []byte(answer), 0o600) != nil {
		os.Exit(70)
	}
	os.Exit(0)
}

// callOverMCP calls an operation of a `jst mcp` it starts, and reads the run it starts to its end.
func callOverMCP(operation string, arguments map[string]any) (string, error) {
	server := exec.Command(os.Getenv(jstVariable), "mcp")
	input, err := server.StdinPipe()
	if err != nil {
		return "", err
	}
	output, err := server.StdoutPipe()
	if err != nil {
		return "", err
	}
	server.Stderr = os.Stderr
	if err := server.Start(); err != nil {
		return "", err
	}
	defer func() { _ = input.Close(); _ = server.Wait() }()
	answers := bufio.NewScanner(output)
	answers.Buffer(nil, 2<<20)
	ask := func(method string, params map[string]any) (map[string]any, error) {
		request, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		if err != nil {
			return nil, err
		}
		if _, err := input.Write(append(request, '\n')); err != nil {
			return nil, err
		}
		if !answers.Scan() {
			return nil, fmt.Errorf("%s: no answer", method)
		}
		var answer struct {
			Result struct {
				StructuredContent map[string]any `json:"structuredContent"`
			} `json:"result"`
		}
		err = json.Unmarshal(answers.Bytes(), &answer)
		return answer.Result.StructuredContent, err
	}
	call := func(name string, arguments map[string]any) (map[string]any, error) {
		return ask("tools/call", map[string]any{"name": name, "arguments": arguments})
	}
	if _, err := ask("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "test", "version": "1"}}); err != nil {
		return "", err
	}
	answer, err := call(operation, arguments)
	for err == nil {
		run, started := answer["run"].(map[string]any)
		if !started || run["state"] != "running" {
			break
		}
		time.Sleep(50 * time.Millisecond)
		answer, err = call("runs.status", map[string]any{"id": run["id"]})
	}
	return fmt.Sprint(answer), err
}

// builtJst is the jst binary of this source.
func builtJst(t *testing.T) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "jst")
	build := exec.Command("go", "build", "-buildvcs=false", "-o", binary, "github.com/zima-oss/jackstay/cmd/jst")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	return binary
}

// servedLanding is a change only a person may merge, open and pushed, on a GitHub served on this
// machine that keeps the merges it is asked for.
type servedLanding struct {
	*landRepo
	answer string
	mutex  sync.Mutex
	merges []string
}

// newServedLanding is that change with the environment the clients read; its x-client scope starts
// the client innerVariable names.
func newServedLanding(t *testing.T, jst string) *servedLanding {
	t.Helper()
	const settings = `{"jackstay_schema": 3, "github": {"account": "someone", "repository": "owner/checkout"},
 "land": {"autonomy": "prepare"},
 "test": {"scopes": {"x-client": {"judge": "exit", "run": ["sh", "-c", "LAND_TEST_CLIENT=$LAND_TEST_INNER exec \"$LAND_TEST_BINARY\""]}}}}`
	land := &servedLanding{landRepo: newLandRepo(t, settings, nil, nil), answer: filepath.Join(t.TempDir(), "answer")}
	land.Git("push", "-q", "-u", "origin", "feat")
	server := httptest.NewServer(http.HandlerFunc(land.serve))
	t.Cleanup(server.Close)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"JACKSTAY_GITHUB_API_URL": server.URL + "/", "GITHUB_ACTIONS": "true", "GH_TOKEN": "made-up",
		jstVariable: jst, headVariable: land.Git("rev-parse", "feat"), answerVariable: land.answer, binaryVariable: self} {
		t.Setenv(name, value)
	}
	return land
}

// serve answers as GitHub does for change #7, which merges when it is asked to.
func (land *servedLanding) serve(answer http.ResponseWriter, request *http.Request) {
	land.mutex.Lock()
	defer land.mutex.Unlock()
	change := land.host.template
	merged := len(land.merges) > 0
	repository := map[string]any{"full_name": "owner/checkout"}
	pull := map[string]any{"number": 7, "node_id": change.ID, "html_url": change.URL, "title": "a feature", "state": "open",
		"mergeable": true, "mergeable_state": "clean", "merged": merged,
		"head": map[string]any{"ref": "feat", "sha": change.HeadSHA, "repo": repository},
		"base": map[string]any{"ref": "main", "sha": change.BaseSHA, "repo": repository}}
	open := []any{pull}
	if merged {
		pull["state"], open = "closed", []any{}
	}
	var body any
	switch request.Method + " " + strings.TrimPrefix(request.URL.Path, "/repos/owner/checkout") {
	case "GET ":
		body = map[string]any{"default_branch": "main", "allow_squash_merge": true, "allow_merge_commit": true, "allow_rebase_merge": true}
	case "GET /pulls":
		body = open
	case "GET /pulls/7":
		body = pull
	case "GET /rules/branches/main":
		body = []any{map[string]any{"type": "required_status_checks", "parameters": map[string]any{
			"required_status_checks": []any{map[string]any{"context": "test"}}}}}
	case "GET /branches/main":
		body = map[string]any{"name": "main", "commit": map[string]any{"sha": change.BaseSHA}}
	case "POST /graphql":
		body = map[string]any{"data": map[string]any{"repository": map[string]any{"object": map[string]any{
			"statusCheckRollup": map[string]any{"contexts": map[string]any{"pageInfo": map[string]any{}, "nodes": []any{
				map[string]any{"__typename": "CheckRun", "name": "test", "status": "COMPLETED", "conclusion": "SUCCESS"}}}}}}}}
	case "PUT /pulls/7/merge":
		asked, _ := io.ReadAll(request.Body)
		land.merges = append(land.merges, string(asked))
		body = map[string]any{"merged": true, "sha": strings.Repeat("c", 40)}
	default:
		http.NotFound(answer, request)
		return
	}
	answer.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(answer).Encode(body)
}

// asked runs words from a process whose parent has ended, waits for their end, and gives what the
// client was answered and the merges the host was asked for.
func (land *servedLanding) asked(environment []string, words ...string) (string, []string) {
	land.T.Helper()
	folder := land.T.TempDir()
	// The words wait for `go`, written once the shell that started them has ended.
	const script = `folder=$1; shift
( until [ -e "$folder/go" ]; do sleep 0.05; done; "$@" >"$folder/output" 2>&1; : >"$folder/ended" ) >/dev/null 2>&1 </dev/null &`
	command := exec.Command("sh", append([]string{"-c", script, "sh", folder}, words...)...)
	command.Dir, command.Env = land.Root, append(os.Environ(), environment...)
	if out, err := command.CombinedOutput(); err != nil {
		land.T.Fatalf("%v: %v\n%s", words, err, out)
	}
	if err := os.WriteFile(filepath.Join(folder, "go"), nil, 0o600); err != nil {
		land.T.Fatal(err)
	}
	limit := time.Now().Add(3 * time.Minute)
	for {
		if _, err := os.Stat(filepath.Join(folder, "ended")); err == nil {
			break
		}
		if time.Now().After(limit) {
			land.T.Fatalf("%v did not end", words)
		}
		time.Sleep(20 * time.Millisecond)
	}
	output, _ := os.ReadFile(filepath.Join(folder, "output"))
	answer, err := os.ReadFile(land.answer)
	if err != nil {
		land.T.Fatalf("%v: no answer: %v\n%s", words, err, output)
	}
	land.mutex.Lock()
	defer land.mutex.Unlock()
	return string(answer), land.merges
}

// refusedInAScope has the x-client scope's command ask for the merge as the client inner does, with
// what the run set in its environment and without it: refused with want, and no merge is asked for.
func refusedInAScope(t *testing.T, jst, inner, want string) {
	t.Helper()
	for _, unset := range []string{"", "1"} {
		t.Run(inner+" unset="+unset, func(t *testing.T) {
			land := newServedLanding(t, jst)
			answer, merges := land.asked([]string{innerVariable + "=" + inner, unsetVariable + "=" + unset}, jst, "test", "x-client")
			if len(merges) != 0 || !strings.Contains(answer, want) || !strings.Contains(answer, "under `jst test`") {
				t.Fatalf("merges %v, answered:\n%s", merges, answer)
			}
		})
	}
}

func TestAConfirmingMergeUnderJstTestIsRefused(t *testing.T) {
	jst := builtJst(t)
	refusedInAScope(t, jst, "mcp", "inside_run")
	refusedInAScope(t, jst, "command", "jst land: refused")
}

// The server is no run, and a run it starts is one, detached from it as it is.
func TestAConfirmingMergeInARunTheServerStartedIsRefused(t *testing.T) {
	jst := builtJst(t)
	land := newServedLanding(t, jst)
	answer, merges := land.asked([]string{clientVariable + "=scope", innerVariable + "=mcp", unsetVariable + "=1"}, os.Getenv(binaryVariable))
	if len(merges) != 0 || !strings.Contains(answer, "inside_run") {
		t.Fatalf("merges %v, answered:\n%s", merges, answer)
	}
}

// `jst mcp` merges for a client started in the ordinary way, and for one under `jst bg`.
func TestAConfirmingMergeOutsideARunIsMade(t *testing.T) {
	jst := builtJst(t)
	for name, wrapper := range map[string][]string{"a client": nil,
		"a client under jst bg": {jst, "bg", "--for", "5", "--name", "client", "--"}} {
		t.Run(name, func(t *testing.T) {
			land := newServedLanding(t, jst)
			answer, merges := land.asked([]string{clientVariable + "=mcp"}, append(wrapper, os.Getenv(binaryVariable))...)
			if len(merges) != 1 || !strings.Contains(answer, "jst land: landed") {
				t.Fatalf("merges %v, answered:\n%s", merges, answer)
			}
		})
	}
}
