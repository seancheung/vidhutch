//go:build !linux && !windows && !darwin && !freebsd && !netbsd

package queue

import "os"

func fileCreatedAt(_ *os.File, _ os.FileInfo) *int64 {
	return nil
}
