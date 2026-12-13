package playback

import (
	"os"
	"syscall"
)

// The NAS keeps a short buffer ahead of the viewer, even while paused.
// Throttle stream copy as well so a fast disk cannot skip an entire window
// between playlist observations. CommandContext kills even a stopped child.
func inputRate(int64) []string { return []string{"-readrate", "4"} }

func pauseEncoder(p *os.Process, paused bool) {
	sig := syscall.SIGCONT
	if paused {
		sig = syscall.SIGSTOP
	}
	_ = p.Signal(sig)
}
