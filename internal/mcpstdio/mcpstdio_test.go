package mcpstdio

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func serve(t *testing.T, input string) (int, []map[string]any, string) {
	t.Helper()
	var output, diagnostics bytes.Buffer
	marked := 0
	code := Serve(strings.NewReader(input), &output, &diagnostics, Handler{Label: "test MCP", Name: "test", Version: "1",
		Tools: func() any { return []string{"one"} },
		Call: func(params json.RawMessage) (any, func()) {
			return ToolResult(map[string]any{"params": string(params)}), func() { marked++ }
		}})
	var answers []map[string]any
	for line := range strings.Lines(output.String()) {
		var answer map[string]any
		if err := json.Unmarshal([]byte(line), &answer); err != nil {
			t.Fatalf("an answer is not JSON: %q", line)
		}
		answers = append(answers, answer)
	}
	if calls := strings.Count(input, `"tools/call"`); code == 0 && marked > calls {
		t.Fatalf("afterWrite ran %d times for %d calls", marked, calls)
	}
	return code, answers, diagnostics.String()
}

const initialize = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}` + "\n"

func TestTheTransportAnswersEachRequestByTheProtocol(t *testing.T) {
	cases := []struct {
		name, input string
		// errorCode is the last answer's JSON-RPC error code, 0 for a result.
		errorCode float64
		answers   int
	}{
		{"not JSON", "nonsense\n", -32700, 1},
		{"no method", `{"jsonrpc":"2.0","id":1}` + "\n", -32700, 1},
		{"an unknown protocol version", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"1999-01-01"}}` + "\n", -32602, 1},
		{"tools before initialize", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}` + "\n", -32600, 1},
		{"a call before initialize", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{}}` + "\n", -32600, 1},
		{"an unknown method", initialize + `{"jsonrpc":"2.0","id":2,"method":"resources/list"}` + "\n", -32601, 2},
		{"a notification", initialize + `{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n", 0, 1},
		{"ping", `{"jsonrpc":"2.0","id":1,"method":"ping"}` + "\n", 0, 1},
		{"tools", initialize + `{"jsonrpc":"2.0","id":2,"method":"tools/list"}` + "\n", 0, 2},
		{"a call", initialize + `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"one"}}`, 0, 2},
	}
	for _, each := range cases {
		t.Run(each.name, func(t *testing.T) {
			code, answers, _ := serve(t, each.input)
			if code != 0 || len(answers) != each.answers {
				t.Fatalf("exit %d, %d answers: %v", code, len(answers), answers)
			}
			last := answers[len(answers)-1]
			failure, _ := last["error"].(map[string]any)
			switch {
			case each.errorCode == 0 && failure != nil:
				t.Fatalf("an error: %v", failure)
			case each.errorCode != 0 && (failure == nil || failure["code"] != each.errorCode):
				t.Fatalf("answer %v, want error %v", last, each.errorCode)
			}
		})
	}
}

func TestInitializeGivesTheServersNameAndInstructions(t *testing.T) {
	var output bytes.Buffer
	Serve(strings.NewReader(initialize), &output, &bytes.Buffer{}, Handler{Name: "jackstay", Version: "9", Instructions: "poll runs",
		Tools: func() any { return nil }})
	var answer struct {
		Result struct {
			ProtocolVersion string            `json:"protocolVersion"`
			ServerInfo      map[string]string `json:"serverInfo"`
			Instructions    string            `json:"instructions"`
		} `json:"result"`
	}
	if err := json.Unmarshal(output.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	if answer.Result.ProtocolVersion != "2025-06-18" || answer.Result.ServerInfo["name"] != "jackstay" || answer.Result.Instructions != "poll runs" {
		t.Fatalf("initialize: %+v", answer.Result)
	}
}

func TestARequestOverTheLimitEndsTheConnection(t *testing.T) {
	code, answers, diagnostics := serve(t, `{"jsonrpc":"2.0","id":1,"method":"ping","params":"`+strings.Repeat("x", MaxRequestBytes)+`"}`+"\n")
	if code != 2 || len(answers) != 0 || !strings.Contains(diagnostics, "test MCP request exceeds 128 KiB") {
		t.Fatalf("exit %d, answers %v, diagnostics %q", code, answers, diagnostics)
	}
}

func TestAResultOverItsLimitIsAFailure(t *testing.T) {
	result := ToolResult(strings.Repeat("x", MaxResultBytes))
	if result["isError"] != true {
		t.Fatalf("an oversized result was given: %v", result["content"])
	}
	if result := ToolResult(map[string]int{"n": 1}); result["isError"] != nil || result["structuredContent"] == nil {
		t.Fatalf("a small result: %v", result)
	}
}
