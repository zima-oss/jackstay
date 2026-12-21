package config

import (
	"fmt"
	"strings"
	"testing"
)

func TestPathMatches(t *testing.T) {
	deepPath := strings.Repeat("nested/", 40) + "result.go"
	cases := []struct {
		pattern, file string
		want          bool
	}{
		{"jackstay.json", "jackstay.json", true},
		{"jackstay.json", "sub/jackstay.json", false},
		{".github/workflows/**", ".github/workflows/ci.yml", true},
		{".github/workflows/**", ".github/workflows/sub/x.yml", true},
		{".github/workflows/**", ".github/dependabot.yml", false},
		{"**/secrets.txt", "a/b/secrets.txt", true},
		{"**/secrets.txt", "secrets.txt", true},
		{"deploy/*.yaml", "deploy/prod.yaml", true},
		{"deploy/*.yaml", "deploy/x/prod.yaml", false},
		{".claude/settings.json", ".claude/settings.local.json", false},
		{"**/**/**/result.go", deepPath, true},
		{"**/**/**/missing.go", deepPath, false},
		{"src/**/**/result.go", "src/result.go", true},
		{"src/**/**/result.go", "sources/result.go", false},
		{"src/*/result.go", "src/one/two/result.go", false},
		{"/home/me/project/build/**", "/home/me/project/build/out/x", true},
		{"/home/me/project/build/**", "/home/me/project/src/x", false},
		{"bad[", "bad[", false},
	}
	for _, each := range cases {
		if got := PathMatches(each.pattern, each.file); got != each.want {
			t.Errorf("PathMatches(%q, %q) = %t, want %t", each.pattern, each.file, got, each.want)
		}
	}
}

// The rules that judge more, never less, match in any case; test selection keeps PathMatches.
func TestPathMatchesAnyCase(t *testing.T) {
	if !PathMatchesAnyCase(".github/**", ".GitHub/workflows/x.yml") || PathMatches(".github/**", ".GitHub/workflows/x.yml") {
		t.Error("case folding")
	}
	if !PathMatchesAnyCase("[!a]", "A") || PathMatchesAnyCase("docs/*", "DOCS/a/b") {
		t.Error("what PathMatches matches, and no more segments")
	}
	if !(PathSet{Globs: []string{".github/**"}}).Matches(".GITHUB/ci.yml") {
		t.Error("a path set matches in any case")
	}
}

func parsed(t *testing.T, document string) Config {
	t.Helper()
	config, err := Parse([]byte(document))
	if err != nil {
		t.Fatal(err)
	}
	return config
}

// paths.sets and land.alone are schema 6's: a schema-5 file with either is refused naming schema 6,
// and one with only other paths keys still loads.
func TestPathSetsAndLandAloneNeedSchema6(t *testing.T) {
	for _, document := range []string{
		`{"jackstay_schema":5,"paths":{"sets":{"ci":[".github/**"]}}}`,
		`{"jackstay_schema":5,"paths":{"sets":{"ci":[".github/**"]}},"land":{"autonomy":"prepare","alone":["ci"]}}`,
	} {
		problems := SectionProblems(parsed(t, document)).Of("")
		if len(problems) != 1 || !strings.Contains(problems[0], "need `\"jackstay_schema\": 6`") ||
			!strings.Contains(problems[0], "`paths.sets`") {
			t.Errorf("%s: %v", document, problems)
		}
	}
	if problems := SectionProblems(parsed(t, `{"jackstay_schema":5,"land":{"autonomy":"prepare","alone":[]}}`)).Of(""); len(problems) != 1 ||
		!strings.Contains(problems[0], "`land.alone` need") {
		t.Errorf("land.alone at 5: %v", problems)
	}
	problems := SectionProblems(parsed(t, `{"jackstay_schema":5,"paths":{"classes":{"dist":"disposable"}}}`))
	if len(problems.Sections()) != 0 {
		t.Errorf("classes at 5: %v", problems.found)
	}
}

