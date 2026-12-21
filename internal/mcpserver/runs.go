package mcpserver

import (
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
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/zima-oss/jackstay/internal/durable"
	"github.com/zima-oss/jackstay/internal/procs"
	"github.com/zima-oss/jackstay/internal/strictjson"
	"github.com/zima-oss/jackstay/internal/supervise"
)

// The bounds of the run store (docs/guide/mcp.md, "Long operations").
const (
	// runsKept is how many runs of a project the store keeps; older ended ones are removed.
	runsKept = 50
	// runsMaxAge is how long an ended run is kept.
	runsMaxAge = 7 * 24 * time.Hour
	// publishWait bounds the wait for a launched run's shell to publish its process.
	publishWait = 5 * time.Second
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
	// stateLost is a run with no end recorded whose process is gone: what started it ended first.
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
	// PID and Start are the process whose life is the run's: the launcher's shell, or the server
	// for a run inside it. Start is procs.Process.StartMicros, 0 when unknown.
	PID   int   `json:"pid"`
	Start int64 `json:"start"`
}

// runEnd is how a run ended, written once by what ran it.
type runEnd struct {
	ExitStatus int    `json:"exit_status"`
	Ended      string `json:"ended"`
}

// runStore is one project's runs, in one folder of the machine.
type runStore struct {
	folder string
	now    func() time.Time
}

func (store runStore) recordPath(id string) string { return filepath.Join(store.folder, id+".json") }
func (store runStore) endPath(id string) string    { return filepath.Join(store.folder, id+".end.json") }
func (store runStore) logPath(id string) string    { return filepath.Join(store.folder, id+".log") }
func (store runStore) bodyPath(id string) string   { return filepath.Join(store.folder, id+".body") }
func (store runStore) pidPath(id string) string    { return filepath.Join(store.folder, id+".pid") }

// lockPath is the file whose lock serialises reservations across servers (durable.Lock).
func (store runStore) lockPath() string { return filepath.Join(store.folder, "runs") }

// remove deletes a run's files.
func (store runStore) remove(id string) {
	for _, path := range []string{store.recordPath(id), store.endPath(id), store.logPath(id), store.bodyPath(id), store.pidPath(id)} {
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
}

// view is record as it stands now, with at most lines of its output's end.
func (store runStore) view(record runRecord, lines int) runView {
	view := runView{ID: record.ID, Operation: record.Operation, Worktree: record.Worktree, Command: strings.Join(record.Command, " "),
		Started: record.Started, Log: store.logPath(record.ID)}
	end, ended := store.readEnd(record.ID)
	switch {
	case ended:
		view.State, view.Ended = stateEnded, end.Ended
		status := end.ExitStatus
		view.ExitStatus = &status
	case store.alive(record):
		view.State = stateRunning
	default:
		view.State = stateLost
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
	if _, ended := store.readEnd(record.ID); ended {
		return false
	}
	return store.alive(record)
}

// alive says whether a run with no end still runs: the process its record names (the server that
// reserved it, then its launcher), or the launcher as it published itself (<id>.pid), which
// covers a server gone between the launch and the record naming the launcher.
func (store runStore) alive(record runRecord) bool {
	if processAlive(record.PID, record.Start) {
		return true
	}
	pid, published := store.published(record.ID)
	return published && processAlive(pid, 0)
}

// published is the process a launched run's shell published, if it did.
func (store runStore) published(id string) (int, bool) {
	data, err := durable.ReadLimited(store.pidPath(id), 64)
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	return pid, err == nil && pid > 0
}

// awaitPublished waits, at most wait, for the shell launched as pid to publish itself; false when
// it ended or the wait ran out first.
func (store runStore) awaitPublished(id string, pid int, wait time.Duration) bool {
	limit := time.Now().Add(wait)
	for {
		if published, found := store.published(id); found && published == pid {
			return true
		}
		if !processAlive(pid, 0) || !time.Now().Before(limit) {
			return false
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// processAlive says whether the process of that id and start runs; a table that cannot be read
// counts it as running, so a run is never taken for lost on a guess.
func processAlive(pid int, start int64) bool {
	if pid <= 0 {
		return false
	}
	row, found, err := procs.Row(pid)
	if err != nil {
		return true
	}
	return found && !row.Zombie && (start == 0 || row.StartMicros == start)
}

// prune removes the runs past runsKept or runsMaxAge, oldest first; a running one stays.
func (store runStore) prune() {
	ids, err := store.ids()
	if err != nil {
		return
	}
	excess := len(ids) - runsKept
	cutoff := store.now().Add(-runsMaxAge).UTC().Format("20060102T150405")
	for _, id := range ids {
		if excess <= 0 && id >= cutoff {
			return
		}
		record, found, err := store.read(id)
		if err == nil && found && store.running(record) {
			continue
		}
		store.remove(id)
		excess--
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

// endScript publishes its own process id in its second word's file (the run's process, read when
// the server that started it has gone), runs the command after them, and records its exit status in
// its first word's file, so a run's end is kept without that server.
const endScript = `end=$1; pid=$2; shift 2; ` +
	`printf '%s\n' "$$" > "$pid.tmp" && mv -f "$pid.tmp" "$pid" || exit 125; ` +
	`"$@"; status=$?; ` +
	`printf '{"exit_status":%d,"ended":"%s"}\n' "$status" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" > "$end.tmp" && mv -f "$end.tmp" "$end"; ` +
	`exit "$status"`

// launch starts argv in dir as a session of its own, its output appended to the run's log and its
// end written by endScript. The server reaps it while it runs; it outlives the server.
func (store runStore) launch(id, script string, argv []string, dir string, env []string) (pid int, start int64, err error) {
	input, err := os.Open(os.DevNull)
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = input.Close() }()
	output, err := os.OpenFile(store.logPath(id), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600) // #nosec G304 -- the run's own log
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = output.Close() }()
	words := append([]string{"/bin/sh", "-c", script, "sh", store.endPath(id), store.pidPath(id)}, argv...)
	process, err := os.StartProcess("/bin/sh", words, &os.ProcAttr{Dir: dir, Env: env, // #nosec G204 -- jst's own words, checked per operation
		Files: []*os.File{input, output, output}, Sys: &syscall.SysProcAttr{Setsid: true}})
	if err != nil {
		return 0, 0, err
	}
	go func() { _, _ = process.Wait() }()
	if row, found, err := procs.Row(process.Pid); err == nil && found {
		start = row.StartMicros
	}
	return process.Pid, start, nil
}
