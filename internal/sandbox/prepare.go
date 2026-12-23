package sandbox

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/zima-oss/jackstay/internal/adopt/jsondoc"
	"github.com/zima-oss/jackstay/internal/homedir"
)

// Change is what the repair does to sandbox.filesystem.allowWrite of the project's local settings.
type Change struct {
	// Removed are entries that name the jackstay home itself (an earlier setup wrote one): they let
	// the sandbox write evidence (#59).
	Removed []string
	// Added are the grants the local settings did not cover yet, in Grants' order.
	Added []string
	// Kept are other entries, each with its file, that still let the sandbox write evidence; setup
	// never narrows an entry it did not write, so the owner does.
	Kept []string
}

// ErrNothingToChange says the local settings already cover every grant and name no jackstay home.
var ErrNothingToChange = errors.New("nothing to change")

// Prepare is the local settings file after the repair, original being its content now (none when it
// is absent): without the allowWrite entries naming the jackstay home itself, with each grant not
// yet covered. Every other key and value stays, in its order (the ordered model adopt edits
// settings with), and whether the sandbox is on is left alone. A deny entry of any file is an owner
// decision, never something setup removes or overrides.
func (scope Scope) Prepare(original []byte) ([]byte, Change, error) {
	var change Change
	settings := jsondoc.NewObject()
	if len(original) > 0 {
		parsed, err := jsondoc.Parse(original)
		object, isObject := parsed.(*jsondoc.Object)
		if err != nil || !isObject {
			return nil, change, fmt.Errorf("settings is not a single JSON object with unique keys")
		}
		settings = object
	}
	sandbox, err := member(settings, "sandbox", "sandbox")
	if err != nil {
		return nil, change, err
	}
	filesystem, err := member(sandbox, "filesystem", "sandbox.filesystem")
	if err != nil {
		return nil, change, err
	}
	if _, err := textList(filesystem, "denyWrite"); err != nil {
		return nil, change, err
	}
	allowed, err := textList(filesystem, "allowWrite")
	if err != nil {
		return nil, change, err
	}
	grants := scope.Grants()
	for _, grant := range grants {
		if entry, path := scope.rules.denying(realPath(grant)); entry != "" {
			return nil, change, fmt.Errorf("the denyWrite entry %s stops %s; review that entry yourself", entryIn(entry, path), grant)
		}
	}
	home := realPath(scope.home)
	kept := []any{}
	for _, raw := range allowed {
		if entry := raw.(string); namesFolder(entry, home) {
			change.Removed = append(change.Removed, entry)
			continue
		}
		kept = append(kept, raw)
	}
	after := rules{files: slices.Clone(scope.rules.files)}
	after.files = slices.DeleteFunc(after.files, func(file fileRules) bool { return file.path == scope.Local })
	for _, grant := range grants {
		real := realPath(grant)
		if covering(kept, real) != "" {
			continue
		}
		entry := accountRelative(grant)
		change.Added = append(change.Added, entry)
		kept = append(kept, entry)
	}
	after.files = append(after.files, fileRules{path: scope.Local, allow: kept})
	for _, evidence := range scope.evidence {
		real := realPath(evidence)
		if scope.rules.denied(real) {
			continue
		}
		for _, file := range after.files {
			if entry := exposing(file.allow, real); entry != "" && !slices.Contains(change.Kept, entryIn(entry, file.path)) {
				change.Kept = append(change.Kept, entryIn(entry, file.path))
			}
		}
	}
	if len(change.Removed) == 0 && len(change.Added) == 0 {
		return original, change, ErrNothingToChange
	}
	filesystem.Set("allowWrite", kept)
	sandbox.Set("filesystem", filesystem)
	settings.Set("sandbox", sandbox)
	return jsondoc.Format(settings), change, nil
}

// member is the object at key, a new one when the key is absent.
func member(object *jsondoc.Object, key, name string) (*jsondoc.Object, error) {
	if _, exists := object.Get(key); !exists {
		return jsondoc.NewObject(), nil
	}
	if inner := object.Object(key); inner != nil {
		return inner, nil
	}
	return nil, fmt.Errorf("%s is not a JSON object", name)
}

// textList is the list of strings at key (none when it is absent).
func textList(object *jsondoc.Object, key string) ([]any, error) {
	raw, exists := object.Get(key)
	if !exists {
		return nil, nil
	}
	list, isList := raw.([]any)
	if !isList {
		return nil, fmt.Errorf("sandbox.filesystem.%s is not a list", key)
	}
	for _, entry := range list {
		if _, isText := entry.(string); !isText {
			return nil, fmt.Errorf("sandbox.filesystem.%s has a non-string entry", key)
		}
	}
	return list, nil
}

// namesFolder says the entry is the folder itself, or the folder with `/**`.
func namesFolder(entry, folder string) bool {
	trimmed := strings.TrimSuffix(strings.TrimSuffix(homedir.Expand(entry), "/**"), "/")
	return filepath.IsAbs(trimmed) && !strings.ContainsAny(trimmed, "*?[") && realPath(trimmed) == folder
}

// accountRelative writes a path under the account's home as `~/…`, as people write these
// entries; Claude Code expands it the same way doctor does (homedir.Expand).
func accountRelative(path string) string {
	account := homedir.AccountHome()
	if rest, found := strings.CutPrefix(path, account+string(filepath.Separator)); found && account != "" {
		return "~/" + rest
	}
	return path
}
