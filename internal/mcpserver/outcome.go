package mcpserver

import (
	"regexp"
	"strconv"
	"strings"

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

// The words for the exit statuses of the commands whose last line names no state.
var (
	checksWords = map[int]string{0: "green", 1: "not green", 2: "invalid", 3: "pending", 4: "moved", 5: "unexpected"}
	statusWords = map[int]string{0: "complete", 1: "partial", 2: "invalid"}
	doctorWords = map[int]string{0: "healthy", 1: "problems", 2: "invalid"}
	listWords   = map[int]string{0: "listed", 2: "invalid"}
	lastWords   = map[int]string{0: "shown", 1: "no run", 2: "invalid"}
	checkWords  = map[int]string{0: "clear", 1: "not clear", 2: "invalid"}
	branchWords = map[int]string{0: "started", 1: "failed", 2: "refused"}
	cardWords   = map[int]string{0: "written", 2: "refused"}
	showWords   = map[int]string{0: "shown", 1: "failed", 2: "refused", 5: "unexpected"}
	// addWords are batch.add's; its handler tells `nothing to add` and `conflict` apart.
	addWords = map[int]string{0: "added", 1: "not added", 2: "refused", 5: "unexpected"}
)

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
	words := map[string]map[int]string{opChecksWait: checksWords, opChecksStatus: checksWords, opStatusRepository: statusWords,
		opStatusDoctor: doctorWords, opTestList: listWords, opTestLast: lastWords, opReviewCheck: checkWords,
		opBranchStart: branchWords, opCardsFromReview: cardWords, opCardsHeld: listWords, opBatchNew: branchWords,
		opBatchAdd: addWords, opBatchShow: showWords}[operation]
	if operation == opReviewRun {
		return review.OutcomeWord(*status)
	}
	if word, found := words[*status]; found {
		return word
	}
	return "exit " + strconv.Itoa(*status)
}
