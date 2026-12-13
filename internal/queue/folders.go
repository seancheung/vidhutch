package queue

import (
	"database/sql"
	"errors"
)

const emptyScope problem = "empty_scope"

// SetAllowedFolder installs the server's read-only mount policy before Start.
// The check must not query the database. It also runs inside write transactions.
func (q *Queue) SetAllowedFolder(check func(string) bool) {
	q.allowedFolder = check
}

// Local queues without a server still reject unreadable folders and links.
func readableFolder(path string) bool {
	return ValidateDirectory(path, "") == nil
}

func (q *Queue) folder(db rowQuery, id int64) (string, error) {
	var path string
	var enabled bool
	if err := db.QueryRow("SELECT path,enabled FROM media_roots WHERE id=?", id).
		Scan(&path, &enabled); err != nil {
		return "", err
	}
	if !enabled || !q.allowedFolder(path) {
		return "", rootUnavailable
	}
	return path, nil
}

// ScanScope resolves the requested membership and creates one durable job per
// eligible folder in a single transaction. Zero selectors are reserved for an
// explicitly empty JSON object at the HTTP boundary.
func (q *Queue) ScanScope(library, root int64) ([]int64, error) {
	if library < 0 || root < 0 || library > 0 && root > 0 {
		return nil, problem("invalid_request")
	}
	var ids []int64
	err := q.write(func(tx *sql.Tx) error {
		var exists int
		if library != 0 {
			if err := tx.QueryRow("SELECT 1 FROM media_libraries WHERE id=?", library).Scan(&exists); err != nil {
				return err
			}
		}
		if root != 0 {
			if err := tx.QueryRow("SELECT 1 FROM media_roots WHERE id=?", root).Scan(&exists); err != nil {
				return err
			}
		}
		rows, err := tx.Query(`SELECT id FROM media_roots WHERE enabled=1
            AND (?=0 OR library_id=?) AND (?=0 OR id=?) ORDER BY id`, library, library, root, root)
		if err != nil {
			return err
		}
		roots, err := collectIDs(rows)
		if err != nil {
			return err
		}
		for _, id := range roots {
			if _, err = q.folder(tx, id); errors.Is(err, rootUnavailable) {
				continue
			}
			if err != nil {
				return err
			}
			job, err := enqueueScan(tx, id)
			if err != nil {
				return err
			}
			ids = append(ids, job)
		}
		if len(ids) == 0 {
			return emptyScope
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	q.signal()
	return ids, nil
}

// CancelFolderTx runs inside the disable transaction. The job status
// acts as a durable fence even if the folder is immediately re-enabled.
func CancelFolderTx(tx *sql.Tx, root int64) error {
	return stopFolder(tx, root, "cancelled")
}

func stopFolder(tx *sql.Tx, root int64, status string) error {
	stamp := now()
	if _, err := tx.Exec(`UPDATE media_files AS f SET status='failed' WHERE media_root_id=? AND status='pending'
        AND EXISTS (SELECT 1 FROM jobs j WHERE j.type='probe' AND j.media_file_id=f.id
          AND j.source_version=f.source_version AND j.status IN ('queued','running'))`, root); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE jobs SET status=?,finished_at=?,error_message='root_unavailable'
        WHERE status IN ('queued','running') AND (
          media_file_id IN (SELECT id FROM media_files WHERE media_root_id=?)
          OR scan_run_id IN (SELECT id FROM scan_runs WHERE media_root_id=?))`, status, stamp, root, root); err != nil {
		return err
	}
	_, err := tx.Exec(`UPDATE scan_runs SET status=?,finished_at=?,failed_files=failed_files+(?='failed')
        WHERE media_root_id=? AND (status IN ('queued','running') OR
           (status='awaiting_confirmation' AND ?='cancelled'))`, status, stamp, status, root, status)
	return err
}

// A restart may use a different mount allowlist. Preserve the catalog and
// terminate unavailable work without handing a stale path to a worker.
func (q *Queue) verifyRestoredFolders(tx *sql.Tx) error {
	rows, err := tx.Query(`SELECT media_root_id FROM scan_runs WHERE status IN ('queued','running','awaiting_confirmation')
        UNION SELECT f.media_root_id FROM media_files f JOIN jobs j ON j.media_file_id=f.id
        WHERE j.status IN ('queued','running')`)
	if err != nil {
		return err
	}
	roots, err := collectIDs(rows)
	if err != nil {
		return err
	}
	for _, root := range roots {
		var dir string
		var enabled bool
		if err = tx.QueryRow("SELECT path,enabled FROM media_roots WHERE id=?", root).
			Scan(&dir, &enabled); err != nil {
			return err
		}
		if !enabled {
			err = CancelFolderTx(tx, root)
		} else if !q.allowedFolder(dir) {
			err = stopFolder(tx, root, "failed")
		}
		if err != nil {
			return err
		}
	}
	return nil
}
