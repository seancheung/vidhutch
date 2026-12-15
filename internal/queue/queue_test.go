package queue

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"vidhutch/internal/store"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func stmt(t *testing.T, q *Queue, sql string, args ...any) {
	t.Helper()
	_, err := q.db.Exec(sql, args...)
	check(t, err)
}

func value[T comparable](t *testing.T, q *Queue, sql string, args ...any) T {
	t.Helper()
	var v T
	check(t, q.db.QueryRow(sql, args...).Scan(&v))
	return v
}

func expect[T comparable](t *testing.T, actual, expected T) {
	t.Helper()
	if actual != expected {
		t.Fatalf("got %v, expected %v", actual, expected)
	}
}

func expectImageName(t *testing.T, name, extension string) {
	t.Helper()
	id, err := uuid.Parse(strings.TrimSuffix(name, extension))
	check(t, err)
	expect(t, name, id.String()+extension)
}

func fixture(t *testing.T) (*Queue, string) {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "library.db"))
	check(t, err)
	t.Cleanup(func() { db.Close() })
	thumbs := filepath.Join(dir, "thumbnails")
	markerThumbs := filepath.Join(dir, "markers")
	root := filepath.Join(dir, "media")
	check(t, os.Mkdir(thumbs, 0755))
	check(t, os.Mkdir(markerThumbs, 0755))
	check(t, os.Mkdir(root, 0755))
	q := New(db, thumbs, markerThumbs, nil, nil)
	stmt(t, q, "INSERT INTO media_libraries(name,created_at,updated_at) VALUES('Movies',1,1)")
	stmt(t, q, "INSERT INTO media_roots(library_id,name,path) VALUES(1,'Home',?)", root)
	return q, root
}

func fake(t *testing.T, name string) {
	t.Helper()
	check(t, os.MkdirAll(filepath.Dir(name), 0755))
	check(t, os.WriteFile(name, []byte("invalid sample"), 0644))
}

func next(t *testing.T, q *Queue, kind string) job {
	t.Helper()
	j, err := q.claim(0, q.playing())
	check(t, err)
	expect(t, j.kind, kind)
	return j
}

func run(t *testing.T, q *Queue, kind, status string) job {
	t.Helper()
	j := next(t, q, kind)
	q.execute(t.Context(), j)
	var got, reason string
	check(t, q.db.QueryRow("SELECT status,coalesce(error_message,'') FROM jobs WHERE id=?", j.id).Scan(&got, &reason))
	if got != status {
		t.Fatalf("%s job %d: got %s (%s), expected %s", kind, j.id, got, reason, status)
	}
	return j
}

func scanRoot(t *testing.T, q *Queue, root int64) job {
	t.Helper()
	id, err := q.Scan(root)
	check(t, err)
	dup, err := q.Scan(root)
	check(t, err)
	expect(t, id, dup)
	j := run(t, q, "scan", "completed")
	expect(t, j.id, id)
	return j
}

func TestClaimUsesDispatchOrder(t *testing.T) {
	q, _ := fixture(t)
	rows, err := q.db.Query("EXPLAIN QUERY PLAN "+claimJobSQL, now(), false, 8192*8192)
	check(t, err)
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		check(t, rows.Scan(&id, &parent, &unused, &detail))
		plan = append(plan, detail)
	}
	check(t, rows.Err())
	details := strings.Join(plan, "\n")
	if !strings.Contains(details, "ix_jobs_dispatch") || strings.Contains(details, "TEMP B-TREE") {
		t.Fatalf("expected an ordered dispatch index scan:\n%s", details)
	}
}

func BenchmarkClaimLargeQueue(b *testing.B) {
	db, err := store.Open(":memory:")
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`INSERT INTO media_libraries(name,created_at,updated_at) VALUES('Movies',1,1);
		INSERT INTO media_roots(library_id,name,path) VALUES(1,'Home','home');
		WITH RECURSIVE files(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM files WHERE i<30000)
		INSERT INTO media_files(media_root_id,relative_path,filename,size_bytes,modified_at)
			SELECT 1,i||'.mp4',i||'.mp4',1,1 FROM files;
		INSERT INTO jobs(type,priority,media_file_id,source_version,created_at)
			SELECT 'probe',10,id,source_version,1 FROM media_files`)
	if err != nil {
		b.Fatal(err)
	}
	// Roll back each claim to keep the queue depth constant.
	for b.Loop() {
		tx, err := db.Begin()
		if err != nil {
			b.Fatal(err)
		}
		result, err := tx.Exec(claimJobSQL, now(), false, 8192*8192)
		if err != nil {
			b.Fatal(err)
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			b.Fatal(n, err)
		}
		if err := tx.Rollback(); err != nil {
			b.Fatal(err)
		}
	}
}

