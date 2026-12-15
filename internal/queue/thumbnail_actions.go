package queue

import (
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"

	"vidhutch/internal/imagefile"
)

const thumbnailGenerationDisabled problem = "thumbnail_generation_disabled"

type ThumbnailSettings struct {
	Rows               int     `json:"rows"`
	Cols               int     `json:"cols"`
	MaxEdge            int     `json:"max_edge"`
	StartOffset        float64 `json:"start_offset"`
	EndOffset          float64 `json:"end_offset"`
	Format             string  `json:"format"`
	JPEGQuality        int     `json:"jpeg_quality"`
	FilterBlackFrames  bool    `json:"filter_black_frames"`
	DeduplicateSimilar bool    `json:"deduplicate_similar"`
}

func (p ThumbnailSettings) Valid() bool {
	validOffset := func(seconds float64) bool {
		return seconds >= 0 && seconds <= 9007199254740 && math.Round(seconds*1000)/1000 == seconds
	}
	return p.Rows >= 1 && p.Rows <= 4 && p.Cols >= 1 && p.Cols <= 4 &&
		p.MaxEdge >= 16 && p.MaxEdge <= 8192 && validOffset(p.StartOffset) && validOffset(p.EndOffset) &&
		(p.Format == "jpeg" || p.Format == "webp") && p.JPEGQuality >= 1 && p.JPEGQuality <= 100
}

// Snapshot settings at submission. Edits to the library don't change work
// already in the queue, including interrupted tasks and retries.
type thumbnailJob struct {
	ThumbnailSettings
	Video       int64  `json:"video_id"`
	Marker      int64  `json:"marker_id,omitempty"`
	PositionMS  *int64 `json:"position_ms,omitempty"`
	MissingOnly bool   `json:"missing_only,omitempty"`
}

func (p thumbnailJob) kind() string {
	if p.Marker != 0 {
		return "marker_thumbnail"
	}
	return "thumbnail"
}

func (p thumbnailJob) validFor(kind string) bool {
	return p.Valid() && p.kind() == kind && (p.Marker == 0 || (p.PositionMS != nil && *p.PositionMS >= 0))
}

func enqueueThumbnail(tx *sql.Tx, file int64, version string, p thumbnailJob, run int64) (int64, error) {
	payload, err := json.Marshal(p)
	if err != nil {
		return 0, err
	}
	var id int64
	priority := 0
	if p.PositionMS != nil {
		priority = 20
	}
	err = tx.QueryRow(`INSERT INTO jobs(type,created_at,priority,media_file_id,source_version,payload,scan_run_id)
		VALUES(?,?,?,?,?,?,nullif(?,0)) ON CONFLICT DO NOTHING RETURNING id`, p.kind(), now(), priority, file, version, string(payload), run).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, conflict
	}
	return id, err
}

// EnqueueMarkerThumbnail shares the marker edit transaction. A marker can
// still be saved when its source is unavailable for frame extraction.
func EnqueueMarkerThumbnail(tx *sql.Tx, markerID int64) error {
	var file, video, position int64
	var version string
	err := tx.QueryRow(`SELECT f.id,f.source_version,m.video_id,m.position_ms
		FROM markers m JOIN videos v ON m.video_id=v.id JOIN media_files f ON f.id=v.media_file_id
		JOIN media_roots r ON r.id=f.media_root_id
		WHERE m.id=? AND r.enabled=1 AND f.status='ready'
			AND m.position_ms<f.duration_ms`, markerID).Scan(&file, &version, &video, &position)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = enqueueThumbnail(tx, file, version, thumbnailJob{
		ThumbnailSettings: ThumbnailSettings{Rows: 1, Cols: 1, MaxEdge: 160, Format: "jpeg", JPEGQuality: 80},
		Video:             video,
		Marker:            markerID,
		PositionMS:        &position,
	}, 0)
	return err
}

// CancelMarkerThumbnail fences both queued and in-flight captures before a
// marker is moved or removed, without disturbing other frames of this video.
func CancelMarkerThumbnail(tx *sql.Tx, markerID int64) (bool, error) {
	result, err := tx.Exec(`UPDATE jobs SET status='cancelled',finished_at=?
		WHERE type='marker_thumbnail' AND status IN ('queued','running')
			AND json_extract(payload,'$.marker_id')=?`, now(), markerID)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}

func (q *Queue) hasThumbnail(path string) bool {
	if !imagefile.ValidName(path) {
		return false
	}
	info, err := os.Lstat(filepath.Join(q.dir, path))
	return err == nil && info.Mode().IsRegular() && info.Size() > 0
}

