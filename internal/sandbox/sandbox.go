// Package sandbox reads Claude Code's Bash sandbox settings for jackstay: what the sandbox must be let
// to write, what it must not, and the change `jst setup` makes in a project's own
// `.claude/settings.local.json`. jackstay never writes the account's `~/.claude/settings.json`: an
// entry there would open one project's folders to every other project's sessions.
package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/zima-oss/jackstay/internal/clonestate"
	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/gitcli"
	"github.com/zima-oss/jackstay/internal/homedir"
)

// The jackstay home holds two kinds of things. Some jst writes while an agent's Bash command
// runs inside Claude Code's sandbox: the journal, the heavy-suite lock with its queue and holder,
// session chat, background jobs, the brief, ids and the trash. The rest is evidence jackstay later
// trusts: receipts and failure notes, review rounds, the run log, the adopted
// delivery and the expected projects. The sandbox may write the first and only read the second,
// so an agent cannot forge a pass it did not run (#59, W-090). `jst test` and `jst review` record
// evidence, so they run outside the sandbox; `jst test` refuses to run inside it.
//
// Hooks and stdio MCP servers run outside the sandbox (the guard's guard-seen marks, `jst chat
// serve`), so they need no grant.

// sharedGrants are the paths under `<home>/.all` the sandbox may write.
var sharedGrants = []string{"telemetry", "procs", "chat", "session-chat", "context-brief", "heavy-suite.lock", "heavy-suite.lock.queue",
	"heavy-suite.lock.holder"}

// projectGrants are the paths under `<home>/<project>` the sandbox may write. Test outputs and
// durations are not among them: `jst test` runs outside the sandbox, since it records evidence.
// The known-clones list is, so a sandboxed `jst start` can add its clone.
var projectGrants = []string{"telemetry", "ids", clonestate.ListName}

// homeGrants are the paths directly under `<home>` the sandbox may write.
var homeGrants = []string{".trash"}

// sharedEvidence and projectEvidence are paths the sandbox must not write; doctor checks them.
var (
	sharedEvidence  = []string{"runs.jsonl", "runs.1.jsonl", "reviews", "review-pool", "delivery", "expected-projects"}
	projectEvidence = []string{"receipts", "reviews"}
)

// AccountSettings is the account's Claude Code settings, which jackstay only reads (tests give their
// own).
var AccountSettings = func() string {
	return filepath.Join(homedir.AccountHome(), ".claude", "settings.json")
}

// LocalSettings is the settings file jst setup writes, below a clone's main checkout: one person's, on one
// machine, and in effect in that clone's linked worktrees and subdirectories too.
const LocalSettings = ".claude/settings.local.json"

// Scope is what the sandbox is judged for: the jackstay home, the clone a command runs in (the zero
// Clone outside a project) and every path that is evidence.
type Scope struct {
	// Account, Project and Local are the settings files a session's sandbox is merged from, the
	// weakest first. Project and Local are "" outside a project, and in a clone with no main checkout.
	Account, Project, Local string

	home     string
	clone    clonestate.Clone
	evidence []string
	rules    rules
}

// NewScope reads the settings files for the clone. Evidence is that of every project folder in home
// (an older mark does not make its receipts any less trusted), of each expected project, of the
// clone's own, and the test cache's `test/` folder (cacheTest, "" for none).
func NewScope(account, home string, clone clonestate.Clone, expectedProjects []string, cacheTest string) Scope {
	scope := Scope{Account: account, home: home, clone: clone}
	if main := clone.Main(); main != "" {
		scope.Project = filepath.Join(main, ".claude", "settings.json")
		scope.Local = filepath.Join(main, filepath.FromSlash(LocalSettings))
	}
	if cacheTest != "" {
		scope.evidence = append(scope.evidence, cacheTest)
	}
	for _, name := range sharedEvidence {
		scope.evidence = append(scope.evidence, filepath.Join(home, homedir.Shared, name))
	}
	for _, project := range evidenceProjects(home, append(slices.Clone(expectedProjects), clone.Marker)) {
		for _, name := range projectEvidence {
			scope.evidence = append(scope.evidence, filepath.Join(home, project, name))
		}
	}
	scope.rules = readRules(scope.Account, scope.Project, scope.Local)
	return scope
}

