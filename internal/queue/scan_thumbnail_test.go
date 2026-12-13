package queue

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDisabledThumbnailsOnlyBlockGrids(t *testing.T) {
	q, dir := fixture(t)
	ramp(t, filepath.Join(dir, "clip.mp4"))
	expect(t, value[string](t, q, "SELECT thumbnail_mode FROM media_libraries"), "manual")
	stmt(t, q, "UPDATE media_libraries SET thumbnail_mode='auto'")
	scanRoot(t, q, 1)
	// A probe in flight must not start a new grid after generation is disabled.
	stmt(t, q, "UPDATE media_libraries SET thumbnail_mode='disabled'")
	run(t, q, "probe", "completed")
	scanRoot(t, q, 1)
	expect(t, value[int](t, q, "SELECT count(*) FROM jobs WHERE type='thumbnail'"), 0)
	_, err := q.GenerateMissing(1)
	expect(t, Code(err), "thumbnail_generation_disabled")
	ids, err := q.GenerateMissing(0)
	check(t, err)
	expect(t, len(ids), 0)

	stmt(t, q, "UPDATE media_libraries SET thumbnail_mode='manual'")
	grid, err := q.GenerateThumbnail(1, nil, nil)
	check(t, err)
	check(t, q.Cancel(grid))
	stmt(t, q, "UPDATE media_libraries SET thumbnail_mode='disabled'")
	_, err = q.Retry(grid)
	expect(t, Code(err), "thumbnail_generation_disabled")

	at := int64(0)
	capture, err := q.GenerateThumbnail(1, nil, &at)
	check(t, err)
	check(t, q.Cancel(capture))
	retry, err := q.Retry(capture)
	check(t, err)
	// Rejected generation must not cancel the pending frame capture.
	_, err = q.GenerateThumbnail(1, nil, nil)
	expect(t, Code(err), "thumbnail_generation_disabled")
	expect(t, run(t, q, "thumbnail", "completed").id, retry)
	expect(t, value[int](t, q, "SELECT count(*) FROM thumbnails"), 1)
	check(t, q.UploadThumbnail(1, []byte("replacement"), "png", 10, 10))
	stmt(t, q, "INSERT INTO markers(video_id,name,position_ms,created_at,updated_at) VALUES(1,'Frame',0,0,0)")
	check(t, q.write(func(tx *sql.Tx) error { return EnqueueMarkerThumbnail(tx, 1) }))
	run(t, q, "marker_thumbnail", "completed")
	check(t, q.ClearThumbnails(1))
	expect(t, value[int](t, q, "SELECT count(*) FROM thumbnails"), 0)
	expect(t, value[int](t, q, "SELECT count(*) FROM marker_thumbnails"), 1)
}

func TestScanThumbnailsForReadyFiles(t *testing.T) {
	q, home := fixture(t)
	travel, other := t.TempDir(), t.TempDir()
	stmt(t, q, "INSERT INTO media_libraries(name,created_at,updated_at) VALUES('Other',1,1)")
	stmt(t, q, "INSERT INTO media_roots(library_id,name,path) VALUES(1,'Travel',?),(2,'Other',?)", travel, other)
	for i, dir := range []string{home, travel, other} {
		fake(t, filepath.Join(dir, "clip.mp4"))
		scanRoot(t, q, int64(i+1))
	}
	stmt(t, q, "UPDATE jobs SET status='completed',finished_at=? WHERE type='probe'", now())
	stmt(t, q, "UPDATE media_files SET status='ready',duration_ms=1000")
	count := func() int { return value[int](t, q, "SELECT count(*) FROM jobs WHERE type='thumbnail'") }
	scanRoot(t, q, 1)
	expect(t, count(), 0)
	stmt(t, q, "UPDATE media_libraries SET thumbnail_mode='auto' WHERE id=1")
	scan := scanRoot(t, q, 1)
	expect(t, count(), 1)
	expect(t, value[int64](t, q, "SELECT scan_run_id FROM jobs WHERE type='thumbnail'"), scan.run)
	expect(t, value[int64](t, q, "SELECT media_file_id FROM jobs WHERE type='thumbnail'"), int64(1))
	// Scanning all folders skips the existing work and the opted-out library.
	ids, err := q.ScanScope(0, 0)
	check(t, err)
	expect(t, len(ids), 3)
	for range ids {
		run(t, q, "scan", "completed")
	}
	expect(t, count(), 2)
	expect(t, value[int](t, q, "SELECT count(*) FROM jobs WHERE type='thumbnail' AND media_file_id=2"), 1)
	expect(t, value[int](t, q, "SELECT count(*) FROM jobs WHERE type='probe'"), 3)
	ids, err = q.GenerateMissing(1)
	check(t, err)
	expect(t, len(ids), 0)

	// A manual upload wins over the pending job. If the image disappears
	// from disk, a later scan should repair it even if its row still exists.
	check(t, q.UploadThumbnail(1, []byte("original"), "png", 10, 12))
	path := value[string](t, q, "SELECT path FROM thumbnails WHERE video_id=1")
	scanRoot(t, q, 1)
	expect(t, count(), 2)
	check(t, os.Remove(filepath.Join(q.dir, path)))
	scanRoot(t, q, 1)
	expect(t, count(), 3)
	running := next(t, q, "thumbnail")
	scanRoot(t, q, running.root)
	expect(t, count(), 3)
}

