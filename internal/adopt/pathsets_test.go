package adopt

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/config"
)

// pathGlobsFile is a schema-5 file with the path globs the schema-6 step moves into sets: three
// selection rules over two scopes, human_paths and a guard rule's path exceptions.
const pathGlobsFile = `{"jackstay_schema":5,"project":"p","extends":["jackstay:agents/claude@1"],
 "test":{"scopes":{"x-docs":{"run":["true"],"judge":"exit","kind":"check"},"x-go":{"run":["true"],"judge":"exit","kind":"check"},
  "gate":{"deps":["x-docs","x-go"]}},
  "selection":{"order":["x-docs","x-go","gate"],"rules":[{"glob":"docs/**","scope":"x-docs"},{"glob":"**/*.go","scope":"x-go"},
   {"glob":"*.md","scope":"x-docs"}]}},
 "land":{"host":"github","autonomy":"prepare","method":"squash","checks":[],"human_paths":[".claude/settings.json","deploy/**"]},
 "guard":{"rules":{"rm-recursive":{"paths":["build/**"]}}}%s}`

func schema6Options(t *testing.T, file string) Options {
	t.Helper()
	saved := hostOS
	t.Cleanup(func() { hostOS = saved })
	hostOS = "linux"
	options := optionsFor(project(t, map[string]string{"jackstay.json": file}))
	options.Version = "0.8.0"
	options.Pin = true
	return options
}

// The schema-6 step moves the file's path globs into named sets (docs/guide/upgrading.md): a set
// `scope-S` per selection scope, its globs in order, one rule per scope in the order of its first
// rule; `human` for land.human_paths; `guard-ID` for a guard rule's paths. --plan shows it, and what
// each key judges is unchanged.
func TestTheSchema6StepMovesPathGlobsIntoSets(t *testing.T) {
	options := schema6Options(t, fmt.Sprintf(pathGlobsFile, ""))
	before, _, err := config.ReadResolved(options.Dir + "/jackstay.json")
	if err != nil {
		t.Fatal(err)
	}
	made := plan(t, options)
	if !slices.ContainsFunc(made.Notes, func(note string) bool {
		return strings.Contains(note, "move into paths.sets (scope-x-docs, scope-x-go, human, guard-rm-recursive)")
	}) {
		t.Errorf("the plan does not say it moves the globs: %v", made.Notes)
	}
	if !slices.ContainsFunc(made.Changes, func(change Change) bool {
		return change.ID == "jackstay.json" && strings.Contains(change.What, `"set": "scope-x-docs"`) && strings.Contains(change.What, "add paths")
	}) {
		t.Errorf("the plan does not show the sets: %+v", made.Changes)
	}
	applyTwice(t, options)
	text := strings.Join(strings.Fields(read(t, options.Dir, "jackstay.json")), "")
	for _, want := range []string{
		`"jackstay_schema":6`,
		`"rules":[{"set":"scope-x-docs","scope":"x-docs"},{"set":"scope-x-go","scope":"x-go"}]`,
		`"human_paths":["human"]`,
		`"rm-recursive":{"paths":["guard-rm-recursive"]}`,
		`"sets":{"scope-x-docs":["docs/**","*.md"],"scope-x-go":["**/*.go"],"human":[".claude/settings.json","deploy/**"],"guard-rm-recursive":["build/**"]}`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("%s not in:\n%s", want, text)
		}
	}
	_, after, err := config.Load(options.Dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	// The same judgements: each path selects the same scope, needs a person or not alike, and the
	// guard excepts the same globs.
	beforeLand, _ := before.Land()
	afterLand, _ := after.Land()
	for _, file := range []string{"docs/a.md", "README.md", "src/x.go", "docs/x.go", "deploy/k.yaml", ".claude/settings.json", "other/y"} {
		if selected(before, file) != selected(after, file) {
			t.Errorf("%s selects %q, then %q", file, selected(before, file), selected(after, file))
		}
		if humanPath(beforeLand, file) != humanPath(afterLand, file) {
			t.Errorf("%s needs a person: %t, then %t", file, humanPath(beforeLand, file), humanPath(afterLand, file))
		}
	}
	guard := func(loaded config.Config) string {
		rules, _ := loaded.GuardSection()["rules"].(map[string]any)
		rule, _ := rules["rm-recursive"].(map[string]any)
		return fmt.Sprint(rule["paths"])
	}
	if guard(before) != guard(after) {
		t.Errorf("guard exceptions %s, then %s", guard(before), guard(after))
	}
}

// selected is the strictest scope whose rule matches file, or "" (the top).
func selected(loaded config.Config, file string) string {
	order, _ := loaded.Section("test")["selection"].(map[string]any)["order"].([]any)
	chosen, rank := "", -1
	for _, rule := range loaded.SelectionRules() {
		if index := slices.Index(order, any(rule.Scope)); rule.Matches(file) && index > rank {
			chosen, rank = rule.Scope, index
		}
	}
	return chosen
}

