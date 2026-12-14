package store

import (
	"database/sql"
	_ "embed"
	"fmt"
	"path/filepath"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

// Open uses one serialized writer. Pragmas in the DSN apply even after a reconnect.
func Open(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_txlock=immediate")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	var version int
	if err = db.QueryRow("PRAGMA user_version").Scan(&version); err == nil {
		switch version {
		case 0:
			_, err = db.Exec(schema)
		case 17:
			err = migrateImageSizes(db, filepath.Dir(path))
		case 18:
		default:
			err = fmt.Errorf("unsupported database version %d", version)
		}
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}
