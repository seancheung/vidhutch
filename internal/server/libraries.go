package server

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"vidhutch/internal/queue"
	"vidhutch/launcher/share"
)

const librarySelect = `SELECT l.id,l.name,l.sort_order,l.created_at,l.updated_at,l.thumbnail_mode,l.thumbnail_settings json_thumbnail_settings,
 l.ignore_patterns json_ignore_patterns,l.title_rules json_title_rules,l.tag_extraction json_tag_extraction,
 CASE WHEN l.cover_path IS NOT NULL THEN '/api/libraries/'||l.id||'/cover?v='||l.updated_at END cover_url,
 (SELECT count(*) FROM media_roots WHERE library_id=l.id) folder_count,
 (SELECT count(*) FROM media_roots r JOIN media_files f ON f.media_root_id=r.id
   JOIN videos v ON v.media_file_id=f.id WHERE r.library_id=l.id) video_count
 FROM media_libraries l `

func (s *Server) libraries(r *http.Request) (any, error) {
	return list(s.db, librarySelect+"ORDER BY l.sort_order,l.id")
}

func (s *Server) library(r *http.Request) (any, error) {
	return s.libraryDetail(id(r))
}

func (s *Server) libraryDetail(library int64) (object, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	result, err := one(tx, librarySelect+"WHERE l.id=?", library)
	if err != nil {
		return nil, err
	}
	result["folders"], err = s.folders(tx, library)
	return result, err
}

type folderEdit struct {
	ID                int64           `json:"id"`
	Name              *string         `json:"name"`
	Enabled           *bool           `json:"enabled"`
	IncludeSubfolders *bool           `json:"include_subfolders"`
	Prefix            json.RawMessage `json:"external_playback_prefix"`
	Mount             int64           `json:"mount_id"`
	Relative          *string         `json:"relative_path"`
	path              string
}

type folderList []folderEdit

func (f *folderList) UnmarshalJSON(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode((*[]folderEdit)(f)); err != nil || *f == nil {
		return invalid
	}
	return nil
}

type libraryEdit struct {
	Name          *string         `json:"name"`
	Order         *int64          `json:"sort_order"`
	Revision      *int64          `json:"revision"`
	Cover         *string         `json:"cover"`
	Thumbnail     thumbnailInput  `json:"thumbnail_settings"`
	ThumbnailMode json.RawMessage `json:"thumbnail_mode"`
	Ignore        json.RawMessage `json:"ignore_patterns"`
	Titles        json.RawMessage `json:"title_rules"`
	Tags          json.RawMessage `json:"tag_extraction"`
	Folders       folderList      `json:"folders"`
}

func (s *Server) saveLibrary(r *http.Request) (any, error) {
	var in libraryEdit
	library := id(r)
	if body(r, &in) != nil || library == 0 && (in.Name == nil || in.Revision != nil) {
		return nil, invalid
	}
	if in.Name != nil {
		name, err := clean(*in.Name)
		if err != nil {
			return nil, err
		}
		in.Name = &name
	}
	var thumbnailMode *string
	if in.ThumbnailMode != nil {
		var mode string
		if json.Unmarshal(in.ThumbnailMode, &mode) != nil || mode != "manual" && mode != "auto" && mode != "disabled" {
			return nil, invalid
		}
		thumbnailMode = &mode
	}
	ignore, err := queue.ParseIgnorePatterns(in.Ignore)
	if err != nil {
		return nil, err
	}
	titles, err := queue.ParseTitleRules(in.Titles)
	if err != nil {
		return nil, err
	}
	extraction, err := queue.ParseTagExtraction(in.Tags)
	if err != nil {
		return nil, err
	}
	for i := range in.Folders {
		f := &in.Folders[i]
		if f.ID > 0 {
			if f.Mount != 0 || f.Relative != nil || library == 0 {
				return nil, invalid
			}
			continue
		}
		if f.ID < 0 || f.Relative == nil {
			return nil, invalid
		}
		path, err := s.folderPath(f.Mount, *f.Relative)
		if err != nil {
			return nil, err
		}
		f.path = path
	}
	var oldCover sql.NullString
	var coverSize int
	var thumbnails []thumbnailFile
	if in.Cover != nil && *in.Cover != "" {
		path, size, err := s.saveCover(*in.Cover)
		if err != nil {
			return nil, err
		}
		in.Cover = &path
		coverSize = size
	}
	err = s.write(func(tx *sql.Tx) error {
		now := time.Now().UnixMilli()
		if library == 0 {
			err := tx.QueryRow(`INSERT INTO media_libraries(name,sort_order,cover_path,cover_size_bytes,ignore_patterns,title_rules,thumbnail_mode,created_at,updated_at)
        VALUES(?,coalesce(?,0),nullif(?,''),nullif(?,0),coalesce(?,'[]'),coalesce(?,'[]'),coalesce(?,'manual'),?,?) RETURNING id`,
				in.Name, in.Order, in.Cover, coverSize, ignore, titles, thumbnailMode, now, now).Scan(&library)
			if err != nil {
				return err
			}
		} else {
			var revision int64
			if err := tx.QueryRow("SELECT updated_at,cover_path FROM media_libraries WHERE id=?", library).Scan(&revision, &oldCover); err != nil {
				return err
			}
			if in.Revision != nil && *in.Revision != revision {
				return conflict
			}
			if _, err := tx.Exec(`UPDATE media_libraries SET name=coalesce(?,name),sort_order=coalesce(?,sort_order),
        cover_path=nullif(coalesce(?,cover_path),''),ignore_patterns=coalesce(?,ignore_patterns),
        cover_size_bytes=CASE WHEN ? IS NULL THEN cover_size_bytes ELSE nullif(?,0) END,
        title_rules=coalesce(?,title_rules),thumbnail_mode=coalesce(?,thumbnail_mode),
        updated_at=max(updated_at+1,?) WHERE id=?`, in.Name, in.Order, in.Cover, ignore, in.Cover, coverSize, titles, thumbnailMode, now, library); err != nil {
				return err
			}
		}
		if extraction != nil {
			if _, err := tx.Exec("UPDATE media_libraries SET tag_extraction=? WHERE id=?", extraction, library); err != nil {
				return err
			}
		}
		if in.Thumbnail.value != nil {
			settings, err := json.Marshal(in.Thumbnail.value)
			if err != nil {
				return err
			}
			if _, err := tx.Exec("UPDATE media_libraries SET thumbnail_settings=? WHERE id=?", string(settings), library); err != nil {
				return err
			}
		}
		if in.Folders == nil {
			return nil
		}
		var err error
		thumbnails, err = s.replaceFolders(tx, library, in.Folders)
		return err
	})
	if err != nil {
		if in.Cover != nil {
			s.removeCover(*in.Cover)
		}
		return nil, err
	}
	if in.Cover != nil {
		s.removeCover(oldCover.String)
	}
	if in.Folders != nil {
		s.finishMediaChange(thumbnails)
	}
	return s.libraryDetail(library)
}

