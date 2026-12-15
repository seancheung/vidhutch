package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"time"
)

const maxBulkVideos = 60

type bulkEditRequest struct {
	Videos []struct {
		ID, Revision int64
		Version      string
	}
	Action string
	Tags   []string
}

func (in *bulkEditRequest) validate() error {
	if len(in.Videos) == 0 || len(in.Videos) > maxBulkVideos {
		return invalid
	}
	seen := make(map[int64]bool, len(in.Videos))
	for _, v := range in.Videos {
		if v.ID <= 0 || seen[v.ID] || v.Revision <= 0 || v.Version == "" {
			return invalid
		}
		seen[v.ID] = true
	}
	switch in.Action {
	case "add_tags", "remove_tags":
		if len(in.Tags) == 0 || len(in.Tags) > maxVideoTags {
			return invalid
		}
		for i, raw := range in.Tags {
			name, err := clean(raw)
			if err != nil {
				return err
			}
			in.Tags[i] = name
		}
	case "favorite", "unfavorite":
		if len(in.Tags) != 0 {
			return invalid
		}
	default:
		return invalid
	}
	return nil
}

func (s *Server) bulkEdit(r *http.Request) (any, error) {
	var in bulkEditRequest
	if r.URL.RawQuery != "" || body(r, &in) != nil || in.validate() != nil {
		return nil, invalid
	}
	ctx := r.Context()
	updated := 0
	err := s.write(func(tx *sql.Tx) error {
		// Reject the entire selection if even a no-op row changed since selection.
		for _, v := range in.Videos {
			var valid bool
			err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM videos v
				JOIN media_files f ON f.id=v.media_file_id
				WHERE v.id=? AND v.updated_at=? AND f.source_version=?)`, v.ID, v.Revision, v.Version).Scan(&valid)
			if err != nil {
				return err
			}
			if !valid {
				return conflict
			}
		}
		var tagIDs string
		if len(in.Tags) > 0 {
			ids, err := bulkTagIDs(ctx, tx, in.Tags, in.Action == "add_tags")
			if err != nil {
				return err
			}
			tagIDs = ids
		}
		for _, v := range in.Videos {
			var result sql.Result
			var err error
			switch in.Action {
			case "add_tags":
				result, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO video_tags(video_id,tag_id)
					SELECT ?,value FROM json_each(?)`, v.ID, tagIDs)
			case "remove_tags":
				result, err = tx.ExecContext(ctx, `DELETE FROM video_tags
					WHERE video_id=? AND tag_id IN (SELECT value FROM json_each(?))`, v.ID, tagIDs)
			default:
				favorite := in.Action == "favorite"
				result, err = tx.ExecContext(ctx, "UPDATE videos SET is_favorite=? WHERE id=? AND is_favorite<>?", favorite, v.ID, favorite)
			}
			if err != nil {
				return err
			}
			n, err := result.RowsAffected()
			if err != nil {
				return err
			}
			if n == 0 {
				continue
			}
			if in.Action == "add_tags" {
				var count int
				if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM video_tags WHERE video_id=?", v.ID).Scan(&count); err != nil {
					return err
				}
				if count > maxVideoTags {
					return fault("tag_limit")
				}
			}
			if err := touch(tx, v.ID); err != nil {
				return err
			}
			updated++
		}
		return nil
	})
	return object{"updated": updated}, err
}

// Resolve names once for the whole page using the catalog's NOCASE collation.
// Removing a tag only unlinks videos, even for its last association.
func bulkTagIDs(ctx context.Context, tx *sql.Tx, names []string, create bool) (string, error) {
	data, err := json.Marshal(names)
	if err != nil {
		return "", err
	}
	if create {
		if _, err := tx.ExecContext(ctx, `INSERT INTO tags(name,created_at)
			SELECT DISTINCT label.value COLLATE NOCASE,? FROM json_each(?) label
			WHERE NOT EXISTS (SELECT 1 FROM tags WHERE name=label.value)`, time.Now().UnixMilli(), string(data)); err != nil {
			return "", err
		}
	}
	var ids string
	err = tx.QueryRowContext(ctx, `SELECT json_group_array(id) FROM tags
		WHERE name IN (SELECT value FROM json_each(?))`, string(data)).Scan(&ids)
	return ids, err
}
