// Package tempdir makes folders that are gone when the program ends, also when
// Ctrl-C or a kill ends it: that skips every defer.
package tempdir

import (
	"os"
	"os/signal"
	"sync"
	"syscall"
)

// Make makes a private folder in base; remove deletes it.
func Make(base, pattern string) (dir string, remove func(), err error) {
	if dir, err = os.MkdirTemp(base, pattern); err != nil {
		return "", func() {}, err
	}
	clean := func() { _ = os.RemoveAll(dir) }
	stop := OnEnd(clean)
	return dir, func() { stop(); clean() }, nil
}

// OnEnd runs cleanup when Ctrl-C or a kill arrives, and then lets it do what it
// does without this: end the program, or let 'serve' finish. The returned
// function stops waiting for that.
func OnEnd(cleanup func()) (stop func()) {
	sigs := make(chan os.Signal, 1)
	done := make(chan struct{})
	for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM} {
		if !signal.Ignored(sig) { // nohup, or a job in the background
			signal.Notify(sigs, sig)
		}
	}
	go func() {
		select {
		case sig := <-sigs:
			cleanup()
			signal.Stop(sigs)
			// Windows can't send it on.
			if self, err := os.FindProcess(os.Getpid()); err != nil || self.Signal(sig) != nil {
				os.Exit(130)
			}
		case <-done:
		}
	}()
	return sync.OnceFunc(func() {
		signal.Stop(sigs)
		close(done)
	})
}
