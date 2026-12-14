package server

import (
	"bytes"
	"image"
	"image/png"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestSameOriginWritesAndStaticPaths(t *testing.T) {
	a := newLibrary(t)
	for _, headers := range [][]string{{"Origin", "https://elsewhere.invalid"}, {"Origin", "null"}, {"Sec-Fetch-Site", "cross-site"}, {"Origin", "https://library.test"}} {
		a.request("POST", "scan-runs", object{}, 403, headers...)
	}
	a.request("POST", "scan-runs", object{"root_id": 1}, 200, "Origin", "http://library.test")
	for _, p := range []string{"/assets/missing.js", "/api/not-found", "/videos/invalid", "/unknown"} {
		w := httptest.NewRecorder()
		a.app.ServeHTTP(w, httptest.NewRequest(http.MethodGet, p, nil))
		if w.Code != 404 {
			t.Fatalf("unexpected status for %s: %d", p, w.Code)
		}
	}
}

func TestLibraryWritesBehindHTTPSProxy(t *testing.T) {
	a := newLibrary(t)
	// The browser sees HTTPS, but the proxy connects to VidHutch over HTTP.
	headers := []string{"Origin", "https://library.test", "X-Forwarded-Proto", "https"}
	a.request("POST", "titles/validate", object{"title_rules": []object{}}, 200, headers...)
	a.request("PATCH", "libraries/1", object{"name": "Proxied"}, 200, append(headers, "Sec-Fetch-Site", "same-origin")...)

	// A proxy may also replace Host with the upstream address.
	a.request("PATCH", "libraries/1", object{"name": "Updated"}, 200,
		"Origin", "https://media.example:8443", "Sec-Fetch-Site", "same-origin")
	if got := a.get("libraries/1")["name"]; got != "Updated" {
		t.Fatal(got)
	}
}

func TestProxyOriginChecks(t *testing.T) {
	a := newLibrary(t)
	for _, headers := range [][]string{
		{"Origin", "https://other.test", "X-Forwarded-Host", "other.test"},
		{"Origin", "https://library.test:8443"},
		{"Origin", "http://library.test"},
		{"Origin", "https://library.test", "Sec-Fetch-Site", "cross-site"},
		{"Origin", "https://library.test", "Sec-Fetch-Site", "same-site"},
		{"Origin", "https://other.test", "Sec-Fetch-Site", "none"},
		{"Origin", "null", "Sec-Fetch-Site", "same-origin"},
		{"Origin", "https://library.test/path", "Sec-Fetch-Site", "same-origin"},
	} {
		w := a.request("PATCH", "libraries/1", object{"name": "Rejected"}, 403, append(headers, "X-Forwarded-Proto", "https")...)
		if decodeResponse[object](t, w)["code"] != "cross_origin" {
			t.Fatal(headers, w.Body.String())
		}
	}
	if got := a.get("libraries/1")["name"]; got != "home" {
		t.Fatal(got)
	}
}

func TestOriginFallback(t *testing.T) {
	for _, tc := range []struct {
		target, origin, proto string
		want                  bool
	}{
		{"http://library.test:443", "https://library.test", "https", true},
		{"http://library.test:8443", "https://library.test:8443", "https", true},
		{"http://library.test", "https://library.test", "https, http", false},
		{"http://library.test", "http://library.test:80", "http", true},
		{"https://library.test", "https://library.test", "", true},
		{"https://library.test", "http://library.test", "http", false},
	} {
		r := httptest.NewRequest(http.MethodPost, tc.target, nil)
		r.Header.Set("Origin", tc.origin)
		if tc.proto != "" {
			r.Header.Set("X-Forwarded-Proto", tc.proto)
		}
		if got := sameOrigin(r); got != tc.want {
			t.Errorf("target %s, origin %s, forwarded proto %q: got %v", tc.target, tc.origin, tc.proto, got)
		}
	}
}

func TestReadOnlyRootBoundaries(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "media")
	for _, dirs := range [][]string{{root, root}, {root, filepath.Join(root, "nested")}, {filepath.Join(base, "data")}, {base}, {"relative"}} {
		if _, err := validatePaths(Options{Data: filepath.Join(base, "data"), Cache: filepath.Join(base, "cache"), Mounts: dirs}); err == nil {
			t.Fatalf("accepted overlapping or invalid paths %v", dirs)
		}
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("path validation must never create a media root")
	}
}

