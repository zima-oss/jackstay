package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/zima-oss/jackstay/internal/durable"
	"github.com/zima-oss/jackstay/internal/flock"
)

// A request key makes a call safe to repeat when its answer was lost (docs/design/implementation.md,
// section 5.5). The first call with a key leaves a record in the run store before anything is changed:
// the run's own, or, for an operation that answers in the call, one with no Key, whose answer is kept
// beside it. A repeat reads that record and runs nothing. A call refused before anything ran leaves no
// record, so its key is still free.

const requestKeyName = "request_key"

// requestKeyPattern is a request key: a UUID, say.
var requestKeyPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)

const (
	// requestWait bounds the wait for the project's lock of keyed calls, held while one starts.
	requestWait = 10 * time.Second
	// answerBytes bounds an answer kept for a repeat: a structured result, its text and their JSON.
	answerBytes = 2 << 20
)

// Every operation that is not read-only takes a request key.
func init() {
	for _, each := range operations {
		if !each.readOnly {
			each.properties[requestKeyName] = patternField("a new name of your own for this one call (a UUID, say; no secret): when its answer was lost, "+
				"the same call with the same key runs nothing again and gives the first one's run or answer", requestKeyPattern)
		}
	}
}

// request is one call that gave a request key, on its way to a claim.
type request struct {
	// key is the call's, and sum the hash of what it asks (requestSum).
	key, sum string
	// place is the checkout as the call found it, before it waited for its turn, and store its
	// project's: what the call does is judged and recorded there, whatever jackstay.json says since.
	place checkout
	store runStore
	// starting is the project's lock of keyed calls, given back once the call is claimed or answered.
	starting *flock.File
	// id is the record of a call that answers in the call, once it is claimed ("": none, or a run's),
	// and held that record's lock, kept until its answer is.
	id   string
	held *flock.File
}

// keptAnswer is the first answer of an operation that answers in the call.
type keptAnswer struct {
	Result json.RawMessage `json:"result,omitempty"`
	Text   string          `json:"text,omitempty"`
	Error  *opError        `json:"error,omitempty"`
}

// once runs operation unless a call with its request key did already, and answers as that one did.
// Calls with a key start one at a time in a project, so two with one key never both find none.
func (server *Server) once(operation operation, input arguments, raw json.RawMessage) (any, string, *opError) {
	place, problem := server.anyPlace(input)
	if problem != nil {
		return nil, "", problem
	}
	store, problem := server.store(place)
	if problem != nil {
		return nil, "", problem
	}
	ctx, cancel := context.WithTimeoutCause(context.Background(), requestWait, flock.ErrBusy)
	defer cancel()
	starting, err := flock.WaitFile(ctx, store.lockFile("", "requests"))
	if errors.Is(err, flock.ErrBusy) {
		return nil, "", refuse(codeBusy, "other calls with a %s are being started in this project; nothing ran", requestKeyName)
	}
	if err != nil {
		return nil, "", refuse(codeFailed, "the lock of keyed calls cannot be taken: %v", err)
	}
	defer starting.Release()
	store.prune() // a key is remembered as long as its record is kept
	asked := &request{key: input.RequestKey, sum: requestSum(operation.name, place.dir, raw), place: place, store: store, starting: starting}
	first, found, err := store.askedWith(asked.key)
	switch {
	case err != nil:
		return nil, "", refuse(codeFailed, "whether this %s was used cannot be told, so nothing ran: %v", requestKeyName, err)
	case found && first.Request != asked.sum:
		return nil, "", refuse(codeRequestKeyReused, "this %s was used for another call (%s, %s): give each call you mean a key of its own",
			requestKeyName, first.Operation, first.Started)
	case found:
		return store.again(first)
	}
	input.request = asked
	result, text, problem := operation.handle(server, input) // a run is recorded and started under the lock
	asked.keep(result, text, problem)
	return result, text, problem
}

// requestSum is what a repeat must ask again: the operation, the checkout and the arguments as given,
// less the key, however their JSON was written.
func requestSum(operation, dir string, raw json.RawMessage) string {
	var given map[string]any
	_ = json.Unmarshal(raw, &given) // readArguments took it
	delete(given, requestKeyName)
	delete(given, "repo") // dir is what it names
	canonical, _ := json.Marshal(given)
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	sum := sha256.Sum256([]byte(operation + "\n" + dir + "\n" + string(canonical)))
	return hex.EncodeToString(sum[:])
}

