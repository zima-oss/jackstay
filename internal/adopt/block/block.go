// Package block is the AGENTS block `jst adopt` writes (docs/design/adopt.md section 8): one item per
// task an agent has in hand, printed from the project's jackstay.json — an item appears only when the
// sections it needs are there and every command it names is in this jackstay — then the profile's
// rules. It also finds the block in a file, between its jackstay-adopt markers.
package block

import (
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/zima-oss/jackstay/internal/adopt/templates"
	projectconfig "github.com/zima-oss/jackstay/internal/config" // `config` is the parameter that holds the file
	scopes "github.com/zima-oss/jackstay/internal/testing"
)

// Inputs are what the block is printed from.
type Inputs struct {
	// Config is the project's prospective jackstay.json (encoding/json's model).
	Config map[string]any
	// Has says a command of that name is in this jackstay.
	Has func(command string) bool
	// Rules are the profile's lines; LeaveOut the item IDs the profile drops.
	Rules    []string
	LeaveOut []string
}

type item struct {
	id string
	// first puts the item in the block's first list: a substitution, "instead of X, run Y", which
	// agents most need and least follow (measured over 13 sessions: raw test runners 675 times, gh
	// 119, sleep 55, git worktree 30). The list keeps the order of items, the most frequent first;
	// landing (`jst land`, the substitute for `gh pr merge` and a raw push) has its own item.
	first    bool
	commands []string
	wanted   func(config map[string]any) bool
	text     func(config map[string]any) string
}

func always(map[string]any) bool { return true }

func section(config map[string]any, name string) map[string]any {
	members, _ := config[name].(map[string]any)
	return members
}

func hasSection(name string) func(map[string]any) bool {
	return func(config map[string]any) bool { return section(config, name) != nil }
}

