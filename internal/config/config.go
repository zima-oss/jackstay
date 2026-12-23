// Package config finds, reads and checks a project's jackstay.json (docs/design/implementation.md sections 3.2 and 4,
// testing.md; docs/design/implementation.md section 3). The file is the nearest jackstay.json at or above a folder;
// it is read strictly (one JSON object, no key twice, finite numbers) and checked against one
// table of keys and types. A section that cannot be used is left out of what Load returns; a
// needed one makes Load fail. Regular expressions are RE2 (W-036).
//
// Not yet here: the meaning checks of the `test` section (its types are checked); nothing in Go
// reads that section until `jst test` is written in Go.
package config

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/zima-oss/jackstay/internal/homedir"
	"github.com/zima-oss/jackstay/internal/testreport"
	"github.com/zima-oss/jackstay/internal/version"
)

// Name is the project file's name.
const Name = "jackstay.json"

// EditorSchemaURL is the editor schema of jackstay release `release` (X.Y.Z), on that release's tag:
// the keys a project pinned to it may use, which do not move when main does.
func EditorSchemaURL(release string) string {
	return (&url.URL{
		Scheme: "https",
		Host:   "raw.githubusercontent.com",
		Path:   "/zima-oss/jackstay/v" + release + "/schemas/jackstay.schema.json",
	}).String()
}

// Schema is the newest jackstay.json this jackstay reads.
const Schema = 6

// Schema3Release is the first jackstay that reads "jackstay_schema": 3.
const Schema3Release = "0.6.0"

// Schema4Release is the first jackstay that reads "jackstay_schema": 4.
const Schema4Release = "0.7.0"

// Schema5Release is the first jackstay that reads "jackstay_schema": 5.
const Schema5Release = "0.7.2"

// Stage5Sections need "jackstay_schema": 5: `extends`, the folder classes and where worktrees go.
var Stage5Sections = []string{"extends", "paths", "worktrees"}

// Schema5Keys are the keys of config that need "jackstay_schema": 5: what a jackstay before 0.7.2
// does not know.
func Schema5Keys(config Config) []string {
	var found []string
	for _, key := range Stage5Sections {
		if _, ok := config[key]; ok {
			found = append(found, key)
		}
	}
	return found
}

// Schema6Release is the first jackstay that reads "jackstay_schema": 6.
const Schema6Release = "0.8.0"

// sectionKey is a key inside a section of jackstay.json.
type sectionKey struct{ section, key string }

// stage6Keys are the keys inside a section that need "jackstay_schema": 6. Schema 6 is frozen from
// 0.8.0-rc.1: projects may pin a candidate, so a key, an allowed value or a wider bound that
// comes later needs the next schema (TestSchema6IsFrozen holds the keys and most of the values, and
// says which it does not see).
var stage6Keys = []sectionKey{
	// named path sets: paths.sets
	{"paths", "sets"},
	// paths that land alone: land.alone
	{"land", "alone"},
	// CI check names mapped to path sets: test.checks
	{"test", "checks"},
	// scopes the pre-PR run skips: test.pre_pr
	{"test", "pre_pr"},
	// cards made from a review: cards.series, cards.template
	{"cards", "series"}, {"cards", "template"},
	// the switches of a branch's binding to cards: cards.exclusive, cards.binding_defaults
	{"cards", "exclusive"}, {"cards", "binding_defaults"},
	// output shortening: guard.output
	{"guard", "output"},
}

// stage6GuardRules are the ids of the built-in guard rules added in schema 6: jackstay 0.7.x
// refuses them in `guard.rules` as no built-in rule's id.
var stage6GuardRules = []string{
	LargeOutputRule,
}

// RemovedGuardRules are the ids of built-in guard rules schema 6 dropped. A file below 6 may still
// set one, without effect; a file at 6 that does is refused, and `jst adopt` drops the entry when it
// moves a file to 6.
var RemovedGuardRules = []string{"git-worktree"}

// Schema6Keys are the keys of config that need "jackstay_schema": 6, by their path: what a jackstay
// before 0.8.0 does not know.
func Schema6Keys(config Config) []string {
	var found []string
	for _, each := range stage6Keys {
		if has(objectOf(config[each.section]), each.key) {
			found = append(found, each.section+"."+each.key)
		}
	}
	// path sets named inside a list: test.selection.rules[].set (land.human_paths and
	// guard.rules.ID.paths name sets in the same form as globs: the schema number says which)
	for index, raw := range items(objectOf(objectOf(config["test"])["selection"])["rules"]) {
		if has(objectOf(raw), "set") {
			found = append(found, fmt.Sprintf("test.selection.rules[%d].set", index))
		}
	}
	// built-in guard rules added in schema 6
	rules := objectOf(objectOf(config["guard"])["rules"])
	for _, id := range sortedKeys(rules) {
		if slices.Contains(stage6GuardRules, id) {
			found = append(found, "guard.rules."+id)
		}
	}
	return found
}

// Stage1Sections need "jackstay_schema": 2.
var Stage1Sections = []string{"cards", "ids", "records", "changes", "procs", "release", "github", "review", "adopt"}

// Stage3Sections need "jackstay_schema": 3, and so do the keys Schema3Keys names inside older sections.
var Stage3Sections = []string{"$schema", "chat", "brief", "status", "land"}

// stage3RunKeys are the keys of a test scope or step, and of a receipts command, that need
// "jackstay_schema": 3.
var stage3RunKeys = []string{"selector", "report", "reports", "empty_exit", "xcresult_bundles", "kind"}

// stage3GraphKeys are the keys of the task graph (docs/design/land.md section 7.1) that need
// "jackstay_schema": 3: `deps` on a scope or step, `ci` and `systems` on a scope.
var stage3GraphKeys = []string{"deps", "ci", "systems"}

// Schema3Keys are the keys of config that need "jackstay_schema": 3, by their path: what a
// jackstay before 0.6.0 does not know.
func Schema3Keys(config Config) []string {
	var found []string
	for _, key := range Stage3Sections {
		if _, ok := config[key]; ok {
			found = append(found, key)
		}
	}
	reviewers := objectOf(objectOf(config["review"])["reviewers"])
	for _, name := range sortedKeys(reviewers) {
		if has(objectOf(reviewers[name]), "mcp_servers") {
			found = append(found, "review.reviewers."+name+".mcp_servers")
		}
	}
	if has(objectOf(config["trash"]), "keep") {
		found = append(found, "trash.keep")
	}
	if has(objectOf(config["adopt"]), "profile_sha256") {
		found = append(found, "adopt.profile_sha256")
	}
	test := objectOf(config["test"])
	if has(test, "selection") {
		found = append(found, "test.selection")
	}
	for _, kind := range []string{"scopes", "steps"} {
		runs := objectOf(test[kind])
		for _, name := range sortedKeys(runs) {
			run := objectOf(runs[name])
			for _, key := range append(slices.Clone(stage3RunKeys), stage3GraphKeys...) {
				if has(run, key) {
					found = append(found, fmt.Sprintf("test.%s.%s.%s", kind, name, key))
				}
			}
		}
	}
	for index, raw := range items(objectOf(config["receipts"])["commands"]) {
		command := objectOf(raw)
		for _, key := range append([]string{"judge"}, stage3RunKeys[1:]...) {
			if has(command, key) {
				found = append(found, fmt.Sprintf("receipts.commands[%d].%s", index, key))
			}
		}
	}
	return found
}

// stage4RunKeys are the keys of a test scope or step that need "jackstay_schema": 4, and
// stage4ScopeKeys those of a scope alone: what jackstay 0.6.x refuses as unknown.
var (
	stage4RunKeys   = []string{"inputs", "exclude", "refs", "merge_bases", "env_unset", "umask", "run_tmpdir"}
	stage4ScopeKeys = []string{"focus"}
)

// stage4GuardRules are the ids of the built-in guard rules added in schema 4: jackstay 0.6.x
// refuses them in `guard.rules` as no built-in rule's id. A rule removed since (RemovedGuardRules)
// stays listed: a file below 4 that sets it is still one those releases refuse.
var stage4GuardRules = []string{"sleep-wait", "poll-loop", "test-runner", "git-worktree", "gh-watch"}

// Schema4Keys are the keys of config that need "jackstay_schema": 4, by their path: what a
// jackstay before 0.7.0 does not know. A value it does not know is named with its key
// (`test.scopes.NAME.kind: "setup"`, and `test.scopes.NAME.run: "{files}"`, a placeholder
// jackstay 0.6.x refuses as unknown).
func Schema4Keys(config Config) []string {
	var found []string
	if has(objectOf(config["lock"]), "scope") {
		found = append(found, "lock.scope")
	}
	rules := objectOf(objectOf(config["guard"])["rules"])
	for _, id := range sortedKeys(rules) {
		if slices.Contains(stage4GuardRules, id) {
			found = append(found, "guard.rules."+id)
		}
	}
	test := objectOf(config["test"])
	for _, kind := range []string{"scopes", "steps"} {
		runs := objectOf(test[kind])
		for _, name := range sortedKeys(runs) {
			run := objectOf(runs[name])
			keys := stage4RunKeys
			if kind == "scopes" {
				keys = append(slices.Clone(stage4RunKeys), stage4ScopeKeys...)
			}
			for _, key := range keys {
				if has(run, key) {
					found = append(found, fmt.Sprintf("test.%s.%s.%s", kind, name, key))
				}
			}
			if run["kind"] == StepKindSetup {
				found = append(found, fmt.Sprintf("test.%s.%s.kind: %q", kind, name, StepKindSetup))
			}
			if kind == "scopes" && slices.Contains(items(run["run"]), any("{files}")) {
				found = append(found, fmt.Sprintf("test.scopes.%s.run: %q", name, "{files}"))
			}
		}
	}
	return found
}

