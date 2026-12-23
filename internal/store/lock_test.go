package store

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestLock_SecondCallerWaitsThenNamesTheHolder(t *testing.T) {
	was := lockWait
	lockWait = 50 * time.Millisecond
	t.Cleanup(func() { lockWait = was })
	dir := t.TempDir()
	unlock, err := Lock(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Lock(dir); err == nil || !strings.Contains(err.Error(), strconv.Itoa(os.Getpid())) {
		t.Errorf("err = %v, want one that names the holder", err)
	}
	time.AfterFunc(20*time.Millisecond, unlock)
	again, err := Lock(dir)
	if err != nil {
		t.Fatalf("the lock was given back: %v", err)
	}
	again()
}

func TestSaveManifest_OnlyInsideAChange(t *testing.T) {
	s, err := Init(t.TempDir()+"/store", "s")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SaveManifest(); err == nil {
		t.Error("saved without the lock")
	}
}
