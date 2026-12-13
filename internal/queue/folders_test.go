package queue

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func TestValidateDirectorySelection(t *testing.T) {
	mount := t.TempDir()
	fake(t, filepath.Join(mount, "movies", "cut", "sample.mp4"))
	check(t, ValidateDirectory(mount, ""))
	check(t, ValidateDirectory(mount, "movies"))
	check(t, ValidateDirectory(mount, "movies/cut"))
	for _, name := range []string{"movies/cut/sample.mp4", "..", "/movies", "MOVIES", "movies//cut", "movies/..", "movies\\cut", "movies/./cut", "@eaDir", "#recycle", "missing"} {
		if ValidateDirectory(mount, name) == nil {
			t.Fatalf("invalid folder accepted: %q", name)
		}
	}
	if err := os.Symlink(filepath.Join(mount, "movies"), filepath.Join(mount, "alias")); err == nil {
		if ValidateDirectory(mount, "alias/cut") == nil || ValidateDirectory(filepath.Join(mount, "alias"), "") == nil {
			t.Fatal("selected directory link accepted")
		}
	}
}

func TestScanUsesSubfolderSettingAtEnqueue(t *testing.T) {
	q, dir := fixture(t)
	fake(t, filepath.Join(dir, "top.mp4"))
	fake(t, filepath.Join(dir, "clips", "child.mp4"))
	fake(t, filepath.Join(dir, "clips", "archive", "nested.mp4"))
	stmt(t, q, "UPDATE media_roots SET include_subfolders=0 WHERE id=1")
	_, err := q.Scan(1)
	check(t, err)
	stmt(t, q, "UPDATE media_roots SET include_subfolders=1 WHERE id=1")
	first := run(t, q, "scan", "completed")
	expect(t, value[int](t, q, "SELECT total_files FROM scan_runs WHERE id=?", first.run), 1)
	expect(t, value[string](t, q, "SELECT relative_path FROM media_files"), "top.mp4")
	expect(t, value[int](t, q, "SELECT count(*) FROM jobs WHERE type='probe'"), 1)

	second := scanRoot(t, q, 1)
	expect(t, value[int](t, q, "SELECT new_files FROM scan_runs WHERE id=?", second.run), 2)
	expect(t, value[int](t, q, "SELECT count(*) FROM videos"), 3)
}

func TestScanExcludesAndRestoresIndexedSubfolders(t *testing.T) {
	q, dir := fixture(t)
	fake(t, filepath.Join(dir, "top.mp4"))
	fake(t, filepath.Join(dir, "clips", "child.mp4"))
	scanRoot(t, q, 1)
	child := value[int64](t, q, "SELECT id FROM videos WHERE title='child'")
	stmt(t, q, "UPDATE videos SET title='Edited' WHERE id=?", child)

	stmt(t, q, "UPDATE media_roots SET include_subfolders=0 WHERE id=1")
	restricted := scanRoot(t, q, 1)
	expect(t, value[int](t, q, "SELECT missing_files FROM scan_runs WHERE id=?", restricted.run), 1)
	expect(t, value[string](t, q, "SELECT relative_path FROM media_files WHERE status='missing'"), "clips/child.mp4")
	expect(t, value[string](t, q, "SELECT j.status FROM jobs j JOIN videos v ON v.media_file_id=j.media_file_id WHERE v.id=?", child), "cancelled")
	expect(t, value[int](t, q, "SELECT count(*) FROM jobs WHERE type='probe' AND status='queued'"), 1)

	stmt(t, q, "UPDATE media_roots SET include_subfolders=1 WHERE id=1")
	restored := scanRoot(t, q, 1)
	expect(t, value[int](t, q, "SELECT new_files FROM scan_runs WHERE id=?", restored.run), 0)
	expect(t, value[int](t, q, "SELECT count(*) FROM videos"), 2)
	expect(t, value[int64](t, q, `SELECT v.id FROM videos v JOIN media_files f ON v.media_file_id=f.id
		WHERE v.title='Edited' AND f.relative_path='clips/child.mp4' AND f.status!='missing'`), child)
}