// Error says jackstay.json is there and cannot be used.
type Error struct{ Message string }

func (err *Error) Error() string { return err.Message }

// Config is a jackstay.json object: its sections by name.
type Config map[string]any

// Section is a section that is an object, or nil.
func (config Config) Section(name string) map[string]any {
	section, _ := config[name].(map[string]any)
	return section
}

// Find is the nearest jackstay.json at or above start: (its folder, its path), or ("", ""). Anything of
// that name stops the search, also a folder or a broken link: that project's file is there and
// cannot be read, so a project above must not stand in for it.
func Find(start string) (string, string) {
	folder, err := filepath.Abs(start)
	if err != nil {
		return "", ""
	}
	if real, err := filepath.EvalSymlinks(folder); err == nil {
		folder = real
	}
	for {
		candidate := filepath.Join(folder, Name)
		if _, err := os.Lstat(candidate); err == nil {
			return folder, candidate
		}
		parent := filepath.Dir(folder)
		if parent == folder {
			return "", ""
		}
		folder = parent
	}
}

// Parse reads jackstay.json's text strictly.
func Parse(data []byte) (Config, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	value, err := strictValue(decoder)
	if err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, errors.New("more than one JSON value")
	}
	top, ok := value.(map[string]any)
	if !ok {
		return nil, errors.New("not a JSON object")
	}
	return Config(top), nil
}

// strictValue reads one value, refusing a key written twice in an object.
func strictValue(decoder *json.Decoder) (any, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	switch typed := token.(type) {
	case json.Delim:
		switch typed {
		case '{':
			members := map[string]any{}
			for decoder.More() {
				keyToken, err := decoder.Token()
				if err != nil {
					return nil, err
				}
				key := keyToken.(string)
				if _, twice := members[key]; twice {
					return nil, fmt.Errorf("the key %q is written twice in one object", key)
				}
				value, err := strictValue(decoder)
				if err != nil {
					return nil, err
				}
				members[key] = value
			}
			_, err := decoder.Token()
			return members, err
		case '[':
			list := []any{}
			for decoder.More() {
				value, err := strictValue(decoder)
				if err != nil {
					return nil, err
				}
				list = append(list, value)
			}
			_, err := decoder.Token()
			return list, err
		}
	case json.Number:
		if _, err := typed.Float64(); err != nil {
			return nil, fmt.Errorf("%s is not a number jackstay.json takes", typed)
		}
		return typed, nil
	}
	return token, nil
}

// Load is (root, usable sections) of the project around start; ("", empty) without a jackstay.json.
// need names the sections the caller reads; nil means every one. The file's own keys are always needed.
// What it returns is the file with its `extends` applied (Resolve).
func Load(start string, need []string) (string, Config, error) {
	root, path := Find(start)
	if path == "" {
		return "", Config{}, nil
	}
	parsed, _, err := ReadResolved(path)
	if err != nil {
		return "", nil, &Error{path + ": " + err.Error()}
	}
	problems := SectionProblems(parsed)
	var found []string
	for _, section := range problems.order {
		if need == nil || section == "" || contains(need, section) {
			found = append(found, problems.found[section]...)
		}
	}
	if len(found) > 0 {
		return "", nil, &Error{path + ": " + strings.Join(found, "; ")}
	}
	usable := Config{}
	for key, value := range parsed {
		if len(problems.found[key]) == 0 {
			usable[key] = value
		}
	}
	return root, usable, nil
}

// Problems are what is wrong with a jackstay.json, by section ("" for the file's own keys).
type Problems struct {
	order []string
	found map[string][]string
}

// Of is the problems of one section.
func (problemSet Problems) Of(section string) []string { return problemSet.found[section] }

// Sections lists the sections with a problem, in the order found.
func (problemSet Problems) Sections() []string { return problemSet.order }

func (problemSet *Problems) add(section string, problems ...string) {
	if len(problems) == 0 {
		return
	}
	if _, ok := problemSet.found[section]; !ok {
		problemSet.order = append(problemSet.order, section)
	}
	problemSet.found[section] = append(problemSet.found[section], problems...)
}

func contains(list []string, wanted string) bool {
	for _, item := range list {
		if item == wanted {
			return true
		}
	}
	return false
}

// --- the table of keys ------------------------------------------------------------------------

type kind int

const (
	tStr  kind = iota // a non-empty string
	tText             // any string
	tBool
	tInt
	tNumber // above 0
	tRegex  // RE2
	tList
	tMap // any keys, values of one type
	tObject
)

type schemaType struct {
	class                        kind
	of                           *schemaType
	keys                         map[string]*schemaType
	minimum, maximum, defaultInt int64
}

func str() *schemaType     { return &schemaType{class: tStr} }
func text() *schemaType    { return &schemaType{class: tText} }
func boolean() *schemaType { return &schemaType{class: tBool} }
func integer() *schemaType { return &schemaType{class: tInt} }
func boundedInteger(minimum, maximum, defaultInt int64) *schemaType {
	return &schemaType{class: tInt, minimum: minimum, maximum: maximum, defaultInt: defaultInt}
}
func number() *schemaType              { return &schemaType{class: tNumber} }
func regex() *schemaType               { return &schemaType{class: tRegex} }
func list(of *schemaType) *schemaType  { return &schemaType{class: tList, of: of} }
func mapOf(of *schemaType) *schemaType { return &schemaType{class: tMap, of: of} }
func texts() *schemaType               { return list(str()) }
func object(fields ...any) *schemaType {
	result := &schemaType{class: tObject, keys: map[string]*schemaType{}}
	for index := 0; index < len(fields); index += 2 {
		result.keys[fields[index].(string)] = fields[index+1].(*schemaType)
	}
	return result
}

func (schema *schemaType) names() string {
	var out []string
	for key := range schema.keys {
		out = append(out, key)
	}
	sort.Strings(out)
	return strings.Join(out, ", ")
}

// removedKeys are keys jackstay once read and now refuses, each with what to do instead.
var removedKeys = map[string]string{
	"resume": "it went with `jst test --resume` in jackstay 0.6.0 (a gate runs every node each time); delete it",
}

var testRun = object(
	"run", texts(), "steps", texts(), "cwd", str(), "judge", str(), "evidence", regex(), "veto", regex(),
	"timeout", number(), "lock_wait", number(), "lock", boolean(), "env", mapOf(text()), "when", str(),
	"base", str(), "slow", object("class_seconds", number(), "case_seconds", number()), "durations", boolean(),
	"expect", texts(), "selector", str(),
	"report", str(), "reports", texts(), "empty_exit", integer(), "xcresult_bundles", texts(),
	"requires", list(object("run", texts(), "why", str(), "timeout", number())), "deps", texts(),
	"kind", str(), "cache", boolean(), "toolchain", list(texts()), "inputs", texts(), "exclude", texts(), "refs", texts(),
	"merge_bases", texts(), "env_unset", texts(), "umask", str(), "run_tmpdir", boolean(),
)

// testScope is a scope: a run, and the systems CI runs it on (`ci`) and it runs on (`systems`).
var testScope = func() *schemaType {
	scope := object("ci", texts(), "systems", texts(), "focus", texts())
	maps.Copy(scope.keys, testRun.keys)
	return scope
}()

var chatSection = object(
	"enabled", boolean(),
	"codex_bridge", object("enabled", boolean()),
	"claude_code", object("enabled", boolean()),
)

var testSection = object(
	"judge", str(), "timeout", number(), "expect", texts(),
	"selection", object("order", texts(), "rules", list(object("glob", str(), "set", str(), "scope", str()))),
	"leftovers", list(object("glob", str(), "fail", boolean())),
	"pre_pr", object("skip", texts()), "checks", mapOf(texts()),
	"scopes", mapOf(testScope), "steps", mapOf(testRun),
)

func boundedValue(values map[string]any, shape *schemaType, name string) int {
	field := shape.keys[name]
	if configured, present := values[name].(json.Number); present {
		if number, err := configured.Int64(); err == nil && number >= field.minimum && number <= field.maximum {
			return int(number)
		}
	}
	return int(field.defaultInt)
}

// TestRequiresTimeoutSeconds is the default timeout of a test scope's prerequisite command.
const TestRequiresTimeoutSeconds = 60

// The chat's limits.
const (
	ChatMaxMessageBytes        = 4096
	ChatMaxPending             = 128
	ChatMaxPendingPerSession   = 32
	ChatMaxSessions            = 32
	ChatRetentionHours         = 72
	ChatCodexPollIntervalMS    = 1000
	ChatCodexAckTimeoutSeconds = 30
)

// ChatPolicy is the chat's switches and limits.
type ChatPolicy struct {
	Enabled, CodexBridgeEnabled, ClaudeCodeEnabled                                 bool
	MaxMessageBytes, MaxPending, MaxPendingPerSession, MaxSessions, RetentionHours int
	CodexPollIntervalMS, CodexAckTimeoutSeconds                                    int
}

