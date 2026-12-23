package tidy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/zima-oss/jackstay/internal/clonestate"
	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/durable"
	"github.com/zima-oss/jackstay/internal/expected"
	"github.com/zima-oss/jackstay/internal/flock"
	"github.com/zima-oss/jackstay/internal/homedir"
	"github.com/zima-oss/jackstay/internal/testcache"
	"github.com/zima-oss/jackstay/internal/trash"
)

// `jst tidy --projects`: the project folders of the jackstay home that no checkout uses (#183,
// docs/design/implementation.md section 8.4).

// The identifiers of the verdicts, the reasons a project folder is kept, and what --fix did.
const (
	whyNoCheckout       = "no-checkout"
	whyExpected         = "expected"
	whyCurrentProject   = "current-project"
	whyCheckoutThere    = "checkout-there"
	whyCheckoutUnknown  = "checkout-unknown"
	whyEvidence         = "holds-evidence"
	whyForeign          = "holds-other-files"
	whyRecentlyUsed     = "recently-used"
	whyLockHeld         = "lock-held"
	whyFolderUnreadable = "folder-unreadable"

	didDeleteProject = "deleted-project"
	didKeepProject   = "kept-project"
	didFailProject   = "delete-project-failed"
)

// projectState is what jst keeps in a project's folder, by name; a folder with anything else is not
// (only) a project's. Names only an older jst wrote are among them.
var projectState = []string{"telemetry", "ids", clonestate.ListName, "guard-seen", "guard-told", "receipts", "reviews", "outputs",
	"durations.jsonl", "clean-copies", "mcp-runs", "gate-bars", "gate-marks", ".DS_Store"}

// projectRecords are what a project cannot make again: its evidence and its number counters. A
// folder with a file in one of them is never deleted here.
var projectRecords = []string{"receipts", "reviews", "ids"}

// projectItem is the report on one project folder.
type projectItem struct {
	Name   string    `json:"name"` // the marker name
	Path   string    `json:"path"`
	Why    reason    `json:"why"`
	Remove bool      `json:"remove"`
	Keep   []reason  `json:"keep"`
	Holds  []holding `json:"holds"`
}

// holding is one thing in a project folder: its files and their bytes.
type holding struct {
	Name  string `json:"name"`
	Files int    `json:"files"`
	Bytes int64  `json:"bytes"`
}

// projectsReport is what `jst tidy --projects` says (its --json).
type projectsReport struct {
	Home     string        `json:"home"`
	Projects []projectItem `json:"projects"`
	Done     []action      `json:"done,omitempty"`
	Failures *int          `json:"failures,omitempty"`
}

// projects surveys the project folders, shows them, and with --fix deletes those no checkout uses;
// its result is the exit status.
func (tidy *tidier) projects(ctx context.Context, wanted request, stdout, stderr io.Writer) int {
	home, err := homedir.Home()
	if err != nil {
		fmt.Fprintf(stderr, "jst tidy: %v\n", err)
		return 2
	}
	if wanted.fix {
		if err := writableHome(home); err != nil {
			fmt.Fprintf(stderr, "jst tidy: nothing was deleted: %s cannot be written here (%v). Inside Claude Code's sandbox it is "+
				"read-only: run `jst tidy --projects --fix` outside the sandbox.\n", home, err)
			return 2
		}
	}
	names, err := projectNames(home)
	if err != nil {
		fmt.Fprintf(stderr, "jst tidy: %v\n", err)
		return 2
	}
	found := projectsReport{Home: home, Projects: make([]projectItem, 0, len(names))}
	waiting := 0
	for _, name := range names {
		item := tidy.judgeProject(ctx, home, name)
		if item.Remove {
			waiting++
		}
		found.Projects = append(found.Projects, item)
		if !wanted.json {
			showProject(item, stdout)
		}
	}
	if !wanted.fix {
		switch {
		case wanted.json:
			return writeProjects(found, waiting, stdout, stderr)
		case waiting > 0:
			fmt.Fprintf(stdout, "\nproject folders no checkout uses: %d; `jst tidy --projects --fix` deletes them.\n", waiting)
		default:
			fmt.Fprintln(stdout, "\nno project folder to delete")
		}
		return exitFor(waiting)
	}
	failures := 0
	for _, item := range found.Projects {
		if !item.Remove {
			continue
		}
		done := tidy.deleteProject(ctx, home, item.Name)
		if done.ID != didDeleteProject {
			failures++
		}
		found.Done = append(found.Done, done)
		if !wanted.json {
			fmt.Fprintln(stdout, actionLine(done))
		}
	}
	if wanted.json {
		found.Failures = &failures
		return writeProjects(found, failures, stdout, stderr)
	}
	return exitFor(failures)
}