func TestExcludingAllSubfoldersDoesNotNeedConfirmation(t *testing.T) {
	q, dir := fixture(t)
	fake(t, filepath.Join(dir, "clips", "child.mp4"))
	scanRoot(t, q, 1)
	stmt(t, q, "UPDATE media_roots SET include_subfolders=0 WHERE id=1")
	empty := scanRoot(t, q, 1)
	expect(t, value[string](t, q, "SELECT status FROM scan_runs WHERE id=?", empty.run), "completed")
	expect(t, value[int](t, q, "SELECT missing_files FROM scan_runs WHERE id=?", empty.run), 1)
	expect(t, value[string](t, q, "SELECT status FROM media_files"), "missing")
}

func TestTopLevelScanStillConfirmsMissingTopLevelFiles(t *testing.T) {
	q, dir := fixture(t)
	top := filepath.Join(dir, "top.mp4")
	fake(t, top)
	fake(t, filepath.Join(dir, "clips", "child.mp4"))
	initial := scanRoot(t, q, 1)
	expect(t, value[int](t, q, "SELECT total_files FROM scan_runs WHERE id=?", initial.run), 2)

	check(t, os.Remove(top))
	stmt(t, q, "UPDATE media_roots SET include_subfolders=0 WHERE id=1")
	pending := scanRoot(t, q, 1)
	expect(t, value[string](t, q, "SELECT status FROM scan_runs WHERE id=?", pending.run), "awaiting_confirmation")
	expect(t, value[int](t, q, "SELECT count(*) FROM media_files WHERE status='missing'"), 0)
	// Confirmation must recheck the original scope even after a folder edit.
	stmt(t, q, "UPDATE media_roots SET include_subfolders=1 WHERE id=1")
	check(t, q.Confirm(pending.run, true))
	expect(t, value[int](t, q, "SELECT missing_files FROM scan_runs WHERE id=?", pending.run), 2)
	expect(t, value[int](t, q, "SELECT count(*) FROM media_files WHERE status='missing'"), 2)
}

func disableFolder(t *testing.T, q *Queue) {
	t.Helper()
	check(t, q.write(func(tx *sql.Tx) error {
		if err := CancelFolderTx(tx, 1); err != nil {
			return err
		}
		_, err := tx.Exec("UPDATE media_roots SET enabled=0 WHERE id=1")
		return err
	}))
}

func TestDisableDuringDiscoveryCannotReconcileAfterReenable(t *testing.T) {
	q, dir := fixture(t)
	original := filepath.Join(dir, "original.mp4")
	fake(t, original)
	scanRoot(t, q, 1)
	check(t, os.Remove(original))
	fake(t, filepath.Join(dir, "another.mp4"))
	_, err := q.Scan(1)
	check(t, err)
	scan := next(t, q, "scan")
	q.notify = func() {
		q.notify = func() {}
		// Disable after discovery committed, before missing reconciliation.
		disableFolder(t, q)
		stmt(t, q, "UPDATE media_roots SET enabled=1 WHERE id=1")
	}
	q.execute(t.Context(), scan)
	expect(t, value[string](t, q, "SELECT status FROM jobs WHERE id=?", scan.id), "cancelled")
	expect(t, value[string](t, q, "SELECT status FROM scan_runs WHERE id=?", scan.run), "cancelled")
	expect(t, value[int](t, q, "SELECT count(*) FROM videos"), 2)
	expect(t, value[int](t, q, "SELECT count(*) FROM media_files WHERE status='missing'"), 0)
	expect(t, value[int](t, q, "SELECT count(*) FROM jobs WHERE status IN ('queued','running')"), 0)
	check(t, q.write(q.recoverJobs))
	expect(t, value[int](t, q, "SELECT count(*) FROM jobs WHERE status='queued'"), 0)
}

