package config

import (
	"os"
	"syscall"
	"unsafe"
)

func lockStateFile(f *os.File) error {
	// Lock the first byte, even on an empty file. The handle is synchronous.
	const exclusive = 2
	var offset syscall.Overlapped
	lock := syscall.NewLazyDLL("kernel32.dll").NewProc("LockFileEx")
	ok, _, err := lock.Call(f.Fd(), exclusive, 0, 1, 0, uintptr(unsafe.Pointer(&offset)))
	if ok == 0 {
		return err
	}
	return nil
}
