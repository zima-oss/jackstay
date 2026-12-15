package receipts

import "golang.org/x/sys/unix"

// loadScale is 2^SI_LOAD_SHIFT: sysinfo's load averages are fixed-point.
const loadScale = 1 << 16

// loadAverages are the 1-, 5- and 15-minute load averages from sysinfo(2), as /proc/loadavg has them.
func loadAverages() ([3]float64, bool) {
	var info unix.Sysinfo_t
	if err := unix.Sysinfo(&info); err != nil {
		return [3]float64{}, false
	}
	var averages [3]float64
	for index := range averages {
		averages[index] = float64(uint64(info.Loads[index])) / loadScale
	}
	return averages, true
}
