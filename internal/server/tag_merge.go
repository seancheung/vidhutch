package server

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

type tagMergePreview struct {
	SourceName  string `json:"source_name"`
	TargetName  string `json:"target_name"`
	SourceCount int    `json:"source_count"`
	TargetCount int    `json:"target_count"`
	Overlap     int    `json:"overlap"`
	Token       string `json:"token"`
}

// Bind confirmation to both names and the exact association sets. Moving
// a tag from one video to another can leave every displayed count unchanged.
func tagMergeSnapshot(ctx context.Context, tx *sql.Tx, source, target int64) (tagMergePreview, error) {
	var p tagMergePreview
	err := tx.QueryRowContext(ctx, `SELECT a.name,b.name FROM tags a JOIN tags b ON b.id=? WHERE a.id=?`,
		target, source).Scan(&p.SourceName, &p.TargetName)
	if err != nil {
		return p, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT video_id,tag_id FROM video_tags
		WHERE tag_id IN (?,?) ORDER BY video_id,tag_id`, source, target)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	hash := sha256.New()
	fmt.Fprintf(hash, "%d %q %d %q\n", source, p.SourceName, target, p.TargetName)
	var previous int64
	for rows.Next() {
		var video, tag int64
		if err := rows.Scan(&video, &tag); err != nil {
			return p, err
		}
		fmt.Fprintf(hash, "%d %d\n", video, tag)
		if tag == source {
			p.SourceCount++
		} else {
			p.TargetCount++
		}
		if video == previous {
			p.Overlap++
		}
		previous = video
	}
	p.Token = hex.EncodeToString(hash.Sum(nil))
	return p, rows.Err()
}

func (s *Server) previewTagMerge(r *http.Request) (any, error) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	target := number(q.Get("target"))
	if err != nil || len(q) != 1 || len(q["target"]) != 1 || target == 0 || target == id(r) {
		return nil, invalid
	}
	tx, err := s.db.BeginTx(r.Context(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	return tagMergeSnapshot(r.Context(), tx, id(r), target)
}

func (s *Server) mergeTag(r *http.Request) (any, error) {
	var in struct {
		Target int64
		Token  string
	}
	source := id(r)
	if r.URL.RawQuery != "" || body(r, &in) != nil || in.Target <= 0 || in.Target == source || len(in.Token) != sha256.Size*2 {
		return nil, invalid
	}
	ctx := r.Context()
	err := s.write(func(tx *sql.Tx) error {
		p, err := tagMergeSnapshot(ctx, tx, source, in.Target)
		if err == sql.ErrNoRows {
			return conflict
		}
		if err != nil {
			return err
		}
		if p.Token != in.Token {
			return conflict
		}
		// Invalidate stale editors even when a video already had both tags.
		if _, err := tx.ExecContext(ctx, `UPDATE videos SET updated_at=max(updated_at+1,?)
			WHERE id IN (SELECT video_id FROM video_tags WHERE tag_id=?)`, time.Now().UnixMilli(), source); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO video_tags(video_id,tag_id)
			SELECT video_id,? FROM video_tags WHERE tag_id=? ON CONFLICT(video_id,tag_id) DO NOTHING`, in.Target, source); err != nil {
			return err
		}
		if err := updateCollectionTags(tx, p.SourceName, p.TargetName); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM tags WHERE id=?", source)
		return err
	})
	return object{"id": in.Target}, err
}
