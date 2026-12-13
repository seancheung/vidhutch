package playback

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// The playlist slides, so accumulate each segment's duration exactly once.
type edge struct {
	next int
	sec  float64
}

func (e *edge) observe(manifest []byte) {
	var duration float64
	for line := range strings.Lines(string(manifest)) {
		line = strings.TrimSpace(line)
		if raw, ok := strings.CutPrefix(line, "#EXTINF:"); ok {
			v, _, _ := strings.Cut(raw, ",")
			duration, _ = strconv.ParseFloat(v, 64)
		} else if strings.HasPrefix(line, "p") && strings.HasSuffix(line, ".m4s") {
			n, err := strconv.Atoi(strings.TrimSuffix(line[1:], ".m4s"))
			if err == nil && n >= e.next {
				e.next = n + 1
				e.sec += duration
			}
		}
	}
}

func (m *Manager) generate(ctx context.Context, s *session, cfg Config, src Source, req request) {
	defer close(s.done)
	fail := func(code string) {
		_ = os.RemoveAll(s.dir)
		m.mu.Lock()
		s.Error, s.State = code, "failed"
		s.bytes = 0
		m.mu.Unlock()
		m.notify()
	}
	if runtime.GOOS == "linux" && src.RootDir != "" {
		// Pin the checked file across the keyframe probe and all encoder
		// attempts so a later rename cannot change the input mid-session.
		f, err := os.OpenInRoot(src.RootDir, filepath.FromSlash(src.RelativePath))
		if err != nil {
			fail("source_missing")
			return
		}
		defer f.Close()
		src.file, src.Path = f, "/proc/self/fd/3"
	}
	seek := max(0, req.StartMS-1000)
	anchor := seek
	if req.CopyVideo {
		t, err := copyAnchor(ctx, src, seek)
		if err != nil || t > req.StartMS {
			fail("transcode_failed")
			return
		}
		anchor = t
	}
	for i, p := range candidates(cfg, !req.CopyVideo) {
		if ctx.Err() != nil {
			return
		}
		if i > 0 {
			_ = os.RemoveAll(s.dir)
		}
		if err := os.Mkdir(s.dir, 0700); err != nil {
			fail("cache_full")
			return
		}
		m.mu.Lock()
		s.AnchorMS = anchor
		if p.Encoder != "copy" {
			s.Decoder, s.Encoder, s.Backend = p.Decoder, p.Encoder, p.Backend
			if i > 0 {
				s.Fallback = "hardware_failed"
				if p.Backend != "cpu" && p.Decoder == "cpu" {
					s.Fallback = "decode_fallback"
				}
			}
		}
		m.mu.Unlock()
		args := ffmpegArgs(p, src, req, seek, cfg.SegmentDuration, s.Width, s.Height)
		code, published := m.run(ctx, s, src, args)
		if ctx.Err() != nil || code == "" {
			return
		}
		// Once a client may have read a fragment, never replace its timeline.
		if published || code != "transcode_failed" {
			fail(code)
			return
		}
	}
	if cfg.Acceleration != "cpu" && !cfg.CPUFallback && !req.CopyVideo {
		fail("hardware_failed")
	} else {
		fail("transcode_failed")
	}
}

func (m *Manager) overLimit(s *session) bool {
	var size int64
	files, err := os.ReadDir(s.dir)
	if err != nil {
		return true
	}
	for _, file := range files {
		if stat, err := file.Info(); err == nil {
			size += stat.Size()
		}
	}
	m.mu.Lock()
	s.bytes = size
	total := int64(0)
	for _, entry := range m.sessions {
		total += entry.bytes
	}
	m.mu.Unlock()
	if total <= m.limit {
		return false
	}
	m.expireOthers(s)
	m.mu.Lock()
	defer m.mu.Unlock()
	total = 0
	for _, entry := range m.sessions {
		total += entry.bytes
	}
	return total > m.limit
}

// Do not wait for another encoder from an encoder goroutine. The reaper owns
// final disposal, and simultaneous cache exhaustion cannot deadlock teardown.
func (m *Manager) expireOthers(current *session) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.sessions {
		if s != current && time.Since(s.touched) > 60*time.Second {
			s.cancel()
			s.bytes = 0
			s.Error, s.State = "session_expired", "failed"
		}
	}
}

func (m *Manager) run(ctx context.Context, s *session, src Source, args []string) (string, bool) {
	child, stop := context.WithCancel(ctx)
	defer stop()
	cmd := src.command(child, "ffmpeg", args...)
	cmd.Dir = s.dir
	if err := cmd.Start(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return "ffmpeg_missing", false
		}
		return "transcode_failed", false
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t := time.NewTicker(150 * time.Millisecond)
	defer t.Stop()
	started := time.Now()
	var e edge
	var paused, ready bool
	for {
		var finished bool
		var err error
		select {
		case <-ctx.Done():
			<-done
			return "", ready
		case err = <-done:
			finished = true
		case <-t.C:
		}
		if m.overLimit(s) {
			if !finished {
				stop()
				<-done
			}
			return "cache_full", ready
		}
		manifest, _ := os.ReadFile(filepath.Join(s.dir, "index.m3u8"))
		e.observe(manifest)
		if finished && (err != nil || e.next == 0 || !bytes.Contains(manifest, []byte("#EXT-X-ENDLIST"))) {
			return "transcode_failed", ready
		}
		m.mu.Lock()
		lead := e.sec + float64(s.AnchorMS-s.PositionMS)/1000
		publish := !ready && e.next > 0 && (finished || lead > .1)
		if publish {
			s.State = "ready"
			ready = true
		}
		m.mu.Unlock()
		if publish {
			m.notify()
		}
		if finished {
			return "", ready
		}
		if !ready && time.Since(started) > 45*time.Second {
			stop()
			<-done
			return "transcode_failed", false
		}
		if (!paused && lead > 32) || (paused && lead < 20) {
			paused = !paused
			pauseEncoder(cmd.Process, paused)
		}
	}
}
