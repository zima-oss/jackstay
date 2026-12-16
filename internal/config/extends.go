package config

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// presetFiles are the presets jackstay ships, one JSON file each, named as `extends` names them
// (`presets/build/node@1.json` is `jackstay:build/node@1`). A released preset never changes: a
// change ships as the same name with the next number, so a project's `extends` means today what it
// meant when it was written. A preset holds only `paths`.
//
// `legacy@1` is the lists jackstay held in code before schema 5, which a file of schema 4 or below
// still gets (PathClasses). Its `disposable` is their union: the guard's built-in regenerable names
// (`.build` to `*.egg-info`); the test cache's regenerable folders it lacked (`target`, `.gradle`);
// tidy's runtime names (`.cc-writes`, `.DS_Store`) and paths (`.omc/state` to `.omx/sessions`). Its
// `salvage` is the agents' folders the test cache's clean check passed over whole (`.claude`,
// `.omc`, `.omx`, `.codex`, `.cursor`).
//
//go:embed presets
var presetFiles embed.FS

// PresetPrefix starts an `extends` entry that names a preset.
const PresetPrefix = "jackstay:"

// LegacyPreset is the preset a file of schema 4 or below behaves as if it extended.
const LegacyPreset = "legacy@1"

var presetName = regexp.MustCompile(`^[a-z0-9-]+(/[a-z0-9-]+)?@[1-9][0-9]*$`)

// PresetNames are the presets jackstay ships, sorted, without the `jackstay:` prefix.
func PresetNames() []string {
	var names []string
	_ = fs.WalkDir(presetFiles, "presets", func(place string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			names = append(names, strings.TrimSuffix(strings.TrimPrefix(place, "presets/"), ".json"))
		}
		return err
	})
	slices.Sort(names)
	return names
}

// Preset is the text of a preset, named with or without the `jackstay:` prefix.
func Preset(name string) ([]byte, error) {
	name = strings.TrimPrefix(name, PresetPrefix)
	if !presetName.MatchString(name) {
		return nil, fmt.Errorf("%q is not a preset's name (GROUP/NAME@N)", name)
	}
	data, err := presetFiles.ReadFile("presets/" + name + ".json")
	if err != nil {
		return nil, fmt.Errorf("no preset %s%s (the presets: %s)", PresetPrefix, name, strings.Join(PresetNames(), ", "))
	}
	return data, nil
}

func presetConfig(name string) (Config, error) {
	data, err := Preset(name)
	if err != nil {
		return nil, err
	}
	return Parse(data)
}

// extendsProblem says why an `extends` entry cannot be used, or "", judging what can be judged
// without reading a file: a preset must be one jackstay ships; a file must be a relative path.
func extendsProblem(entry string) string {
	if name, preset := strings.CutPrefix(entry, PresetPrefix); preset {
		if _, err := Preset(name); err != nil {
			return err.Error()
		}
		return ""
	}
	switch {
	case strings.TrimSpace(entry) == "":
		return "names nothing"
	case filepath.IsAbs(entry) || strings.HasPrefix(entry, "~"):
		return "must be a preset (`jackstay:GROUP/NAME@N`) or a path relative to the file that names it"
	}
	return ""
}

// Origins say where each value of a merged configuration came from, by its path (`test.timeout`,
// `paths.disposable[2]`): `jackstay:NAME` for a preset, a local file's path from the project's root,
// or `jackstay.json` for the file itself. A path is a leaf: a list, a scalar or an empty object;
// each entry of a list that `extends` adds up (appendedLists) is a leaf of its own.
type Origins map[string]string

// appendedLists are the lists `extends` adds up instead of replacing: the folder classes, so that
// presets combine (`build/node@1` with `os/macos@1`). Every other list, like every scalar,
// replaces the one before it.
var appendedLists = []string{"paths.disposable", "paths.salvage"}

// notExtended are the keys a file named in `extends` never gives: they belong to the file itself.
var notExtended = []string{"$schema", "jackstay_schema", "project", "extends"}

// ReadResolved reads the jackstay.json at file and applies its `extends`: the merged configuration,
// with where each value came from. A file of schema 4 or below, or one without `extends`, is
// returned as written (its `extends`, if any, is SectionProblems' to refuse).
func ReadResolved(file string) (Config, Origins, error) {
	data, err := os.ReadFile(file) // #nosec G304 -- the project's own jackstay.json
	if err != nil {
		return nil, nil, err
	}
	own, err := Parse(data)
	if err != nil {
		return nil, nil, err
	}
	return Resolve(file, own)
}

// Resolve applies the `extends` of own, the parsed jackstay.json at file: each entry in order, then
// own on top. Objects merge key by key; lists and scalars replace, except appendedLists, which add
// up. A local file is read relative to the file that names it and may extend in turn. An unknown
// preset, a missing or unreadable file, a cycle or a malformed entry is an error.
func Resolve(file string, own Config) (Config, Origins, error) {
	root := filepath.Dir(file)
	resolver := &resolver{root: root, merged: Config{}, origins: Origins{}}
	if schema, _ := numberOf(own["jackstay_schema"]); isInt(own["jackstay_schema"]) && schema >= 5 {
		absolute, err := filepath.Abs(file)
		if err != nil {
			return nil, nil, err
		}
		if real, err := filepath.EvalSymlinks(absolute); err == nil {
			absolute = real
		}
		if err := resolver.apply(own, root, []string{absolute}, ""); err != nil {
			return nil, nil, err
		}
	}
	resolver.merge(resolver.merged, own, "", Name, nil)
	return resolver.merged, resolver.origins, nil
}

