package server

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"vidhutch/internal/imagefile"
	"vidhutch/internal/playback"
	"vidhutch/launcher/share"
)

func samePath(a, b string) bool {
	return a == b || runtime.GOOS == "windows" && strings.EqualFold(a, b)
}
func inside(a, b string) bool {
	rel, err := filepath.Rel(a, b)
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}
func validatePaths(opt Options) ([]string, error) {
	// No write destination may be inside a source, even before startup creates it.
	all := append([]string{opt.Data, opt.Cache}, opt.Mounts...)
	for i, dir := range all {
		if dir == "" || i > 1 && !filepath.IsAbs(dir) {
			return nil, fmt.Errorf("expected an absolute media path: %q", dir)
		}
		abs, err := filepath.Abs(dir)
		if err != nil {
			return nil, err
		}
		for p := abs; ; p = filepath.Dir(p) {
			real, err := filepath.EvalSymlinks(p)
			if err == nil {
				if !samePath(real, p) {
					return nil, fmt.Errorf("unexpected symlink: %s", p)
				}
				break
			}
			if filepath.Dir(p) == p || !errors.Is(err, fs.ErrNotExist) {
				break
			}
		}
		for _, prev := range all[:i] {
			if inside(abs, prev) || inside(prev, abs) {
				return nil, fmt.Errorf("overlapping directories %q and %q", prev, abs)
			}
		}
		all[i] = abs
	}
	return all[2:], nil
}

func (s *Server) roots(r *http.Request) (any, error) {
	return s.folders(s.db, 0)
}

func (s *Server) folders(q queryer, library int64) ([]object, error) {
	rows, err := list(q, `SELECT r.id,r.library_id,r.name,r.path mount_path,r.external_playback_prefix,r.enabled bool_enabled,
  r.include_subfolders bool_include_subfolders,r.last_scanned_at,
  (SELECT COUNT(*) FROM media_files f JOIN videos v ON v.media_file_id=f.id WHERE f.media_root_id=r.id) video_count,
  (SELECT COUNT(*) FROM media_files f JOIN videos v ON v.media_file_id=f.id WHERE f.media_root_id=r.id AND f.status='missing') missing,
  (SELECT json_object('id',id,'status',status,'total_files',total_files,'new_files',new_files,'modified_files',modified_files,
  'missing_files',missing_files,'failed_files',failed_files) FROM scan_runs WHERE media_root_id=r.id
  AND EXISTS (SELECT 1 FROM jobs WHERE scan_run_id=scan_runs.id AND type='scan') ORDER BY id DESC LIMIT 1) json_scan
  FROM media_roots r WHERE ?=0 OR r.library_id=? ORDER BY r.id`, library, library)
	for _, row := range rows {
		path := row["mount_path"].(string)

		row["available"] = s.allowedFolder(path)
	}
	return rows, err
}
func (s *Server) preview(r *http.Request) (any, error) {
	var in struct{ Prefix string }
	if body(r, &in) != nil {
		return nil, invalid
	}
	p, err := share.Join(strings.TrimSpace(in.Prefix), "clips/A #1%.mkv")
	if err != nil {
		return nil, fault("invalid_prefix")
	}
	return object{"url": p}, nil
}

type original struct {
	playback.Source
	rootID        int64
	dir, relative string
	prefix        *string
}

