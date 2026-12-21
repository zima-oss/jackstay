package landed

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/zima-oss/jackstay/internal/cardbinding"
	"github.com/zima-oss/jackstay/internal/cli"
	"github.com/zima-oss/jackstay/internal/clonestate"
	configfile "github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/durable"
	"github.com/zima-oss/jackstay/internal/gitcli"
	"github.com/zima-oss/jackstay/internal/lint"
	"github.com/zima-oss/jackstay/internal/project"
	"github.com/zima-oss/jackstay/internal/receipts"
	"github.com/zima-oss/jackstay/internal/remote"
	"github.com/zima-oss/jackstay/internal/series"
	scopes "github.com/zima-oss/jackstay/internal/testing"
)

// A card's brief and report (docs/design/implementation.md section 4.1): the brief is what the
// agent that works on a card is given, the report what it leaves, both in the clone folder (W-151),
// and `jst cards report` judges the report's claim of tests against the run log alone.

const (
	briefUsage  = "usage: jst cards brief ID [--base REF] [--json]"
	reportUsage = "usage: jst cards report ID [--base REF] [--json]"
	// reportLimit is the largest report `jst cards report` reads.
	reportLimit = 256 << 10
	// briefLimit bounds a brief written (a card file is read whole into it).
	briefLimit = 4 << 20
)

func init() {
	cli.Register(
		cli.Command{Name: "cards brief", Summary: "a card's brief for the agent that works on it, written to the clone folder",
			Usage: briefHelp, Run: runBrief},
		cli.Command{Name: "cards report", Summary: "whether a card's branch has the passes its brief asks for, from the run log",
			Usage: reportHelp, Run: runReport},
	)
}

// briefScope is one scope a brief names: required (below the top scope) or advised (the top).
type briefScope struct {
	Scope    string `json:"scope"`
	Required bool   `json:"required"`
	// Missing, in a report, are the nodes without a pass at the tip (receipts.PassFor): none when it
	// passed.
	Missing []string `json:"missing,omitempty"`
	Passed  bool     `json:"passed"`
}

// slice is a card's work as the brief and the report read it.
type slice struct {
	proj     project.Project
	section  Section
	here     repo
	card     string
	cardPath string
	cardText string
	// branch is the branch bound to the card ("" when none is), tip its commit.
	branch, tip string
	// base is the ref the diff is taken from, baseCommit its commit.
	base, baseCommit string
	// from says what the scopes were selected for: "diff" (the branch's commits), "touches" (the
	// card's `touches`, before any commit) or "nothing".
	from string
	// paths are the paths selected for; untouched are the `touches` entries that matched no file at
	// the base and are no plain path, each of which selects the top scope.
	paths, untouched []string
	touches          []string
	top              string
	// selection says the project has `test.selection`: without it nothing is required.
	selection bool
	scopes    []briefScope
	folder    string
}

func runBrief(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	return report("cards brief", briefCommand(args, stdout), stderr)
}

func runReport(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	return report("cards report", reportCommand(args, stdout), stderr)
}

// parseSlice reads `ID [--base REF] [--json]`.
func parseSlice(args []string, usage string) (id, base string, asJSON bool, err error) {
	for index := 0; index < len(args); index++ {
		switch arg := args[index]; {
		case arg == "--json":
			asJSON = true
		case arg == "--base" && index+1 < len(args) && args[index+1] != "" && !strings.HasPrefix(args[index+1], "-"):
			base = args[index+1]
			index++
		case strings.HasPrefix(arg, "-") || id != "":
			return "", "", false, project.Fail("%s", usage)
		default:
			id = arg
		}
	}
	if id == "" {
		return "", "", false, project.Fail("%s", usage)
	}
	return id, base, asJSON, nil
}

