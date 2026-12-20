//go:build darwin || linux || dragonfly || freebsd || netbsd || openbsd

package learn

import (
	"errors"
	"fmt"
	"os"
	"syscall"

	"github.com/wallyqs/boundaries.dev/manifest"
)

// WorkerActive distinguishes a waiting worker from a saved checkpoint
// left behind by a crash. A status reader must not create the project
// directory or claim an exclusive worker lock.
func WorkerActive(m *manifest.Manifest) (active, known bool) {
	f, err := os.OpenFile(m.Path(".boundaries/goal.lock"), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if os.IsNotExist(err) {
		return false, true
	}
	if err != nil {
		return false, false
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return false, false
	}
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return true, true
	}
	return false, err == nil
}

func lockProjectFile(m *manifest.Manifest, file string) (func(), error) {
	if err := os.MkdirAll(m.Path(".boundaries"), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(m.Path(".boundaries/"+file), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", file, err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrWorkActive
		}
		return nil, fmt.Errorf("lock goal: %w", err)
	}
	return func() { f.Close() }, nil
}
