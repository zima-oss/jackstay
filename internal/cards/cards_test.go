package cards

import (
	"slices"
	"strings"
	"testing"
)

func rules(t *testing.T) Rules {
	t.Helper()
	r, err := New("docs/work/tasks", "APP-[0-9]{3,}")
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestCheck(t *testing.T) {
	r := rules(t)
	known := r.Known([]string{"docs/work/tasks/APP-140-empty-state.md", "docs/work/tasks/APP-141-x.md", "README.md", "docs/work/tasks/APP-1400.md"})
	for _, tc := range []struct {
		name    string
		message string
		rules   []string
	}{
		{"one ID", "Fix it\n\nCard: APP-140\n", nil},
		{"two IDs", "x\n\nCard: APP-140, APP-141", nil},
		{"lines add up", "x\nCard: APP-140\nCard: APP-141", nil},
		{"a card's path", "x\nCard: docs/work/tasks/APP-140-empty-state.md", nil},
		{"backquotes and a full stop", "x\nCard: `APP-140`.", nil},
		{"none with a reason", "x\nCard: none (handoff after the release)", nil},
		{"carriage returns", "x\r\nCard: APP-140\r\n", nil},
		{"after GitHub's paragraph", "x\n\nCard: APP-140\n\nCo-authored-by: a <a@b>", nil},
		{"no line", "x\n\nAPP-140", []string{NoLine}},
		{"not at the first column", "x\n  Card: APP-140", []string{NoLine}},
		{"an ID with no card", "x\nCard: APP-999", []string{Unknown}},
		{"a longer number is another card", "x\nCard: APP-1400", nil},
		{"words after it", "x\nCard: APP-140 and more", []string{Unreadable}},
		{"another project's card", "x\nCard: DEV-270", []string{Unreadable}},
		{"a path outside the folder", "x\nCard: docs/APP-140-x.md", []string{Unreadable}},
		{"empty", "x\nCard: ", []string{Unreadable}},
		{"none without a reason", "x\nCard: none", []string{NoReason}},
		{"none not alone", "x\nCard: none (a), APP-140", []string{NoReason}},
		{"each line judged", "x\nCard: APP-140\nCard: what\nCard: APP-998", []string{Unreadable, Unknown}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			for _, f := range r.Check(tc.message, known) {
				got = append(got, f.Rule)
			}
			if !slices.Equal(got, tc.rules) {
				t.Fatalf("%q: got %v, want %v", tc.message, got, tc.rules)
			}
		})
	}
}