var items = []item{
	{id: "test", commands: []string{"test", "test list", "test last"}, wanted: always, first: true, text: testText},
	{id: "test-split", commands: []string{"test", "test uncovered", "test pre-pr"}, wanted: func(config map[string]any) bool {
		return len(coveredScopes(config)) > 0
	}, first: true, text: splitText},
	{id: "checks", commands: []string{"checks"}, wanted: func(config map[string]any) bool {
		account, _ := section(config, "github")["account"].(string)
		return account != ""
	}, first: true, text: fixed(
		"- **Instead of `gh pr checks --watch` or `gh run watch`**, run `jst checks wait` or\n" +
			"  `jst checks run-wait`; `jst checks status` reads them once. jackstay acts as `github.account`.")},
	{id: "wait", commands: []string{"wait"}, wanted: always, first: true, text: fixed(
		"- **Instead of `sleep N`**, run `jst wait … --timeout S`: until a process ends, a file appears or a\n" +
			"  log line matches.")},
	{id: "branches", commands: []string{"start", "sync", "tidy"}, wanted: always, text: fixed(
		"- **Branches and worktrees**: `jst start NAME` makes a branch and its worktree on the default\n" +
			"  branch as fetched; `jst tidy --fix --branch NAME` removes them once merged; a harness may make its\n" +
			"  own. `jst sync` merges the default branch in; never rebase.")},
	{id: "bg", commands: []string{"bg", "procs", "procs stop"}, wanted: always, first: true, text: fixed(
		"- **Instead of `&` or `nohup`**, run `jst bg --for MIN --name N -- COMMAND`; `jst procs stop N`\n" +
			"  stops it.")},
	{id: "discard", commands: []string{"discard", "trash"}, wanted: always, first: true, text: discardText},
	{id: "evidence", commands: []string{"receipts export", "receipts verify"}, wanted: hasSection("receipts"), text: fixed(
		"- **Share a counted pass**: `jst receipts export KEY`. Check one with `jst receipts verify`, taking\n" +
			"  the expected digest, revision and key from a trusted source, never from the receipt.")},
	{id: "cache", commands: []string{"cache"}, wanted: hasSection("receipts"), text: fixed(
		"- **A step that says `cached`** reused a pass: `jst cache show HASH` shows what it covered;\n" +
			"  `jst cache prune` clears old entries.")},
	{id: "lock", commands: []string{"lock"}, wanted: func(config map[string]any) bool {
		enabled, _ := section(config, "lock")["enabled"].(bool)
		return enabled
	}, text: lockText},
	{id: "guard", commands: []string{"guard"}, wanted: always, text: guardText},
	{id: "out", commands: []string{"out", "out show"}, wanted: func(config map[string]any) bool {
		return outputMode(config) != ""
	}, text: outText},
	{id: "land", commands: []string{"land"}, wanted: hasSection("land"), text: landText},
	{id: "batch", commands: []string{"batch new", "batch add", "batch show", "batch blame", "land"}, wanted: hasSection("land"), text: fixed(
		"- **Several slices in one change request**: `jst batch new NAME` makes a batch branch and its\n" +
			"  worktree; `jst batch add SLICE` adds a slice's new commits to it (adding a slice again takes only\n" +
			"  its new commits); `jst batch show` lists the members; `jst land` on a batch lands it;\n" +
			"  `jst batch blame CHECK` names the members whose own diff touches what the check judges\n" +
			"  (`test.checks`). Never rebase a slice that is in a batch: a re-add takes only commits the batch\n" +
			"  lacks.")},
	// Advertise review where the project declares a review section.
	{id: "review", commands: []string{"review", "review check"}, wanted: hasSection("review"), text: fixed(
		"- **Review**, outside the agent sandbox (it records the round): `jst review BASE..REV --task NAME`\n" +
			"  (the project's reviewers; `--reviewer claude-code` or `codex,claude-code` for others);\n" +
			"  `--background` returns at once and the result comes as a chat\n" +
			"  event; `jst review check BASE..REV --task NAME` says if it is clear.\n" +
			"  Before calling a finding a blocker, check its rating: an unusual one blocks only with an ordinary-work path.")},
	{id: "mcp", commands: []string{"mcp"}, wanted: always, text: mcpText},
	{id: "cards", commands: []string{"lint pr", "lint range", "cards", "start", "cards held", "cards assign", "cards unassign", "cards show", "cards next", "stage show"}, wanted: hasSection("cards"), text: cardsText},
	{id: "cards-from-review", commands: []string{"cards new"}, wanted: func(config map[string]any) bool {
		series, _ := section(config, "cards")["series"].(string)
		template, _ := section(config, "cards")["template"].(string)
		return series != "" && template != ""
	}, text: fixed(
		"- **A review finding left for later** becomes a card: `jst cards new --from-review TASK ROUND --finding ID`\n" +
			"  (the ids are in `jst review show TASK ROUND --json`, `outcome.ledger`); never number a card by hand.")},
	{id: "ids", commands: []string{"id"}, wanted: hasSection("ids"), text: idsText},
	{id: "changes", commands: []string{"changes new", "changes check"}, wanted: hasSection("changes"), text: fixed(
		"- **A user-facing change** gets a changelog entry: `jst changes new --slug S`; `jst changes check`.")},
	{id: "release", commands: []string{"release prepare"}, wanted: hasSection("release"), text: fixed(
		"- **Releases** are made by the release workflow's pull request, never a tag by hand;\n" +
			"  `jst release prepare` shows the next one.")},
	{id: "log", commands: []string{"log", "stats"}, wanted: always, text: fixed(
		"- **After a surprising failure**, read `jst log --session ID` (or `--trace ID`) and\n" +
			"  `jst stats REPORT` before asking.")},
	{id: "status", commands: []string{"status"}, wanted: always, text: fixed(
		"- **What is going on here**: `jst status` shows worktrees, agent sessions, recent events, chat,\n" +
			"  the brief and background jobs; `jst status PATH…` gives one row per repository.")},
	{id: "context-brief", commands: []string{"brief save", "brief show"}, wanted: always, text: fixed(
		"- **Carry task context through compaction** with `jst brief save` and `jst brief show`. Keep the brief short and free of secrets.")},
	{id: "owner", commands: []string{"owner"}, wanted: always, text: fixed(
		"- **The owner's words**: `jst owner --grep RE` to find a ruling to quote.")},
	{id: "profiles", commands: []string{"profile export", "profile verify"}, wanted: hasSection("adopt"), text: fixed(
		"- **Share an adoption profile** with `jst profile export`; verify its digest before adopting it.")},
	{id: "chat", commands: []string{"chat serve", "setup"}, wanted: func(config map[string]any) bool {
		return section(config, "chat")["enabled"] == true
	}, text: fixed(
		"- **Coordinate with other sessions**: `jst setup --chat` shows the MCP host setup. Use chat tools\n" +
			"  to send a request, read your inbox and acknowledge messages you process.")},
	{id: "chat-codex", commands: []string{"chat serve"}, wanted: func(config map[string]any) bool {
		chat := section(config, "chat")
		return chat["enabled"] == true && section(chat, "codex_bridge")["enabled"] == true
	}, text: fixed(
		"- **Chat in Codex**: read your inbox with `chat.inbox` from `jst chat serve`; the Codex bridge's push\n" +
			"  returns in jackstay 1.")},
	{id: "chat-claude", commands: []string{"hook claude"}, wanted: func(config map[string]any) bool {
		chat := section(config, "chat")
		return chat["enabled"] == true && section(chat, "claude_code")["enabled"] == true
	}, text: fixed(
		"- **Chat in Claude Code**: the owner-configured `jst hook claude` rings when messages wait; read them\n" +
			"  with `chat.inbox` and answer a request with `chat.respond`.")},
	{id: "doctor", commands: []string{"doctor", "check", "adopt", "setup"}, wanted: always, text: fixed(
		"- **Is jackstay healthy here**: `jst doctor`; `jst check` (is `jackstay.json` usable); `jst adopt --plan` (is\n" +
			"  this project up to date with jackstay). For machine PATH repairs, preview `jst setup --plan`.")},
}