// writableHome says why nothing can be made in home; a home that does not exist holds nothing to
// delete.
func writableHome(home string) error {
	probe, err := os.CreateTemp(home, ".jackstay-write-probe-*")
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return errors.Join(probe.Close(), os.Remove(probe.Name()))
}

// projectNames are the folders of home that may be a project's, sorted: not the names jst itself
// uses there (they begin with a dot, which no project's does, and the test cache's, wherever
// JACKSTAY_CACHE puts it now), nor a link.
func projectNames(home string) ([]string, error) {
	cache, err := homedir.CacheRoot()
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(home)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") || entry.Name() == homedir.CacheName ||
			within(realPath(filepath.Join(home, entry.Name())), realPath(cache)) {
			continue
		}
		names = append(names, entry.Name())
	}
	return names, nil
}

// within says place is folder or inside it.
func within(folder, place string) bool {
	return place == folder || strings.HasPrefix(place, folder+string(filepath.Separator))
}

// judgeProject says whether nothing uses a project's folder and it holds nothing a project cannot
// make again: no records, no checkout it names is there, the project is neither expected nor the
// working folder's, and nothing in the folder has changed for testcache.KeepDays, is locked or has a
// process working in it. A folder with records always stays: nothing in it can prove the project
// gone, so deleting it is a person's to say.
func (tidy *tidier) judgeProject(ctx context.Context, home, name string) projectItem {
	folder := filepath.Join(home, name)
	item := projectItem{Name: name, Path: folder, Keep: []reason{}}
	keep := func(id, format string, values ...any) {
		item.Keep = append(item.Keep, reason{ID: id, Detail: fmt.Sprintf(format, values...)})
	}
	marked, err := expected.Read()
	if err != nil {
		keep(whyExpected, "the list of expected projects cannot be read (%v)", err)
	} else if slices.Contains(marked, name) {
		keep(whyExpected, "it is an expected project (`jst doctor --forget` retires it)")
	}
	if root, loaded, err := config.Load(tidy.workDir, []string{}); err != nil {
		keep(whyCurrentProject, "the project of the working folder cannot be told (%v)", err)
	} else if root != "" && homedir.MarkerName(config.ProjectName(root, loaded, tidy.workDir)) == name {
		keep(whyCurrentProject, "it is the project of the working folder")
	}
	data, err := durable.ReadLimited(filepath.Join(folder, "guard-seen"), 4096)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		keep(whyCheckoutUnknown, "its guard-seen mark cannot be read (%v)", err)
	}
	named := clonestate.Known(home, name)
	if mark := strings.TrimSpace(string(data)); mark != "" {
		named = append(named, mark)
	}
	for _, place := range named {
		if _, err := os.Stat(place); err == nil {
			keep(whyCheckoutThere, "its checkout %s is there", place)
		} else if !errors.Is(err, fs.ErrNotExist) {
			keep(whyCheckoutUnknown, "whether its checkout is there is unknown (%v)", err)
		}
	}
	holds, newest, err := holdings(folder)
	item.Holds = holds
	if err != nil {
		keep(whyFolderUnreadable, "it cannot be read whole (%v)", err)
		return item
	}
	var foreign, records []string
	for _, one := range holds {
		if !slices.Contains(projectState, one.Name) {
			foreign = append(foreign, one.Name)
		}
		if slices.Contains(projectRecords, one.Name) && one.Files > 0 {
			records = append(records, one.Name)
		}
	}
	if len(foreign) > 0 {
		keep(whyForeign, "it holds what no project folder does: %s", some(foreign))
	}
	days := int(time.Since(newest).Hours() / 24)
	if days < testcache.KeepDays {
		keep(whyRecentlyUsed, "it changed %d days ago; a folder goes after %d days without a change", max(days, 0), testcache.KeepDays)
	}
	if len(records) > 0 {
		words := "it holds " + strings.Join(records, ", ")
		if len(item.Keep) == 0 {
			words += ", which `--fix` never deletes (if the project is gone, `jst trash " + folder + "` does)"
		}
		keep(whyEvidence, "%s", words)
	}
	if len(item.Keep) > 0 {
		return item
	}
	if item.Keep = append(item.Keep, lockReasons(folder)...); len(item.Keep) > 0 {
		return item
	}
	if item.Keep = append(item.Keep, processReasons(tidy.processes(ctx, folder))...); len(item.Keep) > 0 {
		return item
	}
	item.Remove = true
	item.Why = reason{ID: whyNoCheckout, Detail: fmt.Sprintf("no checkout it names is there, and it has not changed for %d days", days)}
	return item
}

