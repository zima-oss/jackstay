package testcache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/zima-oss/jackstay/internal/supervise"
)

// toolchainBudget bounds one toolchain command, as for the receipts key.
const toolchainBudget = 60 * time.Second

// Runner runs one toolchain command in dir with environ and returns what it printed; an error when
// it could not run, failed or said less than it wrote.
type Runner func(ctx context.Context, argv []string, dir string, environ []string) (string, error)

// Toolchain runs toolchain commands once per (argv, cwd, digest of the environ) for the life of
// one `jst test` process, so a node and its dependants, and the project-wide toolchain, do not
// run the same command again. A toolchain changed in the middle of a run goes unnoticed until the
// next run: a stated limit.
type Toolchain struct {
	run   Runner
	mutex sync.Mutex
	said  map[string]*toolAnswer
}

type toolAnswer struct {
	once sync.Once
	said string
	err  error
}

// NewToolchain is a memo over run (RunTool when nil).
func NewToolchain(run Runner) *Toolchain {
	if run == nil {
		run = RunTool
	}
	return &Toolchain{run: run, said: map[string]*toolAnswer{}}
}

// Say is what argv printed in dir with environ, running it only the first time this key is asked;
// a failure is remembered too.
func (toolchain *Toolchain) Say(ctx context.Context, argv []string, dir string, environ []string) (string, error) {
	key := memoKey(argv, dir, environ)
	toolchain.mutex.Lock()
	answer, found := toolchain.said[key]
	if !found {
		answer = &toolAnswer{}
		toolchain.said[key] = answer
	}
	toolchain.mutex.Unlock()
	answer.once.Do(func() {
		answer.said, answer.err = toolchain.run(ctx, slices.Clone(argv), dir, slices.Clone(environ))
		// An answer cut short by this caller's own end says nothing of the toolchain: the next
		// caller runs the command again.
		if answer.err != nil && ctx.Err() != nil {
			toolchain.mutex.Lock()
			if toolchain.said[key] == answer {
				delete(toolchain.said, key)
			}
			toolchain.mutex.Unlock()
		}
	})
	return answer.said, answer.err
}

// Outputs are what each command printed (Say), in order: a node's own toolchain for its hash.
func (toolchain *Toolchain) Outputs(ctx context.Context, commands [][]string, dir string, environ []string) ([]ToolOutput, error) {
	outputs := make([]ToolOutput, 0, len(commands))
	for _, command := range commands {
		said, err := toolchain.Say(ctx, command, dir, environ)
		if err != nil {
			return nil, err
		}
		outputs = append(outputs, ToolOutput{Command: slices.Clone(command), Said: said})
	}
	return outputs, nil
}

// memoKey is the argv, the folder and a digest of the environ, sorted so its order does not count.
func memoKey(argv []string, dir string, environ []string) string {
	sorted := slices.Sorted(slices.Values(environ))
	digest := sha256.Sum256([]byte(strings.Join(sorted, "\x00")))
	data, _ := json.Marshal([]any{argv, dir, hex.EncodeToString(digest[:])})
	return string(data)
}

// RunTool runs one toolchain command under toolchainBudget: what it printed (output, then
// errors), or a *NoHash naming why there is none.
func RunTool(ctx context.Context, argv []string, dir string, environ []string) (string, error) {
	if len(argv) == 0 {
		return "", noHash("a toolchain command is empty")
	}
	bounded, cancel := context.WithTimeout(ctx, toolchainBudget)
	defer cancel()
	captured, err := supervise.Capture(bounded, argv, dir, environ, nil)
	command := strings.Join(argv, " ")
	switch {
	case err != nil:
		return "", noHash("the toolchain command %s could not be run: %v", command, err)
	case captured.Status != 0:
		return "", noHash("the toolchain command %s failed (%d)", command, captured.Status)
	case captured.Incomplete != "":
		return "", noHash("the toolchain command %s gave incomplete output: %s", command, captured.Incomplete)
	}
	return string(captured.Stdout) + string(captured.Stderr), nil
}
