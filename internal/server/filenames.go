package server

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"

	"vidhutch/internal/queue"
)

func (s *Server) validateTitleRules(r *http.Request) (any, error) {
	var in *struct {
		Rules json.RawMessage `json:"title_rules"`
		Tags  json.RawMessage `json:"tag_extraction"`
	}
	if r.URL.RawQuery != "" || body(r, &in) != nil || in == nil {
		return nil, invalid
	}
	if _, err := queue.ParseTagExtraction(in.Tags); err != nil {
		return nil, err
	}
	if _, err := queue.ParseTitleRules(in.Rules); err != nil {
		if index := queue.InvalidTitleRuleIndex(err); index > 0 {
			return object{"invalid_rule": index}, nil
		}
		return nil, err
	}
	return object{}, nil
}

type filenameChange struct {
	ID        int64    `json:"id"`
	Filename  string   `json:"filename"`
	Current   string   `json:"current,omitempty"`
	Extracted string   `json:"extracted,omitempty"`
	Edited    bool     `json:"edited"`
	Tags      []string `json:"tags,omitempty"`
}

func (s *Server) libraryTitles(r *http.Request) (any, error) {
	var in *struct {
		IncludeEdited bool `json:"include_edited"`
	}
	if r.URL.RawQuery != "" || body(r, &in) != nil || in == nil {
		return nil, invalid
	}
	job, err := s.queue.EnqueueExtraction(id(r), "extract_titles", in.IncludeEdited)
	return object{"id": job}, err
}

func (s *Server) libraryTags(r *http.Request) (any, error) {
	if !noParameters(r) {
		return nil, invalid
	}
	job, err := s.queue.EnqueueExtraction(id(r), "extract_tags", false)
	return object{"id": job}, err
}

func (s *Server) videoTitles(r *http.Request) (any, error) {
	return s.videoExtraction(r, false)
}

func (s *Server) videoTags(r *http.Request) (any, error) {
	return s.videoExtraction(r, true)
}

func (s *Server) videoExtraction(r *http.Request, tags bool) (any, error) {
	apply := r.Method == http.MethodPost
	var in struct {
		Token string `json:"token"`
	}
	if r.URL.RawQuery != "" || apply && (body(r, &in) != nil || len(in.Token) != sha256.Size*2) {
		return nil, invalid
	}

	ctx := r.Context()
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: !apply})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	change := filenameChange{ID: id(r)}
	var library, revision, videoRevision int64
	var sourceVersion, name, current string
	var edited bool
	var rules queue.TitleRules
	var extraction queue.TagExtraction
	err = tx.QueryRowContext(ctx, `SELECT l.id,l.name,l.updated_at,l.title_rules,l.tag_extraction,
		f.filename,f.source_version,v.updated_at,v.title,v.title_edited
		FROM videos v JOIN media_files f ON f.id=v.media_file_id JOIN media_roots r ON r.id=f.media_root_id
		JOIN media_libraries l ON l.id=r.library_id WHERE v.id=?`, change.ID).
		Scan(&library, &name, &revision, &rules, &extraction,
			&change.Filename, &sourceVersion, &videoRevision, &current, &edited)
	if err != nil {
		return nil, err
	}

	if tags {
		if !extraction.Configured() {
			return nil, queue.ErrTagExtractionDisabled
		}
		var raw []byte
		err = tx.QueryRowContext(ctx, `SELECT json_group_array(g.name) FROM video_tags vt
			JOIN tags g ON g.id=vt.tag_id WHERE vt.video_id=?`, change.ID).Scan(&raw)
		if err != nil {
			return nil, err
		}
		var linked []string
		if err := json.Unmarshal(raw, &linked); err != nil {
			return nil, err
		}
		change.Tags = queue.MissingTags(change.Filename, &extraction, linked)
	} else {
		change.Current, change.Edited = current, edited
		change.Extracted, _ = rules.Extract(change.Filename, &extraction)
	}

	// Recompute the preview in the write transaction before applying it.
	hash := sha256.New()
	fmt.Fprintf(hash, "%d %d %d %q %t\n", library, revision, videoRevision, sourceVersion, tags)
	if err := json.NewEncoder(hash).Encode(change); err != nil {
		return nil, err
	}
	token := hex.EncodeToString(hash.Sum(nil))
	changed := len(change.Tags) > 0 || change.Current != change.Extracted
	if !apply {
		items := []filenameChange{}
		editedCount := 0
		if changed {
			items = append(items, change)
			if change.Edited {
				editedCount = 1
			}
		}
		return object{"name": name, "total": len(items), "edited": editedCount, "items": items, "token": token}, nil
	}
	if in.Token != token {
		return nil, conflict
	}
	if !changed {
		return object{"updated": 0}, nil
	}
	if tags {
		if err := queue.AddVideoTags(tx, change.ID, change.Tags); err != nil {
			return nil, err
		}
		err = touch(tx, change.ID)
	} else {
		err = queue.SetExtractedTitle(tx, change.ID, change.Extracted)
	}
	if err != nil {
		return nil, err
	}
	return object{"updated": 1}, tx.Commit()
}