// readSlice finds the card's file, its bound branch, the base and the scopes for its work.
func readSlice(id, base string) (slice, error) {
	proj, err := project.Here([]string{"cards", "test", "paths", "github"})
	if err != nil {
		return slice{}, project.Fail("%v", err)
	}
	section, err := SectionOf(proj)
	if err != nil {
		return slice{}, err
	}
	if !section.Rules.ID.MatchString(id) {
		return slice{}, project.Fail("%s is not a card ID of this project (they match %s)", id, section.IDText)
	}
	work := slice{proj: proj, section: section, here: repo{git: gitDir(proj.Root)}, card: id, base: base}
	paths, err := work.here.workTreePaths()
	if err != nil {
		return slice{}, err
	}
	files := section.Rules.Files(paths)[id]
	if len(files) == 0 {
		return slice{}, project.Fail("card %s has no file in %s", id, section.Rules.Dir)
	}
	work.cardPath = files[0]
	if work.cardText, err = readFile(proj.Root, work.cardPath); err != nil {
		return slice{}, project.Fail("%s: %v", work.cardPath, err)
	}
	matter, err := series.ReadFrontMatter(work.cardText)
	if err != nil {
		return slice{}, project.Fail("%s: %v", work.cardPath, err)
	}
	if work.touches, err = touchesOf(proj.Config, matter, work.cardPath); err != nil {
		return slice{}, err
	}
	if err := work.findBranch(); err != nil {
		return slice{}, err
	}
	if err := work.findBase(); err != nil {
		return slice{}, err
	}
	if err := work.selectScopes(); err != nil {
		return slice{}, err
	}
	common, err := clonestate.CommonDir(proj.Root)
	if err != nil {
		return slice{}, project.Fail("the clone's git folder cannot be read: %v", err)
	}
	work.folder = clonestate.Folder(common)
	return work, nil
}

// touchesOf is a card's `touches`: a list of path-set names and globs (none when not written),
// refused in the shape `jst lint tree` refuses (card-touches-shape).
func touchesOf(loaded configfile.Config, matter series.FrontMatter, cardPath string) ([]string, error) {
	value, written := matter.Get("touches")
	if !written {
		return nil, nil
	}
	if problem := lint.TouchesProblem(loaded, value); problem != "" {
		return nil, project.Fail("%s: `touches` %s", cardPath, problem)
	}
	list, _ := value.([]any)
	var found []string
	for _, item := range list {
		text, _ := item.(string)
		found = append(found, text)
	}
	return found, nil
}

// findBranch is the branch bound to the card: the checked-out one when it is, else the only one.
func (work *slice) findBranch() error {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	git := gitcli.Git{Dir: work.proj.Root}
	bound, err := cardbinding.Branches(ctx, git, work.card)
	if err != nil {
		return project.Fail("%v", err)
	}
	current, _, err := cardbinding.Current(ctx, git)
	if err != nil {
		return project.Fail("%v", err)
	}
	switch {
	case slices.Contains(bound, current):
		work.branch = current
	case len(bound) == 1:
		work.branch = bound[0]
	case len(bound) > 1:
		return project.Fail("card %s is bound to %d branches (%s): run this in the worktree of the one meant",
			work.card, len(bound), strings.Join(bound, ", "))
	default:
		return nil
	}
	tip, err := work.here.run(nil, "rev-parse", "--verify", "--quiet", "refs/heads/"+work.branch+"^{commit}")
	if err != nil {
		return project.Fail("branch %s, bound to %s, has no commit here", work.branch, work.card)
	}
	work.tip = strings.TrimSpace(tip)
	return nil
}

// findBase resolves --base, else the default branch as `jst start` finds it.
func (work *slice) findBase() error {
	if work.base == "" {
		ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
		defer cancel()
		git := gitcli.Git{Dir: work.proj.Root}
		name, err := remote.Name(ctx, git, remote.ConfiguredRemote(work.proj.Config.Section("github")))
		if err != nil && !errors.Is(err, remote.ErrNoRemote) {
			return project.Fail("%v; give --base REF", err)
		}
		found, err := remote.DefaultBranch(ctx, git, name)
		if err != nil {
			return project.Fail("%v; give --base REF", err)
		}
		work.base = found.Ref
	}
	commit, err := work.here.run(nil, "rev-parse", "--verify", "--quiet", work.base+"^{commit}")
	if err != nil || strings.TrimSpace(commit) == "" {
		return project.Fail("--base %s is not a commit here", work.base)
	}
	work.baseCommit = strings.TrimSpace(commit)
	return nil
}

