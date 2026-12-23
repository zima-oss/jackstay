package mcpserver

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	_ "github.com/zima-oss/jackstay/internal/branch" // the commands whose help is read, below
	"github.com/zima-oss/jackstay/internal/cli"
	_ "github.com/zima-oss/jackstay/internal/doctor"
	_ "github.com/zima-oss/jackstay/internal/receipts"
	_ "github.com/zima-oss/jackstay/internal/records"
	"github.com/zima-oss/jackstay/internal/review"
	_ "github.com/zima-oss/jackstay/internal/stage"
	_ "github.com/zima-oss/jackstay/internal/status"
	_ "github.com/zima-oss/jackstay/internal/testing"
)

// helpOf is the command whose help names an operation's exit statuses.
var helpOf = map[string]string{
	opStatusRepository: "status", opStatusDoctor: "doctor", opTestList: "test list", opTestLast: "test last",
	opChecksStatus: "checks", opChecksWait: "checks", opReviewRun: "review", opReviewCheck: "review check",
	opBranchStart: "start", opCardsFromReview: "cards new", opCardsHeld: "cards held",
	opCardsAssign: "cards assign", opCardsUnassign: "cards unassign", opCardsShow: "cards show", opCardsNext: "cards next",
	opStageShow: "stage show",
	opBatchNew:  "batch new", opBatchAdd: "batch add", opBatchShow: "batch show",
	opBatchBlame: "batch blame",
	opLandStatus: "checks", // "exit as for jst checks status"
	opLandPlan:   "land", opLandRun: "land", opLandConfirm: "land",
}

// notCompared are the operations with no words to compare: a project's test ends with its own
// status, and the runs' two run no command.
var notCompared = []string{opTestRun, opRunsStatus, opRunsList}

// exitCode is an exit status at the start of a clause of an `exit:` paragraph.
var exitCode = regexp.MustCompile(`(?:^|; )(\d+) `)

// exitCodes are the statuses the `exit:` paragraph of a help names, sorted.
func exitCodes(usage string) []int {
	_, paragraph, found := strings.Cut(usage, "\nexit: ")
	if !found {
		return nil
	}
	paragraph, _, _ = strings.Cut(paragraph, "\n\n")
	var codes []int
	for _, match := range exitCode.FindAllStringSubmatch(strings.Join(strings.Fields(paragraph), " "), -1) {
		code, _ := strconv.Atoi(match[1])
		codes = append(codes, code)
	}
	slices.Sort(codes)
	return slices.Compact(codes)
}

// exitDifferences are the statuses that a table has and its command's paragraph lacks, and those a
// paragraph has and no table of the operations that share it.
func exitDifferences(words map[string]map[int]string, paragraphs map[string][]int) []string {
	var differences []string
	covered := map[string][]int{}
	for operation, table := range words {
		command := helpOf[operation]
		for code := range table {
			covered[command] = append(covered[command], code)
			if !slices.Contains(paragraphs[command], code) {
				differences = append(differences, fmt.Sprintf("%s has a word for exit %d, which jst %s --help does not name", operation, code, command))
			}
		}
	}
	for command, codes := range paragraphs {
		for _, code := range codes {
			if !slices.Contains(covered[command], code) {
				differences = append(differences, fmt.Sprintf("jst %s --help names exit %d, which no operation of it has a word for", command, code))
			}
		}
	}
	slices.Sort(differences)
	return differences
}

// helpCodes are the exit statuses each command of helpOf names in its help.
func helpCodes(t *testing.T) map[string][]int {
	t.Helper()
	paragraphs := map[string][]int{}
	for _, name := range helpOf {
		entry, _, found := cli.Find(strings.Fields(name))
		if !found || entry.Name != name {
			t.Fatalf("no command %q", name)
		}
		if paragraphs[name] = exitCodes(entry.Usage); len(paragraphs[name]) == 0 {
			t.Fatalf("jst %s --help names no exit status", name)
		}
	}
	return paragraphs
}

// The words and the help name the same exit statuses, each operation's in its command's paragraph.
func TestTheWordsAndTheHelpNameTheSameExits(t *testing.T) {
	for _, each := range operations {
		if _, compared := helpOf[each.name]; compared == slices.Contains(notCompared, each.name) || compared != (outcomeWords[each.name] != nil) {
			t.Errorf("%s: give it words and the command whose help names its exits, or say why it has none", each.name)
		}
	}
	for _, difference := range exitDifferences(outcomeWords, helpCodes(t)) {
		t.Error(difference)
	}
}

