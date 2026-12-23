//go:build integration && terminal

package land

import (
	"bytes"
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

// openPseudoTerminal is a pseudo-terminal's two sides, by /dev/ptmx and its ioctls.
func openPseudoTerminal() (master, slave *os.File, err error) {
	if master, err = os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0); err != nil {
		return nil, nil, err
	}
	descriptor := master.Fd()
	for _, request := range []uint{unix.TIOCPTYGRANT, unix.TIOCPTYUNLK} {
		if err := unix.IoctlSetInt(int(descriptor), request, 0); err != nil {
			return nil, nil, err
		}
	}
	// x/sys has no wrapper that hands back the slave's name (TIOCPTYGNAME fills a buffer).
	name := make([]byte, 128)
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, descriptor, uintptr(unix.TIOCPTYGNAME), //nolint:staticcheck // see above
		uintptr(unsafe.Pointer(&name[0]))); errno != 0 {
		return nil, nil, errno
	}
	slave, err = os.OpenFile(string(bytes.TrimRight(name, "\x00")), os.O_RDWR|unix.O_NOCTTY, 0)
	return master, slave, err
}
