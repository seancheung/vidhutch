package server

import (
	"database/sql"
	"net/http"
	"strings"
	"time"

	"vidhutch/internal/queue"
)

func clean(raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" || len(v) > 4096 || strings.IndexByte(v, 0) >= 0 {
		return "", invalid
	}
	return v, nil
}
func touch(tx *sql.Tx, vid int64) error {
	_, err := tx.Exec("UPDATE videos SET updated_at=max(updated_at+1,?) WHERE id=?", time.Now().UnixMilli(), vid)
	return err
}
func (s *Server) edit(r *http.Request) (any, error) {
	var in struct {
		Title    *string
		Tags     *[]string
		Favorite *bool
		Revision *int64
		Version  *string
	}
	if body(r, &in) != nil {
		return nil, invalid
	}
	vid := id(r)
	err := s.write(func(tx *sql.Tx) error {
		var rev int64
		var version string
		if err := tx.QueryRow("SELECT v.updated_at,f.source_version"+videoFrom+" WHERE v.id=?", vid).Scan(&rev, &version); err != nil {
			return err
		}
		if in.Revision != nil && *in.Revision != rev || in.Version != nil && *in.Version != version {
			return conflict
		}
		if in.Title != nil {
			title, err := clean(*in.Title)
			if err != nil {
				return err
			}
			// Saving tags also submits the title. Only a changed title is a manual override.
			if _, err = tx.Exec("UPDATE videos SET title=?,title_edited=1 WHERE id=? AND title<>?", title, vid, title); err != nil {
				return err
			}
		}
		if in.Favorite != nil {
			if _, err := tx.Exec("UPDATE videos SET is_favorite=? WHERE id=?", *in.Favorite, vid); err != nil {
				return err
			}
		}
		if in.Tags != nil {
			if len(*in.Tags) > maxVideoTags {
				return invalid
			}
			if _, err := tx.Exec("DELETE FROM video_tags WHERE video_id=?", vid); err != nil {
				return err
			}
			if err := queue.AddVideoTags(tx, vid, *in.Tags); err != nil {
				return err
			}
		}
		return touch(tx, vid)
	})
	if err != nil {
		return nil, err
	}
	return s.detail(r)
}

func (s *Server) marker(r *http.Request) (any, error) {
	var in struct {
		Name     *string
		Position *int64 `json:"position_ms"`
		Version  *string
		Revision *int64
		Generate *bool `json:"generate_thumbnail"`
	}
	if body(r, &in) != nil {
		return nil, invalid
	}
	vid, mid := id(r), number(r.PathValue("marker"))
	if mid == 0 && in.Revision != nil {
		return nil, invalid
	}
	if mid != 0 && (in.Generate != nil || in.Revision == nil || in.Version == nil || *in.Version == "") {
		return nil, invalid
	}
	if r.Method == http.MethodDelete && (in.Name != nil || in.Position != nil) {
		return nil, invalid
	}
	var previous string
	err := s.write(func(tx *sql.Tx) error {
		var dur sql.NullInt64
		var version string
		if err := tx.QueryRow("SELECT f.duration_ms,f.source_version"+videoFrom+" WHERE v.id=?", vid).Scan(&dur, &version); err != nil {
			return err
		}
		if in.Version != nil && *in.Version != version {
			return conflict
		}
		var name string
		var pos int64
		var generate bool
		if mid != 0 {
			var revision int64
			if err := tx.QueryRow("SELECT name,position_ms,updated_at FROM markers WHERE id=? AND video_id=?", mid, vid).Scan(&name, &pos, &revision); err != nil {
				return err
			}
			// Check before cancelling any capture or retiring its image.
			if revision != *in.Revision {
				return conflict
			}
		} else {
			if in.Position == nil {
				return invalid
			}
			if in.Name == nil {
				if err := tx.QueryRow("SELECT 'Marker ' || (count(*)+1) FROM markers WHERE video_id=?", vid).Scan(&name); err != nil {
					return err
				}
			}
			if in.Generate != nil {
				generate = *in.Generate
			} else if err := tx.QueryRow("SELECT value='true' FROM settings WHERE key='player.generate_marker_thumbnails'").Scan(&generate); err != nil {
				return err
			}
		}
		if in.Name != nil {
			var err error
			if name, err = clean(*in.Name); err != nil {
				return err
			}
		}
		moved := in.Position != nil && *in.Position != pos
		if mid != 0 && (r.Method == "DELETE" || moved) {
			pending, err := queue.CancelMarkerThumbnail(tx, mid)
			if err != nil {
				return err
			}
			err = tx.QueryRow("DELETE FROM marker_thumbnails WHERE marker_id=? RETURNING path", mid).Scan(&previous)
			if err != nil && err != sql.ErrNoRows {
				return err
			}
			if r.Method == "DELETE" {
				if _, err := tx.Exec("DELETE FROM markers WHERE id=?", mid); err != nil {
					return err
				}
				return touch(tx, vid)
			}
			// A frame belongs to a specific timestamp. Only replace one that was requested.
			generate = pending || previous != ""
		}
		if mid == 0 || moved {
			pos = *in.Position
			if !dur.Valid || pos < 0 || pos >= dur.Int64 {
				return fault("out_of_range")
			}
		}
		now := time.Now().UnixMilli()
		if mid == 0 {
			if err := tx.QueryRow("INSERT INTO markers(video_id,name,position_ms,created_at,updated_at) VALUES(?,?,?,?,?) RETURNING id", vid, name, pos, now, now).Scan(&mid); err != nil {
				return err
			}
		} else if _, err := tx.Exec("UPDATE markers SET name=?,position_ms=?,updated_at=max(updated_at+1,?) WHERE id=?", name, pos, now, mid); err != nil {
			return err
		}
		if generate {
			if err := queue.EnqueueMarkerThumbnail(tx, mid); err != nil {
				return err
			}
		}
		return touch(tx, vid)
	})
	if err == nil && previous != "" {
		s.queue.RemoveMarkerThumbnail(previous)
	}
	return object{"id": mid}, err
}

