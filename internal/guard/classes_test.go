package guard

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/zima-oss/jackstay/internal/config"
)

// A recursive rm inside the project goes ahead only for a path its folder classes call disposable:
// salvage, keep and unclassified paths are refused. Outside the checkout of a schema-5 project no
// name counts: only temporary and cache folders go.
func TestTheGuardAllowsOnlyDisposableClasses(t *testing.T) {
	root := "/Users/someone/project"
	classes := config.Config{"jackstay_schema": json.Number("5"), "paths": map[string]any{"classes": map[string]any{
		"dist": "disposable", "web/.cache": "disposable", ".claude/**": "salvage", "vault": "keep",
		"dist/keep-me": "keep",
	}}}.PathClasses()
	decide := func(command, folder string) bool {
		decision := Decide(command, Settings{Folder: folder, Environ: map[string]string{"TMPDIR": "/var/folders/ab/cdef/T/"},
			Home: "/Users/someone", ProjectRoot: root, Classes: &classes, Git: NoGit{}, Deadline: testBudget})
		return !slices.Contains(decision.Rules(), "rm-recursive") && !slices.Contains(decision.Rules(), "find-delete")
	}
	for command, allowed := range map[string]bool{
		"rm -rf dist":                          true,
		"rm -rf packages/app/dist":             true,
		"rm -rf web/.cache":                    true,
		"rm -rf other/.cache":                  false, // `web/.cache` is anchored at the root
		"rm -rf .claude/plans":                 false, // salvage
		"rm -rf vault":                         false, // keep
		"rm -rf dist/keep-me":                  false, // the more specific entry wins
		"rm -rf node_modules":                  false, // not in this project's classes
		"rm -rf src":                           false,
		"rm -rf /Users/someone/other/dist":     false, // the project's names stop at its checkout
		"rm -rf /Users/someone/other/.build":   false, // schema 5: no names outside the checkout
		"rm -rf /var/folders/ab/cdef/T/x/dist": true,  // a temporary folder still goes
		`rm -rf "$UNKNOWN/dist"`:               true,  // place unknown: the last name decides
		`rm -rf "$UNKNOWN/vault"`:              false,
		"find . -name dist -type d -delete":    true,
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
