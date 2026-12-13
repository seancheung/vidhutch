package queue

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

func extractionFixture(t *testing.T) *Queue {
	t.Helper()
	q, _ := fixture(t)
	stmt(t, q, "UPDATE media_libraries SET tag_extraction=?", &TagExtraction{
		Pattern: `\.([a-z0-9]+)$`, RemoveFromTitle: true,
	})
	stmt(t, q, "INSERT INTO media_roots(library_id,name,path,enabled) VALUES(1,'Other','/offline',0)")
	stmt(t, q, `WITH RECURSIVE sample(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM sample WHERE n<1001)
		INSERT INTO media_files(media_root_id,relative_path,filename,size_bytes,modified_at,status)
		SELECT iif(n<=240,1,2),n||'.mp4','clip-'||n||'.lake.sun.mp4',1,1,'missing' FROM sample`)
	stmt(t, q, `INSERT INTO videos(media_file_id,title,created_at,updated_at)
		SELECT id,'Unchanged',1,1 FROM media_files ORDER BY id`)
	return q
}

func checkExtraction(t *testing.T, q *Queue, id int64, status string, processed, total, updated, percent int) {
	t.Helper()
	var state string
	var p, n, u, progress int
	check(t, q.db.QueryRow(`SELECT status,processed_files,total_files,updated_files,progress FROM jobs WHERE id=?`,
		id).Scan(&state, &p, &n, &u, &progress))
	if state != status || p != processed || n != total || u != updated || progress != percent {
		t.Fatalf("job %d: %s, %d/%d processed, %d updated, %d%%", id, state, p, n, u, progress)
	}
}

func TestExtractTitlesBatchesAndRetry(t *testing.T) {
	q := extractionFixture(t)
	stmt(t, q, `UPDATE media_libraries SET title_rules='[{"mode":"text","pattern":"clip-","replacement":"Trip "}]',
		tag_extraction=json_set(tag_extraction,'$.enabled',json('true'))`)
	stmt(t, q, "UPDATE videos SET title_edited=1 WHERE id=1")
	stmt(t, q, "UPDATE videos SET title='Trip 2' WHERE id=2")
	id, err := q.EnqueueExtraction(1, "extract_titles", false)
	check(t, err)
	// Later imports and rule changes do not modify the queued request.
	stmt(t, q, "UPDATE media_libraries SET title_rules='[]'")
	stmt(t, q, `INSERT INTO media_files(media_root_id,relative_path,filename,size_bytes,modified_at)
		VALUES(1,'later.mp4','later.mp4',1,1)`)
	stmt(t, q, "INSERT INTO videos(media_file_id,title,created_at,updated_at) VALUES(1002,'Later',1,1)")
	j := next(t, q, "extract_titles")
	q.notify = func() {
		q.notify = func() {}
		checkExtraction(t, q, id, "running", 500, 1001, 498, 49)
		expect(t, value[int](t, q, "SELECT count(*) FROM videos WHERE updated_at>1"), 498)
		check(t, q.Cancel(id))
	}
	q.execute(t.Context(), j)
	checkExtraction(t, q, id, "cancelled", 500, 1001, 498, 49)
	expect(t, value[string](t, q, "SELECT title FROM videos WHERE id=501"), "Unchanged")
	stmt(t, q, "UPDATE videos SET title='Already processed' WHERE id=3")
	retry, err := q.Retry(id)
	check(t, err)
	expect(t, run(t, q, "extract_titles", "completed").id, retry)
	checkExtraction(t, q, retry, "completed", 1001, 1001, 999, 100)
	expect(t, value[string](t, q, "SELECT title FROM videos WHERE id=3"), "Already processed")
	expect(t, value[string](t, q, "SELECT title FROM videos WHERE id=1001"), "Trip 1001")
	expect(t, value[string](t, q, "SELECT title FROM videos WHERE id=1002"), "Later")
	expect(t, value[int](t, q, "SELECT count(*) FROM video_tags"), 0)
}

