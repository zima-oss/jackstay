package adopt

import (
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/config"
)

// Adopt reads only the effective configuration and writes only a minimal local overlay: these
// tests hold it to that for values a project inherits through `extends`.

// effectiveLeaves are the leaves of a project's merged configuration, by dotted path, as JSON.
func effectiveLeaves(t *testing.T, root string) map[string]string {
	t.Helper()
	merged, _, err := config.ReadResolved(filepath.Join(root, config.Name))
	if err != nil {
		t.Fatal(err)
	}
	leaves := map[string]string{}
	var walk func(value any, path string)
	walk = func(value any, path string) {
		if object, ok := value.(map[string]any); ok && len(object) > 0 {
			for key, inner := range object {
				walk(inner, strings.TrimPrefix(path+"."+key, "."))
			}
			return
		}
		data, _ := json.Marshal(value)
		leaves[path] = string(data)
	}
	walk(map[string]any(merged), "")
	return leaves
}

// A profile that adds a layer giving land.checks and land.human_paths: the new section keeps them;
// only autonomy, a person's choice, and the keys no layer gives are written.
func TestALayerTheProfileAddsKeepsItsLandProtections(t *testing.T) {
	root := project(t, map[string]string{
		"jackstay.json": `{"jackstay_schema": 5, "project": "p"}`,
		"shared.json":   `{"land": {"checks": ["ci"], "human_paths": ["infra/**"]}}`,
	})
	options := landOptions(root, config.AutonomyPrepare)
	options.Version = "0.7.2"
	options.Profile = exampleProfile(t, root, `{"extends": ["shared.json"]}`, nil)
	apply(t, options)
	leaves := effectiveLeaves(t, root)
	if leaves["land.checks"] != `["ci"]` || leaves["land.human_paths"] != `["infra/**"]` || leaves["land.autonomy"] != `"prepare"` {
		t.Errorf("land in effect: checks %s, human_paths %s, autonomy %s", leaves["land.checks"], leaves["land.human_paths"], leaves["land.autonomy"])
	}
	own := mustParse(t, read(t, root, config.Name)).Section("land")
	if _, written := own["checks"]; written {
		t.Errorf("the file's own land shadows the layer's checks: %v", own)
	}
}

// An inherited profile is loaded, and an inherited digest is checked, whether the path is the
// project's own or inherited too.
func TestAnInheritedProfileIsLoadedAndItsDigestChecked(t *testing.T) {
	wrong := strings.Repeat("0", 64)
	for name, files := range map[string]map[string]string{
		"path and digest inherited": {
			"jackstay.json": `{"jackstay_schema": 5, "project": "p", "extends": ["base.json"]}`,
			"base.json":     `{"adopt": {"profile": "profiles/profile.json", "profile_sha256": "` + wrong + `"}}`,
		},
		"digest inherited": {
			"jackstay.json": `{"jackstay_schema": 5, "project": "p", "extends": ["base.json"], "adopt": {"profile": "profiles/profile.json"}}`,
			"base.json":     `{"adopt": {"profile_sha256": "` + wrong + `"}}`,
		},
	} {
		root := project(t, files)
		exampleProfile(t, root, `{}`, nil)
		options := optionsFor(root)
		options.Version = "0.7.2"
		if _, err := Make(options); err == nil || !strings.Contains(err.Error(), "SHA-256") {
			t.Errorf("%s: the digest was not checked: %v", name, err)
		}
	}
	root := project(t, map[string]string{
		"jackstay.json": `{"jackstay_schema": 5, "project": "p", "extends": ["base.json"]}`,
		"base.json":     `{"adopt": {"profile": "profiles/profile.json"}}`,
	})
	exampleProfile(t, root, `{}`, nil)
	options := optionsFor(root)
	options.Version = "0.7.2"
	made := plan(t, options)
	if made.ProfileName != "ours" || made.Profile != "profiles/profile.json" {
		t.Errorf("the inherited profile was not loaded: %q %q", made.ProfileName, made.Profile)
	}
}

