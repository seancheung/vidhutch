//go:build !linux

package queue

import "os"

// On these platforms the directory entry already contains the available times.
func scanCreatedAt(_ *os.Root, _ string, info os.FileInfo) *int64 {
	return fileCreatedAt(nil, info)
}
