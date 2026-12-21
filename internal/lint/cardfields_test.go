package lint

import (
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/config"
)

const fieldsJSON = `{"jackstay_schema": 2, "project": "p",
 "cards": {"dir": "docs/cards", "id": "P-[0-9]{3}[a-z]?", "unit": "pr", "since": "2026-01-01", "first_new": "P-010"},
 "ids": {"P": {"files": "docs/cards/P-{n}-*.md", "width": 3}, "G": {"files": "docs/decisions/G-{n}-*.md", "width": 3}}}`

// fieldsTree is a tree whose cards use every field well: no rule fires on it.
func fieldsTree() mapFiles {
	card := func(members string) string { return "---\n{\"commits\": []" + members + "}\n---\n# Card\n" }
	return mapFiles{
		"docs/decisions/G-001-drop.md": "# G-001",
		"docs/cards/P-001-old.md":      card(`, "state": "blocked"`),
		"docs/cards/P-002-old.md":      card(`, "state": "dropped"`),
		"docs/cards/P-010-a.md":        card(`, "state": "ready", "stage": "R2"`),
		"docs/cards/P-010a-split.md":   card(`, "state": "done", "stage": "R2"`),
		"docs/cards/P-011-b.md":        card(`, "state": "dropped", "dropped_by": "G-001"`),
		"docs/cards/P-012-c.md":        card(`, "state": "blocked", "blocked_on": {"owner": "Which?", "options": ["a", "b"], "since": "2026-12-01", "was": "active"}`),
		"docs/cards/P-013-d.md":        card(`, "state": "blocked", "blocked_on": {"card": "P-010", "since": "2026-12-01"}`),
		"docs/cards/P-014-e.md":        card(`, "state": "blocked", "blocked_on": {"external": "https://example.com/issue/1", "since": "2026-12-01"}`),
		"docs/cards/P-015-f.md":        card(`, "state": "active", "decides": "G-002", "depends_on": ["P-010", "P-010a"], "touches": ["docs/**", "go.mod"]`),
	}
}

func fieldFindings(t *testing.T, files mapFiles) []Finding {
	t.Helper()
	return findingsWith(t, fieldsJSON, files)
}

func findingsWith(t *testing.T, settings string, files mapFiles) []Finding {
	t.Helper()
	loaded, err := config.Parse([]byte(settings))
	if err != nil {
		t.Fatal(err)
	}
	found, err := TreeRules(loaded, files, nil)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestCardFieldsAreSilentWhereWellUsed(t *testing.T) {
	if found := fieldFindings(t, fieldsTree()); len(found) != 0 {
		t.Fatalf("%+v", found)
	}
}

// Each rule fires on one card that breaks it, and only that rule.
func TestEachCardFieldRuleFires(t *testing.T) {
	cases := []struct {
		name, members, rule string
	}{
		{"depends on a card with no file", `"depends_on": ["P-099"]`, RuleDependsUnknown},
		{"depends on not a list", `"depends_on": "P-010"`, RuleDependsUnknown},
		{"depends on itself", `"depends_on": ["P-020"]`, RuleDependsCycle},
		{"new card blocked without blocked_on", `"state": "blocked"`, RuleBlockedShape},
		{"blocked_on two kinds", `"blocked_on": {"owner": "Q?", "card": "P-010", "since": "2026-12-01"}`, RuleBlockedShape},
		{"blocked_on no kind", `"blocked_on": {"since": "2026-12-01"}`, RuleBlockedShape},
		{"blocked_on without since", `"blocked_on": {"owner": "Q?"}`, RuleBlockedShape},
		{"blocked_on a date of another shape", `"blocked_on": {"owner": "Q?", "since": "12/01/2026"}`, RuleBlockedShape},
		{"blocked_on an unknown card", `"blocked_on": {"card": "P-099", "since": "2026-12-01"}`, RuleBlockedShape},
		{"blocked_on a link of another scheme", `"blocked_on": {"external": "ftp://example.com/x", "since": "2026-12-01"}`, RuleBlockedShape},
		{"blocked_on an unknown member", `"blocked_on": {"owner": "Q?", "since": "2026-12-01", "why": "x"}`, RuleBlockedShape},
		{"blocked_on options on a card", `"blocked_on": {"card": "P-010", "options": ["a"], "since": "2026-12-01"}`, RuleBlockedShape},
		{"blocked_on not an object", `"blocked_on": "the owner"`, RuleBlockedShape},
		{"decides a series not in ids", `"decides": "X-001"`, RuleDecidesSeries},
		{"decides not an ID", `"decides": 5`, RuleDecidesSeries},
		{"new card dropped without dropped_by", `"state": "dropped"`, RuleDroppedNoRecord},
		{"dropped_by a record with no file", `"state": "dropped", "dropped_by": "G-009"`, RuleDroppedNoRecord},
		{"dropped_by a series not in ids", `"state": "dropped", "dropped_by": "Q-001"`, RuleDroppedNoRecord},
		{"a new suffix card with commits", `"commits": ["abc"]`, RuleNewCardCommits},
		{"stage not a name", `"stage": 2`, RuleStageShape},
		{"stage empty", `"stage": ""`, RuleStageShape},
		{"touches not a list", `"touches": "docs/**"`, RuleTouchesShape},
		{"touches holds no text", `"touches": ["docs/**", 3]`, RuleTouchesShape},
		{"touches holds no glob", `"touches": ["../docs"]`, RuleTouchesShape},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			files := fieldsTree()
			name := "docs/cards/P-020-x.md"
			if test.rule == RuleNewCardCommits {
				name = "docs/cards/P-020a-x.md"
			}
			matter := "{" + test.members + "}"
			if !strings.Contains(test.members, `"commits"`) {
				matter = `{"commits": [], ` + test.members + "}"
			}
			files[name] = "---\n" + matter + "\n---\n# Card\n"
			found := fieldFindings(t, files)
			if len(found) != 1 || found[0].Rule != test.rule || !strings.Contains(found[0].Text, "P-020") {
				t.Fatalf("want one %s about P-020, got %+v", test.rule, found)
			}
		})
	}
}

