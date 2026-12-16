package lint

import (
	"strings"
	"testing"
)

// mapFiles is a judged tree held in memory.
type mapFiles map[string]string

func (files mapFiles) Paths() ([]string, error) {
	var paths []string
	for path := range files {
		paths = append(paths, path)
	}
	return paths, nil
}

func (files mapFiles) Read(filePath string) ([]byte, bool, error) {
	text, ok := files[filePath]
	return []byte(text), ok, nil
}

// The judged tree's jackstay.json is read with its extends from the same tree; a layer the tree
// lacks is a problem.
func TestTheJudgedTreesConfigurationAppliesItsExtends(t *testing.T) {
	files := mapFiles{
		"jackstay.json":       `{"jackstay_schema": 5, "extends": ["config/changes.json"]}`,
		"config/changes.json": `{"changes": {"dir": "changes", "into": "CHANGELOG.md", "heading": "## {version}"}}`,
	}
	loaded, err := workspace{}.configOf(files)
	if err != nil || loaded.Section("changes") == nil {
		t.Fatalf("configOf: %v %v", loaded, err)
	}
	delete(files, "config/changes.json")
	if _, err := (workspace{}).configOf(files); err == nil || !strings.Contains(err.Error(), "no such file") {
		t.Errorf("a missing layer: %v", err)
	}
}
