package land

import (
	"testing"

	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/receipts"
)

func TestChangedPassDefaultsOnWhereChangedIsHowAChangeIsTested(t *testing.T) {
	on, off := true, false
	cases := []struct {
		name   string
		policy config.Land
		file   string
		want   bool
	}{
		{"no test section", config.Land{}, `{"jackstay_schema": 3}`, false},
		{"a selection", config.Land{}, `{"jackstay_schema": 3, "test": {"selection": {"rules": []}}}`, true},
		{"a changed scope", config.Land{}, `{"jackstay_schema": 3, "test": {"scopes": {"changed": {"run": ["true"]}}}}`, true},
		{"other scopes", config.Land{}, `{"jackstay_schema": 3, "test": {"scopes": {"quick": {"run": ["true"]}}}}`, false},
		{"set off", config.Land{ChangedPass: &off}, `{"jackstay_schema": 3, "test": {"selection": {}}}`, false},
		{"set on", config.Land{ChangedPass: &on}, `{"jackstay_schema": 3}`, true},
	}
	for _, each := range cases {
		if got := changedPassRequired(each.policy, []byte(each.file)); got != each.want {
			t.Errorf("%s: %v, want %v", each.name, got, each.want)
		}
	}
}

func TestOnlyAWholePassingChangedRunFromACleanTreeCounts(t *testing.T) {
	want := wantedPass{project: "demo", head: "h", baseName: "main", base: "b", mergeBase: "m"}
	pass := func(change func(receipts.Record)) receipts.Record {
		record := receipts.Record{"event": receipts.EventRun, "project": "demo", "asked": "changed", "scope": "quick",
			"outcome": receipts.OutcomePassed, "head": "h", "clean": true, "base": "b", "merge_base": "m"}
		change(record)
		return record
	}
	cases := []struct {
		name   string
		record receipts.Record
		counts bool
	}{
		{"changed selecting quick", pass(func(receipts.Record) {}), true},
		{"a split changed run", pass(func(r receipts.Record) { r["event"], r["scope"] = receipts.EventGate, "changed" }), true},
		{"a narrowed split changed run", pass(func(r receipts.Record) { r["event"], r["scope"] = receipts.EventGate, "changed"; delete(r, "asked") }), false},
		{"left to CI", pass(func(r receipts.Record) { r["outcome"] = "left-to-ci" }), true},
		{"the gate, stricter", pass(func(r receipts.Record) { r["event"], r["scope"] = receipts.EventGate, "gate"; delete(r, "asked") }), true},
		{"another scope", pass(func(r receipts.Record) { delete(r, "asked") }), false},
		{"a dirty tree", pass(func(r receipts.Record) { r["clean"] = false }), false},
		{"no clean field", pass(func(r receipts.Record) { delete(r, "clean") }), false},
		{"a step inside a gate", pass(func(r receipts.Record) { r["gate_run_id"] = "g" }), false},
		{"a nested run", pass(func(r receipts.Record) { r["inside"] = "outer" }), false},
		{"failed", pass(func(r receipts.Record) { r["outcome"] = receipts.OutcomeFailed }), false},
		{"exited 0", pass(func(r receipts.Record) { r["outcome"] = receipts.OutcomeExited0 }), false},
		{"another head", pass(func(r receipts.Record) { r["head"] = "x" }), false},
		{"another project", pass(func(r receipts.Record) { r["project"] = "other" }), false},
		{"a start", pass(func(r receipts.Record) { r["event"] = "start" }), false},
	}
	for _, each := range cases {
		if got := countsAsChanged(each.record, want); got != each.counts {
			t.Errorf("%s: counts %v, want %v", each.name, got, each.counts)
		}
	}
	onOld := pass(func(r receipts.Record) { r["base"] = "old" })
	if found, other := findChangedPass([]receipts.Record{onOld}, want); found != nil || other == nil {
		t.Fatalf("a pass on another base: found %v, other %v", found, other)
	}
	if found, _ := findChangedPass([]receipts.Record{onOld, pass(func(receipts.Record) {})}, want); found == nil {
		t.Fatal("the pass on the wanted base is not found")
	}
}
