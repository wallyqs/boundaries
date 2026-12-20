//go:build darwin || linux || freebsd || openbsd || netbsd || dragonfly

package lm

import (
	"os"
	"syscall"
)

func init() {
	privateFileBackendSupported = true
	privateFileTryLock = func(fd uintptr) (bool, error) {
		err := syscall.Flock(int(fd), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == syscall.EAGAIN || err == syscall.EWOULDBLOCK {
			return false, nil
		}
		return err == nil, err
	}
	privateFileOpen = func(path string, flags int, mode os.FileMode) (*os.File, error) {
		fd, err := syscall.Open(path, flags|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, uint32(mode.Perm()))
		if err != nil {
			return nil, err
		}
		return os.NewFile(uintptr(fd), path), nil
	}
}
