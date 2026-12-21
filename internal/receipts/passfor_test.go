package receipts

import (
	"slices"
	"testing"
)

const (
	passTip   = "1111111111111111111111111111111111111111"
	otherHead = "2222222222222222222222222222222222222222"
)

// passRecord is a record of the project at the tip on a clean tree, with fields on top.
func passRecord(event string, fields Record) Record {
	record := Record{"event": event, "project": "demo", "head": passTip, "clean": true, "outcome": OutcomePassed}
	for name, value := range fields {
		record[name] = value
	}
	return record
}

// gateDeps makes `gate` a composite of x-docs and x-go.
func gateDeps(node string) []string {
	if node == "gate" {
		return []string{"x-docs", "x-go"}
	}
	return nil
}

func TestPassForCountsRunCachedAndGateStepRecords(t *testing.T) {
	cases := []struct {
		name    string
		records []Record
	}{
		{"a run record of the scope", []Record{passRecord(EventRun, Record{"scope": "x-docs"})}},
		{"a cached record of the scope", []Record{passRecord(EventCached, Record{"scope": "x-docs"})}},
		{"a gate record listing the step", []Record{passRecord(EventGate, Record{"scope": "gate",
			"steps": []any{map[string]any{"step": "x-docs", "outcome": "passed"}}})}},
		{"a step's run record, named by its step (no scope)", []Record{passRecord(EventRun, Record{"step": "x-docs", "gate_run_id": "g"})}},
	}
	for _, each := range cases {
		if missing := PassFor(each.records, "demo", passTip, "x-docs", gateDeps); missing != nil {
			t.Errorf("%s: missing %v, want a pass", each.name, missing)
		}
	}
}

func TestPassForRefusesWhatIsNoPassAtTheTip(t *testing.T) {
	cases := []struct {
		name   string
		record Record
	}{
		{"another head", passRecord(EventRun, Record{"scope": "x-docs", "head": otherHead})},
		{"a tree not clean at its start", passRecord(EventRun, Record{"scope": "x-docs", "clean": false})},
		{"a tree the run changed", passRecord(EventRun, Record{"scope": "x-docs", "clean_at_end": false})},
		{"another project", passRecord(EventRun, Record{"scope": "x-docs", "project": "other"})},
		{"a failure", passRecord(EventRun, Record{"scope": "x-docs", "outcome": OutcomeFailed})},
		{"part of the scope", passRecord(EventRun, Record{"scope": "x-docs", "narrowed": true})},
		{"a rerun of failed tests", passRecord(EventRun, Record{"scope": "x-docs", "partial": "failed-rerun"})},
		{"another scope", passRecord(EventRun, Record{"scope": "x-go"})},
		{"a gate step that failed", passRecord(EventGate, Record{"scope": "gate", "outcome": OutcomeFailed,
			"steps": []any{map[string]any{"step": "x-docs", "outcome": "failed"}}})},
	}
	for _, each := range cases {
		if missing := PassFor([]Record{each.record}, "demo", passTip, "x-docs", gateDeps); !slices.Equal(missing, []string{"x-docs"}) {
			t.Errorf("%s: missing %v, want [x-docs]", each.name, missing)
		}
	}
}

func TestPassForAComposite(t *testing.T) {
	docs := passRecord(EventRun, Record{"scope": "x-docs"})
	goes := passRecord(EventCached, Record{"scope": "x-go"})
	if missing := PassFor([]Record{docs, goes}, "demo", passTip, "gate", gateDeps); missing != nil {
		t.Errorf("every dep passed at the tip, and the composite has no record of its own: missing %v", missing)
	}
	if missing := PassFor([]Record{docs}, "demo", passTip, "gate", gateDeps); !slices.Equal(missing, []string{"x-go"}) {
		t.Errorf("one dep has no pass: missing %v, want [x-go]", missing)
	}
	own := passRecord(EventGate, Record{"scope": "gate", "steps": []any{}})
	if missing := PassFor([]Record{own}, "demo", passTip, "gate", gateDeps); missing != nil {
		t.Errorf("a gate record of the composite itself: missing %v", missing)
	}
	if missing := PassFor([]Record{own}, "demo", passTip, "x-go", gateDeps); !slices.Equal(missing, []string{"x-go"}) {
		t.Errorf("a dep counted as passed because its composite did: missing %v", missing)
	}
	loop := func(node string) []string { return []string{"gate"} }
	if missing := PassFor(nil, "demo", passTip, "gate", loop); !slices.Equal(missing, []string{"gate"}) {
		t.Errorf("a composite that names itself: missing %v", missing)
	}
}
