// Package runstate makes the run-state folder of a range or clean-copy run: a folder a test script
// may keep its own resume state in, keyed by project and commit and outside the clean copy, so a
// restarted run on the same commit finds what the earlier one left.
// jackstay writes nothing in it but owner files, takes no lock on it and reads nothing else from it.
package runstate

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/zima-oss/jackstay/internal/homedir"
	"github.com/zima-oss/jackstay/internal/pinned"
)

// Variable names the folder for the commands of a run.
const Variable = homedir.RunStateVariable

// OwnerPrefix begins the words of an owner file.
const OwnerPrefix = "jst run-state "

// MaxCommitFolders is how many commit folders a project keeps, enforced when one is made.
const MaxCommitFolders = 20

// Request is one folder to make.
type Request struct {
	Project string
	Commit  string
	// Alive says whether the process the words of an owner file name still runs (nil: the machine's).
	Alive func(words string) bool
}

// State is a folder made, owned by this run until Release.
type State struct {
	// Folder is the path given to the commands.
	Folder string
	owner  string
}

// Make makes the folder of the commit (0700) and this run's owner file in it, then keeps the
// project to MaxCommitFolders. Its error says why the folder could not be made.
func Make(request Request) (*State, error) {
	root, err := homedir.CacheRoot()
	if err != nil {
		return nil, err
	}
	if request.Commit == "" || request.Commit != filepath.Base(request.Commit) || request.Commit == "." || request.Commit == ".." {
		return nil, fmt.Errorf("not a commit: %q", request.Commit)
	}
	alive := request.Alive
	if alive == nil {
		alive = func(words string) bool { return pinned.Alive(OwnerPrefix, words) }
	}
	projectFolder := filepath.Join(root, "run-state", homedir.MarkerName(request.Project))
	folder := filepath.Join(projectFolder, request.Commit)
	owners := filepath.Join(folder, "owners")
	if err := os.MkdirAll(owners, 0o700); err != nil {
		return nil, err
	}
	state := &State{Folder: folder, owner: filepath.Join(owners, pinned.RandomName())}
	if err := os.WriteFile(state.owner, []byte(pinned.OwnWords(OwnerPrefix)+"\n"), 0o600); err != nil {
		return nil, err
	}
	// The newest folders are the ones in use: a run touches its folder.
	now := time.Now()
	_ = os.Chtimes(folder, now, now)
	liveOwner(folder, alive)
	enforce(projectFolder, request.Commit, alive)
	return state, nil
}

// Release removes this run's owner file; the folder stays for the next run.
func (state *State) Release() {
	if state != nil && state.owner != "" {
		_ = os.Remove(state.owner)
	}
}

// liveOwner removes the owner files of dead processes and says whether one is left that lives.
func liveOwner(folder string, alive func(words string) bool) bool {
	owners := filepath.Join(folder, "owners")
	entries, err := os.ReadDir(owners)
	if err != nil {
		return false
	}
	living := false
	for _, entry := range entries {
		path := filepath.Join(owners, entry.Name())
		words, err := os.ReadFile(path) // #nosec G304 -- jackstay's own file
		if err != nil || alive(string(words)) {
			living = true
			continue
		}
		_ = os.Remove(path)
	}
	return living
}

// enforce removes the oldest commit folders without a live owner while the project holds more than
// MaxCommitFolders. One directory read; the folder of keep is never removed.
func enforce(projectFolder, keep string, alive func(words string) bool) {
	entries, err := os.ReadDir(projectFolder)
	if err != nil || len(entries) <= MaxCommitFolders {
		return
	}
	type commitFolder struct {
		name     string
		modified time.Time
	}
	var folders []commitFolder
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		folders = append(folders, commitFolder{entry.Name(), info.ModTime()})
	}
	sort.SliceStable(folders, func(first, second int) bool {
		if !folders[first].modified.Equal(folders[second].modified) {
			return folders[first].modified.Before(folders[second].modified)
		}
		return folders[first].name < folders[second].name
	})
	excess := len(folders) - MaxCommitFolders
	for _, each := range folders {
		if excess <= 0 {
			break
		}
		path := filepath.Join(projectFolder, each.name)
		if each.name == keep || liveOwner(path, alive) {
			continue
		}
		if os.RemoveAll(path) == nil {
			excess--
		}
	}
}
