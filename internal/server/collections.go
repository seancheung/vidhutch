package server

import (
	"database/sql"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

func (s *Server) collections(r *http.Request) (any, error) {
	return list(s.db, "SELECT id,name,query,revision FROM smart_collections ORDER BY name")
}

// Saved views are replayed against /videos. Do not persist paging, client
// preferences, relink-only flags, or arbitrary navigation targets.
func collectionQuery(raw string) (string, error) {
	if len(raw) > 64*1024 {
		return "", invalid
	}
	q, err := url.ParseQuery(raw)
	if err != nil {
		return "", invalid
	}
	for key, values := range q {
		switch key {
		case "tag", "exclude_tag", "library", "root":
			continue
		case "q", "fields", "resolution", "sort", "order", "min_seconds", "max_seconds", "min_mb", "max_mb", "added_days", "codec", "orientation", "tag_mode", "tagged", "edited", "thumbnail":
		case "marked", "favorite", "available":
			if values[0] != "1" {
				return "", invalid
			}
		case "status":
			if !slices.Contains([]string{"ready", "pending", "failed", "missing"}, values[0]) {
				return "", invalid
			}
		default:
			return "", invalid
		}
		if len(values) != 1 {
			return "", invalid
		}
	}
	if _, err = parseVideoQuery(q); err != nil {
		return "", err
	}
	return q.Encode(), nil
}

func (s *Server) writeCollection(r *http.Request) (any, error) {
	var in struct {
		Name     string
		Query    string
		Revision int64
	}
	if body(r, &in) != nil {
		return nil, invalid
	}
	cid := id(r)
	if r.Method == http.MethodDelete {
		result, err := s.db.Exec("DELETE FROM smart_collections WHERE id=? AND revision=?", cid, in.Revision)
		if err != nil {
			return nil, err
		}
		if n, err := result.RowsAffected(); err != nil {
			return nil, err
		} else if n == 0 {
			return nil, conflict
		}
		return object{"id": cid}, nil
	}
	name, err := clean(in.Name)
	if err != nil || len([]rune(name)) > 100 {
		return nil, invalid
	}
	query, err := collectionQuery(in.Query)
	if err != nil {
		return nil, err
	}
	var saved object
	err = s.write(func(tx *sql.Tx) error {
		var exists bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM smart_collections WHERE name=? AND id<>?)", name, cid).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return fault("collection_exists")
		}
		var err error
		if cid == 0 {
			saved, err = one(tx, "INSERT INTO smart_collections(name,query) VALUES(?,?) RETURNING id,name,query,revision", name, query)
		} else {
			saved, err = one(tx, "UPDATE smart_collections SET name=?,query=?,revision=revision+1 WHERE id=? AND revision=? RETURNING id,name,query,revision", name, query, cid, in.Revision)
			if err == sql.ErrNoRows {
				return conflict
			}
		}
		return err
	})
	return saved, err
}

// Match SQLite's built-in NOCASE, which folds only ASCII letters.
func collectionTagKey(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
}

func updateCollectionTags(tx *sql.Tx, oldName, newName string) error {
	oldKey := collectionTagKey(oldName)
	rows, err := list(tx, "SELECT id,query FROM smart_collections WHERE instr(query,'tag=')>0")
	if err != nil {
		return err
	}
	for _, row := range rows {
		q, err := url.ParseQuery(row["query"].(string))
		if err != nil {
			return err
		}
		// Keep include and exclude independent. If both now refer to the
		// same tag the intersection stays empty until the user edits it.
		for _, key := range []string{"tag", "exclude_tag"} {
			names := q[key]
			if len(names) == 0 {
				continue
			}
			seen := map[string]bool{}
			q.Del(key)
			for _, name := range names {
				if collectionTagKey(name) == oldKey {
					name = newName
				}
				normalized := collectionTagKey(name)
				if !seen[normalized] {
					q.Add(key, name)
					seen[normalized] = true
				}
			}
		}
		if query := q.Encode(); query != row["query"] {
			if _, err := tx.Exec("UPDATE smart_collections SET query=?,revision=revision+1 WHERE id=?", query, row["id"]); err != nil {
				return err
			}
		}
	}
	return nil
}
