package main

import (
	"bytes"
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

const getTermios = unix.TIOCGETA

// openPTY returns a pseudo-terminal's master and slave descriptors and the
// slave's path.
func openPTY() (master, slave int, path string, err error) {
	master, err = unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, -1, "", err
	}
	fail := func(what string, err error) (int, int, string, error) {
		unix.Close(master)
		return -1, -1, "", fmt.Errorf("%s: %w", what, err)
	}
	if err := unix.IoctlSetInt(master, unix.TIOCPTYGRANT, 0); err != nil {
		return fail("grantpt", err)
	}
	if err := unix.IoctlSetInt(master, unix.TIOCPTYUNLK, 0); err != nil {
		return fail("unlockpt", err)
	}
	// TIOCPTYGNAME fills a 128-byte buffer; x/sys has no wrapper for it.
	var name [128]byte
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(master), uintptr(unix.TIOCPTYGNAME), uintptr(unsafe.Pointer(&name[0]))); errno != 0 {
		return fail("ptsname", errno)
	}
	path = string(name[:bytes.IndexByte(name[:], 0)])
	slave, err = unix.Open(path, unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return fail("open "+path, err)
	}
	return master, slave, path, nil
}
