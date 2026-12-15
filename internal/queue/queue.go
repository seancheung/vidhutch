// Package queue manages durable background work. A worker owns a job only while
// its state is running and its attempt number matches the one it claimed.
package queue

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"os"
	"strings"
	"sync"
	"time"
)

type problem string

func (p problem) Error() string { return string(p) }

const (
	conflict        problem = "conflict"
	rootUnavailable problem = "root_unavailable"
	fileUnavailable problem = "file_unavailable"
	sourceChanged   problem = "source_changed"
	probeFailed     problem = "probe_failed"
	thumbnailFailed problem = "thumbnail_failed"
	invalidOffsets  problem = "invalid_offsets"
	toolMissing     problem = "media_tool_missing"
)

var yieldToPlayback = errors.New("defer frame extraction")

// Code maps failures to locale-independent API and job diagnostics.
func Code(err error) string {
	var p problem
	switch {
	case err == nil:
		return ""
	case errors.As(err, &p):
		return string(p)
	case errors.Is(err, sql.ErrNoRows):
		return "not_found"
	default:
		return "internal"
	}
}

// Only media diagnostics are suitable for the task center. Unclassified
// errors (for example, database errors) belong in the server log alone.
func mediaDiagnostic(err error) string {
	var p problem
	if !errors.As(err, &p) || (p != thumbnailFailed && p != probeFailed && p != toolMissing) {
		return ""
	}
	if err.Error() == p.Error() {
		return ""
	}
	detail := strings.TrimSuffix(err.Error(), ": "+p.Error())
	return strings.TrimSpace(strings.Replace(detail, p.Error()+": ", "", 1))
}

// Keep the operation and time at the start and the tool's final error at
// the end. External tools may emit non-UTF-8 text or embedded NULs.
func taskDetail(detail string) string {
	const limit = 4096
	const omission = "\n…\n"
	detail = strings.ReplaceAll(strings.ToValidUTF8(detail, "\uFFFD"), "\x00", "\uFFFD")
	if len(detail) <= limit {
		return detail
	}
	const edge = (limit - len(omission)) / 2
	return strings.ToValidUTF8(detail[:edge], "") + omission + strings.ToValidUTF8(detail[len(detail)-edge:], "")
}

type Queue struct {
	db            *sql.DB
	dir           string
	markerDir     string
	allowedFolder func(string) bool
	playing       func() bool
	notify        func()
	wake          chan struct{}
	mu            sync.Mutex
	active        map[*job]context.CancelCauseFunc
	wg            sync.WaitGroup
}

func New(db *sql.DB, thumbnailDir, markerDir string, playing func() bool, notify func()) *Queue {
	if playing == nil {
		playing = func() bool { return false }
	}
	if notify == nil {
		notify = func() {}
	}
	return &Queue{db: db, dir: thumbnailDir, markerDir: markerDir, playing: playing, notify: notify, allowedFolder: readableFolder,
		wake: make(chan struct{}, 1), active: make(map[*job]context.CancelCauseFunc)}
}

func now() int64 { return time.Now().UnixMilli() }

func (q *Queue) write(fn func(*sql.Tx) error) error {
	tx, err := q.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (q *Queue) signal() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
	q.notify()
}

// Start recovers only previously submitted work. Cancelling ctx stops workers
// without converting interrupted operations into user cancellations.
func (q *Queue) Start(ctx context.Context) error {
	if err := os.MkdirAll(q.dir, 0750); err != nil {
		return err
	}
	if err := os.MkdirAll(q.markerDir, 0750); err != nil {
		return err
	}
	if err := q.write(q.recoverJobs); err != nil {
		return err
	}
	if err := q.cleanThumbnails(); err != nil {
		return err
	}
	q.wg.Go(func() { q.dispatch(ctx) })
	return nil
}

func (q *Queue) Wait() { q.wg.Wait() }

func (q *Queue) recoverJobs(tx *sql.Tx) error {
	if err := q.verifyRestoredFolders(tx); err != nil {
		return err
	}
	stamp := now()
	// A restarted scan must get a fresh run ID. Otherwise files seen only
	// before interruption could survive reconciliation as false positives.
	rows, err := tx.Query(`SELECT r.media_root_id FROM scan_runs r
		JOIN media_roots m ON m.id=r.media_root_id WHERE r.status='running' AND m.enabled=1`)
	if err != nil {
		return err
	}
	roots, err := collectIDs(rows)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(`UPDATE scan_runs SET status='failed',finished_at=? WHERE status='running'`, stamp); err != nil {
		return err
	}
	if _, err = tx.Exec(`UPDATE media_files AS f SET status='failed'
		WHERE status='pending' AND EXISTS (SELECT 1 FROM jobs j WHERE j.media_file_id=f.id
			AND j.source_version=f.source_version AND j.type='probe' AND j.status='running'
			AND j.attempts>=j.max_attempts)`); err != nil {
		return err
	}
	if _, err = tx.Exec(`UPDATE jobs SET status='failed',finished_at=?,error_message='interrupted'
		WHERE status='running' AND (type='scan' OR attempts>=max_attempts)`, stamp); err != nil {
		return err
	}
	if _, err = tx.Exec(`UPDATE jobs SET status='queued',progress=CASE WHEN library_id IS NOT NULL THEN progress END,error_message='interrupted'
		WHERE status='running'`); err != nil {
		return err
	}
	for _, root := range roots {
		if _, err = enqueueScan(tx, root); err != nil {
			return err
		}
	}
	return nil
}

