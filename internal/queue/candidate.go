package queue

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

const invalidPath problem = "invalid_request"

// Use raw slash-separated names, never cleaned paths. Cleaning first would
// silently turn traversal or a malformed request into another selection.
func (patterns IgnorePatterns) selectable(relative string, dir bool) bool {
	if relative == "." || !fs.ValidPath(relative) || strings.ContainsRune(relative, '\\') ||
		strings.IndexFunc(relative, unicode.IsControl) >= 0 || len(relative) > 1 && relative[1] == ':' {
		return false
	}
	_, err := filepath.Localize(relative)
	return err == nil && !patterns.ignoresPath(relative, dir)
}

// Match each name as the scanner would store it. On a case-insensitive
// filesystem an alternate spelling of an indexed path can open the same
// file but miss the database's case-sensitive uniqueness constraint.
func selectedPath(root *os.Root, relative string) error {
	parent := "."
	for _, part := range strings.Split(relative, "/") {
		dir, err := root.Open(parent)
		if err != nil {
			return fileUnavailable
		}
		found := false
		for !found && err == nil {
			var names []string
			names, err = dir.Readdirnames(128)
			found = slices.Contains(names, part)
		}
		dir.Close()
		if !found {
			return fileUnavailable
		}
		parent = filepath.Join(parent, part)
		info, err := root.Lstat(parent)
		if err != nil || info.Mode()&fs.ModeSymlink != 0 || !info.IsDir() && !info.Mode().IsRegular() {
			return fileUnavailable
		}
	}
	return nil
}

// ValidateDirectory checks the exact selected path under its configured
// mount. Read at most one entry from the target to verify listing access.
// An empty relative path selects the mount itself.
func ValidateDirectory(mount, relative string) error {
	if relative != "" && !IgnorePatterns(nil).selectable(relative, true) {
		return invalidPath
	}
	root, _, err := openRoot(mount)
	if err != nil {
		return err
	}
	defer root.Close()
	name := "."
	if relative != "" {
		if err := selectedPath(root, relative); err != nil {
			return err
		}
		name = filepath.FromSlash(relative)
	}
	dir, err := root.Open(name)
	if err != nil {
		return rootUnavailable
	}
	defer dir.Close()
	info, err := dir.Stat()
	if err != nil || !info.IsDir() {
		return rootUnavailable
	}
	if _, err = dir.Readdirnames(1); err != nil && !errors.Is(err, io.EOF) {
		return rootUnavailable
	}
	return nil
}

// Browse reads one level only. As in the scanner, ignore links and special
// entries, including links pointing to another directory in the same root.
func Browse(dir, relative string, patterns IgnorePatterns) ([]string, []string, error) {
	if relative != "" && !patterns.selectable(relative, true) {
		return nil, nil, invalidPath
	}
	root, _, err := openRoot(dir)
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	current := "."
	if relative != "" {
		if err := selectedPath(root, relative); err != nil {
			return nil, nil, err
		}
		current = relative
	}
	entries, err := fs.ReadDir(root.FS(), current)
	if err != nil {
		return nil, nil, rootUnavailable
	}
	directories, files := []string{}, []string{}
	for _, entry := range entries {
		name := entry.Name()
		if entry.Type()&fs.ModeSymlink != 0 || !patterns.selectable(path.Join(relative, name), entry.IsDir()) {
			continue
		}
		if entry.IsDir() {
			directories = append(directories, name)
			continue
		}
		if videoFile(name) {
			if info, err := entry.Info(); err == nil && info.Mode().IsRegular() {
				files = append(files, name)
			}
		}
	}
	return directories, files, nil
}

type Candidate struct {
	Target   *int64 `json:"target_id"`
	Relative string `json:"relative_path"`
	Size     int64  `json:"size_bytes"`
	Modified int64  `json:"modified_at"`
	Duration *int64 `json:"duration_ms"`
}

func (q *Queue) candidateFolder(db rowQuery, root int64) (string, IgnorePatterns, error) {
	var dir string
	var enabled, includeSubfolders bool
	var patterns IgnorePatterns
	if err := db.QueryRow(`SELECT r.path,r.enabled,r.include_subfolders,l.ignore_patterns FROM media_roots r
		JOIN media_libraries l ON l.id=r.library_id WHERE r.id=?`, root).Scan(&dir, &enabled, &includeSubfolders, &patterns); err != nil {
		return "", nil, err
	}
	if !enabled || !q.allowedFolder(dir) {
		return "", nil, rootUnavailable
	}
	if !includeSubfolders {
		// Excluding every directory also rejects direct selections beneath it.
		patterns = append(patterns, "*/")
	}
	return dir, patterns, nil
}

func (q *Queue) BrowseRoot(root int64, relative string) ([]string, []string, error) {
	dir, patterns, err := q.candidateFolder(q.db, root)
	if err != nil {
		return nil, nil, err
	}
	return Browse(dir, relative, patterns)
}

func (q *Queue) candidateDir(db rowQuery, root int64, relative string) (string, error) {
	dir, patterns, err := q.candidateFolder(db, root)
	if err != nil {
		return "", err
	}
	if !patterns.selectable(relative, false) || !videoFile(relative) {
		return "", invalidPath
	}
	return dir, nil
}

