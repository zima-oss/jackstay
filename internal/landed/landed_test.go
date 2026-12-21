package landed

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/testrepo"
)

func config(unit string) string {
	return `{"jackstay_schema": 2, "project": "demo", "cards": {"dir": "docs/tasks", "id": "APP-[0-9]{3,}", "unit": "` + unit +
		`", "branch": "main", "since": "2026-03-01", "first_new": "APP-150", "snapshots": "docs/landed"}}`
}

func card(state, commits string) string {
	return "---\n{\"state\": \"" + state + "\", \"commits\": " + commits + "}\n---\n# Card\n"
}

func cardsRun(t *testing.T, args ...string) (string, string, int) {
	t.Helper()
	var out, errs bytes.Buffer
	code := runCards(args, nil, &out, &errs)
	return out.String(), errs.String(), code
}

func landedOf(t *testing.T, out string) map[string][]string {
	t.Helper()
	var views []cardView
	if err := json.Unmarshal([]byte(out), &views); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	found := map[string][]string{}
	for _, view := range views {
		for _, entry := range view.Landed {
			found[view.Card] = append(found[view.Card], entry.Subject)
		}
	}
	return found
}

func TestFirstParentAndNoMerges(t *testing.T) {
	repo := testrepo.New(t, map[string]string{"jackstay.json": config("pr"), "docs/tasks/APP-150-a.md": card("open", "[]")})
	t.Setenv("GIT_AUTHOR_DATE", "2026-03-02T00:00:00Z")
	t.Setenv("GIT_COMMITTER_DATE", "2026-03-02T00:00:00Z")
	repo.Git("checkout", "-q", "-b", "side")
	repo.Commit("side work\n\nCard: APP-150", map[string]string{"s": "1"})
	repo.Git("checkout", "-q", "main")
	repo.Commit("main work\n\nCard: APP-150", map[string]string{"m": "1"})
	repo.Git("merge", "-q", "--no-ff", "-m", "merge side\n\nCard: APP-150", "side")
	out, errs, code := cardsRun(t, "--json")
	if code != 0 {
		t.Fatal(errs)
	}
	if got := strings.Join(landedOf(t, out)["APP-150"], "|"); got != "merge side|main work" {
		t.Errorf("pr reads the first parent: %q", got)
	}
	repo.Write(map[string]string{"jackstay.json": config("commit")})
	out, _, _ = cardsRun(t, "--json")
	got := landedOf(t, out)["APP-150"]
	if len(got) != 2 || !strings.Contains(strings.Join(got, "|"), "side work") || strings.Contains(strings.Join(got, "|"), "merge") {
		t.Errorf("commit reads every non-merge commit: %q", got)
	}
}

func TestBranchChoice(t *testing.T) {
	repo := testrepo.New(t, map[string]string{"jackstay.json": config("pr"), "docs/tasks/APP-150-a.md": card("open", "[]")})
	here := repo2(repo.Root)
	if ref, err := here.resolveBranch("main"); err != nil || ref != "refs/heads/main" {
		t.Errorf("local only: %q %v", ref, err)
	}
	old := repo.Git("rev-parse", "HEAD")
	repo.Git("remote", "add", "origin", repo.Root)
	newer := repo.Commit("ahead", nil)
	repo.Git("update-ref", "refs/remotes/origin/main", newer)
	repo.Git("update-ref", "refs/heads/main", old)
	repo.Git("checkout", "-q", "--detach", old)
	if ref, _ := here.resolveBranch("main"); ref != "refs/remotes/origin/main" {
		t.Errorf("the remote copy ahead: %q", ref)
	}
	repo.Git("update-ref", "refs/heads/main", newer)
	repo.Git("update-ref", "refs/remotes/origin/main", old)
	if ref, _ := here.resolveBranch("main"); ref != "refs/heads/main" {
		t.Errorf("the local branch ahead: %q", ref)
	}
	if _, err := here.resolveBranch("trunk"); err == nil {
		t.Error("no such branch")
	}
}

func repo2(root string) repo { return repo{git: gitDir(root)} }

