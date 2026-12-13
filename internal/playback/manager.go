// Package playback manages short-lived browser playback leases independently
// of the persistent background queue. A lease never contains a client path.
package playback

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"sync"
	"time"
)

type Source struct {
	Path, Version          string
	RootDir, RelativePath  string
	DurationMS             int64
	Width, Height          int // Display dimensions after rotation.
	VideoIndex, AudioIndex int // -1 means absent
	VideoCodec, AudioCodec string
	file                   *os.File
}

type Config struct {
	Acceleration                   string
	MaxConcurrent, SegmentDuration int
	MaxResolution                  int
	CPUFallback                    bool
}

const DefaultSegmentDuration = 6

var resolutionWidths = map[int]int{2160: 3840, 1440: 2560, 1080: 1920, 720: 1280, 480: 854}

func ValidResolution(limit int) bool {
	return limit == 0 || resolutionWidths[limit] != 0
}

type request struct {
	VideoID       int64  `json:"video_id"`
	Version       string `json:"source_version"`
	StartMS       int64  `json:"start_ms"`
	Direct        bool   `json:"direct"`
	CopyVideo     bool   `json:"copy_video"`
	CopyAudio     bool   `json:"copy_audio"`
	MaxResolution *int   `json:"max_resolution"`
}

type info struct {
	ID         string `json:"id"`
	VideoID    int64  `json:"video_id"`
	Mode       string `json:"mode"`
	State      string `json:"state"`
	Backend    string `json:"backend"`
	Decoder    string `json:"decoder"`
	Encoder    string `json:"encoder"`
	AudioCodec string `json:"audio_codec"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	Fallback   string `json:"fallback"`
	Error      string `json:"error"`
	StartedAt  int64  `json:"started_at"`
	PositionMS int64  `json:"position_ms"`
	AnchorMS   int64  `json:"source_anchor_ms"`
	URL        string `json:"url"`
}

type session struct {
	info
	duration int64
	dir      string
	touched  time.Time
	cancel   context.CancelFunc
	done     chan struct{}
	bytes    int64
}

type Manager struct {
	cacheDir string
	limit    int64
	lookup   func(int64) (Source, error)
	config   func() Config
	notify   func()
	stop     chan struct{}
	stopped  chan struct{}

	mu       sync.Mutex
	sessions map[string]*session
	holds    int
	grace    time.Time
	testing  bool
	closed   bool
}

const base = "/api/playback/sessions"

var (
	cacheName = regexp.MustCompile(`^vh-[0-9a-f]{32}$`)
	mediaName = regexp.MustCompile(`^(index\.m3u8|init\.mp4|p[0-9]+\.m4s)$`)
)

func New(cacheDir string, lookup func(int64) (Source, error), config func() Config, notify func()) (*Manager, error) {
	if cacheDir == "" {
		return nil, errors.New("missing HLS cache directory")
	}
	if err := os.MkdirAll(cacheDir, 0700); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.IsDir() && cacheName.MatchString(e.Name()) {
			if err := os.RemoveAll(filepath.Join(cacheDir, e.Name())); err != nil {
				return nil, err
			}
		}
	}
	limit := int64(1 << 30)
	if raw := os.Getenv("VIDHUTCH_HLS_CACHE_BYTES"); raw != "" {
		if limit, err = strconv.ParseInt(raw, 10, 64); err != nil || limit < 1 {
			return nil, errors.New("invalid VIDHUTCH_HLS_CACHE_BYTES")
		}
	}
	if notify == nil {
		notify = func() {}
	}
	m := &Manager{
		cacheDir: cacheDir, limit: limit, lookup: lookup, config: config, notify: notify,
		stop: make(chan struct{}), stopped: make(chan struct{}), sessions: make(map[string]*session),
	}
	go func() {
		defer close(m.stopped)
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-m.stop:
				return
			case now := <-t.C:
				m.expire(now.Add(-60 * time.Second))
			}
		}
	}()
	return m, nil
}

func (m *Manager) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST "+base, m.create)
	mux.HandleFunc("GET "+base, m.list)
	mux.HandleFunc("GET "+base+"/{id}", m.status)
	mux.HandleFunc("POST "+base+"/{id}/heartbeat", m.status)
	mux.HandleFunc("DELETE "+base+"/{id}", func(w http.ResponseWriter, r *http.Request) {
		m.release(r.PathValue("id"), time.Time{})
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET "+base+"/{id}/{name}", m.serve)
	mux.HandleFunc("POST /api/hardware/test", m.hardwareTest)
}

func (m *Manager) Active() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.holds > 0 || m.testing || time.Now().Before(m.grace) {
		return true
	}
	for _, s := range m.sessions {
		if s.State != "failed" {
			return true
		}
	}
	return false
}

// Hold also gives independent HTTP Range requests a short playback grace period.
func (m *Manager) Hold() func() {
	m.mu.Lock()
	m.holds++
	m.mu.Unlock()
	return func() {
		m.mu.Lock()
		m.holds--
		m.grace = time.Now().Add(3 * time.Second)
		m.mu.Unlock()
	}
}

func (m *Manager) Close() {
	m.mu.Lock()
	if !m.closed {
		m.closed = true
		close(m.stop)
	}
	m.mu.Unlock()
	<-m.stopped
	m.expire(time.Time{})
}

// Revalidate releases sessions that no longer have an accessible source
// after a folder is disabled or removed. Never hold mu across a database call.
func (m *Manager) Revalidate() {
	m.mu.Lock()
	current := make(map[string]int64, len(m.sessions))
	for id, s := range m.sessions {
		current[id] = s.VideoID
	}
	m.mu.Unlock()
	for id, video := range current {
		if _, err := m.lookup(video); err != nil {
			m.release(id, time.Time{})
		}
	}
}

func (m *Manager) expire(before time.Time) {
	var ids []string
	m.mu.Lock()
	for id, s := range m.sessions {
		if before.IsZero() || s.touched.Before(before) {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	for _, id := range ids {
		m.release(id, before)
	}
}

func (m *Manager) release(id string, before time.Time) {
	m.mu.Lock()
	s := m.sessions[id]
	if s == nil || (!before.IsZero() && !s.touched.Before(before)) {
		m.mu.Unlock()
		return
	}
	s.cancel()
	m.mu.Unlock()
	// Keep the slot occupied until the old encoder has actually stopped.
	<-s.done
	m.mu.Lock()
	delete(m.sessions, id)
	m.mu.Unlock()
	if s.dir != "" {
		_ = os.RemoveAll(s.dir)
	}
	m.notify()
}

func respond(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func failure(w http.ResponseWriter, status int, code string) {
	respond(w, status, map[string]string{"code": code})
}

func decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil || d.Decode(new(any)) != io.EOF {
		failure(w, 400, "invalid_request")
		return false
	}
	return true
}

func (m *Manager) list(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	result := make([]info, 0, len(m.sessions))
	for _, s := range m.sessions {
		result = append(result, s.info)
	}
	m.mu.Unlock()
	sort.Slice(result, func(i, j int) bool { return result[i].StartedAt > result[j].StartedAt })
	respond(w, 200, result)
}

func (m *Manager) status(w http.ResponseWriter, r *http.Request) {
	var body struct {
		PositionMS int64 `json:"position_ms"`
	}
	if r.Method == http.MethodPost && !decode(w, r, &body) {
		return
	}
	m.mu.Lock()
	s := m.sessions[r.PathValue("id")]
	if s == nil {
		m.mu.Unlock()
		failure(w, 404, "session_expired")
		return
	}
	if r.Method == http.MethodPost {
		if body.PositionMS < 0 || (s.duration > 0 && body.PositionMS >= s.duration) {
			m.mu.Unlock()
			failure(w, 400, "invalid_request")
			return
		}
		s.PositionMS = body.PositionMS
		s.touched = time.Now()
	}
	result := s.info
	m.mu.Unlock()
	respond(w, 200, result)
}

func (m *Manager) serve(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	m.mu.Lock()
	s := m.sessions[r.PathValue("id")]
	if s == nil || s.State != "ready" || s.dir == "" || !mediaName.MatchString(name) {
		m.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	dir := s.dir
	m.mu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	if name == "index.m3u8" {
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	} else {
		w.Header().Set("Content-Type", "video/mp4")
	}
	http.ServeFile(w, r, filepath.Join(dir, name))
}

func mode(src Source, req request) string {
	switch {
	case req.Direct:
		return "direct"
	case !req.CopyVideo:
		return "video"
	case src.AudioIndex >= 0 && !req.CopyAudio:
		return "audio"
	default:
		return "remux"
	}
}

// The probe and FFmpeg both apply display rotation before scaling. Only a
// source outside the selected box needs to override the client's video mode.
func (req *request) applyResolution(src Source) (int, int) {
	w, h := src.Width, src.Height
	if w <= 0 || h <= 0 {
		return w, h
	}
	maxH := *req.MaxResolution
	maxW := resolutionWidths[maxH]
	if h > w {
		maxW, maxH = maxH, maxW
	}
	scale := 1.0
	if maxW > 0 && (w > maxW || h > maxH) {
		req.Direct, req.CopyVideo = false, false
		scale = math.Min(float64(maxW)/float64(w), float64(maxH)/float64(h))
	}
	if req.Direct || req.CopyVideo {
		return w, h
	}
	// H.264 4:2:0 needs even edges. Round to the nearest pair of pixels,
	// clamping odd source dimensions down so encoding never enlarges them.
	even := func(n int) int {
		return max(2, min(n/2, int(math.Round(float64(n)*scale/2)))*2)
	}
	return even(w), even(h)
}

func (m *Manager) canEncode(limit int) bool {
	if m.testing {
		limit--
	}
	for _, s := range m.sessions {
		if s.Mode == "video" && s.State != "failed" {
			limit--
		}
	}
	return limit > 0
}

func (m *Manager) create(w http.ResponseWriter, r *http.Request) {
	cfg := m.config()
	// An omitted limit inherits the global value. Explicit null is invalid.
	limit := cfg.MaxResolution
	req := request{MaxResolution: &limit}
	if !decode(w, r, &req) {
		return
	}
	if req.VideoID < 1 || req.StartMS < 0 || req.MaxResolution == nil || !ValidResolution(*req.MaxResolution) {
		failure(w, 400, "invalid_request")
		return
	}
	src, err := m.lookup(req.VideoID)
	if err != nil && err.Error() == "source_changed" {
		failure(w, 409, "source_changed")
		return
	}
	if err != nil || src.Path == "" {
		failure(w, 404, "source_missing")
		return
	}
	if req.Version != src.Version {
		failure(w, 409, "source_changed")
		return
	}
	width, height := req.applyResolution(src)
	if (req.StartMS > 0 && req.StartMS >= src.DurationMS) || (!req.Direct && src.VideoIndex < 0) {
		failure(w, 400, "invalid_request")
		return
	}
	if cfg.SegmentDuration < 1 {
		cfg.SegmentDuration = DefaultSegmentDuration
	}
	cfg.MaxConcurrent = max(1, cfg.MaxConcurrent)
	var nonce [16]byte
	rand.Read(nonce[:])
	id := hex.EncodeToString(nonce[:])
	now := time.Now()
	out := info{
		ID: id, VideoID: req.VideoID, StartedAt: now.UnixMilli(), PositionMS: req.StartMS,
		Mode: mode(src, req), State: "starting", Backend: "none", Decoder: "copy", Encoder: "copy",
		AudioCodec: src.AudioCodec, Width: width, Height: height, URL: base + "/" + id + "/index.m3u8",
	}
	if out.Mode == "direct" {
		out.State = "ready"
		out.URL = fmt.Sprintf("/api/videos/%d/file?v=%s", req.VideoID, url.QueryEscape(src.Version))
		out.Decoder = src.VideoCodec
	} else if src.AudioIndex >= 0 && !req.CopyAudio {
		out.AudioCodec = "aac"
		if out.Mode == "audio" {
			out.Backend = "cpu"
		}
	}
	m.mu.Lock()
	if m.closed || (out.Mode == "video" && !m.canEncode(cfg.MaxConcurrent)) {
		m.mu.Unlock()
		respond(w, 409, map[string]any{"code": "transcode_busy", "limit": cfg.MaxConcurrent})
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &session{info: out, duration: src.DurationMS, touched: now, cancel: cancel, done: make(chan struct{})}
	if !req.Direct {
		s.dir = filepath.Join(m.cacheDir, "vh-"+id)
	}
	m.sessions[id] = s
	m.mu.Unlock()
	if req.Direct {
		close(s.done)
	} else {
		go m.generate(ctx, s, cfg, src, req)
	}
	m.notify()
	if r.Context().Err() != nil {
		m.release(id, time.Time{})
		return
	}
	respond(w, 201, out)
}
