// Package imagefile manages the files referenced by the image columns in the catalog.
package imagefile

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"

	"github.com/google/uuid"
)

var filename = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}\.(jpeg|png|webp)$`)

func ValidName(name string) bool { return filename.MatchString(name) }

// Write allocates a new file before its name is published by a database
// transaction. The caller removes it on rollback or retires the old file on commit.
func Write(dir string, data []byte, format string) (string, error) {
	if len(data) == 0 || (format != "jpeg" && format != "png" && format != "webp") {
		return "", fmt.Errorf("invalid image data (format %q, %d bytes)", format, len(data))
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return "", err
	}
	name := id.String() + "." + format
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	_, writeErr := f.Write(data)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		Remove(dir, name)
		return "", err
	}
	return name, nil
}

func Remove(dir, name string) {
	if !ValidName(name) {
		return
	}
	if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("remove image: %v", err)
	}
}

// Clean runs before writers start. Recover files left behind by a crash
// between staging, committing a new reference and retiring the previous file.
func Clean(db *sql.DB, dir, query string) error {
	rows, err := db.Query(query)
	if err != nil {
		return err
	}
	defer rows.Close()
	keep := make(map[string]bool)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return err
		}
		keep[name] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	// Large libraries can have many more markers than videos. Avoid
	// loading and sorting a second complete list of their filenames.
	for {
		entries, err := f.ReadDir(512)
		for _, entry := range entries {
			if entry.Type().IsRegular() && !keep[entry.Name()] {
				Remove(dir, entry.Name())
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}
