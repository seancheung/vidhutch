package queue

import (
	"bytes"
	"context"
	"database/sql"
	"image/jpeg"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
)

func TestMarkerThumbnailCancellationAndRetry(t *testing.T) {
	q, dir := fixture(t)
	fake(t, filepath.Join(dir, "sample.mp4"))
	scanRoot(t, q, 1)
	check(t, q.Cancel(next(t, q, "probe").id))
	stmt(t, q, "UPDATE media_files SET status='ready',duration_ms=8000")
	stmt(t, q, `INSERT INTO markers(video_id,name,position_ms,created_at,updated_at)
		VALUES(1,'Start',0,0,0),(1,'Middle',4000,0,0)`)
	enqueue := func(id int64) error {
		return q.write(func(tx *sql.Tx) error { return EnqueueMarkerThumbnail(tx, id) })
	}
	check(t, enqueue(1))
	check(t, enqueue(2))
	expect(t, Code(enqueue(1)), "conflict")
	_, err := q.GenerateThumbnail(1, nil, nil)
	check(t, err)
	check(t, q.ClearThumbnails(1))
	expect(t, value[int](t, q, "SELECT count(*) FROM jobs WHERE status='queued' AND type='marker_thumbnail'"), 2)

	stale := next(t, q, "marker_thumbnail")
	check(t, q.write(func(tx *sql.Tx) error {
		cancelled, err := CancelMarkerThumbnail(tx, 1)
		if err != nil {
			return err
		}
		expect(t, cancelled, true)
		if _, err = tx.Exec("UPDATE markers SET position_ms=1234 WHERE id=1"); err != nil {
			return err
		}
		return EnqueueMarkerThumbnail(tx, 1)
	}))
	expect(t, Code(q.publish(t.Context(), stale, func(*sql.Tx) error {
		t.Fatal("cancelled marker capture reached publication")
		return nil
	})), "conflict")
	_, err = q.Retry(stale.id)
	expect(t, Code(err), "conflict")
	second := next(t, q, "marker_thumbnail")
	check(t, q.Cancel(second.id))
	retry, err := q.Retry(second.id)
	check(t, err)
	check(t, q.Cancel(retry))
	stmt(t, q, "DELETE FROM markers WHERE id=2")
	_, err = q.Retry(retry)
	expect(t, Code(err), "conflict")
	latest := next(t, q, "marker_thumbnail")
	expect(t, value[int](t, q, "SELECT json_extract(payload,'$.position_ms') FROM jobs WHERE id=?", latest.id), 1234)
	_, err = q.Reprobe(1)
	check(t, err)
	expect(t, value[string](t, q, "SELECT status FROM jobs WHERE id=?", latest.id), "cancelled")
	_, err = q.Retry(latest.id)
	expect(t, Code(err), "source_changed")
}

