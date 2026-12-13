package playback

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolutionBounds(t *testing.T) {
	for _, tc := range []struct {
		width, height, limit int
		wantW, wantH         int
	}{
		{7680, 4320, 0, 7680, 4320},
		{7680, 4320, 2160, 3840, 2160},
		{7680, 4320, 1440, 2560, 1440},
		{3840, 2160, 1080, 1920, 1080},
		{1920, 1080, 720, 1280, 720},
		{1920, 1080, 480, 854, 480},
		{1080, 1920, 480, 480, 854},
		{3440, 1440, 1080, 1920, 804},
		{1440, 3440, 1080, 804, 1920},
		{1440, 1440, 1080, 1080, 1080},
		{720, 1280, 720, 720, 1280},
		{640, 480, 720, 640, 480},
		{641, 481, 1080, 640, 480},
	} {
		src := Source{Width: tc.width, Height: tc.height}
		req := request{MaxResolution: &tc.limit}
		w, h := req.applyResolution(src)
		if !ValidResolution(tc.limit) || w != tc.wantW || h != tc.wantH {
			t.Errorf("%dx%d at %d: got %dx%d, want %dx%d", tc.width, tc.height, tc.limit, w, h, tc.wantW, tc.wantH)
		}
	}
}

func TestResolutionSessionModes(t *testing.T) {
	m, mux := apiFixture(t, Source{Path: "unused", Width: 1920, Height: 1080, AudioIndex: 1, AudioCodec: "mp3"})
	m.config = func() Config { return Config{Acceleration: "cpu", MaxResolution: 720} }
	for _, bad := range []string{"null", "-1", "360", "721", "1080.5", `"720"`, "true", "[]"} {
		api(t, mux, "POST", base, `{"video_id":1,"direct":true,"max_resolution":`+bad+"}", 400)
	}
	for _, tc := range []struct {
		body, mode, audio string
		width, height     int
	}{
		{`"direct":true,"copy_audio":true`, "video", "mp3", 1280, 720},
		{`"copy_video":true,"copy_audio":true,"max_resolution":480`, "video", "mp3", 854, 480},
		{`"copy_video":true`, "video", "aac", 1280, 720},
		{`"direct":true,"max_resolution":0`, "direct", "mp3", 1920, 1080},
		{`"direct":true,"max_resolution":2160`, "direct", "mp3", 1920, 1080},
		{`"copy_video":true,"copy_audio":true,"max_resolution":1080`, "remux", "mp3", 1920, 1080},
		{`"copy_video":true,"max_resolution":1440`, "audio", "aac", 1920, 1080},
	} {
		s := sessionInfo(t, api(t, mux, "POST", base, `{"video_id":1,`+tc.body+"}", 201))
		if s.Mode != tc.mode || s.AudioCodec != tc.audio || s.Width != tc.width || s.Height != tc.height {
			t.Errorf("unexpected session for %s: %+v", tc.body, s)
		}
		api(t, mux, "DELETE", base+"/"+s.ID, "", 204)
	}
	// A forced video transcode must respect the same encoder limit.
	m.testing = true
	api(t, mux, "POST", base, `{"video_id":1,"direct":true}`, 409)
}

func TestResolutionFilters(t *testing.T) {
	for _, tc := range []struct{ backend, hardware, software string }{
		{"vaapi", "scale_vaapi=w=480:h=640:format=nv12", "scale=w=480:h=640,format=nv12,hwupload"},
		{"qsv", "vpp_qsv=w=480:h=640:format=nv12", "scale=w=480:h=640,format=nv12,hwupload=extra_hw_frames=32"},
		{"nvenc", "scale_cuda=w=480:h=640:format=nv12", "scale=w=480:h=640,format=nv12"},
	} {
		for i, p := range candidates(Config{Acceleration: tc.backend}, true) {
			want := []string{tc.hardware, tc.software}[i]
			args := ffmpegArgs(p, Source{AudioIndex: 1}, request{CopyAudio: true}, 0, DefaultSegmentDuration, 480, 640)
			got := strings.Join(args, " ")
			if !strings.Contains(got, "-vf "+want+" ") || !strings.Contains(got, "-c:a copy ") {
				t.Error(got)
			}
		}
	}
}

func TestHLSResolution(t *testing.T) {
	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " unavailable")
		}
	}
	dir := t.TempDir()
	landscape, rotated := filepath.Join(dir, "landscape.mp4"), filepath.Join(dir, "rotated.mp4")
	anamorphic := filepath.Join(dir, "anamorphic.mp4")
	run := func(args ...string) {
		t.Helper()
		if log, err := exec.Command("ffmpeg", append([]string{"-v", "error", "-nostdin"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("cannot generate media: %s %v", log, err)
		}
	}
	for path, sar := range map[string]string{landscape: "1/1", anamorphic: "4/3"} {
		run("-f", "lavfi", "-i", "testsrc2=size=960x720:rate=5,setsar="+sar, "-t", "7", "-c:v", "libx264", "-preset", "ultrafast", path)
	}
	// The FFmpeg in Debian bookworm sets the MP4 display matrix via metadata.
	// Newer releases require the dedicated input option.
	help, err := exec.Command("ffmpeg", "-hide_banner", "-h", "full").CombinedOutput()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(help), "-display_rotation") {
		run("-display_rotation:v:0", "90", "-i", landscape, "-c", "copy", rotated)
	} else {
		run("-i", landscape, "-c", "copy", "-metadata:s:v:0", "rotate=90", rotated)
	}
	for _, tc := range []struct {
		path               string
		w, h, wantW, wantH int
		wantSAR            string
	}{
		{landscape, 960, 720, 640, 480, "1:1"},
		{rotated, 720, 960, 480, 640, "1:1"},
		{anamorphic, 960, 720, 640, 480, "4:3"},
	} {
		t.Run(filepath.Base(tc.path), func(t *testing.T) {
			src := Source{Path: tc.path, DurationMS: 7000, Width: tc.w, Height: tc.h, AudioIndex: -1, VideoCodec: "h264"}
			m, mux := apiFixture(t, src)
			m.config = func() Config { return Config{Acceleration: "cpu", MaxResolution: 480} }
			s := sessionInfo(t, api(t, mux, "POST", base, `{"video_id":1,"direct":true,"copy_video":true}`, 201))
			s = waitReady(t, mux, s.ID)
			if s.State != "ready" || s.Mode != "video" || s.Width != tc.wantW || s.Height != tc.wantH {
				t.Fatalf("unexpected session %+v", s)
			}
			manifest := api(t, mux, "GET", s.URL, "", 200).Body.String()
			if !strings.Contains(manifest, "#EXTINF:6.") {
				t.Fatal(manifest)
			}
			initFile := filepath.Join(m.cacheDir, "vh-"+s.ID, "init.mp4")
			data, err := exec.Command("ffprobe", "-v", "error", "-select_streams", "v:0", "-show_entries",
				"stream=width,height,sample_aspect_ratio", "-of", "csv=p=0", initFile).CombinedOutput()
			if err != nil || strings.TrimSpace(string(data)) != fmt.Sprintf("%d,%d,%s", tc.wantW, tc.wantH, tc.wantSAR) {
				t.Fatalf("unexpected HLS stream: %s %v", data, err)
			}
		})
	}
}
