package doctor

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/zima-oss/jackstay/internal/clonestate"
	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/durable"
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
	sharedEvidence  = []string{"runs.jsonl", "reviews", "review-pool", "delivery", "expected-projects"}
	projectEvidence = []string{"receipts", "reviews"}
)

// SandboxProjects are the projects whose folders the grants name: each adopted project's folder
// in home (adoptedFolder) and each expected project, by marker name, sorted. Any other folder there
// (one an older jst made for a directory that is no project, the test cache's) widens nothing
// (#183). `jst doctor` and `jst setup` both read it, so one setup covers every project it counts,
// and the guard's next call in one asks for no other setup (#269).
func SandboxProjects(home string, expectedProjects []string) []string {
	return projectFolders(home, expectedProjects, adoptedFolder)
}

// EvidenceProjects are the projects whose evidence the sandbox must not write: every project
// folder in home, adopted or not (an older mark does not make its receipts any less trusted), and
// each expected project, sorted.
func EvidenceProjects(home string, expectedProjects []string) []string {
	return projectFolders(home, expectedProjects, func(string) bool { return true })
}

// projectFolders are the folders in home that keep says are projects', and each expected project,
// by marker name, sorted.
func projectFolders(home string, expectedProjects []string, keep func(folder string) bool) []string {
	found := map[string]bool{}
	if entries, err := os.ReadDir(home); err == nil {
		for _, entry := range entries {
			if entry.IsDir() && !strings.HasPrefix(entry.Name(), ".") && keep(filepath.Join(home, entry.Name())) {
				found[entry.Name()] = true
			}
		}
	}
	// The expected list holds marker names already (`jst doctor --expect` writes them so).
	for _, marker := range expectedProjects {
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

// adoptedFolder says whether a project folder of the jackstay home is an adopted project's, by its
// guard-seen mark. A mark names the checkout the guard was last called in: that checkout still has
// a jackstay.json or, when it is gone (a removed worktree), the main checkout of one of the
// project's known clones has one. An empty mark is of a jackstay before 0.7.0, which left one for
// any directory: the folder is a project's when it holds receipts, which only a run in a checkout
// with a jackstay.json leaves (receipts.KeyOf). A folder with no mark is not counted:
// `jst doctor --forget` retires a project by removing it.
func adoptedFolder(folder string) bool {
	data, err := durable.ReadLimited(filepath.Join(folder, "guard-seen"), 4096)
	if err != nil {
		return false
	}
	checkout := strings.TrimSpace(string(data))
	if checkout == "" {
		info, err := os.Stat(filepath.Join(folder, "receipts"))
		return err == nil && info.IsDir()
	}
	if !filepath.IsAbs(checkout) {
		return false
	}
	if _, err := os.Stat(checkout); errors.Is(err, fs.ErrNotExist) {
		return slices.ContainsFunc(clonestate.Known(filepath.Dir(folder), filepath.Base(folder)), adoptedClone)
	}
	return hasProjectFile(checkout)
}

// adoptedClone says the main checkout of the clone whose git common dir is common has a
// jackstay.json. A bare repository and a git dir kept apart name no main checkout: no.
func adoptedClone(common string) bool {
	return filepath.Base(common) == ".git" && hasProjectFile(filepath.Dir(common))
}

// hasProjectFile says checkout has a jackstay.json.
func hasProjectFile(checkout string) bool {
	info, err := os.Stat(filepath.Join(checkout, config.Name))
	return err == nil && info.Mode().IsRegular()
}

// SandboxGrants are the paths the sandbox may write, in a fixed order: shared, home, each
// project's, then the clone folders (CloneGrants).
func SandboxGrants(home string, projects []string, scope CloneScope) []string {
	return append(stateGrants(home, projects), CloneGrants(home, projects, scope)...)
}

// CloneScope is what the clone folders are chosen with: every path jackstay trusts as evidence
// (the projects' and the test cache's, as doctor checks them), and the clone setup runs in, which
// is granted before it is known and joins the known clones only when the sandbox repair is applied.
type CloneScope struct {
	Evidence []string
	Current  clonestate.Clone
}

// cloneScope is the scope doctor and setup judge with: the evidence of projects and of
// evidenceProjects, the test cache's `test/` folder (cacheTest, "" for none), and current.
func cloneScope(home string, projects, evidenceProjects []string, cacheTest string, current clonestate.Clone) CloneScope {
	var cache []string
	if cacheTest != "" {
		cache = append(cache, cacheTest)
	}
	return CloneScope{Evidence: sandboxEvidence(home, append(slices.Clone(projects), evidenceProjects...), cache...), Current: current}
}

// CloneGrants are the clone folders of each project's known clones (internal/clonestate), in the
// projects' and the list's order, and of scope's current clone when it is not known yet. A clone
// folder that is a link, or that covers or lies inside an evidence path (the projects' own and
// scope's), is left out: the list is the sandbox's to write.
func CloneGrants(home string, projects []string, scope CloneScope) []string {
	evidence := append(sandboxEvidence(home, projects), scope.Evidence...)
	var grants []string
	for _, project := range projects {
		commons := clonestate.Known(home, project)
		if scope.Current.Marker == project && scope.Current.Common != "" && !slices.Contains(commons, scope.Current.Common) {
			commons = append(commons, scope.Current.Common)
		}
		for _, common := range commons {
			folder := clonestate.Folder(common)
			if info, err := os.Lstat(folder); err == nil && info.Mode()&os.ModeSymlink != 0 {
				continue
			}
			if !slices.ContainsFunc(evidence, func(path string) bool {
				return exposing([]any{folder}, realPath(path)) != "" || exposing([]any{path}, realPath(folder)) != ""
			}) {
				grants = append(grants, folder)
			}
		}
	}
	return grants
}

// stateGrants are the paths under the jackstay home the sandbox may write, in a fixed order:
// shared, home, then each project's.
func stateGrants(home string, projects []string) []string {
	var grants []string
	for _, name := range sharedGrants {
		grants = append(grants, filepath.Join(home, homedir.Shared, name))
	}
	for _, name := range homeGrants {
		grants = append(grants, filepath.Join(home, name))
	}
	for _, project := range projects {
		for _, name := range projectGrants {
			grants = append(grants, filepath.Join(home, project, name))
		}
	}
	return grants
}

// sandboxEvidence are the paths the sandbox must not write: the home's evidence, then each of also
// (the cache's `test/` folder, whose entries a gate trusts as passes).
func sandboxEvidence(home string, projects []string, also ...string) []string {
	paths := slices.Clone(also)
	for _, name := range sharedEvidence {
		paths = append(paths, filepath.Join(home, homedir.Shared, name))
	}
	for _, project := range projects {
		for _, name := range projectEvidence {
			paths = append(paths, filepath.Join(home, project, name))
		}
	}
	return paths
}

// sandboxRules are the account's sandbox write rules; enabled is false when the sandbox is off
// or the file cannot be read as settings.
type sandboxRules struct {
	enabled     bool
	allow, deny []any
}

func readSandboxRules(settingsPath string) sandboxRules {
	data, err := os.ReadFile(settingsPath) // #nosec G304 -- Claude Code's settings of the account
	if err != nil {
		return sandboxRules{}
	}
	var settings struct {
		Sandbox *struct {
			Enabled    any `json:"enabled"`
			Filesystem *struct {
				AllowWrite []any `json:"allowWrite"`
				DenyWrite  []any `json:"denyWrite"`
			} `json:"filesystem"`
		} `json:"sandbox"`
	}
	if json.Unmarshal(data, &settings) != nil || settings.Sandbox == nil || settings.Sandbox.Enabled != true {
		return sandboxRules{}
	}
	rules := sandboxRules{enabled: true}
	if filesystem := settings.Sandbox.Filesystem; filesystem != nil {
		rules.allow, rules.deny = filesystem.AllowWrite, filesystem.DenyWrite
	}
	return rules
}

// SandboxBlocks says what to tell the owner when Claude Code's Bash sandbox is on (in the
// account's settings file) and may not write one of the grants: a `jst test` run in a sandboxed
// session then keeps no output or journal, `jst id next`, `jst bg` or `jst lock` fail (W-008),
// and the fix for that case (W-078). "" when it may, or when it cannot be told.
func SandboxBlocks(settingsPath, home string, projects []string) (blocked, fix string) {
	rules := readSandboxRules(settingsPath)
	if !rules.enabled {
		return "", ""
	}
	var missing []string
	for _, grant := range stateGrants(home, projects) {
		real := realPath(grant)
		if entry := covering(rules.deny, real); entry != "" {
			return fmt.Sprintf("Claude Code's Bash sandbox denies writing %s (%q in sandbox.filesystem.denyWrite of %s, which wins over "+
					"allowWrite): jst cannot keep its logs, locks, chat or jobs in a sandboxed session (W-008).", grant, entry, settingsPath),
				denied(entry, grant, settingsPath)
		}
		if entry := inside(rules.deny, real); entry != "" {
			return fmt.Sprintf("Claude Code's Bash sandbox denies writing %s, inside %s (in sandbox.filesystem.denyWrite of %s): jst "+
					"cannot keep its logs, locks, chat or jobs in a sandboxed session (W-008).", entry, grant, settingsPath),
				denied(entry, grant, settingsPath)
		}
		if covering(rules.allow, real) == "" {
			missing = append(missing, grant)
		}
	}
	if len(missing) == 0 {
		return "", ""
	}
	return fmt.Sprintf("Claude Code's Bash sandbox is on and sandbox.filesystem.allowWrite of %s does not cover %s (a project's own "+
			"settings may still allow it; only this file is read): jst cannot keep its logs, locks, chat or jobs in a sandboxed "+
			"session (W-008).", settingsPath, strings.Join(missing, ", ")),
		fmt.Sprintf("`jst setup` adds them to sandbox.filesystem.allowWrite in %s", settingsPath)
}

// CloneStateBlocks says what to tell the owner when Claude Code's Bash sandbox is on and may not
// write the clone folder of a known clone, or of the clone setup runs in (CloneGrants): an agent
// in a sandboxed session then cannot take the locks or write the card bindings kept there. "" when it may, or when it cannot be told.
func CloneStateBlocks(settingsPath, home string, projects []string, scope CloneScope) (blocked, fix string) {
	rules := readSandboxRules(settingsPath)
	if !rules.enabled {
		return "", ""
	}
	var missing []string
	for _, grant := range CloneGrants(home, projects, scope) {
		real := realPath(grant)
		entry := covering(rules.deny, real)
		if entry == "" {
			entry = inside(rules.deny, real)
		}
		if entry != "" {
			return fmt.Sprintf("Claude Code's Bash sandbox denies writing the clone folder %s (%q in sandbox.filesystem.denyWrite of %s): "+
					"`jst start` in a sandboxed session cannot take the locks or write the card bindings kept there.", grant, entry, settingsPath),
				fmt.Sprintf("change the denyWrite entry %q in %s yourself so that it leaves %s writable", entry, settingsPath, grant)
		}
		if covering(rules.allow, real) == "" {
			missing = append(missing, grant)
		}
	}
	if len(missing) == 0 {
		return "", ""
	}
	return fmt.Sprintf("Claude Code's Bash sandbox is on and sandbox.filesystem.allowWrite of %s does not cover the clone folder "+
			"%s: `jst start` in a sandboxed session cannot take the locks or write the card bindings kept there.", settingsPath, strings.Join(missing, ", ")),
		fmt.Sprintf("`jst setup`, run once outside the sandbox, adds them to sandbox.filesystem.allowWrite in %s", settingsPath)
}

// CloneStateGranted says the sandbox may write the clone folder of the clone whose git common dir
// is common: the sandbox is off (or its settings cannot be read), or an allowWrite entry covers
// the folder and no denyWrite entry stops it.
func CloneStateGranted(settingsPath, common string) bool {
	rules := readSandboxRules(settingsPath)
	if !rules.enabled {
		return true
	}
	real := realPath(clonestate.Folder(common))
	return covering(rules.allow, real) != "" && covering(rules.deny, real) == "" && inside(rules.deny, real) == ""
}

// SettingsPath is the account's Claude Code settings, whose sandbox doctor reads and setup changes.
func SettingsPath() string { return filepath.Join(homedir.AccountHome(), ".claude", "settings.json") }

// SandboxWritesEvidence says what to tell the owner when the sandbox may write jackstay's
// evidence (an allowWrite entry covers the whole home, say): an agent could then forge a gate
// mark or a receipt (#59). The entries that cover it are returned too. "" when it may not. also are
// more paths that count as evidence: the cache's `test/` folder, so an agent cannot write a pass
// into it.
func SandboxWritesEvidence(settingsPath, home string, projects []string, also ...string) (text, fix string, entries []string) {
	rules := readSandboxRules(settingsPath)
	if !rules.enabled {
		return "", "", nil
	}
	var exposed []string
	seen := map[string]bool{}
	for _, evidence := range sandboxEvidence(home, projects, also...) {
		real := realPath(evidence)
		entry := exposing(rules.allow, real)
		if entry == "" || covering(rules.deny, real) != "" {
			continue
		}
		exposed = append(exposed, evidence)
		if !seen[entry] {
			seen[entry] = true
			entries = append(entries, entry)
		}
	}
	if len(exposed) == 0 {
		return "", "", nil
	}
	quoted := make([]string, len(entries))
	for index, entry := range entries {
		quoted[index] = strconv.Quote(entry)
	}
	return fmt.Sprintf("Claude Code's Bash sandbox may write jackstay's evidence (%s), through %s in sandbox.filesystem.allowWrite "+
			"of %s: an agent inside the sandbox could forge a gate mark or a receipt.", strings.Join(exposed, ", "),
			strings.Join(quoted, ", "), settingsPath),
		fmt.Sprintf("replace those entries with the folders jst needs; `jst setup` does it when an entry names the jackstay home "+
			"itself, else narrow the entry in %s yourself", settingsPath),
		entries
}

// exposing is the first allow entry that lets the sandbox write the evidence at real: one that
// covers it, or one that reaches inside it (a pattern for its files).
func exposing(allow []any, real string) string {
	if entry := covering(allow, real); entry != "" {
		return entry
	}
	return inside(allow, real)
}

// denied is the fix when a denyWrite entry stops jackstay's state. An entry may protect more than
// that state (an ancestor, a pattern matching other accounts), which doctor cannot judge, so it never
// advises removing one: the owner changes it so it leaves home writable, or moves jackstay's state.
func denied(entry, grant, settingsPath string) string {
	return fmt.Sprintf("change the denyWrite entry %q in %s yourself so that it leaves %s writable and still protects what else it is for; "+
		"or set JACKSTAY_HOME to an absolute folder no denyWrite entry covers and run `jst setup` again",
		entry, settingsPath, grant)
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
			if folder == "/" {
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
