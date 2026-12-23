package store

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// LockFileName is the single-writer lock of the store inside the
// machine-local data dir (never the shareable store repo).
const LockFileName = "write.lock"

// lockWait is how long to wait for another loadout program: longer than any
// change but a slow download.
var lockWait = 20 * time.Second

// Lock takes the machine-wide store lock, so concurrent loadout processes
// (CLI, TUI, serve) cannot interleave store writes. Reads never take it.
// Everything that changes a store goes through Store.Change, which does.
func Lock(dataDir string) (unlock func(), err error) {
	return LockFile(filepath.Join(dataDir, LockFileName))
}

// LockFile takes the lock on one file, waiting for whoever has it. The system
// holds the lock and drops it when its process ends in any way, so there are
// no stale ones. The file itself stays: deleting it would let two processes
// lock two different files of that name.
func LockFile(path string) (unlock func(), err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for start := time.Now(); ; time.Sleep(10 * time.Millisecond) {
		got, err := tryLock(f)
		if err != nil {
			_ = f.Close()
			return nil, fmt.Errorf("lock %s: %w", path, err)
		}
		if got {
			break
		}
		if time.Since(start) > lockWait {
			_ = f.Close()
			return nil, fmt.Errorf("another loadout program%s is still writing — wait for it to finish, then try again", holder(path))
		}
	}
	// Only for the message above.
	_ = f.Truncate(0)
	_, _ = f.WriteAt([]byte(strconv.Itoa(os.Getpid())), 0)
	return func() { _ = f.Close() }, nil
}

func holder(path string) string {
	raw, _ := os.ReadFile(path)
	if pid, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil {
		return fmt.Sprintf(" (pid %d)", pid)
	}
	return ""
}
