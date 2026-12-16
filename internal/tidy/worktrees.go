package tidy

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/procs"
	"github.com/zima-oss/jackstay/internal/proctree"
)

// tree is one record of `git worktree list --porcelain -z`.
type tree struct {
	path, head, branch string
	locked, prunable   bool
	bare, main         bool
}

// parseWorktrees reads `git worktree list --porcelain -z`; the first record is the main checkout.
func parseWorktrees(listed []byte) []tree {
	var found []tree
	for _, field := range strings.Split(string(listed), "\x00") {
		keyword, value, _ := strings.Cut(field, " ")
		if keyword == "worktree" {
			found = append(found, tree{path: value, main: len(found) == 0})
			continue
		}
		if len(found) == 0 {
			continue
		}
		current := &found[len(found)-1]
		switch keyword {
		case "HEAD":
			current.head = value
		case "branch":
			current.branch = strings.TrimPrefix(value, "refs/heads/")
		case "locked":
			current.locked = true
		case "prunable":
			current.prunable = true
		case "bare":
			current.bare = true
		}
	}
	return found
}

// classing is how tidy classes a worktree's ignored files: the folder classes of the project's
// jackstay.json in the main checkout (a file of schema 4 or below has `jackstay:legacy@1`'s, with its
// `guard.regenerable` names disposable), and where each entry came from.
type classing struct {
	classes config.PathClasses
	origin  func(entry string) string
	// problem is why a jackstay.json there gives no classes ("" when it does, or when there is no
	// jackstay.json and `jackstay:legacy@1`'s apply): then no worktree is removed.
	problem string
}

// classingOf reads the classes from the jackstay.json at or above folder (config.ClassesAt).
func classingOf(folder string) classing {
	classes, loaded, origins, err := config.ClassesAt(folder)
	if err != nil {
		return classing{classes: classes, origin: func(string) string { return config.Name }, problem: err.Error()}
	}
	return classing{classes: classes, origin: func(entry string) string { return loaded.ClassOrigin(entry, origins) }}
}

// A salvaged path is an ignored file or folder a worktree's removal moves into `jst trash` first:
// one classed salvage, or one no entry classes.
type salvaged struct {
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
	Class string `json:"class"` // "salvage" or "unclassified"
}

// A keptPath is an ignored file or folder classed keep, with the entry that classed it.
type keptPath struct {
	path, entry string
}

// ignoredFiles are a worktree's ignored files and folders by what its removal does with them.
type ignoredFiles struct {
	disposable []string
	salvage    []salvaged
	keep       []keptPath
}

// sort classes the ignored paths git named (a folder git names whole ends in `/`) of the worktree
// at root. A folder whose class could differ below it is looked into, name by name.
func (how classing) sort(root string, names []string) ignoredFiles {
	var found ignoredFiles
	for _, name := range names {
		how.place(root, strings.TrimSuffix(name, "/"), &found)
	}
	return found
}

func (how classing) place(root, relative string, found *ignoredFiles) {
	place := filepath.Join(root, filepath.FromSlash(relative))
	info, err := os.Lstat(place)
	if err != nil {
		return // gone since git looked: nothing of it to lose
	}
	if info.IsDir() && !how.classes.Uniform(relative) {
		entries, err := os.ReadDir(place)
		if err == nil {
			for _, entry := range entries {
				how.place(root, relative+"/"+entry.Name(), found)
			}
			return
		}
	}
	switch class, entry := how.classes.Class(relative); class {
	case config.PathDisposable:
		found.disposable = append(found.disposable, relative)
	case config.PathKeep:
		found.keep = append(found.keep, keptPath{path: relative, entry: entry})
	default:
		if class == "" {
			class = "unclassified"
		}
		found.salvage = append(found.salvage, salvaged{Path: relative, Bytes: sizeOf(place), Class: class})
	}
}

// sizeOf is the bytes of the files under place, links not followed.
func sizeOf(place string) int64 {
	var total int64
	_ = filepath.WalkDir(place, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // what cannot be read is counted as nothing
		}
		if info, err := entry.Info(); err == nil && info.Mode().IsRegular() {
			total += info.Size()
		}
		return nil
	})
	return total
}

// megabytes is bytes in whole megabytes (MiB), rounded up.
func megabytes(bytes int64) int64 {
	return (bytes + 1<<20 - 1) >> 20
}

// sizeText is bytes for a person: kilobytes below a megabyte, else megabytes, rounded up.
func sizeText(bytes int64) string {
	if bytes < 1<<20 {
		return fmt.Sprintf("%d KB", (bytes+1023)>>10)
	}
	return fmt.Sprintf("%d MB", megabytes(bytes))
}

