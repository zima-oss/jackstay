package mcpserver

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestEveryOperationThatIsNotReadOnlyTakesARequestKey(t *testing.T) {
	for _, tool := range definitions() {
		properties := tool["inputSchema"].(map[string]any)["properties"].(map[string]any)
		schema, takes := properties[requestKeyName].(map[string]any)
		if readOnly := tool["annotations"].(map[string]any)["readOnlyHint"].(bool); takes == readOnly {
			t.Errorf("%s: read-only %v, takes a request key %v", tool["name"], readOnly, takes)
		}
		if takes && schema["pattern"] != requestKeyPattern.String() {
			t.Errorf("%s: the key's schema %v", tool["name"], schema)
		}
	}
	run, _ := operationNamed(opTestRun)
	for key, taken := range map[string]bool{"6f1c0f0e-3b0e-4a53-9d0a-0d9b1c5f7a11": true, "a": true, strings.Repeat("k", 128): true,
		"": false, "-x": false, "a b": false, "a\n": false, strings.Repeat("k", 129): false} {
		raw, err := json.Marshal(map[string]any{"scope": "x", requestKeyName: key})
		if err != nil {
			t.Fatal(err)
		}
		if input, problem := readArguments(run, raw); (problem == nil) != taken || taken && input.RequestKey != key {
			t.Errorf("the key %q: %v, want taken %v", key, problem, taken)
		}
	}
}

// What a call asks is its operation, its checkout and its arguments, not how their JSON was written.
func TestARequestIsWhatItAsks(t *testing.T) {
	folder := t.TempDir()
	first := requestSum(opLandRun, folder, json.RawMessage(`{"title":"A","cards":["T-1","T-2"],"request_key":"k"}`))
	same := requestSum(opLandRun, folder, json.RawMessage(`{ "request_key":"k", "repo":"`+folder+`", "cards":["T-1", "T-2"], "title":"\u0041"}`))
	if first != same {
		t.Error("the same request, written in another way, is another")
	}
	for name, other := range map[string]string{
		"the operation": requestSum(opLandPlan, folder, json.RawMessage(`{"title":"A","cards":["T-1","T-2"]}`)),
		"the checkout":  requestSum(opLandRun, t.TempDir(), json.RawMessage(`{"title":"A","cards":["T-1","T-2"]}`)),
		"an argument":   requestSum(opLandRun, folder, json.RawMessage(`{"title":"B","cards":["T-1","T-2"]}`)),
		"one more":      requestSum(opLandRun, folder, json.RawMessage(`{"title":"A","cards":["T-1","T-2"],"prepare":true}`)),
	} {
		if other == first {
			t.Errorf("another request by %s is the same", name)
		}
	}
}

// A key is remembered as long as its record: until runsKept newer ones, or runsMaxAge. Pruning takes the
// answer and the lock file with it; a claim still held stays.
func TestAKeyIsForgottenWithItsRecord(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	for name, row := range map[string]struct {
		age   time.Duration
		newer int
		held  bool
		found bool
	}{
		"kept":                {runsMaxAge - time.Hour, runsKept - 1, false, true},
		"too old":             {runsMaxAge + time.Hour, 0, false, false},
		"too many newer ones": {time.Hour, runsKept, false, false},
		"old and under way":   {runsMaxAge + time.Hour, runsKept, true, true},
	} {
		t.Run(name, func(t *testing.T) {
			store := runStore{folder: t.TempDir(), now: func() time.Time { return now }}
			record := runRecord{ID: now.Add(-row.age).Format("20060102T150405") + "-aaaaaa", Operation: opCardsFromReview, RequestKey: "k"}
			held, err := takeLock(store.lockOf(record))
			if err != nil {
				t.Fatal(err)
			}
			defer held.Release()
			if err := nameHolder(held, record.ID); err != nil {
				t.Fatal(err)
			}
			if err := store.write(record); err != nil {
				t.Fatal(err)
			}
			if !row.held {
				(&request{store: store, id: record.ID, held: held}).keep(map[string]any{"id": "T-1"}, "", nil)
			}
			for index := range row.newer {
				id := now.Add(-time.Duration(index)*time.Second).Format("20060102T150405") + "-bbbbbb"
				if err := store.write(runRecord{ID: id, Operation: opTestRun, Key: "test x"}); err != nil {
					t.Fatal(err)
				}
			}
			store.prune()
			if _, found, err := store.askedWith("k"); found != row.found || err != nil {
				t.Errorf("found %v (%v), want %v", found, err, row.found)
			}
			if _, err := os.Stat(store.answerPath(record.ID)); (err == nil) != (row.found && !row.held) {
				t.Errorf("the answer's file: %v", err)
			}
			if _, err := os.Stat(store.claimPath(record.ID)); (err == nil) != row.found {
				t.Errorf("the lock's file: %v", err)
			}
		})
	}
}

// A run that is still running takes no newer record's place: a keyed call among the newest runsKept is
// remembered however many older runs run on.
func TestAnOldRunningRunPushesNoKeyOut(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	store := runStore{folder: t.TempDir(), now: func() time.Time { return now }}
	id := func(age time.Duration) string { return now.Add(-age).Format("20060102T150405") + "-aaaaaa" }
	running := runRecord{ID: id(3 * time.Hour), Operation: opTestRun, Key: "test slow", Worktree: "/w"}
	held, err := takeLock(store.lockOf(running))
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	if err := nameHolder(held, running.ID); err != nil {
		t.Fatal(err)
	}
	records := []runRecord{running, {ID: id(2 * time.Hour), Operation: opCardsFromReview, RequestKey: "k"}}
	for index := range runsKept - 1 {
		records = append(records, runRecord{ID: id(time.Duration(index) * time.Minute), Operation: opTestRun, Key: "test x"})
	}
	for _, record := range records {
		if err := store.write(record); err != nil {
			t.Fatal(err)
		}
	}
	store.prune()
	if _, found, err := store.askedWith("k"); !found || err != nil {
		t.Errorf("the key of a call among the newest %d is forgotten (%v)", runsKept, err)
	}
	if _, found, err := store.read(running.ID); !found || err != nil {
		t.Errorf("the running run is gone (%v)", err)
	}
}

// A record that cannot be read may be the key's own: the call is refused, never run a second time.
func TestAnUnreadableRecordIsNotTakenForAnUnusedKey(t *testing.T) {
	store := runStore{folder: t.TempDir(), now: time.Now}
	if err := os.WriteFile(store.recordPath("20261221T120000-abcdef"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.askedWith("k"); err == nil || !strings.Contains(err.Error(), "20261221T120000-abcdef.json") {
		t.Fatalf("error %v", err)
	}
}
