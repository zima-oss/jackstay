//go:build integration

package testcache

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/testrepo"
)

var fixture = map[string]string{
	"Sources/a.swift": "let a = 1\n",
	"Sources/b.swift": "let b = 1\n",
	"docs/notes.md":   "notes\n",
	".gitignore":      "ignored.log\n",
}

// materialIn is the hash material of one node read in the checkout at root.
func materialIn(t *testing.T, root string, words ...string) Material {
	t.Helper()
	tree, err := Tree(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	extra, err := ExtraFiles(root, []string{"extra.json"})
	if err != nil {
		t.Fatal(err)
	}
	cwd, err := Relative(root, filepath.Join(root, "Sources"))
	if err != nil {
		t.Fatal(err)
	}
	return Material{
		Jackstay:   "1.0.0",
		Definition: map[string]any{"words": slices.Clone(words), "cwd": cwd, "judge": "exit", "timeout": 60},
		Inputs:     Select(tree, []string{"Sources", "docs"}, []string{"docs/**"}),
		ExtraFiles: extra,
		Environment: map[string]any{
			"toolchain": []ToolOutput{{Command: []string{"swift", "--version"}, Said: "Swift 6.0"}},
			"env":       map[string]string{"SWIFT_FLAGS": "-O"},
		},
		Refs:      map[string]string{"origin/main": strings.Repeat("a", 40)},
		Base:      &Base{Tip: strings.Repeat("b", 40), MergeBase: strings.Repeat("c", 40)},
		Toolchain: []ToolOutput{{Command: []string{"cat", ".xcode-version"}, Said: "16.0"}},
		Deps:      []string{hashOf(1)},
	}
}

func hashIn(t *testing.T, root string, material Material) string {
	t.Helper()
	hash, _, err := Hash(material, root)
	if err != nil {
		t.Fatal(err)
	}
	return hash
}

func TestHashTable(t *testing.T) {
	repo := testrepo.New(t, fixture)
	base := repo.Git("rev-parse", "HEAD")
	want := hashIn(t, repo.Root, materialIn(t, repo.Root, "swift", "test"))
	inRepo := func(change func()) func(Material) Material {
		return func(Material) Material {
			change()
			defer repo.Git("reset", "-q", "--hard", base)
			return materialIn(t, repo.Root, "swift", "test")
		}
	}
	rows := []struct {
		name   string
		change func(Material) Material
	}{
		{"a blob", inRepo(func() { repo.Commit("blob", map[string]string{"Sources/a.swift": "let a = 2\n"}) })},
		{"a mode", inRepo(func() {
			repo.Git("update-index", "--chmod=+x", "Sources/a.swift")
			repo.Git("commit", "-q", "-m", "mode")
		})},
		{"an extra file", func(Material) Material {
			repo.Write(map[string]string{"extra.json": "{}"})
			defer os.Remove(filepath.Join(repo.Root, "extra.json"))
			return materialIn(t, repo.Root, "swift", "test")
		}},
		{"the project toolchain", func(material Material) Material {
			environment := maps.Clone(material.Environment.(map[string]any))
			environment["toolchain"] = []ToolOutput{{Command: []string{"swift", "--version"}, Said: "Swift 6.1"}}
			material.Environment = environment
			return material
		}},
		{"a scope toolchain", func(material Material) Material {
			material.Toolchain = []ToolOutput{{Command: []string{"cat", ".xcode-version"}, Said: "16.1"}}
			return material
		}},
		{"an env match", func(material Material) Material {
			environment := maps.Clone(material.Environment.(map[string]any))
			environment["env"] = map[string]string{"SWIFT_FLAGS": "-Onone"}
			material.Environment = environment
			return material
		}},
		{"a ref", func(material Material) Material {
			material.Refs = map[string]string{"origin/main": strings.Repeat("d", 40)}
			return material
		}},
		{"the base tip", func(material Material) Material {
			material.Base = &Base{Tip: strings.Repeat("e", 40), MergeBase: material.Base.MergeBase}
			return material
		}},
		{"a dep's hash", func(material Material) Material {
			material.Deps = []string{hashOf(2)}
			return material
		}},
		{"the jackstay version", func(material Material) Material {
			material.Jackstay = "1.0.1"
			return material
		}},
	}
	for _, row := range rows {
		if got := hashIn(t, repo.Root, row.change(materialIn(t, repo.Root, "swift", "test"))); got == want {
			t.Errorf("%s did not change the hash", row.name)
		}
	}
	unselected := map[string]string{"docs/notes.md": "other\n", "README.md": "new\n"}
	repo.Commit("outside the inputs", unselected)
	repo.Git("commit", "-q", "--allow-empty", "-m", "HEAD alone")
	if got := hashIn(t, repo.Root, materialIn(t, repo.Root, "swift", "test")); got != want {
		t.Error("a new HEAD with the same inputs changed the hash")
	}
}

func TestTwoCopiesShareTheHash(t *testing.T) {
	repo := testrepo.New(t, fixture)
	var hashes []string
	for _, name := range []string{"copy-one", "deeper/copy-two"} {
		copied := filepath.Join(t.TempDir(), name)
		repo.GitIn(repo.Root, "clone", "-q", repo.Root, copied)
		hashes = append(hashes, hashIn(t, copied, materialIn(t, copied, "swift", "test", "--xunit-output", "{report}")))
		if why, err := Clean(context.Background(), copied, config.Config{}.PathClasses()); err != nil || why != "" {
			t.Fatalf("a fresh copy is not cache-clean: %q, %v", why, err)
		}
	}
	if hashes[0] != hashes[1] {
		t.Fatal("two copies of one commit got different hashes")
	}
	material := materialIn(t, repo.Root, "swift", "test", "--xunit-output", filepath.Join(repo.Root, "report.xml"))
	var refused *NoHash
	if _, _, err := Hash(material, repo.Root); !errors.As(err, &refused) {
		t.Fatalf("a definition naming the checkout's path was hashed: %v", err)
	}
	if _, err := Relative(repo.Root, t.TempDir()); !errors.As(err, &refused) {
		t.Fatalf("a folder outside the checkout was made relative: %v", err)
	}
}

func TestClean(t *testing.T) {
	legacy := config.Config{"jackstay_schema": json.Number("4")}
	ownClasses := config.Config{"jackstay_schema": json.Number("5"), "paths": map[string]any{"classes": map[string]any{
		"dist": "disposable", ".claude/**": "salvage", ".claude/secret": "keep", "vendor/cache": "keep"}}}
	keepName := config.Config{"jackstay_schema": json.Number("5"), "paths": map[string]any{"classes": map[string]any{
		"dist": "disposable", ".claude": "salvage", "*.p8": "keep"}}}
	cases := []struct {
		name    string
		classes config.Config
		prepare func(repo *testrepo.Repo)
		want    string
	}{
		{"fresh", nil, func(*testrepo.Repo) {}, ""},
		{"ignored by a committed rule", nil, func(repo *testrepo.Repo) { repo.Write(map[string]string{"ignored.log": "x"}) }, ""},
		{"modified", nil, func(repo *testrepo.Repo) { repo.Write(map[string]string{"Sources/a.swift": "changed"}) }, "changed or untracked"},
		{"untracked", nil, func(repo *testrepo.Repo) { repo.Write(map[string]string{"new.swift": "x"}) }, "changed or untracked"},
		{"skip-worktree", nil, func(repo *testrepo.Repo) { repo.Git("update-index", "--skip-worktree", "Sources/a.swift") }, "skip-worktree"},
		{"assume-unchanged", nil, func(repo *testrepo.Repo) { repo.Git("update-index", "--assume-unchanged", "Sources/a.swift") }, "assume-unchanged"},
		{"hidden by info/exclude", nil, func(repo *testrepo.Repo) {
			exclude(t, repo, "secret.swift")
			repo.Write(map[string]string{"Sources/secret.swift": "x"})
		}, "hidden only by an ignore rule"},
		{"agent and regenerable folders", legacy, func(repo *testrepo.Repo) {
			exclude(t, repo, ".claude/", ".omc/", ".build/", "node_modules/", "DerivedData/", ".DS_Store")
			repo.Write(map[string]string{
				".claude/worktrees/x/file": "x", ".omc/state.json": "{}", ".build/debug/a.o": "x",
				"Packages/Core/.build/out": "x", "web/node_modules/left-pad/index.js": "x",
				"DerivedData/log": "x", "Sources/.DS_Store": "x",
			})
		}, ""},
		{"disposable and salvage classes are allowed", ownClasses, func(repo *testrepo.Repo) {
			exclude(t, repo, "dist/", ".claude/")
			repo.Write(map[string]string{"dist/app.js": "x", "web/dist/x": "x", ".claude/settings.local.json": "{}"})
		}, ""},
		{"a keep class is not", ownClasses, func(repo *testrepo.Repo) {
			exclude(t, repo, ".claude/")
			repo.Write(map[string]string{".claude/settings.local.json": "{}", ".claude/secret": "x"})
		}, ".claude/secret is hidden"},
		{"a keep folder is not", ownClasses, func(repo *testrepo.Repo) {
			exclude(t, repo, "vendor/")
			repo.Write(map[string]string{"vendor/cache/x": "x"})
		}, "vendor/"},
		{"a keep name inside a disposable folder is allowed", keepName, func(repo *testrepo.Repo) {
			exclude(t, repo, "dist/")
			repo.Write(map[string]string{"dist/key.p8": "x"})
		}, ""},
		{"and elsewhere is not", keepName, func(repo *testrepo.Repo) {
			exclude(t, repo, ".claude/")
			repo.Write(map[string]string{".claude/a": "x", ".claude/b/key.p8": "x"})
		}, ".claude/b/key.p8 is hidden"},
		{"nor an unclassified path", ownClasses, func(repo *testrepo.Repo) {
			exclude(t, repo, ".build/")
			repo.Write(map[string]string{".build/out": "x"})
		}, ".build/out is hidden"},
	}
	for _, each := range cases {
		t.Run(each.name, func(t *testing.T) {
			repo := testrepo.New(t, fixture)
			each.prepare(repo)
			why, err := Clean(context.Background(), repo.Root, each.classes.PathClasses())
			if err != nil {
				t.Fatal(err)
			}
			if each.want == "" && why != "" || !strings.Contains(why, each.want) {
				t.Fatalf("why %q, want %q", why, each.want)
			}
		})
	}
}

func exclude(t *testing.T, repo *testrepo.Repo, patterns ...string) {
	t.Helper()
	path := filepath.Join(repo.Root, ".git", "info", "exclude")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(patterns, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestStampsSeeARewrite(t *testing.T) {
	repo := testrepo.New(t, fixture)
	names := []string{"Sources/a.swift", "Sources/b.swift"}
	before, err := Stamps(repo.Root, names)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Stamps(repo.Root, names)
	if err != nil || !maps.Equal(before, again) {
		t.Fatalf("two readings of unchanged files differ: %v", err)
	}
	place := filepath.Join(repo.Root, "Sources/a.swift")
	data, err := os.ReadFile(place)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(place); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(place, data, 0o600); err != nil {
		t.Fatal(err)
	}
	after, err := Stamps(repo.Root, names)
	if err != nil || maps.Equal(before, after) {
		t.Fatalf("a rewrite to the same bytes was not seen: %v", err)
	}
	if _, err := Stamps(repo.Root, []string{"../outside"}); err == nil {
		t.Fatal("a path outside the checkout was stamped")
	}
}

func TestRunTool(t *testing.T) {
	said, err := RunTool(context.Background(), []string{"git", "--version"}, t.TempDir(), os.Environ())
	if err != nil || !strings.HasPrefix(said, "git version") {
		t.Fatalf("said %q, %v", said, err)
	}
	var refused *NoHash
	if _, err := RunTool(context.Background(), []string{"git", "no-such-command"}, t.TempDir(), os.Environ()); !errors.As(err, &refused) {
		t.Fatalf("a failing command gave a toolchain: %v", err)
	}
}
