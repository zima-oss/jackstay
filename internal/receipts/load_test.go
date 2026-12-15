package receipts

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestStartLoadReadsTheMachine(t *testing.T) {
	load := StartLoad()
	if load.CPUs <= 0 || load.Start == nil {
		t.Fatalf("no CPU count or load at start: %+v", load)
	}
	for _, average := range load.Start {
		if average < 0 {
			t.Fatalf("a negative load average: %v", load.Start)
		}
	}
	load.TimedOut()
	load.Ended()
	if load.End == nil || load.Timeout == nil {
		t.Fatalf("no load at the timeout or the end: %+v", load)
	}
}

func TestLoadOfReadsTheRecordBack(t *testing.T) {
	written := &RunLoad{CPUs: 10, Start: &[3]float64{1.5, 2, 3}, End: &[3]float64{201.25, 150, 80}}
	data, err := json.Marshal(map[string]any{"load": written})
	if err != nil {
		t.Fatal(err)
	}
	var record Record
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"load":{"cpus":10,"start":[1.5,2,3],"end":[201.25,150,80]}`) {
		t.Fatalf("the record's load: %s", data)
	}
	read, ok := LoadOf(record["load"])
	if !ok || read.CPUs != 10 || read.End[0] != 201.25 || read.Timeout != nil {
		t.Fatalf("read back: %+v %v", read, ok)
	}
	if _, ok := LoadOf(nil); ok {
		t.Fatal("no load read from nothing")
	}
	if _, ok := LoadOf(map[string]any{"start": []any{1.0, 1.0, 1.0}}); ok {
		t.Fatal("a load without a CPU count is no load")
	}
}

func TestLoadWords(t *testing.T) {
	quiet := RunLoad{CPUs: 10, Start: &[3]float64{1.52, 1.6, 1.71}, End: &[3]float64{2, 1.7, 1.72}}
	if words := quiet.Words(); words != "machine load (1/5/15-minute averages, 10 CPUs): 1.52 1.6 1.71 at start, 2 1.7 1.72 at end" {
		t.Fatalf("%q", words)
	}
	busy := RunLoad{CPUs: 10, Start: &[3]float64{40, 30, 20}, Timeout: &[3]float64{200, 150, 80}, End: &[3]float64{190, 155, 82}}
	words := busy.Words()
	for _, want := range []string{"200 150 80 at the timeout", "190 155 82 at end", "reached 200, 20.0 times the CPUs"} {
		if !strings.Contains(words, want) {
			t.Fatalf("%q has no %q", words, want)
		}
	}
	if (RunLoad{CPUs: 4}).Words() != "" {
		t.Fatal("no moment measured says nothing")
	}
}