type resolver struct {
	root    string
	merged  Config
	origins Origins
}

// apply merges the files and presets that layer extends, depth first, into the result; chain is
// the files being read, to find a cycle; where names layer in errors.
func (resolver *resolver) apply(layer Config, folder string, chain []string, where string) error {
	raw, present := layer["extends"]
	if !present {
		return nil
	}
	entries, ok := raw.([]any)
	if !ok {
		return fmt.Errorf("%s`extends` must be a list of presets and files", where)
	}
	for index, rawEntry := range entries {
		entry, _ := rawEntry.(string)
		here := fmt.Sprintf("%s`extends[%d]` (%q)", where, index, entry)
		if problem := extendsProblem(entry); problem != "" {
			return fmt.Errorf("%s: %s", here, problem)
		}
		if name, preset := strings.CutPrefix(entry, PresetPrefix); preset {
			loaded, err := presetConfig(name)
			if err != nil {
				return fmt.Errorf("%s: %w", here, err)
			}
			resolver.merge(resolver.merged, loaded, "", PresetPrefix+name, notExtended)
			continue
		}
		target, err := filepath.Abs(filepath.Join(folder, filepath.FromSlash(entry)))
		if err != nil {
			return fmt.Errorf("%s: %w", here, err)
		}
		if real, err := filepath.EvalSymlinks(target); err == nil {
			target = real
		}
		if slices.Contains(chain, target) {
			return fmt.Errorf("%s: a cycle: %s", here, strings.Join(resolver.labels(append(slices.Clone(chain), target)), " → "))
		}
		data, err := os.ReadFile(target) // #nosec G304 G703 -- a file the project's jackstay.json names
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("%s: no such file", here)
			}
			return fmt.Errorf("%s: %w", here, err)
		}
		loaded, err := Parse(data)
		if err != nil {
			return fmt.Errorf("%s: %w", here, err)
		}
		label := resolver.label(target)
		if problems := TypeProblems(loaded); len(problems) > 0 {
			return fmt.Errorf("%s: %s", label, strings.Join(problems, "; "))
		}
		if err := resolver.apply(loaded, filepath.Dir(target), append(slices.Clone(chain), target), label+": "); err != nil {
			return err
		}
		resolver.merge(resolver.merged, loaded, "", label, notExtended)
	}
	return nil
}

// label is a file's origin: its path from the project's root.
func (resolver *resolver) label(file string) string {
	root := resolver.root
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	if relative, err := filepath.Rel(root, file); err == nil {
		return filepath.ToSlash(relative)
	}
	return file
}

func (resolver *resolver) labels(files []string) []string {
	var out []string
	for _, file := range files {
		out = append(out, resolver.label(file))
	}
	return out
}

// merge lays layer over target (an object at path prefix), each value it sets coming from origin;
// the top-level keys in skip are not taken.
func (resolver *resolver) merge(target, layer map[string]any, prefix, origin string, skip []string) {
	for _, key := range sortedKeys(layer) {
		if prefix == "" && slices.Contains(skip, key) {
			continue
		}
		here := joinPath(prefix, key)
		value := layer[key]
		existing, hadObject := target[key].(map[string]any)
		incoming, isObject := value.(map[string]any)
		existingList, hadList := target[key].([]any)
		incomingList, isList := value.([]any)
		switch {
		case hadObject && isObject && len(incoming) > 0:
			resolver.merge(existing, incoming, here, origin, nil)
		case hadList && isList && slices.Contains(appendedLists, here):
			for _, item := range incomingList {
				if !slices.Contains(existingList, item) {
					resolver.origins[fmt.Sprintf("%s[%d]", here, len(existingList))] = origin
					existingList = append(existingList, item)
				}
			}
			target[key] = existingList
		default:
			for leaf := range resolver.origins {
				if leaf == here || strings.HasPrefix(leaf, here+".") || strings.HasPrefix(leaf, here+"[") {
					delete(resolver.origins, leaf)
				}
			}
			target[key] = copyValue(value)
			resolver.record(target[key], here, origin)
		}
	}
}

// record sets the origin of every leaf of value, at path.
func (resolver *resolver) record(value any, path, origin string) {
	if members, ok := value.(map[string]any); ok && len(members) > 0 {
		for key, member := range members {
			resolver.record(member, joinPath(path, key), origin)
		}
		return
	}
	if list, ok := value.([]any); ok && slices.Contains(appendedLists, path) {
		for index := range list {
			resolver.origins[fmt.Sprintf("%s[%d]", path, index)] = origin
		}
		return
	}
	resolver.origins[path] = origin
}

func joinPath(prefix, key string) string {
	if prefix == "" {
		return key
	}
	return prefix + "." + key
}

// copyValue is a deep copy of a parsed JSON value, so that a merge never changes a layer.
func copyValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, member := range typed {
			out[key] = copyValue(member)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for index, item := range typed {
			out[index] = copyValue(item)
		}
		return out
	}
	return value
}
