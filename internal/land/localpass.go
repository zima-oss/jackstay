package land

import (
	"fmt"

	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/receipts"
)

// A local pass binds `jst test changed` to what is merged (issue #140): the host's checks say
// nothing of the scopes that run only on a person's machine, so without this a commit pushed after
// that pass could land untested. The evidence is the run log jst test already keeps; nothing new
// is stored and nothing is posted to the host.

// changedAsked is the scope whose pass counts, and gate the stricter one that also does.
const (
	changedAsked = "changed"
	gateScope    = "gate"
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

// wantedPass is the pass jst land looks for: a project's, at head, on base (the default branch's
// commit the change merges onto) and its merge base with head.
type wantedPass struct {
	project, head, baseName, base, mergeBase string
}

func (want wantedPass) String() string {
	return fmt.Sprintf("head %s, %s at %s (merge base %s), a clean tree, scope `changed` (or `gate`)",
		short(want.head, 12), want.baseName, short(want.base, 12), short(want.mergeBase, 12))
}

// countsAsChanged says a record is a whole run's last line that passed `jst test changed` (or the
// gate) from a clean tree at the head: a step inside a gate, a nested run or a start is not.
func countsAsChanged(record receipts.Record, want wantedPass) bool {
	if record.Text("project") != want.project || record.Inside() || record.Text("head") != want.head || record["clean"] != true {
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
	return record.Text("asked") == changedAsked || record.Text("scope") == gateScope
}

// findChangedPass is the newest record that vouches for the wanted pass; failing that, the newest
// pass at the same head on another base (the base moved after it), else nil for both.
func findChangedPass(records []receipts.Record, want wantedPass) (found, otherBase receipts.Record) {
	for _, record := range records {
		if !countsAsChanged(record, want) {
			continue
		}
		if record.Text("base") == want.base && record.Text("merge_base") == want.mergeBase {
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
		base: base, mergeBase: mergeBase}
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
