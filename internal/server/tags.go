package server

import (
	"database/sql"
	"net/http"
	"strings"
	"time"
)

const (
	maxVideoTags   = 500
	tagSuggestions = 5
	matchingTags   = `FROM tags g WHERE instr(lower(g.name),lower(?))`
)

func (s *Server) tags(r *http.Request) (any, error) {
	query := r.URL.Query()
	// The editor filters out tags in its unsaved selection after this query.
	limit := number(query.Get("limit"))
	if limit == 0 || limit > maxVideoTags+tagSuggestions {
		limit = tagSuggestions
	}
	return list(s.db, `SELECT g.id,g.name `+matchingTags+`
		AND EXISTS(SELECT 1 FROM video_tags vt WHERE vt.tag_id=g.id)
		ORDER BY g.name COLLATE NOCASE LIMIT ?`, strings.TrimSpace(query.Get("q")), limit)
}

func (s *Server) manageTags(r *http.Request) (any, error) {
	query := r.URL.Query()
	from := matchingTags
	args := []any{strings.TrimSpace(query.Get("q"))}
	if query.Has("exclude") {
		exclude := number(query.Get("exclude"))
		if exclude == 0 {
			return nil, invalid
		}
		from += " AND g.id<>?"
		args = append(args, exclude)
	}
	return s.page(r, `g.id,g.name,(SELECT count(*) FROM video_tags vt WHERE vt.tag_id=g.id) video_count`,
		from, "g.name COLLATE NOCASE", args...)
}

func (s *Server) editTag(r *http.Request) (any, error) {
	var in struct {
		ExpectedName *string `json:"expected_name"`
		Name         string  `json:"name"`
	}
	deleting := r.Method == http.MethodDelete
	if r.ContentLength != 0 && body(r, &in) != nil || deleting && in.Name != "" {
		return nil, invalid
	}
	if !deleting {
		name, err := clean(in.Name)
		if err != nil {
			return nil, err
		}
		in.Name = name
	}
	tagID := id(r)
	err := s.write(func(tx *sql.Tx) error {
		var current string
		if err := tx.QueryRow("SELECT name FROM tags WHERE id=?", tagID).Scan(&current); err != nil {
			return err
		}
		if in.ExpectedName != nil && current != *in.ExpectedName {
			return conflict
		}
		if !deleting {
			if current == in.Name {
				return nil
			}
			result, err := tx.Exec("UPDATE OR IGNORE tags SET name=? WHERE id=?", in.Name, tagID)
			if err != nil {
				return err
			}
			if n, err := result.RowsAffected(); err != nil {
				return err
			} else if n == 0 {
				return fault("tag_exists")
			}
			if err := updateCollectionTags(tx, current, in.Name); err != nil {
				return err
			}
		}
		// Invalidate open video editors before a delete cascades to video_tags.
		if _, err := tx.Exec(`UPDATE videos SET updated_at=max(updated_at+1,?)
			WHERE id IN (SELECT video_id FROM video_tags WHERE tag_id=?)`, time.Now().UnixMilli(), tagID); err != nil {
			return err
		}
		if deleting {
			_, err := tx.Exec("DELETE FROM tags WHERE id=?", tagID)
			return err
		}
		return nil
	})
	return object{"id": tagID}, err
}
