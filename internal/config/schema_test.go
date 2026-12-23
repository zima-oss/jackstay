package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zima-oss/jackstay/internal/version"
)

func TestCheckedInJSONSchemaMatchesRuntimeTable(t *testing.T) {
	generated, err := JSONSchema()
	if err != nil {
		t.Fatal(err)
	}
	checkedIn, err := os.ReadFile(filepath.Join("..", "..", "schemas", "jackstay.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(checkedIn, generated) {
		t.Fatal("schemas/jackstay.schema.json is stale; run go run ./cmd/jst-schema > schemas/jackstay.schema.json")
	}
}

// A candidate's editor schema is the one on its own tag, which its release publishes (W-152).
func TestACandidatesEditorSchemaIsOnItsTag(t *testing.T) {
	want := "https://raw.githubusercontent.com/zima-oss/jackstay/v0.8.0-rc.1/schemas/jackstay.schema.json"
	if got := EditorSchemaURL("0.8.0-rc.1"); got != want {
		t.Errorf("EditorSchemaURL(0.8.0-rc.1) = %s, want %s", got, want)
	}
}

func TestJSONSchemaDescribesRuntimeStructure(t *testing.T) {
	content, err := JSONSchema()
	if err != nil {
		t.Fatal(err)
	}
	var schema map[string]any
	if err := json.Unmarshal(content, &schema); err != nil {
		t.Fatal(err)
	}
	properties := schema["properties"].(map[string]any)
	for key := range Table.keys {
		if _, exists := properties[key]; !exists {
			t.Errorf("missing runtime key %s", key)
		}
	}
	if schema["additionalProperties"] != false {
		t.Fatal("unknown top-level keys must be rejected")
	}
	if properties["test"].(map[string]any)["properties"].(map[string]any)["scopes"].(map[string]any)["additionalProperties"] == nil {
		t.Fatal("dynamic test scope names must be accepted")
	}
	if _, found := properties["review"].(map[string]any)["properties"].(map[string]any)["pool"]; found {
		t.Fatal("review.pool is gone with the reviewer pool (folded into jst review)")
	}
	brief := properties["brief"].(map[string]any)["properties"].(map[string]any)["max_age_hours"].(map[string]any)
	if brief["minimum"] != float64(BriefMaxAgeHoursMinimum) || brief["maximum"] != float64(BriefMaxAgeHoursMaximum) ||
		brief["default"] != float64(BriefMaxAgeHours) {
		t.Fatalf("brief expiry schema: %+v", brief)
	}
	if !strings.Contains(schema["$id"].(string), "/v"+version.Version+"/schemas/") {
		t.Fatalf("$id is not on the version's tag: %v", schema["$id"])
	}
}

func TestChatProjectPolicy(t *testing.T) {
	parsed, err := Parse([]byte(`{
		"$schema": "./schemas/jackstay.schema.json",
		"jackstay_schema": 3,
		"chat": {"enabled": true, "codex_bridge": {"enabled": true}}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	policy := ChatSettings(parsed.Section("chat"))
	if !policy.Enabled || !policy.CodexBridgeEnabled || policy.MaxPending != ChatMaxPending ||
		policy.MaxMessageBytes != ChatMaxMessageBytes || policy.CodexPollIntervalMS != ChatCodexPollIntervalMS {
		t.Fatalf("unexpected chat policy: %+v", policy)
	}
	parsed.Section("chat")["max_pending"] = json.Number("24")
	if problems := SectionProblems(parsed).Of("chat"); len(problems) != 1 || !strings.Contains(problems[0], "unknown key") {
		t.Fatalf("a chat limit is a constant, not a key: %v", problems)
	}
}

func TestClaudeCodeChatRequiresEnabledChat(t *testing.T) {
	parsed, err := Parse([]byte(`{"jackstay_schema":3,"chat":{"enabled":true,"claude_code":{"enabled":true}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if !ChatSettings(parsed.Section("chat")).ClaudeCodeEnabled || len(SectionProblems(parsed).Of("chat")) != 0 {
		t.Fatal("enabled Claude Code chat hook was rejected")
	}
	parsed.Section("chat")["enabled"] = false
	if problems := SectionProblems(parsed).Of("chat"); len(problems) != 1 {
		t.Fatalf("Claude Code hook was allowed without chat: %v", problems)
	}
	content, err := JSONSchema()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(content, []byte(`"claude_code"`)) {
		t.Fatal("editor schema omitted Claude Code chat settings")
	}
}

func TestPinnedAdoptionProfileNeedsDigestAndPath(t *testing.T) {
	parsed, err := Parse([]byte(`{"jackstay_schema":3,"adopt":{"profile_sha256":"bad"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if problems := SectionProblems(parsed).Of("adopt"); len(problems) != 2 {
		t.Fatalf("missing digest and path checks: %v", problems)
	}
	adopt := parsed.Section("adopt")
	adopt["profile"] = "policy.bundle.json"
	adopt["profile_sha256"] = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	if problems := SectionProblems(parsed).Of("adopt"); len(problems) != 0 {
		t.Fatalf("valid profile digest rejected: %v", problems)
	}
}

func TestNewerKeysNeedSchema3AndAnOlderSchemaSaysSo(t *testing.T) {
	for _, document := range []string{
		`{"jackstay_schema":2,"$schema":"x"}`,
		`{"jackstay_schema":2,"chat":{"enabled":false}}`,
		`{"jackstay_schema":2,"brief":{"max_age_hours":24}}`,
		`{"jackstay_schema":2,"status":{"repos":["."]}}`,
		`{"jackstay_schema":2,"test":{"selection":{"order":[]}}}`,
		`{"jackstay_schema":2,"test":{"scopes":{"unit":{"run":["x"],"report":"r.xml"}}}}`,
		`{"jackstay_schema":2,"test":{"scopes":{"x-go":{"run":["x"],"ci":["linux"]}}}}`,
		`{"jackstay_schema":2,"test":{"scopes":{"x-ios":{"run":["x"],"systems":["darwin"]}}}}`,
		`{"jackstay_schema":2,"test":{"scopes":{"gate":{"deps":["x-go"]},"x-go":{"run":["x"]}}}}`,
		`{"jackstay_schema":2,"receipts":{"commands":[{"argv":["x"],"judge":"go-json"}]}}`,
		`{"jackstay_schema":1,"land":{"autonomy":"prepare"}}`,
		`{"jackstay_schema":2,"land":{"autonomy":"merge-when-green"}}`,
	} {
		parsed, err := Parse([]byte(document))
		if err != nil {
			t.Fatal(err)
		}
		problems := SectionProblems(parsed).Of("")
		if len(problems) == 0 || !strings.Contains(strings.Join(problems, "; "), "need `\"jackstay_schema\": 3`") {
			t.Errorf("%s: %v", document, problems)
		}
		parsed["jackstay_schema"] = json.Number("3")
		if problems := SectionProblems(parsed).Of(""); len(problems) != 0 {
			t.Errorf("%s with schema 3: %v", document, problems)
		}
	}
	parsed, err := Parse([]byte(`{"jackstay_schema":7}`))
	if err != nil {
		t.Fatal(err)
	}
	if problems := SectionProblems(parsed).Of(""); len(problems) != 1 || !strings.Contains(problems[0], "upgrade jackstay") ||
		!strings.Contains(problems[0], "reads 1 to 6") {
		t.Fatalf("a newer schema: %v", problems)
	}
}

// A key in schema 6's table needs schema 6: a schema-5 file with one is refused naming 0.8.0, and the
// same file at 6 is not refused for it.
func TestSchema6KeysNeedSchema6(t *testing.T) {
	saved := stage6Keys
	t.Cleanup(func() { stage6Keys = saved })
	stage6Keys = []sectionKey{{"brief", "example"}}
	parsed, err := Parse([]byte(`{"jackstay_schema":5,"brief":{"example":true}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := Schema6Keys(parsed); fmt.Sprint(got) != "[brief.example]" {
		t.Fatalf("Schema6Keys: %v", got)
	}
	if problems := SectionProblems(parsed).Of(""); len(problems) != 1 ||
		!strings.Contains(problems[0], "`brief.example` need `\"jackstay_schema\": 6` (jackstay 0.8.0 or later") {
		t.Errorf("at 5: %v", problems)
	}
	parsed["jackstay_schema"] = json.Number("6")
	if problems := SectionProblems(parsed).Of(""); len(problems) != 0 {
		t.Errorf("at 6: %v", problems)
	}
}

// `cards.series` and `cards.template` are schema 6's: a schema-5 file with them is refused naming
// schema 6; at 6 the series must be one of `ids` and the template a path inside the repository.
func TestCardsSeriesAndTemplateNeedSchema6(t *testing.T) {
	const cards = `"cards":{"dir":"docs/tasks","id":"T-[0-9]+","unit":"pr","since":"2026-01-01","series":%q,"template":%q},` +
		`"ids":{"T":{"files":"docs/tasks/T-{n}-*.md"}}}`
	parsed, err := Parse([]byte(`{"jackstay_schema":5,` + fmt.Sprintf(cards, "T", "docs/t/card.md")))
	if err != nil {
		t.Fatal(err)
	}
	if problems := SectionProblems(parsed).Of(""); len(problems) != 1 ||
		!strings.Contains(problems[0], "`cards.series`, `cards.template` need `\"jackstay_schema\": 6`") {
		t.Fatalf("at 5: %v", problems)
	}
	parsed["jackstay_schema"] = json.Number("6")
	if problems := SectionProblems(parsed); len(problems.Of("")) != 0 || len(problems.Of("cards")) != 0 {
		t.Fatalf("at 6: %v %v", problems.Of(""), problems.Of("cards"))
	}
	parsed, err = Parse([]byte(`{"jackstay_schema":6,` + fmt.Sprintf(cards, "X", "../card.md")))
	if err != nil {
		t.Fatal(err)
	}
	if problems := SectionProblems(parsed).Of("cards"); len(problems) != 2 ||
		!strings.Contains(strings.Join(problems, "\n"), "`cards.template` must be a file inside the repository") ||
		!strings.Contains(strings.Join(problems, "\n"), "`cards.series` (\"X\") has no `ids.X` entry") {
		t.Fatalf("a series not in ids, a template outside: %v", problems)
	}
	// The counter must count the cards the command writes: their folder and their IDs.
	for _, mismatch := range []struct{ from, to, want string }{
		{`"docs/tasks/T-{n}-*.md"`, `"tasks/T-{n}-*.md"`, "`ids.T.files` must be `docs/tasks/T-{n}-*.md`, the cards `jst cards new` writes"},
		{`"T-[0-9]+"`, `"APP-[0-9]+"`, "`cards.id` does not read the IDs of `ids.T` (T-NUMBER)"},
	} {
		text := strings.Replace(`{"jackstay_schema":6,`+fmt.Sprintf(cards, "T", "docs/t/card.md"), mismatch.from, mismatch.to, 1)
		parsed, err = Parse([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		if problems := SectionProblems(parsed).Of("cards"); len(problems) != 1 || !strings.Contains(problems[0], mismatch.want) {
			t.Errorf("%s: %v", mismatch.to, problems)
		}
	}
}

// `cards.exclusive` and `cards.binding_defaults` are schema 6's switches: a schema-5 file with either
// is refused naming schema 6, and at 6 each is true or false.
func TestTheSwitchesOfABindingNeedSchema6(t *testing.T) {
	const cards = `"cards":{"dir":"docs/tasks","id":"T-[0-9]+","unit":"pr","since":"2026-01-01",%s}}`
	for _, key := range []string{"exclusive", "binding_defaults"} {
		for _, row := range []struct{ schema, value, section, want string }{
			{"5", "true", "", "`cards." + key + "` need `\"jackstay_schema\": 6`"},
			{"6", "true", "", ""},
			{"6", "false", "", ""},
			{"6", `"yes"`, "cards", "`cards." + key + "`"},
		} {
			parsed, err := Parse([]byte(`{"jackstay_schema":` + row.schema + `,` + fmt.Sprintf(cards, `"`+key+`":`+row.value)))
			if err != nil {
				t.Fatal(err)
			}
			problems := SectionProblems(parsed)
			if row.want == "" {
				if len(problems.Sections()) != 0 {
					t.Errorf("%s %s at %s: %v", key, row.value, row.schema, problems)
				}
			} else if found := problems.Of(row.section); len(found) != 1 || !strings.Contains(found[0], row.want) {
				t.Errorf("%s %s at %s: %v", key, row.value, row.schema, problems)
			}
		}
	}
}

// `adopt.skills` is no key of any schema, nor of the editor schema.
func TestAdoptSkillsIsAnUnknownKey(t *testing.T) {
	for _, schema := range []string{"5", "6"} {
		parsed, err := Parse([]byte(`{"jackstay_schema":` + schema + `,"adopt":{"skills":[]}}`))
		if err != nil {
			t.Fatal(err)
		}
		if problems := SectionProblems(parsed); len(problems.Of("")) != 0 || len(problems.Of("adopt")) != 1 ||
			!strings.Contains(problems.Of("adopt")[0], "unknown key `adopt.skills`") {
			t.Errorf("schema %s: %v %v", schema, problems.Of(""), problems.Of("adopt"))
		}
	}
	content, err := JSONSchema()
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(content, []byte(`"skills"`)) {
		t.Error("the editor schema offers `skills`")
	}
}

// The guard rule `git-worktree` was removed with schema 6: a file at 4 or 5 that sets it loads as
// before, and one at 6 is refused, saying so.
func TestARemovedGuardRuleIsRefusedFromSchema6(t *testing.T) {
	for _, schema := range []string{"4", "5", "6"} {
		directory := t.TempDir()
		document := `{"jackstay_schema":` + schema + `,"project":"p","guard":{"rules":{"git-worktree":{"level":"refuse"}}}}`
		if err := os.WriteFile(filepath.Join(directory, Name), []byte(document), 0o600); err != nil {
			t.Fatal(err)
		}
		_, _, err := Load(directory, nil)
		if schema != "6" {
			if err != nil {
				t.Errorf("schema %s: %v", schema, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), "`guard.rules.git-worktree`: the rule was removed in jackstay 0.8.0") {
			t.Errorf("schema 6: %v", err)
		}
	}
}

// Schema 6 reads what schema 5 does: a schema-5 file and the same file at 6 load clean, and the
// editor schema offers 1 to 6.
func TestASchema6FileWithSchema5KeysIsRead(t *testing.T) {
	directory := t.TempDir()
	for _, schema := range []string{"5", "6"} {
		document := `{"jackstay_schema":` + schema + `,"project":"p","extends":["jackstay:os/macos@1"],` +
			`"paths":{"classes":{"dist":"disposable"}},"worktrees":{"dir":".claude/worktrees"}}`
		if err := os.WriteFile(filepath.Join(directory, Name), []byte(document), 0o600); err != nil {
			t.Fatal(err)
		}
		_, loaded, err := Load(directory, nil)
		if err != nil {
			t.Fatalf("schema %s: %v", schema, err)
		}
		if got := fmt.Sprint(loaded["jackstay_schema"]); got != schema || loaded.Section("paths") == nil || loaded.Section("worktrees") == nil {
			t.Errorf("schema %s loaded as %v", schema, loaded)
		}
	}
	content, err := JSONSchema()
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Properties map[string]struct {
			Enum []int `json:"enum"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(content, &schema); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(schema.Properties["jackstay_schema"].Enum); got != "[1 2 3 4 5 6]" || Schema != 6 {
		t.Errorf("jackstay_schema enum %s, Schema %d", got, Schema)
	}
}

// The keys a jackstay before 0.7.0 refuses as unknown, and the run kind it refuses as a value,
// need schema 4: a file at 3 (or 2) that has one is refused with the release that reads it, the
// same file at 4 is clean, and a schema-3 file without them stays clean.
func TestNewerKeysNeedSchema4AndAnOlderSchemaSaysSo(t *testing.T) {
	for document, key := range map[string]string{
		`{"jackstay_schema":3,"lock":{"enabled":true,"scope":"repository"}}`:                          "lock.scope",
		`{"jackstay_schema":3,"guard":{"rules":{"sleep-wait":{"level":"off"}}}}`:                      "guard.rules.sleep-wait",
		`{"jackstay_schema":3,"guard":{"rules":{"poll-loop":{"level":"refuse"}}}}`:                    "guard.rules.poll-loop",
		`{"jackstay_schema":3,"guard":{"rules":{"test-runner":{"level":"off"}}}}`:                     "guard.rules.test-runner",
		`{"jackstay_schema":3,"guard":{"rules":{"git-worktree":{"level":"off"}}}}`:                    "guard.rules.git-worktree",
		`{"jackstay_schema":3,"guard":{"rules":{"gh-watch":{"level":"off"}}}}`:                        "guard.rules.gh-watch",
		`{"jackstay_schema":3,"test":{"scopes":{"docs":{"run":["x"],"inputs":["docs/**"]}}}}`:         "test.scopes.docs.inputs",
		`{"jackstay_schema":3,"test":{"scopes":{"docs":{"run":["x"],"exclude":["*.tmp"]}}}}`:          "test.scopes.docs.exclude",
		`{"jackstay_schema":3,"test":{"steps":{"lint":{"run":["x"],"refs":["origin/main"]}}}}`:        "test.steps.lint.refs",
		`{"jackstay_schema":3,"test":{"steps":{"lint":{"run":["x"],"merge_bases":["main"]}}}}`:        "test.steps.lint.merge_bases",
		`{"jackstay_schema":3,"test":{"scopes":{"unit":{"run":["x"],"env_unset":["CI"]}}}}`:           "test.scopes.unit.env_unset",
		`{"jackstay_schema":3,"test":{"scopes":{"unit":{"run":["x"],"umask":"022"}}}}`:                "test.scopes.unit.umask",
		`{"jackstay_schema":3,"test":{"scopes":{"unit":{"run":["x"],"run_tmpdir":true}}}}`:            "test.scopes.unit.run_tmpdir",
		`{"jackstay_schema":3,"test":{"scopes":{"unit":{"run":["x"],"focus":["-run","{pattern}"]}}}}`: "test.scopes.unit.focus",
		`{"jackstay_schema":3,"test":{"scopes":{"deps":{"run":["x"],"kind":"setup"}}}}`:               `test.scopes.deps.kind: "setup"`,
		`{"jackstay_schema":2,"test":{"steps":{"deps":{"run":["x"],"kind":"setup"}}}}`:                `test.steps.deps.kind: "setup"`,
		`{"jackstay_schema":3,"test":{"scopes":{"unit":{"run":["x","{files}"]}}}}`:                    `test.scopes.unit.run: "{files}"`,
	} {
		parsed, err := Parse([]byte(document))
		if err != nil {
			t.Fatal(err)
		}
		problems := strings.Join(SectionProblems(parsed).Of(""), "; ")
		want := "`" + key + "` need `\"jackstay_schema\": 4` (jackstay " + Schema4Release + " or later; older ones refuse the file)"
		if !strings.Contains(problems, want) {
			t.Errorf("%s: %q, want %q", document, problems, want)
		}
		parsed["jackstay_schema"] = json.Number("4")
		if problems := SectionProblems(parsed).Of(""); len(problems) != 0 {
			t.Errorf("%s with schema 4: %v", document, problems)
		}
	}
	for _, document := range []string{
		`{"jackstay_schema":3,"lock":{"enabled":true},"guard":{"rules":{"zsh-glob":{"level":"off"}}},` +
			`"test":{"scopes":{"lint":{"run":["x"],"kind":"check","cache":false,"toolchain":[["go","version"]]}}}}`,
		`{"jackstay_schema":2,"receipts":{"inputs":["."],"exclude":["x"],"refs":["main"],"merge_bases":["main"]}}`,
		`{"jackstay_schema":1,"project":"p"}`,
	} {
		parsed, err := Parse([]byte(document))
		if err != nil {
			t.Fatal(err)
		}
		if problems := SectionProblems(parsed).Of(""); len(problems) != 0 {
			t.Errorf("%s: %v", document, problems)
		}
	}
	parsed, err := Parse([]byte(`{"project":"p"}`))
	if err != nil {
		t.Fatal(err)
	}
	if problems := strings.Join(SectionProblems(parsed).Of(""), "; "); !strings.Contains(problems, "`\"jackstay_schema\": 6` is missing") {
		t.Errorf("a file without a schema: %q", problems)
	}
}

func TestOnlyAScopeSaysWhereItRunsAndASchema3CompositeChecksNothing(t *testing.T) {
	problemsOf := func(text string) []string {
		parsed, err := Parse([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		return SectionProblems(parsed).Of("test")
	}
	if found := problemsOf(`{"jackstay_schema":3,"receipts":{"toolchain":[]},"test":{"scopes":{"x-go":{"run":["x"],"ci":["linux"],"systems":["linux","darwin"]},` +
		`"gate":{"deps":["x-go"]}},"steps":{"build":{"run":["y"],"deps":["x-go"]}}}}`); len(found) != 0 {
		t.Fatalf("a scope with ci, systems and deps, a step with deps: %v", found)
	}
	if found := problemsOf(`{"jackstay_schema":3,"test":{"steps":{"build":{"run":["x"],"ci":["linux"]}}}}`); len(found) == 0 {
		t.Fatal("a step with ci was accepted")
	}
	if found := strings.Join(problemsOf(`{"jackstay_schema":3,"receipts":{"toolchain":[]},"test":{"scopes":{"x-go":{"run":["x"]},`+
		`"gate":{"deps":["x-go"],"requires":[{"run":["y"],"why":"z"}]}}}}`), "; "); !strings.Contains(found, "test.scopes.gate.requires") {
		t.Fatalf("requires on a schema-3 composite: %s", found)
	}
	if found := problemsOf(`{"jackstay_schema":2,"receipts":{"toolchain":[]},"test":{"scopes":{"x-go":{"run":["x"]},` +
		`"gate":{"steps":["x-go"],"requires":[{"run":["y"],"why":"z"}]}}}}`); len(found) != 0 {
		t.Fatalf("a schema-2 list keeps its requires: %v", found)
	}
	if found := problemsOf(`{"jackstay_schema":3,"test":{"scopes":{"x-go":{"run":["x"]},"gate":{"deps":["x-go"]}}}}`); len(found) != 0 {
		t.Fatalf("deps without receipts.toolchain: %v", found)
	}
}

func TestBriefExpiryAndOverviewRepositories(t *testing.T) {
	if BriefMaxAge(nil) != BriefMaxAgeHours*time.Hour || BriefMaxAge(map[string]any{"max_age_hours": json.Number("24")}) != 24*time.Hour {
		t.Fatal("brief expiry")
	}
	repositories := StatusRepositories(map[string]any{"repos": []any{"../service", "/abs/app", ""}}, "/work/project")
	if strings.Join(repositories, ",") != "/work/service,/abs/app" {
		t.Fatalf("repositories %v", repositories)
	}
}

// The `resume` key went with `jst test --resume` in 0.6.0: it is refused, in both schemas, by a
// line that says so, not as an unknown key.
func TestTheRemovedResumeKeyIsRefusedByName(t *testing.T) {
	for _, schema := range []string{"2", "3"} {
		parsed, err := Parse([]byte(`{"jackstay_schema": ` + schema + `, "test": {"scopes": {
			"full": {"run": ["true"], "resume": false},
			"gate": {"steps": ["cheap"]}},
			"steps": {"cheap": {"run": ["true"], "resume": true}}}}`))
		if err != nil {
			t.Fatal(err)
		}
		problems := strings.Join(SectionProblems(parsed).Of("test"), "\n")
		for _, where := range []string{"test.scopes.full.resume", "test.steps.cheap.resume"} {
			if !strings.Contains(problems, "`"+where+"` was removed: it went with `jst test --resume` in jackstay 0.6.0") {
				t.Errorf("schema %s, %s: %s", schema, where, problems)
			}
		}
		if strings.Contains(problems, "unknown key") {
			t.Errorf("schema %s: %s", schema, problems)
		}
	}
}

// Schema 6 is frozen since v0.8.0-rc.1, whose keys testdata/schema-6-keys.txt lists: each key of
// Table with its type and bounds, each value the editor schema allows a key (setSchemaHints), and
// each built-in guard rule a schema-6 file may set. A project may pin any release since, which
// refuses a file with a key or a value it does not know. The keys of a later schema are left out
// here, by its own list of keys (as stage6Keys is schema 6's). The runtime judges values in code, one
// check per key: what only such a check says (the values of `trash.keep` and of a step's `kind`, a
// number's limits outside Table) is frozen too and is not seen here.
func TestSchema6IsFrozen(t *testing.T) {
	const list = "testdata/schema-6-keys.txt"
	names := map[kind]string{tStr: "string", tText: "text", tBool: "boolean", tInt: "integer", tNumber: "number", tRegex: "regex",
		tList: "list", tMap: "map", tObject: "object"}
	var keys []string
	var walk func(path string, node *schemaType)
	walk = func(path string, node *schemaType) {
		keys = append(keys, path+" "+names[node.class])
		if node.maximum > 0 {
			keys = append(keys, fmt.Sprintf("%s from %d to %d", path, node.minimum, node.maximum))
		}
		switch node.class {
		case tList:
			walk(path+"[]", node.of)
		case tMap:
			walk(path+".*", node.of)
		case tObject:
			for key, child := range node.keys {
				walk(path+"."+key, child)
			}
		}
	}
	for key, node := range Table.keys {
		walk(key, node)
	}
	content, err := JSONSchema()
	if err != nil {
		t.Fatal(err)
	}
	var schema map[string]any
	if err := json.Unmarshal(content, &schema); err != nil {
		t.Fatal(err)
	}
	var walkValues func(path string, node map[string]any)
	walkValues = func(path string, node map[string]any) {
		values, _ := node["enum"].([]any)
		for _, value := range values {
			keys = append(keys, fmt.Sprintf("%s value %v", path, value))
		}
		properties, _ := node["properties"].(map[string]any)
		for key, child := range properties {
			if name := strings.TrimPrefix(path+"."+key, "."); name != "jackstay_schema" { // its values are the schemas
				walkValues(name, child.(map[string]any))
			}
		}
		if entry, ok := node["additionalProperties"].(map[string]any); ok {
			walkValues(path+".*", entry)
		}
		if item, ok := node["items"].(map[string]any); ok {
			walkValues(path+"[]", item)
		}
	}
	walkValues("", schema)
	for id, rule := range GuardRules {
		if rule.Configurable && !slices.Contains(RemovedGuardRules, id) {
			keys = append(keys, "guard.rules."+id+" rule")
		}
	}
	content, err = os.ReadFile(filepath.FromSlash(list))
	if err != nil {
		t.Fatal(err)
	}
	frozen := strings.Split(strings.TrimSpace(string(content)), "\n")
	const rule = "schema 6 is frozen since v0.8.0-rc.1: a new key or value belongs to the next schema, and %s stays as it is"
	slices.Sort(keys)
	for _, line := range keys {
		if !slices.Contains(frozen, line) {
			t.Errorf("not in schema 6: %s ("+rule+")", line, list)
		}
	}
	for _, line := range frozen {
		if !slices.Contains(keys, line) {
			t.Errorf("gone from schema 6: %s ("+rule+")", line, list)
		}
	}
}
