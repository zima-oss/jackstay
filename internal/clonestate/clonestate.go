// Package clonestate is the clone folder and the machine's list of known clones (W-151).
//
// The clone folder `C` is `<git common dir>/jackstay`: what every worktree of one clone shares
// and what goes when the clone goes (the locks of branch names and
// cards, and the card bindings of branches). Nothing under it is evidence.
//
// The known clones of a project are listed in `<jackstay home>/<project>/clones`, one absolute
// common dir per line. `jst start`, `jst setup` run inside a checkout and `jst adopt` add the
// clone they run in; a line is only ever appended (in one write, so a sandbox granted the file
// alone can add to it), and a line that no longer names a git common dir is left out when read.
// `jst tidy --projects` keeps the folder of a project with a known clone.
package clonestate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/durable"
	"github.com/zima-oss/jackstay/internal/flock"
	"github.com/zima-oss/jackstay/internal/gitcli"
	"github.com/zima-oss/jackstay/internal/homedir"
)

// FolderName is the clone folder's name inside the git common dir: the folder that already holds
// the repository's lock (`lock.scope` "repository").
const FolderName = flock.RepositoryFolder

// ListName is the known-clones list's name inside a project's folder of the jackstay home.
const ListName = "clones"

// listLimit bounds how much of the list is read.
const listLimit = 1 << 20

// gitTimeout bounds the one git call that finds a checkout's common dir.
const gitTimeout = 10 * time.Second

// Folder is the clone folder of the clone whose git common dir is common.
func Folder(common string) string { return filepath.Join(common, FolderName) }

// CommonDir is the absolute git common dir of the checkout around dir: the main checkout's .git,
// also from a linked worktree.
func CommonDir(dir string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	common, err := gitcli.Git{Dir: dir}.CommonDir(ctx)
	if err != nil {
		return "", err
	}
	if common == "" {
		return "", errors.New("git named no common dir")
	}
	return filepath.Clean(common), nil
}

// ListPath is the known-clones list of the project kept under marker (its marker name) in home.
func ListPath(home, marker string) string { return filepath.Join(home, marker, ListName) }

// Known are the known clones of the project kept under marker in home: each line that is an
// absolute path to a git common dir (it holds HEAD), once each, in the list's order. No list is
// no clone.
func Known(home, marker string) []string {
	data, err := durable.ReadLimited(ListPath(home, marker), listLimit)
	if err != nil {
		return nil
	}
	var found []string
	for _, line := range strings.Split(string(data), "\n") {
		common := strings.TrimSpace(line)
		if !filepath.IsAbs(common) || filepath.Clean(common) != common || slices.Contains(found, common) || !isCommonDir(common) {
			continue
		}
		found = append(found, common)
	}
	return found
}

// isCommonDir says common is a folder holding git's HEAD.
func isCommonDir(common string) bool {
	info, err := os.Stat(filepath.Join(common, "HEAD"))
	return err == nil && info.Mode().IsRegular()
}

// Remember adds common to the known clones of the project kept under marker in home, and makes
// its clone folder; added is false when it was known already. An error of the list names it.
func Remember(home, marker, common string) (added bool, err error) {
	if !filepath.IsAbs(common) || strings.ContainsAny(common, "\n\r") {
		return false, errors.New("a clone is named by an absolute path on one line: " + common)
	}
	common = filepath.Clean(common)
	if err := os.MkdirAll(Folder(common), 0o700); err != nil && !errors.Is(err, fs.ErrPermission) {
		return false, err
	}
	list := ListPath(home, marker)
	refused := func(err error) error { return fmt.Errorf("jackstay must be able to write the list %s (%w)", list, err) }
	data, err := durable.ReadLimited(list, listLimit)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, refused(err)
	}
	for _, line := range bytes.Split(data, []byte("\n")) {
		if string(bytes.TrimSpace(line)) == common {
			return false, nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(list), 0o700); err != nil {
		return false, refused(err)
	}
	file, err := os.OpenFile(list, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600) // #nosec G304 -- jackstay's own list under its home
	if err != nil {
		return false, refused(err)
	}
	// One write: lines added at once by two commands never mix.
	if _, err := file.WriteString(common + "\n"); err != nil {
		_ = file.Close()
		return false, refused(err)
	}
	return true, file.Close()
}

// Clone is one clone of a project: the project's marker name in the jackstay home and the clone's
// git common dir.
type Clone struct {
	Marker string `json:"project"`
	Common string `json:"common_dir"`
}

// Main is the clone's main checkout; "" when it has none (a bare repository, a git dir kept apart).
func (clone Clone) Main() string {
	if filepath.Base(clone.Common) != ".git" {
		return ""
	}
	return filepath.Dir(clone.Common)
}

// Find is the clone around dir, writing nothing; the zero Clone when dir is not inside a project
// (a jackstay.json at or above it) in a git repository. A broken jackstay.json still names its
// project here: what it holds is judged elsewhere.
func Find(dir string) (Clone, error) {
	root, path := config.Find(dir)
	if path == "" {
		return Clone{}, nil
	}
	common, err := CommonDir(dir)
	if errors.Is(err, gitcli.ErrNotRepository) {
		return Clone{}, nil
	} else if err != nil {
		return Clone{}, err
	}
	whole, _, _ := config.ReadResolved(path)
	return Clone{Marker: homedir.MarkerName(config.ProjectName(root, whole, dir)), Common: common}, nil
}

// RememberHere adds the clone around dir (Find) to the known clones of its project; common is ""
// when dir is in none.
func RememberHere(dir string) (common string, added bool, err error) {
	clone, err := Find(dir)
	if err != nil || clone.Common == "" {
		return "", false, err
	}
	home, err := homedir.Home()
	if err != nil {
		return "", false, err
	}
	added, err = Remember(home, clone.Marker, clone.Common)
	return clone.Common, added, err
}
