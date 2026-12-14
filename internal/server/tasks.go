package server

import (
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"strconv"

	"vidhutch/internal/playback"
)

func (s *Server) scan(r *http.Request) (any, error) {
	// Decode tokens so duplicate keys, null selectors and malformed input
	// can never widen an intended folder scan to the entire catalog.
	dec := json.NewDecoder(r.Body)
	if token, err := dec.Token(); err != nil || token != json.Delim('{') || r.URL.RawQuery != "" {
		return nil, invalid
	}
	var library, root int64
	if dec.More() {
		key, err := dec.Token()
		var n int64
		if err != nil || dec.Decode(&n) != nil || n <= 0 {
			return nil, invalid
		}
		switch key {
		case "root_id":
			root = n
		case "library_id":
			library = n
		default:
			return nil, invalid
		}
	}
	if token, err := dec.Token(); err != nil || token != json.Delim('}') {
		return nil, invalid
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, invalid
	}
	ids, err := s.queue.ScanScope(library, root)
	return object{"ids": ids}, err
}

func (s *Server) confirm(r *http.Request) (any, error) {
	var in struct{ Accept *bool }
	if body(r, &in) != nil || in.Accept == nil {
		return nil, invalid
	}
	return nil, s.queue.Confirm(id(r), *in.Accept)
}

func (s *Server) scans(r *http.Request) (any, error) {
	return s.page(r, `b.id,b.media_root_id,b.include_subfolders bool_include_subfolders,b.status,b.total_files,
  b.new_files,b.modified_files,b.missing_files,b.failed_files,b.started_at,b.finished_at,
  r.name root_name,r.path mount_path,j.id job_id,j.error_message,json_extract(j.payload,'$.error_detail') error_detail,
  (SELECT count(*) FROM jobs WHERE scan_run_id=b.id AND type!='scan' AND status IN ('queued','running')) pending,
  (SELECT count(*) FROM jobs WHERE scan_run_id=b.id AND type!='scan' AND status='failed') errors`,
		" FROM scan_runs b JOIN media_roots r ON b.media_root_id=r.id JOIN jobs j ON j.scan_run_id=b.id AND j.type='scan'", "b.status='awaiting_confirmation' DESC,b.id DESC")
}
func (s *Server) jobs(r *http.Request) (any, error) {
	q := r.URL.Query()
	const status = "CASE WHEN j.type='scan' AND b.status='awaiting_confirmation' THEN b.status ELSE j.status END"
	from := ` FROM jobs j LEFT JOIN media_files f ON f.id=j.media_file_id LEFT JOIN scan_runs b ON b.id=j.scan_run_id
  LEFT JOIN media_roots r ON r.id=coalesce(f.media_root_id,b.media_root_id)
  LEFT JOIN media_libraries l ON l.id=j.library_id WHERE 1`
	var args []any
	if val := q.Get("status"); val != "" {
		from += " AND " + status + "=?"
		args = append(args, val)
	}
	for _, k := range []string{"type", "scan_run_id", "library_id", "id"} {
		if val := q.Get(k); val != "" {
			from += " AND j." + k + "=?"
			args = append(args, val)
		}
	}
	return s.page(r, `j.id,j.type,`+status+` status,j.scan_run_id,j.progress,j.attempts,j.error_message,
 json_extract(j.payload,'$.error_detail') error_detail,j.started_at,j.finished_at,
 coalesce(l.name,r.name||coalesce('/'||f.relative_path,'')) target, r.path mount_path,
 j.library_id,j.processed_files,coalesce(b.total_files,j.total_files) total_files,j.updated_files`, from, "j.status='running' DESC,j.id DESC", args...)
}

func (s *Server) jobAction(r *http.Request) (any, error) {
	switch r.PathValue("action") {
	case "cancel":
		return nil, s.queue.Cancel(id(r))
	case "retry":
		next, err := s.queue.Retry(id(r))
		return object{"id": next}, err
	}
	return nil, invalid
}
func (s *Server) reprobe(r *http.Request) (any, error) {
	next, err := s.queue.Reprobe(id(r))
	return object{"id": next}, err
}

func (s *Server) cancelQueuedJobs(r *http.Request) (any, error) {
	if !noParameters(r) {
		return nil, invalid
	}
	return nil, s.queue.CancelQueued()
}