func TestLibraryThumbnailSettings(t *testing.T) {
	a := seededLibrary(t)
	load := func() object { return a.get("libraries/1")["thumbnail_settings"].(object) }
	defaults := load()
	if defaults["max_edge"] != float64(1080) || defaults["rows"] != float64(3) || defaults["cols"] != float64(3) ||
		defaults["start_offset"] != float64(0) || defaults["end_offset"] != float64(0) ||
		defaults["filter_black_frames"] != true || defaults["deduplicate_similar"] != false ||
		defaults["format"] != "jpeg" || defaults["jpeg_quality"] != float64(80) {
		t.Fatalf("unexpected defaults %v", defaults)
	}
	reject := func(draft object) {
		t.Helper()
		a.request("PATCH", "libraries/1", object{"thumbnail_settings": draft, "name": "Lost"}, 400)
		a.request("POST", "videos/1/thumbnail", object{"settings": draft}, 400)
	}
	for key := range defaults {
		draft := maps.Clone(defaults)
		delete(draft, key)
		reject(draft)
	}
	for key, invalid := range map[string][]any{
		"rows": {0, 5, 1.25}, "cols": {0, 5, 1.25}, "format": {"gif", "jpg", nil},
		"jpeg_quality": {0, 101, 50.5}, "max_edge": {0, -1, 15, 8193, 99.125, "500", nil},
		"start_offset": {-0.001, 1.0001, "2", nil}, "end_offset": {0.0001, -1}, "other": {1},
		"filter_black_frames": {nil, 1, "false"}, "deduplicate_similar": {nil, 0, "true"},
	} {
		for _, x := range invalid {
			draft := maps.Clone(defaults)
			draft[key] = x
			reject(draft)
		}
	}
	if !maps.Equal(load(), defaults) || a.get("libraries/1")["name"] != "home" {
		t.Fatal("invalid edits partially applied")
	}
	settings := maps.Clone(defaults)
	settings["rows"], settings["cols"] = float64(4), float64(4)
	settings["start_offset"], settings["end_offset"], settings["max_edge"] = 1.025, 12.5, float64(999)
	settings["format"], settings["jpeg_quality"] = "webp", float64(75)
	settings["filter_black_frames"], settings["deduplicate_similar"] = false, true
	a.call("PATCH", "libraries/1", object{"thumbnail_settings": settings})
	if !maps.Equal(load(), settings) || !maps.Equal(a.cards()[1]["thumbnail_settings"].(object), defaults) ||
		a.get("jobs")["total"] != float64(0) {
		t.Fatal(a.cards())
	}
	// A one-off override must not change the switches for the next bulk job.
	override := maps.Clone(defaults)
	override["deduplicate_similar"] = true
	a.call("POST", "videos/1/thumbnail", object{"settings": override})
	a.call("POST", "libraries/1/thumbnails", object{})
	if !maps.Equal(load(), settings) {
		t.Fatal("one-off settings changed library defaults")
	}
	for file, want := range map[int]string{1: "true", 6: "false"} {
		var filter, deduplicate string
		err := a.app.db.QueryRow(`SELECT json_type(payload,'$.filter_black_frames'),json_type(payload,'$.deduplicate_similar')
			FROM jobs WHERE type='thumbnail' AND status='queued' AND media_file_id=?`, file).Scan(&filter, &deduplicate)
		if err != nil || filter != want || deduplicate != "true" {
			t.Fatalf("file %d flags: %s, %s, %v", file, filter, deduplicate, err)
		}
	}
}

