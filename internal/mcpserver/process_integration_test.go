//go:build integration

package mcpserver

import (
	"bufio"
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/testrepo"
)

// process is a client of a `jst mcp` that runs as a process of its own, over its standard streams.
type process struct {
	*client
	command *exec.Cmd
}

// startProcess starts the built `jst mcp` with args and initializes the connection.
func startProcess(t *testing.T, args ...string) *process {
	t.Helper()
	binary, err := builtJst()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(binary, append([]string{"mcp"}, args...)...)
	command.Stderr = os.Stderr
	input, err := command.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	answers := bufio.NewScanner(output)
	answers.Buffer(make([]byte, 0, 1<<20), 2<<20)
	started := &process{client: &client{t: t, input: input, answers: answers}, command: command}
	t.Cleanup(started.end)
	started.request("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "test", "version": "1"}})
	return started
}

// end closes the connection and waits for the server to end.
func (server *process) end() {
	_ = server.input.Close()
	_ = server.command.Wait()
}

// usable is a project whose scope x-fast ends with 0.
const usable = `{"jackstay_schema": 6, "project": "fixture", "test": {"timeout": 60, "scopes": {"x-fast": {"run": ["true"], "judge": "exit"}}}}`

func writeSettings(t *testing.T, repo *testrepo.Repo, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(repo.Root, "jackstay.json"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// refusal is the code and the message of a refused call.
func (connection *client) refusal(name string, arguments map[string]any) (string, string) {
	connection.t.Helper()
	structured, isError := connection.call(name, arguments)
	if !isError {
		connection.t.Fatalf("%s %v was not refused: %v", name, arguments, structured)
	}
	problem := structured["error"].(map[string]any)
	return problem["code"].(string), problem["message"].(string)
}

// A server whose jackstay.json cannot be used starts and says so to each call that needs the file, with
// what jst check says; the others work, and so does every call once the file is repaired.
func TestAServerOutlivesABrokenSettingsFile(t *testing.T) {
	const unknownKey, notJSON = `{"jackstay_schema": 6, "project": "fixture", "tset": {}}`, `{"jackstay_schema": 6,`
	for name, broken := range map[string]string{"an unknown key": unknownKey, "not JSON": notJSON} {
		t.Run(name, func(t *testing.T) {
			repo := testrepo.New(t, map[string]string{"jackstay.json": broken})
			server := startProcess(t, "--repo", repo.Root)
			if tools := server.request("tools/list", map[string]any{})["tools"].([]any); len(tools) != len(operations) {
				t.Fatalf("%d tools, want %d", len(tools), len(operations))
			}
			check := exec.Command(server.command.Path, "check", repo.Root)
			said, err := check.CombinedOutput()
			if err == nil {
				t.Fatalf("jst check took the file: %s", said)
			}
			problem := strings.TrimPrefix(strings.TrimSpace(string(said)), "jst check: ")
			for operation, arguments := range map[string]map[string]any{opTestList: {}, opTestRun: {"scope": "x-fast"}, opBranchStart: {"name": "a"},
				opStatusRepository: {}, opLandConfirm: {"change": 1, "head": strings.Repeat("a", 40)}} {
				if code, message := server.refusal(operation, arguments); code != codeInvalidSettings || !strings.Contains(message, problem) {
					t.Errorf("%s: %s: %s, want %s", operation, code, message, problem)
				}
			}
			for operation, outcome := range map[string]string{opStatusDoctor: "problems", opCardsHeld: "listed"} {
				if answered, isError := server.call(operation, map[string]any{}); isError || answered["outcome"] != outcome {
					t.Errorf("%s: %v, want %s", operation, answered, outcome)
				}
			}

			writeSettings(t, repo, usable)
			started, isError := server.call(opTestRun, map[string]any{"scope": "x-fast"})
			if isError {
				t.Fatalf("test.run with the file repaired: %v", started)
			}
			id := started["run"].(map[string]any)["id"].(string)
			if ended := server.runUntilEnded(id); ended["outcome"] != "exited-0" {
				t.Fatalf("the run: %v", ended)
			}

			// Broken again under the same server: judged as it is now. Runs are read while the file
			// still says whose they are, and never looked for under another name.
			writeSettings(t, repo, broken)
			if code, _ := server.refusal(opTestRun, map[string]any{"scope": "x-fast"}); code != codeInvalidSettings {
				t.Errorf("test.run with the file broken again: %s", code)
			}
			if broken == notJSON {
				for operation, arguments := range map[string]map[string]any{opRunsStatus: {"id": id}, opRunsList: {}} {
					if code, _ := server.refusal(operation, arguments); code != codeInvalidSettings {
						t.Errorf("%s with a file that names no project: %s", operation, code)
					}
				}
				return
			}
			if read := server.runUntilEnded(id); read["outcome"] != "exited-0" {
				t.Errorf("the run, read with the file broken: %v", read)
			}
			if listed, isError := server.call(opRunsList, map[string]any{}); isError || len(listed["runs"].([]any)) != 1 {
				t.Errorf("runs.list with the file broken: %v", listed)
			}
		})
	}
}

// A mistake in the command line still ends the server at its start.
func TestAServerWithoutACheckoutDoesNotStart(t *testing.T) {
	repo := testrepo.New(t, map[string]string{"jackstay.json": usable})
	bare := filepath.Join(filepath.Dir(repo.Root), "bare")
	repo.Git("init", "-q", bare)
	for _, args := range [][]string{{"--repo", filepath.Join(repo.Root, "nowhere")}, {"--repo", bare}, {"--rep", repo.Root}, {"extra"}} {
		var said bytes.Buffer
		if status := Run(args, strings.NewReader(""), io.Discard, &said); status != 2 || said.Len() == 0 {
			t.Errorf("jst mcp %q: exit %d, %q", args, status, said.String())
		}
	}
}