func TestFileTimesAndDateAdded(t *testing.T) {
	q, dir := fixture(t)
	path := filepath.Join(dir, "sample.mp4")
	fake(t, path)
	old := time.Date(2001, time.January, 1, 0, 0, 0, 0, time.UTC)
	check(t, os.Chtimes(path, old, old))
	scanRoot(t, q, 1)
	added := value[int64](t, q, "SELECT created_at FROM videos")
	if added <= old.UnixMilli() {
		t.Fatal("date added must be the time the video entered the library")
	}
	checkTimes := func(path string) {
		t.Helper()
		f, err := os.Open(path)
		check(t, err)
		defer f.Close()
		info, err := f.Stat()
		check(t, err)
		var want sql.NullInt64
		if ms := fileCreatedAt(f, info); ms != nil {
			want = sql.NullInt64{Int64: *ms, Valid: true}
		} else if runtime.GOOS == "windows" {
			t.Fatal("missing Windows file creation time")
		}
		const from = " FROM media_files f JOIN videos v ON f.id=v.media_file_id"
		expect(t, value[sql.NullInt64](t, q, "SELECT f.created_at"+from), want)
		expect(t, value[int64](t, q, "SELECT f.modified_at"+from), info.ModTime().UnixMilli())
		expect(t, value[int64](t, q, "SELECT v.created_at"+from), added)
	}
	checkTimes(path)
	// A change to birth time alone refreshes the sort key without a probe.
	stmt(t, q, "UPDATE media_files SET created_at=-1")
	scanRoot(t, q, 1)
	checkTimes(path)
	expect(t, value[int](t, q, "SELECT count(*) FROM jobs WHERE type='probe'"), 1)

	check(t, os.Chtimes(path, old, old.Add(time.Hour)))
	scanRoot(t, q, 1)
	checkTimes(path)
	check(t, os.Chtimes(path, old, old.Add(2*time.Hour)))
	stmt(t, q, "UPDATE media_files SET created_at=-1")
	_, err := q.Reprobe(1)
	check(t, err)
	checkTimes(path)

	// Relinking changes the file timestamps but preserves the original video.
	stmt(t, q, "UPDATE media_files SET status='missing'")
	other := filepath.Join(dir, "other.mp4")
	fake(t, other)
	info, err := os.Stat(other)
	check(t, err)
	size, modified := info.Size(), info.ModTime().UnixMilli()
	check(t, q.Bind(t.Context(), 1, Binding{
		Root: 1, Relative: "other.mp4", Size: &size, Modified: &modified,
		Revision: value[int64](t, q, "SELECT updated_at FROM videos"),
		Version:  value[string](t, q, "SELECT source_version FROM media_files"),
	}))
	checkTimes(other)
}

func TestScanDiscoveryRetainsEditsAndProtectsUnavailableRoots(t *testing.T) {
	q, one := fixture(t)
	two := t.TempDir()
	stmt(t, q, "INSERT INTO media_roots(library_id,name,path) VALUES(1,'Travel',?)", two)
	file := "sunset.01.MP4"
	fake(t, filepath.Join(one, "folder", file))
	fake(t, filepath.Join(two, "folder", file))
	fake(t, filepath.Join(one, "@eaDir", "index.mp4"))
	fake(t, filepath.Join(one, "#recycle", "trash.mp4"))
	fake(t, filepath.Join(one, "info.txt"))
	scanRoot(t, q, 1)
	expect(t, value[int](t, q, "SELECT count(*) FROM videos"), 1)
	expect(t, value[string](t, q, "SELECT title FROM videos"), "sunset.01")
	expect(t, value[string](t, q, "SELECT relative_path FROM media_files"), "folder/"+file)
	scanRoot(t, q, 2)
	expect(t, value[int](t, q, "SELECT count(*) FROM videos"), 2)
	scanRoot(t, q, 1)
	expect(t, value[int](t, q, "SELECT count(*) FROM jobs WHERE type='probe'"), 2)
	stmt(t, q, "UPDATE videos SET title='Edited',is_favorite=1 WHERE id=1")
	stmt(t, q, "INSERT INTO markers(video_id,name,position_ms,created_at,updated_at) VALUES(1,'End',12000,0,0)")
	old := value[string](t, q, "SELECT source_version FROM media_files WHERE id=1")
	check(t, os.WriteFile(filepath.Join(one, "folder", file), []byte("new version"), 0644))
	scanRoot(t, q, 1)
	if old == value[string](t, q, "SELECT source_version FROM media_files WHERE id=1") {
		t.Fatal("source version was not refreshed")
	}
	expect(t, value[int](t, q, "SELECT count(*) FROM jobs WHERE type='probe' AND status='cancelled'"), 1)
	expect(t, value[int](t, q, "SELECT count(*) FROM jobs WHERE type='probe' AND status='queued'"), 2)
	failed, err := q.Scan(1)
	check(t, err)
	check(t, os.Rename(one, one+".offline"))
	skipped, err := q.claim(0, false)
	check(t, err)
	expect(t, skipped.id, int64(0))
	expect(t, value[string](t, q, "SELECT error_message FROM jobs WHERE id=?", failed), "root_unavailable")
	_, err = q.Scan(1)
	expect(t, Code(err), "empty_scope")
	expect(t, value[int](t, q, "SELECT count(*) FROM media_files WHERE status='missing'"), 0)
	check(t, os.Mkdir(one, 0755))
	awaiting := scanRoot(t, q, 1)
	expect(t, value[string](t, q, "SELECT status FROM scan_runs WHERE id=?", awaiting.run), "awaiting_confirmation")
	check(t, q.Confirm(awaiting.run, false))
	expect(t, value[int](t, q, "SELECT count(*) FROM media_files WHERE status='missing'"), 0)
	awaiting = scanRoot(t, q, 1)
	fake(t, filepath.Join(one, "restored.mkv"))
	expect(t, Code(q.Confirm(awaiting.run, true)), "conflict")
	check(t, os.Remove(filepath.Join(one, "restored.mkv")))
	check(t, q.Confirm(awaiting.run, true))
	expect(t, value[int](t, q, "SELECT count(*) FROM media_files WHERE status='missing'"), 1)
	check(t, os.Remove(one))
	check(t, os.Rename(one+".offline", one))
	scanRoot(t, q, 1)
	expect(t, value[int](t, q, "SELECT count(*) FROM media_files WHERE status='missing'"), 0)
	expect(t, value[int](t, q, "SELECT count(*) FROM videos WHERE title='Edited' AND is_favorite=1"), 1)
	expect(t, value[int](t, q, "SELECT position_ms FROM markers WHERE video_id=1"), 12000)
	expect(t, value[int](t, q, "SELECT count(*) FROM videos"), 2)
}