func TestPathSetsAreChecked(t *testing.T) {
	cases := map[string]string{
		`{"/abs":["x"]}`:  "must be lowercase letters",
		`{"Ci":["x"]}`:    "must be lowercase letters",
		`{"1ci":["x"]}`:   "must be lowercase letters",
		`{"ci":[]}`:       "`paths.sets.ci` lists no glob",
		`{"ci":["/abs"]}`: "`paths.sets.ci[0]` (\"/abs\"): use a nonempty repository-relative path glob",
		`{"ci":["../x"]}`: "`paths.sets.ci[0]` (\"../x\"): empty, `.` and `..` path segments are not allowed",
		`{"ci":["a/["]}`:  "`paths.sets.ci[0]` (\"a/[\"): syntax error in pattern",
		`{"ci":["~/"]}`:   "`paths.sets.ci[0]` (\"~/\")",
		`{"ci":["a**"]}`:  "`**` must be a whole path segment",
	}
	for sets, want := range cases {
		problems := SectionProblems(parsed(t, `{"jackstay_schema":6,"paths":{"sets":`+sets+`}}`)).Of("paths")
		if len(problems) != 1 || !strings.Contains(problems[0], want) {
			t.Errorf("%s: %v, want %q", sets, problems, want)
		}
	}
	// A set may match nothing in the tree yet, and may hold home globs.
	good := parsed(t, `{"jackstay_schema":6,"paths":{"sets":{"ci":[".github/**"],"home-cache":["~/.cache/x/**"],"c-2":["a/*.go","**/b"]}}}`)
	if problems := SectionProblems(good); len(problems.Sections()) != 0 {
		t.Fatalf("good sets: %v", problems.found)
	}
	sets := good.PathSets()
	if got := fmt.Sprint(sets["c-2"].Globs, sets["home-cache"].HasHomeGlob(), sets["ci"].HasHomeGlob()); got != "[a/*.go **/b] true false" {
		t.Errorf("PathSets: %s", got)
	}
	if !sets["c-2"].Matches("x/y/b") || sets["c-2"].Matches("a/x/y.go") || sets["home-cache"].Matches(".cache/x/y") {
		t.Errorf("Matches: %v", sets)
	}
}