// holdings are what a project folder holds, by its first level, and when anything in it last changed.
func holdings(folder string) ([]holding, time.Time, error) {
	holds := []holding{}
	var newest time.Time
	err := filepath.WalkDir(folder, func(place string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.ModTime().After(newest) {
			newest = info.ModTime()
		}
		relative, err := filepath.Rel(folder, place)
		if err != nil || relative == "." {
			return err
		}
		first, _, below := strings.Cut(relative, string(filepath.Separator))
		if !below {
			holds = append(holds, holding{Name: first})
		}
		if !entry.IsDir() {
			last := &holds[len(holds)-1] // WalkDir goes through one first-level entry at a time
			last.Files++
			last.Bytes += info.Size()
		}
		return nil
	})
	return holds, newest, err
}

// lockReasons keep a folder in which a process holds a lock, or a lock cannot be looked at.
func lockReasons(folder string) []reason {
	var reasons []reason
	err := filepath.WalkDir(folder, func(place string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() || !strings.HasSuffix(place, ".lock") {
			return err
		}
		if held, err := flock.HeldAt(place); err != nil {
			reasons = append(reasons, reason{ID: whyLockHeld, Detail: err.Error()})
		} else if held {
			reasons = append(reasons, reason{ID: whyLockHeld, Detail: "a process holds its lock " + place})
		}
		return nil
	})
	if err != nil {
		reasons = append(reasons, reason{ID: whyFolderUnreadable, Detail: fmt.Sprintf("it cannot be read whole (%v)", err)})
	}
	return reasons
}

// revisitingProject runs when a project's folder is about to be judged again (a test uses it there).
var revisitingProject = func(string) {}

// deleteProject judges a project's folder again and deletes it as `jst trash` does: logged first.
// Written limit: what starts to use the folder between the two is not seen.
func (tidy *tidier) deleteProject(ctx context.Context, home, name string) action {
	revisitingProject(name)
	now := tidy.judgeProject(ctx, home, name)
	if !now.Remove {
		return action{ID: didKeepProject, Target: name, Detail: "it changed since the survey (" + details(now.Keep) + ")"}
	}
	folder, err := trash.Folder()
	if err == nil {
		_, err = trash.Delete(folder, now.Path, name, trash.Session(), "jst tidy --projects", time.Now())
	}
	if err != nil {
		return action{ID: didFailProject, Target: name, Detail: err.Error()}
	}
	return action{ID: didDeleteProject, Target: name, Detail: "it held " + holdsText(now.Holds) + "; logged: `jst trash list`"}
}

func showProject(item projectItem, out io.Writer) {
	if !item.Remove {
		fmt.Fprintf(out, "keep   project %s: %s\n       holds %s\n", item.Name, details(item.Keep), holdsText(item.Holds))
		return
	}
	fmt.Fprintf(out, "REMOVE project %s: %s\n       deletes %s: %s\n", item.Name, item.Why.Detail, item.Path, holdsText(item.Holds))
}

// holdsText says what a folder holds: each thing with its files, and the size of all.
func holdsText(holds []holding) string {
	var said []string
	var total int64
	for _, one := range holds {
		if one.Files > 0 {
			said = append(said, fmt.Sprintf("%s (files: %d)", one.Name, one.Files))
			total += one.Bytes
		}
	}
	if len(said) == 0 {
		return "no files"
	}
	return strings.Join(said, ", ") + ", " + sizeText(total)
}

func writeProjects(found projectsReport, count int, stdout, stderr io.Writer) int {
	text, err := json.MarshalIndent(found, "", "  ")
	if err != nil {
		fmt.Fprintf(stderr, "jst tidy: %v\n", err)
		return 2
	}
	fmt.Fprintln(stdout, string(text))
	return exitFor(count)
}