func TestPauseCancelRetryAndRestart(t *testing.T) {
	q, dir := fixture(t)
	fake(t, filepath.Join(dir, "sample.mkv"))
	ctx, cancel := context.WithCancel(t.Context())
	check(t, q.Start(ctx))
	cancel()
	q.Wait()
	expect(t, value[int](t, q, "SELECT count(*) FROM jobs"), 0)
	stmt(t, q, "UPDATE settings SET value='true' WHERE key='queue.paused'")
	id, err := q.Scan(1)
	check(t, err)
	noJob, err := q.claim(0, q.playing())
	check(t, err)
	expect(t, noJob.id, int64(0))
	check(t, q.Cancel(id))
	retried, err := q.Retry(id)
	check(t, err)
	if retried == id {
		t.Fatal("manual retry overwrote history")
	}
	stmt(t, q, "UPDATE settings SET value='false' WHERE key='queue.paused'")
	stale := next(t, q, "scan")
	check(t, q.write(q.recoverJobs))
	expect(t, value[string](t, q, "SELECT status FROM jobs WHERE id=?", id), "cancelled")
	expect(t, value[string](t, q, "SELECT status FROM jobs WHERE id=?", retried), "failed")
	resumed := run(t, q, "scan", "completed")
	if stale.run == resumed.run {
		t.Fatal("resumed an interrupted scan with a stale run ID")
	}
	first := next(t, q, "probe")
	check(t, q.write(q.recoverJobs))
	fresh := next(t, q, "probe")
	expect(t, first.id, fresh.id)
	expect(t, fresh.attempt, 2)
	check(t, q.Cancel(fresh.id))
	check(t, q.write(q.recoverJobs))
	expect(t, value[int](t, q, "SELECT count(*) FROM jobs WHERE status='queued'"), 0)
	retried, err = q.Retry(fresh.id)
	check(t, err)
	expect(t, next(t, q, "probe").id, retried)
	stmt(t, q, "UPDATE jobs SET attempts=max_attempts WHERE id=?", retried)
	check(t, q.write(q.recoverJobs))
	expect(t, value[string](t, q, "SELECT status FROM media_files"), "failed")
	expect(t, value[string](t, q, "SELECT error_message FROM jobs WHERE id=?", retried), "interrupted")
}

func TestCancelQueuedPreservesWorkersAndAllowsRetry(t *testing.T) {
	q, dir := fixture(t)
	for _, name := range []string{"a.mp4", "b.mp4", "c.mp4"} {
		fake(t, filepath.Join(dir, name))
	}
	done := scanRoot(t, q, 1)
	stmt(t, q, "UPDATE jobs SET status='completed',finished_at=? WHERE type='probe' AND media_file_id=1", now())
	stmt(t, q, "UPDATE media_files SET status='ready',duration_ms=1000 WHERE id=1")
	running := next(t, q, "probe")
	ctx, stop := context.WithCancelCause(t.Context())
	defer stop(nil)
	q.active[&running] = stop

	probe := value[int64](t, q, "SELECT id FROM jobs WHERE type='probe' AND status='queued'")
	scan, err := q.Scan(1)
	check(t, err)
	thumb, err := q.GenerateThumbnail(1, nil, nil)
	check(t, err)
	stmt(t, q, "INSERT INTO markers(video_id,name,position_ms,created_at,updated_at) VALUES(1,'Start',0,0,0)")
	check(t, q.write(func(tx *sql.Tx) error { return EnqueueMarkerThumbnail(tx, 1) }))
	marker := value[int64](t, q, "SELECT id FROM jobs WHERE type='marker_thumbnail'")
	stmt(t, q, "UPDATE settings SET value='true' WHERE key='queue.paused'")
	check(t, q.CancelQueued())
	check(t, q.CancelQueued())
	expect(t, value[string](t, q, "SELECT value FROM settings WHERE key='queue.paused'"), "true")
	check(t, ctx.Err())
	check(t, running.check(q.db))
	expect(t, value[string](t, q, "SELECT status FROM media_files WHERE id=?", running.file), "pending")
	expect(t, value[string](t, q, "SELECT status FROM media_files WHERE id=3"), "failed")
	expect(t, value[string](t, q, "SELECT status FROM scan_runs WHERE id=?", done.run), "completed")
	expect(t, value[string](t, q, "SELECT status FROM scan_runs WHERE id=(SELECT scan_run_id FROM jobs WHERE id=?)", scan), "cancelled")
	expect(t, value[int](t, q, "SELECT count(*) FROM jobs WHERE status='queued'"), 0)
	for _, id := range []int64{scan, probe, thumb, marker} {
		expect(t, value[string](t, q, "SELECT status FROM jobs WHERE id=?", id), "cancelled")
		retry, err := q.Retry(id)
		check(t, err)
		expect(t, value[string](t, q, "SELECT status FROM jobs WHERE id=?", retry), "queued")
	}
	expect(t, value[string](t, q, "SELECT status FROM media_files WHERE id=3"), "pending")
}