// An inherited pin stays inherited without --pin; --pin moves it with a local value.
func TestAnInheritedPinMovesOnlyWithPin(t *testing.T) {
	files := map[string]string{
		"jackstay.json": `{"jackstay_schema": 5, "project": "p", "extends": ["base.json"]}`,
		"base.json":     `{"adopt": {"pin": "v0.7.1"}, "land": {"autonomy": "prepare"}}`,
	}
	root := project(t, files)
	options := landOptions(root, "")
	options.Version = "0.7.2"
	apply(t, options)
	if leaves := effectiveLeaves(t, root); leaves["adopt.pin"] != `"v0.7.1"` {
		t.Errorf("without --pin the pin in effect became %s", leaves["adopt.pin"])
	}
	if own := mustParse(t, read(t, root, config.Name)); own.Section("adopt") != nil {
		t.Errorf("without --pin the file got its own adopt: %v", own.Section("adopt"))
	}
	options.Pin = true
	apply(t, options)
	if leaves := effectiveLeaves(t, root); leaves["adopt.pin"] != `"v0.7.2"` {
		t.Errorf("--pin left the pin in effect at %s", leaves["adopt.pin"])
	}
}

// The property: for projects inheriting land, a profile and a pin, `adopt --apply` leaves the
// effective value of every inherited key as it was, unless a flag asked for a change.
func TestAdoptKeepsEveryInheritedValueUnlessAFlagAsks(t *testing.T) {
	base := `{"adopt": {"pin": "v0.7.1", "profile": "profiles/profile.json"},
		"land": {"host": "github", "autonomy": "merge-when-green", "method": "merge", "checks": ["ci", "lint"], "human_paths": ["infra/**"]},
		"review": {"use": ["codex"]}}`
	for _, fixture := range []struct {
		name    string
		own     string
		flags   func(*Options)
		changes []string // the inherited keys the flags ask to change
	}{
		{name: "all inherited", own: `{"jackstay_schema": 5, "project": "p", "extends": ["base.json"]}`},
		{name: "local autonomy", own: `{"jackstay_schema": 5, "project": "p", "extends": ["base.json"], "land": {"autonomy": "prepare"}}`},
		{name: "local checks", own: `{"jackstay_schema": 5, "project": "p", "extends": ["base.json"], "land": {"checks": ["ci"]}}`},
		{name: "--pin", own: `{"jackstay_schema": 5, "project": "p", "extends": ["base.json"]}`,
			flags: func(options *Options) { options.Pin = true }, changes: []string{"adopt.pin"}},
		{name: "--autonomy", own: `{"jackstay_schema": 5, "project": "p", "extends": ["base.json"]}`,
			flags: func(options *Options) { options.Autonomy = config.AutonomyPrepare }, changes: []string{"land.autonomy"}},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			root := project(t, map[string]string{config.Name: fixture.own, "base.json": base})
			exampleProfile(t, root, `{"land": {"method": "squash", "checks": []}, "review": {"use": ["claude-code"]}}`, nil)
			options := landOptions(root, "")
			options.Version = "0.7.2"
			if fixture.flags != nil {
				fixture.flags(&options)
			}
			before := effectiveLeaves(t, root)
			apply(t, options)
			after := effectiveLeaves(t, root)
			var moved []string
			for path, value := range before {
				if after[path] != value {
					moved = append(moved, path+": "+value+" -> "+after[path])
				}
			}
			sort.Strings(moved)
			for _, change := range fixture.changes {
				for index, line := range moved {
					if strings.HasPrefix(line, change+":") {
						moved = append(moved[:index], moved[index+1:]...)
						break
					}
				}
			}
			if len(moved) > 0 {
				t.Errorf("adopt moved inherited values: %v", moved)
			}
			for _, change := range fixture.changes {
				if before[change] == after[change] {
					t.Errorf("the flag did not change %s", change)
				}
			}
		})
	}
}
