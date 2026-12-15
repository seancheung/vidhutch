// Package server exposes the single-user library to a trusted LAN.
package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"vidhutch/internal/imagefile"
	"vidhutch/internal/playback"
	"vidhutch/internal/queue"
	"vidhutch/internal/store"
	"vidhutch/web"
)

type Options struct {
	Data, Cache string
	Mounts      []string
}

type Server struct {
	db            *sql.DB
	mux           *http.ServeMux
	player        *playback.Manager
	queue         *queue.Queue
	mounts        []string
	covers        string
	thumbs        string
	markerThumbs  string
	cancel        context.CancelFunc
	changes       changeLog
	duplicateRead sync.Mutex
}

func New(opt Options) (*Server, error) {
	mounts, err := validatePaths(opt)
	if err != nil {
		return nil, err
	}
	s := &Server{
		mounts:       mounts,
		mux:          http.NewServeMux(),
		thumbs:       filepath.Join(opt.Data, "thumbnails"),
		markerThumbs: filepath.Join(opt.Data, "markers"),
		covers:       filepath.Join(opt.Data, "covers"),
	}
	if err = os.MkdirAll(s.covers, 0750); err != nil {
		return nil, err
	}
	s.db, err = store.Open(filepath.Join(opt.Data, "vidhutch.db"))
	if err != nil {
		return nil, err
	}
	if err = imagefile.Clean(s.db, s.covers, "SELECT cover_path FROM media_libraries WHERE cover_path IS NOT NULL"); err != nil {
		s.db.Close()
		return nil, err
	}
	s.player, err = playback.New(filepath.Join(opt.Cache, "hls"), s.source, s.config, func() { s.changes.notify("playback") })
	if err != nil {
		s.db.Close()
		return nil, err
	}
	s.queue = queue.New(s.db, s.thumbs, s.markerThumbs, s.player.Active, func() { s.changes.notify("queue") })
	s.queue.SetAllowedFolder(s.allowedFolder)
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	if err = s.queue.Start(ctx); err != nil {
		cancel()
		s.player.Close()
		s.db.Close()
		return nil, err
	}
	s.routes()
	return s, nil
}

func (s *Server) Close() {
	s.cancel()
	s.queue.Wait()
	s.player.Close()
	s.db.Close()
}

