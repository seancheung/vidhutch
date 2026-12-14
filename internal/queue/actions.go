package queue

import (
	"database/sql"
	"encoding/json"
	"errors"
)

func (q *Queue) Scan(rootID int64) (int64, error) {
	if rootID <= 0 {
		return 0, problem("invalid_request")
	}
	ids, err := q.ScanScope(0, rootID)
	if err != nil {
		return 0, err
	}
	return ids[0], nil
}

func enqueueScan(tx *sql.Tx, root int64) (int64, error) {
	var id int64
	err := tx.QueryRow(`SELECT j.id FROM scan_runs r JOIN jobs j ON j.scan_run_id=r.id AND j.type='scan'
		WHERE r.media_root_id=? AND r.status IN ('queued','running','awaiting_confirmation')`, root).Scan(&id)
	if !errors.Is(err, sql.ErrNoRows) {
		return id, err
	}
	var run int64
	// Snapshot the folder scope and library rules at submission.
	if err = tx.QueryRow(`INSERT INTO scan_runs(media_root_id,include_subfolders,ignore_patterns,title_rules,tag_extraction,thumbnail_settings)
		SELECT r.id,r.include_subfolders,l.ignore_patterns,l.title_rules,l.tag_extraction,
			CASE WHEN l.thumbnail_mode='auto' THEN l.thumbnail_settings END FROM media_roots r
		JOIN media_libraries l ON l.id=r.library_id WHERE r.id=? RETURNING id`, root).Scan(&run); err != nil {
		return 0, err
	}
	err = tx.QueryRow(`INSERT INTO jobs(type,scan_run_id,priority,created_at) VALUES('scan',?,100,?) RETURNING id`, run, now()).Scan(&id)
	return id, err
}

func (q *Queue) Cancel(id int64) error {
	err := q.write(func(tx *sql.Tx) error {
		var run int64
		var kind, status string
		err := tx.QueryRow(`SELECT type,status,coalesce(scan_run_id,0) FROM jobs WHERE id=?`, id).Scan(&kind, &status, &run)
		if err != nil {
			return err
		}
		if status != "queued" && status != "running" {
			return conflict
		}
		stamp := now()
		if kind == "scan" {
			if _, err = tx.Exec(`UPDATE scan_runs SET status='cancelled',finished_at=? WHERE id=?`, stamp, run); err != nil {
				return err
			}
		} else if kind == "probe" {
			// A cancelled probe is no longer processing. Keep the job's
			// cancelled state and let an explicit retry restore pending.
			if _, err = tx.Exec(`UPDATE media_files SET status='failed' WHERE status='pending'
				AND (id,source_version)=(SELECT media_file_id,source_version FROM jobs WHERE id=?)`, id); err != nil {
				return err
			}
		}
		_, err = tx.Exec(`UPDATE jobs SET status='cancelled',finished_at=? WHERE id=?`, stamp, id)
		return err
	})
	if err == nil {
		q.mu.Lock()
		for running, cancel := range q.active {
			if running.id == id {
				cancel(nil)
			}
		}
		q.mu.Unlock()
		q.signal()
	}
	return err
}

// CancelQueued shares a write transaction with all related state changes.
// Claims serialize with this transaction, so running workers keep their jobs.
func (q *Queue) CancelQueued() error {
	err := q.write(func(tx *sql.Tx) error {
		stamp := now()
		// A queued probe may reference a completed or still running scan.
		if _, err := tx.Exec(`UPDATE scan_runs SET status='cancelled',finished_at=?
			WHERE status='queued' AND id IN
				(SELECT scan_run_id FROM jobs WHERE type='scan' AND status='queued')`, stamp); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE media_files SET status='failed' WHERE status='pending'
			AND (id,source_version) IN
				(SELECT media_file_id,source_version FROM jobs WHERE type='probe' AND status='queued')`); err != nil {
			return err
		}
		_, err := tx.Exec("UPDATE jobs SET status='cancelled',finished_at=? WHERE status='queued'", stamp)
		return err
	})
	if err == nil {
		q.signal()
	}
	return err
}

func (q *Queue) Retry(id int64) (int64, error) {
	var next int64
	err := q.write(func(tx *sql.Tx) error {
		var status string
		var j job
		var root int64
		err := tx.QueryRow(`SELECT j.type,j.status,coalesce(f.media_root_id,r.media_root_id,0),coalesce(j.library_id,0),
			coalesce(j.media_file_id,0),coalesce(j.source_version,''),j.payload
			FROM jobs j LEFT JOIN scan_runs r ON j.scan_run_id=r.id
			LEFT JOIN media_files f ON j.media_file_id=f.id WHERE j.id=?`, id).
			Scan(&j.kind, &status, &root, &j.library, &j.file, &j.version, &j.payload)
		if err != nil {
			return err
		}
		if status != "cancelled" && status != "failed" {
			return conflict
		}
		if j.library != 0 {
			if j.kind == "extract_tags" {
				if err := requireTagExtraction(tx, j.library); err != nil {
					return err
				}
			}
			// Carry the last committed batch and its rule snapshot into the retry.
			return tx.QueryRow(`INSERT INTO jobs(type,library_id,priority,created_at,payload,
				progress,processed_files,total_files,updated_files)
				SELECT type,library_id,priority,?,payload,progress,processed_files,total_files,updated_files
				FROM jobs WHERE id=? RETURNING id`, now(), id).Scan(&next)
		}
		if _, err = q.folder(tx, root); err != nil {
			return err
		}
		if j.kind == "scan" {
			next, err = enqueueScan(tx, root)
			return err
		}
		var video int64
		var version, thumbnailMode string
		err = tx.QueryRow(`SELECT v.id,f.source_version,f.status,l.thumbnail_mode FROM media_files f
			JOIN videos v ON v.media_file_id=f.id JOIN media_roots r ON r.id=f.media_root_id AND r.enabled=1
			JOIN media_libraries l ON l.id=r.library_id
			WHERE f.id=?`, j.file).Scan(&video, &version, &status, &thumbnailMode)
		if err != nil {
			return err
		}
		if version != j.version {
			return sourceChanged
		}
		if status == "missing" {
			return fileUnavailable
		}
		if j.kind == "probe" {
			if status == "ready" {
				return conflict
			}
			if _, err = tx.Exec("UPDATE media_files SET status='pending' WHERE id=?", j.file); err != nil {
				return err
			}
			var options struct{ Relink bool }
			if json.Unmarshal([]byte(j.payload), &options) == nil && options.Relink {
				next, err = enqueueRelinkProbe(tx, j.file)
			} else {
				next, err = enqueueProbe(tx, j.file, 0)
			}
		} else {
			var p thumbnailJob
			if json.Unmarshal([]byte(j.payload), &p) != nil || p.Video != video || status != "ready" || !p.validFor(j.kind) {
				return conflict
			}
			if p.PositionMS == nil && thumbnailMode == "disabled" {
				return thumbnailGenerationDisabled
			}
			if p.Marker != 0 {
				var eligible bool
				err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM markers m WHERE m.id=? AND m.video_id=?
					AND m.position_ms=? AND NOT EXISTS(SELECT 1 FROM marker_thumbnails WHERE marker_id=m.id))`,
					p.Marker, video, *p.PositionMS).Scan(&eligible)
				if err != nil {
					return err
				}
				if !eligible {
					return conflict
				}
			}
			if p.MissingOnly {
				var path string
				err = tx.QueryRow("SELECT path FROM thumbnails WHERE video_id=?", video).Scan(&path)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return err
				}
				if q.hasThumbnail(path) {
					return conflict
				}
			}
			next, err = enqueueThumbnail(tx, j.file, version, p, 0)
		}
		return err
	})
	if err == nil {
		q.signal()
	}
	return next, err
}

