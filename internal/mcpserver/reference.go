package mcpserver

import (
	"fmt"
	"slices"
	"strings"
)

// errorMeanings say when each error code is given.
var errorMeanings = map[string]string{
	codeInvalidArgument:   "an argument is not the operation's, is missing, has the wrong type, or would read as a flag",
	codeUnknownOperation:  "no operation of that name",
	codeNotACheckout:      "the repository is not an absolute path to a folder in a git checkout with a `jackstay.json` inside it",
	codeInvalidSettings:   "the checkout's `jackstay.json` cannot be used; the message says why, as `jst check` does. The file is read at each call: once it is repaired, the next call works",
	codeUnknownScope:      "the scope is not one of the project's (`test.list`), nor `changed` (nor `uncovered`, for `test.run`)",
	codeRunNotFound:       "no run of that id in the project's runs (removed past the newest 50 or 7 days, or never made)",
	codeRequestKeyReused:  "the `request_key` was used for a call that asked something else: another operation, other arguments or another checkout",
	codeRequestInProgress: "the first call with this `request_key` is still under way; nothing was started now. The same call gives its answer once it ended",
	codeOutcomeUnknown:    "the first call with this `request_key` began, and its server died before it recorded the answer: the change may have been made whole, in part or not at all. Nothing was started now",
	codeBusy:              "a run of the same kind runs in this worktree (the same scope, task, change, branch to start or batch to add to; any landing), or the server runs 8, or other calls with a `request_key` took 10 seconds to start. Not the outcome `busy`, which is a command's exit 4: it ran, and a lock it needs was not free in time",
	codeTimeout:           "an operation that answers in the call did not end within 50 seconds; its command was stopped",
	codeInsideRun:         "`land.confirm` was called on a server started under `jst test`, `jst review`, `jst land` or `jst batch`, or where that cannot be told; nothing was merged",
	codeFailed:            "the command could not start, or the run store cannot be written or read",
}

