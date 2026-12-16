package guard

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/zima-oss/jackstay/internal/config"
)

// under says whether `inner` is strictly inside `folder`.
func under(inner, folder string) bool {
	folder = strings.TrimRight(folder, "/")
	return strings.HasPrefix(inner, folder+"/") && inner != folder
}

func atOrUnder(inner, folder string) bool {
	return inner == strings.TrimRight(folder, "/") || under(inner, folder)
}

// insideTemporary says whether a path is strictly inside a temporary folder (never one itself).
// /var/folders/xx/yyyy/T is a person's whole temporary folder: only what is inside one counts.
func (reader *reader) insideTemporary(target string) bool {
	for _, root := range reader.exact {
		if target == root {
			return false
		}
	}
	for _, root := range append(append([]string{}, temporaryRoots...), reader.exact...) {
		if under(target, root) {
			return true
		}
	}
	for _, root := range deepRoots {
		if under(target, root) && len(strings.Split(target[len(root)+1:], "/")) >= 4 {
			return true
		}
	}
	return false
}

var namesSomething = regexp.MustCompile(`[A-Za-z0-9]`)
var patternParts = regexp.MustCompile(`\[[^\]]*\]|[*?]`)

// named says whether one name of a path names something: `*`, `?*` and `.*` name everything.
func named(part string) bool {
	return namesSomething.MatchString(patternParts.ReplaceAllString(part, ""))
}

// namedInTemporary is false for everything right inside a temporary folder every session shares
// (`/tmp/*`, `"$TMPDIR"/*`): a pattern there takes every session's scratch at once.
func (reader *reader) namedInTemporary(target string) bool {
	for _, root := range reader.shared {
		root = strings.TrimRight(root, "/")
		if under(target, root) {
			first, _, _ := strings.Cut(target[len(root)+1:], "/")
			if !named(first) {
				return false
			}
		}
	}
	for _, root := range deepRoots {
		if under(target, root) {
			parts := strings.Split(target[len(root)+1:], "/")
			if len(parts) >= 4 && !named(parts[3]) {
				return false
			}
		}
	}
	return true
}

// workPlace says whether a path is at or under the project or the folder the call runs in, where
// that is inside a temporary folder.
func (reader *reader) workPlace(target string) bool {
	for _, place := range append([]string{reader.projectRoot}, reader.origins...) {
		if place != "" && reader.insideTemporary(place) && atOrUnder(target, place) {
			return true
		}
	}
	return false
}

// ownScratch says whether a path is under the session's own scratch folder, or a folder mktemp
// made in this command.
func (reader *reader) ownScratch(lexical, real string) bool {
	if under(lexical, freshFolder) {
		return true
	}
	inScratch := func(form string) bool {
		for _, root := range reader.scratch {
			if under(form, root) {
				return true
			}
		}
		return false
	}
	return inScratch(lexical) && inScratch(real)
}

// inCache says whether a path is in a per-user cache, which its tool makes again: a named folder
// strictly inside `~/.cache` or `~/Library/Caches`, or Go's build and module caches.
func (reader *reader) inCache(target string) bool {
	for _, root := range reader.caches {
		if under(target, root) {
			first, _, _ := strings.Cut(target[len(root)+1:], "/")
			if named(first) {
				return true
			}
		}
	}
	for _, root := range reader.goCaches {
		if atOrUnder(target, root) {
			return true
		}
	}
	return false
}

// settled is where deleting a path really deletes: links the line made, then links on disk, are
// followed. `into` says the path is entered (a trailing slash), so a link at its end is followed
// too. "" when a link leads somewhere that cannot be named.
func (reader *reader) settled(target string, into bool, links map[string]*string) string {
	target = flat(target)
	for range 4 {
		moved := false
		for link, leads := range links {
			if (target == link && into) || under(target, link) {
				if leads == nil {
					return ""
				}
				target = flat(*leads + target[len(link):])
				moved = true
				break
			}
		}
		if !moved {
			break
		}
	}
	if into {
		return realPathOfExisting(target)
	}
	return flat(path.Join(realPathOfExisting(path.Dir(target)), path.Base(target)))
}

// realPathOfExisting follows the links of the longest part of a path that exists.
func realPathOfExisting(target string) string {
	if resolved, err := filepath.EvalSymlinks(target); err == nil {
		return flat(resolved)
	}
	parent := path.Dir(target)
	if parent == target {
		return target
	}
	return flat(path.Join(realPathOfExisting(parent), path.Base(target)))
}