// RelinkThumbnail runs before the duplicate video is deleted. The caller
// removes the unused image from disk only after the transaction commits.
// A zero target means the new file hasn't been indexed yet.
func (q *Queue) RelinkThumbnail(tx *sql.Tx, video, target int64) (string, error) {
	var original, replacement string
	err := tx.QueryRow(`SELECT coalesce((SELECT path FROM thumbnails WHERE video_id=?),''),
		coalesce((SELECT path FROM thumbnails WHERE video_id=?),'')`, video, target).Scan(&original, &replacement)
	if err != nil || q.hasThumbnail(original) {
		return replacement, err
	}
	if original != "" {
		if _, err := tx.Exec("DELETE FROM thumbnails WHERE video_id=?", video); err != nil {
			return "", err
		}
	}
	if q.hasThumbnail(replacement) {
		_, err = tx.Exec("UPDATE thumbnails SET video_id=? WHERE video_id=?", video, target)
	}
	return original, err
}

// Scans use their settings snapshot. A standalone relink (run zero) uses
// the destination library's current automatic generation settings.
func (q *Queue) EnqueueAutoThumbnail(tx *sql.Tx, run, file int64) error {
	var raw, version, path string
	p := thumbnailJob{MissingOnly: true}
	err := tx.QueryRow(`SELECT CASE WHEN ?1=0 THEN l.thumbnail_settings ELSE s.thumbnail_settings END,
		f.source_version,v.id,coalesce(t.path,'')
		FROM media_files f LEFT JOIN scan_runs s ON s.id=?1 AND f.media_root_id=s.media_root_id
		JOIN media_roots r ON r.id=f.media_root_id JOIN media_libraries l ON l.id=r.library_id
		JOIN videos v ON v.media_file_id=f.id LEFT JOIN thumbnails t ON t.video_id=v.id
		WHERE f.id=?2 AND f.status='ready' AND l.thumbnail_mode!='disabled'
			AND ((?1=0 AND l.thumbnail_mode='auto') OR
				(s.thumbnail_settings IS NOT NULL AND s.status IN ('running','completed')))`, run, file).
		Scan(&raw, &version, &p.Video, &path)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil || q.hasThumbnail(path) {
		return err
	}
	if json.Unmarshal([]byte(raw), &p.ThumbnailSettings) != nil || !p.Valid() {
		return problem("invalid_request")
	}
	_, err = enqueueThumbnail(tx, file, version, p, run)
	if errors.Is(err, conflict) {
		// A manual request or an earlier scan already scheduled this image.
		return nil
	}
	return err
}

