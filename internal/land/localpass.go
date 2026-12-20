package land

import (
	"fmt"
	"strings"

	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/receipts"
)

// A local pass binds `jst test changed` to what is merged (issue #140): the host's checks say
// nothing of the scopes that run only on a person's machine, so without this a commit pushed after
// that pass could land untested. The evidence is the run log jst test already keeps; nothing new
// is stored and nothing is posted to the host.

// changedAsked is the scope whose pass counts; the top scope (config.TopScope) is the stricter
// one that also does.
const (
	changedAsked = "changed"
	// leftToCI is `jst test changed`'s answer when nothing needs to run here: CI covers it, and
	// jst land waits for CI.
	leftToCI = "left-to-ci"
)

// changedPassRequired says whether the base's file asks for a local pass: `land.changed_pass`
// when it is set, else whether its `test` section has `selection` or a `changed` scope (a project
// where `jst test changed` is how a change is tested before a pull request).
func changedPassRequired(policy config.Land, baseFile []byte) bool {
	if policy.ChangedPass != nil {
		return *policy.ChangedPass
	}
	parsed, err := config.Parse(baseFile)
	if err != nil {
		return false
	}
	test := parsed.Section("test")
	if test == nil {
		return false
	}
	if _, found := test["selection"]; found {
		return true
	}
	scopes, _ := test["scopes"].(map[string]any)
	_, found := scopes[changedAsked]
	return found
}

// wantedPass is the pass jst land looks for: a project's, at head, with head's merge base with base
// (the default branch's commit the change merges onto). `jst test changed` selects by the paths
// from the merge base to head, so the base's tip moving on alone changes neither what was selected
// nor the tree that was tested. Only a command given the base by name ({base}) can read the tip;
// where the head's test section has one, the pass must also have run on that tip.
type wantedPass struct {
	project, head, baseName, base, mergeBase string
	// tipRead says the head's test section has a {base}: the pass counts only on base itself.
	tipRead bool
	// top is the base's top scope (config.TopScope), whose whole pass counts as well.
	top string
}

func (want wantedPass) String() string {
	if want.tipRead {
		return fmt.Sprintf("head %s, %s at %s (merge base %s; a scope reads {base}, so the tip counts), a tree clean at start and end, "+
			"scope `changed` (or `%s`)", short(want.head, 12), want.baseName, short(want.base, 12), short(want.mergeBase, 12), want.top)
	}
	return fmt.Sprintf("head %s, merge base %s with %s, a tree clean at start and end, scope `changed` (or `%s`)",
		short(want.head, 12), short(want.mergeBase, 12), want.baseName, want.top)
}

// topScopeOf is the top scope of a jackstay.json's test section: the last of its
// `test.selection.order`, else `gate` (also for a file that cannot be read).
func topScopeOf(file []byte) string {
	parsed, err := config.Parse(file)
	if err != nil {
		return config.GateScope
	}
	return config.TopScope(parsed.Section("test"))
}

// readsBaseTip says whether a jackstay.json's test section has a step or scope whose words hold
// {base}: such a command is given the base by name and may read its tip (a two-dot diff, a
// linter's new-from-revision). A file that cannot be read says yes.
func readsBaseTip(file []byte) bool {
	parsed, err := config.Parse(file)
	if err != nil {
		return true
	}
	test := parsed.Section("test")
	for _, kind := range []string{"steps", "scopes"} {
		entries, _ := test[kind].(map[string]any)
		for _, entry := range entries {
			node, _ := entry.(map[string]any)
			words, _ := node["run"].([]any)
			for _, word := range words {
				if text, _ := word.(string); strings.Contains(text, "{base}") {
					return true
				}
			}
		}
	}
	return false
}

// countsAsChanged says a record is a whole run's last line that passed `jst test changed` (or the
// gate) on a tree that was clean at the head when it began and when it ended: a step inside a
// gate, a nested run, a start, or a run whose steps changed the tree is not.
func countsAsChanged(record receipts.Record, want wantedPass) bool {
	if record.Text("project") != want.project || record.Inside() || record.Text("head") != want.head || record["clean"] != true ||
		record["clean_at_end"] != true {
		return false
	}
	switch record.Text("event") {
	case receipts.EventGate:
	case receipts.EventRun:
		if _, step := record["gate_run_id"]; step {
			return false
		}
	default:
		return false
	}
	switch record.Text("outcome") {
	case receipts.OutcomePassed, receipts.OutcomeReused, leftToCI:
	default:
		return false
	}
	// `asked` marks a whole `jst test changed`, split or not; the split run's `scope` is `changed`
	// also when a base or range narrowed it, so the scope alone never counts for it.
	if record.Text("asked") == changedAsked {
		return true
	}
	// The top scope counts only as a whole run: not narrowed (test names, a base, a range, a
	// selection) and not partial (`--failed`, `--filter`).
	_, partial := record["partial"]
	return record.Text("scope") == want.top && record["narrowed"] == false && !partial
}

// findChangedPass is the newest record that vouches for the wanted pass; failing that, the newest
// pass at the same head on another base (another merge base, or another tip where the tip is
// read), else nil for both.
func findChangedPass(records []receipts.Record, want wantedPass) (found, otherBase receipts.Record) {
	for _, record := range records {
		if !countsAsChanged(record, want) {
			continue
		}
		if record.Text("merge_base") == want.mergeBase && (!want.tipRead || record.Text("base") == want.base) {
			found = record
		} else {
			otherBase = record
		}
	}
	return found, otherBase
}

// requireChangedPass refuses unless the run log holds the wanted pass. The refusal names the pass
// it looked for, so an agent sees what to run rather than running jst land again.
func (work *session) requireChangedPass(head, baseName, base string) error {
	mergeBase, err := work.gitLine("merge-base", base, head)
	if err != nil {
		return failf(exitRefused, "the merge base of %s and %s cannot be found: %v", short(head, 10), short(base, 10), err)
	}
	root, err := work.gitLine("rev-parse", "--show-toplevel")
	if err != nil {
		return failf(exitRefused, "not a checkout: %v", err)
	}
	want := wantedPass{project: config.ProjectName(root, work.config, work.deps.Dir), head: head, baseName: baseName,
		base: base, mergeBase: mergeBase, tipRead: readsBaseTip(work.fileAt(head)), top: topScopeOf(work.fileAt(base))}
	records := work.deps.Records
	if records == nil {
		records = func() []receipts.Record { return receipts.ReadRecords(receipts.RunLogPaths()) }
	}
	found, otherBase := findChangedPass(records(), want)
	switch {
	case found != nil:
		run := found.Text("gate_run_id")
		if run == "" {
			run = found.Text("run_id")
		}
		work.say("a passing `jst test changed` vouches for %s on %s at %s (run %s)", short(head, 10), baseName, short(base, 10), run)
		return nil
	case otherBase != nil:
		return failf(exitRefused, "base moved, rerun jst test changed: its pass at %s ran on %s at %s, and %s is at %s now. "+
			"Looked for: %s. Fetch %s, run `jst test changed` again, then jst land",
			short(head, 12), baseName, short(otherBase.Text("base"), 12), baseName, short(base, 12), want, baseName)
	default:
		return failf(exitRefused, "no passing `jst test changed` for this change in the run log. Looked for: %s. "+
			"Commit everything, run `jst test changed` at %s, then jst land (`land.changed_pass` turns this off)",
			want, short(head, 12))
	}
}