func TestScanThumbnailsAfterSuccessfulProbe(t *testing.T) {
	q, dir := fixture(t)
	path := filepath.Join(dir, "a.mp4")
	ramp(t, path)
	fake(t, filepath.Join(dir, "b.mp4"))
	stmt(t, q, `UPDATE media_libraries SET thumbnail_mode='auto',
		thumbnail_settings=json_set(thumbnail_settings,'$.rows',1,'$.cols',1,'$.jpeg_quality',63)`)
	_, err := q.Scan(1)
	check(t, err)
	stmt(t, q, `UPDATE media_libraries SET thumbnail_mode='manual',
		thumbnail_settings=json_set(thumbnail_settings,'$.jpeg_quality',85)`)
	scan := run(t, q, "scan", "completed")
	const count = "SELECT count(*) FROM jobs WHERE type='thumbnail'"
	expect(t, value[int](t, q, count), 0)
	run(t, q, "probe", "completed")
	run(t, q, "probe", "failed")
	expect(t, value[int](t, q, count), 1)
	expect(t, value[int](t, q, `SELECT json_extract(payload,'$.jpeg_quality') FROM jobs WHERE type='thumbnail'`), 63)
	expect(t, value[bool](t, q, `SELECT json_extract(payload,'$.missing_only') FROM jobs WHERE type='thumbnail'`), true)
	image := run(t, q, "thumbnail", "completed")
	expect(t, image.run, scan.run)
	stored := value[string](t, q, "SELECT path FROM thumbnails")
	expect(t, q.hasThumbnail(stored), true)

	// A changed source still keeps its existing image. Clearing it does
	// not turn the standalone Analyze again action into a scan.
	stmt(t, q, "UPDATE media_libraries SET thumbnail_mode='auto'")
	stamp := time.Now().Add(-time.Hour)
	check(t, os.Chtimes(path, stamp, stamp))
	scanRoot(t, q, 1)
	run(t, q, "probe", "completed")
	expect(t, value[int](t, q, count), 1)
	expect(t, value[string](t, q, "SELECT path FROM thumbnails"), stored)
	check(t, q.ClearThumbnails(1))
	_, err = q.Reprobe(1)
	check(t, err)
	run(t, q, "probe", "completed")
	expect(t, value[int](t, q, count), 1)
}

func TestScanThumbnailsWithPendingProbe(t *testing.T) {
	q, dir := fixture(t)
	ramp(t, filepath.Join(dir, "clip.mp4"))
	scanRoot(t, q, 1)
	probe := next(t, q, "probe")
	stmt(t, q, "UPDATE media_libraries SET thumbnail_mode='auto'")
	scan := scanRoot(t, q, 1)
	q.execute(t.Context(), probe)
	expect(t, value[int](t, q, "SELECT count(*) FROM jobs WHERE type='probe'"), 1)
	expect(t, value[int64](t, q, "SELECT scan_run_id FROM jobs WHERE type='thumbnail'"), scan.run)

	// Clear also fences a future follow-up while analysis is in flight.
	check(t, q.ClearThumbnails(1))
	_, err := q.Reprobe(1)
	check(t, err)
	scanRoot(t, q, 1)
	check(t, q.ClearThumbnails(1))
	run(t, q, "probe", "completed")
	expect(t, value[int](t, q, "SELECT count(*) FROM jobs WHERE type='thumbnail' AND status='queued'"), 0)
	scanRoot(t, q, 1)
	expect(t, value[int](t, q, "SELECT count(*) FROM jobs WHERE type='thumbnail' AND status='queued'"), 1)
}