// gitTimeout bounds the one git call that finds a checkout's top.
const gitTimeout = 10 * time.Second

// FindClone is the clone around dir whose project's grants it may hold: the zero Clone outside a git
// checkout, and where the nearest jackstay.json lies above the checkout's top. That one is another
// project's: a checkout nested in it must not get its grants.
func FindClone(dir string) (clonestate.Clone, error) {
	clone, err := clonestate.Find(dir)
	if err != nil || clone.Common == "" {
		return clonestate.Clone{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	top, err := gitcli.Git{Dir: dir}.Line(ctx, "rev-parse", "--show-toplevel")
	var exit *gitcli.ExitError
	if errors.As(err, &exit) { // inside a git folder, not a checkout
		return clonestate.Clone{}, nil
	} else if err != nil {
		return clonestate.Clone{}, err
	}
	topInfo, err := os.Stat(top)
	if err != nil {
		return clonestate.Clone{}, err
	}
	root, _ := config.Find(dir)
	for folder := root; ; folder = filepath.Dir(folder) {
		if info, err := os.Stat(folder); err == nil && os.SameFile(info, topInfo) {
			return clone, nil
		}
		if filepath.Dir(folder) == folder {
			return clonestate.Clone{}, nil
		}
	}
}

// Here is the scope of the clone around dir on this machine.
func Here(dir string) (Scope, error) {
	clone, err := FindClone(dir)
	if err != nil {
		return Scope{}, err
	}
	home, err := homedir.Home()
	if err != nil {
		return Scope{}, err
	}
	return NewScope(AccountSettings(), home, clone, nil, ""), nil
}

// evidenceProjects are the marker names of the project folders in home, and named ("" is none), sorted.
func evidenceProjects(home string, named []string) []string {
	found := map[string]bool{}
	if entries, err := os.ReadDir(home); err == nil {
		for _, entry := range entries {
			if entry.IsDir() && !strings.HasPrefix(entry.Name(), ".") {
				found[entry.Name()] = true
			}
		}
	}
	for _, marker := range named {
		if marker != "" {
			found[marker] = true
		}
	}
	names := make([]string, 0, len(found))
	for name := range found {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Enabled says the session's sandbox is on.
func (scope Scope) Enabled() bool { return scope.rules.enabled }

// InProject says the scope has a project whose local settings can hold its grants.
func (scope Scope) InProject() bool { return scope.Local != "" }

// Grants are the paths the sandbox must be let to write for this project and clone, in a fixed
// order: shared, home, the project's, then the clone folder.
func (scope Scope) Grants() []string {
	return append(scope.stateGrants(), scope.cloneGrants()...)
}

// stateGrants are the grants under the jackstay home; none outside a project.
func (scope Scope) stateGrants() []string {
	if !scope.InProject() {
		return nil
	}
	var grants []string
	for _, name := range sharedGrants {
		grants = append(grants, filepath.Join(scope.home, homedir.Shared, name))
	}
	for _, name := range homeGrants {
		grants = append(grants, filepath.Join(scope.home, name))
	}
	for _, name := range projectGrants {
		grants = append(grants, filepath.Join(scope.home, scope.clone.Marker, name))
	}
	return grants
}

// cloneGrants is the clone folder; none outside a project, and none when the folder is a link or
// covers or lies inside an evidence path.
func (scope Scope) cloneGrants() []string {
	if !scope.InProject() {
		return nil
	}
	folder := clonestate.Folder(scope.clone.Common)
	if info, err := os.Lstat(folder); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return nil
	}
	for _, evidence := range scope.evidence {
		if exposing([]any{folder}, realPath(evidence)) != "" || exposing([]any{evidence}, realPath(folder)) != "" {
			return nil
		}
	}
	return []string{folder}
}

// fileRules are one settings file's sandbox write rules.
type fileRules struct {
	path        string
	allow, deny []any
}

// rules are the write rules a session's sandbox has: Claude Code merges the lists of its settings
// files, and the strongest file that says so turns the sandbox on or off.
type rules struct {
	enabled bool
	files   []fileRules
}

// readRules reads the settings files, the weakest first ("" is none). A file that is absent or cannot
// be read as settings says nothing.
func readRules(paths ...string) rules {
	var merged rules
	for _, path := range paths {
		if path == "" {
			continue
		}
		data, err := os.ReadFile(path) // #nosec G304 -- Claude Code's settings files
		if err != nil {
			continue
		}
		var settings struct {
			Sandbox struct {
				Enabled    any `json:"enabled"`
				Filesystem struct {
					AllowWrite []any `json:"allowWrite"`
					DenyWrite  []any `json:"denyWrite"`
				} `json:"filesystem"`
			} `json:"sandbox"`
		}
		if json.Unmarshal(data, &settings) != nil {
			continue
		}
		if enabled, isBool := settings.Sandbox.Enabled.(bool); isBool {
			merged.enabled = enabled
		}
		filesystem := settings.Sandbox.Filesystem
		merged.files = append(merged.files, fileRules{path: path, allow: filesystem.AllowWrite, deny: filesystem.DenyWrite})
	}
	return merged
}

// denying is the first denyWrite entry of any file that stops a write to real or inside it, and its
// file; "" when none does.
func (merged rules) denying(real string) (entry, path string) {
	for _, file := range merged.files {
		if entry := exposing(file.deny, real); entry != "" {
			return entry, file.path
		}
	}
	return "", ""
}

// denied says a denyWrite entry of any file covers the whole of real.
func (merged rules) denied(real string) bool {
	return slices.ContainsFunc(merged.files, func(file fileRules) bool { return covering(file.deny, real) != "" })
}

// granted says the local settings let the sandbox write real. An entry in the account's file does not
// count: it opens the folder to every project's sessions. Nor does one in the committed file: it
// does not reach a session opened in a subdirectory.
func (scope Scope) granted(real string) bool {
	return slices.ContainsFunc(scope.rules.files, func(file fileRules) bool {
		return file.path == scope.Local && covering(file.allow, real) != ""
	})
}

// BlocksState says what to tell the owner when Claude Code's Bash sandbox is on and may not write
// one of this project's grants under the jackstay home: `jst id next`, `jst bg` or `jst lock` then fail
// in a sandboxed session and its journal is lost (W-008), and the fix for that case (W-078). ""
// when it may, and outside a project.
func (scope Scope) BlocksState() (blocked, fix string) {
	return scope.blocks(scope.stateGrants(), "jst cannot keep its logs, locks, chat or jobs in a sandboxed session (W-008).")
}

// BlocksCloneState is BlocksState for the clone folder: a sandboxed session then cannot take the
// locks or write the card bindings kept there.
func (scope Scope) BlocksCloneState() (blocked, fix string) {
	return scope.blocks(scope.cloneGrants(), "`jst start` in a sandboxed session cannot take the locks or write the card bindings kept there.")
}

func (scope Scope) blocks(grants []string, consequence string) (blocked, fix string) {
	if !scope.Enabled() {
		return "", ""
	}
	var missing []string
	for _, grant := range grants {
		real := realPath(grant)
		if entry, path := scope.rules.denying(real); entry != "" {
			fix := deniedFix(entry, grant, path)
			if grant != clonestate.Folder(scope.clone.Common) {
				fix += "; or set JACKSTAY_HOME to an absolute folder no denyWrite entry covers and run `jst setup` in this project again"
			}
			return fmt.Sprintf("Claude Code's Bash sandbox denies writing %s (%q in sandbox.filesystem.denyWrite of %s, which wins over "+
				"allowWrite): %s", grant, entry, path, consequence), fix
		}
		if !scope.granted(real) {
			missing = append(missing, grant)
		}
	}
	if len(missing) == 0 {
		return "", ""
	}
	return fmt.Sprintf("Claude Code's Bash sandbox is on here and sandbox.filesystem.allowWrite of %s does not cover %s (only entries there count: one in %s "+
			"opens the folder to every project's sessions, and one in the project's committed settings does not reach a session opened in a "+
			"subdirectory): %s", scope.Local, strings.Join(missing, ", "), scope.Account, consequence),
		fmt.Sprintf("`jst setup`, run in this project outside the sandbox, adds what is missing to sandbox.filesystem.allowWrite in %s", scope.Local)
}

// deniedFix is the fix when a denyWrite entry stops jackstay's state. An entry may protect more than
// that state (an ancestor, a pattern matching other accounts), which doctor cannot judge, so it never
// advises removing one: the owner changes it so it leaves the grant writable.
func deniedFix(entry, grant, path string) string {
	return fmt.Sprintf("change the denyWrite entry %q in %s yourself so that it leaves %s writable and still protects what else it is for",
		entry, path, grant)
}

// Fix is what lets the sandbox write what jst needs in this project; "" when nothing is missing.
func (scope Scope) Fix() string {
	if _, fix := scope.BlocksState(); fix != "" {
		return fix
	}
	_, fix := scope.BlocksCloneState()
	return fix
}

// WritesEvidence says what to tell the owner when the sandbox may write jackstay's evidence, any
// project's (an allowWrite entry covers the whole home, say): an agent could then forge a gate mark
// or a receipt (#59). "" when it may not.
func (scope Scope) WritesEvidence() (exposed, fix string) {
	if !scope.Enabled() {
		return "", ""
	}
	var paths, entries, fixes []string
	for _, evidence := range scope.evidence {
		real := realPath(evidence)
		if scope.rules.denied(real) {
			continue
		}
		open := false
		for _, file := range scope.rules.files {
			entry := exposing(file.allow, real)
			if entry == "" {
				continue
			}
			open = true
			name := entryIn(entry, file.path)
			if slices.Contains(entries, name) {
				continue
			}
			entries = append(entries, name)
			switch whole := namesFolder(entry, realPath(scope.home)); {
			case whole && file.path == scope.Local:
				fixes = append(fixes, "`jst setup`, run in this project outside the sandbox, replaces "+name+" with the folders jst needs")
			case whole:
				fixes = append(fixes, "remove "+name+" yourself, then run `jst setup` in each project")
			default:
				fixes = append(fixes, "narrow "+name+" yourself")
			}
		}
		if open {
			paths = append(paths, evidence)
		}
	}
	if len(paths) == 0 {
		return "", ""
	}
	return fmt.Sprintf("Claude Code's Bash sandbox may write jackstay's evidence (%s), through sandbox.filesystem.allowWrite: %s. "+
			"An agent inside the sandbox could forge a gate mark or a receipt.", strings.Join(paths, ", "), strings.Join(entries, ", ")),
		strings.Join(fixes, "; ")
}

// entryIn names an entry and the file it is in.
func entryIn(entry, path string) string { return strconv.Quote(entry) + " in " + path }

// AccountLeftovers are the allowWrite entries of the account's file that a `jst setup` before 0.8.0
// added: strictly under the jackstay home, or a clone's `.git/jackstay`. jackstay never removes them.
func (scope Scope) AccountLeftovers() []string {
	home := realPath(scope.home) + "/"
	var left []string
	for _, file := range scope.rules.files {
		if file.path != scope.Account {
			continue
		}
		for _, raw := range file.allow {
			entry, _ := raw.(string)
			folder := strings.TrimSuffix(strings.TrimSuffix(homedir.Expand(entry), "/**"), "/")
			if strings.HasSuffix(folder, "/.git/"+clonestate.FolderName) || strings.HasPrefix(resolvedPattern(folder), home) {
				left = append(left, entry)
			}
		}
	}
	return left
}

// exposing is the first allow entry that lets the sandbox write the evidence at real: one that
// covers it, or one that reaches inside it (a pattern for its files).
func exposing(allow []any, real string) string {
	if entry := covering(allow, real); entry != "" {
		return entry
	}
	return inside(allow, real)
}

// covering is the first entry that covers the folder real (the folder itself or one of its
// ancestors matches it), "" when none does.
func covering(entries []any, real string) string {
	for _, raw := range entries {
		entry, isText := raw.(string)
		if !isText {
			continue
		}
		pattern := resolvedPattern(strings.TrimSuffix(homedir.Expand(entry), "/**"))
		if pattern == "" {
			continue
		}
		for folder := real; ; folder = filepath.Dir(folder) {
			if matches(pattern, folder) {
				return entry
			}
			if filepath.Dir(folder) == folder {
				break
			}
		}
	}
	return ""
}

// inside is a denied entry that names a folder inside real (`~/.jackstay/.all`, `/Users/*/.jackstay/.all/**`): writing
// there is refused too. A pattern reaches inside real when its elements match all of real's with
// some left over (a literal prefix would miss a `*` above real).
func inside(entries []any, real string) string {
	for _, raw := range entries {
		entry, isText := raw.(string)
		if !isText {
			continue
		}
		pattern := resolvedPattern(homedir.Expand(entry))
		if pattern == "" {
			continue
		}
		if reachesBelow(strings.Split(strings.Trim(pattern, "/"), "/"), strings.Split(strings.Trim(real, "/"), "/")) {
			return entry
		}
	}
	return ""
}

// reachesBelow says whether pattern can match a path strictly below name.
func reachesBelow(pattern, name []string) bool {
	if len(name) == 0 {
		return len(pattern) > 0
	}
	if len(pattern) == 0 {
		return false
	}
	if pattern[0] == "**" {
		return true
	}
	matched, err := path.Match(pattern[0], name[0])
	return err == nil && matched && reachesBelow(pattern[1:], name[1:])
}

// matches matches a path against a pattern element by element: `**` stands for any number of
// elements, every other element is matched by path.Match.
func matches(pattern, name string) bool {
	return matchElements(strings.Split(strings.Trim(pattern, "/"), "/"), strings.Split(strings.Trim(name, "/"), "/"))
}

func matchElements(pattern, name []string) bool {
	if len(pattern) == 0 {
		return len(name) == 0
	}
	if pattern[0] == "**" {
		for skip := 0; skip <= len(name); skip++ {
			if matchElements(pattern[1:], name[skip:]) {
				return true
			}
		}
		return false
	}
	if len(name) == 0 {
		return false
	}
	matched, err := path.Match(pattern[0], name[0])
	return err == nil && matched && matchElements(pattern[1:], name[1:])
}

// realPath is the path with its links resolved as far as it exists (/tmp is /private/tmp).
func realPath(given string) string {
	cleaned := filepath.Clean(given)
	for tail := ""; ; {
		if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
			return filepath.Join(resolved, tail)
		}
		parent := filepath.Dir(cleaned)
		if parent == cleaned {
			return filepath.Join(given)
		}
		tail = filepath.Join(filepath.Base(cleaned), tail)
		cleaned = parent
	}
}

// resolvedPattern is an absolute pattern with its part before the first `*?[` resolved as a real
// path (/tmp is /private/tmp); "" for a relative one.
func resolvedPattern(pattern string) string {
	if !filepath.IsAbs(pattern) {
		return ""
	}
	cut := strings.IndexAny(pattern, "*?[")
	if cut < 0 {
		return realPath(pattern)
	}
	head := pattern[:strings.LastIndex(pattern[:cut], "/")+1]
	return strings.TrimSuffix(realPath(head), "/") + "/" + pattern[len(head):]
}