func TestIDOfFile(t *testing.T) {
	r := rules(t)
	for name, want := range map[string]string{
		"APP-140-a.md": "APP-140", "APP-140.md": "APP-140", "APP-1400-a.md": "APP-1400",
		"APP-14-a.md": "", "README.md": "", "xAPP-140.md": "",
	} {
		if got := r.IDOfFile(name); got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
}

func TestNew(t *testing.T) {
	if _, err := New("d", "A-(?!x)"); err == nil {
		t.Fatal("a pattern RE2 does not take was accepted")
	}
	if _, err := FromSection(map[string]any{"id": "A-[0-9]+"}); err == nil {
		t.Fatal("a section without dir was accepted")
	}
}

func TestCardLineDecisions(t *testing.T) {
	rules, err := New("docs/tasks/", "APP-[0-9]{3,}")
	if err != nil {
		t.Fatal(err)
	}
	known := rules.Known([]string{"docs/tasks/APP-140-x.md", "docs/tasks/APP-141.md", "docs/tasks/APP-142", "other/APP-143-x.md", "docs/tasks/sub/APP-144-x.md"})
	if len(known) != 2 || !known["APP-140"] || !known["APP-141"] {
		t.Errorf("known: %v", known)
	}
	cases := []struct {
		message string
		rules   []string
	}{
		{"Card: APP-140", nil},
		{"Card: none (x).", nil},
		{"Card: none (a (b))", nil},
		{"Card: none()", []string{NoReason}},
		{"Card: none", []string{NoReason}},
		{"Card: ./docs/tasks/APP-140-x.md", nil},
		{"Card: `docs/tasks/APP-140-x.md`.", nil},
		{"Card: ` APP-140 `", nil},
		{"Card: APP-140,, APP-141", []string{Unreadable}},
		{"Card: APP-140, none (x)", []string{NoReason}},
		{"Card: APP-140\nCard: none (x)", []string{NoReason}},
		{"Card: APP-140, APP-140", nil},
		{"Card: APP-999", []string{Unknown}},
		{"Card: other/APP-140-x.md", []string{Unreadable}},
		{"Card: APP-140 and more", []string{Unreadable}},
		{"no line", []string{NoLine}},
	}
	for _, c := range cases {
		var got []string
		for _, finding := range rules.Check(c.message, known) {
			got = append(got, finding.Rule)
		}
		if strings.Join(got, ",") != strings.Join(c.rules, ",") {
			t.Errorf("%q: %v, want %v", c.message, got, c.rules)
		}
	}
	anywhere := rules.Anywhere("APP-140 APP-141,xAPP-142 APP-1430x -APP-144 APP-145.APP-146 APP-140")
	if strings.Join(anywhere, ",") != "APP-140,APP-141,APP-145,APP-146" {
		t.Errorf("anywhere: %v", anywhere)
	}
	if got := rules.Anywhere("backlog: APP-1400 merged, APP-150"); strings.Join(got, ",") != "APP-1400,APP-150" {
		t.Errorf("anywhere longest: %v", got)
	}
}

func TestCardIDCannotMatchEmptyText(t *testing.T) {
	for _, pattern := range []string{"A*", "(?:APP-[0-9]+)?"} {
		if _, err := New("cards", pattern); err == nil {
			t.Errorf("accepted card ID pattern %q that can match empty text", pattern)
		}
	}
}

// `ID (closes)` says the change finishes the card: an ID, its path, backquotes or a full stop
// around it, alone or among bare items; `none` with it, or another bracket word, is refused.
func TestTheClosesForm(t *testing.T) {
	r := rules(t)
	known := r.Known([]string{"docs/work/tasks/APP-140-empty-state.md", "docs/work/tasks/APP-141-x.md"})
	for _, tc := range []struct {
		name    string
		message string
		rules   []string
		closing []string
	}{
		{"an ID", "x\nCard: APP-140 (closes)", nil, []string{"APP-140"}},
		{"backquotes", "x\nCard: `APP-140` (closes)", nil, []string{"APP-140"}},
		{"a path", "x\nCard: docs/work/tasks/APP-140-empty-state.md (closes)", nil, []string{"APP-140"}},
		{"a backquoted path and a full stop", "x\nCard: `docs/work/tasks/APP-140-empty-state.md` (closes).", nil, []string{"APP-140"}},
		{"among bare items", "x\nCard: APP-140, APP-141 (closes)", nil, []string{"APP-141"}},
		{"bare and closes in one message", "x\nCard: APP-140\nCard: APP-140 (closes)", nil, []string{"APP-140"}},
		{"closes twice", "x\nCard: APP-140 (closes), APP-140 (closes)", nil, []string{"APP-140"}},
		{"bare only", "x\nCard: APP-140", nil, nil},
		{"another bracket word", "x\nCard: APP-140 (wip)", []string{Unreadable}, nil},
		{"no space before the bracket", "x\nCard: APP-140(closes)", []string{Unreadable}, nil},
		{"closes alone", "x\nCard: (closes)", []string{Unreadable}, nil},
		{"none closes", "x\nCard: none (closes)", []string{NoReason}, nil},
		{"none with a closing card", "x\nCard: none (a), APP-140 (closes)", []string{NoReason}, []string{"APP-140"}},
		{"an unknown card", "x\nCard: APP-999 (closes)", []string{Unknown}, []string{"APP-999"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			for _, f := range r.Check(tc.message, known) {
				got = append(got, f.Rule)
			}
			if !slices.Equal(got, tc.rules) {
				t.Errorf("%q: got %v, want %v", tc.message, got, tc.rules)
			}
			if closing := r.Closing(tc.message); !slices.Equal(closing, tc.closing) {
				t.Errorf("%q closes %v, want %v", tc.message, closing, tc.closing)
			}
		})
	}
}

func TestReverted(t *testing.T) {
	message := "Revert \"feature\"\n\nThis reverts commit 0123456789abcdef0123456789abcdef01234567.\r\n" +
		"  This reverts commit abcdef1.\nReverts owner/repo#42\nThis reverts commit xyz.\nReverts #7\nprose: This reverts commit 1234567"
	commits, pulls := Reverted(message)
	if !slices.Equal(commits, []string{"0123456789abcdef0123456789abcdef01234567", "abcdef1"}) || !slices.Equal(pulls, []int{42}) {
		t.Errorf("commits %v, pulls %v", commits, pulls)
	}
	if lines := RevertLines(message); len(lines) != 3 || lines[1] != "This reverts commit abcdef1." {
		t.Errorf("lines %q", lines)
	}
	if commits, _ := Reverted("This reverts commit abc1234"); len(commits) != 1 {
		t.Error("a prefix of 7")
	}
	if commits, _ := Reverted("This reverts commit abc123"); len(commits) != 0 {
		t.Error("a prefix of 6 is too short")
	}
}

func TestUnionOf(t *testing.T) {
	r := rules(t)
	union := r.UnionOf([]string{
		"one\nCard: APP-100\nBatch-member: s1@abc1234\nThis reverts commit abcdef1.",
		"two\nCard: `docs/work/tasks/APP-101-x.md` (closes), APP-100.\nBatch-member: s1@abc1234\nBatch-member: s2@def5678",
		"three\nCard: APP-100 (closes), APP-999 (closes)\n  Card: APP-102\nnot: Batch-member: s3@1234567",
	})
	if union.Card != "Card: APP-100 (closes), APP-101 (closes), APP-999 (closes)" {
		t.Errorf("card %q", union.Card)
	}
	if !slices.Equal(union.BatchMembers, []string{"Batch-member: s1@abc1234", "Batch-member: s2@def5678"}) {
		t.Errorf("members %q", union.BatchMembers)
	}
	if !slices.Equal(union.Reverts, []string{"This reverts commit abcdef1."}) {
		t.Errorf("reverts %q", union.Reverts)
	}
	// Without a card, the last `none` line; a card wins over `none`.
	if got := r.UnionOf([]string{"Card: none (a)", "Card: none (b)"}).Card; got != "Card: none (b)" {
		t.Errorf("none %q", got)
	}
	if got := r.UnionOf([]string{"Card: none (a)", "Card: APP-100"}).Card; got != "Card: APP-100" {
		t.Errorf("a card and none %q", got)
	}
	if got := r.UnionOf([]string{"no lines"}).Card; got != "" {
		t.Errorf("no lines %q", got)
	}
	// The zero Rules keep items as written.
	if got := (Rules{}).UnionOf([]string{"Card: X-1, `X-2`.", "Card: X-2 (closes), none (x)"}).Card; got != "Card: X-1, X-2 (closes)" {
		t.Errorf("zero rules %q", got)
	}
}

func TestMissing(t *testing.T) {
	r := rules(t)
	commits := []Commit{
		{Hash: "1111111111aaaa", Message: "one\n\nCard: APP-100"},
		{Hash: "2222222222bbbb", Message: "two\n\nCard: APP-101 (closes), APP-100 (closes)\nBatch-member: s2@abc1234"},
		{Hash: "3333333333cccc", Message: "three\n\nCard: APP-101"},
	}
	texts := func(found []Finding) []string {
		var out []string
		for _, finding := range found {
			if finding.Rule != Incomplete {
				t.Errorf("rule %s", finding.Rule)
			}
			out = append(out, finding.Text)
		}
		return out
	}
	got := texts(r.Missing("Card: APP-100", commits))
	want := []string{"APP-101, named by commit 2222222222", "APP-100 (closes), so written by commit 2222222222",
		`"Batch-member: s2@abc1234", carried by commit 2222222222`}
	if !slices.Equal(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
	if got := r.Missing("Card: docs/work/tasks/APP-100-a.md (closes), APP-101 (closes)\nBatch-member: s2@abc1234\n", commits); len(got) != 0 {
		t.Errorf("a complete description %+v", got)
	}
	// A card the description closes and a commit only names is fine; an unreadable item gives nothing.
	if got := r.Missing("Card: APP-100 (closes)", []Commit{{Hash: "4", Message: "Card: APP-100, nope"}}); len(got) != 0 {
		t.Errorf("more in the description %+v", got)
	}
}

// What a commit asks for once the base has landed since: an item stays unless a landing that stands
// gives it, and a `(closes)` unless the landing closed the card too.
func TestUnlanded(t *testing.T) {
	r := rules(t)
	const member = "Batch-member: s1@0123456789abcdef0123456789abcdef01234567"
	commit := Commit{Hash: "1", Message: "work\n\nCard: APP-100 (closes), APP-101\n" + member}
	all := "Card: APP-100 (closes)\nCard: APP-101\n" + member
	landing := Commit{Hash: "2222222222", Subject: "lower (#7)", Message: "lower (#7)\n\nCard: APP-100 (closes), APP-101\n" + member}
	for name, each := range map[string]struct {
		landed []Commit
		want   string
	}{
		"nothing landed":                       {nil, all},
		"all of it landed":                     {[]Commit{landing}, ""},
		"named and not closed":                 {[]Commit{{Hash: "3", Message: "x\n\nCard: APP-100, APP-101"}}, "Card: APP-100 (closes)\n" + member},
		"in two landings":                      {[]Commit{{Hash: "3", Message: "x\n\nCard: APP-101 (closes)"}, {Hash: "4", Message: member}}, "Card: APP-100 (closes)"},
		"another tip of the slice":             {[]Commit{{Hash: "3", Message: "Batch-member: s1@1123456789abcdef0123456789abcdef01234567"}}, all},
		"reverted by its hash":                 {[]Commit{landing, {Hash: "3", Message: "Revert\n\nThis reverts commit 2222222222."}}, all},
		"reverted by its pull request":         {[]Commit{landing, {Hash: "3", Message: "Revert\n\nReverts owner/checkout#7"}}, all},
		"the revert names what it undoes":      {[]Commit{landing, {Hash: "3", Message: "Revert\n\nReverts owner/checkout#7\n\nCard: APP-101"}}, all},
		"another landing beside the reverted":  {[]Commit{landing, {Hash: "3", Message: "Reverts owner/checkout#7"}, {Hash: "4", Message: "Card: APP-101"}}, "Card: APP-100 (closes)\n" + member},
		"another pull request is the reverted": {[]Commit{landing, {Hash: "3", Message: "Reverts owner/checkout#70"}}, ""},
	} {
		if got := r.Unlanded(commit, each.landed); got.Message != each.want || got.Hash != "1" {
			t.Errorf("%s: %q, want %q", name, got.Message, each.want)
		}
	}
}

// A merge's revert continues its line; the continuation goes with it, and nothing else does.
func TestRevertLinesKeepAMergeRevertsContinuation(t *testing.T) {
	message := "Revert \"Merge x\"\n\nThis reverts commit 0123456789abcdef0123456789abcdef01234567, reversing\nchanges made to abcdef1234567.\nchanges made to nothing\n"
	want := []string{"This reverts commit 0123456789abcdef0123456789abcdef01234567, reversing", "changes made to abcdef1234567."}
	if got := RevertLines(message); !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
	if commits, pulls := Reverted(message); len(commits) != 1 || len(pulls) != 0 {
		t.Errorf("commits %v, pulls %v", commits, pulls)
	}
	if got := RevertLines("prose\nchanges made to x."); len(got) != 0 {
		t.Errorf("a continuation alone %q", got)
	}
}

func TestBatchMemberSplitsAtTheLastAt(t *testing.T) {
	sha := strings.Repeat("a", 40)
	for line, want := range map[string][2]string{
		"Batch-member: fix@" + sha:           {"fix", sha},
		"Batch-member: user@host/fix@" + sha: {"user@host/fix", sha},
		"Batch-member: fix@" + sha[:12]:      {},
		"Batch-member: @" + sha:              {},
		"Card: fix@" + sha:                   {},
	} {
		branch, tip, ok := BatchMember(line)
		if ok != (want[0] != "") || branch != want[0] || tip != want[1] {
			t.Errorf("%q: %q %q %v", line, branch, tip, ok)
		}
	}
}