// selectScopes picks the paths (the branch's diff once it has a commit, else the card's
// `touches`) and the scopes `jst test auto` selects for them: the selected one required when it is
// below the top scope, and the top scope advised.
func (work *slice) selectScopes() error {
	test := work.proj.Config.Section("test")
	work.top = configfile.TopScope(test)
	_, work.selection = test["selection"]
	work.from = "nothing"
	if work.tip != "" {
		ahead, err := work.here.run(nil, "rev-list", "--count", work.baseCommit+".."+work.tip)
		if err != nil {
			return err
		}
		if count, _ := strconv.Atoi(strings.TrimSpace(ahead)); count > 0 {
			listed, err := work.here.run(nil, "diff", "--no-renames", "--name-only", "-z", work.baseCommit+"..."+work.tip, "--")
			if err != nil {
				return err
			}
			work.paths, work.from = splitZero(listed), "diff"
		}
	}
	if work.from == "nothing" && len(work.touches) > 0 {
		if err := work.touchedPaths(); err != nil {
			return err
		}
		work.from = "touches"
	}
	selected := scopes.SelectedScope(work.proj.Config, work.paths)
	if len(work.untouched) > 0 {
		selected = work.top
	}
	if work.selection && selected != work.top {
		work.scopes = append(work.scopes, briefScope{Scope: selected, Required: true})
	}
	work.scopes = append(work.scopes, briefScope{Scope: work.top})
	return nil
}

// touchedPaths are the files at the base that the card's `touches` names: a name in `paths.sets`
// is that set (its `~/` globs aside), anything else a glob in the shared matcher's syntax. An
// entry that matches no file is the path itself when it holds no wildcard (a file still to be
// made), else it is untouched, and the top scope is selected.
func (work *slice) touchedPaths() error {
	tracked, err := work.here.treePaths(work.baseCommit)
	if err != nil {
		return err
	}
	sets := work.proj.Config.PathSets()
	for _, entry := range work.touches {
		globs := []string{entry}
		if set, isSet := sets[entry]; isSet {
			globs = nil
			for _, glob := range set.Globs {
				if !strings.HasPrefix(glob, "~/") {
					globs = append(globs, glob)
				}
			}
		}
		matched := false
		for _, file := range tracked {
			if slices.ContainsFunc(globs, func(glob string) bool { return configfile.PathMatches(glob, file) }) {
				matched = true
				if !slices.Contains(work.paths, file) {
					work.paths = append(work.paths, file)
				}
			}
		}
		switch {
		case matched:
		case len(globs) == 1 && globs[0] == entry && !strings.ContainsAny(entry, "*?["):
			work.paths = append(work.paths, entry)
		default:
			work.untouched = append(work.untouched, entry)
		}
	}
	return nil
}

func splitZero(listed string) []string {
	var found []string
	for _, name := range strings.Split(listed, "\x00") {
		if name != "" {
			found = append(found, name)
		}
	}
	return found
}

// briefPath and reportPath are where a card's brief and report are kept in the clone folder.
func (work slice) briefPath() string  { return filepath.Join(work.folder, "briefs", work.card+".md") }
func (work slice) reportPath() string { return filepath.Join(work.folder, "reports", work.card+".md") }

