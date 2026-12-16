package adopt

import (
	"encoding/json"
	"path/filepath"
	"slices"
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

// A profile that moves a schema-4 file to schema 5 with its own `extends`: the layer is resolved
// before the profile's other defaults are judged, so its land.checks and its pin stand.
func TestALayerAddedWithTheMoveToSchema5IsResolvedFirst(t *testing.T) {
	root := project(t, map[string]string{
		"jackstay.json": `{"jackstay_schema": 4, "project": "p", "land": {"autonomy": "prepare"}}`,
		"shared.json":   `{"land": {"checks": ["ci"]}, "adopt": {"pin": "v0.7.2"}}`,
	})
	options := landOptions(root, "")
	options.Version = "0.7.3"
	options.Profile = exampleProfile(t, root, `{"extends": ["shared.json"], "land": {"checks": []}}`, nil)
	apply(t, options)
	leaves := effectiveLeaves(t, root)
	if leaves["jackstay_schema"] != "5" || leaves["land.checks"] != `["ci"]` || leaves["adopt.pin"] != `"v0.7.2"` {
		t.Errorf("schema %s, land.checks %s, adopt.pin %s", leaves["jackstay_schema"], leaves["land.checks"], leaves["adopt.pin"])
	}
	own := mustParse(t, read(t, root, config.Name))
	if _, written := own.Section("land")["checks"]; written {
		t.Errorf("the file's own land shadows the layer: %v", own.Section("land"))
	}
	if _, written := own.Section("adopt")["pin"]; written {
		t.Errorf("the file got its own pin: %v", own.Section("adopt"))
	}
}

// --chat off over an inherited chat turns off every integration enabled in effect, so the file
// stays valid.
func TestChatOffOverAnInheritedChatTurnsItsIntegrationsOff(t *testing.T) {
	root := project(t, map[string]string{
		"jackstay.json": `{"jackstay_schema": 5, "project": "p", "extends": ["base.json"]}`,
		"base.json":     `{"chat": {"enabled": true, "codex_bridge": {"enabled": true}, "claude_code": {"enabled": true}}}`,
	})
	options := optionsFor(root)
	options.Version = "0.7.2"
	options.Answers = map[string]string{"chat": "off"}
	apply(t, options)
	leaves := effectiveLeaves(t, root)
	for _, key := range []string{"chat.enabled", "chat.codex_bridge.enabled", "chat.claude_code.enabled"} {
		if leaves[key] != "false" {
			t.Errorf("%s in effect is %s", key, leaves[key])
		}
	}
}

// An answer or --autonomy that gives back what the layers give drops the local override.
func TestAnAnswerTheLayersGiveDropsTheLocalOverride(t *testing.T) {
	root := project(t, map[string]string{
		"jackstay.json": `{"jackstay_schema": 5, "project": "p", "extends": ["base.json"],
			"land": {"autonomy": "merge-when-green"}, "review": {"use": ["claude-code"]}}`,
		"base.json": `{"land": {"host": "github", "autonomy": "prepare", "method": "squash", "checks": [], "human_paths": [".claude/settings.json"]},
			"review": {"use": ["codex"]}}`,
	})
	options := landOptions(root, config.AutonomyPrepare)
	options.Version = "0.7.2"
	options.Answers = map[string]string{"reviewer": "codex"}
	apply(t, options)
	own := mustParse(t, read(t, root, config.Name))
	if own.Section("land") != nil || own.Section("review") != nil {
		t.Errorf("local overrides left: land %v, review %v", own.Section("land"), own.Section("review"))
	}
	leaves := effectiveLeaves(t, root)
	if leaves["land.autonomy"] != `"prepare"` || leaves["review.use"] != `["codex"]` {
		t.Errorf("in effect: autonomy %s, review.use %s", leaves["land.autonomy"], leaves["review.use"])
	}
}

// The plan is made from the resolved configuration: a layer the profile adds that is missing
// refuses it, and an inherited section shapes the workflows and the AGENTS block.
func TestAdoptPlansFromTheResolvedConfiguration(t *testing.T) {
	root := project(t, map[string]string{
		"jackstay.json": `{"jackstay_schema": 5, "project": "p", "extends": ["base.json"]}`,
		"base.json":     `{"land": {"host": "github", "autonomy": "prepare", "method": "squash", "checks": [], "human_paths": [".claude/settings.json"]}}`,
	})
	options := optionsFor(root)
	options.Version = "0.7.2"
	made := plan(t, options)
	if !slices.Contains(changeIDs(made.Changes), "workflow:card-line") {
		t.Errorf("the inherited land section wants no workflow: %v", changeIDs(made.Changes))
	}
	block, err := BlockOf(options)
	if err != nil || !strings.Contains(block, "jst land") {
		t.Errorf("the AGENTS block leaves out the inherited land section: %v", err)
	}
	bare := project(t, map[string]string{"jackstay.json": `{"jackstay_schema": 5, "project": "p"}`})
	options = optionsFor(bare)
	options.Version = "0.7.2"
	options.Profile = exampleProfile(t, bare, `{"extends": ["missing.json"]}`, nil)
	if _, err := Make(options); err == nil {
		t.Error("a profile's missing layer did not refuse the plan")
	}
}

// A layer the profile adds that carries adopt.profile_sha256: the profile is checked against it on
// the first plan, not only on the next run.
func TestADigestALayerBringsIsCheckedOnTheFirstPlan(t *testing.T) {
	root := project(t, map[string]string{
		"jackstay.json": `{"jackstay_schema": 5, "project": "p"}`,
		"shared.json":   `{"adopt": {"profile_sha256": "` + strings.Repeat("0", 64) + `"}}`,
	})
	options := optionsFor(root)
	options.Version = "0.7.2"
	options.Profile = exampleProfile(t, root, `{"extends": ["shared.json"]}`, nil)
	if _, err := Make(options); err == nil || !strings.Contains(err.Error(), "adopt.profile_sha256") {
		t.Errorf("the layer's digest was not checked: %v", err)
	}
}

// A plan whose only change drops a local override says so.
func TestARemovedOverrideIsDescribed(t *testing.T) {
	root := project(t, map[string]string{
		"jackstay.json": `{"jackstay_schema": 5, "project": "p", "extends": ["base.json"], "review": {"use": ["claude-code"]}}`,
		"base.json": `{"review": {"use": ["codex"]}, "adopt": {"pin": "v0.7.2"},
			"land": {"host": "github", "autonomy": "prepare", "method": "squash", "checks": [], "human_paths": [".claude/settings.json"]}}`,
	})
	options := optionsFor(root)
	options.Version = "0.7.2"
	options.Answers = map[string]string{"reviewer": "codex"}
	made := plan(t, options)
	for _, change := range made.Changes {
		if change.ID == config.Name {
			if change.What != "remove review" {
				t.Errorf("described as %q", change.What)
			}
			return
		}
	}
	t.Errorf("no jackstay.json change: %v", changeIDs(made.Changes))
}
