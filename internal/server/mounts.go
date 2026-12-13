package server

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"

	"vidhutch/internal/queue"
)

func (s *Server) configured(path string) bool {
	for _, mount := range s.mounts {
		if inside(mount, path) {
			return true
		}
	}
	return false
}

// Check again on every use. A configured path can disappear or be replaced
// by a symlink after startup. An empty, readable directory is still available.
func (s *Server) allowedFolder(path string) bool {
	if !s.configured(path) || path != filepath.Clean(path) {
		return false
	}
	if runtime.GOOS == "windows" {
		for parent := path; s.configured(parent); parent = filepath.Dir(parent) {
			info, err := os.Lstat(parent)
			if err != nil || info.Mode()&os.ModeSymlink != 0 {
				return false
			}
			if parent == filepath.Dir(parent) {
				break
			}
		}
	}
	return queue.ValidateDirectory(path, "") == nil
}

func (s *Server) mountList(r *http.Request) (any, error) {
	out := make([]object, 0, len(s.mounts))
	for i, path := range s.mounts {
		out = append(out, object{"id": i + 1, "path": path, "available": s.allowedFolder(path)})
	}
	return out, nil
}

func (s *Server) mount(id int64) (string, error) {
	if id < 1 || id > int64(len(s.mounts)) {
		return "", fault("invalid_path")
	}
	path := s.mounts[id-1]
	if !s.allowedFolder(path) {
		return "", fault("root_unavailable")
	}
	return path, nil
}

func (s *Server) mountBrowse(r *http.Request) (any, error) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(q) > 0 && (len(q) != 1 || len(q["dir"]) != 1) {
		return nil, invalid
	}
	mount, err := s.mount(id(r))
	if err != nil {
		return nil, err
	}
	dirs, _, err := queue.Browse(mount, q.Get("dir"), nil)
	if err != nil {
		return nil, fault("invalid_path")
	}
	return object{"directories": dirs}, nil
}

func (s *Server) folderPath(mountID int64, relative string) (string, error) {
	mount, err := s.mount(mountID)
	if err != nil {
		return "", err
	}
	if err := queue.ValidateDirectory(mount, relative); err != nil {
		return "", fault("invalid_path")
	}
	path := filepath.Join(mount, filepath.FromSlash(relative))
	if !inside(mount, path) || !s.allowedFolder(path) {
		return "", fault("invalid_path")
	}
	return path, nil
}