func TestRemoveFolderBetweenDiscoveryAndReconciliation(t *testing.T) {
	q, dir := fixture(t)
	fake(t, filepath.Join(dir, "sample.mp4"))
	_, err := q.Scan(1)
	check(t, err)
	scan := next(t, q, "scan")
	var oldVideo int64
	q.notify = func() {
		q.notify = func() {}
		oldVideo = value[int64](t, q, "SELECT id FROM videos")
		stmt(t, q, "DELETE FROM media_roots WHERE id=1")
		stmt(t, q, "INSERT INTO media_roots(library_id,name,path) VALUES(1,'New',?)", dir)
	}
	q.execute(t.Context(), scan)
	check(t, q.write(q.recoverJobs))
	for _, table := range []string{"media_files", "videos", "scan_runs", "jobs"} {
		expect(t, value[int](t, q, "SELECT count(*) FROM "+table), 0)
	}
	expect(t, Code(q.Confirm(scan.run, true)), "not_found")
	expect(t, value[bool](t, q, "SELECT last_scanned_at IS NULL FROM media_roots"), true)
	fresh := scanRoot(t, q, value[int64](t, q, "SELECT id FROM media_roots"))
	expect(t, value[int](t, q, "SELECT new_files FROM scan_runs WHERE id=?", fresh.run), 1)
	// A late upload to the old video cannot target the newly indexed file.
	expect(t, Code(q.UploadThumbnail(oldVideo, []byte("late upload"), "png", 1, 1)), "not_found")
	images, err := os.ReadDir(q.dir)
	check(t, err)
	expect(t, len(images), 0)
}

func TestRemoveLibraryStopsOnlyItsWorkers(t *testing.T) {
	q, dir := fixture(t)
	other := t.TempDir()
	stmt(t, q, "INSERT INTO media_libraries(name,created_at,updated_at) VALUES('Other',1,1)")
	stmt(t, q, "INSERT INTO media_roots(library_id,name,path) VALUES(2,'Other',?)", other)
	fake(t, filepath.Join(dir, "sample.mp4"))
	fake(t, filepath.Join(other, "sample.mp4"))
	scanRoot(t, q, 1)
	stale := next(t, q, "probe")
	scanRoot(t, q, 2)
	kept := next(t, q, "probe")
	removedCtx, stopRemoved := context.WithCancelCause(t.Context())
	defer stopRemoved(nil)
	keptCtx, stopKept := context.WithCancelCause(t.Context())
	defer stopKept(nil)
	q.active[&stale], q.active[&kept] = stopRemoved, stopKept

	stmt(t, q, "DELETE FROM media_libraries WHERE id=1")
	q.Revalidate()
	expect(t, removedCtx.Err(), context.Canceled)
	check(t, keptCtx.Err())
	check(t, kept.check(q.db))
	expect(t, Code(q.publish(t.Context(), stale, func(*sql.Tx) error {
		t.Fatal("deleted job was allowed to publish")
		return nil
	})), "conflict")
	expect(t, Code(q.write(func(tx *sql.Tx) error { return q.fail(tx, stale, probeFailed) })), "conflict")
	_, err := q.Retry(stale.id)
	expect(t, Code(err), "not_found")
	expect(t, value[int](t, q, "SELECT count(*) FROM media_files"), 1)
	expect(t, value[int64](t, q, "SELECT media_root_id FROM media_files"), kept.root)
}

func TestConfirmationRechecksAccessAndEnabledState(t *testing.T) {
	q, dir := fixture(t)
	file := filepath.Join(dir, "original.mp4")
	fake(t, file)
	scanRoot(t, q, 1)
	check(t, os.Remove(file))
	pending := scanRoot(t, q, 1)
	ids, err := q.ScanScope(1, 0)
	check(t, err)
	expect(t, len(ids), 1)
	expect(t, ids[0], pending.id)
	checks := 0
	q.SetAllowedFolder(func(string) bool { checks++; return checks == 1 })
	expect(t, Code(q.Confirm(pending.run, true)), "root_unavailable")
	expect(t, value[int](t, q, "SELECT count(*) FROM media_files WHERE status='missing'"), 0)
	expect(t, value[string](t, q, "SELECT status FROM scan_runs WHERE id=?", pending.run), "awaiting_confirmation")
	disableFolder(t, q)
	q.SetAllowedFolder(readableFolder)
	expect(t, Code(q.Confirm(pending.run, true)), "conflict")
	expect(t, value[string](t, q, "SELECT status FROM scan_runs WHERE id=?", pending.run), "cancelled")
	expect(t, value[int](t, q, "SELECT count(*) FROM media_files WHERE status='missing'"), 0)
}