func (q *Queue) Reprobe(video int64) (int64, error) {
	var file, id, rootID int64
	var root, relative, version string
	err := q.db.QueryRow(`SELECT f.id,r.id,r.path,f.relative_path,f.source_version FROM videos v
		JOIN media_files f ON v.media_file_id=f.id JOIN media_roots r ON r.id=f.media_root_id
		WHERE v.id=? AND r.enabled=1 AND f.status!='missing'`, video).Scan(&file, &rootID, &root, &relative, &version)
	if err != nil {
		return 0, err
	}
	if !q.allowedFolder(root) {
		return 0, rootUnavailable
	}
	f, info, err := openSource(root, relative)
	if err != nil {
		return 0, err
	}
	created := fileCreatedAt(f, info)
	f.Close()
	err = q.write(func(tx *sql.Tx) error {
		if dir, err := q.folder(tx, rootID); err != nil || dir != root {
			return rootUnavailable
		}
		var valid bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM media_files f JOIN videos v ON v.media_file_id=f.id
			WHERE f.id=? AND v.id=? AND f.source_version=? AND f.status!='missing')`, file, video, version).Scan(&valid); err != nil {
			return err
		}
		if !valid {
			return conflict
		}
		if err := resetSource(tx, file, info.Size(), info.ModTime().UnixMilli(), created); err != nil {
			return err
		}
		var err error
		id, err = enqueueProbe(tx, file, 0)
		return err
	})
	if err == nil {
		q.signal()
	}
	return id, err
}

func resetSource(tx *sql.Tx, file, size, modified int64, created *int64) error {
	if _, err := tx.Exec(`UPDATE jobs SET status='cancelled',finished_at=?,error_message='source_changed'
		WHERE media_file_id=? AND status IN ('queued','running')`, now(), file); err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM media_streams WHERE media_file_id=?", file); err != nil {
		return err
	}
	_, err := tx.Exec(`UPDATE media_files SET size_bytes=?,modified_at=?,created_at=?,status='pending',
		source_version=lower(hex(randomblob(16))),duration_ms=NULL,width=NULL,height=NULL,
		container_format=NULL,bitrate=NULL,probed_at=NULL WHERE id=?`, size, modified, created, file)
	return err
}

func enqueueRelinkProbe(tx *sql.Tx, file int64) (int64, error) {
	id, err := enqueueProbe(tx, file, 0)
	if err == nil {
		_, err = tx.Exec(`UPDATE jobs SET payload=json_set(payload,'$.relink',json('true')) WHERE id=?`, id)
	}
	return id, err
}

func enqueueProbe(tx *sql.Tx, file, run int64) (int64, error) {
	var id int64
	err := tx.QueryRow(`INSERT INTO jobs(type,priority,created_at,media_file_id,source_version,scan_run_id)
		SELECT 'probe',10,?,id,source_version,nullif(?,0) FROM media_files WHERE id=?
		ON CONFLICT DO NOTHING RETURNING id`, now(), run, file).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		err = tx.QueryRow(`SELECT id FROM jobs WHERE media_file_id=? AND type='probe' AND status IN ('queued','running')`, file).Scan(&id)
	}
	return id, err
}