// Folder membership is a replacement set. An existing ID is valid only in
// its current library. No edit can implicitly move a folder from another one.
func (s *Server) replaceFolders(tx *sql.Tx, library int64, folders folderList) ([]thumbnailFile, error) {
	current, err := list(tx, "SELECT id FROM media_roots WHERE library_id=?", library)
	if err != nil {
		return nil, err
	}
	keep := map[int64]bool{}
	for _, f := range folders {
		if f.ID == 0 {
			continue
		}
		if keep[f.ID] {
			return nil, fault("folder_overlap")
		}
		keep[f.ID] = true
		if err := s.editFolder(tx, library, f); err != nil {
			return nil, err
		}
	}
	var thumbnails []thumbnailFile
	for _, row := range current {
		root := row["id"].(int64)
		if keep[root] {
			continue
		}
		paths, err := removeFolder(tx, root)
		if err != nil {
			return nil, err
		}
		thumbnails = append(thumbnails, paths...)
	}
	for _, f := range folders {
		if f.ID != 0 {
			continue
		}
		if err := s.editFolder(tx, library, f); err != nil {
			return nil, err
		}
	}
	return thumbnails, nil
}

type thumbnailFile struct {
	path   string
	marker bool
}

func removeFolder(tx *sql.Tx, root int64) ([]thumbnailFile, error) {
	paths, err := thumbnailPaths(tx, `SELECT v.id FROM media_files f JOIN videos v ON v.media_file_id=f.id
		WHERE f.media_root_id=?`, root)
	if err != nil {
		return nil, err
	}
	_, err = tx.Exec("DELETE FROM media_roots WHERE id=?", root)
	return paths, err
}

