package queue

import (
	"os"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// O_PATH lets statx use a handle within the scan root without reading the video.
func scanCreatedAt(root *os.Root, name string, info os.FileInfo) *int64 {
	f, err := root.OpenFile(name, unix.O_PATH|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil
	}
	defer f.Close()
	return fileCreatedAt(f, info)
}

func fileCreatedAt(f *os.File, info os.FileInfo) *int64 {
	// Unix ctime records metadata changes. Only use an actual birth time.
	var stat unix.Statx_t
	err := unix.Statx(int(f.Fd()), "", unix.AT_EMPTY_PATH, unix.STATX_BTIME|unix.STATX_INO, &stat)
	if err != nil || stat.Mask&unix.STATX_BTIME == 0 {
		return nil
	}
	if original, ok := info.Sys().(*syscall.Stat_t); ok && stat.Mask&unix.STATX_INO != 0 && stat.Ino != original.Ino {
		return nil // The file changed between directory enumeration and open.
	}
	ms := time.Unix(stat.Btime.Sec, int64(stat.Btime.Nsec)).UnixMilli()
	return &ms
}
