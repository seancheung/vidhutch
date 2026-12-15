package store

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestMigrateCollections(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vidhutch.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE videos (id INTEGER PRIMARY KEY, title TEXT NOT NULL);
 INSERT INTO videos VALUES(1,'Before migration');
 PRAGMA user_version=18;`)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}

	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec("INSERT INTO smart_collections(name,query) VALUES('Recent','added_days=7')")
	db.Close()
	if err != nil {
		t.Fatal(err)
	}

	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var version, revision int
	var title, query string
	err = db.QueryRow(`SELECT user_version, title, query, revision
 FROM pragma_user_version, videos, smart_collections WHERE videos.id=1 AND smart_collections.name='Recent'`).Scan(&version, &title, &query, &revision)
	if err != nil || version != 19 || title != "Before migration" || query != "added_days=7" || revision != 1 {
		t.Fatal(version, title, query, revision, err)
	}
}
