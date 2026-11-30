package testcache

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/zima-oss/jackstay/internal/gitcli"
)

// AgentFolders are top folders that agents keep in a checkout; a file hidden there by an ignore
// rule outside the committed .gitignore files does not make the checkout unclean.
var AgentFolders = []string{".claude", ".omc", ".omx", ".codex", ".cursor"}

// RegenerableFolders are folders of build products and caches that a tool remakes; a file hidden
// under one by an ignore rule outside the committed .gitignore files does not make the checkout
// unclean, nor does a hidden `.DS_Store`.
var RegenerableFolders = []string{".build", "DerivedData", "node_modules", "__pycache__", "target", ".pytest_cache", ".gradle"}

// Clean says why the checkout at root is not cache-clean ("" when it is), the stricter check that
// gates the cache (land.md section 7.3), kept apart from the run log's `clean`. Cache-clean is:
// `git status --porcelain --untracked-files=all` empty; no entry marked skip-worktree or
// assume-unchanged; no untracked file hidden only by an ignore rule outside the committed
// .gitignore files (.git/info/exclude, a global excludes file), except under an agent's or a
// regenerable folder, or a `.DS_Store`. An error when git cannot answer.
func Clean(ctx context.Context, root string) (string, error) {
	git := gitcli.Git{Dir: root}
	status, err := git.Run(ctx, "-c", "core.fsmonitor=false", "status", "--porcelain=v1", "--untracked-files=all",
		"--ignore-submodules=none", "-z")
	if err != nil {
		return "", fmt.Errorf("git status: %w", err)
	}
	if changes := zeroSeparated(status); len(changes) != 0 {
		return fmt.Sprintf("a file is changed or untracked (%s)", strings.TrimSpace(changes[0][2:])), nil
	}
	listed, err := git.Run(ctx, "ls-files", "-v", "-z")
	if err != nil {
		return "", fmt.Errorf("git ls-files: %w", err)
	}
	for _, entry := range zeroSeparated(listed) {
		tag, name, _ := strings.Cut(entry, " ")
		switch {
		case tag == "S":
			return fmt.Sprintf("%s is marked skip-worktree", name), nil
		case tag != strings.ToUpper(tag):
			return fmt.Sprintf("%s is marked assume-unchanged", name), nil
		case tag != "H":
			return fmt.Sprintf("%s is not in a plain state (%s)", name, tag), nil
		}
	}
	// Only the committed ignore rules apply here: what this lists is untracked and hidden by a
	// person's own rules, which no clone has.
	// The allowed folders are left out by patterns, so git neither descends into them nor shows a
	// folder that holds nothing else.
	arguments := []string{"ls-files", "-z", "--others", "--directory", "--no-empty-directory", "--exclude-per-directory=.gitignore",
		"--exclude=.DS_Store"}
	for _, folder := range AgentFolders {
		arguments = append(arguments, "--exclude=/"+folder+"/")
	}
	for _, folder := range RegenerableFolders {
		arguments = append(arguments, "--exclude="+folder+"/")
	}
	hidden, err := git.Run(ctx, arguments...)
	if err != nil {
		return "", fmt.Errorf("git ls-files --others: %w", err)
	}
	for _, name := range zeroSeparated(hidden) {
		if !exempt(name) {
			return fmt.Sprintf("%s is hidden only by an ignore rule outside the committed .gitignore files", name), nil
		}
	}
	return "", nil
}

// exempt says whether a hidden untracked path is one cache-clean allows.
func exempt(name string) bool {
	parts := strings.Split(strings.TrimSuffix(name, "/"), "/")
	if slices.Contains(AgentFolders, parts[0]) || parts[len(parts)-1] == ".DS_Store" {
		return true
	}
	for _, part := range parts {
		if slices.Contains(RegenerableFolders, part) {
			return true
		}
	}
	return false
}

func zeroSeparated(out []byte) []string {
	var parts []string
	for _, part := range strings.Split(string(out), "\x00") {
		if part != "" {
			parts = append(parts, part)
		}
	}
	return parts
}

// Stamps are the identity and change times of each named file (paths from root), not following
// a link: two readings that differ show a file rewritten in between, even back to the same bytes.
// The access time is left out, since reading a file may change it.
func Stamps(root string, names []string) (map[string]unix.Stat_t, error) {
	stamps := make(map[string]unix.Stat_t, len(names))
	for _, name := range names {
		if !filepath.IsLocal(name) {
			return nil, fmt.Errorf("%q is not a path inside the checkout", name)
		}
		var info unix.Stat_t
		if err := unix.Lstat(filepath.Join(root, name), &info); err != nil {
			return nil, fmt.Errorf("%q could not be read: %w", name, err)
		}
		stamps[name] = unix.Stat_t{Dev: info.Dev, Ino: info.Ino, Mode: info.Mode, Size: info.Size, Mtim: info.Mtim, Ctim: info.Ctim}
	}
	return stamps, nil
}