// mcpText says what `jst mcp` is; where the project lands changes, that land.confirm is a person's
// merge (W-153).
func mcpText(config map[string]any) string {
	text := "- **The `jst mcp` tools**, when this session has them, run these commands as MCP operations; a\n" +
		"  long one answers with a run id: read it with `runs.status` until it is not running.\n" +
		"  Give a call that changes something a new `request_key`; if its answer is lost, repeat it with the same key."
	if section(config, "land") != nil {
		text += "\n  `land.confirm` merges on the host: call it only after a person approved that change and its head."
	}
	return text
}

// discardText follows `trash.keep`: an undo only when the project keeps what is dropped (W-107).
func discardText(config map[string]any) string {
	if section(config, "trash")["keep"] == "on" {
		return "- **Instead of `git restore` or `git checkout -- PATH`**, run `jst discard PATH…`;\n" +
			"  `jst trash restore` brings the changes back."
	}
	return "- **Instead of `git restore` or `git checkout -- PATH`**, run `jst discard PATH…`;\n" +
		"  it drops the changes and logs it (`jst trash list`)."
}

func fixed(text string) func(map[string]any) string {
	return func(map[string]any) string { return text }
}

func testText(config map[string]any) string {
	scopes := section(section(config, "test"), "scopes")
	if len(scopes) == 0 {
		return "- **Instead of `go test`, `pytest`, `npm test` or another runner**, run `jst test -- COMMAND`.\n" +
			"  Only `passed` is a pass: read the last `jst test:` line. After a failure, `jst test last`\n" +
			"  (a run not logged names its output file).\n" + evidenceText
	}
	text := "- **Instead of `go test`, `pytest`, `npm test` or another runner**, run `jst test SCOPE`\n" +
		"  (`jst test list` names them and when each is due). Only `passed` is a pass: read the last\n" +
		"  `jst test:` line. After a failure, `jst test last`, not a rerun (a run not logged names its\n" +
		"  output file)."
	// The top scope: the last of `test.selection.order`, else `gate`.
	top := projectconfig.TopScope(section(config, "test"))
	if _, declared := scopes[top]; declared && !splitsChanges(config) {
		text += "\n  Before a pull request: `jst test " + top + " --commit HEAD` (on a clean copy of the commit)."
	}
	if section(section(config, "test"), "selection") != nil {
		text += "\n  Preview path-based selection with `jst test plan changed --base REF`."
	}
	for _, scope := range scopes {
		if entry, _ := scope.(map[string]any); entry["focus"] != nil {
			text += "\n  Some of a scope's tests, instead of the runner's own filter: `jst test SCOPE --filter PATTERN`\n" +
				"  (a scope with `focus`; recorded as focused, never the scope's pass)."
			break
		}
	}
	return text + " No scope fits: `jst test -- COMMAND`.\n" + evidenceText
}