func (s *Server) original(vid int64) (original, error) {
	var o original
	var size, mtime int64
	err := s.db.QueryRow(`SELECT r.id,r.path,f.relative_path,r.external_playback_prefix,f.source_version,
 coalesce(f.duration_ms,0),coalesce(f.width,0),coalesce(f.height,0),f.size_bytes,f.modified_at`+videoFrom+` WHERE v.id=? AND f.status!='missing' AND r.enabled`, vid).
		Scan(&o.rootID, &o.dir, &o.relative, &o.prefix, &o.Version, &o.DurationMS, &o.Width, &o.Height, &size, &mtime)
	if err != nil || !s.allowedFolder(o.dir) || !fs.ValidPath(o.relative) || strings.Contains(o.relative, "\\") {
		return o, fault("file_missing")
	}
	o.Path = filepath.Join(o.dir, filepath.FromSlash(o.relative))
	if !inside(o.dir, o.Path) {
		return o, fault("file_missing")
	}
	for p := o.Path; ; p = filepath.Dir(p) {
		entry, err := os.Lstat(p)
		if err != nil || entry.Mode()&os.ModeSymlink != 0 {
			return o, fault("file_missing")
		}
		if samePath(p, o.dir) {
			break
		}
	}
	fi, err := os.Stat(o.Path)
	if err != nil || !fi.Mode().IsRegular() {
		return o, fault("file_missing")
	}
	if fi.Size() != size || fi.ModTime().UnixMilli() != mtime {
		return o, fault("source_changed")
	}
	return o, nil
}
func (s *Server) source(vid int64) (playback.Source, error) {
	o, err := s.original(vid)
	if err != nil {
		return playback.Source{}, err
	}
	o.VideoIndex, o.AudioIndex = -1, -1
	o.RootDir, o.RelativePath = o.dir, o.relative
	rows, err := list(s.db, `SELECT m.type,m.stream_index,m.codec FROM media_streams m JOIN media_files f ON f.id=m.media_file_id
 JOIN videos v ON v.media_file_id=f.id WHERE v.id=? AND f.source_version=? ORDER BY m.is_default DESC,m.stream_index`, vid, o.Version)
	if err != nil {
		return playback.Source{}, err
	}
	for _, row := range rows {
		index, codec := int(row["stream_index"].(int64)), row["codec"].(string)
		if row["type"] == "video" && o.VideoIndex < 0 {
			o.VideoIndex = index
			o.VideoCodec = codec
		}
		if row["type"] == "audio" && o.AudioIndex < 0 {
			o.AudioIndex = index
			o.AudioCodec = codec
		}
	}
	return o.Source, nil
}

func (s *Server) file(w http.ResponseWriter, r *http.Request) {
	o, err := s.original(id(r))
	if err != nil {
		failure(w, err)
		return
	}
	if version := r.URL.Query().Get("v"); version != "" && version != o.Version {
		failure(w, fault("source_changed"))
		return
	}
	f, err := os.OpenInRoot(o.dir, filepath.FromSlash(o.relative))
	if err != nil {
		failure(w, fault("file_missing"))
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		failure(w, fault("file_missing"))
		return
	}
	if r.Method == "GET" {
		defer s.player.Hold()()
	}
	w.Header().Set("ETag", strconv.Quote(o.Version))
	w.Header().Set("Accept-Ranges", "bytes")
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}
func (s *Server) thumbnail(w http.ResponseWriter, r *http.Request) {
	var path string
	if err := s.db.QueryRow("SELECT t.path"+videoFrom+" WHERE v.id=? AND t.id IS NOT NULL", id(r)).Scan(&path); err != nil {
		failure(w, err)
		return
	}
	serveImageFile(w, r, s.thumbs, path)
}

func serveImageFile(w http.ResponseWriter, r *http.Request, dir, name string) {
	if !imagefile.ValidName(name) {
		http.NotFound(w, r)
		return
	}
	f, err := os.OpenInRoot(dir, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "private, no-cache")
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}

func (s *Server) markerThumbnail(w http.ResponseWriter, r *http.Request) {
	var path string
	err := s.db.QueryRowContext(r.Context(), `SELECT mt.path FROM markers m
		JOIN marker_thumbnails mt ON mt.marker_id=m.id
		WHERE m.video_id=? AND m.id=?`, id(r), number(r.PathValue("marker"))).Scan(&path)
	if err != nil {
		failure(w, err)
		return
	}
	serveImageFile(w, r, s.markerThumbs, path)
}

func (s *Server) external(r *http.Request) (any, error) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(q) != 1 {
		return nil, invalid
	}
	var start int64
	o, err := s.original(id(r))
	if err != nil {
		return nil, err
	}
	switch {
	case len(q["marker_id"]) == 1:
		mid := number(q.Get("marker_id"))
		if mid == 0 || s.db.QueryRow("SELECT position_ms FROM markers m JOIN videos v ON v.id=m.video_id JOIN media_files f ON f.id=v.media_file_id WHERE m.id=? AND v.id=? AND f.source_version=?", mid, id(r), o.Version).Scan(&start) != nil {
			return nil, fault("invalid_marker")
		}
	case len(q["start_ms"]) == 1:
		raw := q.Get("start_ms")
		start = number(raw)
		if start == 0 && raw != "0" {
			return nil, invalid
		}
	default:
		return nil, invalid
	}
	if (start > 0 || q.Has("marker_id")) && start >= o.DurationMS {
		return nil, fault("out_of_range")
	}
	s.player.Hold()()
	return object{"start_ms": start, "media_root_id": o.rootID, "relative_path": o.relative, "external_playback_prefix": o.prefix}, nil
}
