package server

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"net/http"
)

// A relinked path without a video is excluded, just like the folder counts.
const missingFrom = videoFrom + " JOIN media_libraries l ON l.id=r.library_id WHERE f.status='missing' AND "
const libraryMissing = missingFrom + "l.id=? AND l.updated_at=?"

// A scan can replace one missing video with another without changing either
// the count or the library revision. Stream the exact selection in stable order.
func missingSnapshot(ctx context.Context, tx *sql.Tx, from string, args ...any) (int64, string, error) {
	rows, err := tx.QueryContext(ctx, "SELECT v.id,v.updated_at,f.source_version"+from+" ORDER BY v.id", args...)
	if err != nil {
		return 0, "", err
	}
	defer rows.Close()
	hash := sha256.New()
	var count int64
	for rows.Next() {
		var video, revision int64
		var version string
		if err := rows.Scan(&video, &revision, &version); err != nil {
			return 0, "", err
		}
		fmt.Fprintf(hash, "%d %d %q\n", video, revision, version)
		count++
	}
	return count, hex.EncodeToString(hash.Sum(nil)), rows.Err()
}

func (s *Server) previewMissing(r *http.Request) (any, error) {
	if r.URL.RawQuery != "" {
		return nil, invalid
	}
	ctx := r.Context()
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var revision int64
	if err := tx.QueryRowContext(ctx, "SELECT updated_at FROM media_libraries WHERE id=?", id(r)).Scan(&revision); err != nil {
		return nil, err
	}
	count, token, err := missingSnapshot(ctx, tx, libraryMissing, id(r), revision)
	return object{"revision": revision, "count": count, "token": token}, err
}

func (s *Server) deleteMissing(r *http.Request) (any, error) {
	var in struct {
		Revision int64
		Version  string
	}
	if r.URL.RawQuery != "" || body(r, &in) != nil || in.Revision <= 0 || in.Version == "" {
		return nil, invalid
	}
	const videoMissing = missingFrom + "v.id=? AND v.updated_at=? AND f.source_version=?"
	return s.removeMissing(r.Context(), 1, "", videoMissing, id(r), in.Revision, in.Version)
}

func (s *Server) clearMissing(r *http.Request) (any, error) {
	var in struct {
		Revision int64
		Count    int64
		Token    string
	}
	if r.URL.RawQuery != "" || body(r, &in) != nil || in.Revision <= 0 || in.Count <= 0 || len(in.Token) != sha256.Size*2 {
		return nil, invalid
	}
	return s.removeMissing(r.Context(), in.Count, in.Token, libraryMissing, id(r), in.Revision)
}

func (s *Server) removeMissing(ctx context.Context, expected int64, token, from string, args ...any) (any, error) {
	var paths []thumbnailFile
	err := s.write(func(tx *sql.Tx) error {
		count, current, err := missingSnapshot(ctx, tx, from, args...)
		if err != nil {
			return err
		}
		if count != expected || token != "" && token != current {
			return conflict
		}
		paths, err = thumbnailPaths(tx, "SELECT v.id"+from, args...)
		if err != nil {
			return err
		}
		_, err = tx.Exec("DELETE FROM media_files WHERE id IN (SELECT f.id"+from+")", args...)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.finishMediaChange(paths)
	return object{"deleted": expected}, nil
}