// askedWith is the newest record a call with key left. A record that cannot be read is an error: it may
// be that call's.
func (store runStore) askedWith(key string) (runRecord, bool, error) {
	ids, err := store.ids()
	if err != nil {
		return runRecord{}, false, err
	}
	for index := len(ids) - 1; index >= 0; index-- {
		record, found, err := store.read(ids[index])
		if err != nil {
			return runRecord{}, false, errors.New(store.recordPath(ids[index]) + ": " + err.Error())
		}
		if found && record.RequestKey == key {
			return record, true, nil
		}
	}
	return runRecord{}, false, nil
}

// again is what the call that left record answers now: its run as it stands, or its first answer.
func (store runStore) again(record runRecord) (any, string, *opError) {
	if !record.answered() {
		view := store.view(record, 0)
		text := "run " + view.ID + ": " + view.State + ": " + view.Command + "\nstarted by the first call with this " + requestKeyName + "; nothing was started now"
		if view.State == stateLost {
			text += ". No end was recorded: what it did is unknown"
		}
		return map[string]any{"run": view}, text, nil
	}
	kept, found := store.readAnswer(record.ID)
	if !found {
		if store.holds(record) {
			return nil, "", refuse(codeRequestInProgress, "the first call with this %s is still running (%s); nothing was started now", requestKeyName, strings.Join(record.Command, " "))
		}
		// The first call may have kept its answer and let its lock go since the first look.
		kept, found = store.readAnswer(record.ID)
	}
	if !found {
		return nil, "", refuse(codeOutcomeUnknown, "the first call with this %s began `%s` at %s and its answer was never recorded: it may have run whole, in part or not at all; "+
			"nothing was started now. See what is there before you call with a new key", requestKeyName, strings.Join(record.Command, " "), record.Started)
	}
	return kept.Result, kept.Text, kept.Error
}

// claim records that the command words is about to run for the call, before it does: from here on a
// repeat of the call runs nothing. The record's lock is held until the answer is kept, so that a
// record with neither is a call whose server is gone.
func (asked *request) claim(place checkout, operation string, words []string) *opError {
	id, err := asked.store.newID()
	if err != nil {
		return refuse(codeFailed, "the call's id cannot be made: %v", err)
	}
	record := runRecord{ID: id, Operation: operation, Worktree: place.top, Command: append([]string{"jst"}, words...),
		Started: asked.store.now().UTC().Format(time.RFC3339), PID: os.Getpid(), RequestKey: asked.key, Request: asked.sum}
	held, err := takeLock(asked.store.lockOf(record))
	if err == nil {
		err = nameHolder(held, id)
	}
	if err == nil {
		err = asked.store.write(record)
	}
	if err != nil {
		held.Release()
		asked.store.remove(id)
		return refuse(codeFailed, "the call cannot be recorded, so nothing ran: %v", err)
	}
	asked.id, asked.held = id, held
	asked.starting.Release() // the rest may take long, and a repeat finds the claim
	return nil
}

// keep records the answer of a claimed call, whatever it is. An answer that cannot be recorded leaves
// the claim alone: a repeat is then told that the outcome is unknown.
func (asked *request) keep(result any, text string, problem *opError) {
	if asked.id == "" {
		return // a run, or refused before anything ran
	}
	defer asked.held.Release()
	kept := keptAnswer{Text: text, Error: problem}
	var err error
	if problem == nil {
		if kept.Result, err = json.Marshal(result); err != nil {
			return
		}
	}
	if data, err := json.Marshal(kept); err == nil {
		_ = durable.WriteAtomic(asked.store.answerPath(asked.id), data, 0o600, answerBytes)
	}
}

func (store runStore) readAnswer(id string) (keptAnswer, bool) {
	data, err := durable.ReadLimited(store.answerPath(id), answerBytes)
	var kept keptAnswer
	if err != nil || json.Unmarshal(data, &kept) != nil {
		return keptAnswer{}, false
	}
	return kept, true
}