// reasons are why the ignored files keep the worktree: a path classed keep, or more to salvage than
// `paths.salvage_limit_mb`. Each names the entry or key that decided and how to change it.
func (how classing) reasons(found ignoredFiles) []reason {
	var reasons []reason
	if len(found.keep) > 0 {
		var said []string
		for _, one := range found.keep {
			said = append(said, fmt.Sprintf("%s is keep (paths.classes.%q from %s)", one.path, one.entry, how.origin(one.entry)))
		}
		reasons = append(reasons, reason{ID: whyClassKeep, Detail: some(said) +
			": give it another class in paths.classes to let tidy remove the worktree"})
	}
	var total int64
	for _, one := range found.salvage {
		total += one.Bytes
	}
	if limit := how.classes.SalvageLimitMB; total > int64(limit)<<20 {
		biggest := slices.Clone(found.salvage)
		sort.SliceStable(biggest, func(first, second int) bool { return biggest[first].Bytes > biggest[second].Bytes })
		var said []string
		for _, one := range biggest {
			said = append(said, one.Path+" "+sizeText(one.Bytes))
		}
		reasons = append(reasons, reason{ID: whySalvageLimit, Detail: fmt.Sprintf(
			"%d MB to salvage over paths.salvage_limit_mb %d (%s): classify them in paths.classes, or raise the limit "+
				"(jst check --effective --origins shows the classes)", megabytes(total), limit, some(said))})
	}
	return reasons
}

// statusReasons are what `git status --porcelain=v1 -z --ignored=matching --untracked-files=all`
// and `git ls-files -v -z` of a worktree say would be lost, and the ignored paths it names (their
// class decides what becomes of them).
func statusReasons(status, listed []byte) ([]reason, []string) {
	var changed, ignored, hidden []string
	entries := strings.Split(string(status), "\x00")
	for index := 0; index < len(entries); index++ {
		entry := entries[index]
		if len(entry) < 4 {
			continue
		}
		code, name := entry[:2], entry[3:]
		if code == "!!" {
			ignored = append(ignored, name)
			continue
		}
		changed = append(changed, name)
		if code[0] == 'R' || code[0] == 'C' {
			index++ // the rename's or copy's source follows as a field of its own
		}
	}
	for _, entry := range strings.Split(string(listed), "\x00") {
		if len(entry) > 2 && (entry[0] == 'S' || unicode.IsLower(rune(entry[0]))) {
			hidden = append(hidden, entry[2:])
		}
	}
	var reasons []reason
	if len(hidden) > 0 {
		reasons = append(reasons, reason{ID: whyHiddenEdits,
			Detail: fmt.Sprintf("%d marked skip-worktree or assume-unchanged (git does not show their edits): %s", len(hidden), some(hidden))})
	}
	if len(changed) > 0 {
		reasons = append(reasons, reason{ID: whyUncommitted, Detail: fmt.Sprintf("%d uncommitted or untracked: %s", len(changed), some(changed))})
	}
	return reasons, ignored
}

func some(names []string) string {
	if len(names) > 5 {
		return strings.Join(names[:5], ", ") + " …"
	}
	return strings.Join(names, ", ")
}

// treeReasons are what in the worktree at folder would be lost (none: nothing), and its ignored
// files by class.
func treeReasons(ctx context.Context, folder string, how classing) ([]reason, ignoredFiles) {
	here := repo{dir: folder}
	status, err := here.run(ctx, "status", "--porcelain=v1", "-z", "--ignored=matching", "--untracked-files=all")
	if err != nil {
		return []reason{{ID: whyStatusFailed, Detail: "git status failed: " + gitSaid(err, 200)}}, ignoredFiles{}
	}
	listed, err := here.run(ctx, "ls-files", "-v", "-z")
	if err != nil {
		return []reason{{ID: whyStatusFailed, Detail: "git ls-files failed: " + gitSaid(err, 200)}}, ignoredFiles{}
	}
	reasons, ignored := statusReasons(status, listed)
	found := how.sort(folder, ignored)
	return append(reasons, how.reasons(found)...), found
}

// A holder is a process whose working folder is in a worktree.
type holder struct {
	PID  int    `json:"pid"`
	Name string `json:"name"`
}

// seen is what a process view found for a folder: the processes working in it, whether the view
// is complete, and the processes it could not see (still running, their folder never named), each
// named from the process table.
type seen struct {
	holders  []holder
	complete bool
	unseen   []holder
}

// processView is the processes whose working folder is folder or inside it, and whether that view
// is complete.
type processView func(ctx context.Context, folder string) (seen, error)

// realProcesses is proctree's view (lsof checked against the process table, a process it missed
// asked about again by its id), named from the table.
func realProcesses(ctx context.Context, folder string) (seen, error) {
	view, err := proctree.FoldersInside(ctx, folder)
	if err != nil {
		return seen{}, err
	}
	table, _ := procs.ReadTable() // names only: a process unnamed is still named by its id
	found := seen{complete: view.Complete, holders: make([]holder, 0, len(view.Inside))}
	for pid := range view.Inside {
		found.holders = append(found.holders, holder{PID: pid, Name: table[pid].Name})
	}
	sort.Slice(found.holders, func(left, right int) bool { return found.holders[left].PID < found.holders[right].PID })
	for _, pid := range view.Unseen {
		found.unseen = append(found.unseen, holder{PID: pid, Name: table[pid].Name})
	}
	return found, nil
}