func TestDisabledThumbnailGeneration(t *testing.T) {
	a := seededLibrary(t)
	library := a.call("PATCH", "libraries/1", object{"thumbnail_mode": "disabled"})
	a.call("PATCH", "libraries/2", object{"thumbnail_mode": "auto"})
	for path, body := range map[string]object{
		"libraries/1/thumbnails": {},
		"videos/1/thumbnail":     {"settings": library["thumbnail_settings"]},
	} {
		res := a.request("POST", path, body, 400)
		if code := decodeResponse[object](t, res)["code"]; code != "thumbnail_generation_disabled" {
			t.Fatal(path, code)
		}
	}
	if got := a.get("jobs")["total"]; got != float64(0) {
		t.Fatal("disabled generation queued work", got)
	}
	// Global generation includes both manual and automatic libraries.
	result := a.call("POST", "thumbnails/generate", object{})
	if len(result["ids"].([]any)) != 4 || a.get("videos/1")["thumbnail_status"] != nil ||
		a.get("videos/6")["thumbnail_status"] != nil {
		t.Fatal("global generation did not skip the disabled library", result)
	}
	a.call("POST", "videos/1/thumbnail", object{"position_ms": 123})
	a.call("POST", "videos/6/markers", object{"position_ms": 500, "generate_thumbnail": true})
	if a.get("videos/1")["thumbnail_status"] != "queued" || a.get("jobs?type=marker_thumbnail&status=queued")["total"] != float64(1) {
		t.Fatal("frame captures or marker thumbnails were blocked")
	}
}

func TestUserThumbnailSurvivesInvalidInputAndBulkGeneration(t *testing.T) {
	a := seededLibrary(t)
	upload := func(data []byte, want int) {
		t.Helper()
		r := httptest.NewRequest("PUT", "http://library.test/api/videos/1/thumbnail", bytes.NewReader(data))
		r.Header.Set("Content-Type", "image/png")
		w := httptest.NewRecorder()
		a.app.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 32, 16))); err != nil {
		t.Fatal(err)
	}
	a.call("PATCH", "libraries/1", object{"thumbnail_mode": "disabled"})
	upload(buf.Bytes(), 200)
	upload([]byte("not an image"), 400)
	upload(buf.Bytes()[:buf.Len()-8], 400)
	settings := a.get("libraries/1")["thumbnail_settings"].(object)
	settings["jpeg_quality"] = 90
	a.call("PATCH", "libraries/1", object{"thumbnail_settings": settings, "thumbnail_mode": "manual"})
	for _, data := range []object{{}, {"position_ms": -1}, {"position_ms": 183252},
		{"settings": settings, "position_ms": 0}} {
		a.request("POST", "videos/1/thumbnail", data, 400)
	}
	a.request("POST", "thumbnails/generate", object{"library_id": 1}, 400)
	a.request("DELETE", "thumbnails", nil, 404)
	a.request("DELETE", "libraries/0/thumbnails", nil, 400)
	a.request("DELETE", "libraries/1/thumbnails", object{"video_id": 1}, 400)
	a.call("POST", "libraries/1/thumbnails", object{})
	if jobs := a.get("jobs"); jobs["total"] != float64(1) || a.get("videos/1")["thumbnail_status"] != nil {
		t.Fatal(jobs)
	}
	a.call("PATCH", "libraries/1", object{"thumbnail_mode": "disabled"})
	if !bytes.Equal(a.request("GET", "videos/1/thumbnail", nil, 200).Body.Bytes(), buf.Bytes()) {
		t.Fatal("uploaded image was modified")
	}
	a.call("DELETE", "libraries/1/thumbnails", object{})
	a.request("GET", "videos/1/thumbnail", nil, 404)
}
