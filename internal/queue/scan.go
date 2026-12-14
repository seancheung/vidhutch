package queue

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode"
)

type discovery struct {
	relative       string
	size, modified int64
	created        *int64
}

type scanScope struct {
	includeSubfolders bool
	autoThumbnails    bool
	ignore            IgnorePatterns
	titles            TitleRules
	tags              TagExtraction
}

func videoFile(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".mp4", ".m4v", ".mov", ".qt", ".mkv", ".webm", ".avi", ".flv", ".f4v", ".wmv", ".asf",
		".m2ts", ".ts", ".mts", ".m2v", ".mpg", ".mpeg", ".vob", ".ogv", ".ogg", ".3gp", ".3g2",
		".rm", ".rmvb", ".mxf", ".dv", ".divx", ".mpe", ".h264", ".h265", ".hevc", ".av1", ".nut":
		return true
	}
	return false
}

func openRoot(dir string) (*os.Root, os.FileInfo, error) {
	before, err := os.Lstat(dir)
	if err != nil || !filepath.IsAbs(dir) || !before.IsDir() || before.Mode()&fs.ModeSymlink != 0 {
		return nil, nil, rootUnavailable
	}
	// Windows may grant traverse but not read access to ancestors of a
	// configured root. Check the opened directory's identity on both systems.
	if runtime.GOOS == "linux" {
		real, err := filepath.EvalSymlinks(dir)
		if err != nil || real != filepath.Clean(dir) {
			return nil, nil, rootUnavailable
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, nil, rootUnavailable
	}
	info, err := root.Stat(".")
	if err != nil || !os.SameFile(before, info) {
		root.Close()
		return nil, nil, rootUnavailable
	}
	return root, info, nil
}

// Walk through an open directory handle. Ignore symlinks and system folders.
// Any unreadable subtree makes reconciliation unsafe even if other files
// were discovered successfully.
func (scope scanScope) walk(ctx context.Context, dir string, visit func(discovery) error) (int, error) {
	root, before, err := openRoot(dir)
	if err != nil {
		return 1, err
	}
	defer root.Close()
	failures := 0
	err = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			failures++
			return nil
		}
		if name == "." || d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			if !scope.includeSubfolders || scope.ignore.ignores(name, true) {
				return fs.SkipDir
			}
			return nil
		}
		if !videoFile(name) || scope.ignore.ignores(name, false) {
			return nil
		}
		if strings.ContainsRune(name, '\\') || strings.IndexFunc(name, unicode.IsControl) >= 0 || !fs.ValidPath(name) {
			failures++
			return nil
		}
		info, err := d.Info()
		if err != nil {
			failures++
			return nil
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		return visit(discovery{
			relative: name, size: info.Size(), modified: info.ModTime().UnixMilli(),
			created: scanCreatedAt(root, name, info),
		})
	})
	if err != nil {
		return failures, err
	}
	after, err := os.Lstat(dir)
	if err != nil || !os.SameFile(before, after) {
		failures++
	}
	if failures > 0 {
		return failures, rootUnavailable
	}
	return 0, nil
}