func TestFolderEligibilityAtRecoveryAndRetry(t *testing.T) {
	q, dir := fixture(t)
	other := t.TempDir()
	stmt(t, q, "INSERT INTO media_roots(library_id,name,path) VALUES(1,'Other',?)", other)
	fake(t, filepath.Join(dir, "sample.mp4"))
	scanRoot(t, q, 1)
	probe := next(t, q, "probe")
	jobs, err := q.ScanScope(1, 0)
	check(t, err)
	expect(t, len(jobs), 2)
	running := next(t, q, "scan")
	expect(t, running.root, int64(1))
	duplicate, err := q.Scan(1)
	check(t, err)
	expect(t, duplicate, running.id)
	q.SetAllowedFolder(func(path string) bool { return path == other })
	check(t, q.write(q.recoverJobs))
	for _, id := range []int64{probe.id, running.id} {
		expect(t, value[string](t, q, "SELECT error_message FROM jobs WHERE id=?", id), "root_unavailable")
		_, err = q.Retry(id)
		expect(t, Code(err), "root_unavailable")
	}
	_, err = q.Reprobe(1)
	expect(t, Code(err), "root_unavailable")
	expect(t, value[int](t, q, "SELECT count(*) FROM jobs WHERE status='queued'"), 1)
	expect(t, run(t, q, "scan", "completed").root, int64(2))
	q.SetAllowedFolder(readableFolder)
	_, err = q.Retry(probe.id)
	check(t, err)
	claimed := next(t, q, "probe")
	q.SetAllowedFolder(func(string) bool { return false })
	q.execute(t.Context(), claimed)
	expect(t, value[string](t, q, "SELECT error_message FROM jobs WHERE id=?", claimed.id), "root_unavailable")
	expect(t, value[int](t, q, "SELECT count(*) FROM media_files WHERE status='missing'"), 0)
}

func TestFolderEligibilityForThumbnailsAndBinding(t *testing.T) {
	q, dir := fixture(t)
	fake(t, filepath.Join(dir, "sample.mp4"))
	scanRoot(t, q, 1)
	stmt(t, q, "UPDATE jobs SET status='completed',finished_at=? WHERE type='probe'", now())
	stmt(t, q, "UPDATE media_files SET status='ready',duration_ms=1200")
	ids, err := q.GenerateMissing(0)
	check(t, err)
	expect(t, len(ids), 1)
	thumb := next(t, q, "thumbnail")
	q.SetAllowedFolder(func(string) bool { return false })
	q.execute(t.Context(), thumb)
	expect(t, value[string](t, q, "SELECT error_message FROM jobs WHERE id=?", thumb.id), "root_unavailable")
	_, err = q.Retry(thumb.id)
	expect(t, Code(err), "root_unavailable")
	ids, err = q.GenerateMissing(1)
	check(t, err)
	expect(t, len(ids), 0)
	_, err = q.Preview(t.Context(), 1, "sample.mp4")
	expect(t, Code(err), "root_unavailable")
	stamp := now()
	b := Binding{Root: 1, Revision: stamp, Version: "prior", Relative: "other.mp4", Size: &stamp, Modified: &stamp}
	expect(t, Code(q.Bind(t.Context(), 1, b)), "root_unavailable")
	disableFolder(t, q)
	q.SetAllowedFolder(readableFolder)
	_, err = q.Retry(thumb.id)
	expect(t, Code(err), "root_unavailable")
	_, err = q.Scan(1)
	expect(t, Code(err), "empty_scope")
}
