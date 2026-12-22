package adopt

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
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
// Moving, the file gets its folder classes (withClasses). A file that stays below 5 is told what the
// move would write.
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
	// before is what the project's classes are until the move.
	before := planner.effectiveOriginal.PathClasses()
	if schemaBelow(document, 5) {
		if planner.existed && pinReads {
			_, kept, left := withClasses(jsondoc.Clone(document).(*jsondoc.Object), presets)
			planner.noteOnce(fmt.Sprintf("jackstay.json is schema %s: schema 5 reads its folder classes from presets; "+
				"`jst adopt --apply --pin` moves it, with \"extends\": %s and guard.regenerable as disposable paths.classes "+
				"(docs/guide/upgrading.md)", schemaOf(document), jsonList(kept)))
			for _, each := range left {
				planner.noteOnce(each.note(before))
			}
		}
		return
	}
	var left []leftOut
	planner.document, _, left = withClasses(document, presets)
	for _, each := range left {
		planner.noteMove(each.note(before))
	}
}

// A leftOut is a preset the project shows that the move to schema 5 does not list: clashes are its
// entries `jst check` would refuse beside the file's own classes.
type leftOut struct {
	preset  string
	clashes []string
}

// note says why the preset is not listed and, when before (the project's classes as they were) did
// not call every clashing entry disposable, what changes for `jst tidy`.
func (left leftOut) note(before config.PathClasses) string {
	text := fmt.Sprintf("the move to schema 5 leaves %s out of extends: jackstay.json's own classes come first, and `jst check` "+
		"refuses the preset's %s beside them", left.preset, strings.Join(left.clashes, ", "))
	var salvaged []string
	for _, entry := range left.clashes {
		if class, _ := before.Class(entry); class == config.PathSalvage {
			salvaged = append(salvaged, entry)
		}
	}
	if len(salvaged) > 0 {
		which := "these"
		if len(salvaged) < len(left.clashes) {
			which = strings.Join(salvaged, ", ")
		}
		text += fmt.Sprintf("; until the move `jst tidy` puts %s of a landed worktree into jst trash, after it they are deleted as "+
			"disposable: to keep them, take the folder's name out of guard.regenerable first", which)
	}
	return text
}

// withClasses is a file moving to schema 5 with its folder classes: its `guard.regenerable` names as
// disposable entries of `paths.classes`, and (when it has no `extends`) an `extends` of the presets
// given. The file's own classes go first: a preset with an entry `jst check` would refuse beside
// them (config.PresetBeside) is left out, and its other entries are written into the file. It also
// returns the presets listed and those left out.
func withClasses(document *jsondoc.Object, presets []string) (*jsondoc.Object, []string, []leftOut) {
	document = withRegenerable(document)
	listed, left := []string{}, []leftOut(nil)
	if _, present := document.Get("extends"); present {
		return document, listed, left
	}
	own := map[string]string{}
	if classes := objectAt(document, "paths", "classes"); classes != nil {
		for _, entry := range classes.Keys() {
			own[entry], _ = getString(classes, entry)
		}
	}
	missing := map[string]string{}
	for _, preset := range presets {
		clashes, rest, err := config.PresetBeside(preset, own)
		if err != nil || len(clashes) == 0 {
			listed = append(listed, preset)
			continue
		}
		left = append(left, leftOut{preset: preset, clashes: clashes})
		maps.Copy(missing, rest)
	}
	addClasses(document, missing)
	if len(listed) > 0 {
		entries := make([]any, 0, len(listed))
		for _, preset := range listed {
			entries = append(entries, preset)
		}
		document = withKeyAfter(document, "project", "extends", entries)
	}
	return document, listed, left
}

// withRegenerable is the document with its `guard.regenerable` names as disposable entries of
// `paths.classes`: an entry the file has wins, a name that is not applied is dropped, and `guard`
// goes when nothing else is in it.
func withRegenerable(document *jsondoc.Object) *jsondoc.Object {
	guard := document.Object("guard")
	if guard == nil {
		return document
	}
	raw, present := guard.Get("regenerable")
	if !present {
		return document
	}
	names, _ := raw.([]any)
	for _, item := range names {
		name, _ := item.(string)
		if name = strings.TrimRight(strings.TrimSpace(name), "/"); config.RegenerableProblem(name) == "" {
			addClasses(document, map[string]string{name: config.PathDisposable})
		}
	}
	if guard = withoutKey(guard, "regenerable"); len(guard.Keys()) == 0 {
		return withoutKey(document, "guard")
	}
	document.Set("guard", guard)
	return document
}

// addClasses gives the document's `paths.classes` the entries it lacks, in lexical order.
func addClasses(document *jsondoc.Object, entries map[string]string) {
	if len(entries) == 0 {
		return
	}
	paths := document.Object("paths")
	if paths == nil {
		paths = jsondoc.NewObject()
	}
	classes := paths.Object("classes")
	if classes == nil {
		classes = jsondoc.NewObject()
	}
	for _, entry := range slices.Sorted(maps.Keys(entries)) {
		if _, there := classes.Get(entry); !there {
			classes.Set(entry, entries[entry])
		}
	}
	paths.Set("classes", classes)
	document.Set("paths", paths)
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

// noteMove is noteOnce for a note an apply prints too (Plan.moves).
func (planner *planner) noteMove(text string) {
	planner.noteOnce(text)
	if !slices.Contains(planner.plan.moves, text) {
		planner.plan.moves = append(planner.plan.moves, text)
	}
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
