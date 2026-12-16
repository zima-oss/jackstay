package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// writeFiles writes files (path: text) under a new folder and returns it.
func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	for name, text := range files {
		place := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(place), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(place, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// plain turns a merged configuration into ordinary JSON values, for comparing.
func plain(t *testing.T, value any) any {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestExtendsMergesLikeTsconfig(t *testing.T) {
	for _, row := range []struct {
		name    string
		files   map[string]string
		want    string
		origins map[string]string
	}{{
		name: "objects merge, lists and values replace, the file on top",
		files: map[string]string{
			"base.json": `{"test":{"timeout":60,"judge":"exit","expect":["a"]},"brief":{"max_age_hours":24}}`,
			Name:        `{"jackstay_schema":5,"extends":["base.json"],"test":{"timeout":90,"expect":["b"]}}`,
		},
		want: `{"jackstay_schema":5,"extends":["base.json"],"test":{"timeout":90,"judge":"exit","expect":["b"]},"brief":{"max_age_hours":24}}`,
		origins: map[string]string{"test.timeout": Name, "test.judge": "base.json", "test.expect": Name,
			"brief.max_age_hours": "base.json", "jackstay_schema": Name, "extends": Name},
	}, {
		name: "in order: a later entry replaces an earlier one",
		files: map[string]string{
			"one.json": `{"test":{"timeout":1}}`,
			"two.json": `{"test":{"timeout":2}}`,
			Name:       `{"jackstay_schema":5,"extends":["one.json","two.json"]}`,
		},
		want:    `{"jackstay_schema":5,"extends":["one.json","two.json"],"test":{"timeout":2}}`,
		origins: map[string]string{"test.timeout": "two.json", "jackstay_schema": Name, "extends": Name},
	}, {
		name: "a local file extends in turn, relative to itself; its own file keys are not taken",
		files: map[string]string{
			"shared/base.json":   `{"jackstay_schema":2,"project":"other","extends":["deeper.json"],"test":{"judge":"steps"}}`,
			"shared/deeper.json": `{"test":{"judge":"exit","timeout":5}}`,
			Name:                 `{"jackstay_schema":5,"project":"mine","extends":["shared/base.json"]}`,
		},
		want: `{"jackstay_schema":5,"project":"mine","extends":["shared/base.json"],"test":{"judge":"steps","timeout":5}}`,
		origins: map[string]string{"test.judge": "shared/base.json", "test.timeout": "shared/deeper.json",
			"jackstay_schema": Name, "project": Name, "extends": Name},
	}, {
		name: "presets' classes merge entry by entry; the file overrides one",
		files: map[string]string{
			Name: `{"jackstay_schema":5,"extends":["jackstay:build/node@1","jackstay:os/macos@1"],"paths":{"classes":{"dist":"disposable","node_modules":"keep"},"salvage_limit_mb":50}}`,
		},
		want: `{"jackstay_schema":5,"extends":["jackstay:build/node@1","jackstay:os/macos@1"],"paths":{"classes":{"node_modules":"keep",".DS_Store":"disposable","dist":"disposable"},"salvage_limit_mb":50}}`,
		origins: map[string]string{"paths.classes.node_modules": Name, "paths.classes..DS_Store": "jackstay:os/macos@1",
			"paths.classes.dist": Name, "paths.salvage_limit_mb": Name, "jackstay_schema": Name, "extends": Name},
	}, {
		name: "an empty object keeps what it lays over; one filled in loses its empty origin",
		files: map[string]string{
			"base.json":  `{"chat":{"enabled":true,"codex_bridge":{}},"brief":{}}`,
			"other.json": `{"chat":{"codex_bridge":{"enabled":true}}}`,
			Name:         `{"jackstay_schema":5,"extends":["base.json","other.json"],"chat":{},"brief":{}}`,
		},
		want: `{"jackstay_schema":5,"extends":["base.json","other.json"],"chat":{"enabled":true,"codex_bridge":{"enabled":true}},"brief":{}}`,
		origins: map[string]string{"chat.enabled": "base.json", "chat.codex_bridge.enabled": "other.json", "brief": "base.json",
			"jackstay_schema": Name, "extends": Name},
	}, {
		name: "a diamond is no cycle",
		files: map[string]string{
			"a.json":    `{"extends":["base.json"]}`,
			"b.json":    `{"extends":["base.json"]}`,
			"base.json": `{"brief":{"max_age_hours":2}}`,
			Name:        `{"jackstay_schema":5,"extends":["a.json","b.json"]}`,
		},
		want:    `{"jackstay_schema":5,"extends":["a.json","b.json"],"brief":{"max_age_hours":2}}`,
		origins: map[string]string{"brief.max_age_hours": "base.json", "jackstay_schema": Name, "extends": Name},
	}, {
		name:    "a file of schema 4 is read as written",
		files:   map[string]string{Name: `{"jackstay_schema":4,"extends":["missing.json"]}`},
		want:    `{"jackstay_schema":4,"extends":["missing.json"]}`,
		origins: map[string]string{"jackstay_schema": Name, "extends": Name},
	}} {
		t.Run(row.name, func(t *testing.T) {
			root := writeFiles(t, row.files)
			merged, origins, err := ReadResolved(filepath.Join(root, Name))
			if err != nil {
				t.Fatal(err)
			}
			var want any
			if err := json.Unmarshal([]byte(row.want), &want); err != nil {
				t.Fatal(err)
			}
			if got := plain(t, merged); !reflect.DeepEqual(got, want) {
				t.Errorf("merged %v, want %v", got, want)
			}
			if !reflect.DeepEqual(map[string]string(origins), row.origins) {
				t.Errorf("origins %v, want %v", origins, row.origins)
			}
		})
	}
}

func TestExtendsRefusesWhatItCannotRead(t *testing.T) {
	for _, row := range []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"an unknown preset", map[string]string{Name: `{"jackstay_schema":5,"extends":["jackstay:build/cobol@1"]}`},
			"`extends[0]` (\"jackstay:build/cobol@1\"): no preset jackstay:build/cobol@1"},
		{"a malformed preset name", map[string]string{Name: `{"jackstay_schema":5,"extends":["jackstay:node"]}`},
			"is not a preset's name"},
		{"a missing file", map[string]string{Name: `{"jackstay_schema":5,"extends":["nowhere.json"]}`},
			"`extends[0]` (\"nowhere.json\"): no such file"},
		{"an absolute path", map[string]string{Name: `{"jackstay_schema":5,"extends":["/etc/base.json"]}`},
			"must be a preset (`jackstay:GROUP/NAME@N`) or a path relative to the file that names it"},
		{"a path out of the project", map[string]string{Name: `{"jackstay_schema":5,"extends":["../base.json"]}`},
			"`extends[0]` (\"../base.json\"): leaves the folder of jackstay.json"},
		{"an entry that is not a string", map[string]string{Name: `{"jackstay_schema":5,"extends":[3]}`},
			"`extends[0]` (\"\"): names nothing"},
		{"a cycle", map[string]string{
			"a.json": `{"extends":["sub/b.json"]}`, "sub/b.json": `{"extends":["../a.json"]}`,
			Name: `{"jackstay_schema":5,"extends":["a.json"]}`}, "a cycle: jackstay.json → a.json → sub/b.json → a.json"},
		{"a file that extends the project's own", map[string]string{
			"a.json": `{"extends":["jackstay.json"]}`, Name: `{"jackstay_schema":5,"extends":["a.json"]}`},
			"a cycle: jackstay.json → a.json → jackstay.json"},
		{"an unknown key in an extended file", map[string]string{
			"a.json": `{"tset":{}}`, Name: `{"jackstay_schema":5,"extends":["a.json"]}`}, "a.json: unknown key `tset`"},
		{"an extended file that is not JSON", map[string]string{
			"a.json": `{`, Name: `{"jackstay_schema":5,"extends":["a.json"]}`}, "`extends[0]` (\"a.json\"): "},
	} {
		t.Run(row.name, func(t *testing.T) {
			root := writeFiles(t, row.files)
			_, _, err := Load(root, nil)
			if err == nil || !strings.Contains(err.Error(), row.want) {
				t.Errorf("Load: %v, want %q", err, row.want)
			}
		})
	}
}

// Load gives every consumer the merged file, judged whole.
func TestLoadReturnsTheMergedFile(t *testing.T) {
	root := writeFiles(t, map[string]string{
		"base.json": `{"brief":{"max_age_hours":3},"paths":{"classes":{"config/.env":"disposable"}}}`,
		Name:        `{"jackstay_schema":5,"extends":["base.json","jackstay:agents/omc@1"]}`,
	})
	_, loaded, err := Load(root, []string{"brief"})
	if err != nil {
		t.Fatal(err)
	}
	if BriefMaxAge(loaded.Section("brief")).Hours() != 3 || loaded.Section("paths") != nil {
		t.Errorf("loaded %v (the unusable paths section is left out)", loaded)
	}
	if _, _, err := Load(root, nil); err == nil || !strings.Contains(err.Error(), "`paths.classes` entry \"config/.env\" (\"disposable\"): could cover an `.env` file") {
		t.Errorf("the merged paths section: %v", err)
	}
}

func TestSchema5KeysAndTheGuardsRegenerableList(t *testing.T) {
	for document, key := range map[string]string{
		`{"jackstay_schema":4,"extends":["jackstay:os/macos@1"]}`:         "extends",
		`{"jackstay_schema":4,"paths":{"classes":{"dist":"disposable"}}}`: "paths",
		`{"jackstay_schema":3,"worktrees":{"dir":"../trees"}}`:            "worktrees",
	} {
		parsed, err := Parse([]byte(document))
		if err != nil {
			t.Fatal(err)
		}
		problems := strings.Join(SectionProblems(parsed).Of(""), "; ")
		want := "`" + key + "` need `\"jackstay_schema\": 5` (jackstay " + Schema5Release + " or later; older ones refuse the file)"
		if !strings.Contains(problems, want) {
			t.Errorf("%s: %q, want %q", document, problems, want)
		}
		parsed["jackstay_schema"] = json.Number("5")
		if problems := SectionProblems(parsed); len(problems.Sections()) != 0 {
			t.Errorf("%s with schema 5: %v", document, problems)
		}
	}
	parsed, err := Parse([]byte(`{"jackstay_schema":5,"guard":{"regenerable":["dist"]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if problems := strings.Join(SectionProblems(parsed).Of("guard"), "; "); problems !=
		"`guard.regenerable` is not read in schema 5: give each name `\"disposable\"` in `paths.classes`" {
		t.Errorf("guard.regenerable in schema 5: %q", problems)
	}
	parsed["jackstay_schema"] = json.Number("4")
	if problems := SectionProblems(parsed); len(problems.Sections()) != 0 {
		t.Errorf("guard.regenerable in schema 4: %v", problems)
	}
	for document, want := range map[string]string{
		`{"jackstay_schema":5,"worktrees":{"dir":"/srv/trees"}}`:                 "`worktrees.dir` must be a folder relative to the main checkout",
		`{"jackstay_schema":5,"worktrees":{"dir":"."}}`:                          "`worktrees.dir` must be a folder relative to the main checkout",
		`{"jackstay_schema":5,"paths":{"classes":{"*":"salvage"}}}`:              "`paths.classes` entry \"*\" (\"salvage\"): would match nearly every name",
		`{"jackstay_schema":5,"paths":{"classes":{"dist":"gone"}}}`:              "`paths.classes` entry \"dist\" (\"gone\"): must be \"disposable\", \"salvage\" or \"keep\"",
		`{"jackstay_schema":5,"paths":{"classes":{"web/**":"disposable"}}}`:      "could cover an `.env` file",
		`{"jackstay_schema":5,"paths":{"salvage_limit_mb":0}}`:                   "`paths.salvage_limit_mb` must be between 1 and",
		`{"jackstay_schema":5,"extends":["jackstay:build/cobol@1"]}`:             "no preset jackstay:build/cobol@1",
		`{"jackstay_schema":5,"extends":"jackstay:os/macos@1"}`:                  "`extends` must be a list",
		`{"jackstay_schema":5,"paths":{"classes":{"web/**/.cache/":"keep"}}}`:    "ends with `/`",
		`{"jackstay_schema":5,"paths":{"classes":{"/web/node_modules":"keep"}}}`: "starts with `/`",
	} {
		parsed, err := Parse([]byte(document))
		if err != nil {
			t.Fatal(err)
		}
		var all []string
		problems := SectionProblems(parsed)
		for _, section := range problems.Sections() {
			all = append(all, problems.Of(section)...)
		}
		if !strings.Contains(strings.Join(all, "; "), want) {
			t.Errorf("%s: %q, want %q", document, all, want)
		}
	}
}

func TestMatchPath(t *testing.T) {
	for _, row := range []struct {
		entry, path string
		want        bool
	}{
		{"node_modules", "node_modules", true},
		{"node_modules", "web/app/node_modules/react/index.js", true},
		{"node_modules", "web/node_modules_old/x", false},
		{"[!.]*.egg-info", "src/pkg.egg-info/PKG-INFO", true},
		{".omc/state", ".omc/state", true},
		{".omc/state", ".omc/state/sessions/x.json", true},
		{".omc/state", "sub/.omc/state/x.json", false},
		{".omc/state", ".omc/plans/a.md", false},
		{".claude/**", ".claude", true},
		{".claude/**", ".claude/worktrees/x/file", true},
		{"web/*/dist", "web/app/dist/main.js", true},
		{"web/*/dist", "web/app/sub/dist/main.js", false},
		{"web/**/dist", "web/dist", true},
		{"web/**/dist", "web/a/b/c/dist/x", true},
		{"web/**/dist", "other/dist", false},
		{"**/coverage", "a/b/coverage/index.html", true},
		{"build/out?", "build/out1/x", true},
		{"*", "anything", false}, // not usable, so it covers nothing
		{"node_modules", "", false},
	} {
		if got := MatchPath(row.entry, row.path); got != row.want {
			t.Errorf("MatchPath(%q, %q) = %v, want %v", row.entry, row.path, got, row.want)
		}
	}
}

func TestPathEntryProblem(t *testing.T) {
	for entry, usable := range map[string]bool{
		"node_modules": true, ".DS_Store": true, "[!.]*.egg-info": true, ".omc/state": true, ".codex/**": true,
		"web/**/dist": true, "**/coverage": true, "build/*": true,
		"": false, " dist": false, "*": false, "**": false, "?*": false, "*/*": false, "**/*": false, "*.*": false,
		"x": false, "src": false, "Sources": false,
		"[": false, "a/[/b": false, "a/../b": false, "a//b": false, "a/b**": false, ".": false,
	} {
		problem := PathEntryProblem(entry)
		if (problem == "") != usable {
			t.Errorf("PathEntryProblem(%q) = %q, want usable %v", entry, problem, usable)
		}
	}
}

// A disposable entry never matches an `.env` file, at any depth or with any suffix; salvage and
// keep may cover a folder that holds one.
func TestADisposableEntryNeverMatchesASecret(t *testing.T) {
	for entry, secret := range map[string]bool{
		"node_modules": false, ".omc/state": false, "web/**/dist": false, "[!.]*.egg-info": false, ".cc-writes": false,
		"*.egg-info": true, // `.env.egg-info` is of the family
		".env":       true, ".env*": true, ".env.*": true, "*.local": true, ".e?v": true, "web/.env": true, "web/.env.staging": true,
		"**/.env*": true, "a/b/c/.env.production": true, "build/*": true, ".codex/**": true, "web/*/.env?*": true,
		// Not from a sample list: any name of the family `.env`, `.env.<anything>`.
		".env.development": true, "web/.env.preview": true, ".e*": true, ".env?x": true, "[.]env*": true, ".en[v]": true,
		`\.env`: true, ".env.[!a]*": true, "[^a].env": false, ".env.x[!/]": true,
		".environment": false, "env": false, ".envrc": false, ".en": false, "x.env": false, ".env[a-z]": false,
	} {
		problem := PathClassProblem(entry, PathDisposable)
		if got := problem != ""; got != secret {
			t.Errorf("PathClassProblem(%q, disposable) = %q, want refused %v", entry, problem, secret)
		}
		if secret && PathEntryProblem(entry) == "" {
			if problem := PathClassProblem(entry, PathSalvage); problem != "" {
				t.Errorf("PathClassProblem(%q, salvage) = %q", entry, problem)
			}
		}
	}
	for _, probe := range []string{".env", "web/.env", "a/b/c/.env.staging", "config/.env.local"} {
		for _, entry := range []string{".env*", "**/.env*", "web/*", "*/.env.*"} {
			if MatchPath(entry, probe) && PathClassProblem(entry, PathDisposable) == "" {
				t.Errorf("disposable %q matches %q and is allowed", entry, probe)
			}
		}
	}
}

// globCanMatchSecret is exact for the glob's own syntax.
func TestGlobCanMatchSecret(t *testing.T) {
	for pattern, want := range map[string]bool{
		".env": true, ".env.": true, ".env.a.b": true, "?env": true, "????": true, "???": false, "?????": true, "[!.]*": false,
		"*": true, "[.][e][n][v]": true, "[!.]env": false, ".[a-m]nv": true, ".[f-z]nv": false, "*v": true, "*.v": true, "[!.]*.v": false,
		".env.*": true, "*.local": true, "*.env": true, "[": false,
	} {
		if got := globCanMatchSecret(pattern); got != want {
			t.Errorf("%q: %v, want %v", pattern, got, want)
		}
	}
}

func TestPathClasses(t *testing.T) {
	classes := PathClasses{Classes: map[string]string{
		".omc/state": PathDisposable, "node_modules": PathDisposable, ".omc/**": PathSalvage,
		"web/node_modules": PathKeep, "dist": PathDisposable, "**/dist": PathSalvage,
	}}
	for relative, want := range map[string][2]string{
		".omc/state/x":           {PathDisposable, ".omc/state"},
		".omc/plans/p.md":        {PathSalvage, ".omc/**"},
		"app/node_modules/x":     {PathDisposable, "node_modules"},
		"web/node_modules/react": {PathKeep, "web/node_modules"},
		"lib/dist/x.js":          {PathSalvage, "**/dist"},
		"README.md":              {"", ""},
	} {
		class, entry := classes.Class(relative)
		if class != want[0] || entry != want[1] {
			t.Errorf("Class(%q) = %q %q, want %v", relative, class, entry, want)
		}
	}
	old, err := Parse([]byte(`{"jackstay_schema":4,"guard":{"regenerable":["dist","*"]}}`))
	if err != nil {
		t.Fatal(err)
	}
	legacy := old.PathClasses()
	if legacy.Classes["dist"] != PathDisposable || legacy.Classes["*"] != "" ||
		legacy.Classes[".omc/state"] != PathDisposable || legacy.Classes[".claude/**"] != PathSalvage ||
		legacy.SalvageLimitMB != SalvageLimitMB {
		t.Errorf("a schema-4 file's classes: %+v", legacy)
	}
	for relative, want := range map[string]string{".claude/.cc-writes/x": PathDisposable, ".claude/plans/p.md": PathSalvage,
		".omc/sessions/s": PathDisposable, ".omc/handoffs/h.md": PathSalvage, "web/node_modules/x": PathDisposable} {
		if class, _ := legacy.Class(relative); class != want {
			t.Errorf("legacy@1 classes %s as %q, want %q", relative, class, want)
		}
	}
	fresh, err := Parse([]byte(`{"jackstay_schema":5,"paths":{"classes":{"dist":"disposable",".env":"disposable"},"salvage_limit_mb":5}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := fresh.PathClasses(); !reflect.DeepEqual(got, PathClasses{Classes: map[string]string{"dist": PathDisposable}, SalvageLimitMB: 5}) {
		t.Errorf("a schema-5 file's classes: %+v", got)
	}
}

func TestPresetsAreValid(t *testing.T) {
	names := PresetNames()
	for _, want := range []string{"agents/claude@1", "agents/codex@1", "agents/cursor@1", "agents/omc@1", "agents/omx@1",
		"build/jvm@1", "build/node@1", "build/python@1", "build/rust@1", "build/swift@1", "legacy@1", "os/macos@1"} {
		if !slices.Contains(names, want) {
			t.Errorf("no preset %s among %v", want, names)
		}
	}
	for _, name := range names {
		parsed, err := presetConfig(name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(parsed) != 1 || parsed["paths"] == nil {
			t.Errorf("%s holds more than paths: %v", name, parsed)
		}
		parsed["jackstay_schema"] = json.Number("5")
		problems := SectionProblems(parsed)
		for _, section := range problems.Sections() {
			t.Errorf("%s: %v", name, problems.Of(section))
		}
	}
	legacy, err := presetConfig(LegacyPreset)
	if err != nil {
		t.Fatal(err)
	}
	classes := objectOf(objectOf(legacy["paths"])["classes"])
	for _, entry := range []string{".build", "DerivedData", "node_modules", "__pycache__", ".pytest_cache", ".mypy_cache",
		".ruff_cache", ".tox", ".venv", "venv", "htmlcov", "[!.]*.egg-info", "target", ".gradle", ".cc-writes", ".DS_Store",
		".omc/state", ".omc/logs", ".omc/sessions", ".omx/state", ".omx/logs", ".omx/sessions"} {
		if classes[entry] != PathDisposable {
			t.Errorf("legacy@1 lacks %s", entry)
		}
	}
	if _, err := Preset("jackstay:" + LegacyPreset); err != nil {
		t.Errorf("a preset named with its prefix: %v", err)
	}
}

// A keep or salvage entry that can match a path at or below a disposable one is refused, judged on
// what the patterns can match; the reverse nesting is fine, and so is every preset, alone with
// jackstay:legacy@1 and all together.
func TestNestedClassesAreRefused(t *testing.T) {
	for _, pair := range []struct {
		disposable, other string
		refused           bool
	}{
		{"dist", "dist/keep-me", true},
		{"dist", "*/notes", true},
		{"dist", "**/notes", true},
		{"dist", "d?st/notes", true},
		{"dist", "notes", true}, // a name can be below any disposable name
		{"node_modules", "**/node_modules/x", true},
		{"node_modules", "web/node_modules", true},
		{"[!.]*.egg-info", "pkg.egg-info", true},
		{"[!.]*.egg-info", "lib/*/notes", true},
		{"[!.]*.egg-info", "lib/pkg.egg-info/notes", true},
		{"out/**", "out/keep", true},
		{"web/cache", "web/cache/x", true},
		{".omc/state", ".omc/**", false},
		{"[!.]*.egg-info", ".claude/**", false},
		{"[!.]*.egg-info", ".omc/plans", false},
		{"dist", "web/notes", false},
		{"dist", "distribution/notes", false},
		{"web/cache", "web/other", false},
		{"web/cache", "cache", false},
	} {
		for _, class := range []string{PathKeep, PathSalvage} {
			classes := map[string]any{pair.disposable: PathDisposable, pair.other: class}
			if got := len(nestedClassProblems(classes)) > 0; got != pair.refused {
				t.Errorf("%s disposable, %s %s: refused %v, want %v", pair.disposable, pair.other, class, got, pair.refused)
			}
		}
	}
	parsed, err := Parse([]byte(`{"jackstay_schema":5,"paths":{"classes":{"dist":"disposable","dist/keep-me":"keep"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if found := SectionProblems(parsed).Of("paths"); len(found) != 1 || !strings.Contains(found[0], "at or below the disposable entry") {
		t.Errorf("jst check on a keep entry inside a disposable one: %v", found)
	}
	classesOf := func(names ...string) map[string]any {
		merged := map[string]any{}
		for _, name := range names {
			parsed, err := presetConfig(name)
			if err != nil {
				t.Fatal(err)
			}
			for entry, class := range objectOf(objectOf(parsed["paths"])["classes"]) {
				merged[entry] = class
			}
		}
		return merged
	}
	for _, name := range PresetNames() {
		if found := nestedClassProblems(classesOf(name, LegacyPreset)); len(found) > 0 {
			t.Errorf("%s with %s: %v", name, LegacyPreset, found)
		}
	}
	if found := nestedClassProblems(classesOf(PresetNames()...)); len(found) > 0 {
		t.Errorf("the presets together: %v", found)
	}
}

// Uniform says whether an entry of another class could apply inside a folder.
func TestUniform(t *testing.T) {
	classes := PathClasses{Classes: map[string]string{
		"dist": PathDisposable, "dist/keep-me": PathKeep, ".claude/**": PathSalvage, ".claude/.cc-writes": PathDisposable,
		"out": PathDisposable, "**/secret": PathKeep,
	}}
	for folder, want := range map[string]bool{
		"dist": false, "web/dist": false, // `**/secret` could be inside either
		".claude/.cc-writes": false, ".claude": false,
	} {
		if got := classes.Uniform(folder); got != want {
			t.Errorf("Uniform(%q) = %v, want %v", folder, got, want)
		}
	}
	delete(classes.Classes, "**/secret")
	for folder, want := range map[string]bool{"dist": false, "web/dist": true, ".claude/.cc-writes": true, ".claude": false, "out": true} {
		if got := classes.Uniform(folder); got != want {
			t.Errorf("without **/secret, Uniform(%q) = %v, want %v", folder, got, want)
		}
	}
}

// Replacing a value forgets the origins of its own leaves only: a key with a dot in it is one key.
func TestOriginsFollowKeysNotDots(t *testing.T) {
	files := map[string]string{"base.json": `{"paths": {"classes": {"dist": "disposable", "dist.cache": "disposable"}}}`}
	read := func(relative string) ([]byte, bool, error) {
		text, ok := files[relative]
		return []byte(text), ok, nil
	}
	_, origins, err := ResolveData([]byte(`{"jackstay_schema": 5, "extends": ["base.json"], "paths": {"classes": {"dist": "keep"}}}`), read)
	if err != nil {
		t.Fatal(err)
	}
	if origins["paths.classes.dist.cache"] != "base.json" || origins["paths.classes.dist"] != Name {
		t.Errorf("origins %v", origins)
	}
}
