package scopes

import (
	"errors"
	"strings"
	"testing"
)

// A commit's jackstay.json is read with its extends from the same commit; a layer the commit
// lacks makes it unusable.
func TestTheCommittedConfigurationAppliesItsExtends(t *testing.T) {
	files := map[string]string{
		"jackstay.json": `{"jackstay_schema": 5, "extends": ["ci/test.json"]}`,
		"ci/test.json":  `{"test": {"scopes": {"x-go": {"run": ["true"], "systems": ["linux"]}}}}`,
	}
	git := func(args ...string) ([]byte, error) {
		path := args[len(args)-1]
		if args[0] == "show" {
			_, path, _ = strings.Cut(path, ":./")
		}
		text, ok := files[path]
		switch {
		case args[0] == "ls-tree" && !ok:
			return nil, nil
		case !ok:
			return nil, errors.New("not in the tree")
		case args[0] == "ls-tree":
			return []byte(path + "\n"), nil
		}
		return []byte(text), nil
	}
	loaded, err := committedConfig(git, "abc")
	if err != nil || loaded.Section("test") == nil {
		t.Fatalf("committedConfig: %v %v", loaded, err)
	}
	delete(files, "ci/test.json")
	if _, err := committedConfig(git, "abc"); err == nil || !strings.Contains(err.Error(), "no such file") {
		t.Errorf("a missing layer: %v", err)
	}
}
