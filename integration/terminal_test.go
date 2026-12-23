//go:build integration

package integration

import (
	"fmt"
	"io"
	"os"
	"runtime"
	"syscall"
	"testing"
	"unsafe"
)

// terminal runs loadout with a terminal as its output.
func (e *env) terminal(args ...string) string {
	e.t.Helper()
	if runtime.GOOS != "linux" {
		e.t.Skip("opens a Linux terminal")
	}
	ours, theirs := openTerminal(e.t)
	defer ours.Close()
	cmd := e.command("", "", args...)
	cmd.Stdout, cmd.Stderr = theirs, theirs
	if err := cmd.Start(); err != nil {
		e.t.Fatal(err)
	}
	theirs.Close()
	out, _ := io.ReadAll(ours) // ends with an error once loadout is gone
	if err := cmd.Wait(); err != nil {
		e.t.Fatalf("%v: %v\n%s", args, err, out)
	}
	return string(out)
}

func openTerminal(t *testing.T) (ours, theirs *os.File) {
	t.Helper()
	const unlock, number = 0x40045431, 0x80045430 // TIOCSPTLCK, TIOCGPTN
	ours, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("no terminal here: %v", err)
	}
	var zero, n int32
	for _, c := range []struct {
		request uintptr
		value   *int32
	}{{unlock, &zero}, {number, &n}} {
		if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, ours.Fd(), c.request, uintptr(unsafe.Pointer(c.value))); errno != 0 {
			t.Fatal(errno)
		}
	}
	theirs, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	return ours, theirs
}
