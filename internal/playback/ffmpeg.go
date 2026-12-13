package playback

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"vidhutch/internal/media"
)

// Hardware decoding and encoding are separate attempts. Keep hardware encoding
// usable for inputs which the selected GPU cannot decode.
type pipeline struct {
	Backend string `json:"backend"`
	Encoder string `json:"encoder"`
	Decoder string `json:"-"`
}

var encoders = map[string]string{
	"vaapi": "h264_vaapi", "qsv": "h264_qsv", "nvenc": "h264_nvenc", "cpu": "libx264",
}

// HardwareBackends lists the runtime's supported encoders in automatic
// selection order. The hardware test checks which can use the host's GPU.
func HardwareBackends() []string {
	switch os.Getenv("VIDHUTCH_IMAGE_VARIANT") {
	case "debian":
		return []string{"qsv", "vaapi", "nvenc"}
	case "alpine":
		return []string{"qsv", "vaapi"}
	default:
		return []string{"vaapi", "qsv", "nvenc"}
	}
}

func candidates(cfg Config, video bool) []pipeline {
	if !video {
		return []pipeline{{"none", "copy", "copy"}}
	}
	var out []pipeline
	for _, b := range HardwareBackends() {
		if cfg.Acceleration != "" && cfg.Acceleration != "auto" && cfg.Acceleration != b {
			continue
		}
		decoder := b
		if b == "nvenc" {
			decoder = "cuda"
		}
		out = append(out, pipeline{b, encoders[b], decoder}, pipeline{b, encoders[b], "cpu"})
	}
	if cfg.CPUFallback || cfg.Acceleration == "cpu" {
		out = append(out, pipeline{"cpu", "libx264", "cpu"})
	}
	return out
}

func (p pipeline) devices() []string {
	var opts []string
	switch p.Backend {
	case "vaapi", "qsv":
		name := "va"
		opts = append(opts, "-init_hw_device", "vaapi=va:/dev/dri/renderD128")
		if p.Backend == "qsv" {
			name = "qs"
			opts = append(opts, "-init_hw_device", "qsv=qs@va")
		}
		opts = append(opts, "-filter_hw_device", name)
		if p.Decoder != "cpu" {
			opts = append(opts, "-hwaccel_device", name)
		}
	}
	if p.Decoder != "cpu" && p.Decoder != "copy" {
		opts = append(opts, "-hwaccel", p.Decoder, "-hwaccel_output_format", p.Decoder)
	}
	return opts
}

func (p pipeline) encode(width, height int) []string {
	opts := []string{"-c:v", p.Encoder}
	if p.Encoder == "copy" {
		return opts
	}
	size, hardware := "w=trunc(iw/2)*2:h=trunc(ih/2)*2", "format=nv12"
	if width > 0 && height > 0 {
		size = fmt.Sprintf("w=%d:h=%d", width, height)
		hardware = size + ":" + hardware
	}
	var filter string
	switch p.Decoder {
	case "vaapi":
		filter = "scale_vaapi=" + hardware
	case "qsv":
		filter = "vpp_qsv=" + hardware
	case "cuda":
		filter = "scale_cuda=" + hardware
	case "cpu":
		filter = "scale=" + size + ",format="
		switch p.Backend {
		case "vaapi":
			filter += "nv12,hwupload"
		case "qsv":
			filter += "nv12,hwupload=extra_hw_frames=32"
		case "nvenc":
			filter += "nv12"
		case "cpu":
			filter += "yuv420p"
			opts = append(opts, "-preset", "veryfast", "-tune", "zerolatency", "-crf", "21")
		}
	}
	return append(opts, "-vf", filter)
}

func seconds(ms int64) string {
	return fmt.Sprintf("%d.%03d", ms/1000, ms%1000)
}

func (src Source) command(ctx context.Context, tool string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, tool, args...)
	if src.file != nil {
		cmd.ExtraFiles = []*os.File{src.file}
	}
	return cmd
}