// systemNames are the systems a scope's `ci` names, as people call them.
var systemNames = map[string]string{"linux": "Linux", "darwin": "macOS"}

// coveredScopes are the nodes with `run` that CI covers, through their own `ci` or as a dep of a
// scope that has one, each with the systems it is covered on (docs/design/land.md section 7.4).
func coveredScopes(config map[string]any) map[string][]string {
	// The graph reads the section as encoding/json gives it; a Go literal is brought to that form.
	var test map[string]any
	if data, err := json.Marshal(section(config, "test")); err != nil || json.Unmarshal(data, &test) != nil {
		return nil
	}
	return scopes.CoveredSystems(test)
}

// splitsChanges says whether `jst test changed` can split a change between here and CI: some
// scope is covered and the project selects scopes by path (`test.selection`).
func splitsChanges(config map[string]any) bool {
	return len(coveredScopes(config)) > 0 && section(section(config, "test"), "selection") != nil
}

// splitText states where tests run (docs/design/land.md section 7.4): what CI runs, on which
// systems, what an agent runs before a pull request (when the project selects by path), what
// `jst test pre-pr` runs, and what before an install or a tag.
func splitText(config map[string]any) string {
	covered := coveredScopes(config)
	var order []string
	groups := map[string][]string{}
	for _, name := range slices.Sorted(maps.Keys(covered)) {
		var words []string
		for _, system := range covered[name] {
			word, known := systemNames[system]
			if !known {
				word = system
			}
			words = append(words, word)
		}
		where := strings.Join(words, " and ")
		if _, seen := groups[where]; !seen {
			order = append(order, where)
		}
		groups[where] = append(groups[where], name)
	}
	parts := make([]string, 0, len(order))
	for _, where := range order {
		parts = append(parts, strings.Join(groups[where], ", ")+" on "+where)
	}
	text := "- **Where tests run**: CI runs " + strings.Join(parts, "; ") + " and is the gate. "
	// Without `test.selection`, `jst test changed` cannot split a change: the test item's gate line
	// says what to run before a pull request.
	if splitsChanges(config) {
		text += "Before a pull request: `jst test changed`. "
	}
	return wrap(text + "`jst test pre-pr` runs only what CI covers on no system. " +
		"Before an install or a tag: `jst test uncovered`.")
}

// wrap breaks an item's text at spaces outside code spans into lines of at most 100 characters,
// the later ones indented by two spaces.
func wrap(text string) string {
	var words []string
	for _, field := range strings.Fields(text) {
		if last := len(words) - 1; last >= 0 && strings.Count(words[last], "`")%2 == 1 {
			words[last] += " " + field
			continue
		}
		words = append(words, field)
	}
	var lines []string
	line := ""
	for _, word := range words {
		switch {
		case line == "":
			line = word
		case len(line)+1+len(word) > 100:
			lines = append(lines, line)
			line = "  " + word
		default:
			line += " " + word
		}
	}
	return strings.Join(append(lines, line), "\n")
}

// evidenceText says where the commands that record evidence run (#59).
const evidenceText = "  `jst test` records evidence the agent sandbox may only read: run it outside the sandbox."

func guardText(config map[string]any) string {
	text := "- **When the guard refuses** a command, run what it names instead, never a workaround. Read a\n" +
		"  `jst guard let this command run, with a warning` line before going on."
	if section(config, "guard") != nil {
		text += " Its rules: `jackstay.json` (`guard`)."
	}
	return text
}

// outputMode is `guard.output.mode` when it turns output shortening on, else "".
func outputMode(config map[string]any) string {
	mode, _ := section(section(config, "guard"), "output")["mode"].(string)
	if mode != "hint" && mode != "rewrite" {
		return ""
	}
	return mode
}