func (q *Queue) candidateSource(id int64, relative string) (*source, error) {
	dir, err := q.candidateDir(q.db, id, relative)
	if err != nil {
		return nil, err
	}
	root, _, err := openRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if err = selectedPath(root, relative); err != nil {
		return nil, err
	}
	f, info, err := openSource(dir, relative)
	if err != nil {
		return nil, err
	}
	return &source{dir: dir, relative: relative, file: f, info: info}, nil
}

// Preview checks the actual file and probes only the selected unindexed
// candidate. It creates no file record, scan, job, or temporary thumbnail.
func (q *Queue) Preview(ctx context.Context, root int64, relative string) (Candidate, error) {
	var c Candidate
	s, err := q.candidateSource(root, relative)
	if err != nil {
		return c, err
	}
	defer s.file.Close()
	c.Relative, c.Size, c.Modified = relative, s.info.Size(), s.info.ModTime().UnixMilli()
	err = q.db.QueryRowContext(ctx, `SELECT v.id,CASE WHEN f.size_bytes=? AND f.modified_at=? THEN f.duration_ms END
        FROM media_files f JOIN videos v ON v.media_file_id=f.id
        WHERE f.media_root_id=? AND f.relative_path=?`, c.Size, c.Modified, root, relative).Scan(&c.Target, &c.Duration)
	if err == nil {
		return c, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return c, err
	}
	entries := "format=duration:stream=codec_type,codec_name,width,height,duration:stream_disposition=default,attached_pic"
	data, err := s.run(ctx, "ffprobe", []string{"-show_entries", entries, "-of", "json"}, nil, probeFailed)
	if err != nil {
		return c, err
	}
	var m metadata
	if json.Unmarshal(data, &m) != nil {
		return c, probeFailed
	}
	_, duration, err := m.primary()
	if err != nil {
		return c, err
	}
	if duration > 0 {
		c.Duration = &duration
	}
	// A probe can outlive a folder edit. Discard previews for a path
	// that is no longer selectable by the time the media tool exits.
	if current, err := q.candidateDir(q.db, root, relative); err != nil || current != s.dir {
		return Candidate{}, rootUnavailable
	}
	return c, s.verify()
}

type Binding struct {
	Root     int64  `json:"root_id"`
	Relative string `json:"relative_path"`
	Revision int64  `json:"revision"`
	Version  string `json:"version"`
	Size     *int64 `json:"size_bytes"`
	Modified *int64 `json:"modified_at"`
}

// Bind preserves the old video and its edits. The unique file slot is taken
// only if no video already owns it. A concurrent import must go through the
// normal merge preview so its edits are never overwritten.
func (q *Queue) Bind(ctx context.Context, video int64, b Binding) error {
	if b.Size == nil || *b.Size < 0 || b.Modified == nil || b.Version == "" || b.Revision <= 0 {
		return invalidPath
	}
	s, err := q.candidateSource(b.Root, b.Relative)
	if err != nil {
		return err
	}
	defer s.file.Close()
	if s.info.Size() != *b.Size || s.info.ModTime().UnixMilli() != *b.Modified {
		return sourceChanged
	}
	created := fileCreatedAt(s.file, s.info)
	var previous string
	err = q.write(func(tx *sql.Tx) error {
		if current, err := q.candidateDir(tx, b.Root, b.Relative); err != nil || current != s.dir {
			return rootUnavailable
		}
		var valid bool
		err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM videos v JOIN media_files old ON old.id=v.media_file_id
            WHERE v.id=? AND v.updated_at=? AND old.status='missing' AND old.source_version=?)`,
			video, b.Revision, b.Version).Scan(&valid)
		if err != nil {
			return err
		}
		if !valid {
			return conflict
		}
		var file int64
		var owner sql.NullInt64
		err = tx.QueryRow(`SELECT f.id,v.id FROM media_files f LEFT JOIN videos v ON v.media_file_id=f.id
            WHERE f.media_root_id=? AND f.relative_path=?`, b.Root, b.Relative).Scan(&file, &owner)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			name := path.Base(b.Relative)
			err = tx.QueryRow(`INSERT INTO media_files(media_root_id,relative_path,filename,extension,size_bytes,created_at,modified_at)
                VALUES(?,?,?,?,?,?,?) RETURNING id`, b.Root, b.Relative, name, strings.ToLower(path.Ext(name)[1:]), *b.Size, created, *b.Modified).Scan(&file)
		case err != nil:
			return err
		case owner.Valid:
			return conflict
		default:
			err = resetSource(tx, file, *b.Size, *b.Modified, created)
		}
		if err != nil {
			return err
		}
		// If discovery already passed this folder, its reconciliation must
		// not mark the newly verified file missing at the end of that scan.
		if _, err = tx.Exec(`UPDATE media_files SET last_seen_scan_id=(SELECT id FROM scan_runs
            WHERE media_root_id=? AND status='running') WHERE id=?`, b.Root, file); err != nil {
			return err
		}
		previous, err = q.RelinkThumbnail(tx, video, 0)
		if err != nil {
			return err
		}
		if _, err = tx.Exec("UPDATE videos SET media_file_id=?,updated_at=max(updated_at+1,?) WHERE id=?", file, now(), video); err != nil {
			return err
		}
		if _, err = enqueueRelinkProbe(tx, file); err != nil {
			return err
		}
		if err = s.verify(); err != nil {
			return err
		}
		return ctx.Err()
	})
	if err == nil {
		q.RemoveThumbnail(previous)
		q.signal()
	}
	return err
}
