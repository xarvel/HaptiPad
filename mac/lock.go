package main

// One HaptiPad per user. The second copy (a double-click while it runs from the login item)
// asks the running one to open its menu and quits.

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

type instanceLock struct{ f *os.File }

// lockInstance takes the lock in dir. When another copy holds it, lock is nil and other is that
// copy's PID (0 if unknown).
func lockInstance(dir string) (lock *instanceLock, other int, err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, 0, err
	}
	p := filepath.Join(dir, "haptipad.pid")
	f, err := os.OpenFile(p, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, 0, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		data, _ := os.ReadFile(p)
		f.Close()
		pid, _ := strconv.Atoi(strings.TrimSpace(string(data)))
		return nil, pid, nil
	}
	_ = f.Truncate(0)
	_, _ = f.WriteAt([]byte(strconv.Itoa(os.Getpid())+"\n"), 0)
	return &instanceLock{f}, 0, nil
}

// release is for tests; a quitting process lets go of the lock by itself.
func (l *instanceLock) release() { l.f.Close() }