// outText follows `guard.output` (experimental): the guard warns of a command that may print more
// than the limit (hint), or runs it through `jst out` (rewrite).
func outText(config map[string]any) string {
	limit := "8"
	switch given := section(section(config, "guard"), "output")["limit_kb"].(type) {
	case float64:
		limit = strconv.Itoa(int(given))
	case int:
		limit = strconv.Itoa(given)
	case json.Number:
		limit = given.String()
	}
	if outputMode(config) == "rewrite" {
		return "- **Large outputs** (experimental): a command that may print more than " + limit + " KiB runs as\n" +
			"  `jst out -- COMMAND`, which prints its head and tail; the `jst out show ID --lines A-B` it names prints what it cut."
	}
	return "- **Large outputs** (experimental): the guard warns of a command that may print more than " + limit + " KiB;\n" +
		"  run the narrower form it names, or `jst out -- COMMAND` (head and tail; `jst out show ID --lines A-B`)."
}

// landText follows land.autonomy: only merge-when-green lets the agent merge; any other value,
// or none, is read as prepare.
// lockText names whom a locked command keeps out: the machine's runs, or under lock.scope
// "repository" the runs of the repository's other worktrees.
func lockText(config map[string]any) string {
	if scope, _ := section(config, "lock")["scope"].(string); scope == "repository" {
		return "- **A heavy command** the other worktrees of this repository must not overlap: `jst lock -- COMMAND`."
	}
	return "- **A heavy command** others on this machine must not overlap: `jst lock -- COMMAND`."
}

func landText(config map[string]any) string {
	alone := ""
	if names, _ := section(config, "land")["alone"].([]any); len(names) > 0 {
		alone = "\n  A batch whose own diff touches a path set `land.alone` names is refused: land its slices one by\n" +
			"  one instead, each with its own `jst land`, never in the batch."
	}
	if autonomy, _ := section(config, "land")["autonomy"].(string); autonomy == "merge-when-green" {
		text := "- **Land a change**: `jst land --title T` pushes, opens the change request, waits for the required\n" +
			"  checks and merges. It stops at `jst land: ready for a person` for the paths `land.human_paths`\n" +
			"  lists: say so and stop; never merge on the host (`gh pr merge` is refused), never run\n" +
			"  `--confirm`."
		if changedPassOn(config) {
			text += "\n  It merges only after a passing `jst test changed`, run from a clean tree after the last commit;\n" +
				"  when it says `base moved`, fetch and run `jst test changed` again."
		}
		return text + alone
	}
	return "- **Land a change**: `jst land --title T` pushes, opens the change request and waits for the\n" +
		"  required checks; a person merges. At `jst land: ready for a person`, say so and stop; never merge\n" +
		"  on the host (`gh pr merge` is refused), never run `--confirm`." + alone
}

// changedPassOn says jst land needs a `jst test changed` pass: `land.changed_pass`, else whether
// `test` has `selection` or a `changed` scope.
func changedPassOn(config map[string]any) bool {
	if set, ok := section(config, "land")["changed_pass"].(bool); ok {
		return set
	}
	test := section(config, "test")
	if _, found := test["selection"]; found {
		return true
	}
	scopes, _ := test["scopes"].(map[string]any)
	_, found := scopes["changed"]
	return found
}

func cardsText(config map[string]any) string {
	branch, _ := section(config, "cards")["branch"].(string)
	if branch == "" {
		branch = "main"
	}
	// Where the unit is the pull request, a branch's own commits carry no line: its description does.
	judge := "`jst lint pr` judges a pull request's description"
	if unit, _ := section(config, "cards")["unit"].(string); unit == "commit" {
		judge = "`jst lint range origin/" + branch + "..HEAD` judges each commit"
	}
	text := "- **Commits to the default branch** carry `Card: <ID>` or `Card: none (why)`:\n  " + judge +
		"; `jst cards ID` shows what landed per card.\n" +
		"  A new card keeps `\"commits\": []`: its commits are the `Card:` lines, never written into the card.\n" +
		"- **A branch's cards**: `jst start NAME --card ID` binds a new branch to cards,\n" +
		"  `jst cards assign ID --branch NAME` an existing one; `jst cards unassign` takes cards off it;\n  "
	if section(config, "land") != nil {
		text += "`jst land` names bound cards in the `Card:` line (off: `cards.binding_defaults`\n  or `--no-binding-defaults`); "
	}
	return text + "`jst cards held` lists cards a\n  checked-out branch is bound to.\n" +
		"- **Cards as `" + branch + "` has them**: `jst cards show ID` prints a card's fields, bound branches, holders\n" +
		"  and landings; `jst cards next` lists the ready cards whose dependencies are closed, each with its\n" +
		"  holder (`--free` leaves the held ones out); `jst stage show STAGE` lists a stage's cards."
}