// ChatSettings is the chat's policy from a section already checked by Load: its switches, and the
// limits that are constants.
func ChatSettings(section map[string]any) ChatPolicy {
	return ChatPolicy{
		Enabled:                section["enabled"] == true,
		MaxMessageBytes:        ChatMaxMessageBytes,
		MaxPending:             ChatMaxPending,
		MaxPendingPerSession:   ChatMaxPendingPerSession,
		MaxSessions:            ChatMaxSessions,
		RetentionHours:         ChatRetentionHours,
		CodexBridgeEnabled:     objectOf(section["codex_bridge"])["enabled"] == true,
		ClaudeCodeEnabled:      objectOf(section["claude_code"])["enabled"] == true,
		CodexPollIntervalMS:    ChatCodexPollIntervalMS,
		CodexAckTimeoutSeconds: ChatCodexAckTimeoutSeconds,
	}
}

// Brief expiry, in hours: the default when `brief.max_age_hours` is not set, and its bounds.
const (
	BriefMaxAgeHours        = 168
	BriefMaxAgeHoursMinimum = 1
	BriefMaxAgeHoursMaximum = 720
)

// BriefMaxAge is how long a saved brief stays fresh by default: `brief.max_age_hours`, else
// BriefMaxAgeHours.
func BriefMaxAge(section map[string]any) time.Duration {
	return time.Duration(boundedValue(section, briefSection, "max_age_hours")) * time.Hour
}

var briefSection = object("max_age_hours", boundedInteger(BriefMaxAgeHoursMinimum, BriefMaxAgeHoursMaximum, BriefMaxAgeHours))

// StatusRepositories are the repositories `jst status` reads by default (`status.repos`), each
// relative to the folder of the jackstay.json it is in, or absolute.
func StatusRepositories(section map[string]any, folder string) []string {
	var found []string
	for _, raw := range items(section["repos"]) {
		path, _ := raw.(string)
		if path == "" {
			continue
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(folder, path)
		}
		found = append(found, path)
	}
	return found
}

// Table is the keys jackstay.json takes; a new key comes with the command that reads it, and projects use
// it after the switch to Go (docs/design/implementation.md, section 1).
var Table = object(
	"$schema", str(),
	"jackstay_schema", integer(),
	"project", str(),
	// The presets and files this one is laid over (Resolve).
	"extends", texts(),
	// The folder classes: what may be deleted, and what is kept in the trash (PathClasses).
	"paths", pathsSection,
	// Where `jst start` puts a worktree when not given `--path`, from the main checkout.
	"worktrees", object("dir", str()),
	"chat", chatSection,
	// The defaults of `jst brief`.
	"brief", briefSection,
	// The repositories `jst status` reads when none are named.
	"status", object("repos", texts()),
	// docs/design/land.md, section 1: how `jst land` lands a change; the meaning checks are landProblems'.
	"land", object("host", str(), "autonomy", str(), "method", str(), "checks", texts(), "human_paths", texts(),
		"changed_pass", boolean(), "alone", texts()),
	"guard", object(
		"regenerable", texts(),
		"deny", list(object("id", str(), "env", mapOf(regex()), "command", regex(), "unless", regex(), "why", str(), "instead", str())),
		// W-053, docs/design/discard-and-clean-gate.md section 9: a level per built-in rule.
		"rules", mapOf(object("level", str(), "paths", texts())),
		// Output shortening (experimental): a hint or a rewrite for a command likely to print much.
		"output", object("mode", str(), "limit_kb", integer()),
	),
	"lock", object("enabled", boolean(), "scope", str(), "also_hold", list(object("path", str(), "held_env", str()))),
	"receipts", object(
		"inputs", texts(), "extra_files", texts(), "exclude", texts(), "env", texts(), "refs", texts(), "merge_bases", texts(),
		"toolchain", list(texts()), "include_head", boolean(), "no_reuse_branches", texts(), "max_age_hours", number(),
		"commands", list(object("argv", texts(), "argv_prefix", texts(), "reuse", boolean(), "evidence", regex(), "veto", regex(),
			"refs", texts(), "merge_bases", texts(), "judge", str(), "report", str(), "reports", texts(), "empty_exit", integer(), "xcresult_bundles", texts())),
	),
	"baseline", object("kinds", list(object("name", str(), "pattern", regex(), "gate", boolean())),
		"merge_unit", str(), "branch", str(), "transcripts", texts()),
	"cards", object("dir", str(), "id", regex(), "unit", str(), "branch", str(), "since", str(), "first_new", str(),
		"exempt_branches", texts(), "snapshots", str(), "series", str(), "template", str(),
		"exclusive", boolean(), "binding_defaults", boolean()),
	"ids", mapOf(object("files", str(), "width", integer(), "also_in", texts())),
	"records", mapOf(object("dir", str(), "template", str(), "columns", texts(), "before", str())),
	"changes", object("dir", str(), "into", str(), "heading", str(), "template", str(), "newest", str(),
		"internal_into", str()),
	// docs/design/release.md, section 1; the full rules are internal/release's validator.
	"release", object("merge", str(), "branch", str(), "base", str(), "tag", str(), "first", str(),
		"files", list(object("path", str(), "match", regex())), "build", object("path", str(), "match", regex())),
	"procs", object("default_minutes", number(), "max_minutes", number()),
	"trash", object("keep_days", integer(), "keep", str()),
	// docs/design/review.md, section 1; the meaning is internal/review's validator.
	"review", object(
		"reviewers", mapOf(object("command", str(), "model", text(), "effort", text(), "timeout_minutes", integer(),
			"isolation", texts(), "mcp_servers", mapOf(object("command", str(), "args", texts())))),
		"use", texts(), "brief", text(), "template", text(), "cite", texts(), "severities", texts(), "blocking", texts(),
		"triage", boolean(), "repeat_rounds", integer(), "repeat_severities", texts(), "round_limit", integer(),
		"max_concurrent", integer(), "queue_minutes", integer(), "store", text(), "keep_days", integer(),
	),
	// docs/design/implementation.md, section 8.1: the account jackstay acts as on GitHub; the meaning checks are
	// githubProblems'.
	"github", object("account", str(), "remote", str(), "repository", str(),
		"wait", object("timeout_seconds", number(), "interval_seconds", number(), "log_lines", integer())),
	// docs/design/adopt.md section 3.1: what `jst adopt` keeps in the project's file.
	"adopt", object("pin", str(), "profile", str(), "profile_sha256", str(), "exceptions", mapOf(str())),
	// docs/design/observability.md, section 10: the journal's retention and how commands are kept.
	"telemetry", object("keep_days", integer(), "compress_after_days", integer(), "commands", str()),
	"test", testSection,
)

// fileKeys are the top-level keys about the file itself rather than a feature: SectionProblems
// judges them with the file, not as sections.
var fileKeys = map[string]bool{"$schema": true, "jackstay_schema": true, "project": true, "extends": true}

func isInt(value any) bool {
	parsed, ok := value.(json.Number)
	return ok && !strings.ContainsAny(parsed.String(), ".eE")
}

func numberOf(value any) (float64, bool) {
	parsed, ok := value.(json.Number)
	if !ok {
		return 0, false
	}
	float, err := parsed.Float64()
	return float, err == nil
}

