package land

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// treeGit answers `cat-file -e REV:PATH` and `show REV:PATH` from files of one revision.
type treeGit map[string]string

func (files treeGit) Run(_ context.Context, args ...string) ([]byte, error) {
	if len(args) == 3 && args[0] == "cat-file" && args[1] == "-e" || len(args) == 2 && args[0] == "show" {
		_, path, _ := strings.Cut(args[len(args)-1], ":")
		if text, ok := files[path]; ok {
			return []byte(text), nil
		}
		return nil, errors.New("not in the tree")
	}
	return nil, errors.New("unexpected git call")
}

// The base's policy is read with its extends applied from the same revision; a layer the
// revision lacks refuses.
func TestThePolicyAtARevisionAppliesItsExtends(t *testing.T) {
	work := &session{ctx: context.Background(), git: treeGit{
		"jackstay.json":    `{"jackstay_schema": 5, "extends": ["config/land.json"]}`,
		"config/land.json": `{"land": {"autonomy": "prepare", "human_paths": ["infra/**"]}, "cards": {"dir": "c"}}`,
	}}
	policy, found, err := work.policyAt("abc")
	if err != nil || !found || policy.Autonomy != "prepare" || len(policy.HumanPaths) != 1 {
		t.Fatalf("policyAt: %+v %v %v", policy, found, err)
	}
	if !strings.Contains(string(work.fileAt("abc")), `"cards"`) {
		t.Errorf("fileAt lacks the extended cards section: %s", work.fileAt("abc"))
	}
	work.git = treeGit{"jackstay.json": `{"jackstay_schema": 5, "extends": ["config/land.json"]}`}
	if _, _, err := work.policyAt("abc"); err == nil || !strings.Contains(err.Error(), "no such file") {
		t.Errorf("a missing layer: %v", err)
	}
}
