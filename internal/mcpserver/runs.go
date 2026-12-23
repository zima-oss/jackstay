package mcpserver

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/zima-oss/jackstay/internal/cardbinding"
	"github.com/zima-oss/jackstay/internal/durable"
	"github.com/zima-oss/jackstay/internal/flock"
	"github.com/zima-oss/jackstay/internal/strictjson"
	"github.com/zima-oss/jackstay/internal/supervise"
)

// The bounds of the run store (docs/guide/mcp-server.md, "Long operations").
const (
	// runsKept is how many runs of a project the store keeps; older ended ones are removed.
	runsKept = 50
	// runsMaxAge is how long an ended run is kept.
	runsMaxAge = 7 * 24 * time.Hour
	// runsRunning is how many runs one server may have running at once.
	runsRunning = 8
	// tailBytes is how much of a run's log is read for its lines.
	tailBytes = 64 << 10
	// recordBytes bounds a run's record and its end.
	recordBytes = 16 << 10
)

// The states of a run.
const (
	stateRunning = "running"
	stateEnded   = "ended"
	// stateLost is a run with no end recorded whose lock is no longer held for it: what ran it ended
	// without recording an end.
	stateLost = "lost"
)

// runIDPattern is a run's id: its start in UTC and six random hex digits.
var runIDPattern = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}-[0-9a-f]{6}$`)

// runRecord is a run as the store keeps it (`<id>.json`); its output is `<id>.log` and its end
// `<id>.end.json`.
type runRecord struct {
	ID        string `json:"id"`
	Operation string `json:"operation"`
	// Key says which runs exclude each other in one worktree (busy).
	Key      string   `json:"key"`
	Worktree string   `json:"worktree"`
	Command  []string `json:"command"`
	Started  string   `json:"started"`
	// PID is the process the run lives in (its holder, or the server for land.confirm), for a person
	// to look at; whether it runs is its lock's (holds).
	PID int `json:"pid"`
	// RequestKey is the key of the call that left the record, when it gave one, and Request the hash of
	// what that call asked (requestSum).
	RequestKey string `json:"request_key,omitempty"`
	Request    string `json:"request,omitempty"`
}

// answered says that the record is no run: it is the claim of a call with a request key whose
// operation answers in the call (its answer is `<id>.answer.json`, its lock `<id>.lock`).
func (record runRecord) answered() bool { return record.RequestKey != "" && record.Key == "" }

// runEnd is how a run ended, written once by what ran it.
type runEnd struct {
	ExitStatus int    `json:"exit_status"`
	Ended      string `json:"ended"`
}

// runStore is one project's runs, in one folder of the machine.
type runStore struct {
	folder string
	now    func() time.Time
	// held says whether a lock is held (nil: flock.IsHeld); a test's own stands for a run that
	// ends while it is asked.
	held func(path string) bool
}

func (store runStore) recordPath(id string) string { return filepath.Join(store.folder, id+".json") }
func (store runStore) endPath(id string) string    { return filepath.Join(store.folder, id+".end.json") }
func (store runStore) logPath(id string) string    { return filepath.Join(store.folder, id+".log") }
func (store runStore) bodyPath(id string) string   { return filepath.Join(store.folder, id+".body") }
func (store runStore) answerPath(id string) string {
	return filepath.Join(store.folder, id+".answer.json")
}
func (store runStore) claimPath(id string) string { return filepath.Join(store.folder, id+".lock") }

// lockOf is the lock held while record's run, or its call, is under way.
func (store runStore) lockOf(record runRecord) string {
	if record.answered() {
		return store.claimPath(record.ID)
	}
	return store.lockFile(record.Worktree, record.Key)
}

// remove deletes a run's files.
func (store runStore) remove(id string) {
	for _, path := range []string{store.recordPath(id), store.endPath(id), store.logPath(id), store.bodyPath(id),
		store.answerPath(id), store.claimPath(id)} {
		_ = os.Remove(path)
	}
}

func (store runStore) newID() (string, error) {
	random := make([]byte, 3)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	return store.now().UTC().Format("20060102T150405") + "-" + hex.EncodeToString(random), nil
}

func (store runStore) write(record runRecord) error {
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return err
	}
	return durable.WriteAtomic(store.recordPath(record.ID), append(data, '\n'), 0o600, recordBytes)
}

func (store runStore) writeEnd(id string, status int) error {
	data, err := json.Marshal(runEnd{ExitStatus: status, Ended: store.now().UTC().Format(time.RFC3339)})
	if err != nil {
		return err
	}
	return durable.WriteAtomic(store.endPath(id), append(data, '\n'), 0o600, recordBytes)
}

// read is the run of that id; found false when the store has none.
func (store runStore) read(id string) (runRecord, bool, error) {
	if !runIDPattern.MatchString(id) {
		return runRecord{}, false, nil
	}
	data, err := durable.ReadLimited(store.recordPath(id), recordBytes)
	if errors.Is(err, fs.ErrNotExist) {
		return runRecord{}, false, nil
	}
	if err != nil {
		return runRecord{}, false, err
	}
	var record runRecord
	if err := strictjson.UnmarshalOpen(data, &record); err != nil || record.ID != id {
		return runRecord{}, false, errors.New("the run's record cannot be read")
	}
	return record, true, nil
}

// ids are the store's runs, oldest first.
func (store runStore) ids() ([]string, error) {
	entries, err := os.ReadDir(store.folder)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var found []string
	for _, entry := range entries {
		id, isRecord := strings.CutSuffix(entry.Name(), ".json")
		if isRecord && runIDPattern.MatchString(id) {
			found = append(found, id)
		}
	}
	slices.Sort(found)
	return found, nil
}

// runView is a run as an operation answers it.
type runView struct {
	ID          string   `json:"id"`
	Operation   string   `json:"operation"`
	Worktree    string   `json:"worktree"`
	Command     string   `json:"command"`
	State       string   `json:"state"`
	Started     string   `json:"started"`
	Ended       string   `json:"ended,omitempty"`
	ExitStatus  *int     `json:"exit_status,omitempty"`
	Outcome     string   `json:"outcome,omitempty"`
	OutcomeLine string   `json:"outcome_line,omitempty"`
	Lines       []string `json:"lines,omitempty"`
	Log         string   `json:"log"`
	// Start is what a branch.start or batch.new run made, once it ended with exit status 0, or, at 3,
	// who holds the cards it was refused for.
	Start *startMade `json:"start,omitempty"`
	// BatchAdd is how a batch.add run ended, once it ended.
	BatchAdd *batchAdded `json:"batch_add,omitempty"`
	// BoundCards are the cards an ended land.run or batch.add said it took from the binding (boundBy).
	BoundCards []string `json:"bound_cards,omitzero"`
}

// batchAdded is how `jst batch add` ended: its outcome word and, when a first add stopped at a
// conflict, the checkout's unmerged files and what to run.
type batchAdded struct {
	Outcome  string          `json:"outcome"`
	Conflict *squashConflict `json:"conflict,omitempty"`
}

// addedBy reads how a batch add in worktree ended from its exit status and its lines: `nothing to
// add` from its own line, `conflict` from the line of a squash stopped at a conflict, with the
// files still unmerged in the checkout.
func addedBy(worktree string, status int, lines []string) *batchAdded {
	added := &batchAdded{Outcome: outcomeOf(opBatchAdd, &status, "")}
	for _, line := range lines {
		line = strings.TrimSpace(line)
		switch {
		case status == 0 && strings.HasSuffix(line, ": nothing to add"):
			added.Outcome = "nothing to add"
		case status == 1 && strings.HasPrefix(line, "jst batch add: the squash of ") && strings.Contains(line, " stopped at a conflict in: "):
			added.Outcome = "conflict"
			added.Conflict = &squashConflict{Files: unmergedFiles(worktree), Next: squashNext}
		}
	}
	return added
}