func TestCancelQueuedDuringScanPreservesPendingConfirmation(t *testing.T) {
	q, dir := fixture(t)
	path := filepath.Join(dir, "original.mp4")
	fake(t, path)
	scanRoot(t, q, 1)
	check(t, os.Remove(path))
	awaiting := scanRoot(t, q, 1)
	other := t.TempDir()
	stmt(t, q, "INSERT INTO media_roots(library_id,name,path) VALUES(1,'Other',?)", other)
	fake(t, filepath.Join(other, "new.mp4"))
	_, err := q.Scan(2)
	check(t, err)
	// Both probes are queued after discovery. Cancelling them must allow
	// the active scan to publish and leave the first folder's decision open.
	q.notify = func() {
		q.notify = func() {}
		check(t, q.CancelQueued())
	}
	finished := run(t, q, "scan", "completed")
	expect(t, value[int](t, q, "SELECT count(*) FROM jobs WHERE type='probe' AND status='cancelled'"), 2)
	expect(t, value[string](t, q, "SELECT status FROM scan_runs WHERE id=?", finished.run), "completed")
	expect(t, value[string](t, q, "SELECT status FROM scan_runs WHERE id=?", awaiting.run), "awaiting_confirmation")
	expect(t, value[string](t, q, "SELECT value FROM settings WHERE key='queue.paused'"), "false")
	check(t, q.Confirm(awaiting.run, false))
}

func TestCancelledPartialScanNeverMarksFilesMissing(t *testing.T) {
	q, dir := fixture(t)
	name := filepath.Join(dir, "original.mp4")
	fake(t, name)
	scanRoot(t, q, 1)
	check(t, os.Remove(name))
	for i := 0; i < 70; i++ {
		fake(t, filepath.Join(dir, fmt.Sprintf("recent-%02d.mkv", i)))
	}
	_, err := q.Scan(1)
	check(t, err)
	j := next(t, q, "scan")
	// Cancel just after the first committed batch, before reconciliation.
	q.notify = func() { q.notify = func() {}; check(t, q.Cancel(j.id)) }
	q.execute(t.Context(), j)
	expect(t, value[string](t, q, "SELECT status FROM jobs WHERE id=?", j.id), "cancelled")
	expect(t, value[int](t, q, "SELECT count(*) FROM media_files WHERE status='missing'"), 0)
	finished := scanRoot(t, q, 1)
	expect(t, value[int](t, q, "SELECT missing_files FROM scan_runs WHERE id=?", finished.run), 1)
	expect(t, value[int](t, q, "SELECT count(*) FROM videos"), 71)
}

func TestQueuedThumbnailDedupAndPlayPriority(t *testing.T) {
	q, dir := fixture(t)
	for _, name := range []string{"a.mp4", "b.mp4"} {
		fake(t, filepath.Join(dir, name))
	}
	scanRoot(t, q, 1)
	stmt(t, q, "UPDATE jobs SET status='completed',finished_at=? WHERE type='probe'", now())
	stmt(t, q, "UPDATE media_files SET status='ready',duration_ms=1000")
	first, err := q.GenerateMissing(1)
	check(t, err)
	expect(t, len(first), 2)
	stmt(t, q, `UPDATE media_libraries SET thumbnail_settings=json_set(thumbnail_settings,'$.rows',2,'$.cols',4)`)
	second, err := q.GenerateMissing(0)
	check(t, err)
	expect(t, len(second), 0)
	expect(t, value[int](t, q, "SELECT json_extract(payload,'$.rows') FROM jobs WHERE id=?", first[1]), 3)
	expect(t, value[int](t, q, "SELECT json_extract(payload,'$.cols') FROM jobs WHERE id=?", first[1]), 3)
	q.playing = func() bool { return true }
	if _, err := q.claim(0, q.playing()); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("dispatched thumbnail during playback")
	}
	at := int64(0)
	capture, err := q.GenerateThumbnail(2, nil, &at)
	check(t, err)
	expect(t, value[string](t, q, "SELECT status FROM jobs WHERE id=?", first[1]), "cancelled")
	j := next(t, q, "thumbnail")
	expect(t, j.id, capture)
	expect(t, j.capture, true)
	check(t, q.Cancel(capture))
	retry, err := q.Retry(capture)
	check(t, err)
	expect(t, value[int](t, q, "SELECT json_extract(payload,'$.position_ms') FROM jobs WHERE id=?", retry), 0)
	check(t, q.Cancel(retry))
	q.playing = func() bool { return false }
	j = next(t, q, "thumbnail")
	check(t, q.write(func(tx *sql.Tx) error { return q.fail(tx, j, yieldToPlayback) }))
	expect(t, value[int](t, q, "SELECT attempts FROM jobs WHERE id=?", j.id), 0)
	stmt(t, q, "UPDATE videos SET id=7 WHERE id=1")
	run(t, q, "thumbnail", "cancelled")
	expect(t, value[int](t, q, "SELECT count(*) FROM jobs WHERE status='queued'"), 0)
	_, err = q.Retry(j.id)
	expect(t, Code(err), "conflict")
}