// Indexed files can still be ready after a folder edit and before the next scan.
const relinkFrom = videoFrom + `
 JOIN media_libraries l ON l.id=r.library_id
 AND (r.include_subfolders=1 OR instr(f.relative_path,'/')=0)
 AND (l.ignore_patterns='[]' OR NOT EXISTS (
   SELECT 1 FROM json_each(l.ignore_patterns) rule WHERE vidhutch_ignored(rule.value,f.relative_path))) `

// Rank single matches and check bulk uniqueness against the same candidates.
const relinkMatches = relinkFrom + `
 JOIN media_files src ON src.size_bytes=f.size_bytes AND src.duration_ms=f.duration_ms
 JOIN videos original ON original.media_file_id=src.id
 JOIN media_roots src_root ON src_root.id=src.media_root_id
 WHERE src.status='missing' AND src_root.library_id=r.library_id AND src.size_bytes>0
 AND (src.width IS NULL OR f.width IS NULL OR (f.width=src.width AND f.height=src.height))`

func (s *Server) relinkCandidates(r *http.Request) (any, error) {
	var library int64
	err := s.db.QueryRowContext(r.Context(), "SELECT r.library_id"+videoFrom+" WHERE v.id=? AND f.status='missing'", id(r)).Scan(&library)
	if err != nil {
		return nil, err
	}
	// A rename keeps the byte count and duration. Modification time and
	// directory help rank copies, but neither is required after a move.
	const order = `(f.modified_at=src.modified_at) DESC,
 (f.media_root_id=src.media_root_id AND
  substr(f.relative_path,1,length(f.relative_path)-length(f.filename))=
  substr(src.relative_path,1,length(src.relative_path)-length(src.filename))) DESC,
 (f.media_root_id=src.media_root_id) DESC, v.created_at DESC, v.id DESC`
	return s.videoPage(r, relinkMatches+" AND original.id=?", order, []any{id(r)}, true, library)
}

type relinkRequest struct {
	Target, Revision, TargetRevision int64
	Version, TargetVersion, Title    string
}

func (in relinkRequest) valid(vid int64) bool {
	return vid > 0 && in.Target > 0 && in.Target != vid && (in.Title == "old" || in.Title == "new")
}

// Relinking requires a fresh comparison of both records. A manual scan
// supplies candidate IDs without allowing arbitrary paths over HTTP.
func (s *Server) relink(r *http.Request) (any, error) {
	var in relinkRequest
	if body(r, &in) != nil || !in.valid(id(r)) {
		return nil, invalid
	}
	if _, err := s.source(in.Target); err != nil {
		return nil, err
	}
	var retired []thumbnailFile
	err := s.write(func(tx *sql.Tx) error {
		return s.mergeRelink(tx, id(r), in, &retired)
	})
	if err != nil {
		return nil, err
	}
	s.finishMediaChange(retired)
	return s.detail(r)
}

// The caller retires superseded thumbnails only after the entire selection commits.
func (s *Server) mergeRelink(tx *sql.Tx, vid int64, in relinkRequest, retired *[]thumbnailFile) error {
	const columns = "SELECT v.title_edited,v.title,v.updated_at,v.is_favorite,v.media_file_id,f.source_version"
	old, err := one(tx, columns+videoFrom+" WHERE v.id=? AND f.status='missing'", vid)
	if err != nil {
		return conflict
	}
	next, err := one(tx, columns+relinkFrom+" WHERE v.id=? AND f.status='ready' AND r.enabled=1", in.Target)
	if err != nil || old["updated_at"] != in.Revision || next["updated_at"] != in.TargetRevision || old["source_version"] != in.Version || next["source_version"] != in.TargetVersion {
		return conflict
	}
	keep := old
	if in.Title == "new" {
		keep = next
	}
	previous, err := s.queue.RelinkThumbnail(tx, vid, in.Target)
	if err != nil {
		return err
	}
	if previous != "" {
		*retired = append(*retired, thumbnailFile{path: previous})
	}
	for _, op := range []struct {
		stmt string
		args []any
	}{
		{"INSERT OR IGNORE INTO video_tags SELECT ?,tag_id FROM video_tags WHERE video_id=?", []any{vid, in.Target}},
		{"UPDATE markers SET video_id=? WHERE video_id=?", []any{vid, in.Target}},
		{"UPDATE jobs SET status='cancelled',finished_at=?,error_message='source_changed' WHERE media_file_id=? AND type IN ('thumbnail','marker_thumbnail') AND status IN ('queued','running')", []any{time.Now().UnixMilli(), next["media_file_id"]}},
		{"DELETE FROM videos WHERE id=?", []any{in.Target}},
		{"UPDATE videos SET title=?,title_edited=?,is_favorite=is_favorite OR ?,media_file_id=? WHERE id=?", []any{keep["title"], keep["title_edited"], next["is_favorite"], next["media_file_id"], vid}},
	} {
		if _, err := tx.Exec(op.stmt, op.args...); err != nil {
			return err
		}
	}
	if err := s.queue.EnqueueAutoThumbnail(tx, 0, next["media_file_id"].(int64)); err != nil {
		return err
	}
	return touch(tx, vid)
}
