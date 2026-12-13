//go:build darwin || freebsd || netbsd

package queue

import (
	"os"
	"syscall"
	"time"
)

func fileCreatedAt(_ *os.File, info os.FileInfo) *int64 {
	data, ok := info.Sys().(*syscall.Stat_t)
	if !ok || data.Birthtimespec == (syscall.Timespec{}) {
		return nil
	}
	ms := time.Unix(data.Birthtimespec.Unix()).UnixMilli()
	return &ms
}
