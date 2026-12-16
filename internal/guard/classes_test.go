package guard

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"

	"github.com/zima-oss/jackstay/internal/config"
)

// allowedWith says whether a recursive deletion goes ahead in a project at /Users/someone/project
// with these settings.
func allowedWith(t *testing.T, command string, guard map[string]any, classes *config.PathClasses) bool {
	t.Helper()
	root := "/Users/someone/project"
	decision := Decide(command, Settings{Folder: root, Home: "/Users/someone", ProjectRoot: root, Guard: guard, Classes: classes,
		Git: NoGit{}, Deadline: testBudget})
	return !slices.Contains(decision.Rules(), "rm-recursive") && !slices.Contains(decision.Rules(), "find-delete")
}

// The guard's regenerable names are the names schema 5's paths.classes call disposable, its
// `extends` applied; entries with `/` are not read by the guard.
func TestSchema5RegenerableNamesComeFromTheClasses(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "jackstay.json"), `{"jackstay_schema": 5, "project": "p", "extends": ["jackstay:build/node@1", "base.json"],
		"paths": {"classes": {"out": "disposable", "web/cache": "disposable", "docs/vault": "keep"}}}`)
	write(t, filepath.Join(root, "base.json"), `{"paths": {"classes": {"[!.]*.egg-info": "disposable"}}}`)
	classes, _, _, err := config.ClassesAt(root)
	if err != nil {
		t.Fatal(err)
	}
	for command, allowed := range map[string]bool{
		"rm -rf node_modules": true, // from the preset
		"rm -rf a/b/out":      true, // a name, at any depth
		"rm -rf pkg.egg-info": true, // from base.json
		"find . -name '[!.]*.egg-info' -exec rm -rf {} +": true,
		"rm -rf /Users/someone/other/out":                 true,  // names hold outside the checkout, as before
		"rm -rf web/cache":                                false, // an entry with `/`: not the guard's
		"rm -rf docs/vault":                               false,
		"rm -rf .build":                                   false, // not in this project's classes
	} {
		if got := allowedWith(t, command, nil, &classes); got != allowed {
			t.Errorf("%q: allowed %v, want %v", command, got, allowed)
		}
	}
}

// A file of schema 4 keeps jackstay:legacy@1's names, and its guard.regenerable names strictly
// inside the checkout.
func TestSchema4RegenerableNamesStayDisposable(t *testing.T) {
	guard := map[string]any{"regenerable": []any{"out-*"}}
	classes := config.Config{"jackstay_schema": json.Number("4"), "guard": guard}.PathClasses()
	for command, allowed := range map[string]bool{
		"rm -rf out-debug":                   true,
		"rm -rf node_modules":                true,
		"rm -rf pkg.egg-info":                true,
		"rm -rf .claude":                     false,
		"rm -rf Sources":                     false,
		"rm -rf /Users/someone/other/target": true,  // legacy@1's names hold anywhere
		"rm -rf /Users/someone/other/out-x":  false, // the project's own names do not
	} {
		if got := allowedWith(t, command, guard, &classes); got != allowed {
			t.Errorf("%q: allowed %v, want %v", command, got, allowed)
		}
	}
}

// A jackstay.json whose classes cannot be established gives no names; without a jackstay.json,
// jackstay:legacy@1's apply.
func TestNoClassesNoNames(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "jackstay.json"), `{"jackstay_schema": 5, "extends": ["missing.json"]}`)
	classes, _, _, err := config.ClassesAt(root)
	if err == nil {
		t.Fatal("a missing layer gave classes")
	}
	for _, command := range []string{"rm -rf node_modules", "rm -rf /Users/someone/other/node_modules"} {
		if allowedWith(t, command, nil, &classes) {
			t.Errorf("%q went ahead without classes", command)
		}
	}
	classes, _, _, err = config.ClassesAt(t.TempDir())
	if err != nil || !classes.Legacy || !allowedWith(t, "rm -rf node_modules", nil, &classes) {
		t.Errorf("no jackstay.json: %+v %v", classes, err)
	}
}

// Inside a checkout a disposable name counts only strictly below its root: a checkout kept under a
// folder of that name is not regenerable as a whole. Outside any checkout the names hold as before.
func TestADisposableNameAboveTheCheckoutDoesNotCount(t *testing.T) {
	root := "/Users/someone/build/project"
	classes := config.Config{"jackstay_schema": json.Number("5"),
		"paths": map[string]any{"classes": map[string]any{"build": "disposable"}}}.PathClasses()
	for command, allowed := range map[string]bool{
		"rm -rf src":                    false,
		"rm -rf build":                  true,
		"rm -rf web/build/x":            true,
		"rm -rf /Users/someone/build":   false, // the checkout's parent
		"rm -rf /Users/someone/x/build": true,  // outside the checkout, as before
	} {
		decision := Decide(command, Settings{Folder: root, Home: "/Users/someone", ProjectRoot: root, Classes: &classes,
			Git: NoGit{}, Deadline: testBudget})
		if got := !slices.Contains(decision.Rules(), "rm-recursive"); got != allowed {
			t.Errorf("%q: allowed %v, want %v", command, got, allowed)
		}
	}
	decision := Decide("rm -rf src", Settings{Folder: root, Home: "/Users/someone", Classes: &classes, Git: NoGit{}, Deadline: testBudget})
	if slices.Contains(decision.Rules(), "rm-recursive") {
		t.Error("outside any checkout a name above the path no longer counts")
	}
}
