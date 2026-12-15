package server

import (
	"encoding/json"
	"net/http"
	"net/url"
)

// Paginate individual markers so every matching position can be reached,
// even when a single video spans several pages.
func (s *Server) browseMarkers(r *http.Request) (any, error) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return nil, invalid
	}
	order := map[string]string{"": "DESC", "asc": "ASC", "desc": "DESC"}[q.Get("order")]
	sort := map[string]string{
		"":         "m.created_at",
		"added":    "m.created_at",
		"name":     "m.name COLLATE NOCASE",
		"video":    "v.title COLLATE NOCASE",
		"position": "m.position_ms",
	}[q.Get("sort")]
	if sort == "" || order == "" {
		return nil, invalid
	}
	by := sort + " " + order + ",m.id " + order
	if q.Get("sort") == "video" {
		// Keep each video's timeline in playback order in either direction.
		by = sort + " " + order + ",v.id,m.position_ms,m.id"
	}
	scope, args, err := videoScope(q)
	if err != nil || len(args) > 32000 {
		return nil, invalid
	}
	const columns = `m.id,m.video_id,m.name,m.position_ms,m.created_at,v.title,
		f.media_root_id,f.duration_ms,f.status,l.name library_name,
		CASE WHEN mt.marker_id IS NOT NULL THEN '/api/videos/'||v.id||'/markers/'||m.id||'/thumbnail?v='||mt.generated_at END thumbnail_url`
	from := `FROM markers m JOIN videos v ON v.id=m.video_id
		JOIN media_files f ON f.id=v.media_file_id
		JOIN media_roots r ON r.id=f.media_root_id JOIN media_libraries l ON l.id=r.library_id
		LEFT JOIN marker_thumbnails mt ON mt.marker_id=m.id WHERE 1` + scope
	if terms := videoSearchTerms(q.Get("q")); len(terms) > 0 {
		encoded, err := json.Marshal(terms)
		if err != nil {
			return nil, err
		}
		from += ` AND NOT EXISTS (SELECT 1 FROM json_each(?) term
			WHERE NOT (instr(lower(m.name),lower(term.value)) OR instr(lower(v.title),lower(term.value))))`
		args = append(args, string(encoded))
	}
	return s.page(r, columns, from, by, args...)
}
