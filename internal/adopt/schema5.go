package adopt

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/zima-oss/jackstay/internal/adopt/jsondoc"
	"github.com/zima-oss/jackstay/internal/adopt/profile"
	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/install"
)

// hostOS is the system adopt runs on; a test sets it.
var hostOS = runtime.GOOS

// presetSigns are the files and folders at a project's top that say which presets of folder
// classes it needs, in the order its `extends` lists them.
var presetSigns = []struct {
	preset string
	signs  []string
}{
	{"build/node@1", []string{"package.json", "node_modules"}},
	{"build/swift@1", []string{"Package.swift"}},
	{"build/python@1", []string{"pyproject.toml", "requirements.txt", "setup.py"}},
	{"build/jvm@1", []string{"build.gradle", "build.gradle.kts", "pom.xml"}},
	{"build/rust@1", []string{"Cargo.toml"}},
	{"os/macos@1", nil}, // on a Mac
	{"agents/claude@1", []string{".claude"}},
	{"agents/omc@1", []string{".omc"}},
	{"agents/omx@1", []string{".omx"}},
	{"agents/codex@1", []string{".codex"}},
	{"agents/cursor@1", []string{".cursor"}},
}

// detectedPresets are the presets a project needs by what is in any of its folders: a build tool's
// file, an agent's folder, and `os/macos@1` on a Mac. The folders are the project's own and, in a
// linked worktree, the same folder in the main checkout, whose git-ignored folders tidy classifies.
// writesHook says this plan writes the Claude Code hook into .claude/settings.json, so
// `agents/claude@1` belongs even before `.claude` is there.
func detectedPresets(folders []string, writesHook bool) []string {
	var found []string
	for _, each := range presetSigns {
		present := each.signs == nil && hostOS == "darwin" || each.preset == "agents/claude@1" && writesHook
		for _, folder := range folders {
			for _, sign := range each.signs {
				if _, err := os.Lstat(filepath.Join(folder, sign)); err == nil {
					present = true
				}
			}
		}
		if present {
			found = append(found, config.PresetPrefix+each.preset)
		}
	}
	return found
}

// toSchema5 moves the prospective file to schema 5 and gives it its folder classes, or proposes it.
// A file moves when this jackstay writes schema 5 (0.7.2 or later) and the pin, if any, reads it:
// a new file, a file the apply moves to schema 5 for its keys, or a file whose pin `--pin` moves.
// Moving, the file gets an `extends` of the presets detected (when it has none) and its
// `guard.regenerable` names become disposable entries of `paths.classes`. A file that stays below 5
// is told what to write.
func (planner *planner) toSchema5(original *jsondoc.Object) {
	document := planner.document
	// The upgrade's pin-only step keeps the schema (pinStepKeepsSchema); a later plan moves it.
	if !schemaBelow(original, 5) || install.CompareCore(planner.options.Version, config.Schema5Release) < 0 || planner.pinStep(original) {
		return
	}
	pin := textOf(planner.eff("adopt.pin"))
	pinReads := pin == "" || install.CompareCore(strings.TrimPrefix(pin, "v"), config.Schema5Release) >= 0
	if schemaBelow(document, 5) && planner.target >= 5 {
		document.Set("jackstay_schema", json.Number("5"))
	}
	// hook writes .claude/settings.json with the guard whenever the file is not there.
	_, settingsErr := os.Lstat(filepath.Join(planner.root, filepath.FromSlash(settingsFile)))
	presets := detectedPresets([]string{planner.root, planner.base}, errors.Is(settingsErr, fs.ErrNotExist))
	if schemaBelow(document, 5) {
		if planner.existed && pinReads {
			planner.noteOnce(fmt.Sprintf("jackstay.json is schema %s: schema 5 reads its folder classes from presets; "+
				"`jst adopt --apply --pin` moves it, with \"extends\": %s and guard.regenerable as disposable paths.classes "+
				"(docs/guide/upgrading.md)", schemaOf(document), jsonList(presets)))
		}
		return
	}
	if _, present := document.Get("extends"); !present && len(presets) > 0 {
		listed := make([]any, 0, len(presets))
		for _, preset := range presets {
			listed = append(listed, preset)
		}
		document = withKeyAfter(document, "project", "extends", listed)
	}
	if guard := document.Object("guard"); guard != nil {
		if raw, present := guard.Get("regenerable"); present {
			names, _ := raw.([]any)
			paths := document.Object("paths")
			if paths == nil {
				paths = jsondoc.NewObject()
			}
			classes := paths.Object("classes")
			if classes == nil {
				classes = jsondoc.NewObject()
			}
			for _, item := range names {
				name, _ := item.(string)
				name = strings.TrimRight(strings.TrimSpace(name), "/")
				if _, there := classes.Get(name); config.RegenerableProblem(name) == "" && !there {
					classes.Set(name, config.PathDisposable)
				}
			}
			if len(classes.Keys()) > 0 {
				paths.Set("classes", classes)
				document.Set("paths", paths)
			}
			guard = withoutKey(guard, "regenerable")
			if len(guard.Keys()) == 0 {
				document = withoutKey(document, "guard")
			} else {
				document.Set("guard", guard)
			}
		}
	}
	planner.document = document
}

// targetSchema is the schema the prospective file will have, decided once before anything is
// merged: 6 when this plan moves it there (targetsSchema6); 5 when this plan moves it there (toSchema5: a new file, or one whose pin `--pin` moves,
// while the pin reads 5; or settle, for a key that needs 5 that the file or the profile's defaults
// bring), else the file's own number.
func (planner *planner) targetSchema(original *jsondoc.Object, chosen *profile.Profile) int {
	own, _ := strconv.Atoi(schemaOf(original))
	if planner.targetsSchema6(original, chosen) {
		return 6
	}
	if !schemaBelow(original, 5) || install.CompareCore(planner.options.Version, config.Schema5Release) < 0 || planner.pinStep(original) {
		return own
	}
	keys := config.Schema5Keys(config.Config(jsondoc.ToPlain(original).(map[string]any)))
	if chosen != nil {
		keys = append(keys, config.Schema5Keys(config.Config(chosen.Defaults))...)
	}
	if len(keys) > 0 {
		return 5
	}
	pin := textOf(planner.was("adopt.pin"))
	if planner.options.Pin {
		pin = "v" + planner.options.Version
	}
	pinReads := pin == "" || install.CompareCore(strings.TrimPrefix(pin, "v"), config.Schema5Release) >= 0
	if pinReads && (!planner.existed || planner.options.Pin) {
		return 5
	}
	return own
}

// withKeyAfter is the object with key set to value just after another key (at the end when that one
// is not there), the others in their order.
func withKeyAfter(object *jsondoc.Object, after, key string, value any) *jsondoc.Object {
	if _, present := object.Get(after); !present {
		object.Set(key, value)
		return object
	}
	placed := jsondoc.NewObject()
	for _, name := range object.Keys() {
		current, _ := object.Get(name)
		placed.Set(name, current)
		if name == after {
			placed.Set(key, value)
		}
	}
	return placed
}

func (planner *planner) noteOnce(text string) {
	if !slices.Contains(planner.plan.Notes, text) {
		planner.note(text)
	}
}

func schemaOf(document *jsondoc.Object) string {
	value, _ := document.Get("jackstay_schema")
	return fmt.Sprint(value)
}

func jsonList(items []string) string {
	data, _ := json.Marshal(items)
	return string(data)
}