// An empty scan needs confirmation only if a previously indexed file
// should still be visible under the rules used by this scan.
func (scope scanScope) expectedFiles(ctx context.Context, tx *sql.Tx, root int64) (bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT relative_path FROM media_files
		WHERE media_root_id=? AND status!='missing' AND (? OR instr(relative_path,'/')=0)`, root, scope.includeSubfolders)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var relative string
		if err := rows.Scan(&relative); err != nil {
			return false, err
		}
		if !scope.ignore.ignoresPath(relative, false) {
			return true, nil
		}
	}
	return false, rows.Err()
}

func (q *Queue) scan(ctx context.Context, j job) error {
	var root int64
	var dir string
	var scope scanScope
	err := q.db.QueryRow(`SELECT r.id,r.path,s.include_subfolders,s.ignore_patterns,s.title_rules,s.tag_extraction,
			s.thumbnail_settings IS NOT NULL
		FROM media_roots r JOIN scan_runs s ON s.media_root_id=r.id
		WHERE s.id=? AND s.status='running' AND r.enabled=1`, j.run).
		Scan(&root, &dir, &scope.includeSubfolders, &scope.ignore, &scope.titles, &scope.tags, &scope.autoThumbnails)
	if errors.Is(err, sql.ErrNoRows) {
		return rootUnavailable
	}
	if err != nil {
		return err
	}
	if root != j.root || !q.allowedFolder(dir) {
		return rootUnavailable
	}
	batch := make([]discovery, 0, 64)
	last := time.Now()
	flush := func(failures int) error {
		err := q.write(func(tx *sql.Tx) error {
			if err := j.check(tx); err != nil {
				return err
			}
			if current, err := q.folder(tx, root); err != nil || current != dir {
				return rootUnavailable
			}
			var added, changed int
			for _, item := range batch {
				if err := ctx.Err(); err != nil {
					return err
				}
				a, c, err := q.discover(tx, scope, j.run, root, item)
				if err != nil {
					return err
				}
				added += a
				changed += c
			}
			_, err := tx.Exec(`UPDATE scan_runs SET total_files=total_files+?,new_files=new_files+?,
				modified_files=modified_files+?,failed_files=failed_files+? WHERE id=?`, len(batch), added, changed, failures, j.run)
			return err
		})
		batch = batch[:0]
		last = time.Now()
		q.signal()
		return err
	}
	found := false
	failures, walkErr := scope.walk(ctx, dir, func(d discovery) error {
		found = true
		batch = append(batch, d)
		if len(batch) == cap(batch) || time.Since(last) > 300*time.Millisecond {
			return flush(0)
		}
		return nil
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if len(batch) > 0 || failures > 0 {
		if err = flush(failures); err != nil {
			return err
		}
	}
	if walkErr != nil {
		return walkErr
	}
	return q.publish(ctx, j, func(tx *sql.Tx) error {
		if !found {
			expected, err := scope.expectedFiles(ctx, tx, root)
			if err != nil {
				return err
			}
			if expected {
				_, err = tx.Exec("UPDATE scan_runs SET status='awaiting_confirmation' WHERE id=?", j.run)
				return err
			}
		}
		return q.reconcile(tx, root, j.run, dir)
	})
}

func (q *Queue) discover(tx *sql.Tx, scope scanScope, run, root int64, d discovery) (added, changed int, err error) {
	name := path.Base(d.relative)
	ext := path.Ext(name)
	var file, size, modified int64
	var status string
	err = tx.QueryRow(`SELECT id,size_bytes,modified_at,status FROM media_files
		WHERE media_root_id=? AND relative_path=?`, root, d.relative).Scan(&file, &size, &modified, &status)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		err = tx.QueryRow(`INSERT INTO media_files(media_root_id,relative_path,filename,extension,
			size_bytes,created_at,modified_at,last_seen_scan_id) VALUES(?,?,?,?,?,?,?,?) RETURNING id`,
			root, d.relative, name, strings.ToLower(ext[1:]), d.size, d.created, d.modified, run).Scan(&file)
		if err != nil {
			return 0, 0, err
		}
		added = 1
	case err != nil:
		return 0, 0, err
	default:
		if status != "missing" && size == d.size && modified == d.modified {
			_, err = tx.Exec("UPDATE media_files SET last_seen_scan_id=?,created_at=? WHERE id=?", run, d.created, file)
			if err != nil || !scope.autoThumbnails {
				return 0, 0, err
			}
			switch status {
			case "ready":
				err = q.EnqueueAutoThumbnail(tx, run, file)
			case "pending":
				// A previous scan or a manual probe may still be analyzing this file.
				// Reuse it and let its successful commit trigger the thumbnail.
				_, err = tx.Exec(`UPDATE jobs SET scan_run_id=? WHERE media_file_id=?
					AND type='probe' AND status IN ('queued','running')`, run, file)
			}
			return 0, 0, err
		}
		if _, err = tx.Exec("UPDATE media_files SET last_seen_scan_id=? WHERE id=?", run, file); err != nil {
			return 0, 0, err
		}
		if err = resetSource(tx, file, d.size, d.modified, d.created); err != nil {
			return 0, 0, err
		}
		changed = 1
	}
	// A restored old path may have no video after an explicit relink.
	title, tags := scope.titles.Extract(name, &scope.tags)
	stamp := now()
	var video int64
	err = tx.QueryRow(`INSERT INTO videos(media_file_id,title,created_at,updated_at)
		VALUES(?,?,?,?) ON CONFLICT(media_file_id) DO NOTHING RETURNING id`, file, title, stamp, stamp).Scan(&video)
	if err == nil {
		if err = AddVideoTags(tx, video, tags); err != nil {
			return 0, 0, err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return 0, 0, err
	}
	_, err = enqueueProbe(tx, file, run)
	return added, changed, err
}

func (q *Queue) reconcile(tx *sql.Tx, root, run int64, dir string) error {
	if current, err := q.folder(tx, root); err != nil || current != dir {
		return rootUnavailable
	}
	stamp := now()
	result, err := tx.Exec(`UPDATE media_files SET status='missing' WHERE media_root_id=?
		AND last_seen_scan_id IS NOT ? AND status!='missing'`, root, run)
	if err != nil {
		return err
	}
	missing, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if missing > 0 {
		if _, err = tx.Exec(`UPDATE jobs SET status='cancelled',finished_at=?,error_message='file_unavailable'
			WHERE status IN ('queued','running') AND media_file_id IN
			(SELECT id FROM media_files WHERE media_root_id=? AND status='missing')`, stamp, root); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(`UPDATE scan_runs SET status='completed',finished_at=?,missing_files=? WHERE id=?`, stamp, missing, run); err != nil {
		return err
	}
	_, err = tx.Exec("UPDATE media_roots SET last_scanned_at=? WHERE id=?", stamp, root)
	return err
}

// Confirm rechecks an empty root before marking anything missing. A remounted
// directory with videos needs a new scan, even if the old prompt is still open.
func (q *Queue) Confirm(run int64, accept bool) error {
	var root int64
	var dir, status string
	var scope scanScope
	err := q.db.QueryRow(`SELECT r.id,r.path,s.status,s.include_subfolders,s.ignore_patterns FROM media_roots r JOIN scan_runs s ON s.media_root_id=r.id
		WHERE s.id=?`, run).Scan(&root, &dir, &status, &scope.includeSubfolders, &scope.ignore)
	if err != nil {
		return err
	}
	if status != "awaiting_confirmation" {
		return conflict
	}
	if accept {
		if current, err := q.folder(q.db, root); err != nil || current != dir {
			return rootUnavailable
		}
		if _, err = scope.walk(context.Background(), dir, func(discovery) error { return conflict }); err != nil {
			return err
		}
	}
	err = q.write(func(tx *sql.Tx) error {
		if err := tx.QueryRow("SELECT status FROM scan_runs WHERE id=?", run).Scan(&status); err != nil {
			return err
		}
		if status != "awaiting_confirmation" {
			return conflict
		}
		if accept {
			return q.reconcile(tx, root, run, dir)
		}
		_, err := tx.Exec("UPDATE scan_runs SET status='cancelled',finished_at=? WHERE id=?", now(), run)
		return err
	})
	if err == nil {
		q.signal()
	}
	return err
}