// Capture both sets of paths before a cascading delete. Retire files only
// after the transaction has committed.
func thumbnailPaths(tx *sql.Tx, videoIDs string, args ...any) ([]thumbnailFile, error) {
	rows, err := tx.Query(`WITH owned(id) AS (`+videoIDs+`)
	SELECT t.path,0 FROM owned v JOIN thumbnails t ON t.video_id=v.id
	UNION ALL
	SELECT mt.path,1 FROM owned v JOIN markers m ON m.video_id=v.id
		JOIN marker_thumbnails mt ON mt.marker_id=m.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var paths []thumbnailFile
	for rows.Next() {
		var file thumbnailFile
		if err := rows.Scan(&file.path, &file.marker); err != nil {
			return nil, err
		}
		paths = append(paths, file)
	}
	return paths, rows.Err()
}

func (s *Server) finishMediaChange(thumbnails []thumbnailFile) {
	s.queue.Revalidate()
	s.player.Revalidate()
	for _, file := range thumbnails {
		if file.marker {
			s.queue.RemoveMarkerThumbnail(file.path)
		} else {
			s.queue.RemoveThumbnail(file.path)
		}
	}
}

func (s *Server) editFolder(tx *sql.Tx, library int64, f folderEdit) error {
	var name, path string
	var prefix sql.NullString
	var enabled bool
	if f.ID != 0 {
		err := tx.QueryRow(`SELECT name,path,enabled,external_playback_prefix FROM media_roots
      WHERE id=? AND library_id=?`, f.ID, library).Scan(&name, &path, &enabled, &prefix)
		if err == sql.ErrNoRows {
			return fault("folder_attached")
		}
		if err != nil {
			return err
		}
		if f.Enabled != nil && *f.Enabled && !enabled && !s.allowedFolder(path) {
			return fault("root_unavailable")
		}
	} else {
		path = f.path
		enabled = true
		name = filepath.Base(path)
		roots, err := list(tx, "SELECT path FROM media_roots")
		if err != nil {
			return err
		}
		for _, r := range roots {
			other := r["path"].(string)
			if inside(other, path) || inside(path, other) {
				return fault("folder_overlap")
			}
		}
	}
	if f.Name != nil {
		name = *f.Name
	}
	name, err := clean(name)
	if err != nil {
		return err
	}
	if f.Enabled != nil {
		enabled = *f.Enabled
	}
	if f.Prefix != nil {
		var raw string
		if json.Unmarshal(f.Prefix, &raw) != nil {
			return invalid
		}
		value, err := share.Normalize(strings.TrimSpace(raw))
		if err != nil {
			return fault("invalid_prefix")
		}
		prefix = sql.NullString{String: value, Valid: value != ""}
	}
	if f.ID == 0 {
		_, err = tx.Exec(`INSERT INTO media_roots(library_id,name,path,enabled,external_playback_prefix,include_subfolders)
			VALUES(?,?,?,?,?,coalesce(?,1))`, library, name, path, enabled, prefix, f.IncludeSubfolders)
		return err
	}
	if !enabled {
		if err := queue.CancelFolderTx(tx, f.ID); err != nil {
			return err
		}
	}
	_, err = tx.Exec(`UPDATE media_roots SET name=?,enabled=?,external_playback_prefix=?,
		include_subfolders=coalesce(?,include_subfolders) WHERE id=?`, name, enabled, prefix, f.IncludeSubfolders, f.ID)
	return err
}

func touchLibrary(tx *sql.Tx, library int64) error {
	result, err := tx.Exec("UPDATE media_libraries SET updated_at=max(updated_at+1,?) WHERE id=?", time.Now().UnixMilli(), library)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Server) moveFolder(r *http.Request) (any, error) {
	var in struct {
		From     int64 `json:"from_library_id"`
		To       int64 `json:"library_id"`
		Revision int64 `json:"revision"`
	}
	if body(r, &in) != nil || in.From <= 0 || in.To <= 0 || in.From == in.To || in.Revision <= 0 {
		return nil, invalid
	}
	// The source editor keeps its draft after moving a folder. Only this
	// transaction's revision is safe to use for its next replacement set.
	var revision int64
	err := s.write(func(tx *sql.Tx) error {
		err := tx.QueryRow(`UPDATE media_libraries SET updated_at=max(updated_at+1,?)
			WHERE id=? AND updated_at=? RETURNING updated_at`, time.Now().UnixMilli(), in.From, in.Revision).Scan(&revision)
		if err == sql.ErrNoRows {
			return conflict
		}
		if err != nil {
			return err
		}
		if err := touchLibrary(tx, in.To); err != nil {
			return err
		}
		result, err := tx.Exec("UPDATE media_roots SET library_id=? WHERE id=? AND library_id=?", in.To, id(r), in.From)
		if err != nil {
			return err
		}
		if n, _ := result.RowsAffected(); n != 1 {
			return conflict
		}
		return nil
	})
	return object{"revision": revision}, err
}

func (s *Server) deleteLibrary(r *http.Request) (any, error) {
	var in struct {
		Revision *int64 `json:"revision"`
	}
	if r.ContentLength != 0 && body(r, &in) != nil {
		return nil, invalid
	}
	var old sql.NullString
	var thumbnails []thumbnailFile
	err := s.write(func(tx *sql.Tx) error {
		var revision int64
		if err := tx.QueryRow("SELECT cover_path,updated_at FROM media_libraries WHERE id=?", id(r)).Scan(&old, &revision); err != nil {
			return err
		}
		if in.Revision != nil && *in.Revision != revision {
			return conflict
		}
		var err error
		thumbnails, err = s.replaceFolders(tx, id(r), nil)
		if err != nil {
			return err
		}
		_, err = tx.Exec("DELETE FROM media_libraries WHERE id=?", id(r))
		return err
	})
	if err == nil {
		s.removeCover(old.String)
		s.finishMediaChange(thumbnails)
	}
	return nil, err
}
