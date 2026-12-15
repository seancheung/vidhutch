package server

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

type queryer interface {
	Query(string, ...any) (*sql.Rows, error)
}

// Each projection explicitly names public columns. JSON subqueries are used
// for child collections so joins cannot duplicate items or distort pagination.
func list(q queryer, stmt string, args ...any) ([]object, error) {
	rows, err := q.Query(stmt, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	values := make([]any, len(keys))
	ptrs := make([]any, len(keys))
	for i := range values {
		ptrs[i] = &values[i]
	}
	out := []object{}
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		row := object{}
		for i, k := range keys {
			val := values[i]
			if strings.HasPrefix(k, "json_") {
				k = k[5:]
				if val != nil {
					val = json.RawMessage(val.(string))
				}
			} else if strings.HasPrefix(k, "bool_") {
				k = k[5:]
				val = val == int64(1)
			}
			row[k] = val
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func one(q queryer, stmt string, args ...any) (object, error) {
	rows, err := list(q, stmt, args...)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, sql.ErrNoRows
	}
	return rows[0], nil
}

func (s *Server) write(f func(*sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = f(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Server) page(r *http.Request, fields, from, order string, args ...any) (object, error) {
	offset, limit := number(r.URL.Query().Get("offset")), number(r.URL.Query().Get("limit"))
	if limit == 0 || limit > 200 {
		limit = 60
	}
	// A scan may commit between statements. Pin both reads to one snapshot.
	tx, err := s.db.BeginTx(r.Context(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var count int64
	if err := tx.QueryRowContext(r.Context(), "SELECT COUNT(*) "+from, args...).Scan(&count); err != nil {
		return nil, err
	}
	items, err := list(tx, "SELECT "+fields+" "+from+" ORDER BY "+order+" LIMIT ? OFFSET ?", append(args, limit, offset)...)
	return object{"total": count, "items": items}, err
}

const videoFrom = ` FROM videos v JOIN media_files f ON v.media_file_id=f.id
 JOIN media_roots r ON r.id=f.media_root_id LEFT JOIN thumbnails t ON t.video_id=v.id `

const fields = `v.id,v.media_file_id,v.title,v.is_favorite bool_is_favorite,v.updated_at,
 f.media_root_id,r.library_id,r.name root_name,r.path mount_path,r.enabled bool_enabled,f.relative_path,f.filename,f.size_bytes,
 f.modified_at,f.source_version,f.duration_ms,f.width,f.height,f.container_format,f.bitrate,f.status,
 (SELECT j.status FROM jobs j WHERE j.media_file_id=f.id AND j.source_version=f.source_version AND j.type='thumbnail' ORDER BY j.id DESC LIMIT 1) thumbnail_status,
 CASE WHEN t.id IS NOT NULL THEN '/api/videos/'||v.id||'/thumbnail?v='||t.generated_at END thumbnail_url,
 (SELECT json_group_array(name ORDER BY name COLLATE NOCASE) FROM tags g JOIN video_tags vt ON g.id=vt.tag_id WHERE vt.video_id=v.id) json_tags,
 (SELECT json_group_array(json_object('id',m.id,'name',m.name,'position_ms',m.position_ms,'updated_at',m.updated_at,
    'thumbnail_url',CASE WHEN mt.marker_id IS NOT NULL THEN '/api/videos/'||v.id||'/markers/'||m.id||'/thumbnail?v='||mt.generated_at END)
    ORDER BY m.position_ms,m.id) FROM markers m LEFT JOIN marker_thumbnails mt ON mt.marker_id=m.id
    WHERE m.video_id=v.id) json_markers`

// Keep spaces inside quotes, including while the user is typing a phrase
// and hasn't entered its closing quote yet.
func videoSearchTerms(query string) []string {
	var terms []string
	for query != "" {
		plain, quoted, found := strings.Cut(query, `"`)
		terms = append(terms, strings.Fields(plain)...)
		if !found {
			break
		}
		// Tag links escape a literal double quote by doubling it.
		var phrase strings.Builder
		for {
			part, rest, _ := strings.Cut(quoted, `"`)
			phrase.WriteString(part)
			if !strings.HasPrefix(rest, `"`) {
				query = rest
				break
			}
			phrase.WriteByte('"')
			quoted = rest[1:]
		}
		if strings.TrimSpace(phrase.String()) != "" {
			terms = append(terms, phrase.String())
		}
	}
	return terms
}

// Each term can match any selected field. The path option covers both
// the filename and the full path under the library folder.
func videoSearchPredicates(values []string) ([]string, error) {
	selected := "title,path,tags,markers"
	if len(values) > 1 {
		return nil, invalid
	}
	if len(values) == 1 {
		selected = values[0]
	}
	seen := map[string]bool{}
	var predicates []string
	for field := range strings.SplitSeq(selected, ",") {
		if seen[field] {
			continue
		}
		seen[field] = true
		switch field {
		case "title":
			predicates = append(predicates, "instr(lower(v.title),lower(term.value))")
		case "path":
			// Relative paths use / even when the UI displays a Windows path.
			predicates = append(predicates, `instr(lower(rtrim(replace(r.path,'\','/'),'/')||'/'||f.relative_path),
				lower(replace(term.value,'\','/')))`)
		case "tags":
			predicates = append(predicates, `EXISTS(SELECT 1 FROM tags g JOIN video_tags vt ON vt.tag_id=g.id
				WHERE vt.video_id=v.id AND instr(lower(g.name),lower(term.value)))`)
		case "markers":
			predicates = append(predicates, `EXISTS(SELECT 1 FROM markers m WHERE m.video_id=v.id AND instr(lower(m.name),lower(term.value)))`)
		default:
			return nil, invalid
		}
	}
	return predicates, nil
}

// Use the shorter side for both orientations. The schema requires width
// and height to be either both positive or both NULL.
var resolutionBands = map[string]string{
	"2160":     "min(f.width,f.height)>=2160",
	"1440":     "min(f.width,f.height) BETWEEN 1440 AND 2159",
	"1080":     "min(f.width,f.height) BETWEEN 1080 AND 1439",
	"720":      "min(f.width,f.height) BETWEEN 720 AND 1079",
	"480":      "min(f.width,f.height) BETWEEN 480 AND 719",
	"below480": "min(f.width,f.height) BETWEEN 1 AND 479",
	"unknown":  "f.width IS NULL",
}

type videoQuery struct {
	from, order string
	args        []any
	terms       []string
}

func parseVideoQuery(q url.Values) (videoQuery, error) {
	sort := map[string]string{
		"":           "v.title COLLATE NOCASE",
		"name":       "v.title COLLATE NOCASE",
		"size":       "f.size_bytes",
		"duration":   "f.duration_ms",
		"resolution": "f.width*f.height",
		"created":    "f.created_at",
		"modified":   "f.modified_at",
		"added":      "v.created_at",
	}[q.Get("sort")]
	order := map[string]string{"": "ASC", "asc": "ASC", "desc": "DESC"}[q.Get("order")]
	if sort == "" || order == "" {
		return videoQuery{}, invalid
	}
	predicates, err := videoSearchPredicates(q["fields"])
	if err != nil {
		return videoQuery{}, err
	}
	from := videoFrom
	if q.Get("available") == "1" && q.Get("relink") == "1" {
		from = relinkFrom
	}
	from += " WHERE 1"
	var args []any
	terms := videoSearchTerms(q.Get("q"))
	if len(terms) > 0 {
		encoded, err := json.Marshal(terms)
		if err != nil {
			return videoQuery{}, err
		}
		// Exclude a video if any term misses all selected fields. Keep the
		// SQL and parameter count fixed regardless of the number of terms.
		from += " AND NOT EXISTS (SELECT 1 FROM json_each(?) term WHERE NOT (" + strings.Join(predicates, " OR ") + "))"
		args = append(args, string(encoded))
	}
	if q.Get("favorite") == "1" {
		from += " AND v.is_favorite=1"
	}
	if q.Get("marked") == "1" {
		from += " AND EXISTS(SELECT 1 FROM markers m WHERE m.video_id=v.id)"
	}
	if values := q["resolution"]; len(values) > 0 {
		if len(values) != 1 {
			return videoQuery{}, invalid
		}
		var bands []string
		for value := range strings.SplitSeq(values[0], ",") {
			condition, ok := resolutionBands[value]
			if !ok {
				return videoQuery{}, invalid
			}
			if !slices.Contains(bands, condition) {
				bands = append(bands, condition)
			}
		}
		from += " AND (" + strings.Join(bands, " OR ") + ")"
	}
	if status := q.Get("status"); status != "" {
		from += " AND f.status=?"
		args = append(args, status)
	}
	scope, scopeArgs, err := videoScope(q)
	if err != nil {
		return videoQuery{}, err
	}
	advanced, filterArgs, err := advancedFilters(q)
	if err != nil {
		return videoQuery{}, err
	}
	args = append(args, scopeArgs...)
	return videoQuery{
		from:  from + scope + advanced,
		order: fmt.Sprintf("%s %s NULLS LAST,v.id", sort, order),
		args:  append(args, filterArgs...),
		terms: terms,
	}, nil
}

func videoScope(q url.Values) (string, []any, error) {
	// Whole libraries and individual folders form one selection. Other filters
	// must apply to both sides, even when the selected folders overlap a library.
	var scope []string
	var args []any
	for _, group := range []struct{ key, column string }{{"library", "r.library_id"}, {"root", "f.media_root_id"}} {
		ids := make([]int64, 0, len(q[group.key]))
		for _, raw := range q[group.key] {
			n := number(raw)
			if n == 0 {
				return "", nil, invalid
			}
			ids = append(ids, n)
		}
		slices.Sort(ids)
		ids = slices.Compact(ids)
		if len(ids) > 0 {
			scope = append(scope, group.column+" IN ("+strings.Repeat("?,", len(ids)-1)+"?)")
			for _, n := range ids {
				args = append(args, n)
			}
		}
	}
	if len(scope) > 0 {
		return " AND (" + strings.Join(scope, " OR ") + ")", args, nil
	}
	return "", nil, nil
}

func (s *Server) videos(r *http.Request) (any, error) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return nil, invalid
	}
	query, err := parseVideoQuery(q)
	if err != nil {
		return nil, err
	}
	result, err := s.videoPage(r, query.from, query.order, query.args, q.Get("available") == "1", 0)
	if err == nil && len(query.terms) > 0 {
		// The home page uses the same phrases to link matching markers.
		result["search_terms"] = query.terms
	}
	return result, err
}

func (s *Server) videoPage(r *http.Request, from, order string, args []any, availableOnly bool, library int64) (object, error) {
	available := map[int64]bool{}
	if availableOnly {
		folders, err := list(s.db, "SELECT id,path FROM media_roots WHERE enabled=1 AND (?=0 OR library_id=?)", library, library)
		if err != nil {
			return nil, err
		}
		from += " AND r.enabled=1 AND f.status='ready' AND f.media_root_id IN (0"
		for _, folder := range folders {
			root := folder["id"].(int64)
			available[root] = s.allowedFolder(folder["path"].(string))
			if available[root] {
				from += ",?"
				args = append(args, root)
			}
		}
		from += ")"
	}
	if len(args) > 32000 {
		return nil, invalid
	}
	result, err := s.page(r, fields, from, order, args...)
	if err != nil {
		return nil, err
	}
	for _, item := range result["items"].([]object) {
		root := item["media_root_id"].(int64)
		if _, ok := available[root]; !ok {
			available[root] = s.allowedFolder(item["mount_path"].(string))
		}
		item["available"] = available[root]
	}
	return result, nil
}

func (s *Server) detail(r *http.Request) (any, error) {
	video, err := one(s.db, "SELECT "+fields+`,
 l.thumbnail_mode,json_extract(l.tag_extraction,'$.pattern')<>'' bool_tag_extraction_configured,
 (SELECT json_group_array(json_object('type',type,'codec',codec,'stream_index',stream_index,'is_default',json(CASE is_default WHEN 1 THEN 'true' ELSE 'false' END),
 'profile',profile,'level',level,'width',width,'height',height,'rotation',rotation,'pixel_format',pixel_format,'bit_depth',bit_depth,
 'sample_rate',sample_rate,'frame_rate',frame_rate,'language',language,'channels',channels) ORDER BY is_default DESC,stream_index)
 FROM media_streams WHERE media_file_id=f.id) json_streams `+videoFrom+" JOIN media_libraries l ON l.id=r.library_id WHERE v.id=?", id(r))
	if err != nil {
		return nil, err
	}
	video["available"] = s.allowedFolder(video["mount_path"].(string))
	return video, nil
}

// Image totals use catalog data only, so opening Settings never walks the filesystem.
func (s *Server) statistics(r *http.Request) (any, error) {
	return one(s.db, `SELECT *,
		(SELECT count(*) FROM videos) videos,
		(SELECT count(*) FROM tags) tags,
		(SELECT count(*) FROM markers) markers
	FROM (SELECT count(*) libraries, count(cover_path) covers, coalesce(sum(cover_size_bytes),0) cover_bytes,
		count(cover_path)-count(cover_size_bytes) unknown_covers FROM media_libraries)
	CROSS JOIN (SELECT count(*) thumbnails, coalesce(sum(size_bytes),0) thumbnail_bytes FROM thumbnails)
	CROSS JOIN (SELECT count(*) marker_thumbnails, coalesce(sum(size_bytes),0) marker_bytes,
		count(*)-count(size_bytes) unknown_markers FROM marker_thumbnails)`)
}

func (s *Server) summary(r *http.Request) (any, error) {
	v, err := one(s.db, `SELECT
 (SELECT count(*) FROM videos) videos,
 (SELECT count(*) FROM media_libraries) libraries,
 (SELECT count(*) FROM media_roots) roots,
 (SELECT count(*) FROM scan_runs WHERE status IN ('queued','running')) scanning,
 (SELECT coalesce(sum(total_files),0) FROM scan_runs WHERE status IN ('queued','running')) discovered,
 (SELECT count(*) FROM scan_runs WHERE status='awaiting_confirmation') awaiting,
 (SELECT count(*) FROM jobs WHERE status='running') running,
 (SELECT count(*) FROM jobs WHERE status='queued') queued,
 EXISTS(SELECT 1 FROM jobs WHERE `+clearableJob+`) bool_can_clear_jobs,
 (SELECT count(*) FROM jobs j WHERE j.status='failed' AND j.type!='scan' AND NOT EXISTS
  (SELECT 1 FROM jobs j2 WHERE j2.type=j.type AND j2.media_file_id IS j.media_file_id AND j2.library_id IS j.library_id AND j2.id>j.id))
 + (SELECT count(*) FROM scan_runs b JOIN jobs j ON j.scan_run_id=b.id AND j.type='scan'
  WHERE b.status='failed' AND NOT EXISTS
  (SELECT 1 FROM scan_runs newer WHERE newer.media_root_id=b.media_root_id AND newer.id>b.id)) failed,
 (SELECT value FROM settings WHERE key='queue.paused') json_paused`)
	if err != nil {
		return nil, err
	}
	folders, err := list(s.db, `SELECT r.path,count(v.id) ready
 FROM media_roots r LEFT JOIN media_files f ON f.media_root_id=r.id AND f.status='ready'
 LEFT JOIN videos v ON v.media_file_id=f.id WHERE r.enabled=1 GROUP BY r.id`)
	if err != nil {
		return nil, err
	}
	var eligible, ready int64
	for _, folder := range folders {
		if s.allowedFolder(folder["path"].(string)) {
			eligible++
			ready += folder["ready"].(int64)
		}
	}
	v["eligible"], v["ready"] = eligible, ready
	v["playing"] = s.player.Active()
	return v, nil
}