// land.alone names sets: an unknown name is refused listing the known sets, and a set with a `~/`
// glob is refused naming the set; the names read become the Land's sets.
func TestLandAloneNamesPathSets(t *testing.T) {
	const sets = `"paths":{"sets":{"ci":[".github/**"],"home":["~/x/**"]}}`
	cases := map[string]string{
		`["nope"]`: "`land.alone[0]` (\"nope\") names no set of `paths.sets` (the sets: `ci`, `home`)",
		`["home"]`: "`land.alone[0]` (\"home\") names a set with a `~/` glob",
	}
	for alone, want := range cases {
		problems := SectionProblems(parsed(t, `{"jackstay_schema":6,`+sets+`,"land":{"autonomy":"prepare","alone":`+alone+`}}`)).Of("land")
		if len(problems) != 1 || !strings.Contains(problems[0], want) {
			t.Errorf("%s: %v, want %q", alone, problems, want)
		}
	}
	problems := SectionProblems(parsed(t, `{"jackstay_schema":6,"land":{"autonomy":"prepare","alone":["ci"]}}`)).Of("land")
	if len(problems) != 1 || !strings.Contains(problems[0], "(the sets: none)") {
		t.Errorf("no sets: %v", problems)
	}
	problems = SectionProblems(parsed(t, `{"jackstay_schema":6,"paths":{"sets":{"ci":["/x"]}},"land":{"autonomy":"prepare","alone":["ci"]}}`)).Of("land")
	if len(problems) != 1 || !strings.Contains(problems[0], "names a set that cannot be used") {
		t.Errorf("a bad set: %v", problems)
	}
	settings, _, err := LandOf([]byte(`{"jackstay_schema":6,` + sets + `,"land":{"autonomy":"prepare","alone":["ci"]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(settings.Alone); got != "[{ci [.github/**]}]" {
		t.Errorf("Alone: %s", got)
	}
}

// Sets merge across extends by name: a later layer's set of one name replaces the earlier one's,
// and the others stay.
func TestPathSetsMergeAcrossExtendsByName(t *testing.T) {
	files := map[string]string{
		"base.json": `{"jackstay_schema":6,"paths":{"sets":{"ci":[".github/**"],"docs":["docs/**"]}}}`,
	}
	read := func(name string) ([]byte, bool, error) {
		content, ok := files[name]
		return []byte(content), ok, nil
	}
	resolved, _, err := ResolveData([]byte(`{"jackstay_schema":6,"extends":["base.json"],"paths":{"sets":{"ci":["ci/**"]}}}`), read)
	if err != nil {
		t.Fatal(err)
	}
	sets := resolved.PathSets()
	if got := fmt.Sprint(sets["ci"].Globs, sets["docs"].Globs); got != "[ci/**] [docs/**]" {
		t.Errorf("merged sets: %s", got)
	}
}

// In schema 6 test.selection's rules, land.human_paths and guard.rules.ID.paths name path sets: an
// unknown name is refused listing the known sets; a set with a `~/` glob is refused where repository
// diffs are judged and taken by the guard; a guard set's globs must be ones the guard can apply; a
// rule in schema 5's `glob` form is refused naming `set`, and a schema-5 rule with `set` names schema 6.
func TestSelectionHumanPathsAndGuardNamePathSets(t *testing.T) {
	const sets = `"paths":{"sets":{"docs":["docs/**"],"home":["~/x/**"],"wide":["**/out"]}}`
	selection := func(rules string) string {
		return `{"jackstay_schema":6,` + sets + `,"test":{"selection":{"order":["gate"],"rules":` + rules + `}}}`
	}
	cases := []struct{ document, section, want string }{
		{selection(`[{"glob":"docs/**","scope":"gate"}]`), "test", "`test.selection.rules[0].glob` is schema 5's form: in schema 6 a rule names a path set, `{\"set\": NAME, \"scope\": S}`"},
		{selection(`[{"set":"nope","scope":"gate"}]`), "test", "`test.selection.rules[0].set` (\"nope\") names no set of `paths.sets` (the sets: `docs`, `home`, `wide`)"},
		{selection(`[{"set":"home","scope":"gate"}]`), "test", "`test.selection.rules[0].set` (\"home\") names a set with a `~/` glob, and `test.selection` judges"},
		{selection(`[{"scope":"gate"}]`), "test", "`test.selection.rules[0].set` is missing"},
		{`{"jackstay_schema":6,` + sets + `,"land":{"autonomy":"prepare","human_paths":["nope"]}}`, "land", "`land.human_paths[0]` (\"nope\") names no set"},
		{`{"jackstay_schema":6,` + sets + `,"land":{"autonomy":"prepare","human_paths":["home"]}}`, "land", "`land.human_paths[0]` (\"home\") names a set with a `~/` glob"},
		{`{"jackstay_schema":6,` + sets + `,"guard":{"rules":{"rm-recursive":{"paths":["nope"]}}}}`, "guard", "`guard.rules.rm-recursive.paths[0]` (\"nope\") names no set"},
		{`{"jackstay_schema":6,` + sets + `,"guard":{"rules":{"rm-recursive":{"paths":["wide"]}}}}`, "guard",
			"`guard.rules.rm-recursive.paths[0]` (\"wide\"): `paths.sets.wide[0]` (\"**/out\") names no folder below the project's top"},
	}
	for _, each := range cases {
		problems := SectionProblems(parsed(t, each.document)).Of(each.section)
		if len(problems) != 1 || !strings.Contains(problems[0], each.want) {
			t.Errorf("%s: %v, want %q", each.document, problems, each.want)
		}
	}
	problems := SectionProblems(parsed(t, `{"jackstay_schema":5,"test":{"selection":{"order":["gate"],"rules":[{"set":"docs","scope":"gate"}]}}}`)).Of("")
	if len(problems) != 1 || !strings.Contains(problems[0], "`test.selection.rules[0].set` need `\"jackstay_schema\": 6`") {
		t.Errorf("a set rule at 5: %v", problems)
	}
	good := parsed(t, `{"jackstay_schema":6,`+sets+`,"land":{"autonomy":"prepare","human_paths":["docs"]},`+
		`"guard":{"rules":{"rm-recursive":{"paths":["home","docs"]}}},"test":{"selection":{"order":["gate"],"rules":[{"set":"docs","scope":"gate"}]}}}`)
	if problems := SectionProblems(good); len(problems.Sections()) != 0 {
		t.Fatalf("good: %v", problems.found)
	}
}

// What each consumer reads: a schema-6 file gives the globs of the sets it names, a schema-5 file
// its globs as written.
func TestConsumersReadTheGlobsOfTheSetsNamed(t *testing.T) {
	named := parsed(t, `{"jackstay_schema":6,"paths":{"sets":{"human":[".claude/settings.json","deploy/**"],"docs":["docs/**","*.md"],"home":["~/x/**"]}},`+
		`"land":{"autonomy":"prepare","human_paths":["human"]},"guard":{"level":"x","rules":{"rm-recursive":{"level":"warn","paths":["home","docs"]}}},`+
		`"test":{"selection":{"order":["gate"],"rules":[{"set":"docs","scope":"gate"}]}}}`)
	land, _ := named.Land()
	rules := named.SelectionRules()
	guard := named.GuardSection()
	exceptions := objectOf(objectOf(guard["rules"])["rm-recursive"])
	got := fmt.Sprint(land.HumanPaths, " ", rules, " ", exceptions["paths"], " ", exceptions["level"], " ", guard["level"])
	if want := "[.claude/settings.json deploy/**] [{docs [docs/** *.md] gate}] [~/x/** docs/** *.md] warn x"; got != want {
		t.Errorf("schema 6: %s, want %s", got, want)
	}
	if !rules[0].Matches("README.md") || rules[0].Matches("src/README.md") {
		t.Errorf("Matches: %v", rules[0])
	}
	if paths := objectOf(objectOf(named.Section("guard")["rules"])["rm-recursive"])["paths"]; fmt.Sprint(paths) != "[home docs]" {
		t.Errorf("GuardSection changed the file's own section: %v", paths)
	}
	written := parsed(t, `{"jackstay_schema":5,"land":{"autonomy":"prepare","human_paths":["deploy/**"]},`+
		`"guard":{"rules":{"rm-recursive":{"paths":["build/**"]}}},"test":{"selection":{"order":["gate"],"rules":[{"glob":"*.md","scope":"gate"}]}}}`)
	land, _ = written.Land()
	got = fmt.Sprint(land.HumanPaths, " ", written.SelectionRules(), " ", objectOf(objectOf(written.GuardSection()["rules"])["rm-recursive"])["paths"])
	if want := "[deploy/**] [{*.md [*.md] gate}] [build/**]"; got != want {
		t.Errorf("schema 5: %s, want %s", got, want)
	}
}

// A section that names path sets is left out of a partial load with `paths`, never read with its
// sets empty: an unrelated bad class in `paths` makes a valid selection rule unusable, said so.
func TestASetConsumerIsUnusableWithItsPaths(t *testing.T) {
	document := `{"jackstay_schema":6,"paths":{"classes":{"/abs":"disposable"},"sets":{"docs":["docs/**"]}},` +
		`"test":{"selection":{"order":["gate"],"rules":[{"set":"docs","scope":"gate"}]}},` +
		`"guard":{"rules":{"rm-recursive":{"paths":["docs"]}}},"land":{"autonomy":"prepare","human_paths":["docs"]}}`
	problems := SectionProblems(parsed(t, document))
	for _, section := range []string{"test", "guard", "land"} {
		if found := problems.Of(section); len(found) != 1 || !strings.Contains(found[0], "`"+section+"` names path sets, and `paths` cannot be used") {
			t.Errorf("%s: %v", section, found)
		}
	}
	fine := strings.Replace(document, `"/abs"`, `"dist"`, 1)
	if problems := SectionProblems(parsed(t, fine)); len(problems.Sections()) != 0 {
		t.Errorf("a usable paths section: %v", problems.found)
	}
}

// test.checks maps CI checks to path sets (schema 6): an unknown set is refused listing the known
// sets, a set with a `~/` glob is refused naming the set, a check naming no set is refused; below
// schema 6 the key names schema 6; the sets read are the check's.
func TestTestChecksNamePathSets(t *testing.T) {
	const sets = `"paths":{"sets":{"ci":[".github/**"],"go":["**/*.go"],"home":["~/x/**"]}}`
	checks := func(value string) string {
		return `{"jackstay_schema":6,` + sets + `,"test":{"checks":` + value + `}}`
	}
	cases := map[string]string{
		`{"build":["nope"]}`:  "`test.checks.build[0]` (\"nope\") names no set of `paths.sets` (the sets: `ci`, `go`, `home`)",
		`{"build":["home"]}`:  "`test.checks.build[0]` (\"home\") names a set with a `~/` glob, and `test.checks.build` judges",
		`{"build":[]}`:        "`test.checks.build` names no set",
		`{"":["ci"]}`:         "`test.checks` maps an empty check name",
		`{"build":"ci"}`:      "test.checks.build",
		`{"build":["ci", 1]}`: "test.checks.build",
	}
	for value, want := range cases {
		problems := SectionProblems(parsed(t, checks(value))).Of("test")
		if len(problems) != 1 || !strings.Contains(problems[0], want) {
			t.Errorf("%s: %v, want %q", value, problems, want)
		}
	}
	problems := SectionProblems(parsed(t, `{"jackstay_schema":5,"test":{"checks":{"build":["ci"]}}}`)).Of("")
	if len(problems) != 1 || !strings.Contains(problems[0], "`test.checks` need `\"jackstay_schema\": 6`") {
		t.Errorf("test.checks at 5: %v", problems)
	}
	// paths that cannot be used leave test out too, rather than read its sets as empty.
	if problems := SectionProblems(parsed(t, `{"jackstay_schema":6,"paths":{"sets":{"ci":["/x"]}},"test":{"checks":{"build":["ci"]}}}`)).Of("test"); len(problems) == 0 {
		t.Error("test.checks with unusable paths: no problem")
	}
	good := parsed(t, checks(`{"build (linux)":["go","ci"]}`))
	if problems := SectionProblems(good); len(problems.Sections()) != 0 {
		t.Fatalf("good checks: %v", problems.found)
	}
	found, mapped := good.CheckSets("build (linux)")
	if got := fmt.Sprint(found, mapped, good.CheckNames()); got != "[{go [**/*.go]} {ci [.github/**]}] true [build (linux)]" {
		t.Errorf("CheckSets: %s", got)
	}
	if _, mapped := good.CheckSets("lint"); mapped {
		t.Error("an unmapped check has sets")
	}
}