// An input seek with video stream copy starts at a preceding keyframe. Probe
// the same seek and subtract the container start before reporting the anchor.
func copyAnchor(ctx context.Context, src Source, seek int64) (int64, error) {
	if seek == 0 {
		return 0, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	var origin float64
	for attempt := 0; attempt < 2; attempt++ {
		interval := strconv.FormatFloat(float64(seek)/1000+origin, 'f', 6, 64) + "%+#64"
		data, err := src.command(ctx, "ffprobe", "-v", "error", "-protocol_whitelist", "file", "-format_whitelist", media.Demuxers,
			"-read_intervals", interval, "-select_streams", strconv.Itoa(src.VideoIndex),
			"-show_entries", "packet=pts_time,flags:format=start_time", "-of", "json", src.Path).Output()
		if err != nil {
			return 0, err
		}
		var probe struct {
			Format struct {
				Start string `json:"start_time"`
			}
			Packets []struct {
				PTS   string `json:"pts_time"`
				Flags string
			}
		}
		if err := json.Unmarshal(data, &probe); err != nil {
			return 0, err
		}
		if v, _ := strconv.ParseFloat(probe.Format.Start, 64); attempt == 0 && v != 0 {
			origin = v
			continue
		}
		for _, packet := range probe.Packets {
			if pts, err := strconv.ParseFloat(packet.PTS, 64); err == nil && strings.Contains(packet.Flags, "K") {
				return max(0, int64(math.Round((pts-origin)*1000))), nil
			}
		}
	}
	return 0, errors.New("keyframe not found")
}

func ffmpegArgs(p pipeline, src Source, req request, seek int64, segment, width, height int) []string {
	a := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-y"}
	a = append(a, p.devices()...)
	a = append(a, inputRate(src.DurationMS)...)
	if seek > 0 {
		a = append(a, "-ss", seconds(seek))
		if req.CopyVideo {
			a = append(a, "-noaccurate_seek")
		}
	}
	a = append(a, "-protocol_whitelist", "file", "-format_whitelist", media.Demuxers, "-i", src.Path, "-map", fmt.Sprintf("0:%d", src.VideoIndex))
	if src.AudioIndex >= 0 {
		a = append(a, "-map", fmt.Sprintf("0:%d", src.AudioIndex))
		if req.CopyAudio {
			a = append(a, "-c:a", "copy")
		} else {
			a = append(a, "-c:a", "aac", "-ac", "2", "-b:a", "160k")
		}
	} else {
		a = append(a, "-an")
	}
	a = append(a, p.encode(width, height)...)
	if !req.CopyVideo {
		// QSV can emit non-IDR I-frames that the HLS muxer cannot split on.
		if p.Encoder == "h264_qsv" {
			a = append(a, "-forced_idr", "1")
		}
		a = append(a, "-force_key_frames", fmt.Sprintf("expr:gte(t,n_forced*%d)", segment))
	} else if src.VideoCodec == "hevc" {
		a = append(a, "-tag:v", "hvc1")
	}
	return append(a, "-sn", "-dn", "-map_metadata", "-1", "-avoid_negative_ts", "make_zero",
		"-f", "hls", "-hls_segment_type", "fmp4", "-hls_fmp4_init_filename", "init.mp4",
		"-hls_time", strconv.Itoa(segment), "-hls_list_size", strconv.Itoa(max(12, 120/segment)),
		"-hls_flags", "delete_segments+temp_file", "-hls_delete_threshold", "3",
		"-hls_segment_filename", "p%d.m4s", "index.m3u8")
}

func (m *Manager) hardwareTest(w http.ResponseWriter, r *http.Request) {
	cfg := m.config()
	m.mu.Lock()
	if m.testing || !m.canEncode(max(1, cfg.MaxConcurrent)) {
		m.mu.Unlock()
		failure(w, 409, "transcode_busy")
		return
	}
	m.testing = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.testing = false
		m.mu.Unlock()
		m.notify()
	}()
	type result struct {
		pipeline
		Available bool   `json:"available"`
		Error     string `json:"error"`
	}
	var tests []result
	for _, b := range append(HardwareBackends(), "cpu") {
		p := pipeline{b, encoders[b], "cpu"}
		args := append([]string{"-v", "error", "-xerror", "-nostdin"}, p.devices()...)
		args = append(args, "-f", "lavfi", "-i", "testsrc2=size=1280x720:rate=25", "-frames:v", "50")
		args = append(args, p.encode(1280, 720)...)
		args = append(args, "-progress", "pipe:1", "-f", "null", "-")
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		cmd := exec.CommandContext(ctx, "ffmpeg", args...)
		output, err := cmd.Output()
		timedOut := ctx.Err() == context.DeadlineExceeded
		cancel()
		if r.Context().Err() != nil {
			return
		}
		test := result{pipeline: p, Available: err == nil && strings.Contains(string(output), "frame=50")}
		if !test.Available {
			test.Error = diagnostic(err, b, timedOut)
		}
		tests = append(tests, test)
	}
	respond(w, 200, tests)
}

// Only structured codes cross the wire. Raw FFmpeg output may contain
// absolute paths or machine-specific configuration.
func diagnostic(err error, backend string, timeout bool) string {
	var exit *exec.ExitError
	var text string
	if errors.As(err, &exit) {
		text = strings.ToLower(string(exit.Stderr))
	}
	switch {
	case timeout:
		return "test_timeout"
	case errors.Is(err, exec.ErrNotFound):
		return "ffmpeg_missing"
	case strings.Contains(text, "permission denied"):
		return "device_denied"
	case strings.Contains(text, "unknown encoder"):
		return "encoder_unavailable"
	case strings.Contains(text, "cannot load") || strings.Contains(text, "driver"):
		return "driver_unavailable"
	case strings.Contains(text, "no va display") || strings.Contains(text, "device creation failed") || strings.Contains(text, "no capable devices"):
		return "device_unavailable"
	case backend == "cpu":
		return "transcode_failed"
	default:
		return "hardware_failed"
	}
}
