package runstate

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/zima-oss/jackstay/internal/homedir"
	"github.com/zima-oss/jackstay/internal/pinned"
)

const (
	// KeepDays is how long an untouched commit folder is kept by Prune.
	KeepDays = 30
	// ProjectCap is the most bytes a project's commit folders hold after a Prune.
	ProjectCap int64 = 2 << 30
)

// Folders says where the run-state folders are and how a Prune or a Measure reads them; every
// field has a default, and a test gives its own.
type Folders struct {
	// Root is the folder that holds one folder per project (default: run-state under the cache root).
	Root string
	// Now is the clock (default time.Now).
	Now func() time.Time
	// Alive says whether the process an owner file names still runs (default: the machine's).
	Alive func(words string) bool
	// Size is the bytes of a folder (default: the sizes of the regular files under it).
	Size func(folder string) int64
	// Cap is the bytes a project may hold (default ProjectCap).
	Cap int64
}

// Usage is what one project's commit folders take.
type Usage struct {
	Project string `json:"project"`
	Folders int    `json:"folders"`
	Bytes   int64  `json:"bytes"`
}

// Pruned is what a Prune removed.
type Pruned struct {
	// Aged folders were untouched for KeepDays; Capped were the oldest of a project over its cap.
	Aged   int   `json:"aged"`
	Capped int   `json:"capped"`
	Bytes  int64 `json:"bytes"`
	// Over are the projects still over the cap because the folders left have a live owner.
	Over []string `json:"over,omitempty"`
}

func (folders Folders) root() (string, error) {
	if folders.Root != "" {
		return folders.Root, nil
	}
	cache, err := homedir.CacheRoot()
	if err != nil {
		return "", err
	}
	return filepath.Join(cache, "run-state"), nil
}

func (folders Folders) now() time.Time {
	if folders.Now == nil {
		return time.Now()
	}
	return folders.Now()
}

func (folders Folders) alive() func(string) bool {
	if folders.Alive != nil {
		return folders.Alive
	}
	return func(words string) bool { return pinned.Alive(OwnerPrefix, words) }
}

func (folders Folders) size(folder string) int64 {
	if folders.Size != nil {
		return folders.Size(folder)
	}
	return TreeSize(folder)
}

func (folders Folders) limit() int64 {
	if folders.Cap > 0 {
		return folders.Cap
	}
	return ProjectCap
}

// TreeSize is the bytes of the regular files under folder; what it cannot read counts as nothing.
func TreeSize(folder string) int64 {
	var total int64
	_ = filepath.WalkDir(folder, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if entry.Type().IsRegular() {
			if info, err := entry.Info(); err == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total
}

type commit struct {
	path     string
	modified time.Time
	bytes    int64
	live     bool
}

// projects are the commit folders of each project, oldest first, and the project names, sorted.
func (folders Folders) projects(root string) (map[string][]commit, []string, error) {
	entries, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	found := map[string][]commit{}
	var names []string
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		names = append(names, name)
		inside, err := os.ReadDir(filepath.Join(root, name))
		if err != nil {
			continue
		}
		for _, each := range inside {
			info, err := each.Info()
			if !each.IsDir() || err != nil {
				continue
			}
			path := filepath.Join(root, name, each.Name())
			found[name] = append(found[name], commit{path: path, modified: info.ModTime(),
				bytes: folders.size(path), live: liveOwner(path, folders.alive())})
		}
		sort.SliceStable(found[name], func(first, second int) bool {
			one, other := found[name][first], found[name][second]
			if !one.modified.Equal(other.modified) {
				return one.modified.Before(other.modified)
			}
			return one.path < other.path
		})
	}
	sort.Strings(names)
	return found, names, nil
}

// Measure is what each project's commit folders take, projects by name.
func (folders Folders) Measure() ([]Usage, error) {
	root, err := folders.root()
	if err != nil {
		return nil, err
	}
	found, names, err := folders.projects(root)
	if err != nil {
		return nil, err
	}
	var usage []Usage
	for _, name := range names {
		each := Usage{Project: name, Folders: len(found[name])}
		for _, folder := range found[name] {
			each.Bytes += folder.bytes
		}
		usage = append(usage, each)
	}
	return usage, nil
}

// Prune removes the commit folders untouched for KeepDays, then the oldest of each project that is
// still over its cap. A folder with a live owner is never removed.
func (folders Folders) Prune() (Pruned, error) {
	var pruned Pruned
	root, err := folders.root()
	if err != nil {
		return pruned, err
	}
	found, names, err := folders.projects(root)
	if err != nil {
		return pruned, err
	}
	now := folders.now()
	for _, name := range names {
		var kept []commit
		var total int64
		for _, folder := range found[name] {
			if !folder.live && now.Sub(folder.modified) > KeepDays*24*time.Hour && os.RemoveAll(folder.path) == nil {
				pruned.Aged++
				pruned.Bytes += folder.bytes
				continue
			}
			kept = append(kept, folder)
			total += folder.bytes
		}
		for _, folder := range kept {
			if total <= folders.limit() {
				break
			}
			if folder.live || os.RemoveAll(folder.path) != nil {
				continue
			}
			pruned.Capped++
			pruned.Bytes += folder.bytes
			total -= folder.bytes
		}
		if total > folders.limit() {
			pruned.Over = append(pruned.Over, name)
		}
		_ = os.Remove(filepath.Join(root, name)) // only when it is empty
	}
	return pruned, nil
}