func idsText(config map[string]any) string {
	text := "- **Numbers** come from `jst id next SERIES`, never by hand"
	if section(config, "records") != nil {
		return text + "; `jst new SERIES --slug S` makes a\n  record, `jst view SERIES` prints their table."
	}
	return text + "."
}

// ItemIDs are the IDs a profile's `agents.leave_out` may name.
func ItemIDs() []string {
	ids := make([]string, len(items))
	for index, entry := range items {
		ids[index] = entry.id
	}
	return ids
}

// Render is the block's text between the markers, ending in a newline.
func Render(inputs Inputs) string {
	var out strings.Builder
	out.WriteString("## jst: the tools for working on this project\n\n")
	out.WriteString("`jst` is installed here; use it before a hand-written shell loop. `jst help` lists the commands,\n")
	out.WriteString("`jst <command> --help` gives a command's flags, an example and its exit codes.\n\n")
	out.WriteString("### Instead of a hand-written command\n\n")
	for _, first := range []bool{true, false} {
		if !first {
			out.WriteString("\n### The other tools\n\n")
		}
		for _, entry := range items {
			if entry.first == first {
				writeItem(&out, entry, inputs)
			}
		}
	}
	if len(inputs.Rules) > 0 {
		out.WriteString("\n### This project's organisation\n\n")
		for _, rule := range inputs.Rules {
			out.WriteString("- " + rule + "\n")
		}
	}
	return out.String()
}

const (
	beginPrefix = "<!-- jackstay-adopt: begin agents-block"
	// End is the line that closes the block.
	End = "<!-- jackstay-adopt: end agents-block -->"
)

// writeItem writes an item when the project wants it and this jackstay has every command it names.
func writeItem(out *strings.Builder, entry item, inputs Inputs) {
	if slices.Contains(inputs.LeaveOut, entry.id) || !entry.wanted(inputs.Config) {
		return
	}
	for _, command := range entry.commands {
		if !inputs.Has(command) {
			return
		}
	}
	out.WriteString(entry.text(inputs.Config))
	out.WriteString("\n")
}

// Begin is the line that opens a block whose text is body.
func Begin(body string) string {
	return beginPrefix + " sha256:" + templates.Hash(body) +
		" — written by `jst adopt` from jackstay.json and the profile; change those, not this text -->"
}

// Marked is the block with its markers, ending in a newline.
func Marked(body string) string {
	return Begin(body) + "\n" + body + End + "\n"
}

// Kind is what Locate found.
type Kind int

// What a file can hold.
const (
	None      Kind = iota // no block
	Current               // a marked block: Start and Stop are the begin and end lines
	Malformed             // markers that do not make one block
)

// Found is where the block is in a file's lines.
type Found struct {
	Kind        Kind
	Start, Stop int
	// Intact says a Current block's text still matches its begin line's hash.
	Intact bool
	// Body is a Current block's text between the markers.
	Body string
}

// Locate finds the block in a file's lines (the text split at "\n").
func Locate(lines []string) Found {
	var begins, ends []int
	for index, line := range lines {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, beginPrefix):
			begins = append(begins, index)
		case trimmed == End:
			ends = append(ends, index)
		}
	}
	switch {
	case len(begins) == 1 && len(ends) == 1 && begins[0] < ends[0]:
		start, stop := begins[0], ends[0]
		body := strings.Join(lines[start+1:stop], "\n") + "\n"
		if start+1 == stop {
			body = ""
		}
		return Found{Kind: Current, Start: start, Stop: stop, Body: body, Intact: hashOf(lines[start]) == templates.Hash(body)}
	case len(begins) > 0 || len(ends) > 0:
		return Found{Kind: Malformed}
	}
	return Found{Kind: None}
}

func hashOf(beginLine string) string {
	_, after, found := strings.Cut(beginLine, "sha256:")
	if !found || len(after) < 12 {
		return ""
	}
	return after[:12]
}
