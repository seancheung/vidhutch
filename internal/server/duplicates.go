package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
)

// Page by size so copies of a video never land on different pages. The size index
// also lets the correlated query fetch details for just the groups on this page.
func (s *Server) duplicates(r *http.Request) (any, error) {
	roots, err := list(s.db, "SELECT id,path FROM media_roots WHERE enabled=1")
	if err != nil {
		return nil, err
	}
	available := []int64{}
	for _, root := range roots {
		if s.allowedFolder(root["path"].(string)) {
			available = append(available, root["id"].(int64))
		}
	}
	if len(available) == 0 {
		return object{"total": 0, "items": []object{}}, nil
	}
	ids, err := json.Marshal(available)
	if err != nil {
		return nil, err
	}
	const eligible = ` WHERE f.status!='missing' AND r.enabled=1 AND r.id IN (SELECT value FROM json_each(?1)) `
	const groups = ` FROM (
		SELECT f.size_bytes FROM media_files f JOIN videos v ON v.media_file_id=f.id
		JOIN media_roots r ON r.id=f.media_root_id ` + eligible + `
		AND f.size_bytes>0 GROUP BY f.size_bytes HAVING COUNT(*)>1
	) g`
	const details = `g.size_bytes,
		(SELECT json_group_array(json_object(
			'id',v.id,'title',v.title,'source_version',f.source_version,
			'mount_path',r.path,'relative_path',f.relative_path,
			'duration_ms',f.duration_ms,'width',f.width,'height',f.height,
			'thumbnail_url',CASE WHEN t.id IS NOT NULL THEN '/api/videos/'||v.id||'/thumbnail?v='||t.generated_at END
		) ORDER BY v.id) ` + videoFrom + eligible + ` AND f.size_bytes=g.size_bytes) json_videos`
	return s.page(r, details, groups, "g.size_bytes DESC", string(ids))
}

// Verification is opt-in and reads one file at a time. Never hold a database
// transaction while reading media, which may be on a slow network share.
func (s *Server) verifyDuplicate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Version string `json:"source_version"`
		Size    int64  `json:"size_bytes"`
	}
	if id(r) == 0 || body(r, &in) != nil || in.Version == "" || in.Size <= 0 {
		failure(w, invalid)
		return
	}
	if !s.duplicateRead.TryLock() {
		respond(w, http.StatusConflict, object{"code": "duplicate_busy"})
		return
	}
	defer s.duplicateRead.Unlock()
	hash, err := s.duplicateHash(r.Context(), id(r), in.Version, in.Size)
	if r.Context().Err() != nil {
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	respond(w, http.StatusOK, object{"sha256": hash})
}

func (s *Server) duplicateHash(ctx context.Context, video int64, version string, size int64) (string, error) {
	o, err := s.original(video)
	if err != nil {
		return "", err
	}
	if o.Version != version {
		return "", fault("source_changed")
	}
	file, err := os.OpenInRoot(o.dir, filepath.FromSlash(o.relative))
	if err != nil {
		return "", fault("file_unavailable")
	}
	defer file.Close()
	before, err := file.Stat()
	if err != nil || !before.Mode().IsRegular() || before.Size() != size {
		return "", fault("source_changed")
	}
	h := sha256.New()
	buf := make([]byte, 512<<10)
	for remaining := size; remaining > 0; {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, err := io.ReadFull(file, buf[:min(remaining, int64(len(buf)))])
		if err != nil {
			return "", fault("file_unavailable")
		}
		h.Write(buf[:n])
		remaining -= int64(n)
	}
	// A rescan, file replacement or relink during a long read invalidates it.
	current, err := s.original(video)
	if err != nil {
		return "", err
	}
	after, err := os.Stat(current.Path)
	if err != nil || current.Version != version || !os.SameFile(before, after) ||
		after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		return "", fault("source_changed")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