// disposableClass says whether an absolute path is disposable by the folder classes. Deletion by
// class is judged on a fixed path inside the checkout: strictly inside it, the path's class must be
// `disposable` and no entry of another class may apply below it (PathClasses.Uniform: the hook
// never walks the disk to settle a mixed folder). A path with a wildcard is judged by the fixed
// folder before its first wildcard, which must pass the same test: what the shell expands it to is
// under that folder. A wildcard counts only in the last name: in a folder the path enters, the
// shell may expand it through a link to anywhere. Nor may a folder the path enters inside the
// checkout be a link (each is looked at with lstat; no tree is walked). Outside the checkout a project's entries never count (A13): for a project of
// schema 4 or below, or outside any project, the disposable names of `jackstay:legacy@1` do; for
// one of schema 5, none.
func (reader *reader) disposableClass(target string) bool {
	if reader.projectRoot != "" && under(target, reader.projectRoot) && target != reader.projectRoot {
		relative := strings.TrimPrefix(strings.TrimPrefix(target, reader.projectRoot), "/")
		parts := strings.Split(relative, "/")
		for _, part := range parts[:len(parts)-1] {
			if strings.ContainsAny(part, "*?[") {
				return false // a wildcard in a folder the path enters
			}
		}
		if reader.linkInside(parts[:len(parts)-1]) {
			return false
		}
		fixed := parts
		if strings.ContainsAny(parts[len(parts)-1], "*?[") {
			fixed = parts[:len(parts)-1]
		}
		if len(fixed) == 0 {
			return false // a wildcard right in the checkout's root
		}
		folder := strings.Join(fixed, "/")
		class, _ := reader.classes.Class(folder)
		return class == config.PathDisposable && reader.classes.Uniform(folder)
	}
	if reader.projectRoot != "" && atOrUnder(target, reader.projectRoot) {
		return false
	}
	for _, part := range strings.Split(target, "/") {
		if part == "" {
			continue
		}
		if class, entry := reader.outside.Class(part); class == config.PathDisposable && !strings.Contains(entry, "/") {
			return true
		}
	}
	return false
}

// fixedTarget says whether a deletion target may be judged at all, before any path is cleaned and
// before any allowance (a temporary or cache folder, a class, an exception) is looked at: it has no
// `..`, a wildcard at most in its last name, and it enters no link (on disk, or one the line makes)
// below the folders the guard knows (temporary and cache folders, the checkout, the home folder),
// each folder on the way looked at with lstat. A `..` after a link, or a wildcard the shell expands
// through one, reaches what the cleaned path does not name.
func (reader *reader) fixedTarget(target string, here *state) bool {
	parts := strings.Split(strings.TrimRight(target, "/"), "/")
	for index, part := range parts {
		if part == ".." || (index < len(parts)-1 && strings.ContainsAny(part, "*?[")) {
			return false
		}
	}
	bases := here.places
	if path.IsAbs(target) {
		bases = []string{"/"}
	}
	for _, base := range bases {
		place := base
		for _, part := range parts[:len(parts)-1] {
			if part == "" || part == "." {
				continue
			}
			place = path.Join(place, part)
			_, made := here.links[place]
			info, err := os.Lstat(place)
			if (made || err == nil && info.Mode()&os.ModeSymlink != 0) && !reader.knownAbove(place) {
				return false
			}
		}
	}
	return true
}

// knownAbove says whether a folder is one the guard knows, or above one: a link there (`/tmp` to
// `/private/tmp`, a home folder elsewhere) is the machine's own, not one a target enters.
func (reader *reader) knownAbove(folder string) bool {
	known := append(append(append(append(append([]string{}, temporaryRoots...), deepRoots...), reader.exact...),
		reader.caches...), reader.goCaches...)
	known = append(known, reader.projectRoot, reader.home)
	for _, root := range known {
		if root != "" && atOrUnder(root, folder) {
			return true
		}
	}
	return false
}

// linkInside says whether a folder on the way from the checkout's root (each of the names given,
// in turn) is a symbolic link.
func (reader *reader) linkInside(folders []string) bool {
	place := reader.projectRoot
	for _, name := range folders {
		place = path.Join(place, name)
		if info, err := os.Lstat(place); err == nil && info.Mode()&os.ModeSymlink != 0 {
			return true
		}
	}
	return false
}

// disposableNames are the names the guard's refusal lists as free to delete: the project's
// disposable entries without `/`.
func (reader *reader) disposableNames() []string {
	var names []string
	for entry, class := range reader.classes.Classes {
		if class == config.PathDisposable && !strings.Contains(entry, "/") {
			names = append(names, entry)
		}
	}
	slices.Sort(names)
	return names
}