// named is up to four processes as "name (pid)", and how many more.
func named(processes []holder) string {
	var names []string
	for _, one := range processes[:min(len(processes), 4)] {
		name := one.Name
		if name == "" {
			name = "?"
		}
		names = append(names, fmt.Sprintf("%s (%d)", name, one.PID))
	}
	if more := len(processes) - len(names); more > 0 {
		names = append(names, fmt.Sprintf("%d more", more))
	}
	return strings.Join(names, ", ")
}

// processReasons keep a worktree a process works in, or whose processes cannot all be seen.
func processReasons(found seen, err error) []reason {
	if err != nil {
		return []reason{{ID: whyProcessUnusable, Detail: "the process table could not be read (" + err.Error() +
			"), so whether something works there is unknown"}}
	}
	var reasons []reason
	switch {
	case found.complete:
	case len(found.unseen) > 0 && len(found.unseen) <= 8:
		// A few processes of this account that lsof never named, asked about again by id: a
		// process it cannot see (another account's view of it), not the sandbox.
		reasons = append(reasons, reason{ID: whyProcessPartial,
			Detail: "lsof never named the working folder of " + named(found.unseen) +
				", still running, so whether it works there is unknown"})
	default:
		reasons = append(reasons, reason{ID: whyProcessPartial,
			Detail: "lsof did not list every process of this account (inside the agent sandbox it lists only its own), so whether something works there is unknown"})
	}
	if len(found.holders) > 0 {
		reasons = append(reasons, reason{ID: whyInUse, Detail: "in use: " + named(found.holders)})
	}
	return reasons
}

// pruneRecords removes only records of the requested paths whose folders are still gone.
// Every requested path gets its own outcome, including when the admin record cannot be read.
func pruneRecords(ctx context.Context, main string, paths []string) []action {
	bounded, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	common, err := repo{dir: main}.git().CommonDir(bounded)
	if err != nil {
		return failedPrunes(paths, "git rev-parse failed: "+gitSaid(err, 160))
	}
	folder := filepath.Join(common, "worktrees")
	names, err := os.ReadDir(folder)
	if err != nil {
		return failedPrunes(paths, "could not read worktree records: "+err.Error())
	}
	result := failedPrunes(paths, "no matching worktree record could be verified")
	type record struct{ admin, place, gitdir string }
	matches := make([][]record, len(paths))
	wanted := make(map[string]int, len(paths))
	for index, place := range paths {
		wanted[filepath.Clean(place)] = index
		wanted[realPath(place)] = index
	}
	for _, entry := range names {
		if !entry.IsDir() {
			continue
		}
		admin := filepath.Join(folder, entry.Name())
		pointed, err := os.ReadFile(filepath.Join(admin, "gitdir"))
		if err != nil {
			continue
		}
		gitdir := strings.TrimSpace(string(pointed))
		if filepath.Base(gitdir) != ".git" {
			continue
		}
		if !filepath.IsAbs(gitdir) {
			gitdir = filepath.Join(admin, gitdir) // worktree.useRelativePaths
		}
		place := filepath.Dir(filepath.Clean(gitdir))
		index, found := wanted[place]
		if !found {
			index, found = wanted[realPath(place)]
		}
		if found {
			matches[index] = append(matches[index], record{admin: admin, place: place, gitdir: string(pointed)})
		}
	}
	for index, matched := range matches {
		switch len(matched) {
		case 0:
		case 1:
			record := matched[0]
			if err := pruneRecord(bounded, record.admin, record.place, record.gitdir); err != nil {
				result[index].Detail = err.Error()
				continue
			}
			result[index].ID = didPrune
			result[index].Detail = "the folder is still gone"
		default:
			result[index].Detail = "more than one worktree record points to this folder"
		}
	}
	return result
}

func failedPrunes(paths []string, why string) []action {
	result := make([]action, 0, len(paths))
	for _, place := range paths {
		result = append(result, action{ID: didFailPrune, Target: place, Detail: why})
	}
	return result
}

func pruneRecord(ctx context.Context, admin, place, expectedGitdir string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := os.Lstat(place); err == nil { // #nosec G703 -- inspect the worktree path recorded by Git
		return errors.New("the worktree folder exists again")
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("checking the worktree folder: %w", err)
	}
	if _, err := os.Lstat(filepath.Join(admin, "locked")); err == nil {
		return errors.New("the worktree is now locked")
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("checking the worktree lock: %w", err)
	}
	current, err := os.ReadFile(filepath.Join(admin, "gitdir"))
	if err != nil {
		return fmt.Errorf("rechecking the worktree record: %w", err)
	}
	if string(current) != expectedGitdir {
		return errors.New("the worktree record changed during pruning")
	}
	return os.RemoveAll(admin)
}
