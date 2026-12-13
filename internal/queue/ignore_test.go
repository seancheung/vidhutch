package queue

import (
	"os"
	"path/filepath"
	"testing"
)

func TestScanSkipsDotNamesAtEveryLevel(t *testing.T) {
	q, dir := fixture(t)
	for _, name := range []string{
		".hidden.mp4", ".trash/movie.mkv", "clips/._copy.mp4", "clips/.cache/deep/movie.mp4",
		"clips/v1.2/movie.part.1.mp4",
	} {
		fake(t, filepath.Join(dir, name))
	}
	scan := scanRoot(t, q, 1)
	expect(t, value[int](t, q, "SELECT total_files FROM scan_runs WHERE id=?", scan.run), 1)
	expect(t, value[string](t, q, "SELECT relative_path FROM media_files"), "clips/v1.2/movie.part.1.mp4")
	expect(t, value[int](t, q, "SELECT count(*) FROM jobs WHERE type='probe'"), 1)
}

func TestScanMatchesIgnorePatternsAgainstNamesAndRelativePaths(t *testing.T) {
	q, dir := fixture(t)
	stmt(t, q, `UPDATE media_libraries SET ignore_patterns=
		'["*.tmp.mp4","cache","clips/raw/part?.mkv","**/Extras/","**/draft*.mp4/"]'`)
	excluded := []string{
		"a.tmp.mp4", "clips/sub/b.tmp.mp4", "clips/cache/nested/video.mp4", "clips/raw/part1.mkv",
		"Extras/story.mp4", "clips/sub/Extras/deep/story.mp4", "drafts.mp4/story.mp4",
	}
	kept := []string{
		"clips/c.TMP.mp4", "clips/raw/part10.mkv", "other/clips/raw/part1.mkv",
		"clips/draft1.mp4", "clips/Extras2/story.mp4",
	}
	for _, name := range append(excluded, kept...) {
		fake(t, filepath.Join(dir, name))
	}
	scan := scanRoot(t, q, 1)
	expect(t, value[int](t, q, "SELECT total_files FROM scan_runs WHERE id=?", scan.run), len(kept))
	for _, name := range kept {
		expect(t, value[string](t, q, "SELECT relative_path FROM media_files WHERE relative_path=?", name), name)
	}
}

func TestScanSnapshotsIgnorePatternsPerLibrary(t *testing.T) {
	q, first := fixture(t)
	second, other := t.TempDir(), t.TempDir()
	stmt(t, q, `UPDATE media_libraries SET ignore_patterns='["trailers/*.mp4"]' WHERE id=1`)
	stmt(t, q, "INSERT INTO media_libraries(name,created_at,updated_at) VALUES('Other',1,1)")
	stmt(t, q, "INSERT INTO media_roots(library_id,name,path) VALUES(1,'Travel',?),(2,'Other',?)", second, other)
	for _, dir := range []string{first, second, other} {
		fake(t, filepath.Join(dir, "trailers", "teaser.mp4"))
	}
	ids, err := q.ScanScope(0, 0)
	check(t, err)
	expect(t, len(ids), 3)
	stmt(t, q, `UPDATE media_libraries SET ignore_patterns='[]' WHERE id=1`)
	for range ids {
		run(t, q, "scan", "completed")
	}
	expect(t, value[int](t, q, "SELECT count(*) FROM media_files"), 1)
	expect(t, value[int](t, q, "SELECT media_root_id FROM media_files"), 3)
	scanRoot(t, q, 1)
	expect(t, value[int](t, q, "SELECT count(*) FROM media_files"), 2)
}

func TestScanIgnoringAllIndexedFilesMarksMissingAndRestores(t *testing.T) {
	q, dir := fixture(t)
	fake(t, filepath.Join(dir, "movie.tmp.mp4"))
	fake(t, filepath.Join(dir, "albums", "Extras", "deep", "sample.mkv"))
	scanRoot(t, q, 1)
	stmt(t, q, `UPDATE media_libraries SET ignore_patterns='["*.tmp.mp4","**/Extras/"]'`)
	scan := scanRoot(t, q, 1)
	expect(t, value[string](t, q, "SELECT status FROM scan_runs WHERE id=?", scan.run), "completed")
	expect(t, value[int](t, q, "SELECT missing_files FROM scan_runs WHERE id=?", scan.run), 2)
	expect(t, value[int](t, q, "SELECT count(*) FROM media_files WHERE status='missing'"), 2)
	expect(t, value[int](t, q, "SELECT count(*) FROM jobs WHERE type='probe' AND status='cancelled'"), 2)

	stmt(t, q, `UPDATE media_libraries SET ignore_patterns='[]'`)
	restored := scanRoot(t, q, 1)
	expect(t, value[int](t, q, "SELECT new_files FROM scan_runs WHERE id=?", restored.run), 0)
	expect(t, value[int](t, q, "SELECT count(*) FROM videos"), 2)
	expect(t, value[int](t, q, "SELECT count(*) FROM media_files WHERE status!='missing'"), 2)
}

func TestEmptyScanConfirmationUsesOriginalIgnorePatterns(t *testing.T) {
	q, dir := fixture(t)
	movie := filepath.Join(dir, "movie.mp4")
	fake(t, movie)
	fake(t, filepath.Join(dir, "Extras", "teaser.mp4"))
	scanRoot(t, q, 1)
	check(t, os.Remove(movie))
	stmt(t, q, `UPDATE media_libraries SET ignore_patterns='["**/Extras/"]'`)
	pending := scanRoot(t, q, 1)
	expect(t, value[string](t, q, "SELECT status FROM scan_runs WHERE id=?", pending.run), "awaiting_confirmation")
	expect(t, value[int](t, q, "SELECT count(*) FROM media_files WHERE status='missing'"), 0)

	stmt(t, q, `UPDATE media_libraries SET ignore_patterns='[]'`)
	fake(t, movie)
	expect(t, Code(q.Confirm(pending.run, true)), "conflict")
	check(t, os.Remove(movie))
	check(t, q.Confirm(pending.run, true))
	expect(t, value[int](t, q, "SELECT missing_files FROM scan_runs WHERE id=?", pending.run), 2)
}
