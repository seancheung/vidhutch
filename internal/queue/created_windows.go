package queue

import (
	"os"
	"syscall"
	"time"
)

func fileCreatedAt(_ *os.File, info os.FileInfo) *int64 {
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	if !ok || data.CreationTime == (syscall.Filetime{}) {
		return nil
	}
	ms := time.Unix(0, data.CreationTime.Nanoseconds()).UnixMilli()
	return &ms
}