// startMade is what `jst start` made, read from its output: the branch, its worktree's absolute
// path, the cards it is bound to and those another branch holds too (empty: none). A start refused for
// a held card made no branch and no worktree.
type startMade struct {
	Branch   string                `json:"branch,omitempty"`
	Worktree string                `json:"worktree,omitempty"`
	Cards    []string              `json:"cards"`
	Held     []cardbinding.Holding `json:"held"`
}

// madeBy reads startMade from `jst start`'s lines: `branch NAME on BASE (…)`, `branch NAME is work
// for A, B (…)`, `worktree PATH` and, tab-separated, `card held`, card, branch and worktree. A start
// that refused a held card prints only the last.
func madeBy(lines []string) *startMade {
	made := &startMade{Cards: []string{}, Held: []cardbinding.Holding{}}
	for _, line := range lines {
		line = strings.TrimRight(line, "\r\n")
		if path, found := strings.CutPrefix(line, "worktree "); found {
			made.Worktree = path
		}
		if held, found := strings.CutPrefix(line, "card held\t"); found {
			if parts := strings.SplitN(held, "\t", 3); len(parts) == 3 {
				made.Held = append(made.Held, cardbinding.Holding{Card: parts[0], Branch: parts[1], Worktree: parts[2]})
			}
		}
		rest, found := strings.CutPrefix(line, "branch ")
		if !found {
			continue
		}
		if name, cardsText, work := strings.Cut(rest, " is work for "); work {
			cardsText, _, _ = strings.Cut(cardsText, " (")
			made.Branch, made.Cards = name, strings.Split(cardsText, ", ")
		} else if name, _, on := strings.Cut(rest, " on "); on && made.Branch == "" {
			made.Branch = name
		}
	}
	return made
}