func TestGenerateMissingAndClearRespectLibraryAndActiveJobs(t *testing.T) {
	q, one := fixture(t)
	two := t.TempDir()
	stmt(t, q, "INSERT INTO media_libraries(name,created_at,updated_at) VALUES('Second',1,1)")
	stmt(t, q, "INSERT INTO media_roots(library_id,name,path) VALUES(2,'Travel',?)", two)
	stmt(t, q, "UPDATE media_libraries SET thumbnail_settings=json_set(thumbnail_settings,'$.jpeg_quality',65) WHERE id=2")
	for i, dir := range []string{one, two} {
		fake(t, filepath.Join(dir, "a.mp4"))
		fake(t, filepath.Join(dir, "b.mp4"))
		scanRoot(t, q, int64(i+1))
	}
	stmt(t, q, "UPDATE jobs SET status='completed',finished_at=? WHERE type='probe'", now())
	stmt(t, q, "UPDATE media_files SET status='ready',duration_ms=1000")
	ids, err := q.GenerateMissing(1)
	check(t, err)
	expect(t, len(ids), 2)
	stale := next(t, q, "thumbnail")
	original := []byte("unchanged upload")
	check(t, q.UploadThumbnail(1, original, "png", 10, 12))
	expect(t, value[string](t, q, "SELECT status FROM jobs WHERE id=?", stale.id), "cancelled")
	_, err = q.Retry(stale.id)
	expect(t, Code(err), "conflict")
	first := value[string](t, q, "SELECT path FROM thumbnails WHERE video_id=1")
	expectImageName(t, first, ".png")
	got, err := os.ReadFile(filepath.Join(q.dir, first))
	check(t, err)
	expect(t, string(got), string(original))
	check(t, q.UploadThumbnail(3, original, "jpeg", 10, 12))
	second := value[string](t, q, "SELECT path FROM thumbnails WHERE video_id=3")
	expectImageName(t, second, ".jpeg")
	ids, err = q.GenerateMissing(0)
	check(t, err)
	expect(t, len(ids), 1)
	expect(t, value[int](t, q, "SELECT json_extract(payload,'$.jpeg_quality') FROM jobs WHERE id=?", ids[0]), 65)
	stale = next(t, q, "thumbnail")
	expect(t, stale.file, int64(2))
	queued, err := q.GenerateThumbnail(1, nil, nil)
	check(t, err)
	expect(t, Code(q.ClearThumbnails(0)), "invalid_request")
	check(t, q.ClearThumbnails(1))
	for _, id := range []int64{stale.id, queued} {
		expect(t, value[string](t, q, "SELECT status FROM jobs WHERE id=?", id), "cancelled")
	}
	expect(t, Code(q.publish(t.Context(), stale, func(*sql.Tx) error {
		t.Fatal("cleared job was allowed to publish")
		return nil
	})), "conflict")
	expect(t, value[int](t, q, "SELECT count(*) FROM thumbnails"), 1)
	expect(t, q.hasThumbnail(first), false)
	expect(t, q.hasThumbnail(second), true)
	expect(t, value[string](t, q, "SELECT status FROM jobs WHERE id=?", ids[0]), "queued")
	check(t, os.Remove(filepath.Join(q.dir, second)))
	ids, err = q.GenerateMissing(2)
	check(t, err)
	expect(t, len(ids), 1)
	expect(t, value[int](t, q, "SELECT media_file_id FROM jobs WHERE id=?", ids[0]), 3)
}

func TestConfinement(t *testing.T) {
	q, dir := fixture(t)
	if _, _, err := openSource(dir, "../other.mp4"); err == nil {
		t.Fatal("traversal allowed")
	}
	outside := t.TempDir()
	fake(t, filepath.Join(outside, "external.mp4"))
	if err := os.Symlink(outside, filepath.Join(dir, "unsafe")); err != nil {
		t.Skip("symlinks unavailable")
	}
	scanRoot(t, q, 1)
	expect(t, value[int](t, q, "SELECT count(*) FROM media_files"), 0)
	if _, _, err := openSource(dir, "unsafe/external.mp4"); err == nil {
		t.Fatal("link escaped media root")
	}
}

