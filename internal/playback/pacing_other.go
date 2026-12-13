//go:build !linux

package playback

import "os"

// Non-Linux development builds can use older FFmpeg binaries without
// -readrate. Keep long samples at native speed and bound disk use via HLS.
func inputRate(duration int64) []string {
	if duration > 60000 {
		return []string{"-re"}
	}
	return nil
}

func pauseEncoder(*os.Process, bool) {}
