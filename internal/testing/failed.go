package scopes

import (
	"fmt"
	"slices"
	"strings"

	"github.com/zima-oss/jackstay/internal/judge"
	"github.com/zima-oss/jackstay/internal/receipts"
)

// partialFailedRerun is the run line's `partial` of a `jst test SCOPE --failed` run.
const partialFailedRerun = "failed-rerun"

// failedSet is what a `--failed` run reruns: the files that failed in the scope's last run in this
// checkout, and that run.
type failedSet struct {
	scope  string
	files  []string
	runID  string
	commit string
}

// failedRefusal is why --failed cannot go with the rest of the call, or nil. It reruns one scope
// asked for by name, in the working tree, with nothing else narrowing it.
func failedRefusal(name string, rest []string, chosen options, pinned bool) error {
	switch {
	case pinned || chosen.commit != "":
		return refused("--failed reruns in the working tree, without --commit")
	case name == "changed" || name == "auto" || name == ciCommand || name == uncoveredCommand || name == prePRCommand:
		return refused("--failed reruns one scope asked for by name, not `" + name + "`")
	case name == "gate":
		return refused("--failed does not rerun the gate: it lands a change, which a partial run never does; rerun a scope of its steps")
	case len(rest) > 0 || chosen.base != "":
		return refused("--failed takes no test names or --base: the failed files are the names")
	}
	return nil
}

// failedSetOf is the failed set of a scope's last recorded run in this checkout, or why it cannot
// be rerun. The set is safe while that run's commit is HEAD or in HEAD's history: commits and
// edits since are the fix being tried. A commit outside that history (another branch, a rebase, a
// reset) is a tree the set was not measured on, and is refused.
func (proj *project) failedSetOf(name string, entry map[string]any) (*failedSet, error) {
	switch {
	case len(depsOf(entry)) > 0 || !runsOn(entry, proj.operatingSystem):
		return nil, refused("--failed reruns a scope that runs one command here; `" + name + "` has deps, lists steps or does not run on " +
			proj.operatingSystem)
	case !slices.Contains(placeholdersOf(textsOf(entry["run"])), "files"):
		return nil, refused("`" + name + "` takes no files: --failed needs {files} in its words, where the failed files go")
	}
	last := lastRunOf(receipts.ReadRecords(proj.logPaths()), proj.name, name, proj.runLog.Where.Worktree)
	if last == nil {
		return nil, refused("no run of `" + name + "` in this checkout is in the record: run `jst test " + name + "` first")
	}
	set := &failedSet{scope: name, runID: last.Text("run_id"), commit: last.Text("head")}
	which := fmt.Sprintf("the last run of `%s` here (%s at %s)", name, set.runID, short(set.commit))
	whole := "; run `jst test " + name + "`"
	listed, recorded := last["failed_files"].([]any)
	switch outcome := last.Text("outcome"); {
	case outcome == receipts.OutcomePassed || outcome == receipts.OutcomeReused || outcome == receipts.OutcomeExited0:
		return nil, refused(which + " passed: there is nothing to rerun" + whole + " for the scope's pass")
	case outcome != receipts.OutcomeFailed:
		return nil, refused(which + " ended " + outcome + ", not failed: no failed file is known" + whole)
	case !recorded:
		return nil, refused(which + " has no structured report that names its failed files (judge junit, read whole)" + whole)
	case last["failed_files_unnamed"] == true:
		return nil, refused(which + " failed in a case whose report names no file (no file or classname attribute), " +
			"or in more files than are recorded" + whole)
	case len(listed) == 0:
		return nil, refused(which + " failed outside the test cases its report names: nothing to rerun" + whole)
	}
	for _, file := range listed {
		text, _ := file.(string)
		if text == "" || strings.HasPrefix(text, "-") {
			// A word that starts with - is an option to the runner, never a file.
			return nil, refused(which + " names a failed file that is empty or starts with -: " + shellQuote(text) + whole)
		}
		set.files = append(set.files, text)
	}
	since, err := proj.commitsSince(set.commit)
	if err != nil {
		return nil, refused(which + " " + err.Error() + ": its failed set may not hold here" + whole)
	}
	if !proj.runLog.Where.Clean {
		since += ", uncommitted changes"
	}
	proj.say("rerunning %d failed file(s) of run %s (at %s; %s): %s", len(set.files), set.runID, short(set.commit), since,
		joinSpace(set.files))
	return set, nil
}

