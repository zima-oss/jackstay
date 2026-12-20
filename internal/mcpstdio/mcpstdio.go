// Package mcpstdio is the Model Context Protocol transport jackstay's servers share: one stdio
// connection of newline-delimited JSON-RPC 2.0 messages, the lifecycle (initialize, ping), the
// tools methods, and the size limits. `jst chat serve` and `jst mcp` each give it their tools.
package mcpstdio

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/zima-oss/jackstay/internal/strictjson"
)

// MaxRequestBytes is the most one request line may hold; a longer one ends the connection.
const MaxRequestBytes = 128 << 10

// MaxResponseBytes is the most one response line may hold.
const MaxResponseBytes = 1 << 20

// MaxResultBytes is the most a tool's structured result may hold, encoded: half a response, so its
// text copy fits beside it.
const MaxResultBytes = MaxResponseBytes / 2

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Handler is what one server answers with.
type Handler struct {
	// Label names the server in diagnostics ("chat MCP").
	Label string
	// Name and Version are the serverInfo of the initialize answer.
	Name, Version string
	// Instructions, when not empty, are the initialize answer's instructions.
	Instructions string
	// Tools is the tools/list answer's tools.
	Tools func() any
	// Call answers one tools/call. afterWrite, when not nil, runs once the answer is written: what a
	// tool marks only after its handoff.
	Call func(params json.RawMessage) (result any, afterWrite func())
}

// Serve handles one stdio connection until its input ends. It returns 0 at the end of input and 2
// when the transport fails: a request over MaxRequestBytes, a read error, or an answer that cannot
// be written.
func Serve(input io.Reader, output, diagnostics io.Writer, handler Handler) int {
	reader := bufio.NewReaderSize(input, MaxRequestBytes+1)
	initialized := false
	for {
		line, readErr := reader.ReadSlice('\n')
		if errors.Is(readErr, bufio.ErrBufferFull) || len(line) > MaxRequestBytes {
			fmt.Fprintf(diagnostics, "%s request exceeds 128 KiB\n", handler.Label)
			return 2
		}
		if len(line) == 0 && errors.Is(readErr, io.EOF) {
			return 0
		}
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return 2
		}
		var asked request
		if strictjson.UnmarshalOpen(bytes.TrimSpace(line), &asked) != nil || asked.JSONRPC != "2.0" || asked.Method == "" {
			if !write(output, response{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{-32700, "Invalid JSON-RPC request"}}) {
				return 2
			}
			if errors.Is(readErr, io.EOF) {
				return 0
			}
			continue
		}
		if len(asked.ID) == 0 {
			// A notification (notifications/initialized, cancelled): nothing is answered.
			if errors.Is(readErr, io.EOF) {
				return 0
			}
			continue
		}
		answer := response{JSONRPC: "2.0", ID: asked.ID}
		var afterWrite func()
		switch asked.Method {
		case "initialize":
			var params struct {
				ProtocolVersion string `json:"protocolVersion"`
			}
			if strictjson.UnmarshalOpen(asked.Params, &params) != nil || !SupportedVersion(params.ProtocolVersion) {
				answer.Error = &rpcError{-32602, "Invalid initialization"}
			} else {
				initialized = true
				result := map[string]any{"protocolVersion": params.ProtocolVersion, "capabilities": map[string]any{"tools": map[string]any{}},
					"serverInfo": map[string]string{"name": handler.Name, "version": handler.Version}}
				if handler.Instructions != "" {
					result["instructions"] = handler.Instructions
				}
				answer.Result = result
			}
		case "ping":
			answer.Result = map[string]any{}
		case "tools/list":
			if !initialized {
				answer.Error = &rpcError{-32600, "MCP session not initialized"}
			} else {
				answer.Result = map[string]any{"tools": handler.Tools()}
			}
		case "tools/call":
			if !initialized {
				answer.Error = &rpcError{-32600, "MCP session not initialized"}
			} else {
				answer.Result, afterWrite = handler.Call(asked.Params)
			}
		default:
			answer.Error = &rpcError{-32601, "Method not found"}
		}
		if !write(output, answer) {
			return 2 // never handed over: nothing it carried is marked
		}
		if afterWrite != nil {
			afterWrite()
		}
		if errors.Is(readErr, io.EOF) {
			return 0
		}
	}
}

// SupportedVersion says whether jackstay speaks that MCP protocol version.
func SupportedVersion(version string) bool {
	switch version {
	case "2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25":
		return true
	}
	return false
}

func write(output io.Writer, answer response) bool {
	data, err := json.Marshal(answer)
	if err != nil || len(data) > MaxResponseBytes {
		return false
	}
	_, err = output.Write(append(data, '\n'))
	return err == nil
}

// ToolFailure is a tool's error answer with reason as its text.
func ToolFailure(reason string) map[string]any {
	return map[string]any{"content": []map[string]string{{"type": "text", "text": reason}}, "isError": true}
}

// ToolResult is a tool's answer, its JSON as text and as structured content; a result over
// MaxResultBytes is a failure.
func ToolResult(result any) map[string]any {
	encoded, err := json.Marshal(result)
	if err != nil {
		return ToolFailure("the result could not be encoded")
	}
	if len(encoded) > MaxResultBytes {
		return ToolFailure("the result exceeds its size limit; ask for fewer")
	}
	return map[string]any{"content": []map[string]any{{"type": "text", "text": string(encoded)}}, "structuredContent": result}
}