func TestMarkerThumbnailsDuringPlayback(t *testing.T) {
	q, dir := fixture(t)
	ramp(t, filepath.Join(dir, "sample.mp4"))
	scanRoot(t, q, 1)
	run(t, q, "probe", "completed")
	q.playing = func() bool { return true }
	stmt(t, q, `UPDATE media_libraries SET thumbnail_settings=json_set(thumbnail_settings,'$.format','webp','$.max_edge',32)`)
	_, err := q.GenerateMissing(1)
	check(t, err)
	for i, position := range []int{0, 4000, 7999} {
		stmt(t, q, "INSERT INTO markers(video_id,name,position_ms,created_at,updated_at) VALUES(1,'Frame',?,0,0)", position)
		check(t, q.write(func(tx *sql.Tx) error { return EnqueueMarkerThumbnail(tx, int64(i+1)) }))
	}
	stale := next(t, q, "marker_thumbnail")
	check(t, q.write(q.recoverJobs))
	var paths []string
	for i, brightness := range []int{26, 126, 225} {
		j := run(t, q, "marker_thumbnail", "completed")
		if i == 0 {
			expect(t, j.id, stale.id)
			expect(t, j.attempt, stale.attempt+1)
		}
		name := value[string](t, q, "SELECT path FROM marker_thumbnails WHERE marker_id=?", i+1)
		expectImageName(t, name, ".jpeg")
		paths = append(paths, filepath.Join(q.markerDir, name))
		data, err := os.ReadFile(paths[i])
		check(t, err)
		image, err := jpeg.Decode(bytes.NewReader(data))
		check(t, err)
		expect(t, image.Bounds().Dx(), 160)
		expect(t, image.Bounds().Dy(), 90)
		r, _, _, _ := image.At(80, 45).RGBA()
		if math.Abs(float64(r>>8)-float64(brightness)) > 6 {
			t.Fatalf("marker %d: got brightness %d, expected %d", i+1, r>>8, brightness)
		}
	}
	expect(t, value[string](t, q, "SELECT status FROM jobs WHERE type='thumbnail'"), "queued")
	expect(t, value[int](t, q, "SELECT count(*) FROM thumbnails"), 0)
	check(t, q.UploadThumbnail(1, []byte("video image"), "png", 1, 1))
	check(t, q.ClearThumbnails(1))
	expect(t, value[int](t, q, "SELECT count(*) FROM marker_thumbnails"), 3)

	// A stale job cannot publish to a marker whose position no longer matches,
	// even if the change bypassed the normal cancellation path.
	stmt(t, q, "INSERT INTO markers(video_id,name,position_ms,created_at,updated_at) VALUES(1,'Moved',2000,0,0)")
	check(t, q.write(func(tx *sql.Tx) error { return EnqueueMarkerThumbnail(tx, 4) }))
	stmt(t, q, "UPDATE markers SET position_ms=3000 WHERE id=4")
	run(t, q, "marker_thumbnail", "cancelled")
	expect(t, value[int](t, q, "SELECT count(*) FROM marker_thumbnails WHERE marker_id=4"), 0)
	for _, path := range paths {
		_, err := os.Stat(path)
		check(t, err)
	}
	files, err := os.ReadDir(q.markerDir)
	check(t, err)
	expect(t, len(files), len(paths))
	files, err = os.ReadDir(q.dir)
	check(t, err)
	expect(t, len(files), 0)
	stmt(t, q, "DELETE FROM markers WHERE id=1")
	expect(t, value[int](t, q, "SELECT count(*) FROM marker_thumbnails"), 2)
}

func TestThumbnailStartupCleanup(t *testing.T) {
	q, root := fixture(t)
	fake(t, filepath.Join(root, "video.mp4"))
	scanRoot(t, q, 1)
	check(t, q.Cancel(next(t, q, "probe").id))
	check(t, q.UploadThumbnail(1, []byte("upload"), "jpeg", 1, 1))
	video := value[string](t, q, "SELECT path FROM thumbnails")
	marker := uuid.NewString() + ".jpeg"
	stmt(t, q, "INSERT INTO markers(video_id,name,position_ms,created_at,updated_at) VALUES(1,'Frame',0,0,0)")
	stmt(t, q, "INSERT INTO marker_thumbnails(marker_id,path,generated_at) VALUES(1,?,1)", marker)
	fake(t, filepath.Join(q.markerDir, marker))

	// A name still referenced in the other directory is an orphan here.
	trees := []struct{ dir, live, orphan string }{
		{q.dir, video, marker},
		{q.markerDir, marker, video},
	}
	for _, tree := range trees {
		fake(t, filepath.Join(tree.dir, tree.orphan))
		fake(t, filepath.Join(tree.dir, "unrelated.jpeg"))
	}
	ctx, cancel := context.WithCancel(t.Context())
	err := q.Start(ctx)
	cancel()
	check(t, err)
	q.Wait()
	for _, tree := range trees {
		for _, name := range []string{tree.live, "unrelated.jpeg"} {
			_, err := os.Stat(filepath.Join(tree.dir, name))
			check(t, err)
		}
		if _, err := os.Stat(filepath.Join(tree.dir, tree.orphan)); !os.IsNotExist(err) {
			t.Fatalf("orphan %s in %s was not removed: %v", tree.orphan, tree.dir, err)
		}
	}
}
