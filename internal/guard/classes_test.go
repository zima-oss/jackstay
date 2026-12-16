package guard

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"

	"github.com/zima-oss/jackstay/internal/config"
)

// A recursive rm inside the project goes ahead only for a path its folder classes call disposable
// and inside which no more specific entry of another class could apply: salvage, keep and
// unclassified paths are refused, and so is a disposable folder that may hold a kept one. Outside the checkout of a schema-5 project no
// name counts: only temporary and cache folders go.
func TestTheGuardAllowsOnlyDisposableClasses(t *testing.T) {
	root := "/Users/someone/project"
	classes := config.Config{"jackstay_schema": json.Number("5"), "paths": map[string]any{"classes": map[string]any{
		"dist": "disposable", "out": "disposable", "web/.cache": "disposable", ".claude/**": "salvage", "vault/**": "keep",
		"dist/keep-me": "keep",
	}}}.PathClasses()
	decide := func(command, folder string) bool {
		decision := Decide(command, Settings{Folder: folder, Environ: map[string]string{"TMPDIR": "/var/folders/ab/cdef/T/"},
			Home: "/Users/someone", ProjectRoot: root, Classes: &classes, Git: NoGit{}, Deadline: testBudget})
		return !slices.Contains(decision.Rules(), "rm-recursive") && !slices.Contains(decision.Rules(), "find-delete")
	}
	for command, allowed := range map[string]bool{
		"rm -rf out":                           true,
		"rm -rf dist":                          false, // `dist/keep-me` is keep, and may be inside
		"rm -rf packages/app/dist":             true,  // `dist/keep-me` is anchored at the root
		"rm -rf web/.cache":                    true,
		"rm -rf other/.cache":                  false, // `web/.cache` is anchored at the root
		"rm -rf .claude/plans":                 false, // salvage
		"rm -rf vault":                         false, // keep
		"rm -rf dist/keep-me":                  false, // the more specific entry wins
		"rm -rf node_modules":                  false, // not in this project's classes
		"rm -rf src":                           false,
		"rm -rf /Users/someone/other/out":      false, // the project's names stop at its checkout
		"rm -rf /Users/someone/other/.build":   false, // schema 5: no names outside the checkout
		"rm -rf /var/folders/ab/cdef/T/x/dist": true,  // a temporary folder still goes
		`rm -rf "$UNKNOWN/out"`:                true,  // place unknown: the last name decides
		`rm -rf "$UNKNOWN/dist"`:               false, // a folder named dist may hold keep-me
		`rm -rf "$UNKNOWN/vault"`:              false,
		"find . -name out -type d -delete":     true,
		"find . -name dist -type d -delete":    false,
		"find . -name vault -type d -delete":   false,
	} {
		if got := decide(command, root); got != allowed {
			t.Errorf("%q: allowed %v, want %v", command, got, allowed)
		}
	}
}

// A file of schema 4 keeps its guard.regenerable names, with jackstay:legacy@1's classes.
func TestSchema4RegenerableNamesStayDisposable(t *testing.T) {
	root := "/Users/someone/project"
	guard := map[string]any{"regenerable": []any{"out-*"}}
	for command, allowed := range map[string]bool{
		"rm -rf out-debug":                   true,
		"rm -rf node_modules":                true,
		"rm -rf .claude":                     false, // salvage in legacy@1
		"rm -rf Sources":                     false,
		"rm -rf /Users/someone/other/target": true,  // legacy@1's names hold outside a schema-4 checkout
		"rm -rf /Users/someone/other/out-x":  false, // the project's own names do not
	} {
		decision := Decide(command, Settings{Folder: root, Home: "/Users/someone", ProjectRoot: root, Guard: guard,
			Git: NoGit{}, Deadline: testBudget})
		if got := !slices.Contains(decision.Rules(), "rm-recursive"); got != allowed {
			t.Errorf("%q: allowed %v, want %v", command, got, allowed)
		}
	}
}

// A jackstay.json whose classes cannot be established gives none: nothing is deleted by class,
// inside the project or outside it. Without a jackstay.json, jackstay:legacy@1's apply.
func TestNoClassesNoDeletionByClass(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "jackstay.json"), `{"jackstay_schema": 5, "extends": ["missing.json"]}`)
	classes, _, _, err := config.ClassesAt(root)
	if err == nil {
		t.Fatal("a missing layer gave classes")
	}
	for _, command := range []string{"rm -rf node_modules", "rm -rf /Users/someone/other/node_modules"} {
		decision := Decide(command, Settings{Folder: root, Home: "/Users/someone", ProjectRoot: root, Classes: &classes,
			Git: NoGit{}, Deadline: testBudget})
		if !slices.Contains(decision.Rules(), "rm-recursive") {
			t.Errorf("%q went ahead without classes", command)
		}
	}
	bare := t.TempDir()
	classes, _, _, err = config.ClassesAt(bare)
	if err != nil || !classes.Legacy || classes.Classes["node_modules"] != config.PathDisposable {
		t.Errorf("no jackstay.json: %+v %v", classes, err)
	}
}