func humanPath(land config.Land, file string) bool {
	return slices.ContainsFunc(land.HumanPaths, func(glob string) bool { return config.PathMatches(glob, file) })
}

// A generated set name that a set of other globs already has refuses the plan (exit 2), naming both:
// a set the profile's defaults bring, or two scopes whose names write one set name. A set of the
// same globs is used as it is.
func TestTheSchema6StepRefusesASetNameOfOtherGlobs(t *testing.T) {
	withProfileSet := func(set string) Options {
		options := schema6Options(t, fmt.Sprintf(pathGlobsFile, ""))
		exampleProfile(t, options.Dir, `{"paths": {"sets": {"`+set+`}}}`, nil)
		options.Profile = "profiles/profile.json"
		return options
	}
	_, err := Make(withProfileSet(`human": ["other/**"]`))
	var usage *UsageError
	if !errors.As(err, &usage) || !strings.Contains(err.Error(), "land.human_paths would become the path set `human` "+
		`([".claude/settings.json","deploy/**"]), and `+"`paths.sets.human` holds other globs ([\"other/**\"])") {
		t.Fatalf("a colliding set: %v", err)
	}
	twoScopes := strings.NewReplacer(`"x-go"`, `"x-a_b"`, `"x-docs"`, `"x-a.b"`).Replace(fmt.Sprintf(pathGlobsFile, ""))
	if _, err := Make(schema6Options(t, twoScopes)); !errors.As(err, &usage) ||
		!strings.Contains(err.Error(), "scope `x-a_b` would become the path set `scope-x-a-b`") {
		t.Fatalf("two scopes of one set name: %v", err)
	}
	options := withProfileSet(`scope-x-go": ["**/*.go"]`)
	applyTwice(t, options)
	text := strings.Join(strings.Fields(read(t, options.Dir, "jackstay.json")), "")
	if want := `"sets":{"scope-x-go":["**/*.go"],"scope-x-docs":["docs/**","*.md"],"human":`; !strings.Contains(text, want) {
		t.Errorf("%s not in:\n%s", want, text)
	}
}

// A profile's entries keep their meaning in a schema-6 file: a name of a set the profile brings
// stays a reference (in guard.rules.ID.paths, and in human_paths of an existing land section), and
// a profile's land defaults in the old form, globs, become the set `human` of a new policy.
func TestTheSchema6StepKeepsAProfilesSetReferences(t *testing.T) {
	newProject := func(t *testing.T, file, defaults string) Options {
		t.Helper()
		options := schema6Options(t, file)
		exampleProfile(t, options.Dir, defaults, nil)
		options.Profile = "profiles/profile.json"
		options.Autonomy = config.AutonomyPrepare
		applyTwice(t, options)
		return options
	}
	t.Run("guard paths", func(t *testing.T) {
		options := newProject(t, `{"jackstay_schema":5,"project":"p"}`,
			`{"paths": {"sets": {"cache": ["build/**"]}}, "guard": {"rules": {"rm-recursive": {"paths": ["cache"]}}}}`)
		text := strings.Join(strings.Fields(read(t, options.Dir, "jackstay.json")), "")
		if !strings.Contains(text, `"rm-recursive":{"paths":["cache"]}`) || strings.Contains(text, "guard-rm-recursive") {
			t.Errorf("the reference was rewritten:\n%s", text)
		}
	})
	t.Run("new policy from globs", func(t *testing.T) {
		options := newProject(t, `{"jackstay_schema":5,"project":"p"}`, `{"land": {"human_paths": ["docs/decisions/**"]}}`)
		_, loaded, err := config.Load(options.Dir, nil)
		if err != nil {
			t.Fatal(err)
		}
		land, _ := loaded.Land()
		text := strings.Join(strings.Fields(read(t, options.Dir, "jackstay.json")), "")
		if !slices.Equal(land.HumanPaths, []string{"docs/decisions/**"}) || !strings.Contains(text, `"human_paths":["human"]`) {
			t.Errorf("human paths %v:\n%s", land.HumanPaths, text)
		}
	})
	t.Run("existing section", func(t *testing.T) {
		options := newProject(t, `{"jackstay_schema":5,"project":"p","land":{"host":"github","autonomy":"prepare","method":"squash","checks":[]}}`,
			`{"paths": {"sets": {"docs": ["docs/**"]}}, "land": {"human_paths": ["docs"]}}`)
		text := strings.Join(strings.Fields(read(t, options.Dir, "jackstay.json")), "")
		if !strings.Contains(text, `"human_paths":["docs"]`) || strings.Contains(text, `"human":`) {
			t.Errorf("the reference was rewritten:\n%s", text)
		}
	})
}