// boundLine is the line `jst land` and `jst batch add` say the bound cards they took with.
var boundLine = regexp.MustCompile(`^bound cards: (.+) \(policy at [0-9a-f]+\)$`)

// boundBy are the cards the last `bound cards:` line of lines names: empty when it says none, nil
// when there is no such line. The last, since a landing's plan has one too, and its closing line is of
// the description the change request has.
func boundBy(lines []string) []string {
	for _, line := range slices.Backward(lines) {
		if said := boundLine.FindStringSubmatch(strings.TrimRight(line, "\r\n")); said != nil {
			if said[1] == "none" {
				return []string{}
			}
			return strings.Split(said[1], ", ")
		}
	}
	return nil
}

// view is record as it stands now, with at most lines of its output's end.
func (store runStore) view(record runRecord, lines int) runView {
	view := runView{ID: record.ID, Operation: record.Operation, Worktree: record.Worktree, Command: strings.Join(record.Command, " "),
		Started: record.Started, Log: store.logPath(record.ID)}
	end, ended := store.readEnd(record.ID)
	switch {
	case ended:
	case store.holds(record):
		view.State = stateRunning
	default:
		// The run may have recorded its end and let its lock go since the first read: lost only
		// when there is still no end once the lock is seen free.
		end, ended = store.readEnd(record.ID)
		view.State = stateLost
	}
	if ended {
		view.State, view.Ended = stateEnded, end.Ended
		status := end.ExitStatus
		view.ExitStatus = &status
	}
	tail := logTail(store.logPath(record.ID))
	switch view.State {
	case stateEnded:
		// While it runs, a step's own line (a dep of a gate) is not the run's outcome.
		view.OutcomeLine = outcomeLine(record.Operation, tail)
		view.Outcome = outcomeOf(record.Operation, view.ExitStatus, view.OutcomeLine)
	case stateLost:
		// Its last line is a diagnostic, never its outcome: a gate stopped after a passing node
		// has said passed once already.
		view.OutcomeLine, view.Outcome = outcomeLine(record.Operation, tail), stateLost
	}
	if view.ExitStatus != nil {
		switch status := *view.ExitStatus; {
		case status == 0 && (record.Operation == opBranchStart || record.Operation == opBatchNew),
			status == 3 && record.Operation == opBranchStart: // refused for a held card
			view.Start = madeBy(tail)
		case record.Operation == opLandRun, record.Operation == opBatchAdd:
			view.BoundCards = boundBy(tail)
		}
	}
	if record.Operation == opBatchAdd && view.ExitStatus != nil {
		view.BatchAdd = addedBy(record.Worktree, *view.ExitStatus, tail)
		view.Outcome = view.BatchAdd.Outcome
	}
	lines = max(lines, 0)
	if len(tail) > lines {
		tail = tail[len(tail)-lines:]
	}
	view.Lines = tail
	return view
}