// The comparison sees a status added on one side only.
func TestAnExitAddedOnOneSideOnlyIsADifference(t *testing.T) {
	paragraphs := helpCodes(t)
	for operation, command := range helpOf {
		words := maps.Clone(outcomeWords)
		words[operation] = maps.Clone(words[operation])
		words[operation][9] = "new"
		want := fmt.Sprintf("%s has a word for exit 9, which jst %s --help does not name", operation, command)
		if got := exitDifferences(words, paragraphs); !slices.Equal(got, []string{want}) {
			t.Errorf("a word for exit 9 of %s: %q", operation, got)
		}
		entry, _, _ := cli.Find(strings.Fields(command))
		_, exits, _ := strings.Cut(entry.Usage, "\nexit: ")
		added := maps.Clone(paragraphs)
		added[command] = exitCodes("usage: jst\n\nexit: 9 a new end; " + exits)
		want = fmt.Sprintf("jst %s --help names exit 9, which no operation of it has a word for", command)
		if got := exitDifferences(outcomeWords, added); !slices.Equal(got, []string{want}) {
			t.Errorf("exit 9 in the help of jst %s: %q", command, got)
		}
	}
	text := "usage: jst x\n\nexit: 0 fine (merged; with --y, 7 of them); 1 refused, 8 times\nor more; 2 the\nrequest;\n5 other.\n\nexample: jst x; 6 more\n"
	if got := exitCodes(text); !slices.Equal(got, []int{0, 1, 2, 5}) {
		t.Errorf("the statuses of a paragraph: %v", got)
	}
}

// Each operation's word for each exit status, as an agent harness reads them.
func TestEachOperationsWords(t *testing.T) {
	checks := []string{"green", "not green", "invalid", "pending", "moved", "unexpected", "exit 6"}
	want := map[string][]string{ // by exit status
		opStatusRepository: {"complete", "partial", "invalid", "exit 3"},
		opStatusDoctor:     {"healthy", "problems", "invalid", "exit 3"},
		opTestList:         {"listed", "exit 1", "invalid", "exit 3"},
		opTestLast:         {"shown", "no run", "invalid", "exit 3"},
		opTestRun:          {"exit 0", "exit 1", "exit 2", "exit 3"}, // read from its last line
		opChecksStatus:     checks,
		opChecksWait:       checks,
		opReviewRun: {"clear", "blocks", "refused", "redesign due", "the owner decides", "no usable answer",
			"the environment refuses", "exit 7"},
		opReviewCheck:     {"clear", "not clear", "invalid", "exit 3"},
		opBranchStart:     {"started", "failed", "refused", "held", "busy", "exit 5"},
		opCardsFromReview: {"written", "exit 1", "refused", "exit 3"},
		opCardsHeld:       {"listed", "exit 1", "invalid", "exit 3"},
		opCardsAssign:     {"bound", "failed", "invalid", "held", "busy", "unexpected", "exit 6"},
		opCardsUnassign:   {"unbound", "failed", "invalid", "exit 3", "busy", "unexpected", "exit 6"},
		opCardsShow:       {"shown", "exit 1", "invalid", "exit 3", "exit 4", "unexpected", "exit 6"},
		opCardsNext:       {"shown", "cycle", "invalid", "exit 3", "exit 4", "unexpected", "exit 6"},
		opStageShow:       {"shown", "cycle", "invalid", "exit 3", "exit 4", "unexpected", "exit 6"},
		opBatchNew:        {"started", "failed", "refused", "exit 3", "busy"},
		opBatchAdd:        {"added", "not added", "refused", "exit 3", "exit 4", "unexpected"},
		opBatchShow:       {"shown", "failed", "refused", "exit 3", "exit 4", "unexpected"},
		opBatchBlame:      {"named", "failed", "refused", "none", "exit 4", "unexpected"},
		opLandRun:         {"exit 0", "exit 1", "exit 2", "exit 3", "exit 4", "exit 5", "exit 6"}, // read from its last line
		opLandConfirm:     {"exit 0", "exit 1", "exit 2", "exit 3", "exit 4", "exit 5", "exit 6"},
	}
	for operation, words := range want {
		for status, word := range words {
			if got := outcomeOf(operation, &status, ""); got != word {
				t.Errorf("%s exit %d: %q, want %q", operation, status, got, word)
			}
		}
	}
	for status := range 8 {
		if got, said := outcomeOf(opReviewRun, &status, ""), review.OutcomeWord(status); got != said {
			t.Errorf("review.run exit %d: %q, and jst review says %q", status, got, said)
		}
	}
	failed := 7
	if got := outcomeOf(opTestRun, &failed, "jst test: outcome=failed scope=x"); got != "failed" {
		t.Errorf("a project's test that exits 7: %q", got)
	}
}

// The exits that had no word: a landing's plan and status, and git's unexpected answer to a new batch.
func TestTheExitsThatHadNoWord(t *testing.T) {
	want := map[string][]string{ // by exit status
		opLandPlan:   {"planned", "refused", "invalid", "pending", "moved", "unexpected", "ready for a person", "exit 7"},
		opLandStatus: {"reported", "not green", "invalid", "pending", "moved", "unexpected", "exit 6"},
		opBatchNew:   {"started", "failed", "refused", "exit 3", "busy", "unexpected"},
	}
	for operation, words := range want {
		for status, word := range words {
			if got := outcomeOf(operation, &status, "jst land: planned"); got != word {
				t.Errorf("%s exit %d: %q, want %q", operation, status, got, word)
			}
		}
	}
}

// land.run and land.confirm are read from the landing's last line, whose words are those of their
// tables.
func TestALandingsLastLineSaysItsWord(t *testing.T) {
	for _, operation := range []string{opLandRun, opLandConfirm} {
		for status, word := range outcomeWords[operation] {
			if got := outcomeOf(operation, &status, "jst land: "+word); got != word {
				t.Errorf("%s exit %d: %q, want %q", operation, status, got, word)
			}
		}
	}
}