func TestLargeSheetsDoNotExhaustQueueMemory(t *testing.T) {
	q, dir := fixture(t)
	fake(t, filepath.Join(dir, "one.mp4"))
	fake(t, filepath.Join(dir, "two.mp4"))
	scanRoot(t, q, 1)
	stmt(t, q, "UPDATE jobs SET status='completed',finished_at=? WHERE type='probe'", now())
	stmt(t, q, "UPDATE media_files SET status='ready',duration_ms=1000")
	stmt(t, q, "UPDATE settings SET value='8' WHERE key='queue.concurrency'")
	stmt(t, q, "UPDATE media_libraries SET thumbnail_settings=json_set(thumbnail_settings,'$.max_edge',8192)")
	_, err := q.GenerateMissing(0)
	check(t, err)
	first := next(t, q, "thumbnail")
	if _, err := q.claim(1, false); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("two 8K sheets were dispatched together")
	}
	_, err = q.Scan(1)
	check(t, err)
	run(t, q, "scan", "completed")
	check(t, q.Cancel(first.id))
	next(t, q, "thumbnail")
}

func TestFrameTimesAndMetadata(t *testing.T) {
	single := newGridSampler(ThumbnailSettings{Rows: 1, Cols: 1}, 60000)
	expect(t, single.positions(0)[0], 30.0)
	grid := newGridSampler(ThumbnailSettings{Rows: 2, Cols: 3}, 60000)
	for i := 0; i < 6; i++ {
		expect(t, grid.positions(i)[0], float64(i*12))
	}
	single = newGridSampler(ThumbnailSettings{Rows: 1, Cols: 1, StartOffset: 3.25, EndOffset: 1}, 60000)
	expect(t, single.positions(0)[0], 31.125)
	grid = newGridSampler(ThumbnailSettings{Rows: 2, Cols: 2, StartOffset: 5, EndOffset: 15}, 90000)
	for i, want := range []string{"5.000000", "28.333333", "51.666667", "75.000000"} {
		expect(t, seconds(grid.positions(i)[0]), want)
	}
	expect(t, ms("NaN"), int64(0))
	expect(t, ms("1.2348"), int64(1235))
	expect(t, stream{Type: "video", PixelFormat: "yuv420p10le"}.bitDepth(), int64(10))
	expect(t, stream{Type: "video", PixelFormat: "yuv420p"}.bitDepth(), int64(8))
}

func TestJPEGQuality(t *testing.T) {
	sheet := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for _, quality := range []int{1, 80, 100} {
		got, err := encode(t.Context(), sheet, ThumbnailSettings{Format: "jpeg", JPEGQuality: quality})
		check(t, err)
		var want bytes.Buffer
		check(t, jpeg.Encode(&want, sheet, &jpeg.Options{Quality: quality}))
		if !bytes.Equal(got, want.Bytes()) {
			t.Fatalf("unexpected JPEG quality for %d", quality)
		}
	}
}

// A synthetic ramp assigns monotonically increasing brightness to the
// original timeline. Check the timestamps of the encoded cells.
func ramp(t *testing.T, path string) {
	t.Helper()
	rampAtRate(t, path, "25")
}

func rampAtRate(t *testing.T, path, rate string) {
	t.Helper()
	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("media tools unavailable")
		}
	}
	var frames bytes.Buffer
	for i := 0; i < 200; i++ {
		frames.Write(bytes.Repeat([]byte{byte(26 + i)}, 160*90))
	}
	cmd := exec.CommandContext(t.Context(), "ffmpeg", "-v", "error", "-f", "rawvideo", "-pixel_format", "gray",
		"-video_size", "160x90", "-framerate", rate, "-i", "pipe:0", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-preset", "ultrafast", "-crf", "10", path)
	cmd.Stdin = &frames
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture: %v: %s", err, out)
	}
}

func TestRealProbeAndAllThumbnailGrids(t *testing.T) {
	q, dir := fixture(t)
	path := filepath.Join(dir, "sample #1%.mp4")
	rampAtRate(t, path, "5/2")
	scanRoot(t, q, 1)
	run(t, q, "probe", "completed")
	expect(t, value[int](t, q, "SELECT duration_ms FROM media_files"), 80000)
	expect(t, value[string](t, q, "SELECT codec FROM media_streams"), "h264")
	expect(t, value[int](t, q, "SELECT count(*) FROM jobs WHERE type='thumbnail'"), 0)
	stmt(t, q, `UPDATE media_libraries SET thumbnail_settings=json_set(thumbnail_settings,'$.format','webp')`)
	ids, err := q.GenerateMissing(1)
	check(t, err)
	expect(t, len(ids), 1)
	expect(t, value[int](t, q, `SELECT json_extract(payload,'$.max_edge') FROM jobs WHERE type='thumbnail'`), 1080)
	run(t, q, "thumbnail", "completed")
	last := value[string](t, q, "SELECT path FROM thumbnails")
	expectImageName(t, last, ".webp")
	data, err := os.ReadFile(filepath.Join(q.dir, last))
	check(t, err)
	expect(t, string(data[8:12]), "WEBP")
	for rows := 1; rows <= 4; rows++ {
		for cols := 1; cols <= 4; cols++ {
			_, err := q.GenerateThumbnail(1, &ThumbnailSettings{Rows: rows, Cols: cols, MaxEdge: 1920, Format: "jpeg", JPEGQuality: 80}, nil)
			check(t, err)
			run(t, q, "thumbnail", "completed")
			if _, err = os.Stat(filepath.Join(q.dir, last)); !os.IsNotExist(err) {
				t.Fatal("prior image not retired")
			}
			last = value[string](t, q, "SELECT path FROM thumbnails")
			expectImageName(t, last, ".jpeg")
			data, err = os.ReadFile(filepath.Join(q.dir, last))
			check(t, err)
			img, err := jpeg.Decode(bytes.NewReader(data))
			check(t, err)
			w, h := img.Bounds().Dx()/cols, img.Bounds().Dy()/rows
			expect(t, w, 160)
			expect(t, h, 90)
			if math.Abs(float64(w)/float64(h)-16.0/9) > 0.02 {
				t.Fatalf("wrong cell aspect ratio: %d by %d", w, h)
			}
			for i := 0; i < rows*cols; i++ {
				r, _, _, _ := img.At((i%cols)*w+w/2, (i/cols)*h+h/2).RGBA()
				want := 126.0
				if rows*cols > 1 {
					want = 26 + min(199, math.Ceil(200*float64(i)/float64(rows*cols-1)))
				}
				if math.Abs(float64(r>>8)-want) > 6 {
					t.Fatalf("%dx%d cell %d: brightness %d, expected %.1f", rows, cols, i, r>>8, want)
				}
			}
		}
	}
	_, err = q.GenerateThumbnail(1, nil, nil)
	check(t, err)
	fake(t, path)
	run(t, q, "thumbnail", "failed")
	expect(t, value[string](t, q, "SELECT path FROM thumbnails"), last)
	_, err = os.Stat(filepath.Join(q.dir, last))
	check(t, err)
	_, err = q.Reprobe(1)
	check(t, err)
	bad := run(t, q, "probe", "failed")
	expect(t, value[string](t, q, "SELECT error_message FROM jobs WHERE id=?", bad.id), "probe_failed")
	expect(t, value[int](t, q, "SELECT count(*) FROM media_streams"), 0)
}

