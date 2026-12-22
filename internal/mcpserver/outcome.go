package mcpserver

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/zima-oss/jackstay/internal/land"
	"github.com/zima-oss/jackstay/internal/review"
)

// outcomePrefix is the start of the line a long operation's command ends with ("" for the last
// line that is not jst bg's).
var outcomePrefix = map[string]string{
	opTestRun: "jst test: ", opLandRun: "jst land: ", opLandConfirm: "jst land: ",
}

// outcomeLine is the line of tail that says how the run ended: the last with the operation's
// prefix, else the last that is not jst bg's own.
func outcomeLine(operation string, tail []string) string {
	prefix := outcomePrefix[operation]
	for index := len(tail) - 1; index >= 0; index-- {
		line := tail[index]
		if prefix != "" && strings.HasPrefix(line, prefix) {
			return line
		}
		if prefix == "" && !strings.HasPrefix(line, "jst bg: ") {
			return line
		}
	}
	return ""
}

var testOutcome = regexp.MustCompile(`\boutcome=(\S+)`)

// successWords are the outcomes that say a command succeeded.
var successWords = map[string]bool{"passed": true, "reused": true, "left-to-ci": true, "exited-0": true, "landed": true, "planned": true}

// outcomeWords is, per operation that runs a command, the word for every exit status that command can
// end with: the one source of the words. The statuses are the command's own, read from its code (its
// exit constants or error constructors), and its help's `exit:` paragraph names the same ones (a test
// compares them). test.run has no row: it ends with a failed step's own status. A status without a
// word is not the command's (what ran it was stopped, say): `exit N`.
var outcomeWords = map[string]map[int]string{
	opStatusRepository: {0: "complete", 1: "partial", 2: "invalid"},
	opStatusDoctor:     {0: "healthy", 1: "problems", 2: "invalid"},
	opTestList:         {0: "listed", 2: "invalid"},
	opTestLast:         {0: "shown", 1: "no run", 2: "invalid"},
	opChecksStatus:     {0: "green", 1: "not green", 2: "invalid", 3: "pending", 4: "moved", 5: "unexpected"},
	opChecksWait:       {0: "green", 1: "not green", 2: "invalid", 3: "pending", 4: "moved", 5: "unexpected"},
	opReviewRun: {review.ExitClear: "clear", review.ExitBlocks: "blocks", review.ExitUsage: "refused",
		review.ExitRedesign: "redesign due", review.ExitOwner: "the owner decides", review.ExitReviewer: "no usable answer",
		review.ExitEnvironment: "the environment refuses"},
	opReviewCheck:     {0: "clear", 1: "not clear", 2: "invalid"},
	opBranchStart:     {0: "started", 1: "failed", 2: "refused", 3: "held", 4: "busy"},
	opCardsFromReview: {0: "written", 2: "refused"},
	opCardsHeld:       {0: "listed", 2: "invalid"},
	opCardsBind:       {0: "bound", 1: "failed", 2: "invalid", 3: "held", 4: "busy", 5: "unexpected"},
	opCardsUnbind:     {0: "unbound", 1: "failed", 2: "invalid", 4: "busy", 5: "unexpected"},
	opCardsShow:       {0: "shown", 2: "invalid", 5: "unexpected"},
	opCardsNext:       {0: "shown", 1: "cycle", 2: "invalid", 5: "unexpected"},
	opStageShow:       {0: "shown", 1: "cycle", 2: "invalid", 5: "unexpected"},
	opBatchNew:        {0: "started", 1: "failed", 2: "refused", 4: "busy", 5: "unexpected"},
	// addedBy tells batch.add's `nothing to add` and `conflict` apart.
	opBatchAdd:  {0: "added", 1: "not added", 2: "refused", 5: "unexpected"},
	opBatchShow: {0: "shown", 1: "failed", 2: "refused", 5: "unexpected"},
	// 3 is an answer (no member touches the check's sets), 1 none.
	opBatchBlame: {0: "named", 1: "failed", 2: "refused", 3: "none", 5: "unexpected"},
	// land.status ends as checks.status does, but 0 is no word on the checks: no change request may
	// be open.
	opLandStatus: {0: "reported", 1: "not green", 2: "invalid", 3: "pending", 4: "moved", 5: "unexpected"},
	opLandPlan:   planWords(),
	// These two are read from the line the landing ends with, which says these words.
	opLandRun:     land.StateWords(),
	opLandConfirm: land.StateWords(),
}

// planWords are the landing's words, with a plan that stopped there planned, not landed.
func planWords() map[int]string {
	words := land.StateWords()
	words[0] = "planned"
	return words
}

// outcomeOf is the one word (or few) for how an operation's command ended: from its last line
// where the CLI names it there, else from its exit status.
func outcomeOf(operation string, status *int, line string) string {
	said := ""
	switch operation {
	case opTestRun:
		if found := testOutcome.FindStringSubmatch(line); found != nil {
			said = found[1]
		}
	case opLandRun, opLandConfirm:
		said, _ = strings.CutPrefix(line, "jst land: ")
	}
	succeeded := status != nil && *status == 0
	switch {
	case said != "" && (succeeded || !successWords[said]):
		// A word of success counts only with the exit status 0 recorded beside it.
		return said
	case status == nil:
		return ""
	}
	if _, byLine := outcomePrefix[operation]; !byLine {
		if word, found := outcomeWords[operation][*status]; found {
			return word
		}
	}
	return "exit " + strconv.Itoa(*status)
}
