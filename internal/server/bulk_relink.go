package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
)

// A file with one candidate is still ambiguous if that candidate fits any
// other missing record. Resolve both directions before showing a target.
func (s *Server) relinkPlan(ctx context.Context, tx *sql.Tx, library int64) ([]object, error) {
	var exists int
	if err := tx.QueryRowContext(ctx, "SELECT 1 FROM media_libraries WHERE id=?", library).Scan(&exists); err != nil {
		return nil, err
	}
	folders, err := list(tx, "SELECT id,path FROM media_roots WHERE enabled=1 AND library_id=?", library)
	if err != nil {
		return nil, err
	}
	available := []int64{}
	for _, folder := range folders {
		if s.allowedFolder(folder["path"].(string)) {
			available = append(available, folder["id"].(int64))
		}
	}
	roots, err := json.Marshal(available)
	if err != nil {
		return nil, err
	}
	return list(tx, `WITH matches AS (
		SELECT original.id missing,v.id target,count(*) OVER (PARTITION BY v.id) owners`+relinkMatches+`
		AND f.status='ready' AND r.id IN (SELECT value FROM json_each(?))
	), choices AS (
		SELECT missing,CASE WHEN count(*)=1 AND max(owners)=1 THEN min(target) END target
		FROM matches GROUP BY missing
	)
	SELECT v.id,v.title,v.updated_at revision,f.source_version version,r.path mount_path,f.relative_path,
		f.size_bytes,f.duration_ms,f.width,f.height,
		c.missing IS NOT NULL AND c.target IS NULL bool_ambiguous,
		n.id target,n.title target_title,n.updated_at target_revision,nf.source_version target_version,
		nr.path target_mount,nf.relative_path target_path
	FROM videos v JOIN media_files f ON f.id=v.media_file_id
	JOIN media_roots r ON r.id=f.media_root_id
	LEFT JOIN choices c ON c.missing=v.id
	LEFT JOIN videos n ON n.id=c.target
	LEFT JOIN media_files nf ON nf.id=n.media_file_id
	LEFT JOIN media_roots nr ON nr.id=nf.media_root_id
	WHERE r.library_id=? AND f.status='missing'
	ORDER BY n.id IS NULL,bool_ambiguous DESC,r.path,f.relative_path`, string(roots), library)
}

func (s *Server) previewRelink(r *http.Request) (any, error) {
	if r.URL.RawQuery != "" {
		return nil, invalid
	}
	tx, err := s.db.BeginTx(r.Context(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	items, err := s.relinkPlan(r.Context(), tx, id(r))
	return object{"items": items}, err
}

func (s *Server) bulkRelink(r *http.Request) (any, error) {
	var in struct {
		Pairs []struct {
			ID int64
			relinkRequest
		}
	}
	if r.URL.RawQuery != "" || body(r, &in) != nil || len(in.Pairs) == 0 {
		return nil, invalid
	}
	selected := make(map[int64]int64, len(in.Pairs))
	for _, pair := range in.Pairs {
		if !pair.valid(pair.ID) || selected[pair.ID] != 0 || pair.Version == "" || pair.TargetVersion == "" {
			return nil, invalid
		}
		selected[pair.ID] = pair.Target
	}
	// Stat each selected target before taking the database write lock.
	for _, pair := range in.Pairs {
		if err := r.Context().Err(); err != nil {
			return nil, err
		}
		if _, err := s.original(pair.Target); err != nil {
			return nil, err
		}
	}
	var retired []thumbnailFile
	err := s.write(func(tx *sql.Tx) error {
		// A scan can introduce ambiguity even when neither selected video changed.
		items, err := s.relinkPlan(r.Context(), tx, id(r))
		if err != nil {
			return err
		}
		for _, item := range items {
			vid := item["id"].(int64)
			if item["target"] == selected[vid] {
				delete(selected, vid)
			}
		}
		if len(selected) != 0 {
			return conflict
		}
		for _, pair := range in.Pairs {
			if err := r.Context().Err(); err != nil {
				return err
			}
			if err := s.mergeRelink(tx, pair.ID, pair.relinkRequest, &retired); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.finishMediaChange(retired)
	return object{"relinked": len(in.Pairs)}, nil
}