func TestExtractTagsRecoveryAndNoChanges(t *testing.T) {
	q := extractionFixture(t)
	stmt(t, q, "INSERT INTO tags(name,created_at) VALUES('Lake',1),('SUN',1),('manual',1)")
	stmt(t, q, "INSERT INTO video_tags(video_id,tag_id) VALUES(1,1),(1,2),(2,3)")
	id, err := q.EnqueueExtraction(1, "extract_tags", false)
	check(t, err)
	second, err := q.EnqueueExtraction(1, "extract_tags", false)
	check(t, err)
	j := next(t, q, "extract_tags")
	if _, err := q.claim(0, false); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("overlapping runs would make the update counts unreliable", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	q.notify = cancel
	q.execute(ctx, j)
	checkExtraction(t, q, id, "running", 500, 1001, 499, 49)
	check(t, q.write(q.recoverJobs))
	checkExtraction(t, q, id, "queued", 500, 1001, 499, 49)
	q.notify = func() {}
	expect(t, run(t, q, "extract_tags", "completed").id, id)
	checkExtraction(t, q, id, "completed", 1001, 1001, 1000, 100)
	expect(t, value[int](t, q, "SELECT count(*) FROM video_tags"), 2003)
	expect(t, value[int](t, q, "SELECT count(*) FROM videos WHERE title='Unchanged'"), 1001)
	expect(t, value[int](t, q, "SELECT updated_at FROM videos WHERE id=1"), 1)
	expect(t, run(t, q, "extract_tags", "completed").id, second)
	checkExtraction(t, q, second, "completed", 1001, 1001, 0, 100)
}

func TestTagExtractionRequiresPatternOnSubmissionAndRetry(t *testing.T) {
	q, _ := fixture(t)
	_, err := q.EnqueueExtraction(1, "extract_tags", false)
	expect(t, Code(err), "tag_extraction_disabled")
	expect(t, value[int](t, q, "SELECT count(*) FROM jobs"), 0)
	stmt(t, q, "UPDATE media_libraries SET tag_extraction=?", &TagExtraction{Pattern: `\.([a-z]+)$`})
	id, err := q.EnqueueExtraction(1, "extract_tags", false)
	check(t, err)
	check(t, q.Cancel(id))
	stmt(t, q, "UPDATE media_libraries SET tag_extraction=?", &TagExtraction{})
	_, err = q.Retry(id)
	expect(t, Code(err), "tag_extraction_disabled")
	expect(t, value[int](t, q, "SELECT count(*) FROM jobs"), 1)
	_, err = q.EnqueueExtraction(1, "extract_titles", false)
	check(t, err)
}

func TestExtractionSkipsMovedFolderAndStopsOnLibraryDeletion(t *testing.T) {
	q := extractionFixture(t)
	stmt(t, q, "INSERT INTO media_libraries(name,created_at,updated_at) VALUES('Other',1,1)")
	id, err := q.EnqueueExtraction(1, "extract_titles", false)
	check(t, err)
	q.notify = func() {
		q.notify = func() {}
		stmt(t, q, "UPDATE media_roots SET library_id=2 WHERE id=2")
	}
	run(t, q, "extract_titles", "completed")
	checkExtraction(t, q, id, "completed", 500, 500, 500, 100)
	expect(t, value[string](t, q, "SELECT title FROM videos WHERE id=501"), "Unchanged")
	stmt(t, q, "UPDATE media_libraries SET tag_extraction=? WHERE id=2", &TagExtraction{Pattern: `\.([a-z]+)$`})
	_, err = q.EnqueueExtraction(2, "extract_tags", false)
	check(t, err)
	j := next(t, q, "extract_tags")
	q.notify = func() {
		q.notify = func() {}
		stmt(t, q, "DELETE FROM media_libraries WHERE id=2")
	}
	q.execute(t.Context(), j)
	expect(t, value[int](t, q, "SELECT count(*) FROM jobs WHERE library_id=2"), 0)
	expect(t, value[int](t, q, "SELECT count(*) FROM videos"), 240)
}
