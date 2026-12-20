package sessionchat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/zima-oss/jackstay/internal/cli"
	"github.com/zima-oss/jackstay/internal/mcpstdio"
	"github.com/zima-oss/jackstay/internal/sessionchat/chatstore"
)

const maxResponseBytes = mcpstdio.MaxResponseBytes

// bindingWait is how long a tool call waits for the hook's binding (section 3.1).
const bindingWait = 2 * time.Second

// Server is one MCP stdio connection of `jst chat serve` (section 5).
type Server struct {
	chat local
	// name is the --name a launcher gave; "" keeps the session's own.
	name string
	// token is the key a session token gives, "" without one; it overrides the binding's key.
	token string
	// claude says this server runs under a Claude Code process, whose hooks bind its session.
	claude bool
	// ephemeral is the key this connection speaks as while no binding names its session; waited
	// says the first call already waited for one.
	ephemeral string
	waited    bool
	// afterWrite runs once a response is written: what a tool marks only after its handoff.
	afterWrite func()
	// toolBudget bounds one tool call; 0 is toolTimeout.
	toolBudget time.Duration
}

const serveUsage = `usage: jst chat serve [--name NAME]

Serve the agent chat to one session over stdio MCP (docs/design/chat.md section 5). A Claude Code
session is found through the binding its jst hook claude wrote; JACKSTAY_CHAT_SESSION_TOKEN gives
a session of its own; without either the session is ephemeral. The project must enable chat in
jackstay.json.

exit: 0 end of input; 2 invalid configuration, arguments or transport.

example: jst chat serve
`

func init() {
	cli.Register(cli.Command{Name: "chat serve", Summary: "serve the agent chat to one session over MCP", Usage: serveUsage, PrivateArgs: true, Run: Run})
}

// Run starts the chat MCP server from an enabled project.
func Run(args []string, input io.Reader, output, diagnostics io.Writer) int {
	name := ""
	switch {
	case len(args) == 0:
	case len(args) == 2 && args[0] == "--name" && chatstore.ValidName(args[1]):
		name = args[1]
	default:
		fmt.Fprint(diagnostics, serveUsage)
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	here, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(diagnostics, "chat: cannot read the working directory")
		return 2
	}
	chat, err := localChat(ctx, here)
	if err != nil {
		fmt.Fprintf(diagnostics, "chat: %v\n", err)
		return 2
	}
	server := &Server{chat: chat, name: name}
	if server.token, err = tokenKey(); err != nil {
		fmt.Fprintf(diagnostics, "chat: %v\n", err)
		return 2
	}
	_, server.claude = findClaude()
	return server.Serve(input, output, diagnostics)
}

// Serve handles newline-delimited JSON-RPC messages on one stdio connection.
func (server *Server) Serve(input io.Reader, output, diagnostics io.Writer) int {
	return mcpstdio.Serve(input, output, diagnostics, mcpstdio.Handler{Label: "chat MCP", Name: "jackstay-chat", Version: "2",
		Tools: func() any { return toolDefinitions() },
		Call: func(params json.RawMessage) (any, func()) {
			server.afterWrite = nil
			result := server.call(params)
			afterWrite := server.afterWrite
			server.afterWrite = nil
			return result, afterWrite
		}})
}

// session is the session this call speaks as: registered (or refreshed) in the repository's
// channel (section 3.1). A token names it. Under Claude Code, the binding its hooks wrote names it,
// read on every call so a /clear or a late SessionStart moves the server to the right key; the
// first call waits for the binding, later ones do not. Meanwhile, and outside Claude Code, the
// connection speaks as an ephemeral session. A Claude Code session's route is the hooks' to set, so
// the server leaves it as it is.
func (server *Server) session(ctx context.Context) (chatstore.Session, error) {
	engine, delivery := chatstore.EngineOther, chatstore.DeliveryPoll
	if server.claude {
		engine, delivery = chatstore.EngineClaudeCode, ""
	}
	key, source := server.token, chatstore.SourceToken
	if key == "" && server.claude {
		wait := bindingWait
		if server.waited {
			wait = 0
		}
		server.waited = true
		if bound, found := boundKey(ctx, server.chat.store, wait); found {
			key, source = bound, chatstore.SourceEngine
		}
	}
	if key == "" {
		if server.ephemeral == "" {
			server.ephemeral = ephemeralKey()
		}
		key, source, engine, delivery = server.ephemeral, chatstore.SourceEphemeral, chatstore.EngineOther, chatstore.DeliveryPoll
	}
	registration := chatstore.Registration{Key: key, KeySource: source, Engine: engine, Name: server.name,
		Channel: server.chat.channel, Worktree: server.chat.worktree, Branch: server.chat.branch, Delivery: delivery}
	return server.chat.store.Register(ctx, registration)
}

func toolFailure(reason string) map[string]any { return mcpstdio.ToolFailure(reason) }

// toolResult is a tool's answer, its JSON as text and as structured content.
func toolResult(result any) map[string]any { return mcpstdio.ToolResult(result) }

// refusalResult is a refusal of section 5.4 as a tool's answer.
func refusalResult(err error) map[string]any {
	var refusal *chatstore.Refusal
	if errors.As(err, &refusal) {
		return toolResult(map[string]any{"outcome": "refused", "reason": refusal.Reason, "detail": refusal.Detail})
	}
	return toolFailure(err.Error())
}
