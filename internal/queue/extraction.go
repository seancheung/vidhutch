package queue

import (
	"context"
	"database/sql"
	"encoding/json"
)

const extractionBatchSize = 500

func requireTagExtraction(tx *sql.Tx, library int64) error {
	var settings TagExtraction
	if err := tx.QueryRow("SELECT tag_extraction FROM media_libraries WHERE id=?", library).Scan(&settings); err != nil {
		return err
	}
	if !settings.Configured() {
		return ErrTagExtractionDisabled
	}
	return nil
}

// The saved rules and folder IDs stay fixed across batches and restarts.
// New imports get their own scan settings and fall beyond the file ID bound.
func (q *Queue) EnqueueExtraction(library int64, kind string, includeEdited bool) (int64, error) {
	if library <= 0 || kind != "extract_titles" && kind != "extract_tags" || kind == "extract_tags" && includeEdited {
		return 0, problem("invalid_request")
	}
	var id int64
	err := q.write(func(tx *sql.Tx) error {
		if kind == "extract_tags" {
			if err := requireTagExtraction(tx, library); err != nil {
				return err
			}
		}
		return tx.QueryRow(`INSERT INTO jobs(type,library_id,priority,created_at,payload)
		SELECT ?,l.id,50,?,json_object(
			'title_rules',json(l.title_rules),'tag_extraction',json(l.tag_extraction),'include_edited',?,
			'roots',(SELECT json_group_array(id) FROM media_roots WHERE library_id=l.id),
			'last_file',(SELECT coalesce(max(id),0) FROM media_files),'root_index',0,'after',0)
		FROM media_libraries l WHERE l.id=? RETURNING id`, kind, now(), includeEdited, library).Scan(&id)
	})
	if err == nil {
		q.signal()
	}
	return id, err
}

type extraction struct {
	rules                     TitleRules
	tags                      TagExtraction
	includeEdited             bool
	roots                     []int64
	rootIndex                 int
	after, lastFile           int64
	processed, updated, total int64
}

func (q *Queue) extractLibrary(ctx context.Context, j job) error {
	var work extraction
	var roots []byte
	err := q.db.QueryRowContext(ctx, `SELECT json_extract(payload,'$.title_rules'),
		json_extract(payload,'$.tag_extraction'),json_extract(payload,'$.include_edited'),
		json_extract(payload,'$.roots'),json_extract(payload,'$.root_index'),
		json_extract(payload,'$.after'),json_extract(payload,'$.last_file'),
		processed_files,updated_files,total_files FROM jobs WHERE id=?`, j.id).
		Scan(&work.rules, &work.tags, &work.includeEdited, &roots, &work.rootIndex,
			&work.after, &work.lastFile, &work.processed, &work.updated, &work.total)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(roots, &work.roots); err != nil {
		return err
	}
	if work.processed == 0 {
		// Count only in the worker. Submitting a job never visits the videos.
		if err := q.db.QueryRowContext(ctx, `SELECT count(*) FROM media_roots r
			JOIN media_files f ON f.media_root_id=r.id JOIN videos v ON v.media_file_id=f.id
			WHERE r.library_id=? AND r.id IN (SELECT value FROM json_each(?)) AND f.id<=?`,
			j.library, string(roots), work.lastFile).Scan(&work.total); err != nil {
			return err
		}
	}
	for {
		done := false
		err := q.write(func(tx *sql.Tx) error {
			if err := j.check(tx); err != nil {
				return err
			}
			if err := work.batch(ctx, tx, j); err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			// Persist the cursor and counts atomically with the changes they describe.
			done = work.rootIndex == len(work.roots) || work.processed >= work.total
			if done {
				_, err := tx.Exec(`UPDATE jobs SET status='completed',progress=100,finished_at=?,payload='{}',
					processed_files=?,updated_files=?,total_files=? WHERE id=?`,
					now(), work.processed, work.updated, work.processed, j.id)
				return err
			}
			_, err := tx.Exec(`UPDATE jobs SET payload=json_set(payload,'$.root_index',?,'$.after',?),
				processed_files=?,updated_files=?,total_files=?,progress=? WHERE id=?`,
				work.rootIndex, work.after, work.processed, work.updated, work.total, work.processed*100/work.total, j.id)
			return err
		})
		if err != nil || done {
			return err
		}
		q.notify()
	}
}

type extractionFile struct {
	file, video     int64
	filename, title string
	edited          bool
}

func (work *extraction) batch(ctx context.Context, tx *sql.Tx, j job) error {
	files := make([]extractionFile, 0, extractionBatchSize)
	for work.rootIndex < len(work.roots) && len(files) < extractionBatchSize {
		// Seek by (folder, file ID), rechecking membership in case a folder moved.
		rows, err := tx.QueryContext(ctx, `SELECT f.id,v.id,f.filename,v.title,v.title_edited
			FROM media_files f JOIN videos v ON v.media_file_id=f.id
			JOIN media_roots r ON r.id=f.media_root_id
			WHERE r.library_id=? AND f.media_root_id=? AND f.id>? AND f.id<=?
			ORDER BY f.id LIMIT ?`, j.library, work.roots[work.rootIndex], work.after,
			work.lastFile, extractionBatchSize-len(files))
		if err != nil {
			return err
		}
		for rows.Next() {
			var item extractionFile
			if err := rows.Scan(&item.file, &item.video, &item.filename, &item.title, &item.edited); err != nil {
				rows.Close()
				return err
			}
			work.after = item.file
			files = append(files, item)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if len(files) < extractionBatchSize {
			work.rootIndex++
			work.after = 0
		}
	}
	for _, item := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		work.processed++
		if j.kind == "extract_titles" {
			if item.edited && !work.includeEdited {
				continue
			}
			title, _ := work.rules.Extract(item.filename, &work.tags)
			if title == item.title {
				continue
			}
			if err := SetExtractedTitle(tx, item.video, title); err != nil {
				return err
			}
		} else {
			added, err := addVideoTags(tx, item.video, MissingTags(item.filename, &work.tags, nil))
			if err != nil {
				return err
			}
			if !added {
				continue
			}
			if _, err := tx.Exec("UPDATE videos SET updated_at=max(updated_at+1,?) WHERE id=?", now(), item.video); err != nil {
				return err
			}
		}
		work.updated++
	}
	return nil
}

// SetExtractedTitle restores automatic title management for a changed video.
func SetExtractedTitle(tx *sql.Tx, video int64, title string) error {
	_, err := tx.Exec(`UPDATE videos SET title=?,title_edited=0,updated_at=max(updated_at+1,?) WHERE id=?`,
		title, now(), video)
	return err
}