func TestLongEdgeLimitsFinalSheetAndSingleFrame(t *testing.T) {
	q, dir := fixture(t)
	rampAtRate(t, filepath.Join(dir, "sample.mp4"), "5/2")
	scanRoot(t, q, 1)
	run(t, q, "probe", "completed")
	stale, err := q.GenerateThumbnail(1, nil, nil)
	check(t, err)
	for _, g := range []struct{ rows, cols, edge, width, height int }{
		{4, 4, 321, 320, 180},
		{1, 1, 101, 101, 57},
		{4, 1, 201, 89, 200},
		{1, 4, 203, 200, 28},
		{2, 3, 301, 300, 112},
		{1, 1, 16, 16, 9},
		{1, 1, 8192, 160, 90},
	} {
		id, err := q.GenerateThumbnail(1, &ThumbnailSettings{Rows: g.rows, Cols: g.cols, MaxEdge: g.edge, Format: "jpeg", JPEGQuality: 80}, nil)
		check(t, err)
		expect(t, value[int](t, q, "SELECT json_extract(payload,'$.max_edge') FROM jobs WHERE id=?", id), g.edge)
		run(t, q, "thumbnail", "completed")
		expect(t, value[int](t, q, "SELECT width FROM thumbnails"), g.width)
		expect(t, value[int](t, q, "SELECT height FROM thumbnails"), g.height)
	}
	expect(t, value[string](t, q, "SELECT status FROM jobs WHERE id=?", stale), "cancelled")
}

func TestOneFramePortraitClip(t *testing.T) {
	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("media tools unavailable")
		}
	}
	q, dir := fixture(t)
	file := filepath.Join(dir, "frame.mp4")
	cmd := exec.CommandContext(t.Context(), "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=c=red:size=90x160:rate=25",
		"-frames:v", "1", "-c:v", "libx264", "-pix_fmt", "yuv420p", file)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture: %v: %s", err, out)
	}
	stmt(t, q, `UPDATE media_libraries SET thumbnail_settings=json_set(thumbnail_settings,'$.rows',2,'$.cols',3,'$.max_edge',181)`)
	scanRoot(t, q, 1)
	run(t, q, "probe", "completed")
	_, err := q.GenerateMissing(0)
	check(t, err)
	run(t, q, "thumbnail", "completed")
	path := value[string](t, q, "SELECT path FROM thumbnails")
	data, err := os.ReadFile(filepath.Join(q.dir, path))
	check(t, err)
	img, err := jpeg.Decode(bytes.NewReader(data))
	check(t, err)
	expect(t, img.Bounds().Size(), image.Pt(90, 160))
	r, g, b, _ := img.At(45, 80).RGBA()
	if r>>8 < 220 || g>>8 > 20 || b>>8 > 20 {
		t.Fatal("expected the single red frame")
	}
}