func briefCommand(args []string, stdout io.Writer) error {
	id, base, asJSON, err := parseSlice(args, briefUsage)
	if err != nil {
		return err
	}
	work, err := readSlice(id, base)
	if err != nil {
		return err
	}
	text, err := work.brief()
	if err != nil {
		return err
	}
	place := work.briefPath()
	if err := os.MkdirAll(filepath.Dir(place), 0o700); err != nil {
		return cloneFolderFailure(place, err)
	}
	if err := durable.WriteAtomic(place, []byte(text), 0o600, briefLimit); err != nil {
		return cloneFolderFailure(place, err)
	}
	if asJSON {
		return writeJSON(stdout, map[string]any{"card": work.card, "brief": place, "report": work.reportPath(),
			"branch": work.branch, "tip": work.tip, "base": work.base, "selected_for": work.from, "scopes": work.scopes})
	}
	fmt.Fprintln(stdout, place)
	return nil
}

// cloneFolderFailure is the refusal of a brief the clone folder does not take: the sandbox's grant
// is `jst setup`'s.
func cloneFolderFailure(place string, err error) error {
	if errors.Is(err, os.ErrPermission) {
		return project.Fail("%s cannot be written (%v): the sandbox may not write the clone folder yet; run `jst setup` once outside it", place, err)
	}
	return project.Fail("%s cannot be written: %v", place, err)
}

// brief is the brief's text: the card, its dependencies, the tests, where the report goes.
func (work slice) brief() (string, error) {
	var out strings.Builder
	fmt.Fprintf(&out, "# Brief: %s\n\n", work.card)
	if work.branch != "" {
		fmt.Fprintf(&out, "Branch %s (at %s), bound to %s; base %s (%s).\n\n", work.branch, short(work.tip), work.card, work.base, short(work.baseCommit))
	} else {
		fmt.Fprintf(&out, "No branch is bound to %s yet (`jst start NAME --card %s`); base %s (%s).\n\n", work.card, work.card, work.base, short(work.baseCommit))
	}
	fmt.Fprintf(&out, "## The card\n\n%s:\n\n````markdown\n%s\n````\n\n", work.cardPath, strings.TrimRight(work.cardText, "\n"))
	dependencies, err := work.dependencies()
	if err != nil {
		return "", err
	}
	out.WriteString("## What it depends on\n\n")
	if dependencies == "" {
		out.WriteString("Nothing: the card has no `depends_on`.\n\n")
	} else {
		out.WriteString(dependencies + "\n")
	}
	out.WriteString("## Tests\n\n")
	switch work.from {
	case "diff":
		fmt.Fprintf(&out, "Selected by `test.selection` for the %d paths the branch changes since the base.\n", len(work.paths))
	case "touches":
		fmt.Fprintf(&out, "Selected for the card's `touches` (%s), as no commit is made yet: %d paths at the base.\n",
			strings.Join(work.touches, ", "), len(work.paths))
		if len(work.untouched) > 0 {
			fmt.Fprintf(&out, "No file at the base matches %s: the top scope is selected.\n", strings.Join(work.untouched, ", "))
		}
	default:
		out.WriteString("No commit is made yet and the card names no `touches`: the top scope.\n")
	}
	if !work.selection {
		out.WriteString("This project has no `test.selection`: nothing is required.\n")
	}
	out.WriteString("\n")
	for _, each := range work.scopes {
		mark := "advised (the top scope)"
		if each.Required {
			mark = "required"
		}
		fmt.Fprintf(&out, "- %s: `jst test %s --commit HEAD`\n", mark, each.Scope)
	}
	out.WriteString("\nRun them in the branch's worktree after its last commit: a scope counts only with a pass at the\n" +
		"branch's tip on a clean tree, as the run log records it. `jst test` writes evidence the agent sandbox\n" +
		"may only read, so it runs outside the sandbox; where that is not allowed, end the report with\n" +
		"\"scopes not run\" and name them.\n\n")
	out.WriteString("## The result\n\n")
	fmt.Fprintf(&out, "Write the report to %s (nothing is copied), then run `jst cards report %s`: it names each\n"+
		"scope passed or missing at the branch's tip, and fails while a required one is missing.\n", work.reportPath(), work.card)
	return out.String(), nil
}

