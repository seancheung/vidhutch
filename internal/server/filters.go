package server

import (
	"encoding/json"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func (s *Server) videoCodecs(r *http.Request) (any, error) {
	return list(s.db, "SELECT DISTINCT codec FROM media_streams WHERE type='video' ORDER BY codec COLLATE NOCASE")
}

// Duration and size use the same units as the form. Convert bounds here so
// SQLite compares the indexed columns directly, including for partial units.
func advancedFilters(q url.Values) (string, []any, error) {
	var clause string
	var args []any
	for _, field := range []struct {
		name, column string
		scale        float64
	}{
		{"seconds", "f.duration_ms", 1000},
		{"mb", "f.size_bytes", 1000000},
	} {
		var min float64
		for _, bound := range []struct{ prefix, op string }{{"min_", ">="}, {"max_", "<="}} {
			values, ok := q[bound.prefix+field.name]
			if !ok {
				continue
			}
			raw := values[0]
			n, err := strconv.ParseFloat(raw, 64)
			if len(values) != 1 || err != nil || math.IsNaN(n) || n < min || n > 1e12 || strings.Trim(raw, "0123456789.") != "" {
				return "", nil, invalid
			}
			min = n
			clause += " AND " + field.column + bound.op + "?"
			args = append(args, int64(math.Round(n*field.scale)))
		}
	}
	if values, ok := q["added_days"]; ok {
		days := number(values[0])
		if len(values) != 1 || days == 0 || days > 36500 {
			return "", nil, invalid
		}
		clause += " AND v.created_at>=?"
		args = append(args, time.Now().UnixMilli()-days*86400000)
	}
	if values, ok := q["orientation"]; ok {
		op := map[string]string{"landscape": ">", "portrait": "<", "square": "="}[values[0]]
		if len(values) != 1 || op == "" {
			return "", nil, invalid
		}
		clause += " AND f.width" + op + "f.height"
	}
	if values, ok := q["codec"]; ok {
		codec, err := clean(values[0])
		if len(values) != 1 || err != nil {
			return "", nil, invalid
		}
		clause += " AND EXISTS (SELECT 1 FROM media_streams ms WHERE ms.media_file_id=f.id AND ms.type='video' AND ms.codec=? COLLATE NOCASE)"
		args = append(args, codec)
	}
	for _, flag := range []struct{ key, test string }{
		{"tagged", "EXISTS (SELECT 1 FROM video_tags vt WHERE vt.video_id=v.id)"},
		{"thumbnail", "t.id IS NOT NULL"},
		{"edited", "v.title_edited=1"},
	} {
		if values, ok := q[flag.key]; ok {
			if len(values) != 1 || (values[0] != "0" && values[0] != "1") {
				return "", nil, invalid
			}
			clause += " AND (" + flag.test + ")=" + values[0]
		}
	}
	if mode, ok := q["tag_mode"]; ok && (len(mode) != 1 || (mode[0] != "any" && mode[0] != "all")) {
		return "", nil, invalid
	}
	// One JSON argument per set keeps the statement bounded. Match entire
	// tag names, including spaces, commas, literal % signs and underscores.
	for _, key := range []string{"tag", "exclude_tag"} {
		names := q[key]
		if len(names) == 0 {
			continue
		}
		if len(names) > maxVideoTags {
			return "", nil, invalid
		}
		for _, name := range names {
			if v, err := clean(name); err != nil || v != name {
				return "", nil, invalid
			}
		}
		encoded, err := json.Marshal(names)
		if err != nil {
			return "", nil, err
		}
		args = append(args, string(encoded))
		const match = "EXISTS (SELECT 1 FROM video_tags vt JOIN tags g ON g.id=vt.tag_id WHERE vt.video_id=v.id AND g.name=label.value)"
		switch {
		case key == "exclude_tag":
			clause += " AND NOT EXISTS (SELECT 1 FROM json_each(?) label WHERE " + match + ")"
		case q.Get("tag_mode") == "any":
			clause += " AND EXISTS (SELECT 1 FROM json_each(?) label WHERE " + match + ")"
		default:
			clause += " AND NOT EXISTS (SELECT 1 FROM json_each(?) label WHERE NOT " + match + ")"
		}
	}
	return clause, args, nil
}