func sortedKeys(members map[string]any) []string {
	var out []string
	for key := range members {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

func typeProblems(value any, wanted *schemaType, where string) []string {
	switch wanted.class {
	case tStr:
		if content, ok := value.(string); ok && strings.TrimSpace(content) != "" {
			return nil
		}
		return []string{fmt.Sprintf("`%s` must be a non-empty string", where)}
	case tText:
		if _, ok := value.(string); ok {
			return nil
		}
		return []string{fmt.Sprintf("`%s` must be a string", where)}
	case tBool:
		if _, ok := value.(bool); ok {
			return nil
		}
		return []string{fmt.Sprintf("`%s` must be true or false", where)}
	case tInt:
		if !isInt(value) {
			return []string{fmt.Sprintf("`%s` must be a whole number", where)}
		}
		if wanted.maximum > 0 {
			number, err := value.(json.Number).Int64()
			if err != nil || number < wanted.minimum || number > wanted.maximum {
				return []string{fmt.Sprintf("`%s` must be between %d and %d", where, wanted.minimum, wanted.maximum)}
			}
		}
		return nil
	case tNumber:
		if float, ok := numberOf(value); ok && float > 0 {
			return nil
		}
		return []string{fmt.Sprintf("`%s` must be a number above 0", where)}
	case tRegex:
		pattern, ok := value.(string)
		if !ok || pattern == "" {
			return []string{fmt.Sprintf("`%s` must be a regular expression (a non-empty string)", where)}
		}
		if _, err := regexp.Compile(pattern); err != nil {
			return []string{fmt.Sprintf("`%s` is not a regular expression (RE2): %v", where, err)}
		}
		return nil
	case tList:
		items, ok := value.([]any)
		if !ok {
			return []string{fmt.Sprintf("`%s` must be a list", where)}
		}
		var found []string
		for index, item := range items {
			found = append(found, typeProblems(item, wanted.of, fmt.Sprintf("%s[%d]", where, index))...)
		}
		return found
	case tMap:
		members, ok := value.(map[string]any)
		if !ok {
			return []string{fmt.Sprintf("`%s` must be an object", where)}
		}
		var found []string
		for _, key := range sortedKeys(members) {
			found = append(found, typeProblems(members[key], wanted.of, where+"."+key)...)
		}
		return found
	}
	members, ok := value.(map[string]any)
	if !ok {
		return []string{fmt.Sprintf("`%s` must be an object", where)}
	}
	var found []string
	for _, key := range sortedKeys(members) {
		here := key
		if where != "" {
			here = where + "." + key
		}
		sub, known := wanted.keys[key]
		if why, gone := removedKeys[key]; !known && gone {
			found = append(found, fmt.Sprintf("`%s` was removed: %s", here, why))
			continue
		}
		if !known {
			found = append(found, fmt.Sprintf("unknown key `%s` (the keys here are: %s)", here, wanted.names()))
			continue
		}
		found = append(found, typeProblems(members[key], sub, here)...)
	}
	return found
}

// TypeProblems are the keys and types of the given sections against the table, nothing more: no
// required key, no rule across keys. For a fragment that is merged into a whole file before the
// whole is judged (a profile's defaults, docs/design/adopt.md section 6).
func TypeProblems(fragment Config) []string {
	var found []string
	for _, key := range sortedKeys(fragment) {
		sub, known := Table.keys[key]
		if !known {
			found = append(found, fmt.Sprintf("unknown key `%s` (the keys here are: %s)", key, Table.names()))
			continue
		}
		found = append(found, typeProblems(fragment[key], sub, key)...)
	}
	return found
}

// SectionProblems is what is wrong with a jackstay.json, section by section: each judged on its own,
// so that a broken section takes nothing away from a command that does not read it.
func SectionProblems(config Config) Problems {
	problems := Problems{found: map[string][]string{}}
	var top []string
	schema, hasSchema := config["jackstay_schema"]
	schemaNumber, _ := numberOf(schema)
	isOne := isInt(schema) && schemaNumber == 1 || schema == true // true counts as 1
	switch {
	case !hasSchema:
		top = append(top, fmt.Sprintf("`\"jackstay_schema\": %d` is missing (it says which jackstay the file was written for)", Schema))
	case isInt(schema) && (schemaNumber < 1 || schemaNumber > Schema):
		advice := "bring the file up to date"
		if schemaNumber > Schema {
			advice = "upgrade jackstay"
		}
		top = append(top, fmt.Sprintf("`jackstay_schema` is %v and this jackstay (%s) reads 1 to %d: %s", schema, version.Version, Schema, advice))
	default:
		if isOne {
			var newer []string
			for _, key := range Stage1Sections {
				if _, ok := config[key]; ok {
					newer = append(newer, key)
				}
			}
			if len(newer) > 0 {
				top = append(top, fmt.Sprintf("`%s` need `\"jackstay_schema\": 2`", strings.Join(newer, "`, `")))
			}
		}
		if isInt(schema) && schemaNumber < 3 || isOne {
			if newer := Schema3Keys(config); len(newer) > 0 {
				top = append(top, fmt.Sprintf("`%s` need `\"jackstay_schema\": 3` (jackstay %s or later; older ones refuse the file)",
					strings.Join(newer, "`, `"), Schema3Release))
			}
		}
		if isInt(schema) && schemaNumber < 4 || isOne {
			if newer := Schema4Keys(config); len(newer) > 0 {
				top = append(top, fmt.Sprintf("`%s` need `\"jackstay_schema\": 4` (jackstay %s or later; older ones refuse the file)",
					strings.Join(newer, "`, `"), Schema4Release))
			}
		}
		if isInt(schema) && schemaNumber < 5 || isOne {
			if newer := Schema5Keys(config); len(newer) > 0 {
				top = append(top, fmt.Sprintf("`%s` need `\"jackstay_schema\": 5` (jackstay %s or later; older ones refuse the file)",
					strings.Join(newer, "`, `"), Schema5Release))
			}
		}
		if isInt(schema) && schemaNumber < 6 || isOne {
			if newer := Schema6Keys(config); len(newer) > 0 {
				top = append(top, fmt.Sprintf("`%s` need `\"jackstay_schema\": 6` (jackstay %s or later; older ones refuse the file)",
					strings.Join(newer, "`, `"), Schema6Release))
			}
		}
	}
	for _, key := range sortedKeys(config) {
		sub, known := Table.keys[key]
		switch {
		case !known:
			top = append(top, fmt.Sprintf("unknown key `%s` (the keys here are: %s)", key, Table.names()))
		case fileKeys[key]:
			top = append(top, typeProblems(config[key], sub, key)...)
		}
	}
	if len(top) == 0 {
		for index, raw := range items(config["extends"]) {
			entry, _ := raw.(string)
			if problem := extendsProblem(entry); problem != "" {
				top = append(top, fmt.Sprintf("`extends[%d]` (%q): %s", index, entry, problem))
			}
		}
	}
	problems.add("", top...)
	for _, topProblem := range top {
		if strings.Contains(topProblem, "jackstay_schema") {
			return problems // a file for another jackstay is not read further
		}
	}
	for _, key := range sortedKeys(config) {
		if sub, known := Table.keys[key]; known && !fileKeys[key] {
			problems.add(key, typeProblems(config[key], sub, key)...)
		}
	}
	for _, section := range []string{"receipts", "lock", "guard", "baseline", "adopt", "test", "github", "telemetry", "land", "chat", "trash",
		"paths", "worktrees"} {
		if _, ok := config[section]; ok && len(problems.found[section]) == 0 {
			problems.add(section, sectionCheck(section, config)...)
		}
	}
	// A section that names path sets reads them from `paths`: when `paths` cannot be used, a partial
	// load leaves that section out too, rather than read its sets as empty.
	if len(problems.found["paths"]) > 0 {
		for _, section := range setConsumers(config) {
			if len(problems.found[section]) == 0 {
				problems.add(section, fmt.Sprintf("`%s` names path sets, and `paths` cannot be used (%s)", section,
					strings.Join(problems.found["paths"], "; ")))
			}
		}
	}
	var typed []string
	for _, key := range Stage1Sections {
		if _, ok := config[key]; ok && len(problems.found[key]) == 0 {
			typed = append(typed, key)
		}
	}
	if len(typed) > 0 {
		reduced := Config{}
		for _, key := range typed {
			reduced[key] = config[key]
		}
		for _, problem := range stage1Problems(reduced) {
			if contains(typed, problem.section) {
				problems.add(problem.section, problem.text)
				continue
			}
			for _, typedSection := range typed {
				problems.add(typedSection, problem.text)
			}
		}
	}
	return problems
}

func objectOf(value any) map[string]any {
	members, _ := value.(map[string]any)
	if members == nil {
		return map[string]any{}
	}
	return members
}

func items(value any) []any { elements, _ := value.([]any); return elements }

func stringAt(members map[string]any, key string) string {
	content, _ := members[key].(string)
	return content
}

func has(members map[string]any, key string) bool { _, ok := members[key]; return ok }

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func sectionCheck(section string, config Config) []string {
	var found []string
	switch section {
	case "receipts":
		receipts := objectOf(config["receipts"])
		reuse := false
		for index, rawEntry := range items(receipts["commands"]) {
			entry := objectOf(rawEntry)
			here := fmt.Sprintf("receipts.commands[%d]", index)
			kind := stringAt(entry, "judge")
			structured := kind == "go-json" || testreport.FileJudge(kind)
			if kind != "" && !structured {
				found = append(found, fmt.Sprintf("`%s.judge` must be go-json, junit, jest-json, trx or xcresult-json", here))
			}
			found = append(found, TestAdapterProblems(here, kind, entry)...)
			if has(entry, "argv") == has(entry, "argv_prefix") {
				found = append(found, fmt.Sprintf("`%s` must have exactly one of `argv` and `argv_prefix`", here))
			}
			if len(items(entry["argv"])) == 0 && len(items(entry["argv_prefix"])) == 0 {
				found = append(found, fmt.Sprintf("`%s` names no command (an empty list)", here))
			}
			if entry["reuse"] == true {
				reuse = true
				if !has(entry, "argv") {
					found = append(found, fmt.Sprintf("`%s` has `\"reuse\": true` and so must name the command by `argv`, all its words", here))
				}
				if !has(entry, "evidence") && !structured {
					found = append(found, fmt.Sprintf("`%s` has `\"reuse\": true` and no `evidence` pattern: nothing would show that tests ran", here))
				}
			}
			if has(entry, "evidence") {
				if compiled, err := regexp.Compile(stringAt(entry, "evidence")); err == nil && compiled.NumSubexp() < 1 {
					found = append(found, fmt.Sprintf("`%s.evidence` has no group: the pattern must capture the number of tests", here))
				}
			}
		}
		if reuse && !has(receipts, "toolchain") {
			found = append(found, "`receipts.toolchain` must be written out when a command has `\"reuse\": true`: the commands whose output names the toolchain (`[[\"go\", \"version\"]]`), part of the receipt's key, or [] for none")
		}
		if reuse && !has(receipts, "env") {
			found = append(found, "`receipts.env` must be written out (it may be empty) when a command has `\"reuse\": true`")
		}
	case "lock":
		if scope, present := objectOf(config["lock"])["scope"].(string); present && scope != "machine" && scope != "repository" {
			found = append(found, fmt.Sprintf("`lock.scope` must be \"machine\" or \"repository\": %q", scope))
		}
		for index, rawEntry := range items(objectOf(config["lock"])["also_hold"]) {
			entry := objectOf(rawEntry)
			here := fmt.Sprintf("lock.also_hold[%d]", index)
			for _, key := range []string{"path", "held_env"} {
				if !has(entry, key) {
					found = append(found, fmt.Sprintf("`%s.%s` is missing", here, key))
				}
			}
			if has(entry, "path") && !filepath.IsAbs(homedir.Expand(stringAt(entry, "path"))) {
				found = append(found, fmt.Sprintf("`%s.path` must be absolute (or begin `~/`)", here))
			}
			if has(entry, "held_env") && !envName.MatchString(stringAt(entry, "held_env")) {
				found = append(found, fmt.Sprintf("`%s.held_env` must be the name of an environment variable", here))
			}
		}
	case "guard":
		found = append(found, guardRulesProblems(config)...)
		found = append(found, outputProblems(objectOf(config["guard"]))...)
		if schema, _ := numberOf(config["jackstay_schema"]); schema >= 5 && has(objectOf(config["guard"]), "regenerable") {
			found = append(found, "`guard.regenerable` is not read in schema 5: give each name `\"disposable\"` in `paths.classes`")
		}
		for index, rawEntry := range items(objectOf(config["guard"])["regenerable"]) {
			content, _ := rawEntry.(string)
			switch strings.TrimSpace(content) {
			case "*", "**", ".", "/", "..", "*/*", "**/*":
				found = append(found, fmt.Sprintf("`guard.regenerable[%d]` (%q) would make everything deletable", index, content))
			}
		}
	case "baseline":
		baseline := objectOf(config["baseline"])
		seen := map[string]bool{}
		for _, kindEntry := range items(baseline["kinds"]) {
			name := stringAt(objectOf(kindEntry), "name")
			if seen[name] {
				found = append(found, "`baseline.kinds` has two kinds of one name")
				break
			}
			seen[name] = true
		}
		if unit, ok := baseline["merge_unit"]; ok && unit != "pr" && unit != "commit" {
			found = append(found, "`baseline.merge_unit` must be \"pr\" or \"commit\"")
		}
	case "adopt":
		adopt := objectOf(config["adopt"])
		if raw, present := adopt["profile_sha256"].(string); present {
			decoded, err := hex.DecodeString(raw)
			if err != nil || len(decoded) != 32 {
				found = append(found, "`adopt.profile_sha256` must be 64 hex digits")
			}
			if !has(adopt, "profile") {
				found = append(found, "`adopt.profile_sha256` requires `adopt.profile`")
			}
		}
	case "chat":
		chat := objectOf(config["chat"])
		if objectOf(chat["codex_bridge"])["enabled"] == true && chat["enabled"] != true {
			found = append(found, "`chat.codex_bridge.enabled` requires `chat.enabled`")
		}
		if objectOf(chat["claude_code"])["enabled"] == true && chat["enabled"] != true {
			found = append(found, "`chat.claude_code.enabled` requires `chat.enabled`")
		}
	case "land":
		found = landProblems(objectOf(config["land"]), NamesPathSets(config))
		if NamesPathSets(config) {
			found = append(found, setNamesProblems("land.human_paths", items(objectOf(config["land"])["human_paths"]), objectOf(config["paths"]))...)
		}
		found = append(found, setNamesProblems("land.alone", items(objectOf(config["land"])["alone"]), objectOf(config["paths"]))...)
	case "paths":
		classes := objectOf(objectOf(config["paths"])["classes"])
		for _, entry := range sortedKeys(classes) {
			class, _ := classes[entry].(string)
			if problem := PathClassProblem(entry, class); problem != "" {
				found = append(found, fmt.Sprintf("`paths.classes` entry %q (%q): %s", entry, class, problem))
			}
		}
		found = append(found, nestedClassProblems(classes)...)
		found = append(found, pathSetsProblems(objectOf(config["paths"]))...)
	case "worktrees":
		if folder, ok := objectOf(config["worktrees"])["dir"].(string); ok {
			if filepath.IsAbs(folder) || strings.HasPrefix(folder, "~") || filepath.Clean(folder) == "." {
				found = append(found, fmt.Sprintf("`worktrees.dir` must be a folder relative to the main checkout, other than the checkout itself: %q", folder))
			}
		}
	case "trash":
		if keep, ok := objectOf(config["trash"])["keep"].(string); ok && keep != "on" && keep != "off" {
			found = append(found, fmt.Sprintf("`trash.keep` must be \"on\" or \"off\": %q", keep))
		}
	case "github":
		found = githubProblems(objectOf(config["github"]))
	case "telemetry":
		found = telemetryProblems(objectOf(config["telemetry"]))
	case "test":
		found = testGraphProblems(config)
		found = append(found, selectionSetProblems(config)...)
		found = append(found, checkSetProblems(config)...)
	}
	return found
}

// testGraphProblems are the test section's rules that read other keys of the file: in schema 3 a
// scope with no `run` carries no `requires` (docs/design/land.md section 7.1).
func testGraphProblems(config Config) []string {
	var found []string
	test := objectOf(config["test"])
	if schema, _ := numberOf(config["jackstay_schema"]); schema < 3 {
		return found
	}
	for _, kind := range []string{"scopes", "steps"} {
		entries := objectOf(test[kind])
		for _, name := range sortedKeys(entries) {
			entry := objectOf(entries[name])
			if !has(entry, "run") && has(entry, "requires") {
				found = append(found, fmt.Sprintf("`test.%s.%s.requires`: a scope with no `run` runs nothing and checks nothing in schema 3; "+
					"move the check to the dep that needs it", kind, name))
			}
			found = append(found, stepKindProblems(test, kind, name, entry)...)
		}
	}
	return found
}

// The step kinds (docs/design/land.md section 7.1): a `test` scope must count tests to pass; a
// `check` scope (a linter, an audit, a build) passes on exit 0; a `setup` scope (an install, a
// restore) passes on exit 0 too, never enters the test cache nor its dependants' keys, and runs
// only when a dependant does.
const (
	StepKindTest  = "test"
	StepKindCheck = "check"
	StepKindSetup = "setup"
)

// ExitKind says whether a step of this kind is judged by its exit status alone.
func ExitKind(kind string) bool { return kind == StepKindCheck || kind == StepKindSetup }

// cacheKeys are a step's keys that shape its test cache key, which a setup step does not have.
var cacheKeys = []string{"cache", "inputs", "exclude", "refs", "merge_bases", "toolchain"}

func stepKindProblems(test map[string]any, kind, name string, entry map[string]any) []string {
	value, present := entry["kind"]
	if !present {
		return nil
	}
	given, _ := value.(string)
	switch {
	case given != StepKindTest && given != StepKindCheck && given != StepKindSetup:
		return []string{fmt.Sprintf("`test.%s.%s.kind` must be \"test\", \"check\" or \"setup\": %q", kind, name, given)}
	case !has(entry, "run"):
		return []string{fmt.Sprintf("`test.%s.%s.kind` is for a scope with `run`; a composite passes by its deps", kind, name)}
	case ExitKind(given) && has(entry, "judge") && entry["judge"] != "exit":
		return []string{fmt.Sprintf("`test.%s.%s.kind` is %q, which is judged by its exit status: "+
			"its judge can only be `exit` (or none)", kind, name, given)}
	case given == StepKindTest && effectiveJudge(test, entry) == "exit":
		return []string{fmt.Sprintf("`test.%s.%s.kind` is \"test\", which must count tests to pass, and its judge is `exit`, "+
			"which counts none: give it a judge that counts, or make it \"check\"", kind, name)}
	case given == StepKindSetup:
		var found []string
		for _, key := range cacheKeys {
			if has(entry, key) {
				found = append(found, fmt.Sprintf("`test.%s.%s.%s`: a setup step never enters the test cache, so it has no use for `%s`",
					kind, name, key, key))
			}
		}
		return found
	}
	return nil
}

// effectiveJudge is a run's judge: its own, else `test.judge`, else `exit`.
func effectiveJudge(test, entry map[string]any) string {
	if judge, ok := entry["judge"].(string); ok && judge != "" {
		return judge
	}
	if judge, ok := test["judge"].(string); ok && judge != "" {
		return judge
	}
	return "exit"
}

// TestAdapterProblems checks the settings shared by scope and direct structured judges.
func TestAdapterProblems(where string, kind string, entry map[string]any) []string {
	var problems []string
	if kind == "xcresult-json" {
		names := items(entry["reports"])
		if len(names) != 2 || names[0] != "summary.json" || names[1] != "tests.json" || has(entry, "report") {
			problems = append(problems, fmt.Sprintf("`%s.reports` must be [summary.json, tests.json] for xcresult-json", where))
		}
		bundles := items(entry["xcresult_bundles"])
		valid := len(bundles) > 0 && len(bundles) <= testreport.MaxReports
		seen := make(map[string]bool)
		for _, value := range bundles {
			name, ok := value.(string)
			valid = valid && ok && name != "" && len(name) <= 512 && strings.TrimSpace(name) == name &&
				strings.IndexFunc(name, unicode.IsControl) < 0 && !seen[name]
			seen[name] = true
		}
		if !valid {
			problems = append(problems, fmt.Sprintf("`%s.xcresult_bundles` must name distinct expected unit test bundles", where))
		}
		if has(entry, "empty_exit") {
			problems = append(problems, fmt.Sprintf("`%s.empty_exit` is for junit", where))
		}
	} else if testreport.FileJudge(kind) {
		if has(entry, "reports") {
			var names []string
			for _, name := range items(entry["reports"]) {
				text, _ := name.(string)
				names = append(names, text)
			}
			if kind != "junit" || has(entry, "report") || !testreport.ValidReportNames(names) {
				problems = append(problems, fmt.Sprintf("`%s.reports` must replace `report` for junit and contain 1–%d distinct portable file names", where, testreport.MaxReports))
			}
		} else if !testreport.ValidReportName(stringAt(entry, "report")) {
			problems = append(problems, fmt.Sprintf("`%s.report` must be a single portable file name for the %s judge", where, kind))
		}
		if value, present := entry["empty_exit"]; present {
			number, ok := numberOf(value)
			if kind != "junit" || !ok || number < 1 || number > 125 {
				problems = append(problems, fmt.Sprintf("`%s.empty_exit` must be an exit status from 1 to 125", where))
			}
		}
	} else if has(entry, "report") || has(entry, "reports") || has(entry, "empty_exit") {
		problems = append(problems, fmt.Sprintf("`%s` report settings require a file-based judge", where))
	}
	if kind != "xcresult-json" && has(entry, "xcresult_bundles") {
		problems = append(problems, fmt.Sprintf("`%s.xcresult_bundles` is for xcresult-json", where))
	}
	if (kind == "go-json" || testreport.FileJudge(kind)) && has(entry, "evidence") {
		problems = append(problems, fmt.Sprintf("`%s.evidence` cannot be combined with a structured judge", where))
	}
	return problems
}

// telemetryProblems are the bounds of the `telemetry` section (docs/design/observability.md, section 10).
func telemetryProblems(section map[string]any) []string {
	var found []string
	days := map[string]float64{"keep_days": 180, "compress_after_days": 14}
	for _, key := range []string{"keep_days", "compress_after_days"} {
		if value, ok := numberOf(section[key]); ok {
			if value < 1 || value > 3650 {
				found = append(found, fmt.Sprintf("`telemetry.%s` must be from 1 to 3650", key))
			}
			days[key] = value
		}
	}
	if days["keep_days"] < days["compress_after_days"] {
		found = append(found, "`telemetry.keep_days` must not be less than `telemetry.compress_after_days`")
	}
	if mode, ok := section["commands"].(string); ok && mode != "masked" && mode != "skeleton" {
		found = append(found, "`telemetry.commands` must be \"masked\" or \"skeleton\"")
	}
	return found
}

type sectionProblem struct{ section, text string }

var (
	seriesName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*$`)
	dateRE     = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)
	inlineFlag = regexp.MustCompile(`\(\?[aiLmsux]`)
	endsNumber = regexp.MustCompile(`[0-9]+$`)
)

// insideRepo: a path written from the repository's root that stays inside it.
// cardsIDReadsSeries says the card ID pattern id reads the IDs series hands out (`NAME-` and the
// number padded to width), tried at numbers of one to seven digits; an unusable pattern is
// reported elsewhere and counts as reading them.
func cardsIDReadsSeries(id, name string, width any) bool {
	compiled, err := regexp.Compile(`^(?:` + id + `)$`)
	if id == "" || err != nil {
		return true
	}
	digits := 1
	if value, ok := numberOf(width); ok && value >= 1 && value <= 9 {
		digits = int(value)
	}
	for number := 1; number <= 1_000_000; number *= 10 {
		if compiled.MatchString(fmt.Sprintf("%s-%0*d", name, digits, number)) {
			return true
		}
	}
	return false
}

func insideRepo(repoPath string) bool {
	if filepath.IsAbs(repoPath) || strings.Trim(repoPath, "/ ") == "" {
		return false
	}
	for _, part := range strings.Split(strings.ReplaceAll(repoPath, "\\", "/"), "/") {
		if part == ".." {
			return false
		}
	}
	return true
}

func stage1Problems(config Config) []sectionProblem {
	var found []sectionProblem
	add := func(section, format string, args ...any) {
		found = append(found, sectionProblem{section, fmt.Sprintf(format, args...)})
	}
	if raw, ok := config["cards"]; ok {
		cards := objectOf(raw)
		for _, key := range []string{"dir", "id", "unit", "since"} {
			if !has(cards, key) {
				add("cards", "`cards.%s` is missing", key)
			}
		}
		if unit, ok := cards["unit"]; ok && unit != "pr" && unit != "commit" {
			add("cards", "`cards.unit` must be \"pr\" or \"commit\"")
		}
		if since, ok := cards["since"].(string); ok {
			if _, err := time.Parse("2006-01-02", since); err != nil || !dateRE.MatchString(since) {
				add("cards", "`cards.since` must be a date, YYYY-MM-DD: %q", since)
			}
		}
		if id := stringAt(cards, "id"); id != "" {
			if inlineFlag.MatchString(id) {
				add("cards", "`cards.id` is used inside larger patterns: write it without inline flags such as (?i)")
				return found
			}
			if compiled, err := regexp.Compile(`^(?:` + id + `)$`); err == nil {
				if compiled.MatchString("") {
					add("cards", "`cards.id` must match a nonempty ID")
				}
				if first := stringAt(cards, "first_new"); first != "" && !compiled.MatchString(first) {
					add("cards", "`cards.first_new` (%q) does not match `cards.id`", first)
				}
			}
		}
		if first, ok := cards["first_new"].(string); ok && !endsNumber.MatchString(first) {
			add("cards", "`cards.first_new` must end in its number")
		}
		for _, key := range []string{"dir", "snapshots"} {
			if repoPath, ok := cards[key].(string); ok && !insideRepo(repoPath) {
				add("cards", "`cards.%s` must be a folder inside the repository, written from its root", key)
			}
		}
		if template, ok := cards["template"].(string); ok && !insideRepo(template) {
			add("cards", "`cards.template` must be a file inside the repository, written from its root: %q", template)
		}
		if name, ok := cards["series"].(string); ok {
			entry, known := objectOf(config["ids"])[name].(map[string]any)
			files, _ := entry["files"].(string)
			want := strings.Trim(stringAt(cards, "dir"), "/") + "/" + name + "-{n}-*.md"
			switch {
			case !known:
				add("cards", "`cards.series` (%q) has no `ids.%s` entry: a card made from a review takes its number from the counter", name, name)
			case has(cards, "dir") && files != want:
				add("cards", "`ids.%s.files` must be `%s`, the cards `jst cards new` writes, so the counter counts them (it is %s)", name, want, files)
			}
			if known && !cardsIDReadsSeries(stringAt(cards, "id"), name, entry["width"]) {
				add("cards", "`cards.id` does not read the IDs of `ids.%s` (%s-NUMBER): a card made from a review would have no card ID", name, name)
			}
		}
	}
	ids := objectOf(config["ids"])
	for _, series := range sortedKeys(ids) {
		entry := objectOf(ids[series])
		here := "ids." + series
		if !seriesName.MatchString(series) {
			add("ids", "`%s`: a series is named by letters and digits, starting with a letter", here)
		}
		files, hasFiles := entry["files"].(string)
		dir := filepath.Dir(files)
		switch {
		case !hasFiles:
			add("ids", "`%s.files` is missing", here)
		case strings.Count(files, "{n}") != 1:
			add("ids", "`%s.files` must hold `{n}` exactly once (where the number is)", here)
		case !insideRepo(files) || strings.Contains(dir, "{n}"):
			add("ids", "`%s.files` must be a path inside the repository with `{n}` in the file's name", here)
		case strings.ContainsAny(dir, "*?["):
			add("ids", "`%s.files` names one folder: a pattern is allowed in the file's name only", here)
		}
		if width, ok := numberOf(entry["width"]); has(entry, "width") && (!ok || width < 1 || width > 9) {
			add("ids", "`%s.width` must be 1 to 9", here)
		}
		for _, alsoIn := range items(entry["also_in"]) {
			if alsoPath, _ := alsoIn.(string); !insideRepo(alsoPath) {
				add("ids", "`%s.also_in` must be a path inside the repository, written from its root: %q", here, alsoPath)
			}
		}
	}
	records := objectOf(config["records"])
	for _, series := range sortedKeys(records) {
		entry := objectOf(records[series])
		here := "records." + series
		if !has(ids, series) {
			add("records", "`%s` has no `ids.%s` entry: a record takes its number from the counter", here, series)
		}
		for _, key := range []string{"dir", "template"} {
			if !has(entry, key) {
				add("records", "`%s.%s` is missing", here, key)
			}
		}
		if files, ok := objectOf(ids[series])["files"].(string); ok && has(entry, "dir") {
			want := strings.Trim(stringAt(entry, "dir"), "/") + "/" + series + "-{n}-*.md"
			if files != want {
				add("ids", "`ids.%s.files` must be `%s`, the name `jst new` writes (it is %s)", series, want, files)
			}
		}
		for _, key := range []string{"dir", "template", "before"} {
			if repoPath, ok := entry[key].(string); ok && !insideRepo(repoPath) {
				add("records", "`%s.%s` must be a path inside the repository, written from its root: %q", here, key, repoPath)
			}
		}
	}
	if raw, ok := config["changes"]; ok {
		changes := objectOf(raw)
		for _, key := range []string{"dir", "into", "heading"} {
			if !has(changes, key) {
				add("changes", "`changes.%s` is missing", key)
			}
		}
		if heading, ok := changes["heading"].(string); ok && !strings.Contains(heading, "{version}") {
			add("changes", "`changes.heading` must hold `{version}`")
		}
		if newest, ok := changes["newest"]; ok && newest != "first" && newest != "last" {
			add("changes", "`changes.newest` must be \"first\" or \"last\"")
		}
		for _, key := range []string{"dir", "into", "template"} {
			if repoPath, ok := changes[key].(string); ok && !insideRepo(repoPath) {
				add("changes", "`changes.%s` must be a path inside the repository, written from its root: %q", key, repoPath)
			}
		}
	}
	procs := objectOf(config["procs"])
	defaultMinutes, okDefault := numberOf(procs["default_minutes"])
	maxMinutes, okMax := numberOf(procs["max_minutes"])
	if okDefault && okMax && defaultMinutes > maxMinutes {
		add("procs", "`procs.default_minutes` is above `procs.max_minutes`")
	}
	return found
}

// ProjectName is the project's name: jackstay.json's `project`, else the main checkout's folder name (a
// worktree's .git file names it), else the folder's own name.
func ProjectName(root string, config Config, start string) string {
	if marked := CopyProject(root, start); marked != "" {
		return marked
	}
	if name, ok := config["project"].(string); ok && strings.TrimSpace(name) != "" {
		return strings.TrimSpace(name)
	}
	folder := root
	if folder == "" {
		folder = start
	}
	if data, err := os.ReadFile(filepath.Join(folder, ".git")); err == nil {
		words := strings.TrimSpace(string(data))
		if gitdir, ok := strings.CutPrefix(words, "gitdir:"); ok {
			if main, _, found := strings.Cut(strings.TrimSpace(gitdir), "/.git/worktrees/"); found {
				if base := filepath.Base(main); base != "" && base != "/" {
					return base
				}
				return "unknown"
			}
		}
	}
	real := folder
	if absolute, err := filepath.Abs(folder); err == nil {
		real = absolute // a relative "." names the folder it is
	}
	if resolved, err := filepath.EvalSymlinks(real); err == nil {
		real = resolved
	}
	if base := filepath.Base(real); base != "" && base != "/" && base != "." {
		return base
	}
	return "unknown"
}

// GuardRule is what a project may set of one of the guard's built-in rules (W-053, W-055).
type GuardRule struct {
	// Configurable is false for the rows that say a command cannot be judged.
	Configurable bool
	// Paths says the rule takes path exceptions (the deleting rules).
	Paths bool
	// Default is the level when the project does not set one.
	Default string
	// WarnOnly says the rule never refuses: its level is `warn` or `off`.
	WarnOnly bool
}

// Guard levels.
const (
	LevelRefuse = "refuse"
	LevelWarn   = "warn"
	LevelOff    = "off"
)

// GuardRules are the guard's built-in rows by id; the guard's own test pins this list to its table.
var GuardRules = func() map[string]GuardRule {
	rules := map[string]GuardRule{}
	for _, id := range []string{"git-reset-hard", "git-checkout-path", "git-checkout-force", "git-switch-discard",
		"git-restore-worktree", "git-clean-force", "git-rm-force", "git-push-force", "git-push-prune",
		"git-push-delete-protected", "git-branch-force-delete", "git-branch-reset", "git-stash-clear",
		"git-worktree-force", "git-update-ref-delete", "git-update-ref-move", "git-filter-branch", "git-filter-repo",
		"git-read-tree-reset", "git-checkout-index-force", "cards-push", "gh-pr-merge", "glab-mr-merge"} {
		rules[id] = GuardRule{Configurable: true, Default: LevelRefuse}
	}
	for _, id := range []string{"rm-recursive", "find-delete"} {
		rules[id] = GuardRule{Configurable: true, Paths: true, Default: LevelRefuse}
	}
	for _, id := range []string{"zsh-glob", "git-stash-drop", "sleep-wait", "poll-loop", "test-runner", "gh-watch"} {
		rules[id] = GuardRule{Configurable: true, Default: LevelWarn}
	}
	rules[LargeOutputRule] = GuardRule{Configurable: true, Default: LevelWarn, WarnOnly: true}
	for _, id := range []string{"git-config-alias", "git-config-worktree", "env-split-string", "card-push-unreadable-config"} {
		rules[id] = GuardRule{Default: LevelRefuse}
	}
	return rules
}()

// PatternProblem says why a path exception cannot be used, or "": its fixed folder (the part
// before the first wildcard) must name a folder below the project's top, or below `~/`.
func PatternProblem(pattern string) string {
	text := strings.TrimSpace(pattern)
	if text == "" {
		return "is empty"
	}
	anchored := strings.HasPrefix(text, "~/")
	rest := strings.TrimPrefix(text, "~/")
	if !anchored && strings.HasPrefix(text, "/") {
		return "is absolute: write it from the project's top, or beginning `~/`"
	}
	var fixed []string
	for _, part := range strings.Split(rest, "/") {
		if strings.ContainsAny(part, "*?[") {
			break
		}
		fixed = append(fixed, part)
	}
	for _, part := range fixed {
		if part == "" || part == "." || part == ".." {
			return "has an empty, `.` or `..` part before its first wildcard"
		}
	}
	switch {
	case len(fixed) == 0 && anchored:
		return "names no folder below `~/`: it would exempt everything in the home folder"
	case len(fixed) == 0:
		return "names no folder below the project's top: it would exempt everything in it"
	case !anchored && fixed[0] == ".git":
		return "is inside `.git`"
	}
	return ""
}

func guardRulesProblems(config Config) []string {
	var found []string
	schema, _ := numberOf(config["jackstay_schema"])
	rules := objectOf(objectOf(config["guard"])["rules"])
	for _, id := range sortedKeys(rules) {
		here := "guard.rules." + id
		rule, known := GuardRules[id]
		switch {
		case slices.Contains(RemovedGuardRules, id):
			if schema >= 6 {
				found = append(found, fmt.Sprintf("`%s`: the rule was removed in jackstay %s: delete the entry", here, Schema6Release))
			}
			continue
		case !known:
			found = append(found, fmt.Sprintf("`%s`: no built-in rule has this id", here))
			continue
		case !rule.Configurable:
			found = append(found, fmt.Sprintf("`%s`: this rule says a command cannot be judged, so its level is not set", here))
			continue
		}
		entry := objectOf(rules[id])
		if level, ok := entry["level"]; ok && level != LevelRefuse && level != LevelWarn && level != LevelOff {
			found = append(found, fmt.Sprintf("`%s.level` must be \"refuse\", \"warn\" or \"off\"", here))
		} else if ok && level == LevelRefuse && rule.WarnOnly {
			found = append(found, fmt.Sprintf("`%s.level` must be \"warn\" or \"off\": this rule never refuses", here))
		}
		if _, ok := entry["paths"]; ok && !rule.Paths {
			found = append(found, fmt.Sprintf("`%s.paths`: only rm-recursive and find-delete take path exceptions", here))
		}
		if NamesPathSets(config) {
			found = append(found, guardSetProblems(here, items(entry["paths"]), objectOf(config["paths"]))...)
			continue
		}
		for index, raw := range items(entry["paths"]) {
			text, _ := raw.(string)
			if problem := PatternProblem(text); problem != "" {
				found = append(found, fmt.Sprintf("`%s.paths[%d]` (%q) %s", here, index, text, problem))
			}
		}
	}
	return found
}

// StateProject is the project whose folder of the jackstay home keeps the output of a command run
// at start: ProjectName, or "" outside any project (no jackstay.json, so root is "", nor a clean
// copy of a project's), whose output goes under what every project shares.
func StateProject(root string, config Config, start string) string {
	if root == "" && CopyProject(root, start) == "" {
		return ""
	}
	return ProjectName(root, config, start)
}

// CopyMarker is the file in a clean copy's git folder that names the project it is a copy of
// (W-052, docs/design/discard-and-clean-gate.md section 3): every jackstay command run inside the copy
// takes that name, as in the checkout it was made from.
const CopyMarker = "jackstay-project"

// CopyProject is the name a clean copy's marker gives, or "" when the folder is not one.
func CopyProject(root, start string) string {
	folder := root
	if folder == "" {
		folder = start
	}
	if folder == "" {
		return ""
	}
	if absolute, err := filepath.Abs(folder); err == nil {
		folder = absolute
	}
	for {
		gitFolder := filepath.Join(folder, ".git")
		if info, err := os.Lstat(gitFolder); err == nil {
			if !info.IsDir() {
				return ""
			}
			data, err := os.ReadFile(filepath.Join(gitFolder, CopyMarker)) // #nosec G304 -- a marker jackstay writes
			if err != nil || len(data) > 256 {
				return ""
			}
			return strings.TrimSpace(string(data))
		}
		parent := filepath.Dir(folder)
		if parent == folder {
			return ""
		}
		folder = parent
	}
}

// NotRE2 lists every pattern of a jackstay.json that RE2 (Go's dialect, W-036) does not take, with
// where it is and why; whatever else is wrong with the file is not its concern.
func NotRE2(config Config) []string {
	var found []string
	var walk func(value any, schema *schemaType, where string)
	walk = func(value any, schema *schemaType, where string) {
		switch schema.class {
		case tRegex:
			if pattern, ok := value.(string); ok && pattern != "" {
				if _, err := regexp.Compile(pattern); err != nil {
					found = append(found, fmt.Sprintf("%s: %q: %v", where, pattern, err))
				}
			}
		case tList:
			for index, item := range items(value) {
				walk(item, schema.of, fmt.Sprintf("%s[%d]", where, index))
			}
		case tMap:
			members := objectOf(value)
			for _, key := range sortedKeys(members) {
				walk(members[key], schema.of, where+"."+key)
			}
		case tObject:
			members := objectOf(value)
			for _, key := range sortedKeys(members) {
				if sub, ok := schema.keys[key]; ok {
					here := key
					if where != "" {
						here = where + "." + key
					}
					walk(members[key], sub, here)
				}
			}
		}
	}
	walk(map[string]any(config), Table, "")
	return found
}

// --- the github section (docs/design/implementation.md, section 8.1) ----------------------------------------

var (
	// githubLogin is a GitHub login: letters, digits and single hyphens, neither first nor last.
	githubLogin = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9]|-[A-Za-z0-9])*$`)
	// githubRepositoryName is the name half of owner/name.
	githubRepositoryName = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	// remoteName is a name git takes for a remote (git check-ref-format's rules, conservatively).
	remoteName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._/-]*$`)
)

// githubLoginLength is the longest login GitHub gives.
const githubLoginLength = 39

// IsGitHubLogin says whether a name can be a GitHub login.
func IsGitHubLogin(name string) bool {
	return len(name) <= githubLoginLength && githubLogin.MatchString(name)
}

// IsGitHubRepository says whether a name is owner/name.
func IsGitHubRepository(name string) bool {
	owner, repository, found := strings.Cut(name, "/")
	return found && IsGitHubLogin(owner) && githubRepositoryName.MatchString(repository) &&
		repository != "." && repository != ".."
}

func githubProblems(section map[string]any) []string {
	var found []string
	account, hasAccount := section["account"].(string)
	switch {
	case !has(section, "account"):
		found = append(found, "`github.account` is missing (the GitHub login jackstay acts as on this project)")
	case hasAccount && !IsGitHubLogin(account):
		found = append(found, fmt.Sprintf("`github.account` is not a GitHub login (letters, digits, single hyphens, at most %d): %q", githubLoginLength, account))
	}
	if remote, ok := section["remote"].(string); ok {
		if !remoteName.MatchString(remote) || strings.Contains(remote, "..") || strings.HasSuffix(remote, "/") ||
			strings.HasSuffix(remote, ".lock") || strings.Contains(remote, "//") {
			found = append(found, fmt.Sprintf("`github.remote` is not a remote's name: %q", remote))
		}
	}
	if repository, ok := section["repository"].(string); ok && !IsGitHubRepository(repository) {
		found = append(found, fmt.Sprintf("`github.repository` must be owner/name: %q", repository))
	}
	if lines, ok := numberOf(objectOf(section["wait"])["log_lines"]); ok && lines < 1 {
		found = append(found, "`github.wait.log_lines` must be a whole number above 0")
	}
	return found
}

// GitHub is a usable `github` section.
type GitHub struct {
	Account    string
	Remote     string // "" when not set
	Repository string // owner/name; "" when not set
	Wait       GitHubWait
}

// GitHubWait is `github.wait`; a zero field was not set.
type GitHubWait struct {
	TimeoutSeconds  float64
	IntervalSeconds float64
	LogLines        int
}

// GitHub is the `github` section as Load left it: (the section, true), or false when the file has
// none (Load leaves an unusable section out; a caller that reads it names it in need).
func (config Config) GitHub() (GitHub, bool) {
	section := config.Section("github")
	if section == nil {
		return GitHub{}, false
	}
	wait := objectOf(section["wait"])
	settings := GitHub{Account: stringAt(section, "account"), Remote: stringAt(section, "remote"),
		Repository: stringAt(section, "repository")}
	settings.Wait.TimeoutSeconds, _ = numberOf(wait["timeout_seconds"])
	settings.Wait.IntervalSeconds, _ = numberOf(wait["interval_seconds"])
	if lines, ok := numberOf(wait["log_lines"]); ok {
		settings.Wait.LogLines = int(lines)
	}
	return settings, true
}

// --- the land section (docs/design/land.md, section 1) ----------------------------------------------------

// AgentSettingsPath is the path `jst adopt` proposes for land.human_paths: the agent's own
// permissions and hooks.
const AgentSettingsPath = ".claude/settings.json"

// HumanPathsNote is what adopt and doctor say when land.human_paths does not list AgentSettingsPath.
const HumanPathsNote = "land.human_paths does not list " + AgentSettingsPath + ", which jst adopt proposes by default: " +
	"without it the agent can land changes to its own permissions and hooks; add it unless that is meant"

// Land is a usable `land` section.
type Land struct {
	Host     string // "" when not set: the push remote's host
	Autonomy string // "merge-when-green" or "prepare"
	Method   string // "squash" when not set
	Checks   []string
	// HumanPaths are the globs of the paths only a person lands: as written below schema 6, the
	// globs of the sets `land.human_paths` names in schema 6.
	HumanPaths []string
	// Alone are the path sets `land.alone` names: a batch whose own diff touches a path of one is
	// refused.
	Alone []PathSet
	// ChangedPass is `land.changed_pass`; nil when not set (then on for a project whose `test` has
	// `selection` or a `changed` scope).
	ChangedPass *bool
}

// The two values of `land.autonomy`: the agent merges a green change, or a person merges.
const (
	AutonomyMergeWhenGreen = "merge-when-green"
	AutonomyPrepare        = "prepare"
)

// The values the `land` section takes.
var (
	landHosts   = []string{"github"}
	landMethods = []string{"squash", "merge", "rebase"}
)

const landDefaultMethod = "squash"

// landProblems are what is wrong with the `land` section alone; namesSets says `human_paths` names
// path sets (schema 6), which sectionCheck judges against `paths.sets`.
func landProblems(section map[string]any, namesSets bool) []string {
	var found []string
	if host, ok := section["host"].(string); ok && !contains(landHosts, host) {
		found = append(found, fmt.Sprintf("`land.host` must be \"github\": %q", host))
	}
	autonomy, isText := section["autonomy"].(string)
	switch {
	case !has(section, "autonomy"):
		found = append(found, "`land.autonomy` is missing: \"merge-when-green\" (the agent merges when the required checks pass) or \"prepare\" (it stops before every merge)")
	case isText && autonomy != AutonomyMergeWhenGreen && autonomy != AutonomyPrepare:
		found = append(found, fmt.Sprintf("`land.autonomy` must be \"merge-when-green\" or \"prepare\": %q", autonomy))
	}
	if method, ok := section["method"].(string); ok && !contains(landMethods, method) {
		found = append(found, fmt.Sprintf("`land.method` must be \"squash\", \"merge\" or \"rebase\": %q", method))
	}
	for index, raw := range items(section["human_paths"]) {
		pattern, _ := raw.(string)
		if problem := PathGlobProblem(pattern); problem != "" && !namesSets {
			found = append(found, fmt.Sprintf("`land.human_paths[%d]` (%q): %s", index, pattern, problem))
		}
	}
	return found
}

// PathGlobProblem says why a repository-relative path glob cannot be used, or "": `**` stands for
// zero or more whole path segments, other wildcards stay within one segment (path.Match).
func PathGlobProblem(pattern string) string {
	if pattern == "" || strings.HasPrefix(pattern, "/") || strings.HasSuffix(pattern, "/") {
		return "use a nonempty repository-relative path glob"
	}
	for _, part := range strings.Split(pattern, "/") {
		if part == "" || part == "." || part == ".." {
			return "empty, `.` and `..` path segments are not allowed"
		}
		if part == "**" {
			continue
		}
		if strings.Contains(part, "**") {
			return "`**` must be a whole path segment"
		}
		if _, err := path.Match(part, "file"); err != nil {
			return err.Error()
		}
	}
	return ""
}

// Land is the `land` section as Load left it: (the section, true), or false when the file has none.
func (config Config) Land() (Land, bool) {
	section := config.Section("land")
	if section == nil {
		return Land{}, false
	}
	settings := Land{Host: stringAt(section, "host"), Autonomy: stringAt(section, "autonomy"),
		Method: stringAt(section, "method"), Checks: textsAt(section, "checks"), HumanPaths: textsAt(section, "human_paths")}
	if NamesPathSets(config) {
		settings.HumanPaths = config.globsOfSets(settings.HumanPaths)
	}
	if value, ok := section["changed_pass"].(bool); ok {
		settings.ChangedPass = &value
	}
	sets := config.PathSets()
	for _, name := range textsAt(section, "alone") {
		if set, ok := sets[name]; ok {
			settings.Alone = append(settings.Alone, set)
		}
	}
	if settings.Method == "" {
		settings.Method = landDefaultMethod
	}
	return settings, true
}

// LandOf reads the `land` section of a jackstay.json given as bytes (another revision's file, as
// `git show REV:jackstay.json` gives it): (section, true, nil); (zero, false, nil) when the file has
// no land section; an error when the file cannot be parsed or its land section has problems (the
// problems named).
func LandOf(data []byte) (Land, bool, error) {
	parsed, err := Parse(data)
	if err != nil {
		return Land{}, false, err
	}
	if _, ok := parsed["land"]; !ok {
		return Land{}, false, nil
	}
	problems := SectionProblems(parsed)
	if found := append(problems.Of(""), problems.Of("land")...); len(found) > 0 {
		return Land{}, false, errors.New(strings.Join(found, "; "))
	}
	settings, _ := parsed.Land()
	return settings, true, nil
}

// textsAt is a list of strings at key, never nil.
func textsAt(members map[string]any, key string) []string {
	out := []string{}
	for _, raw := range items(members[key]) {
		if text, ok := raw.(string); ok {
			out = append(out, text)
		}
	}
	return out
}

// Sections is every section jackstay.json takes, for a caller that needs all but some (Load's need).
func Sections(except ...string) []string {
	var out []string
	for key := range Table.keys {
		if key != "jackstay_schema" && key != "project" && key != "extends" && !contains(except, key) {
			out = append(out, key)
		}
	}
	sort.Strings(out)
	return out
}
