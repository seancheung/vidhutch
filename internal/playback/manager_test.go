package playback

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func api(t *testing.T, mux http.Handler, method, route, body string, status int) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, route, strings.NewReader(body))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s %s returned %d, want %d: %s", method, route, w.Code, status, w.Body)
	}
	return w
}

func sessionInfo(t *testing.T, w *httptest.ResponseRecorder) info {
	t.Helper()
	var result info
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func apiFixture(t *testing.T, src Source) (*Manager, *http.ServeMux) {
	t.Helper()
	m, err := New(t.TempDir(), func(id int64) (Source, error) {
		if id != 1 {
			return Source{}, errors.New("no video")
		}
		return src, nil
	}, func() Config {
		return Config{Acceleration: "cpu", MaxConcurrent: 1, SegmentDuration: 1}
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	mux := http.NewServeMux()
	m.Register(mux)
	return m, mux
}

func TestDirect(t *testing.T) {
	m, mux := apiFixture(t, Source{Path: "unused", Version: "v", DurationMS: 4200})
	api(t, mux, "POST", base, `{"video_id":1,"source_version":"old"}`, 409)
	api(t, mux, "POST", base, `{"video_id":1,"source_version":"v","start_ms":4200}`, 400)
	api(t, mux, "POST", base, `{"video_id":1,"source_version":"v","path":"file.mp4"}`, 400)
	api(t, mux, "POST", base, `{"video_id":2}`, 404)
	s := sessionInfo(t, api(t, mux, "POST", base, `{"video_id":1,"source_version":"v","direct":true}`, 201))
	if s.State != "ready" || s.Mode != "direct" || s.URL != "/api/videos/1/file?v=v" || !m.Active() {
		t.Fatalf("unexpected direct lease %+v", s)
	}
	url := base + "/" + s.ID
	api(t, mux, "GET", url+"/index.m3u8", "", 404)
	api(t, mux, "POST", url+"/heartbeat", `{"position_ms":4200}`, 400)
	s = sessionInfo(t, api(t, mux, "POST", url+"/heartbeat", `{"position_ms":1250}`, 200))
	if s.PositionMS != 1250 {
		t.Fatal("lost playback progress")
	}
	m.expire(time.Now().Add(time.Second))
	api(t, mux, "GET", url, "", 404)
	api(t, mux, "DELETE", url, "", 204)
	if m.Active() {
		t.Fatal("expired session blocks thumbnails")
	}
}

func TestHardwareProbe(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("FFmpeg unavailable")
	}
	m, mux := apiFixture(t, Source{})
	var tests []struct {
		Backend   string
		Encoder   string
		Available bool
		Error     string
	}
	w := api(t, mux, "POST", "/api/hardware/test", "{}", 200)
	want := append(HardwareBackends(), "cpu")
	if err := json.Unmarshal(w.Body.Bytes(), &tests); err != nil || len(tests) != len(want) {
		t.Fatalf("unexpected hardware response %s: %v", w.Body, err)
	}
	for i, test := range tests {
		if test.Backend != want[i] || encoders[test.Backend] != test.Encoder || test.Available != (test.Error == "") || test.Backend == "cpu" && !test.Available {
			t.Fatalf("invalid hardware result %+v", test)
		}
	}
	if m.Active() {
		t.Fatal("test did not release playback capacity")
	}
}

func TestAutomaticPipelines(t *testing.T) {
	for _, tc := range []struct {
		variant string
		want    []string
	}{
		{"debian", []string{"qsv/qsv", "qsv/cpu", "vaapi/vaapi", "vaapi/cpu", "nvenc/cuda", "nvenc/cpu"}},
		{"alpine", []string{"qsv/qsv", "qsv/cpu", "vaapi/vaapi", "vaapi/cpu"}},
		{"", []string{"vaapi/vaapi", "vaapi/cpu", "qsv/qsv", "qsv/cpu", "nvenc/cuda", "nvenc/cpu"}},
	} {
		t.Setenv("VIDHUTCH_IMAGE_VARIANT", tc.variant)
		for _, fallback := range []bool{false, true} {
			cfg := Config{Acceleration: "auto", CPUFallback: fallback}
			var got []string
			for _, p := range candidates(cfg, true) {
				got = append(got, p.Backend+"/"+p.Decoder)
			}
			want := tc.want
			if fallback {
				want = append(want, "cpu/cpu")
			}
			if !slices.Equal(got, want) {
				t.Errorf("variant %q, fallback %v: got %v, want %v", tc.variant, fallback, got, want)
			}
		}
	}
}

func TestHLSForcedIDR(t *testing.T) {
	t.Setenv("VIDHUTCH_IMAGE_VARIANT", "debian")
	cfg := Config{Acceleration: "auto", CPUFallback: true}
	for _, video := range []bool{true, false} {
		for _, p := range candidates(cfg, video) {
			args := ffmpegArgs(p, Source{AudioIndex: -1}, request{CopyVideo: !video}, 0, 4, 640, 360)
			got := strings.Join(args, " ")
			if p.Backend == "qsv" {
				if !strings.Contains(got, "-forced_idr 1 ") || !strings.Contains(got, "-force_key_frames expr:gte(t,n_forced*4) ") {
					t.Errorf("missing QSV segment boundary options: %s", got)
				}
			} else if slices.Contains(args, "-forced_idr") {
				t.Errorf("unexpected QSV option: %s", got)
			}
		}
	}
}

func TestModesAndFallback(t *testing.T) {
	t.Setenv("VIDHUTCH_IMAGE_VARIANT", "debian")
	if mode(Source{AudioIndex: -1}, request{CopyVideo: true}) != "remux" {
		t.Fatal("silent video triggered audio conversion")
	}
	for _, b := range []string{"vaapi", "qsv", "nvenc"} {
		p := candidates(Config{Acceleration: b, CPUFallback: true}, true)
		if len(p) != 3 || p[0].Backend != b || p[1].Decoder != "cpu" || p[2].Backend != "cpu" {
			t.Fatal(p)
		}
		if len(candidates(Config{Acceleration: b}, true)) != 2 {
			t.Fatal("software encoding should be disabled")
		}
	}
	var e edge
	e.observe([]byte("#EXTINF:4.2,\np0.m4s\n#EXTINF:3.1,\np1.m4s\n"))
	e.observe([]byte("#EXTINF:3.1,\np1.m4s\n#EXTINF:3.0,\np2.m4s\n"))
	if e.sec != 10.3 || e.next != 3 {
		t.Fatal(e)
	}
}

func waitReady(t *testing.T, mux *http.ServeMux, id string) info {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		s := sessionInfo(t, api(t, mux, "GET", base+"/"+id, "", 200))
		if s.State != "starting" {
			return s
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("HLS startup timeout")
	return info{}
}

func TestHLS(t *testing.T) {
	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " unavailable")
		}
	}
	src := Source{Path: filepath.Join(t.TempDir(), "test #1%.mp4"), Version: "v", DurationMS: 6000, VideoIndex: 0, AudioIndex: 1, VideoCodec: "h264", AudioCodec: "aac"}
	src.RootDir, src.RelativePath = filepath.Dir(src.Path), filepath.Base(src.Path)
	if log, err := exec.Command("ffmpeg", "-v", "error", "-nostdin", "-f", "lavfi", "-i", "testsrc2=size=160x96:rate=12", "-f", "lavfi", "-i", "sine", "-t", "6", "-g", "24", "-sc_threshold", "0", "-c:v", "libx264", "-c:a", "aac", src.Path).CombinedOutput(); err != nil {
		t.Fatalf("cannot generate media: %s %v", log, err)
	}
	m, mux := apiFixture(t, src)
	for _, tc := range []struct {
		mode                 string
		copyVideo, copyAudio bool
		anchor               int64
	}{
		{"remux", true, true, 2000}, {"audio", true, false, 2000}, {"video", false, true, 3250},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			body := fmt.Sprintf(`{"video_id":1,"source_version":"v","start_ms":4250,"copy_video":%t,"copy_audio":%t}`, tc.copyVideo, tc.copyAudio)
			s := sessionInfo(t, api(t, mux, "POST", base, body, 201))
			defer api(t, mux, "DELETE", base+"/"+s.ID, "", 204)
			s = waitReady(t, mux, s.ID)
			if s.Mode != tc.mode || s.State != "ready" || (s.AnchorMS-tc.anchor) > 100 || (tc.anchor-s.AnchorMS) > 100 {
				t.Fatalf("unexpected HLS result %+v", s)
			}
			manifest := api(t, mux, "GET", s.URL, "", 200).Body.String()
			if !strings.Contains(manifest, "init.mp4") || !strings.Contains(manifest, "p0.m4s") {
				t.Fatal(manifest)
			}
			for _, name := range []string{"p0.m4s", "init.mp4"} {
				if api(t, mux, "GET", base+"/"+s.ID+"/"+name, "", 200).Body.Len() == 0 {
					t.Fatal("empty fragment")
				}
			}
			api(t, mux, "GET", base+"/"+s.ID+"/other", "", 404)
			if tc.mode == "video" {
				api(t, mux, "POST", base, body, 409)
				direct := sessionInfo(t, api(t, mux, "POST", base, `{"video_id":1,"direct":true,"source_version":"v"}`, 201))
				api(t, mux, "DELETE", base+"/"+direct.ID, "", 204)
			}
		})
	}
	if entries, err := os.ReadDir(m.cacheDir); err != nil || len(entries) != 0 || m.Active() {
		t.Fatal("cache or lease leak", entries, err)
	}
	m.limit = 1
	s := sessionInfo(t, api(t, mux, "POST", base, `{"video_id":1,"source_version":"v"}`, 201))
	if s = waitReady(t, mux, s.ID); s.Error != "cache_full" {
		t.Fatal(s)
	}
}
