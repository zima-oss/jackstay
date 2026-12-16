package config

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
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
// still gets (PathClasses). Its disposable entries are their union: the guard's built-in
// regenerable names (`.build` to `*.egg-info`); the test cache's regenerable folders the guard
// lacked (`target`, `.gradle`); tidy's runtime names (`.cc-writes`, `.DS_Store`) and paths
// (`.omc/state` to `.omx/sessions`), with `.claude/.cc-writes` so that the `.claude` salvage entry
// does not outrank it. Its salvage entries are the agents' folders the test cache's clean check
// passed over whole (`.claude`, `.omc`, `.omx`, `.codex`, `.cursor`).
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
// without reading a file: a preset must be one jackstay ships; a file must be a relative path that
// stays inside the folder of the jackstay.json.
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
	case strings.HasPrefix(entry, "/") || strings.HasPrefix(entry, "~") || filepath.IsAbs(entry) || strings.Contains(entry, "\\"):
		return "must be a preset (`jackstay:GROUP/NAME@N`) or a path relative to the file that names it"
	}
	return ""
}

// FileReader reads a file of the project by its path from the folder of its jackstay.json, written
// with `/` (`config/base.json`): its bytes and whether it exists. It is how Resolve reads extended
// files from the disk (DiskReader) or from a commit (a reader over `git show REV:PATH`).
type FileReader func(relative string) (data []byte, exists bool, err error)

// DiskReader reads the project's files under folder.
func DiskReader(folder string) FileReader {
	return func(relative string) ([]byte, bool, error) {
		data, err := os.ReadFile(filepath.Join(folder, filepath.FromSlash(relative))) // #nosec G304 G703 -- a file the project's jackstay.json names
		if errors.Is(err, fs.ErrNotExist) {
			return nil, false, nil
		}
		return data, err == nil, err
	}
}

// Origins say where each value of a merged configuration came from, by its path (`test.timeout`,
// `paths.classes.node_modules`): `jackstay:NAME` for a preset, a local file's path from the folder
// of the jackstay.json, or `jackstay.json` for the file itself. A path is a leaf: a list, a scalar
// or an empty object.
type Origins map[string]string

// notExtended are the keys a file named in `extends` never gives: they belong to the file itself.
var notExtended = []string{"$schema", "jackstay_schema", "project", "extends"}

// maxExtendsDepth bounds how deep local files may extend one another.
const maxExtendsDepth = 16

// ReadResolved reads the jackstay.json at file and applies its `extends`, reading extended files
// from the disk: the merged configuration, with where each value came from.
func ReadResolved(file string) (Config, Origins, error) {
	data, err := os.ReadFile(file) // #nosec G304 -- the project's own jackstay.json
	if err != nil {
		return nil, nil, err
	}
	return ResolveData(data, DiskReader(filepath.Dir(file)))
}

// ResolveData parses a jackstay.json's text and applies its `extends` (Resolve).
func ResolveData(data []byte, read FileReader) (Config, Origins, error) {
	own, err := Parse(data)
	if err != nil {
		return nil, nil, err
	}
	return Resolve(own, read)
}

// ResolvedJSON is ResolveData's merged configuration as JSON, for code that takes a jackstay.json
// as bytes.
func ResolvedJSON(data []byte, read FileReader) ([]byte, error) {
	merged, _, err := ResolveData(data, read)
	if err != nil {
		return nil, err
	}
	return json.Marshal(merged)
}

// Resolve applies the `extends` of own, a parsed jackstay.json: each entry in order, then own on
// top. Objects merge key by key; lists and scalars replace. A local file is read with read,
// relative to the file that names it, and may extend in turn. An unknown preset, a missing or
// unreadable file, a cycle or a malformed entry is an error. A file of schema 4 or below, or one
// without `extends`, is returned as written (its `extends`, if any, is SectionProblems' to refuse).
func Resolve(own Config, read FileReader) (Config, Origins, error) {
	resolver := &resolver{read: read, merged: Config{}, origins: Origins{}}
	if schema, _ := numberOf(own["jackstay_schema"]); isInt(own["jackstay_schema"]) && schema >= 5 {
		if err := resolver.apply(own, ".", []string{Name}, ""); err != nil {
			return nil, nil, err
		}
	}
	resolver.merge(resolver.merged, own, "", Name, nil)
	return resolver.merged, resolver.origins, nil
}

type resolver struct {
	read    FileReader
	merged  Config
	origins Origins
}

// apply merges the files and presets that layer extends, depth first, into the result; folder is
// the layer's folder, chain the files being read (to find a cycle), where names layer in errors.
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
		target := path.Join(folder, entry)
		switch {
		case target == ".." || strings.HasPrefix(target, "../"):
			return fmt.Errorf("%s: leaves the folder of %s", here, Name)
		case slices.Contains(chain, target):
			return fmt.Errorf("%s: a cycle: %s", here, strings.Join(append(slices.Clone(chain), target), " → "))
		case len(chain) > maxExtendsDepth:
			return fmt.Errorf("%s: files extend one another more than %d deep", here, maxExtendsDepth)
		}
		if resolver.read == nil {
			return fmt.Errorf("%s: local files cannot be read here", here)
		}
		data, exists, err := resolver.read(target)
		switch {
		case err != nil:
			return fmt.Errorf("%s: %w", here, err)
		case !exists:
			return fmt.Errorf("%s: no such file", here)
		}
		loaded, err := Parse(data)
		if err != nil {
			return fmt.Errorf("%s: %w", here, err)
		}
		if problems := TypeProblems(loaded); len(problems) > 0 {
			return fmt.Errorf("%s: %s", target, strings.Join(problems, "; "))
		}
		if err := resolver.apply(loaded, path.Dir(target), append(slices.Clone(chain), target), target+": "); err != nil {
			return err
		}
		resolver.merge(resolver.merged, loaded, "", target, notExtended)
	}
	return nil
}

// merge lays layer over target (an object at path prefix), each value it sets coming from origin;
// the top-level keys in skip are not taken. Where both are objects they merge, an empty one
// included (it keeps what was there); anything else replaces.
func (resolver *resolver) merge(target, layer map[string]any, prefix, origin string, skip []string) {
	for _, key := range sortedKeys(layer) {
		if prefix == "" && slices.Contains(skip, key) {
			continue
		}
		here := joinPath(prefix, key)
		existing, hadObject := target[key].(map[string]any)
		incoming, isObject := layer[key].(map[string]any)
		if hadObject && isObject {
			resolver.merge(existing, incoming, here, origin, nil)
			if len(existing) > 0 {
				delete(resolver.origins, here) // no longer an empty object, so no longer a leaf
			}
			continue
		}
		if old, had := target[key]; had {
			resolver.forget(old, here)
		}
		target[key] = copyValue(layer[key])
		resolver.record(target[key], here, origin)
	}
}

// forget drops the origins of the leaves of a value being replaced, by its own keys: a key with a
// dot in it (`dist.cache` beside `dist`) is one key, never a path below another.
func (resolver *resolver) forget(value any, path string) {
	if members, ok := value.(map[string]any); ok && len(members) > 0 {
		for key, member := range members {
			resolver.forget(member, joinPath(path, key))
		}
		return
	}
	delete(resolver.origins, path)
}

// record sets the origin of every leaf of value, at path.
func (resolver *resolver) record(value any, path, origin string) {
	if members, ok := value.(map[string]any); ok && len(members) > 0 {
		for key, member := range members {
			resolver.record(member, joinPath(path, key), origin)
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
