//go:build killtest

package engine

import (
	"os"
	"strconv"
)

// Only the integration tests build with this tag: LOADOUT_KILL_AT=n ends the
// program at the nth checkpoint, as abruptly as a kill or a power cut.
func init() {
	left, err := strconv.Atoi(os.Getenv("LOADOUT_KILL_AT"))
	if err != nil {
		return
	}
	checkpoint = func() {
		if left--; left == 0 {
			self, _ := os.FindProcess(os.Getpid())
			_ = self.Kill()
			select {}
		}
	}
}