// GenerateMissing resolves membership, checks for existing images and queues
// work in one transaction so it can't race with clear, upload or replacement.
func (q *Queue) GenerateMissing(library int64) ([]int64, error) {
	if library < 0 {
		return nil, problem("invalid_request")
	}
	ids := []int64{}
	err := q.write(func(tx *sql.Tx) error {
		if library != 0 {
			var mode string
			if err := tx.QueryRow("SELECT thumbnail_mode FROM media_libraries WHERE id=?", library).Scan(&mode); err != nil {
				return err
			}
			if mode == "disabled" {
				return thumbnailGenerationDisabled
			}
		}
		rows, err := tx.Query(`SELECT r.id,r.path,l.thumbnail_settings,f.id,f.source_version,v.id,coalesce(t.path,'')
			FROM media_libraries l JOIN media_roots r ON r.library_id=l.id
			JOIN media_files f ON f.media_root_id=r.id JOIN videos v ON v.media_file_id=f.id
			LEFT JOIN thumbnails t ON t.video_id=v.id
			WHERE (?=0 OR l.id=?) AND l.thumbnail_mode!='disabled' AND r.enabled=1 AND f.status='ready'
				AND NOT EXISTS(SELECT 1 FROM jobs j WHERE j.media_file_id=f.id AND j.type='thumbnail'
					AND j.status IN ('queued','running'))
			ORDER BY r.id,v.id`, library, library)
		if err != nil {
			return err
		}
		defer rows.Close()
		type candidate struct {
			file    int64
			version string
			p       thumbnailJob
		}
		var pending []candidate
		var lastRoot int64
		var allowed bool
		var settings ThumbnailSettings
		for rows.Next() {
			var c candidate
			var root int64
			var dir, raw, path string
			if err := rows.Scan(&root, &dir, &raw, &c.file, &c.version, &c.p.Video, &path); err != nil {
				return err
			}
			if root != lastRoot {
				lastRoot, allowed = root, q.allowedFolder(dir)
				if json.Unmarshal([]byte(raw), &settings) != nil || !settings.Valid() {
					return problem("invalid_request")
				}
			}
			if allowed && !q.hasThumbnail(path) {
				c.p.ThumbnailSettings, c.p.MissingOnly = settings, true
				pending = append(pending, c)
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		for _, c := range pending {
			id, err := enqueueThumbnail(tx, c.file, c.version, c.p, 0)
			if err != nil {
				return err
			}
			ids = append(ids, id)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(ids) > 0 {
		q.signal()
	}
	return ids, nil
}

func cancelThumbnail(tx *sql.Tx, file int64) error {
	_, err := tx.Exec(`UPDATE jobs SET status='cancelled',finished_at=?
		WHERE type='thumbnail' AND media_file_id=? AND status IN ('queued','running')`, now(), file)
	return err
}

// GenerateThumbnail always replaces the current image on success. A player
// capture uses the library's encoder and size, ignoring grid and offsets.
func (q *Queue) GenerateThumbnail(video int64, settings *ThumbnailSettings, positionMS *int64) (int64, error) {
	if settings != nil && (positionMS != nil || !settings.Valid()) {
		return 0, problem("invalid_request")
	}
	var id int64
	err := q.write(func(tx *sql.Tx) error {
		var file, duration int64
		var dir, version, raw, mode string
		err := tx.QueryRow(`SELECT f.id,f.source_version,coalesce(f.duration_ms,0),r.path,l.thumbnail_settings,l.thumbnail_mode
			FROM videos v JOIN media_files f ON f.id=v.media_file_id
			JOIN media_roots r ON r.id=f.media_root_id JOIN media_libraries l ON l.id=r.library_id
			WHERE v.id=? AND f.status='ready' AND r.enabled=1`, video).Scan(&file, &version, &duration, &dir, &raw, &mode)
		if err != nil {
			return err
		}
		if positionMS == nil && mode == "disabled" {
			return thumbnailGenerationDisabled
		}
		if !q.allowedFolder(dir) {
			return rootUnavailable
		}
		p := thumbnailJob{Video: video, PositionMS: positionMS}
		if settings != nil {
			p.ThumbnailSettings = *settings
		} else if json.Unmarshal([]byte(raw), &p.ThumbnailSettings) != nil || !p.Valid() {
			return problem("invalid_request")
		}
		if positionMS != nil {
			if *positionMS < 0 || *positionMS > duration {
				return problem("invalid_request")
			}
			p.Rows, p.Cols, p.StartOffset, p.EndOffset = 1, 1, 0, 0
		}
		if err := cancelThumbnail(tx, file); err != nil {
			return err
		}
		id, err = enqueueThumbnail(tx, file, version, p, 0)
		return err
	})
	if err == nil {
		q.signal()
	}
	return id, err
}

// ClearThumbnails fences in-flight work before removing the library's images.
// Include disabled and unavailable folders, since their images are local.
func (q *Queue) ClearThumbnails(library int64) error {
	if library <= 0 {
		return problem("invalid_request")
	}
	var paths []string
	err := q.write(func(tx *sql.Tx) error {
		var exists int
		if err := tx.QueryRow("SELECT 1 FROM media_libraries WHERE id=?", library).Scan(&exists); err != nil {
			return err
		}
		// Prevent unfinished scans and probes from repopulating the cleared library.
		if _, err := tx.Exec(`UPDATE scan_runs SET thumbnail_settings=NULL
			WHERE media_root_id IN (SELECT id FROM media_roots WHERE library_id=?)
				AND thumbnail_settings IS NOT NULL AND (status IN ('queued','running')
				OR EXISTS (SELECT 1 FROM jobs WHERE scan_run_id=scan_runs.id
					AND type='probe' AND status IN ('queued','running')))`, library); err != nil {
			return err
		}
		const activeInLibrary = `status IN ('queued','running') AND EXISTS (
			SELECT 1 FROM media_files f JOIN media_roots r ON r.id=f.media_root_id
			WHERE f.id=jobs.media_file_id AND r.library_id=?)`
		// Standalone relink probes have no scan settings. They re-read this
		// flag at commit, so even a running probe can finish without a grid.
		if _, err := tx.Exec(`UPDATE jobs SET payload=json_remove(payload,'$.relink')
			WHERE type='probe' AND json_extract(payload,'$.relink') AND `+activeInLibrary, library); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE jobs SET status='cancelled',finished_at=? WHERE type='thumbnail'
			AND `+activeInLibrary, now(), library); err != nil {
			return err
		}
		rows, err := tx.Query(`DELETE FROM thumbnails WHERE video_id IN
			(SELECT v.id FROM videos v JOIN media_files f ON f.id=v.media_file_id
			JOIN media_roots r ON r.id=f.media_root_id WHERE r.library_id=?) RETURNING path`, library)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var path string
			if err := rows.Scan(&path); err != nil {
				return err
			}
			paths = append(paths, path)
		}
		return rows.Err()
	})
	if err == nil {
		q.signal()
		for _, path := range paths {
			q.RemoveThumbnail(path)
		}
	}
	return err
}