func TestSamplingOffsetsFollowRemainingInterval(t *testing.T) {
	q, dir := fixture(t)
	ramp(t, filepath.Join(dir, "sample.mp4"))
	scanRoot(t, q, 1)
	run(t, q, "probe", "completed")
	settings := ThumbnailSettings{Rows: 1, Cols: 2, StartOffset: 4.125, EndOffset: 0.875, MaxEdge: 1920, Format: "jpeg", JPEGQuality: 80}
	_, err := q.GenerateThumbnail(1, &settings, nil)
	check(t, err)
	run(t, q, "thumbnail", "completed")
	path := value[string](t, q, "SELECT path FROM thumbnails")
	data, err := os.ReadFile(filepath.Join(q.dir, path))
	check(t, err)
	img, err := jpeg.Decode(bytes.NewReader(data))
	check(t, err)
	expect(t, img.Bounds().Size(), image.Pt(160, 90))
	r, _, _, _ := img.At(80, 45).RGBA()
	if math.Abs(float64(r>>8)-(26+5.625*25)) > 6 {
		t.Fatal("expected the midpoint of the 4.125s–7.125s interval")
	}
	for _, end := range []float64{3.875, 4, 9} {
		settings.EndOffset = end
		_, err = q.GenerateThumbnail(1, &settings, nil)
		check(t, err)
		j := run(t, q, "thumbnail", "failed")
		expect(t, value[string](t, q, "SELECT error_message FROM jobs WHERE id=?", j.id), "invalid_offsets")
		expect(t, value[string](t, q, "SELECT path FROM thumbnails"), path)
		_, err = os.Stat(filepath.Join(q.dir, path))
		check(t, err)
	}
}

func TestFrameFromPlaybackAndQueuedSettingsSnapshot(t *testing.T) {
	q, dir := fixture(t)
	ramp(t, filepath.Join(dir, "sample.mp4"))
	scanRoot(t, q, 1)
	run(t, q, "probe", "completed")
	stmt(t, q, `UPDATE media_libraries SET thumbnail_settings=json_set(thumbnail_settings,'$.rows',1,'$.cols',2,'$.max_edge',154)`)
	_, err := q.GenerateMissing(1)
	check(t, err)
	stmt(t, q, `UPDATE media_libraries SET thumbnail_settings=json_set(thumbnail_settings,'$.rows',4,'$.cols',4,'$.max_edge',100,'$.start_offset',10)`)
	run(t, q, "thumbnail", "completed")
	expect(t, value[int](t, q, "SELECT width FROM thumbnails"), 154)
	jobs, err := q.GenerateMissing(1)
	check(t, err)
	expect(t, len(jobs), 0)
	q.playing = func() bool { return true }
	for _, position := range []int64{-1, 8001} {
		_, err = q.GenerateThumbnail(1, nil, &position)
		expect(t, Code(err), "invalid_request")
	}
	for _, position := range []int64{0, 1520, 8000} {
		id, err := q.GenerateThumbnail(1, nil, &position)
		check(t, err)
		j := run(t, q, "thumbnail", "completed")
		expect(t, j.id, id)
		expect(t, value[string](t, q, "SELECT payload FROM jobs WHERE id=?", id), "{}")
		path := value[string](t, q, "SELECT path FROM thumbnails")
		expectImageName(t, path, ".jpeg")
		data, err := os.ReadFile(filepath.Join(q.dir, path))
		check(t, err)
		img, err := jpeg.Decode(bytes.NewReader(data))
		check(t, err)
		expect(t, img.Bounds().Dx(), 100)
		expect(t, img.Bounds().Dy(), 56)
		r, _, _, _ := img.At(50, 28).RGBA()
		if math.Abs(float64(r>>8)-(26+float64(position)/40)) > 6 {
			t.Fatalf("frame at %dms has unexpected brightness %d", position, r>>8)
		}
	}
	_, err = q.Reprobe(1)
	check(t, err)
	run(t, q, "probe", "completed")
	jobs, err = q.GenerateMissing(1)
	check(t, err)
	expect(t, len(jobs), 0)
	expect(t, value[int](t, q, "SELECT count(*) FROM jobs WHERE status='queued'"), 0)
}

func TestDispatcherSurvivesCorruptFile(t *testing.T) {
	q, dir := fixture(t)
	fake(t, filepath.Join(dir, "a.mp4"))
	ramp(t, filepath.Join(dir, "b.mp4"))
	var playing atomic.Bool
	playing.Store(true)
	q.playing = playing.Load
	ctx, cancel := context.WithCancel(t.Context())
	check(t, q.Start(ctx))
	defer func() { cancel(); q.Wait() }()
	_, err := q.Scan(1)
	check(t, err)
	waitFor := func(query string) {
		t.Helper()
		deadline := time.Now().Add(45 * time.Second)
		for !value[bool](t, q, query) {
			if time.Now().After(deadline) {
				t.Fatalf("timeout: %s", query)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	waitFor("SELECT count(*)=2 FROM jobs WHERE type='probe' AND status IN ('failed','completed')")
	expect(t, value[int](t, q, "SELECT count(*) FROM jobs WHERE type='thumbnail'"), 0)
	_, err = q.GenerateMissing(1)
	check(t, err)
	waitFor("SELECT count(*)=1 FROM jobs WHERE type='thumbnail' AND status='queued'")
	expect(t, value[int](t, q, "SELECT count(*) FROM media_files WHERE status='failed'"), 1)
	stmt(t, q, "UPDATE settings SET value='true' WHERE key='queue.paused'")
	playing.Store(false)
	time.Sleep(350 * time.Millisecond)
	expect(t, value[int](t, q, "SELECT attempts FROM jobs WHERE type='thumbnail'"), 0)
	stmt(t, q, "UPDATE settings SET value='false' WHERE key='queue.paused'")
	waitFor("SELECT count(*)=1 FROM thumbnails")
}
