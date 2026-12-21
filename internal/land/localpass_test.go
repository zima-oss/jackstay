package land

import (
	"strings"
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
	want := wantedPass{project: "demo", head: "h", baseName: "main", base: "b", mergeBase: "m", top: "gate"}
	pass := func(change func(receipts.Record)) receipts.Record {
		record := receipts.Record{"event": receipts.EventRun, "project": "demo", "asked": "changed", "scope": "quick",
			"outcome": receipts.OutcomePassed, "head": "h", "clean": true, "clean_at_end": true, "base": "b", "merge_base": "m"}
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
		{"the gate, stricter", pass(func(r receipts.Record) {
			r["event"], r["scope"], r["narrowed"] = receipts.EventGate, "gate", false
			delete(r, "asked")
		}), true},
		{"the gate, no narrowed field", pass(func(r receipts.Record) { r["event"], r["scope"] = receipts.EventGate, "gate"; delete(r, "asked") }), false},
		{"another scope", pass(func(r receipts.Record) { delete(r, "asked") }), false},
		{"a dirty tree", pass(func(r receipts.Record) { r["clean"] = false }), false},
		{"no clean field", pass(func(r receipts.Record) { delete(r, "clean") }), false},
		{"a tree a step changed", pass(func(r receipts.Record) { r["clean_at_end"] = false }), false},
		{"no clean_at_end field", pass(func(r receipts.Record) { delete(r, "clean_at_end") }), false},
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
	onOldTip := pass(func(r receipts.Record) { r["base"] = "old" })
	if found, _ := findChangedPass([]receipts.Record{onOldTip}, want); found == nil {
		t.Fatal("a pass on an older tip with the same merge base is not found")
	}
	onOtherMergeBase := pass(func(r receipts.Record) { r["base"], r["merge_base"] = "old", "older" })
	if found, other := findChangedPass([]receipts.Record{onOtherMergeBase}, want); found != nil || other == nil {
		t.Fatalf("a pass with another merge base: found %v, other %v", found, other)
	}
	tipRead := want
	tipRead.tipRead = true
	if found, other := findChangedPass([]receipts.Record{onOldTip}, tipRead); found != nil || other == nil {
		t.Fatalf("where the tip is read, a pass on an older tip: found %v, other %v", found, other)
	}
	if found, _ := findChangedPass([]receipts.Record{onOldTip, pass(func(receipts.Record) {})}, tipRead); found == nil {
		t.Fatal("where the tip is read, the pass on the wanted tip is not found")
	}
}

func TestTheTopScopesPassCountsWhateverItsName(t *testing.T) {
	file := `{"jackstay_schema": 5, "test": {"selection": {"order": ["x-docs", "x-all"]}}}`
	want := wantedPass{project: "demo", head: "h", baseName: "main", base: "b", mergeBase: "m", top: topScopeOf([]byte(file))}
	if want.top != "x-all" {
		t.Fatalf("top scope %q, want x-all", want.top)
	}
	record := func(scope string) receipts.Record {
		return receipts.Record{"event": receipts.EventGate, "project": "demo", "scope": scope, "outcome": receipts.OutcomePassed,
			"head": "h", "clean": true, "clean_at_end": true, "base": "b", "merge_base": "m", "narrowed": false}
	}
	if !countsAsChanged(record("x-all"), want) {
		t.Error("a pass of the top scope x-all does not count")
	}
	// A part of the top scope is not its pass: test names or a base (narrowed), --failed, --filter.
	narrowed := record("x-all")
	narrowed["narrowed"] = true
	failedRerun := record("x-all")
	failedRerun["partial"], failedRerun["failed_from"] = "failed-rerun", "r1"
	focused := record("x-all")
	focused["partial"], focused["focus"] = "focused", []any{"TestOne"}
	for name, partial := range map[string]receipts.Record{"narrowed": narrowed, "--failed": failedRerun, "--filter": focused} {
		if countsAsChanged(partial, want) {
			t.Errorf("a %s run of the top scope counts", name)
		}
	}
	wholeChanged := record("x-all")
	wholeChanged["asked"], wholeChanged["narrowed"] = "changed", true
	if !countsAsChanged(wholeChanged, want) {
		t.Error("a whole `jst test changed` that selected the top no longer counts")
	}
	if countsAsChanged(record("gate"), want) {
		t.Error("a pass of `gate`, not the top here, counts")
	}
	if countsAsChanged(record("x-docs"), want) {
		t.Error("a pass of a scope below the top counts")
	}
	if !strings.Contains(want.String(), "(or `x-all`)") {
		t.Errorf("the wanted pass does not name the top: %s", want)
	}
	for file, top := range map[string]string{`{"jackstay_schema": 5}`: "gate", `{`: "gate",
		`{"jackstay_schema": 5, "test": {"selection": {"order": []}}}`: "gate"} {
		if got := topScopeOf([]byte(file)); got != top {
			t.Errorf("%s: top %q, want %q", file, got, top)
		}
	}
}

func TestOnlyAScopeGivenTheBaseByNameReadsItsTip(t *testing.T) {
	cases := []struct {
		name, file string
		reads      bool
	}{
		{"no test section", `{"jackstay_schema": 3}`, false},
		{"scopes without {base}", `{"jackstay_schema": 3, "test": {"scopes": {"quick": {"run": ["go", "test", "./..."]}}}}`, false},
		{"a scope with {base}", `{"jackstay_schema": 3, "test": {"scopes": {"lint": {"run": ["lint", "--from={base}"]}}}}`, true},
		{"a step with {base}", `{"jackstay_schema": 3, "test": {"steps": {"diff": {"run": ["git", "diff", "{base}"]}}}}`, true},
		{"an unreadable file", `{`, true},
	}
	for _, each := range cases {
		if got := readsBaseTip([]byte(each.file)); got != each.reads {
			t.Errorf("%s: %v, want %v", each.name, got, each.reads)
		}
	}
}
