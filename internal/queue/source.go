package queue

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"vidhutch/internal/media"
)

// openSource is shared by probing, frame extraction, and manual refreshes.
// Root.Open prevents traversal through links outside the media mount. Reject
// internal links as well to keep the same rules as the directory walker.
func openSource(dir, relative string) (*os.File, os.FileInfo, error) {
	local, err := filepath.Localize(relative)
	if err != nil || strings.ContainsRune(relative, '\\') || !videoFile(relative) {
		return nil, nil, fileUnavailable
	}
	root, _, err := openRoot(dir)
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	var path string
	for _, part := range strings.Split(relative, "/") {
		path = filepath.Join(path, part)
		info, err := root.Lstat(path)
		if err != nil || info.Mode()&fs.ModeSymlink != 0 || (!info.IsDir() && !info.Mode().IsRegular()) {
			return nil, nil, fileUnavailable
		}
	}
	f, err := root.Open(local)
	if err != nil {
		return nil, nil, fileUnavailable
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		f.Close()
		return nil, nil, fileUnavailable
	}
	return f, info, nil
}

type source struct {
	dir, relative   string
	file            *os.File
	info            os.FileInfo
	video, duration int64
	stream          int
}

func (q *Queue) input(j job) (*source, error) {
	s := new(source)
	var size, modified int64
	var enabled, valid bool
	err := q.db.QueryRow(`SELECT r.path,f.relative_path,f.size_bytes,f.modified_at,r.enabled,
        f.status!='missing' AND f.source_version=?, v.id,coalesce(f.duration_ms,0),
        coalesce((SELECT stream_index FROM media_streams WHERE media_file_id=f.id AND type='video'
                  ORDER BY is_default DESC,stream_index LIMIT 1),-1)
        FROM media_files f JOIN media_roots r ON r.id=f.media_root_id
        JOIN videos v ON v.media_file_id=f.id JOIN jobs j ON j.media_file_id=f.id
		WHERE f.id=? AND j.id=? AND j.status='running' AND j.attempts=?`, j.version, j.file, j.id, j.attempt).
		Scan(&s.dir, &s.relative, &size, &modified, &enabled, &valid, &s.video, &s.duration, &s.stream)
	if err != nil {
		return nil, err
	}
	if !enabled || !q.allowedFolder(s.dir) {
		return nil, rootUnavailable
	}
	if !valid {
		return nil, sourceChanged
	}
	s.file, s.info, err = openSource(s.dir, s.relative)
	if err != nil {
		return nil, err
	}
	if size != s.info.Size() || modified != s.info.ModTime().UnixMilli() {
		s.file.Close()
		return nil, sourceChanged
	}
	return s, nil
}

func (s *source) verify() error {
	f, current, err := openSource(s.dir, s.relative)
	if err != nil {
		return err
	}
	f.Close()
	if !os.SameFile(s.info, current) || s.info.Size() != current.Size() || !s.info.ModTime().Equal(current.ModTime()) {
		return sourceChanged
	}
	return nil
}

// The Linux service passes the already validated file handle to
// both tools, so a later rename cannot redirect an individual frame read.
func (s *source) run(ctx context.Context, tool string, opts, output []string, failure problem) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	name := filepath.Join(s.dir, filepath.FromSlash(s.relative))
	if runtime.GOOS == "linux" {
		name = "/proc/self/fd/3"
	}
	args := []string{"-v", "error", "-protocol_whitelist", "file", "-format_whitelist", media.Demuxers}
	args = append(args, opts...)
	args = append(args, "-i", name)
	args = append(args, output...)
	cmd := exec.CommandContext(ctx, tool, args...)
	if runtime.GOOS == "linux" {
		cmd.ExtraFiles = []*os.File{s.file}
	}
	return toolOutput(ctx, cmd, failure)
}

var noToolOutput = errors.New("no output")

// A decoder may report damage even with a zero exit status and no frame.
// Drain stderr separately from the binary output and bound noisy diagnostics.
type toolDiagnostics struct{ data []byte }

func (d *toolDiagnostics) Write(p []byte) (int, error) {
	const limit = 64 << 10
	const omission = "\n[stderr truncated]\n"
	d.data = append(d.data, p...)
	if len(d.data) > limit {
		// Preserve both the first decoder error and the final cause of exit.
		copy(d.data[limit/2:], d.data[len(d.data)-limit/2:])
		d.data = d.data[:limit]
		copy(d.data[limit/2:], omission)
	}
	return len(p), nil
}

func toolOutput(ctx context.Context, cmd *exec.Cmd, failure problem) ([]byte, error) {
	var stderr toolDiagnostics
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if ctx.Err() != nil {
		err = ctx.Err()
	} else if err == nil && len(data) != 0 {
		return data, nil
	} else if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) {
		failure = toolMissing
	}
	detail := strings.TrimSpace(string(stderr.data))
	tool := filepath.Base(cmd.Args[0])
	if err == nil {
		if detail != "" {
			return nil, fmt.Errorf("%w: %s: no output\n%s", failure, tool, detail)
		}
		return nil, fmt.Errorf("%w: %s: %w", failure, tool, noToolOutput)
	}
	if detail != "" {
		detail = "\n" + detail
	}
	return nil, fmt.Errorf("%w: %s: %w%s", failure, tool, err, detail)
}