// Reference is docs/reference/mcp.md: every operation of `jst mcp`, its inputs, result, errors and
// annotations, as the code defines them.
func Reference() string {
	var page strings.Builder
	page.WriteString(`# MCP operations

Every operation ` + "`jst mcp`" + ` offers, with its inputs, result, error codes and annotations. This page
is generated from the code by ` + "`just reference`" + `; [The MCP server](../guide/mcp-server.md) says how
to connect a client and run a long operation.

Each operation runs the ` + "`jst`" + ` command named in its description, in the checkout ` + "`repo`" + ` names
(default: the server's ` + "`--repo`" + `, else its working folder). A command that runs and exits
non-zero is a result, not an error: read its ` + "`exit_status`" + ` and ` + "`outcome`" + `. An error has
` + "`isError`" + ` true and a code below; ` + "`invalid_argument`" + ` is only a malformed call, never a command's own
refusal. With most codes nothing ran. Four differ: after ` + "`timeout`" + ` the command was stopped and may have
done part of its work, and after ` + "`failed`" + ` it may have begun; ` + "`request_in_progress`" + ` and
` + "`outcome_unknown`" + ` start nothing themselves, and speak of the first call with the same
` + "`request_key`" + `, which is running, or may have made its change.

` + "`busy`" + ` has two meanings. The error ` + "`busy`" + ` is the server refusing to start a run, because one of the
same kind is running or it runs 8 already. The outcome ` + "`busy`" + ` is a command's exit 4: it ran, and the lock
of a branch or a card was not free in time.

Every operation that is not read-only takes a ` + "`request_key`" + `, so that a call whose answer was lost can
be repeated and runs once: [the rules](../guide/mcp-server.md#repeat-a-call-whose-answer-was-lost).

| Operation | Answers | Read-only | Destructive | Idempotent | Open world |
|---|---|---|---|---|---|
`)
	for _, each := range operations {
		answers := "in the call"
		if _, run := each.output["run"]; run && each.name != opRunsStatus {
			answers = "a run id"
		}
		fmt.Fprintf(&page, "| `%s` | %s | %s | %s | %s | %s |\n", each.name, answers, yes(each.readOnly), yes(each.destructive),
			yes(each.idempotent), yes(each.openWorld))
	}
	for _, each := range operations {
		fmt.Fprintf(&page, "\n## %s\n\n%s\n\n", each.name, each.description)
		page.WriteString("| Input | Type | Required | Meaning |\n|---|---|---|---|\n")
		for _, name := range sortedNames(each.properties) {
			schema := each.properties[name].schema()
			description, _ := schema["description"].(string)
			fmt.Fprintf(&page, "| `%s` | %s | %s | %s |\n", name, typeOf(schema), yes(slices.Contains(each.required, name)), description)
		}
		switch {
		case each.name == opRunsList:
			page.WriteString("\nResult: `runs`, a list of [runs](#a-run), newest first.\n")
		case each.output["run"] != nil:
			page.WriteString("\nResult: `run`, [a run](#a-run).\n")
		case each.output["path"] != nil:
			page.WriteString("\nResult: [a command's result](#a-commands-result), with the new card's `id` and `path` (from the repository's root), once it is written.\n")
		case each.output["held"] != nil:
			page.WriteString("\nResult: [a command's result](#a-commands-result), with `held`, the held cards (`card`, `branch`, `worktree`; empty: none), once listed.\n")
		case each.output["bound_cards"] != nil:
			page.WriteString("\nResult: [a command's result](#a-commands-result), with `bound_cards`, the cards taken from the branch's binding: absent when the command printed no `bound cards:` line, `[]` when it said none.\n")
		case members(each.output["report"]) != nil:
			fmt.Fprintf(&page, "\nResult: [a command's result](#a-commands-result), whose `report` has:\n\n| Member of `report` | Meaning |\n|---|---|\n")
			reported := members(each.output["report"])
			for _, name := range sortedNames(reported) {
				schema, _ := reported[name].(map[string]any)
				fmt.Fprintf(&page, "| `%s` | %s |\n", name, schema["description"])
			}
		case each.output["scopes"] != nil:
			page.WriteString("\nResult: [a command's result](#a-commands-result), with `scopes`, the scopes' names.\n")
		default:
			page.WriteString("\nResult: [a command's result](#a-commands-result).\n")
		}
	}
	page.WriteString(`
## A command's result

| Field | Meaning |
|---|---|
`)
	for _, name := range sortedNames(commandOutput) {
		schema, _ := commandOutput[name].(map[string]any)
		fmt.Fprintf(&page, "| `%s` | %s |\n", name, schema["description"])
	}
	page.WriteString(`
## A run

A long operation answers at once with its run. Read it with ` + "`runs.status`" + ` until ` + "`state`" + ` is not
` + "`running`" + `. A run is kept in ` + "`~/.jackstay/PROJECT/mcp-runs/`" + ` (under ` + "`JACKSTAY_HOME`" + ` when set): the
newest 50 of a project, for 7 days; a running one is never removed.

| Field | Meaning |
|---|---|
| ` + "`id`" + ` | the run's id, for ` + "`runs.status`" + ` |
| ` + "`operation`" + `, ` + "`command`" + ` | the operation and the jst command it runs |
| ` + "`worktree`" + ` | the checkout it runs in |
| ` + "`state`" + ` | ` + "`running`" + `; ` + "`ended`" + `; ` + "`lost`" + `: no end was recorded and its lock is no longer held for it |
| ` + "`started`" + `, ` + "`ended`" + ` | when, in UTC |
| ` + "`exit_status`" + ` | the command's exit status, once ended |
| ` + "`outcome_line`" + ` | the line the command ended with (` + "`jst test: outcome=…`" + `, ` + "`jst land: STATE`" + `), once not running |
| ` + "`outcome`" + ` | that line's outcome word, or the exit status as a word |
| ` + "`lines`" + ` | the last lines of its output (` + "`runs.status`" + `'s ` + "`lines`" + `, default 40) |
| ` + "`log`" + ` | the file its whole output is in |
| ` + "`start`" + ` | a ` + "`branch.start`" + ` or ` + "`batch.new`" + ` run's ` + "`branch`" + `, ` + "`worktree`" + ` (its absolute path), ` + "`cards`" + ` (the cards it is bound to; empty: none) and ` + "`held`" + ` (the other branches that hold a card asked for, each as ` + "`card`" + `, ` + "`branch`" + ` and ` + "`worktree`" + `; empty: none found), once it ended with exit status 0. After a ` + "`branch.start`" + ` refused for a held card (exit status 3) only ` + "`held`" + ` and an empty ` + "`cards`" + `: nothing was made |
| ` + "`bound_cards`" + ` | the cards an ended ` + "`land.run`" + ` or ` + "`batch.add`" + ` said it takes from the branch's binding, as its last ` + "`bound cards:`" + ` line says; for a landing that opened or found a change request, those its description holds. Absent when the command printed no such line (an unbound branch, or a stop before the plan), ` + "`[]`" + ` when it said none |
| ` + "`batch_add`" + ` | a ` + "`batch.add`" + ` run's ` + "`outcome`" + ` (` + "`added`" + `, ` + "`nothing to add`" + `, ` + "`conflict`" + `, ` + "`not added`" + `, ` + "`refused`" + `, ` + "`unexpected`" + `), once it ended; on a ` + "`conflict`" + `, ` + "`conflict`" + `: the ` + "`files`" + ` still unmerged in the mid-squash checkout and ` + "`next`" + `, what to run |

## Error codes

| Code | Given when |
|---|---|
`)
	for _, code := range errorCodes {
		fmt.Fprintf(&page, "| `%s` | %s |\n", code, errorMeanings[code])
	}
	return page.String()
}

// members are the properties of a result's member whose schema gives them, else nil.
func members(schema any) map[string]any {
	object, _ := schema.(map[string]any)
	properties, _ := object["properties"].(map[string]any)
	return properties
}

func yes(value bool) string {
	if value {
		return "yes"
	}
	return "no"
}

func sortedNames[Value any](properties map[string]Value) []string {
	names := make([]string, 0, len(properties))
	for name := range properties {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// typeOf is a schema's type as the reference writes it.
func typeOf(schema map[string]any) string {
	kind, _ := schema["type"].(string)
	switch kind {
	case "integer":
		return fmt.Sprintf("integer, %v to %v", schema["minimum"], schema["maximum"])
	case "array":
		items, _ := schema["items"].(map[string]any)
		text := "list of " + typeOf(items)
		if maximum, found := schema["maxItems"]; found {
			text += fmt.Sprintf(", at most %v", maximum)
		}
		return text
	case "string":
		if values, found := schema["enum"].([]string); found {
			return "one of " + strings.Join(values, ", ")
		}
		if maximum, found := schema["maxLength"]; found && schema["pattern"] == nil {
			return fmt.Sprintf("string, at most %v characters", maximum)
		}
		return "string"
	}
	return kind
}