func TestSnapshotsAndStale(t *testing.T) {
	repo := testrepo.New(t, map[string]string{"jackstay.json": config("pr"),
		"docs/tasks/APP-140-a.md": card("done", `["abc1234..abc9999", "1111111"]`), "docs/tasks/APP-150-b.md": card("open", "[]")})
	first := repo.Git("rev-parse", "HEAD")
	t.Setenv("GIT_AUTHOR_DATE", "2026-03-02T00:00:00Z")
	t.Setenv("GIT_COMMITTER_DATE", "2026-03-02T00:00:00Z")
	repo.Commit("work (#9)\n\nCard: APP-150", map[string]string{"w": "1"})
	out, errs, code := cardsRun(t, "snapshot", "--write")
	if code != 0 || !strings.Contains(out, "docs/landed/landed-") {
		t.Fatalf("write: %q %q", out, errs)
	}
	out, _, _ = cardsRun(t, "snapshot", "--write")
	if !strings.Contains(out, ".json") || !strings.Contains(out, "-2.json") {
		t.Errorf("a second snapshot the same day takes the next name: %q", out)
	}
	names, _ := filepath.Glob(filepath.Join(repo.Root, "docs/landed/landed-*.json"))
	if len(names) != 2 {
		t.Fatalf("%v", names)
	}
	relative, _ := filepath.Rel(repo.Root, names[0])
	kept := mustRead(t, names[0])
	if out, _, code := cardsRun(t, "compare", relative); code != 0 || !strings.Contains(out, "every one of the 1 entries") {
		t.Errorf("compare before a rewrite: %q %d", out, code)
	}
	repo.Commit("more\n\nCard: APP-150", map[string]string{"m": "1"})
	if out, _, code := cardsRun(t, "compare", relative); code != 1 || !strings.Contains(out, "1 commits landed") {
		t.Errorf("a commit after the snapshot: %q %d", out, code)
	}
	repo.Git("reset", "-q", "--hard", first)
	repo.Write(map[string]string{relative: kept})
	out, _, code = cardsRun(t, "compare", relative)
	if code != 1 || !strings.Contains(out, "lost: APP-150 landed") {
		t.Errorf("a collapse: %q %d", out, code)
	}
	out, _, _ = cardsRun(t, "--json")
	if got := landedOf(t, out)["APP-150"]; len(got) != 1 || got[0] != "work (#9)" {
		t.Errorf("history joined with the snapshot: %q", got)
	}
	mapFile := filepath.Join(t.TempDir(), "commit-map")
	if err := os.WriteFile(mapFile, []byte("old new\nabc1234ffff 2222222\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, _, code = cardsRun(t, "--stale", "--commit-map", mapFile)
	if code != 0 || !strings.Contains(out, "APP-140\tabc1234..abc9999\tnot on refs/heads/main\tnow 2222222") ||
		!strings.Contains(out, "1111111\tnot on") || !strings.Contains(out, "2 entries") {
		t.Errorf("stale: %q", out)
	}
}

func mustRead(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestSnapshotsReadStrictly(t *testing.T) {
	entry := `{"card": "APP-150", "kind": "landed", "author_date": "d", "author": "a", "subject": "s", "pr": 3, "hash_then": "h"}`
	for _, bad := range []string{
		`{"format": "jackstay-cards-snapshot", "entries": []} {"format": "jackstay-cards-snapshot", "entries": [` + entry + `]}`,
		`{"format": "jackstay-cards-snapshot", "entries": [` + entry + `], "entries": []}`,
		`{"format": "jackstay-cards-snapshot", "entries": [1]}`,
		`{"format": "other", "entries": []}`,
	} {
		if _, _, _, err := readSnapshot(bad, "s.json"); err == nil {
			t.Errorf("%s read", bad)
		}
	}
	found, _, _, err := readSnapshot(`{"format": "jackstay-cards-snapshot", "extra": 1, "entries": [`+entry+`]}`, "s.json")
	if err != nil || len(found) != 1 || found[0].PR == nil || *found[0].PR != 3 {
		t.Errorf("%v %v", found, err)
	}
}

func TestTruthy(t *testing.T) {
	for _, zero := range []any{nil, false, "", []any{}, map[string]any{}, json.Number("0"), json.Number("-0"), json.Number("0.00"), json.Number("0e0")} {
		if truthy(zero) {
			t.Errorf("%#v", zero)
		}
	}
	for _, some := range []any{true, "x", []any{1}, json.Number("1"), json.Number("0.1")} {
		if !truthy(some) {
			t.Errorf("%#v", some)
		}
	}
}

func runRangeInto(t *testing.T, out *bytes.Buffer, selection string) int {
	t.Helper()
	var errs bytes.Buffer
	code := runRange([]string{selection}, nil, out, &errs)
	if code == 2 {
		t.Fatal(errs.String())
	}
	return code
}

// A merge of the default branch into a topic (what `jst sync` makes) is not judged; a merge of
// another branch without a Card line still is.
func TestRangeSkipsMergesFromTheDefaultBranch(t *testing.T) {
	repo := testrepo.New(t, map[string]string{"jackstay.json": config("pr"), "docs/tasks/APP-150-a.md": card("open", "[]")})
	t.Setenv("GIT_AUTHOR_DATE", "2026-03-02T00:00:00Z")
	t.Setenv("GIT_COMMITTER_DATE", "2026-03-02T00:00:00Z")
	repo.Git("checkout", "-q", "-b", "topic")
	repo.Commit("topic work\n\nCard: APP-150", map[string]string{"t": "1"})
	repo.Git("checkout", "-q", "main")
	repo.Commit("main work\n\nCard: APP-150", map[string]string{"m": "1"})
	repo.Git("checkout", "-q", "topic")
	repo.Git("merge", "-q", "--no-ff", "-m", "Merge main into topic", "main")
	var out bytes.Buffer
	if code := runRangeInto(t, &out, "main..topic"); code != 0 {
		t.Errorf("the sync merge is skipped, got %d: %s", code, out.String())
	}

	repo.Git("checkout", "-q", "-b", "other", "main~1")
	repo.Commit("other work\n\nCard: APP-150", map[string]string{"o": "1"})
	repo.Git("checkout", "-q", "topic")
	repo.Git("merge", "-q", "--no-ff", "-m", "Merge other into topic", "other")
	out.Reset()
	if code := runRangeInto(t, &out, "main..topic"); code != 1 || !strings.Contains(out.String(), "Merge other into topic") {
		t.Errorf("a merge of another branch is still judged, got %d: %s", code, out.String())
	}
}

// cardKinds are the card-level disagreements of `jst cards --check --json`, as "kind CARD".
func cardKinds(t *testing.T) []string {
	t.Helper()
	out, errs, code := cardsRun(t, "--check", "--json")
	if code == 2 {
		t.Fatal(errs)
	}
	var found []Disagreement
	if err := json.Unmarshal([]byte(out), &found); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	var kinds []string
	for _, item := range found {
		if item.Card != "" {
			kinds = append(kinds, item.Kind+" "+item.Card)
		}
	}
	return kinds
}

// Each row of the state matrix (written state × what landed), and the two revert shapes that
// cancel a closing landing.
func TestTheStateMatrixAndReverts(t *testing.T) {
	files := map[string]string{"jackstay.json": config("pr")}
	written := map[string]string{
		"150": "ready", "151": "ready", "152": "ready",
		"153": "active", "154": "active", "155": "active",
		"156": "blocked", "157": "blocked", "158": "dropped", "159": "dropped",
		"160": "done", "161": "done", "164": "done", "162": "verified", "163": "verified",
		"165": "active", "166": "active", "167": "active", "168": "active", "169": "active",
	}
	for number, state := range written {
		files["docs/tasks/APP-"+number+"-x.md"] = card(state, "[]")
	}
	repo := testrepo.New(t, files)
	t.Setenv("GIT_AUTHOR_DATE", "2026-03-02T00:00:00Z")
	t.Setenv("GIT_COMMITTER_DATE", "2026-03-02T00:00:00Z")
	step := 0
	land := func(message string) string {
		step++
		return repo.Commit(message, map[string]string{"work": strings.Repeat("x", step)})
	}
	land("closing (#1)\n\nCard: APP-150 (closes)")
	land("bare (#2)\n\nCard: APP-151, APP-154, APP-157, APP-159, APP-163, APP-164")
	land("closing (#3)\n\nCard: APP-153 (closes), APP-156 (closes), APP-158 (closes), APP-161 (closes)")
	// Shape a: git's revert of the closing commit, by a 7-character prefix.
	reverted := land("closing (#4)\n\nCard: APP-165 (closes)")
	land("Revert \"closing\" (#5)\n\nThis reverts commit " + reverted[:7] + ".\n\nCard: APP-165")
	// Shape b: GitHub's revert button names the pull request.
	land("closing (#21)\n\nCard: APP-166 (closes)")
	land("Revert \"closing\" (#22)\n\nReverts owner/repo#21\n\nCard: APP-166")
	// A revert pull request of two commits: its description keeps both lines.
	first := land("closing a (#31)\n\nCard: APP-167 (closes)")
	second := land("closing b (#32)\n\nCard: APP-168 (closes)")
	land("Revert two (#33)\n\n- Revert a\n- Revert b\n\nThis reverts commit " + first + ".\nThis reverts commit " + second + ".\n\nCard: none (revert)")
	// Moved back without a revert: a revert of another commit does not cancel it.
	land("closing (#41)\n\nCard: APP-169 (closes)")
	land("Revert \"other\" (#42)\n\nThis reverts commit " + first + ".\nReverts owner/repo#4\n\nCard: none (revert)")

	got := cardKinds(t)
	slices.Sort(got)
	want := []string{
		"closed-with-nothing-landed APP-160",
		"closed-with-nothing-landed APP-162",
		"open-after-closing-landing APP-153",
		"open-after-closing-landing APP-156",
		"open-after-closing-landing APP-158",
		"open-after-closing-landing APP-169",
		"ready-with-work-landed APP-150",
		"ready-with-work-landed APP-151",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	out, _, _ := cardsRun(t, "APP-165")
	if !strings.Contains(out, "(closes, reverted)") {
		t.Errorf("a reverted closing landing is shown so: %s", out)
	}
	out, _, _ = cardsRun(t, "--json", "APP-153")
	if !strings.Contains(out, `"closes": true`) && !strings.Contains(out, `"closes":true`) {
		t.Errorf("the entry says it closes: %s", out)
	}
}

// With `cards.unit` commit, `jst lint range` refuses a commit that closes a card its own tree
// does not finish.
func TestRangeRefusesAClosingCommitWhoseCardIsOpen(t *testing.T) {
	repo := testrepo.New(t, map[string]string{"jackstay.json": config("commit"), "docs/tasks/APP-150-a.md": card("active", "[]")})
	t.Setenv("GIT_AUTHOR_DATE", "2026-03-02T00:00:00Z")
	t.Setenv("GIT_COMMITTER_DATE", "2026-03-02T00:00:00Z")
	repo.Git("checkout", "-q", "-b", "topic")
	repo.Commit("closes too early\n\nCard: APP-150 (closes)", map[string]string{"t": "1"})
	var out bytes.Buffer
	if code := runRangeInto(t, &out, "main..topic"); code != 1 || !strings.Contains(out.String(), "[card-closes-open]") ||
		!strings.Contains(out.String(), "docs/tasks/APP-150-a.md") {
		t.Errorf("an open card closed: %d %s", code, out.String())
	}
	repo.Commit("finish it\n\nCard: APP-150 (closes)", map[string]string{"docs/tasks/APP-150-a.md": card("done", "[]")})
	out.Reset()
	if code := runRangeInto(t, &out, "main..topic~1"); code != 1 {
		t.Errorf("the first commit's own tree is judged: %d %s", code, out.String())
	}
	out.Reset()
	if code := runRangeInto(t, &out, "topic~1..topic"); code != 0 {
		t.Errorf("the card is done in the closing commit's tree: %d %s", code, out.String())
	}
	repo.Write(map[string]string{"jackstay.json": config("pr")})
	repo.Git("commit", "-qam", "pr\n\nCard: APP-150")
	out.Reset()
	if code := runRangeInto(t, &out, "main..topic"); code != 0 {
		t.Errorf("a pr project's range reads lines only: %d %s", code, out.String())
	}
}

// With `cards.unit` commit, a closing commit's card must exist in its own tree: a card file added
// by a later commit of the range does not make it pass.
func TestRangeRefusesAClosingCommitBeforeItsCardExists(t *testing.T) {
	repo := testrepo.New(t, map[string]string{"jackstay.json": config("commit"), "docs/tasks/APP-150-a.md": card("done", "[]")})
	t.Setenv("GIT_AUTHOR_DATE", "2026-03-02T00:00:00Z")
	t.Setenv("GIT_COMMITTER_DATE", "2026-03-02T00:00:00Z")
	repo.Git("checkout", "-q", "-b", "topic")
	repo.Commit("closes a card not there yet\n\nCard: APP-151 (closes)", map[string]string{"t": "1"})
	repo.Commit("add the card\n\nCard: APP-151", map[string]string{"docs/tasks/APP-151-b.md": card("done", "[]")})
	var out bytes.Buffer
	if code := runRangeInto(t, &out, "main..topic"); code != 1 || !strings.Contains(out.String(), "[card-closes-open]") ||
		!strings.Contains(out.String(), "closes a card not there yet") || strings.Contains(out.String(), "add the card") {
		t.Errorf("a closing commit before its card: %d %s", code, out.String())
	}
}

// snapshotNow writes a snapshot and returns its path (from the root) and text.
func snapshotNow(t *testing.T, root string) (string, string) {
	t.Helper()
	out, errs, code := cardsRun(t, "snapshot", "--write")
	if code != 0 {
		t.Fatal(errs)
	}
	relative := strings.Fields(out[strings.Index(out, "docs/landed/"):])[0]
	return relative, mustRead(t, filepath.Join(root, relative))
}

// A snapshot keeps the facts of each landing (closes, what its message reverts), never a
// conclusion: after a collapse, `jst cards --check` still finds a card moved back by hand and lets
// a reverted one be; an old snapshot without the fields holds plain landings.
func TestSnapshotsKeepClosingLandings(t *testing.T) {
	repo := testrepo.New(t, map[string]string{"jackstay.json": config("pr"),
		"docs/tasks/APP-150-a.md": card("active", "[]"), "docs/tasks/APP-151-b.md": card("active", "[]")})
	first := repo.Git("rev-parse", "HEAD")
	t.Setenv("GIT_AUTHOR_DATE", "2026-03-02T00:00:00Z")
	t.Setenv("GIT_COMMITTER_DATE", "2026-03-02T00:00:00Z")
	repo.Commit("closing (#9)\n\nCard: APP-150 (closes)", map[string]string{"w": "1"})
	repo.Commit("closing (#10)\n\nCard: APP-151 (closes)", map[string]string{"w": "2"})
	repo.Commit("Revert \"closing\" (#11)\n\nReverts owner/repo#10\n\nCard: APP-151", map[string]string{"w": "1"})
	want := []string{"open-after-closing-landing APP-150"}
	if got := cardKinds(t); !slices.Equal(got, want) {
		t.Fatalf("before the collapse: %v", got)
	}
	relative, kept := snapshotNow(t, repo.Root)
	if !strings.Contains(kept, `"closes": true`) || !strings.Contains(kept, `"reverts_pulls"`) || strings.Contains(kept, "reverted") {
		t.Fatalf("the snapshot keeps facts, not conclusions: %s", kept)
	}
	repo.Git("reset", "-q", "--hard", first)
	repo.Write(map[string]string{relative: kept})
	if got := cardKinds(t); !slices.Equal(got, want) {
		t.Errorf("after the collapse: %v, want %v", got, want)
	}
	old := regexp.MustCompile(`,\s*"(closes": true|reverts_pulls": \[[^]]*\])`).ReplaceAllString(kept, "")
	if strings.Contains(old, "closes") || strings.Contains(old, "reverts") {
		t.Fatalf("the old snapshot still marks: %s", old)
	}
	repo.Write(map[string]string{relative: old})
	if got := cardKinds(t); len(got) != 0 {
		t.Errorf("an old snapshot holds no closing landing: %v", got)
	}
}

// closingRepo is a pr project with APP-150 active and its closing landing (#9) on main; it
// returns the repository, the commit before the landing and the landing's hash.
func closingRepo(t *testing.T) (*testrepo.Repo, string, string) {
	t.Helper()
	repo := testrepo.New(t, map[string]string{"jackstay.json": config("pr"), "docs/tasks/APP-150-a.md": card("active", "[]")})
	first := repo.Git("rev-parse", "HEAD")
	t.Setenv("GIT_AUTHOR_DATE", "2026-03-02T00:00:00Z")
	t.Setenv("GIT_COMMITTER_DATE", "2026-03-02T00:00:00Z")
	closing := repo.Commit("closing (#9)\n\nCard: APP-150 (closes)", map[string]string{"w": "1"})
	return repo, first, closing
}

func expectOpenAfterClosing(t *testing.T, when string) {
	t.Helper()
	if got := cardKinds(t); !slices.Equal(got, []string{"open-after-closing-landing APP-150"}) {
		t.Fatalf("%s: %v", when, got)
	}
}

func expectNoDisagreement(t *testing.T, when string) {
	t.Helper()
	if got := cardKinds(t); len(got) != 0 {
		t.Errorf("%s: %v", when, got)
	}
}

// commitSnapshot writes a snapshot and commits it.
func commitSnapshot(t *testing.T, repo *testrepo.Repo) (string, string) {
	t.Helper()
	relative, text := snapshotNow(t, repo.Root)
	repo.Git("add", "-A")
	repo.Git("commit", "-qm", "snapshot\n\nCard: none (snapshot)")
	return relative, text
}

// r2-F1: the closing landing in an older snapshot, its revert in a later one; after a collapse
// the later snapshot's revert cancels the earlier snapshot's landing.
func TestAnOlderClosingSnapshotIsCancelledByALaterRevertSnapshot(t *testing.T) {
	repo, first, closing := closingRepo(t)
	older, olderText := commitSnapshot(t, repo)
	repo.Commit("Revert \"closing\" (#10)\n\nThis reverts commit "+closing[:9]+".\n\nCard: APP-150", map[string]string{"w": "2"})
	newer, newerText := snapshotNow(t, repo.Root)
	if older == newer {
		t.Fatal("one snapshot")
	}
	repo.Git("reset", "-q", "--hard", first)
	repo.Write(map[string]string{older: olderText, newer: newerText})
	expectNoDisagreement(t, "the later snapshot's revert cancels")
}

// afterACollapse leaves a snapshot of the closing landing and no history of it.
func afterACollapse(t *testing.T) (*testrepo.Repo, string) {
	t.Helper()
	repo, first, closing := closingRepo(t)
	relative, kept := snapshotNow(t, repo.Root)
	repo.Git("reset", "-q", "--hard", first)
	repo.Write(map[string]string{relative: kept})
	expectOpenAfterClosing(t, "after the collapse")
	return repo, closing
}

// r2-F2: a revert committed after a collapse cancels a snapshot-only closing landing by its pull
// request.
func TestARevertByPullAfterACollapseCancels(t *testing.T) {
	repo, _ := afterACollapse(t)
	repo.Commit("Revert \"closing\" (#10)\n\nReverts owner/repo#9\n\nCard: none (revert)", map[string]string{"w": "2"})
	expectNoDisagreement(t, "the revert by pull request cancels")
}

// r2-F2: the same by the hash the snapshot kept.
func TestARevertByHashAfterACollapseCancels(t *testing.T) {
	repo, closing := afterACollapse(t)
	repo.Commit("Revert \"closing\" (#10)\n\nThis reverts commit "+closing+".\n\nCard: none (revert)", map[string]string{"w": "2"})
	expectNoDisagreement(t, "the revert by hash cancels")
}

// History and a snapshot holding one landing are one entry, and a later revert cancels it.
func TestHistoryAndASnapshotOverlapAsOneLanding(t *testing.T) {
	repo, _, closing := closingRepo(t)
	snapshotNow(t, repo.Root)
	expectOpenAfterClosing(t, "history and the snapshot")
	out, _, _ := cardsRun(t, "--json", "APP-150")
	if got := strings.Count(out, `"subject": "closing (#9)"`); got != 1 {
		t.Fatalf("one landing, got %d: %s", got, out)
	}
	repo.Commit("Revert \"closing\" (#10)\n\nThis reverts commit "+closing+".\n\nCard: none (revert)", map[string]string{"w": "2"})
	expectNoDisagreement(t, "the revert cancels the one landing")
}

// r3-F1: a revert that names no card is kept at the snapshot's level, so it still cancels after a
// collapse.
func TestACardlessRevertSurvivesACollapse(t *testing.T) {
	repo, first, _ := closingRepo(t)
	repo.Commit("Revert \"closing\" (#10)\n\nReverts owner/repo#9\n\nCard: none (revert)", map[string]string{"w": "2"})
	expectNoDisagreement(t, "before the collapse")
	relative, kept := snapshotNow(t, repo.Root)
	if !strings.Contains(kept, `"reverts_pulls": [`) {
		t.Fatalf("the snapshot keeps the cardless revert: %s", kept)
	}
	repo.Git("reset", "-q", "--hard", first)
	repo.Write(map[string]string{relative: kept})
	expectNoDisagreement(t, "after the collapse")
}

// r3-F2: two snapshots of one landing under different hashes (history rewritten between them); a
// revert naming the later hash cancels it, whichever snapshot is read first.
func TestARevertOfARewrittenLandingCancelsInEitherSnapshotOrder(t *testing.T) {
	for _, laterFirst := range []bool{false, true} {
		t.Run(map[bool]string{false: "older read first", true: "newer read first"}[laterFirst], func(t *testing.T) {
			repo, first, earlierHash := closingRepo(t)
			older, olderText := snapshotNow(t, repo.Root)
			repo.Git("reset", "-q", "--hard", first)
			t.Setenv("GIT_COMMITTER_DATE", "2026-03-04T00:00:00Z")
			laterHash := repo.Commit("closing (#9)\n\nCard: APP-150 (closes)", map[string]string{"w": "1", "rewritten": "1"})
			if laterHash == earlierHash {
				t.Fatal("not rewritten")
			}
			newer, newerText := snapshotNow(t, repo.Root)
			if older == newer {
				t.Fatal("one snapshot")
			}
			repo.Git("reset", "-q", "--hard", first)
			if laterFirst {
				olderText, newerText = newerText, olderText
			}
			repo.Write(map[string]string{older: olderText, newer: newerText})
			expectOpenAfterClosing(t, "after the collapse")
			repo.Commit("Revert \"closing\" (#10)\n\nThis reverts commit "+laterHash+".\n\nCard: none (revert)", map[string]string{"w": "2"})
			expectNoDisagreement(t, "the revert of the later hash cancels")
		})
	}
}

// `--stage S` keeps the cards whose file says that stage, in the listing and in --check; a suffix id
// (APP-150a) counts as its number, so it is new from first_new APP-150 on.
func TestStageFiltersTheListingAndTheCheck(t *testing.T) {
	staged := func(state, stage string) string {
		return "---\n{\"state\": \"" + state + "\", \"commits\": [], \"stage\": \"" + stage + "\"}\n---\n# Card\n"
	}
	settings := strings.Replace(config("pr"), `"APP-[0-9]{3,}"`, `"APP-[0-9]{3}[a-z]?"`, 1)
	repo := testrepo.New(t, map[string]string{"jackstay.json": settings,
		"docs/tasks/APP-150-a.md":  staged("ready", "S1"),
		"docs/tasks/APP-150a-b.md": staged("done", "S1"),
		"docs/tasks/APP-151-c.md":  staged("ready", "S2"),
		"docs/tasks/APP-152-d.md":  card("ready", "[]"),
	})
	t.Setenv("GIT_AUTHOR_DATE", "2026-03-02T00:00:00Z")
	t.Setenv("GIT_COMMITTER_DATE", "2026-03-02T00:00:00Z")
	repo.Commit("work (#1)\n\nCard: APP-150, APP-151", map[string]string{"w": "1"})
	repo.Commit("no line (#2)", map[string]string{"w": "2"})
	out, errs, code := cardsRun(t, "--stage", "S1", "--json")
	if code != 0 {
		t.Fatal(errs)
	}
	var views []cardView
	if err := json.Unmarshal([]byte(out), &views); err != nil {
		t.Fatal(err)
	}
	var listed []string
	for _, view := range views {
		listed = append(listed, view.Card)
	}
	if got := strings.Join(listed, ","); got != "APP-150,APP-150a" {
		t.Errorf("--stage S1 lists %s", got)
	}
	out, _, code = cardsRun(t, "--check", "--stage", "S1", "--json")
	var found []Disagreement
	if err := json.Unmarshal([]byte(out), &found); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	var kinds []string
	for _, item := range found {
		kinds = append(kinds, item.Kind+" "+item.Card)
	}
	slices.Sort(kinds)
	if want := "closed-with-nothing-landed APP-150a,ready-with-work-landed APP-150"; strings.Join(kinds, ",") != want || code != 1 {
		t.Errorf("--check --stage S1: %d %v", code, kinds)
	}
	if out, _, code := cardsRun(t, "--check", "--stage", "S9"); code != 0 || !strings.Contains(out, "no disagreement") {
		t.Errorf("a stage with no card: %d %s", code, out)
	}
	for _, args := range [][]string{{"--stage", "S1", "APP-151"}, {"--stage"}, {"--stale", "--stage", "S1"}, {"--stage", "S1", "snapshot"}, {"--check", "--stage", "--json"}} {
		if _, _, code := cardsRun(t, args...); code != 2 {
			t.Errorf("%v: exit %d", args, code)
		}
	}
}
