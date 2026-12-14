package server

import (
	"database/sql"
	"net/http"
)

func (s *Server) deleteMissing(r *http.Request) (any, error) {
	var in struct {
		Revision int64
		Version  string
	}
	if r.URL.RawQuery != "" || body(r, &in) != nil || in.Revision <= 0 || in.Version == "" {
		return nil, invalid
	}
	return s.removeMissing(1, "v.id=? AND v.updated_at=? AND f.source_version=?", id(r), in.Revision, in.Version)
}

func (s *Server) clearMissing(r *http.Request) (any, error) {
	var in struct {
		Revision int64
		Count    int64
	}
	if r.URL.RawQuery != "" || body(r, &in) != nil || in.Revision <= 0 || in.Count <= 0 {
		return nil, invalid
	}
	return s.removeMissing(in.Count, "l.id=? AND l.updated_at=?", id(r), in.Revision)
}

func (s *Server) removeMissing(expected int64, scope string, args ...any) (any, error) {
	// Match the folder counters: an old path left behind by relinking no
	// longer owns a video and is not part of the confirmed selection.
	from := videoFrom + " JOIN media_libraries l ON l.id=r.library_id WHERE f.status='missing' AND " + scope
	var paths []thumbnailFile
	var count int64
	err := s.write(func(tx *sql.Tx) error {
		if err := tx.QueryRow("SELECT count(*)"+from, args...).Scan(&count); err != nil {
			return err
		}
		if count != expected {
			return conflict
		}
		var err error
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
	return object{"deleted": count}, nil
}
