package store

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"

	"vidhutch/internal/imagefile"
)

func migrateImageSizes(db *sql.DB, data string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`
		ALTER TABLE marker_thumbnails ADD COLUMN size_bytes INTEGER CHECK (size_bytes > 0);
		ALTER TABLE media_libraries ADD COLUMN cover_size_bytes INTEGER CHECK (cover_size_bytes > 0);
	`); err != nil {
		return err
	}
	for _, images := range []struct{ dir, query, update string }{
		{"markers", "SELECT marker_id,path FROM marker_thumbnails WHERE marker_id>? ORDER BY marker_id LIMIT 512",
			"UPDATE marker_thumbnails SET size_bytes=? WHERE marker_id=?"},
		{"covers", "SELECT id,cover_path FROM media_libraries WHERE id>? AND cover_path IS NOT NULL ORDER BY id LIMIT 512",
			"UPDATE media_libraries SET cover_size_bytes=? WHERE id=?"},
	} {
		if err := backfillSizes(tx, filepath.Join(data, images.dir), images.query, images.update); err != nil {
			return err
		}
	}
	if _, err := tx.Exec("PRAGMA user_version=18"); err != nil {
		return err
	}
	return tx.Commit()
}

// Limit memory on large catalogs and close each cursor before updating its table.
func backfillSizes(tx *sql.Tx, dir, query, update string) error {
	stmt, err := tx.Prepare(update)
	if err != nil {
		return err
	}
	defer stmt.Close()
	var last int64
	for {
		rows, err := tx.Query(query, last)
		if err != nil {
			return err
		}
		var batch []struct{ id, size int64 }
		start := last
		for rows.Next() {
			var name string
			if err := rows.Scan(&last, &name); err != nil {
				rows.Close()
				return err
			}
			if !imagefile.ValidName(name) {
				continue
			}
			info, err := os.Lstat(filepath.Join(dir, name))
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				rows.Close()
				return err
			}
			if info.Mode().IsRegular() && info.Size() > 0 {
				batch = append(batch, struct{ id, size int64 }{last, info.Size()})
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if last == start {
			return nil
		}
		for _, image := range batch {
			if _, err := stmt.Exec(image.size, image.id); err != nil {
				return err
			}
		}
	}
}