func collectIDs(rows *sql.Rows) ([]int64, error) {
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

type job struct {
	id, run, file, root, library int64
	kind, version, payload       string
	attempt, limit               int
	capture                      bool
}

type rowQuery interface{ QueryRow(string, ...any) *sql.Row }

// Revalidate stops workers whose jobs were cancelled or deleted by a library
// edit. Call only after commit, outside the transaction used for the edit.
func (q *Queue) Revalidate() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.revalidateLocked(false)
}

func (q *Queue) revalidateLocked(playing bool) {
	for running, cancel := range q.active {
		if errors.Is(running.check(q.db), conflict) {
			cancel(nil)
		} else if playing && running.kind == "thumbnail" && !running.capture {
			cancel(yieldToPlayback)
		}
	}
}

func (q *Queue) dispatch(ctx context.Context) {
	tick := time.NewTicker(300 * time.Millisecond)
	defer tick.Stop()
	for ctx.Err() == nil {
		playing := q.playing()
		// Serialize claim and worker registration with Cancel. Use the job
		// instance as the key so a retry cannot retire a newer worker.
		q.mu.Lock()
		q.revalidateLocked(playing)
		j, err := q.claim(len(q.active), playing)
		if err != nil || j.id == 0 {
			q.mu.Unlock()
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				log.Printf("claim job: %v", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-q.wake:
			case <-tick.C:
			}
			continue
		}
		work, cancel := context.WithCancelCause(ctx)
		q.active[&j] = cancel
		q.mu.Unlock()
		q.wg.Go(func() {
			defer cancel(nil)
			q.execute(work, j)
			q.mu.Lock()
			delete(q.active, &j)
			q.mu.Unlock()
			q.signal()
		})
		q.notify()
	}
}

// Read queued jobs in dispatch order so LIMIT 1 stops at the first eligible
// job. Without statistics SQLite otherwise sorts the entire queue per claim.
const claimJobSQL = `UPDATE jobs SET status='running',attempts=attempts+1,started_at=?,
		progress=CASE WHEN library_id IS NOT NULL THEN progress END,error_message=NULL
	WHERE id=(SELECT id FROM jobs candidate INDEXED BY ix_jobs_dispatch WHERE status='queued'
		AND (library_id IS NULL OR NOT EXISTS (SELECT 1 FROM jobs active
			WHERE active.library_id=candidate.library_id AND active.type=candidate.type AND active.status='running'))
		AND (type NOT IN ('thumbnail','marker_thumbnail') OR (
		(NOT ? OR json_extract(payload,'$.position_ms') IS NOT NULL)
		AND json_extract(payload,'$.max_edge')*json_extract(payload,'$.max_edge')<=?))
		ORDER BY priority DESC,created_at,id LIMIT 1) AND status='queued'
	RETURNING id,type,coalesce(library_id,0),coalesce(scan_run_id,0),coalesce(media_file_id,0),
		coalesce(source_version,''),payload,attempts,max_attempts,
		json_extract(payload,'$.position_ms') IS NOT NULL`

func (q *Queue) claim(active int, playing bool) (job, error) {
	var j job
	var unavailable bool
	err := q.write(func(tx *sql.Tx) error {
		var allowed bool
		var allocated int64
		err := tx.QueryRow(`SELECT (SELECT value FROM settings WHERE key='queue.paused')='false'
			AND CAST((SELECT value FROM settings WHERE key='queue.concurrency') AS INTEGER)>?,
			(SELECT coalesce(sum(edge*edge),0) FROM (
				SELECT json_extract(payload,'$.max_edge') AS edge
				FROM jobs WHERE status='running' AND type IN ('thumbnail','marker_thumbnail')))`, active).Scan(&allowed, &allocated)
		if err != nil || !allowed {
			return err
		}
		// Bound the combined RGBA sheets to at most 256 MiB. Keep scans and
		// probes dispatchable when large thumbnails occupy this budget.
		stamp := now()
		err = tx.QueryRow(claimJobSQL, stamp, playing, 8192*8192-allocated).
			Scan(&j.id, &j.kind, &j.library, &j.run, &j.file, &j.version, &j.payload, &j.attempt, &j.limit, &j.capture)
		// Library extraction reads catalog data even for missing or offline files.
		if err != nil || j.library != 0 {
			return err
		}
		if err = tx.QueryRow(`SELECT coalesce((SELECT media_root_id FROM media_files WHERE id=?),
			(SELECT media_root_id FROM scan_runs WHERE id=?))`, j.file, j.run).Scan(&j.root); err != nil {
			return err
		}
		if _, err = q.folder(tx, j.root); errors.Is(err, rootUnavailable) {
			unavailable = true
			return stopFolder(tx, j.root, "failed")
		}
		if err != nil {
			return err
		}
		if j.kind == "scan" {
			_, err = tx.Exec(`UPDATE scan_runs SET status='running',started_at=? WHERE id=?`, stamp, j.run)
		}
		return err
	})
	if unavailable && err == nil {
		q.signal()
		return job{}, nil
	}
	return j, err
}