// disposableAt says whether removing an absolute path loses nothing.
func (reader *reader) disposableAt(target string, into bool, here *state) bool {
	lexical := flat(target)
	real := reader.settled(lexical, into, here.links)
	if real == "" {
		return false
	}
	roots := append(append(append([]string{}, temporaryRoots...), reader.exact...), deepRoots...)
	for _, form := range []string{lexical, real} {
		for _, root := range roots {
			if atOrUnder(root, form) {
				return false // a temporary folder itself, or something above one
			}
		}
	}
	if into && strings.ContainsAny(lexical, "*?[") {
		return false // entered, and which folders it is cannot be said: one may be a link out
	}
	if reader.insideTemporary(real) && reader.namedInTemporary(lexical) && reader.namedInTemporary(real) {
		// A named folder in a temporary folder is scratch, whoever made it, unless the call runs in
		// it or the project is there: then only the session's own scratch folder, or a folder
		// mktemp made in this command, goes. A git checkout goes only as a throwaway of the
		// session's own.
		if (reader.workPlace(lexical) || reader.workPlace(real)) && !reader.ownScratch(lexical, real) {
			return false
		}
		if strings.ContainsAny(path.Base(lexical), "*?[") {
			// Each folder the wildcard matches now (one folder read, no tree walked) is judged as
			// that path written out would be.
			matches, err := filepath.Glob(lexical)
			if err != nil {
				return false
			}
			for _, match := range matches {
				if !reader.disposableAt(match, false, here) {
					return false
				}
			}
			return true
		}
		found := reader.checkoutAround(real)
		return found == "" || reader.throwaway(found, here)
	}
	if reader.inCache(lexical) && reader.inCache(real) {
		return true
	}
	// The path as written must not enter a link inside the checkout either: what it resolves to
	// now is not what a wildcard or a later change may reach through it.
	if reader.projectRoot != "" && under(lexical, reader.projectRoot) {
		parts := strings.Split(strings.TrimPrefix(strings.TrimPrefix(lexical, reader.projectRoot), "/"), "/")
		if reader.linkInside(parts[:len(parts)-1]) {
			return false
		}
	}
	return reader.disposableClass(real)
}

// checkoutAround is the git checkout a path is in (a `.git` at it or above it inside the temporary
// folder), or one at any depth under it; "" when there is none.
func (reader *reader) checkoutAround(target string) string {
	if under(target, freshFolder) {
		return ""
	}
	for folder := target; ; {
		if fileExists(path.Join(folder, ".git")) {
			return folder
		}
		parent := path.Dir(folder)
		if parent == folder || !reader.insideTemporary(parent) {
			break
		}
		folder = parent
	}
	if info, err := os.Lstat(target); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return "" // the link itself goes: nothing under it is touched
	}
	// Any depth, links not followed; a tree of more than checkoutSearch folders counts as holding one.
	level, seen := []string{target}, 0
	for len(level) > 0 {
		var following []string
		for _, folder := range level {
			entries, err := os.ReadDir(folder)
			if err != nil {
				continue
			}
			for _, entry := range entries {
				if !entry.IsDir() {
					continue
				}
				child := path.Join(folder, entry.Name())
				if fileExists(path.Join(child, ".git")) {
					return child
				}
				if seen++; seen > checkoutSearch {
					return target
				}
				following = append(following, child)
			}
		}
		level = following
	}
	return ""
}

// checkoutSearch bounds the folders checkoutAround reads under a path for a git checkout.
const checkoutSearch = 20000

// throwaway says whether a checkout is one the command went to in a temporary folder of the
// session's own (a clone mktemp made, a scratch repository): what is uncommitted there is
// disposable. The folder the session runs in is never one.
func (reader *reader) throwaway(folder string, here *state) bool {
	if folder == "" {
		return false
	}
	real := reader.settled(folder, true, here.links)
	if real == "" || !reader.insideTemporary(real) {
		return false
	}
	for _, origin := range reader.origins {
		if atOrUnder(real, origin) || under(origin, real) {
			return false
		}
	}
	if under(real, freshFolder) {
		return true
	}
	var own []string
	for _, root := range reader.scratch {
		if under(real, root) {
			own = append(own, root)
		}
	}
	if len(own) == 0 {
		return false
	}
	top, common, ok := reader.questions.checkout(real)
	if !ok {
		return false
	}
	inOwn := func(target string) bool {
		for _, root := range own {
			if under(target, root) {
				return true
			}
		}
		return false
	}
	if !inOwn(common) {
		return false // a linked worktree of a repository elsewhere
	}
	for _, root := range own {
		if top == root {
			return false
		}
	}
	return inOwn(top)
}

// disposable says whether deleting a path and what is under it loses nothing, wherever the
// command may be running. Where the place is not known, nothing passes: deletion by class needs a
// path fixed inside the checkout.
func (reader *reader) disposable(target string, here *state) bool {
	into := strings.HasSuffix(target, "/") || strings.HasSuffix(target, "/.")
	if target == "" || !reader.fixedTarget(target, here) {
		return false
	}
	if path.IsAbs(target) {
		return reader.disposableAt(target, into, here)
	}
	if here.places == nil {
		return false
	}
	for _, folder := range here.places {
		if !reader.disposableAt(path.Join(folder, target)+map[bool]string{true: "/", false: ""}[into], into, here) {
			return false
		}
	}
	return true
}