func (store runStore) readEnd(id string) (runEnd, bool) {
	data, err := durable.ReadLimited(store.endPath(id), recordBytes)
	if err != nil {
		return runEnd{}, false
	}
	var end runEnd
	if strictjson.UnmarshalOpen(data, &end) != nil {
		return runEnd{}, false
	}
	return end, true
}

// running says whether record's run still runs.
func (store runStore) running(record runRecord) bool {
	return store.view(record, 0).State == stateRunning
}

// holds says whether the run still runs: its kind's lock in its worktree is held, and the lock
// file names this run (its holder wrote the id when it took the lock). Once the lock is free, or
// another run holds it, a run with no end is lost. The kernel frees the lock however its last
// holder ends, so nothing about processes is guessed at.
func (store runStore) holds(record runRecord) bool {
	path := store.lockOf(record)
	data, err := durable.ReadLimited(path, 64)
	held := store.held
	if held == nil {
		held = flock.IsHeld
	}
	return err == nil && strings.TrimSpace(string(data)) == record.ID && held(path)
}

// prune removes the records older than the newest runsKept or than runsMaxAge. A running one stays, and
// takes no newer one's place.
func (store runStore) prune() {
	ids, err := store.ids()
	if err != nil {
		return
	}
	excess := len(ids) - runsKept // the first of ids, past the newest runsKept
	cutoff := store.now().Add(-runsMaxAge).UTC().Format("20060102T150405")
	for index, id := range ids {
		if index >= excess && id >= cutoff {
			return
		}
		record, found, err := store.read(id)
		if err == nil && found && store.running(record) {
			continue
		}
		store.remove(id)
	}
}

// logTail is the last lines of a log, cleaned of escape sequences, from at most its last tailBytes.
func logTail(path string) []string {
	file, err := os.Open(path) // #nosec G304 -- a log of the run store
	if err != nil {
		return nil
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return nil
	}
	offset := max(info.Size()-tailBytes, 0)
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(file, tailBytes))
	if err != nil {
		return nil
	}
	text := string(data)
	if offset > 0 {
		// The first line read is a piece of a longer one.
		if _, rest, cut := strings.Cut(text, "\n"); cut {
			text = rest
		}
	}
	var lines []string
	for line := range strings.Lines(text) {
		if cleaned := supervise.Clean(line); strings.TrimSpace(cleaned) != "" {
			lines = append(lines, cleaned)
		}
	}
	return lines
}

// launch starts holder (`jst mcp hold`, which runs argv) in dir as a session of its own, its output
// appended to the run's log, and reads its report ("held" or "busy") for at most wait. The server
// reaps it while it runs; it outlives the server.
func (store runStore) launch(id string, holder, argv []string, lock, dir string, env []string, wait time.Duration) (pid int, report string, err error) {
	input, err := os.Open(os.DevNull)
	if err != nil {
		return 0, "", err
	}
	defer func() { _ = input.Close() }()
	output, err := os.OpenFile(store.logPath(id), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600) // #nosec G304 -- the run's own log
	if err != nil {
		return 0, "", err
	}
	defer func() { _ = output.Close() }()
	reader, writer, err := os.Pipe()
	if err != nil {
		return 0, "", err
	}
	defer func() { _ = reader.Close() }()
	words := append(append(slices.Clone(holder), "--lock", lock, "--id", id, "--end", store.endPath(id), "--"), argv...)
	process, err := os.StartProcess(words[0], words, &os.ProcAttr{Dir: dir, Env: env, // #nosec G204 -- jst's own words, checked per operation
		Files: []*os.File{input, output, output, writer}, Sys: &syscall.SysProcAttr{Setsid: true}})
	_ = writer.Close()
	if err != nil {
		return 0, "", err
	}
	go func() { _, _ = process.Wait() }()
	_ = reader.SetReadDeadline(time.Now().Add(wait))
	line, _ := bufio.NewReader(reader).ReadString('\n')
	return process.Pid, strings.TrimSpace(line), nil
}
