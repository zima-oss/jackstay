package testcache

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/gitcli"
)

// Clean says why the checkout at root is not cache-clean ("" when it is), the stricter check that
// gates the cache (land.md section 7.3), kept apart from the run log's `clean`. Cache-clean is:
// `git status --porcelain --untracked-files=all` empty; no entry marked skip-worktree or
// assume-unchanged; no untracked file hidden only by an ignore rule outside the committed
// .gitignore files (.git/info/exclude, a global excludes file), except a path the checkout's folder
// classes call disposable or salvage (made again by a tool, or an agent's own files; classes from
// the checkout's merged jackstay.json, config.Config.PathClasses). An error when git cannot answer.
func Clean(ctx context.Context, root string, classes config.PathClasses) (string, error) {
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
	// person's own rules, which no clone has. A folder that holds nothing else is listed whole, and
	// looked into only when a path inside it could have another class.
	hidden, err := git.Run(ctx, "ls-files", "-z", "--others", "--directory", "--no-empty-directory", "--exclude-per-directory=.gitignore")
	if err != nil {
		return "", fmt.Errorf("git ls-files --others: %w", err)
	}
	for _, name := range zeroSeparated(hidden) {
		names := []string{name}
		if folder := strings.TrimSuffix(name, "/"); folder != name && !classes.Uniform(folder) {
			files, err := git.Run(ctx, "ls-files", "-z", "--others", "--exclude-per-directory=.gitignore", "--", name)
			if err != nil {
				return "", fmt.Errorf("git ls-files --others: %w", err)
			}
			names = zeroSeparated(files)
		}
		for _, one := range names {
			if class, _ := classes.Class(strings.TrimSuffix(one, "/")); class != config.PathDisposable && class != config.PathSalvage {
				return fmt.Sprintf("%s is hidden only by an ignore rule outside the committed .gitignore files "+
					"(a tool's or an agent's files are allowed when paths.classes calls them disposable or salvage)", one), nil
			}
		}
	}
	return "", nil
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
