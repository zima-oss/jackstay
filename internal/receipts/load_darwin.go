package receipts

import (
	"encoding/binary"

	"golang.org/x/sys/unix"
)

// loadAverages are the 1-, 5- and 15-minute load averages from `vm.loadavg`: struct loadavg, three
// fixed-point uint32 averages, padding, and the scale they are fixed to as a long.
func loadAverages() ([3]float64, bool) {
	raw, err := unix.SysctlRaw("vm.loadavg")
	if err != nil || len(raw) < 24 {
		return [3]float64{}, false
	}
	scale := float64(binary.NativeEndian.Uint64(raw[16:24]))
	if scale <= 0 {
		return [3]float64{}, false
	}
	var averages [3]float64
	for index := range averages {
		averages[index] = float64(binary.NativeEndian.Uint32(raw[index*4:])) / scale
	}
	return averages, true
}
