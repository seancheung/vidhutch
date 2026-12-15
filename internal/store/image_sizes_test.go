package store

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"vidhutch/internal/imagefile"
)

func TestMigrateImageSizes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "vidhutch.db")
	write := func(folder, content string) string {
		t.Helper()
		root := filepath.Join(dir, folder)
		if err := os.MkdirAll(root, 0750); err != nil {
			t.Fatal(err)
		}
		name, err := imagefile.Write(root, []byte(content), "jpeg")
		if err != nil {
			t.Fatal(err)
		}
		return name
	}
	cover := write("covers", "cover")
	marker := write("markers", "frame data")
	missing := write("markers", "missing")
	imagefile.Remove(filepath.Join(dir, "markers"), missing)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE media_libraries(id INTEGER PRIMARY KEY,cover_path TEXT);
		CREATE TABLE marker_thumbnails(marker_id INTEGER PRIMARY KEY,path TEXT);
		INSERT INTO media_libraries VALUES(1,?1),(2,NULL);
		INSERT INTO marker_thumbnails VALUES(1,?2),(2,?3);
		PRAGMA user_version=17;`, cover, marker, missing)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		db, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		var version, covers, coverBytes, markers, markerBytes, records int
		err = db.QueryRow(`SELECT (SELECT user_version FROM pragma_user_version),
			(SELECT count(cover_size_bytes) FROM media_libraries), (SELECT sum(cover_size_bytes) FROM media_libraries),
			count(size_bytes), sum(size_bytes), count(*) FROM marker_thumbnails`).
			Scan(&version, &covers, &coverBytes, &markers, &markerBytes, &records)
		db.Close()
		if err != nil || version != 19 || covers != 1 || coverBytes != 5 || markers != 1 || markerBytes != 10 || records != 2 {
			t.Fatal(version, covers, coverBytes, markers, markerBytes, records, err)
		}
	}
}