// lastRunOf is the newest run line of a scope in a worktree that ran its command (a run refused, or
// given up waiting for the lock, ran nothing), or nil.
func lastRunOf(records []receipts.Record, project, scope, worktree string) receipts.Record {
	var found receipts.Record
	for _, record := range records {
		if record.Text("event") != receipts.EventRun || record.Text("project") != project || record.Text("scope") != scope ||
			record.Text("worktree") != worktree || record.Inside() {
			continue
		}
		switch record.Text("outcome") {
		case receipts.OutcomeNotStarted, receipts.OutcomeGaveUp, receipts.OutcomeStoppedWaiting:
			continue
		}
		found = record
	}
	return found
}

// commitsSince says how far HEAD is from a run's commit ("the same commit", "N commit(s) since"),
// or why the commit is not in HEAD's history.
func (proj *project) commitsSince(commit string) (string, error) {
	head := proj.runLog.Where.Head
	switch {
	case commit == "" || head == "":
		return "", fmt.Errorf("has no commit in the record")
	case commit == head:
		return "the same commit", nil
	}
	if _, err := proj.git(proj.ctx, proj.root, "merge-base", "--is-ancestor", commit, head); err != nil {
		return "", fmt.Errorf("was on a commit that is not in HEAD's history (another branch, a rebase or a reset)")
	}
	count := strings.TrimSpace(string(proj.gitText("rev-list", "--count", commit+".."+head)))
	return count + " commit(s) since", nil
}

// recordFailedFiles puts a judged JUnit run's failed files on its line, for a later --failed.
func recordFailedFiles(more map[string]any, reader *judge.Reader, outcome judge.Outcome) {
	files, complete, read := reader.JUnitFailedFiles()
	if !read || outcome != judge.Failed {
		return
	}
	more["failed_files"] = nonNil(files)
	if !complete {
		more["failed_files_unnamed"] = true
	}
}

// filesProblem is why a definition's words cannot hold {files}, or "": it is a whole word among the
// arguments of a scope (kind is the table, "scopes" or "steps") judged by its JUnit report, the
// judge that names the failed files.
func filesProblem(judgeName, kind string, words []string) string {
	switch {
	case kind != "scopes":
		return "holds {files}, which only a scope's words take (--failed reruns a scope)"
	case judgeName != string(judge.JUnit):
		return "holds {files}, which needs judge `junit`: its report names the failed files"
	case slices.Contains(placeholdersOf(words[:1]), "files"):
		return "holds {files} in its program: it belongs among the arguments"
	}
	for _, word := range words[1:] {
		if word != "{files}" && slices.Contains(placeholdersOf([]string{word}), "files") {
			return "holds {files} inside a word: it is a word of its own, which becomes one word per file"
		}
	}
	return ""
}

// partial is the failed set this run reruns, or nil when it runs its leaf whole.
func (did *ran) partial() *failedSet {
	if did.failed == nil || did.leaf.name != did.failed.scope {
		return nil
	}
	return did.failed
}

// partialWords is an outcome line that says it is a partial rerun and names the next step: the
// scope's whole run, the only one that counts for it.
func partialWords(words string, set *failedSet) string {
	note := fmt.Sprintf("partial: a rerun of %d failed file(s), not a pass of `%s`; next: jst test %s", len(set.files), set.scope, set.scope)
	if trimmed, closed := strings.CutSuffix(words, ")"); closed {
		return trimmed + "; " + note + ")"
	}
	return words + " (" + note + ")"
}