func (s *Server) routes() {
	s.player.Register(s.mux)
	s.mux.HandleFunc("GET /api/events", s.events)
	s.mux.HandleFunc("POST /api/duplicates/{id}/verify", s.verifyDuplicate)
	s.mux.HandleFunc("GET /api/videos/{id}/file", s.file)
	s.mux.HandleFunc("GET /api/videos/{id}/thumbnail", s.thumbnail)
	s.mux.HandleFunc("GET /api/videos/{id}/markers/{marker}/thumbnail", s.markerThumbnail)
	s.mux.HandleFunc("GET /api/libraries/{id}/cover", s.cover)
	for pattern, h := range map[string]handler{
		"GET /api/health":                          func(r *http.Request) (any, error) { return object{"ok": true}, nil },
		"GET /api/videos":                          s.videos,
		"POST /api/videos/bulk-edit":               s.bulkEdit,
		"GET /api/video-codecs":                    s.videoCodecs,
		"GET /api/duplicates":                      s.duplicates,
		"GET /api/collections":                     s.collections,
		"POST /api/collections":                    s.writeCollection,
		"PATCH /api/collections/{id}":              s.writeCollection,
		"DELETE /api/collections/{id}":             s.writeCollection,
		"GET /api/markers":                         s.browseMarkers,
		"GET /api/tags/{id}/merge":                 s.previewTagMerge,
		"POST /api/tags/{id}/merge":                s.mergeTag,
		"GET /api/libraries/{id}/relink":           s.previewRelink,
		"POST /api/libraries/{id}/relink":          s.bulkRelink,
		"GET /api/videos/{id}":                     s.detail,
		"PATCH /api/videos/{id}":                   s.edit,
		"DELETE /api/videos/{id}":                  s.deleteMissing,
		"GET /api/videos/{id}/titles/preview":      s.videoTitles,
		"POST /api/videos/{id}/titles/extract":     s.videoTitles,
		"GET /api/videos/{id}/tags/preview":        s.videoTags,
		"POST /api/videos/{id}/tags/extract":       s.videoTags,
		"GET /api/tags":                            s.tags,
		"GET /api/tags/manage":                     s.manageTags,
		"PATCH /api/tags/{id}":                     s.editTag,
		"DELETE /api/tags/{id}":                    s.editTag,
		"POST /api/videos/{id}/markers":            s.marker,
		"PATCH /api/videos/{id}/markers/{marker}":  s.marker,
		"DELETE /api/videos/{id}/markers/{marker}": s.marker,
		"GET /api/videos/{id}/external-start":      s.external,
		"GET /api/videos/{id}/relink-candidates":   s.relinkCandidates,
		"POST /api/videos/{id}/relink":             s.relink,
		"POST /api/videos/{id}/bind":               s.bind,
		"GET /api/roots/{id}/browse":               s.browse,
		"GET /api/roots/{id}/candidate":            s.candidate,
		"GET /api/roots":                           s.roots,
		"GET /api/mounts":                          s.mountList,
		"GET /api/mounts/{id}/browse":              s.mountBrowse,
		"GET /api/libraries":                       s.libraries,
		"POST /api/libraries":                      s.saveLibrary,
		"GET /api/libraries/{id}":                  s.library,
		"PATCH /api/libraries/{id}":                s.saveLibrary,
		"DELETE /api/libraries/{id}":               s.deleteLibrary,
		"GET /api/libraries/{id}/missing":          s.previewMissing,
		"DELETE /api/libraries/{id}/missing":       s.clearMissing,
		"POST /api/titles/validate":                s.validateTitleRules,
		"POST /api/libraries/{id}/titles/extract":  s.libraryTitles,
		"POST /api/libraries/{id}/tags/extract":    s.libraryTags,
		"POST /api/roots/{id}/move":                s.moveFolder,
		"POST /api/roots/preview":                  s.preview,
		"GET /api/scan-runs":                       s.scans,
		"POST /api/scan-runs":                      s.scan,
		"POST /api/scan-runs/{id}/confirm":         s.confirm,
		"GET /api/jobs":                            s.jobs,
		"POST /api/jobs/cancel-queued":             s.cancelQueuedJobs,
		"DELETE /api/jobs":                         s.clearJobs,
		"GET /api/summary":                         s.summary,
		"POST /api/jobs/{id}/{action}":             s.jobAction,
		"POST /api/videos/{id}/reprobe":            s.reprobe,
		"POST /api/thumbnails/generate":            s.generateMissing,
		"POST /api/libraries/{id}/thumbnails":      s.generateMissing,
		"DELETE /api/libraries/{id}/thumbnails":    s.clearThumbnails,
		"POST /api/videos/{id}/thumbnail":          s.generateThumbnail,
		"PUT /api/videos/{id}/thumbnail":           s.uploadThumbnail,
		"GET /api/settings":                        s.settings,
		"GET /api/statistics":                      s.statistics,
		"PATCH /api/settings":                      s.updateSettings,
	} {
		s.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			for _, k := range []string{"id", "marker"} {
				if r.PathValue(k) != "" && number(r.PathValue(k)) == 0 {
					failure(w, invalid)
					return
				}
			}
			val, err := h(r)
			if err != nil {
				failure(w, err)
				return
			}
			if r.Method != "GET" && r.Method != "HEAD" && r.URL.Path != "/api/roots/preview" && r.URL.Path != "/api/titles/validate" {
				if r.URL.Path == "/api/settings" {
					s.changes.notify("settings")
				} else {
					s.changes.notify("catalog")
				}
			}
			respond(w, http.StatusOK, val)
		})
	}
	s.mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { failure(w, sql.ErrNoRows) })
	static, _ := fs.Sub(web.Assets, "dist")
	assets := http.FileServerFS(static)
	s.mux.HandleFunc("GET /assets/{name}", func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.PathValue("name"), "/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			assets.ServeHTTP(w, r)
			return
		}
		http.NotFound(w, r)
	})
	page := func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("id") != "" && number(r.PathValue("id")) == 0 {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFileFS(w, r, static, "index.html")
	}
	for _, p := range []string{"/{$}", "/libraries", "/tags", "/markers", "/duplicates", "/videos/{id}", "/tasks", "/settings"} {
		s.mux.HandleFunc("GET "+p, page)
	}
}

