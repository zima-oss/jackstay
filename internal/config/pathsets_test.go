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