// dependencies are the lines of each `depends_on` card: its state and what landed for it.
func (work slice) dependencies() (string, error) {
	matter, _ := series.ReadFrontMatter(work.cardText)
	value, _ := matter.Get("depends_on")
	listed, _ := value.([]any)
	if len(listed) == 0 {
		return "", nil
	}
	var ids []string
	for _, item := range listed {
		if id, isText := item.(string); isText && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	paths, err := work.here.workTreePaths()
	if err != nil {
		return "", err
	}
	read, err := states(work.proj.Root, work.section.Rules.Files(paths))
	if err != nil {
		return "", err
	}
	ref, err := work.here.resolveBranch(work.section.Branch)
	if err != nil {
		return "", err
	}
	entries, _, err := landings(work.proj.Root, work.here, work.section, ref, paths)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	for _, id := range ids {
		state := "no card file"
		if found, ok := read[id]; ok {
			state = fmt.Sprint(found.state)
			if found.state == nil {
				state = "no state"
			}
		}
		fmt.Fprintf(&out, "- %s: %s\n", id, state)
		count := 0
		for _, entry := range entries {
			if entry.Card == id && entry.Kind == "landed" {
				fmt.Fprintf(&out, "  %s\n", strings.TrimSpace(entryText(entry)))
				count++
			}
		}
		if count == 0 {
			fmt.Fprintf(&out, "  nothing landed on %s\n", ref)
		}
	}
	return out.String(), nil
}

func reportCommand(args []string, stdout io.Writer) error {
	id, base, asJSON, err := parseSlice(args, reportUsage)
	if err != nil {
		return err
	}
	work, err := readSlice(id, base)
	if err != nil {
		return err
	}
	if work.branch == "" {
		return project.Fail("no branch is bound to %s here: the report is judged at a bound branch's tip (`jst start NAME --card %s`)", id, id)
	}
	place := work.reportPath()
	info, err := os.Stat(place)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return project.Fail("there is no report at %s: the agent writes it there, then runs this", place)
	case err != nil:
		return project.Fail("%s: %v", place, err)
	case !info.Mode().IsRegular():
		return project.Fail("%s is not a file", place)
	case info.Size() > reportLimit:
		return project.Fail("%s is %d bytes, more than the %d a report may hold", place, info.Size(), reportLimit)
	}
	records := receipts.ReadRecords(receipts.RunLogPaths())
	test := work.proj.Config.Section("test")
	deps := func(node string) []string { return scopes.CompositeDeps(test, node) }
	requiredMissing := false
	var said []string
	for index := range work.scopes {
		each := &work.scopes[index]
		each.Missing = receipts.PassFor(records, work.proj.Name, work.tip, each.Scope, deps)
		each.Passed = len(each.Missing) == 0
		mark := "advised"
		if each.Required {
			mark = "required"
		}
		switch {
		case each.Passed:
			said = append(said, fmt.Sprintf("%s passed (%s)", each.Scope, mark))
		case len(each.Missing) == 1 && each.Missing[0] == each.Scope:
			said = append(said, fmt.Sprintf("%s missing (%s)", each.Scope, mark))
		default:
			said = append(said, fmt.Sprintf("%s missing (%s; no pass of %s)", each.Scope, mark, strings.Join(each.Missing, ", ")))
		}
		requiredMissing = requiredMissing || each.Required && !each.Passed
	}
	if asJSON {
		if err := writeJSON(stdout, map[string]any{"card": work.card, "branch": work.branch, "tip": work.tip, "base": work.base,
			"report": place, "scopes": work.scopes}); err != nil {
			return err
		}
	} else {
		fmt.Fprintf(stdout, "%s %s scopes: %s; report %s\n", work.card, work.tip[:min(7, len(work.tip))], strings.Join(said, ", "), place)
	}
	if requiredMissing {
		return &project.Problem{Code: 1}
	}
	return nil
}