// A scan job can be completed while the folder still awaits a decision.
// Use the same predicate for the task center button and the delete operation.
const clearableJob = `status IN ('completed','failed','cancelled')
	AND NOT (type='scan' AND EXISTS (
		SELECT 1 FROM scan_runs WHERE id=jobs.scan_run_id AND status='awaiting_confirmation'
	))`

func (s *Server) clearJobs(r *http.Request) (any, error) {
	if !noParameters(r) {
		return nil, invalid
	}
	return nil, s.write(func(tx *sql.Tx) error {
		if _, err := tx.Exec("DELETE FROM jobs WHERE " + clearableJob); err != nil {
			return err
		}
		// Active probes and the last-seen file index can still refer to a
		// finished run. Its task history is gone even when the ID is in use.
		_, err := tx.Exec(`DELETE FROM scan_runs AS b WHERE status IN ('completed','failed','cancelled')
			AND NOT EXISTS (SELECT 1 FROM jobs WHERE scan_run_id=b.id)
			AND NOT EXISTS (SELECT 1 FROM media_files WHERE media_root_id=b.media_root_id AND last_seen_scan_id=b.id)`)
		return err
	})
}

func validAcceleration(value string, backends []string) bool {
	if value == `"auto"` || value == `"cpu"` {
		return true
	}
	for _, backend := range backends {
		if value == strconv.Quote(backend) {
			return true
		}
	}
	return false
}

func (s *Server) preferences() (map[string]json.RawMessage, error) {
	rows, err := list(s.db, "SELECT key,value FROM settings")
	if err != nil {
		return nil, err
	}
	m := map[string]json.RawMessage{}
	for _, row := range rows {
		m[row["key"].(string)] = json.RawMessage(row["value"].(string))
	}
	backends := playback.HardwareBackends()
	// Preserve the saved preference when another image uses the same data directory.
	if !validAcceleration(string(m["transcode.acceleration"]), backends) {
		m["transcode.acceleration"] = json.RawMessage(`"auto"`)
	}
	m["transcode.hardware_backends"], err = json.Marshal(backends)
	return m, err
}
func (s *Server) config() playback.Config {
	m, _ := s.preferences()
	c := playback.Config{MaxConcurrent: 1, SegmentDuration: playback.DefaultSegmentDuration, Acceleration: "auto", CPUFallback: true}
	json.Unmarshal(m["transcode.acceleration"], &c.Acceleration)
	json.Unmarshal(m["transcode.cpu_fallback"], &c.CPUFallback)
	json.Unmarshal(m["transcode.max_concurrent"], &c.MaxConcurrent)
	json.Unmarshal(m["transcode.max_resolution"], &c.MaxResolution)
	json.Unmarshal(m["hls.segment_duration"], &c.SegmentDuration)
	return c
}
func (s *Server) settings(r *http.Request) (any, error) { return s.preferences() }
func (s *Server) updateSettings(r *http.Request) (any, error) {
	var in map[string]json.RawMessage
	if body(r, &in) != nil || len(in) == 0 {
		return nil, invalid
	}
	err := s.write(func(tx *sql.Tx) error {
		for k, v := range in {
			val := string(v)
			switch k {
			case "transcode.max_resolution":
				n, err := strconv.Atoi(val)
				if err != nil || !playback.ValidResolution(n) {
					return invalid
				}
				val = strconv.Itoa(n)
			case "queue.concurrency", "transcode.max_concurrent", "hls.segment_duration":
				max := map[string]int{"queue.concurrency": 8, "transcode.max_concurrent": 8, "hls.segment_duration": 12}[k]
				n, err := strconv.Atoi(val)
				if err != nil || n < 1 || n > max {
					return invalid
				}
			case "queue.paused", "transcode.cpu_fallback", "player.show_timeline_markers", "player.default_muted", "player.generate_marker_thumbnails":
				if val != "true" && val != "false" {
					return invalid
				}
			case "transcode.acceleration":
				if !validAcceleration(val, playback.HardwareBackends()) {
					return invalid
				}
			default:
				return invalid
			}
			if _, err := tx.Exec("UPDATE settings SET value=? WHERE key=?", val, k); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.preferences()
}