func (j job) check(db rowQuery) error {
	var ok bool
	err := db.QueryRow(`SELECT status='running' AND attempts=? FROM jobs WHERE id=?`, j.attempt, j.id).Scan(&ok)
	if errors.Is(err, sql.ErrNoRows) {
		return conflict
	}
	if err != nil {
		return err
	}
	if !ok {
		return conflict
	}
	return nil
}

// Commit results and completion together so cancellation can never publish
// stale metadata, images, or an incomplete set of missing files.
func (q *Queue) publish(ctx context.Context, j job, fn func(*sql.Tx) error) error {
	return q.write(func(tx *sql.Tx) error {
		if err := j.check(tx); err != nil {
			return err
		}
		if _, err := q.folder(tx, j.root); err != nil {
			return err
		}
		if err := fn(tx); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE jobs SET status='completed',progress=100,finished_at=?,payload='{}' WHERE id=?`, now(), j.id)
		return err
	})
}

func (q *Queue) execute(ctx context.Context, j job) {
	var err error
	switch j.kind {
	case "scan":
		err = q.scan(ctx, j)
	case "probe":
		err = q.probe(ctx, j)
	case "thumbnail", "marker_thumbnail":
		err = q.thumbnail(ctx, j)
	case "extract_titles", "extract_tags":
		err = q.extractLibrary(ctx, j)
	}
	if err == nil {
		return
	}
	if errors.Is(context.Cause(ctx), yieldToPlayback) {
		err = yieldToPlayback
	} else if ctx.Err() != nil {
		return
	}
	if !errors.Is(err, yieldToPlayback) && (Code(err) == "internal" || mediaDiagnostic(err) != "") {
		log.Printf("job %d (%s, attempt %d): %v", j.id, j.kind, j.attempt, err)
	}
	if e := q.write(func(tx *sql.Tx) error { return q.fail(tx, j, err) }); e != nil && !errors.Is(e, conflict) {
		log.Printf("finish job %d: %v", j.id, e)
	}
}

func (q *Queue) fail(tx *sql.Tx, j job, cause error) error {
	if err := j.check(tx); err != nil {
		return err
	}
	code := Code(cause)
	stamp := now()
	if errors.Is(cause, yieldToPlayback) {
		_, err := tx.Exec(`UPDATE jobs SET status='queued',progress=NULL,attempts=attempts-1 WHERE id=?`, j.id)
		return err
	}
	if j.kind != "scan" && j.attempt < j.limit &&
		(errors.Is(cause, context.DeadlineExceeded) || errors.Is(cause, fileUnavailable) || code == "internal") {
		_, err := tx.Exec(`UPDATE jobs SET status='queued',progress=CASE WHEN library_id IS NOT NULL THEN progress END,error_message=? WHERE id=?`, code, j.id)
		return err
	}
	if j.kind == "scan" {
		if _, err := tx.Exec(`UPDATE scan_runs SET status='failed',finished_at=?,failed_files=max(1,failed_files) WHERE id=?`, stamp, j.run); err != nil {
			return err
		}
	}
	if j.kind == "probe" {
		if _, err := tx.Exec(`UPDATE media_files SET status='failed' WHERE id=? AND source_version=? AND status='pending'`, j.file, j.version); err != nil {
			return err
		}
	}
	if (j.kind == "thumbnail" || j.kind == "marker_thumbnail") && errors.Is(cause, conflict) {
		_, err := tx.Exec(`UPDATE jobs SET status='cancelled',finished_at=?,error_message=? WHERE id=?`, stamp, code, j.id)
		return err
	}
	// Only terminal failures get a diagnostic. Automatic retries keep the
	// original payload, while manual retries enqueue a new media job.
	detail := taskDetail(mediaDiagnostic(cause))
	_, err := tx.Exec(`UPDATE jobs SET status='failed',finished_at=?,error_message=?,
		payload=json_patch(payload,json_object('error_detail',nullif(?,''))) WHERE id=?`, stamp, code, detail, j.id)
	return err
}