func sameOrigin(r *http.Request) bool {
	if len(r.Header.Values("Sec-Fetch-Site")) > 1 || len(r.Header.Values("Origin")) > 1 {
		return false
	}
	site := r.Header.Get("Sec-Fetch-Site")
	if site != "" && site != "same-origin" && site != "none" {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || origin != u.Scheme+"://"+u.Host {
		return false
	}
	// The browser compares the public URLs before a reverse proxy terminates
	// TLS or rewrites Host. Only an explicit same-origin result is conclusive.
	if site == "same-origin" {
		return true
	}

	// Without Fetch Metadata, require the original Host and a single scheme.
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	} else if proto := r.Header.Values("X-Forwarded-Proto"); len(proto) > 0 {
		if len(proto) != 1 {
			return false
		}
		scheme = strings.ToLower(strings.TrimSpace(proto[0]))
	}
	if u.Scheme != scheme {
		return false
	}
	defaultPort := ":80"
	if scheme == "https" {
		defaultPort = ":443"
	}
	return strings.EqualFold(strings.TrimSuffix(u.Host, defaultPort), strings.TrimSuffix(r.Host, defaultPort))
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Header().Set("X-Frame-Options", "DENY")
	if strings.HasPrefix(r.URL.Path, "/api/") {
		w.Header().Set("Cache-Control", "no-store")
	}
	if r.Method != "GET" && r.Method != "HEAD" {
		if !sameOrigin(r) {
			respond(w, 403, object{"code": "cross_origin"})
			return
		}
		limit := int64(1 << 20)
		if strings.HasPrefix(r.URL.Path, "/api/libraries") {
			limit = 7 << 20
		} else if r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/thumbnail") {
			limit = 10 << 20
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
	}
	s.mux.ServeHTTP(w, r)
}

type handler func(*http.Request) (any, error)
type object = map[string]any
type fault string

func (f fault) Error() string { return string(f) }

const invalid fault = "invalid_request"
const conflict fault = "conflict"

func respond(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func failure(w http.ResponseWriter, err error) {
	code := queue.Code(err)
	var f fault
	if errors.As(err, &f) {
		code = string(f)
	}
	if errors.Is(err, sql.ErrNoRows) {
		code = "not_found"
	}
	status := 400
	switch code {
	case "not_found", "invalid_marker", "file_missing":
		status = 404
	case "conflict", "source_changed", "root_unavailable", "file_unavailable":
		status = 409
	case "internal", "":
		log.Printf("request: %v", err)
		status = 500
		code = "internal"
	}
	respond(w, status, object{"code": code})
}
func body(r *http.Request, v any) error {
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		return invalid
	}
	return nil
}

// Scope for these actions is entirely in the URL path. Reject stray filters
// rather than silently applying a request more broadly than intended.
func noParameters(r *http.Request) bool {
	var empty *struct{}
	return r.URL.RawQuery == "" && (r.ContentLength == 0 || body(r, &empty) == nil && empty != nil)
}

func number(raw string) int64 {
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 1 || strconv.FormatInt(n, 10) != raw {
		return 0
	}
	return n
}
func id(r *http.Request) int64 { return number(r.PathValue("id")) }

// Keep only the last revision per resource. Each browser has its own
// cursor, so a fast reader cannot consume another reader's notifications.
type changeLog struct {
	mu       sync.Mutex
	revision uint64
	latest   map[string]uint64
}

type changeEvent struct {
	Revision  uint64   `json:"revision"`
	Resources []string `json:"resources,omitempty"`
}

func (log *changeLog) notify(resource string) {
	log.mu.Lock()
	defer log.mu.Unlock()
	if log.latest == nil {
		log.latest = make(map[string]uint64)
	}
	log.revision++
	log.latest[resource] = log.revision
}

func (log *changeLog) since(last uint64) changeEvent {
	log.mu.Lock()
	defer log.mu.Unlock()
	event := changeEvent{Revision: log.revision}
	for resource, revision := range log.latest {
		if revision > last {
			event.Resources = append(event.Resources, resource)
		}
	}
	return event
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	rc := http.NewResponseController(w)
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	var last uint64
	for n := 0; ; n++ {
		event := s.changes.since(last)
		if n == 0 || event.Revision != last {
			if n == 0 {
				// Initial connections and reconnects require a full refresh.
				event.Resources = nil
			}
			data, _ := json.Marshal(event)
			fmt.Fprintf(w, "id: %d\ndata: %s\n\n", event.Revision, data)
			last = event.Revision
		} else if n%30 == 0 {
			fmt.Fprint(w, ": keepalive\n\n")
		}
		if rc.Flush() != nil {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
		}
	}
}
