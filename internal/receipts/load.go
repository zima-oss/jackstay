package receipts

import (
	"encoding/json"
	"fmt"
	"math"
	"runtime"
	"strings"
)

// RunLoad is the machine's load around one run: the 1-, 5- and 15-minute load averages at its start,
// at its end and at the moment it reached its timeout, and the logical CPUs jackstay may use. A test
// that fails only under load shows it here rather than hiding it in a rerun. A moment the system
// would not say is absent.
type RunLoad struct {
	CPUs    int         `json:"cpus"`
	Start   *[3]float64 `json:"start,omitempty"`
	End     *[3]float64 `json:"end,omitempty"`
	Timeout *[3]float64 `json:"timeout,omitempty"`
}

// StartLoad is a run's load, measured as it starts.
func StartLoad() *RunLoad {
	return &RunLoad{CPUs: runtime.NumCPU(), Start: loadNow()}
}

// Ended measures the load at the run's end.
func (load *RunLoad) Ended() {
	if load != nil {
		load.End = loadNow()
	}
}

// TimedOut measures the load at the moment the run reached its timeout.
func (load *RunLoad) TimedOut() {
	if load != nil {
		load.Timeout = loadNow()
	}
}

// loadNow is the machine's load averages now, to two places; nil when the system would not say.
func loadNow() *[3]float64 {
	averages, ok := loadAverages()
	if !ok {
		return nil
	}
	for index := range averages {
		averages[index] = math.Round(averages[index]*100) / 100
	}
	return &averages
}

// LoadOf is the run's load as a record or a line's fields hold it (`load`); false when there is none.
func LoadOf(value any) (RunLoad, bool) {
	if value == nil {
		return RunLoad{}, false
	}
	data, err := json.Marshal(value)
	if err != nil {
		return RunLoad{}, false
	}
	var load RunLoad
	if json.Unmarshal(data, &load) != nil || load.CPUs <= 0 {
		return RunLoad{}, false
	}
	return load, true
}

// Peak is the highest 1-minute load average of the moments measured; false when none was.
func (load RunLoad) Peak() (float64, bool) {
	peak, found := 0.0, false
	for _, moment := range []*[3]float64{load.Start, load.Timeout, load.End} {
		if moment != nil && (!found || moment[0] > peak) {
			peak, found = moment[0], true
		}
	}
	return peak, found
}

// Words say the load as people read it: `machine load (1/5/15-minute averages, 10 CPUs): 1.52 1.6
// 1.71 at start, 201 150 80 at the timeout, 190 155 82 at end`; "" when no moment was measured.
func (load RunLoad) Words() string {
	var moments []string
	for _, moment := range []struct {
		name     string
		averages *[3]float64
	}{{"at start", load.Start}, {"at the timeout", load.Timeout}, {"at end", load.End}} {
		if moment.averages != nil {
			moments = append(moments, fmt.Sprintf("%g %g %g %s", moment.averages[0], moment.averages[1],
				moment.averages[2], moment.name))
		}
	}
	if len(moments) == 0 {
		return ""
	}
	words := fmt.Sprintf("machine load (1/5/15-minute averages, %d CPUs): %s", load.CPUs, strings.Join(moments, ", "))
	if peak, _ := load.Peak(); peak >= float64(load.CPUs) {
		words += fmt.Sprintf("; the 1-minute load reached %g, %.1f times the CPUs", peak, peak/float64(load.CPUs))
	}
	return words
}