func TestADependencyCycleIsOneFinding(t *testing.T) {
	files := fieldsTree()
	files["docs/cards/P-020-x.md"] = "---\n{\"commits\": [], \"depends_on\": [\"P-021\"]}\n---\n"
	files["docs/cards/P-021-y.md"] = "---\n{\"commits\": [], \"depends_on\": [\"P-022\", \"P-010\"]}\n---\n"
	files["docs/cards/P-022-z.md"] = "---\n{\"commits\": [], \"depends_on\": [\"P-020\"]}\n---\n"
	found := fieldFindings(t, files)
	if len(found) != 1 || found[0].Rule != RuleDependsCycle || !strings.HasSuffix(found[0].Text, "P-020, P-021, P-022") {
		t.Fatalf("%+v", found)
	}
}

// A record that only takes the number (a backup) is not the record dropped_by names.
func TestDroppedByNeedsTheRecordFileItself(t *testing.T) {
	files := fieldsTree()
	files["docs/decisions/G-009-drop.md.orig"] = "# backup"
	files["docs/cards/P-020-x.md"] = "---\n{\"commits\": [], \"state\": \"dropped\", \"dropped_by\": \"G-009\"}\n---\n"
	found := fieldFindings(t, files)
	if len(found) != 1 || found[0].Rule != RuleDroppedNoRecord {
		t.Fatalf("%+v", found)
	}
	delete(files, "docs/decisions/G-009-drop.md.orig") // beside the record, it is a duplicate-number
	files["docs/decisions/G-9-drop.md"] = "# the record, unpadded"
	if found := fieldFindings(t, files); len(found) != 0 {
		t.Fatalf("the record exists: %+v", found)
	}
}

// The suffix exception holds only for a card the card rules recognise: not where cards.id has no
// suffix, and not in a series that is not the cards'.
func TestASuffixIsADuplicateOutsideTheCardRules(t *testing.T) {
	noSuffix := strings.Replace(fieldsJSON, `"P-[0-9]{3}[a-z]?"`, `"P-[0-9]{3}"`, 1)
	files := fieldsTree()
	delete(files, "docs/cards/P-015-f.md") // it depends on P-010a, no card under this cards.id
	if found := findingsWith(t, noSuffix, files); len(found) != 1 || found[0].Rule != RuleDuplicateNumber || !strings.Contains(found[0].Text, "P-010a-split.md") {
		t.Fatalf("cards.id without a suffix: %+v", found)
	}
	files = fieldsTree()
	files["docs/decisions/G-001a-other.md"] = "# not a card"
	if found := fieldFindings(t, files); len(found) != 1 || found[0].Rule != RuleDuplicateNumber || !strings.Contains(found[0].Text, "G-001a-other.md") {
		t.Fatalf("a series not the cards': %+v", found)
	}
}
