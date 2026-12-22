package stage

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/series"
)

func TestWavesAreTheLongestPathOverDependsOn(t *testing.T) {
	chosen := []Card{
		{ID: "T-1"},
		{ID: "T-2", DependsOn: []string{"T-1"}},
		{ID: "T-3", DependsOn: []string{"T-1", "T-2"}},
		{ID: "T-4"},
		// A dependency outside the chosen cards is no step of a path.
		{ID: "T-5", DependsOn: []string{"T-99"}},
	}
	waves, err := Waves(chosen)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"T-1": 1, "T-2": 2, "T-3": 3, "T-4": 1, "T-5": 1}
	if !reflect.DeepEqual(waves, want) {
		t.Fatalf("waves %v, want %v", waves, want)
	}
}

func TestACycleOfDependsOnIsNamed(t *testing.T) {
	chosen := []Card{
		{ID: "T-1"},
		{ID: "T-2", DependsOn: []string{"T-1", "T-4"}},
		{ID: "T-3", DependsOn: []string{"T-2"}},
		{ID: "T-4", DependsOn: []string{"T-3"}},
	}
	_, err := Waves(chosen)
	var cycle *CycleError
	if !errors.As(err, &cycle) || !reflect.DeepEqual(cycle.Cards, []string{"T-2", "T-3", "T-4"}) {
		t.Fatalf("got %v, want the cycle T-2, T-3, T-4", err)
	}
	if _, err := (Board{Cards: chosen}).Next(chosen); !errors.As(err, &cycle) {
		t.Fatalf("Next on a cycle: %v", err)
	}
}

// A depends_on that is not a list of IDs, or a blocked_on that is no object, never makes a card ready.
func TestAMisshapenFieldKeepsACardFromNext(t *testing.T) {
	for fields, want := range map[string]string{
		`"state": "ready"`:                       "T-2",
		`"state": "ready", "depends_on": []`:     "T-2",
		`"state": "ready", "depends_on": null`:   "T-2",
		`"state": "ready", "depends_on": "T-1"`:  "T-2",
		`"state": "ready", "depends_on": "T-3"`:  "",
		`"state": "ready", "depends_on": [1]`:    "",
		`"state": "ready", "depends_on": {}`:     "",
		`"state": "ready", "blocked_on": "them"`: "",
		`"state": "ready", "blocked_on": null`:   "T-2",
	} {
		matter, err := series.ReadFrontMatter("---\n{" + fields + "}\n---\n")
		if err != nil {
			t.Fatal(err)
		}
		board := Board{Cards: []Card{{ID: "T-1", State: "done"}, facts{}.card("T-2", "T-2.md", matter), {ID: "T-3", State: "ready", BlockedOn: "x"}}}
		next, err := board.Next(board.Cards)
		var ids []string
		for _, card := range next {
			ids = append(ids, card.ID)
		}
		if err != nil || strings.Join(ids, ",") != want {
			t.Errorf("%s: next %v (%v), want %q", fields, ids, err, want)
		}
	}
}

// An item of depends_on that is no text is no card's ID, though a card may be named as it prints.
func TestADependencyThatIsNoTextIsNoCard(t *testing.T) {
	for _, depends := range []string{`[1]`, `1`, `["1", 1]`, `[["1"]]`, `["1", null]`} {
		matter, err := series.ReadFrontMatter("---\n{\"state\": \"ready\", \"depends_on\": " + depends + "}\n---\n")
		if err != nil {
			t.Fatal(err)
		}
		board := Board{Cards: []Card{{ID: "1", State: "done"}, facts{}.card("2", "2.md", matter)}}
		if next, err := board.Next(board.Cards); err != nil || len(next) != 0 {
			t.Errorf("depends_on %s: next %+v (%v)", depends, next, err)
		}
	}
	matter, _ := series.ReadFrontMatter("---\n{\"state\": \"ready\", \"blocked_on\": {\"card\": 1}}\n---\n")
	board := Board{Cards: []Card{{ID: "1", State: "done"}, facts{}.card("2", "2.md", matter)}}
	if next, err := board.Next(board.Cards); err != nil || len(next) != 0 {
		t.Errorf("blocked_on a number: next %+v (%v)", next, err)
	}
}

func TestNextIsTheReadyCardsByWaveThenID(t *testing.T) {
	board := Board{Cards: []Card{
		{ID: "T-1", State: "done"},
		{ID: "T-2", State: "ready", DependsOn: []string{"T-1"}},
		{ID: "T-3", State: "ready"},
		// Closed by a landing though its file still says active.
		{ID: "T-4", State: "active", ClosedBy: "abc"},
		{ID: "T-5", State: "ready", DependsOn: []string{"T-4"}},
		{ID: "T-6", State: "ready", DependsOn: []string{"T-3"}},
		{ID: "T-7", State: "ready", BlockedOn: map[string]any{"owner": "which?"}},
		{ID: "T-8", State: "ready", HeldBy: []Holder{{Branch: "b", Worktree: "/w"}}},
		{ID: "T-11", State: "dropped", BlockedOn: map[string]any{"owner": "which?"}},
		{ID: "T-9", State: "ready", DependsOn: []string{"T-404"}},
		{ID: "T-10", State: "active"},
	}}
	// Board.Cards is sorted by ID, as Read gives it.
	slices.SortFunc(board.Cards, func(one, other Card) int { return strings.Compare(one.ID, other.ID) })
	next, err := board.Next(board.Cards)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, card := range next {
		ids = append(ids, card.ID)
	}
	// T-3 and the held T-8 are wave 1; T-2 and T-5 wave 2 (T-1 and T-4 are chosen); T-6 depends on T-3, not closed.
	want := []string{"T-3", "T-8", "T-2", "T-5"}
	if !reflect.DeepEqual(ids, want) {
		t.Fatalf("next %v, want %v", ids, want)
	}
	for id, wantBlocked := range map[string]bool{"T-7": true, "T-4": false, "T-10": false, "T-11": false} {
		card, _ := board.Card(id)
		if card.Blocked() != wantBlocked {
			t.Errorf("%s blocked %v, want %v", id, card.Blocked(), wantBlocked)
		}
	}
}
