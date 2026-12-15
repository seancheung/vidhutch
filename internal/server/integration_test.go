package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

type libraryAPI struct {
	*testing.T
	app   *Server
	paths []string
}

func newLibrary(t *testing.T) *libraryAPI {
	t.Helper()
	base := t.TempDir()
	var roots []string
	for _, dir := range []string{"home", "home-archive", "other", "empty"} {
		path := filepath.Join(base, dir)
		if err := os.Mkdir(path, 0755); err != nil {
			t.Fatal(err)
		}
		roots = append(roots, path)
	}
	app, err := New(Options{Data: filepath.Join(base, "data"), Cache: filepath.Join(base, "cache"), Mounts: roots})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	a := &libraryAPI{T: t, app: app, paths: roots}
	for i, path := range roots {
		a.call("POST", "libraries", object{"name": filepath.Base(path), "folders": []object{{"mount_id": i + 1, "relative_path": "", "name": filepath.Base(path)}}})
	}
	return a
}

func (a *libraryAPI) request(method, path string, payload any, status int, headers ...string) *httptest.ResponseRecorder {
	a.Helper()
	var body bytes.Buffer
	if payload != nil {
		if err := json.NewEncoder(&body).Encode(payload); err != nil {
			a.Fatal(err)
		}
	}
	r := httptest.NewRequest(method, "http://library.test/api/"+path, &body)
	r.Header.Set("Content-Type", "application/json")
	for i := 0; i < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	a.app.ServeHTTP(w, r)
	if w.Code != status {
		a.Fatalf("%s %s returned %d, expected %d: %s", method, path, w.Code, status, w.Body.String())
	}
	return w
}

func decodeResponse[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var response T
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	return response
}

func (a *libraryAPI) call(method, path string, payload any) object {
	a.Helper()
	return decodeResponse[object](a.T, a.request(method, path, payload, 200))
}

func (a *libraryAPI) get(path string) object {
	a.Helper()
	return a.call("GET", path, nil)
}

func (a *libraryAPI) roots() []object {
	a.Helper()
	return decodeResponse[[]object](a.T, a.request("GET", "roots", nil, 200))
}

func (a *libraryAPI) checkVideos(query string, total int, want ...int) {
	a.Helper()
	page := a.get("videos?" + query)
	var got []int
	for _, raw := range page["items"].([]any) {
		got = append(got, int(raw.(object)["id"].(float64)))
	}
	if page["total"] != float64(total) || !slices.Equal(got, want) {
		a.Fatalf("%q returned %v of %v, expected %v of %d", query, got, page["total"], want, total)
	}
}

func (a *libraryAPI) execSQL(query string, args ...any) {
	a.Helper()
	if _, err := a.app.db.Exec(query, args...); err != nil {
		a.Fatal(err)
	}
}

// Use real files with deterministic sizes to exercise Range delivery. Seed
// just the metadata so browsing tests work even without installed encoders.
func seededLibrary(t *testing.T) *libraryAPI {
	t.Helper()
	a := newLibrary(t)
	a.call("PATCH", "settings", object{"queue.paused": true})
	for i, entry := range []struct {
		root                  int
		relative, title       string
		size, duration, width int
		favorite              bool
	}{
		{1, "events/same.mp4", "Zulu", 12, 183251, 1920, true},
		{2, "events/same.mp4", "Alpha", 96, 600000, 640, true},
		{2, "other.mp4", "Gamma", 48, 300000, 1280, false},
		{3, "also.mp4", "Echo", 72, 220000, 1920, true},
		{3, "untouched.mp4", "Nimbus", 24, 0, 0, true},
		{1, "events/different.mkv", "Bravo", 60, 240000, 960, true},
	} {
		id := i + 1
		path := filepath.Join(a.paths[entry.root-1], filepath.FromSlash(entry.relative))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, bytes.Repeat([]byte("abc123"), entry.size/6), 0644); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		a.execSQL(`INSERT INTO media_files(id,media_root_id,relative_path,filename,size_bytes,modified_at,duration_ms,
            width,height,status) VALUES(?,?,?,?,?,?,nullif(?,0),nullif(?,0),nullif(?,0),'ready')`,
			id, entry.root, entry.relative, filepath.Base(path), entry.size, info.ModTime().UnixMilli(),
			entry.duration, entry.width, entry.width*9/16)
		a.execSQL(`INSERT INTO videos(id,media_file_id,title,is_favorite,created_at,updated_at) VALUES(?,?,?,?,1,1)`,
			id, id, entry.title, entry.favorite)
		if id <= 4 {
			a.call("POST", fmt.Sprintf("videos/%d/markers", id), object{"name": "Spotlight", "position_ms": 123})
		}
	}
	a.call("POST", "videos/1/markers", object{"name": "Spotlight again", "position_ms": 42})
	return a
}

func TestMediaRootFilteringCountsAndBookmarks(t *testing.T) {
	a := seededLibrary(t)
	a.call("PATCH", "libraries/1", object{"folders": []object{{"id": 1, "name": "Same name"}}})
	a.call("PATCH", "libraries/2", object{"folders": []object{{"id": 2, "name": "Same name"}}})
	roots := a.roots()
	if len(roots) != 4 || roots[0]["mount_path"] == roots[1]["mount_path"] {
		t.Fatal(roots)
	}
	for i, count := range []int{2, 2, 2, 0} {
		if roots[i]["video_count"] != float64(count) {
			t.Fatalf("wrong root count: %v", roots[i])
		}
		if page := a.get(fmt.Sprintf("videos?root=%d", i+1)); page["total"] != roots[i]["video_count"] {
			t.Fatal(page)
		}
	}
	a.checkVideos("", 6, 2, 6, 4, 3, 5, 1)
	a.checkVideos("root=1", 2, 6, 1)
	a.checkVideos("root=2", 2, 2, 3)
	a.checkVideos("root=4", 0)
	a.checkVideos("root=2&root=1&root=2", 4, 2, 6, 3, 1)
	a.checkVideos("root=1&root=2&q=same.mp4", 2, 2, 1)
	a.checkVideos("root=999999", 0)
	a.checkVideos("root=999999&root=1", 2, 6, 1)
	const bookmark = "root=1&root=2&favorite=1&q=spOTlight&sort=duration&order=desc&limit=1"
	a.checkVideos(bookmark, 2, 2)
	a.checkVideos(bookmark+"&offset=1", 2, 1)
	a.checkVideos(bookmark+"&offset=2", 2)
	a.get("videos/1")
	a.checkVideos(bookmark+"&view=list", 2, 2)
	a.checkVideos(bookmark+"&view=grid", 2, 2)
	for _, bad := range []string{"", "0", "-1", "1.2", "test", "%20", "1%202", "999999999999999999999", "%zz"} {
		a.request("GET", "videos?root=1&root="+bad, nil, 400)
	}
	if a.get("scan-runs")["total"] != float64(0) {
		t.Fatal("browsing submitted a scan")
	}
}

func TestVideoTimeSorting(t *testing.T) {
	a := seededLibrary(t)
	for i, stamp := range []struct {
		created         any
		modified, added int
	}{
		{30, 65, 110},
		{nil, 30, 140},
		{20, 80, 120},
		{30, 50, 130},
		{nil, 70, 100},
		{10, 42, 130},
	} {
		a.execSQL("UPDATE media_files SET created_at=?,modified_at=? WHERE id=?", stamp.created, stamp.modified, i+1)
		a.execSQL("UPDATE videos SET created_at=?,updated_at=150 WHERE id=?", stamp.added, i+1)
	}
	a.call("PATCH", "videos/5", object{"title": "Edited after indexing"})
	a.checkVideos("sort=created&order=asc", 6, 6, 3, 1, 4, 2, 5)
	a.checkVideos("sort=created&order=desc", 6, 1, 4, 3, 6, 2, 5)
	a.checkVideos("sort=modified&order=asc", 6, 2, 6, 4, 1, 5, 3)
	a.checkVideos("sort=modified&order=desc", 6, 3, 5, 1, 4, 6, 2)
	a.checkVideos("sort=added&order=asc", 6, 5, 1, 3, 4, 6, 2)
	a.checkVideos("sort=added&order=desc", 6, 2, 4, 6, 3, 1, 5)

	// Equal timestamps straddle page boundaries. Unknown creation times stay last.
	a.checkVideos("sort=created&limit=3", 6, 6, 3, 1)
	a.checkVideos("sort=created&limit=3&offset=3", 6, 4, 2, 5)
	a.checkVideos("sort=added&order=desc&limit=2&favorite=1", 5, 2, 4)
	a.checkVideos("sort=added&order=desc&limit=2&favorite=1&offset=2", 5, 6, 1)
}

func TestSearchSortAndAtomicEdits(t *testing.T) {
	a := seededLibrary(t)
	a.checkVideos("sort=name&order=asc", 6, 2, 6, 4, 3, 5, 1)
	a.checkVideos("sort=name&order=desc", 6, 1, 5, 3, 4, 6, 2)
	a.checkVideos("sort=size&order=asc", 6, 1, 5, 3, 6, 4, 2)
	a.checkVideos("sort=size&order=desc", 6, 2, 4, 6, 3, 5, 1)
	a.checkVideos("sort=duration&order=asc", 6, 1, 4, 6, 3, 2, 5)
	a.checkVideos("sort=duration&order=desc", 6, 2, 3, 6, 4, 1, 5)
	a.checkVideos("sort=resolution&order=asc", 6, 2, 6, 3, 1, 4, 5)
	a.checkVideos("sort=resolution&order=desc", 6, 1, 4, 3, 6, 2, 5)
	a.request("GET", "videos?sort=random", nil, 400)
	a.request("GET", "videos?order=random", nil, 400)
	before := a.get("videos/1")
	saved := a.call("PATCH", "videos/1", object{"title": "The trip", "tags": []string{"Weekend", "weekend", "A%_B"}, "revision": before["updated_at"], "version": before["source_version"]})
	if saved["title"] != "The trip" || len(saved["tags"].([]any)) != 2 {
		t.Fatal(saved)
	}
	for _, query := range []string{"the TRI", "WEEKEND", "%_", "spotlight again", "home/events/same"} {
		a.checkVideos("q="+url.QueryEscape(query), 1, 1)
	}
	a.checkVideos("q=same.mp4", 2, 2, 1)
	a.checkVideos("q=other.mp4&favorite=1", 0)
	a.request("PATCH", "videos/1", object{"title": "Lost", "revision": before["updated_at"]}, 409)
	a.request("PATCH", "videos/1", object{"title": "Lost", "version": "old"}, 409)
	a.request("PATCH", "videos/1", object{"title": "Lost", "tags": []string{"valid", "  "}}, 400)
	a.request("PATCH", "videos/1", object{"title": "Lost", "unknown": true}, 400)
	a.request("PATCH", "videos/1", object{"title": "Lost"}, 403, "Origin", "https://another.test")
	a.request("PATCH", "videos/1", object{"title": "Lost"}, 403, "Sec-Fetch-Site", "cross-site")
	after := a.get("videos/1")
	if after["updated_at"] != saved["updated_at"] || after["title"] != "The trip" || len(after["tags"].([]any)) != 2 {
		t.Fatal(after)
	}
	// Per-video settings are only valid on an explicit generation request.
	a.request("PATCH", "videos/1", object{"grid": object{"rows": 1, "cols": 1}}, 400)
	a.request("PATCH", "settings", object{"thumbnail.format": "jpeg"}, 400)
	a.request("POST", "thumbnails/rebuild", object{"scope": "all"}, 404)
}

func TestLocalPlaybackPrefix(t *testing.T) {
	a := seededLibrary(t)
	const raw = "file:///d:/My Videos/旅行%23%25/"
	const prefix = "file:///D:/My%20Videos/%E6%97%85%E8%A1%8C%23%25"
	if got := a.call("POST", "roots/preview", object{"prefix": raw})["url"]; got != prefix+"/clips/A%20%231%25.mkv" {
		t.Fatal(got)
	}
	update := func(value string) object {
		return object{"folders": []object{{"id": 1, "external_playback_prefix": value}}}
	}
	a.call("PATCH", "libraries/1", update(raw))
	for _, bad := range []string{"file://", "file://nas/videos", "file:///D:/../other", "file:///D:/%2f", "file:///D:relative", "file://user@localhost/D:/"} {
		a.request("POST", "roots/preview", object{"prefix": bad}, 400)
		a.request("PATCH", "libraries/1", update(bad), 400)
	}
	if got := a.roots()[0]["external_playback_prefix"]; got != prefix {
		t.Fatal(got)
	}
	for _, query := range []string{"start_ms=123", "marker_id=1"} {
		got := a.get("videos/1/external-start?" + query)
		if got["external_playback_prefix"] != prefix || got["relative_path"] != "events/same.mp4" || got["start_ms"] != float64(123) {
			t.Fatal(got)
		}
	}
	a.call("PATCH", "libraries/1", update("file:///D:/"))
	if got := a.get("videos/1/external-start?start_ms=0"); got["external_playback_prefix"] != "file:///D:/" {
		t.Fatal(got)
	}
}

func TestTranscodingSettings(t *testing.T) {
	a := seededLibrary(t)
	const key = "transcode.max_resolution"
	if defaults := a.get("settings"); defaults[key] != float64(0) || defaults["hls.segment_duration"] != float64(6) {
		t.Fatal(defaults)
	}
	for _, value := range []int{2160, 1440, 1080, 720, 480, 0} {
		saved := a.call("PATCH", "settings", object{key: value})
		cfg := a.app.config()
		if saved[key] != float64(value) || cfg.MaxResolution != value || cfg.SegmentDuration != 6 {
			t.Fatalf("unexpected playback settings for %d: %+v", value, cfg)
		}
	}
	for _, invalid := range []any{nil, -1, 360, 720.5, 1920, 4320, "720", true} {
		a.request("PATCH", "settings", object{key: invalid}, 400)
	}
	if cfg := a.app.config(); cfg.MaxResolution != 0 {
		t.Fatal(cfg)
	}
	if src, err := a.app.source(1); err != nil || src.Width != 1920 || src.Height != 1080 {
		t.Fatalf("unexpected source dimensions %dx%d: %v", src.Width, src.Height, err)
	}
}

func TestTranscodingBackendsByImage(t *testing.T) {
	const acceleration = "transcode.acceleration"
	const hardware = "transcode.hardware_backends"
	const variant = "VIDHUTCH_IMAGE_VARIANT"
	t.Setenv(variant, "debian")
	a := newLibrary(t)
	saved := a.call("PATCH", "settings", object{acceleration: "nvenc"})
	if !reflect.DeepEqual(saved[hardware], []any{"qsv", "vaapi", "nvenc"}) || a.app.config().Acceleration != "nvenc" {
		t.Fatal(saved)
	}

	t.Setenv(variant, "alpine")
	for _, settings := range []object{a.get("settings"), a.call("PATCH", "settings", object{"hls.segment_duration": 8})} {
		if !reflect.DeepEqual(settings[hardware], []any{"qsv", "vaapi"}) || settings[acceleration] != "auto" || a.app.config().Acceleration != "auto" {
			t.Fatal(settings)
		}
	}
	a.request("PATCH", "settings", object{hardware: []string{"qsv"}}, 400)
	for _, invalid := range []any{"nvenc", "unknown", nil} {
		a.request("PATCH", "settings", object{acceleration: invalid}, 400)
	}
	t.Setenv(variant, "debian")
	if got := a.get("settings")[acceleration]; got != "nvenc" {
		t.Fatalf("saved encoder changed to %v", got)
	}
	t.Setenv(variant, "alpine")
	for _, mode := range []string{"qsv", "vaapi", "cpu", "auto"} {
		if got := a.call("PATCH", "settings", object{acceleration: mode}); got[acceleration] != mode || a.app.config().Acceleration != mode {
			t.Fatal(got)
		}
	}
}

func TestPlayerSettings(t *testing.T) {
	a := seededLibrary(t)
	markers := a.get("videos/1")["markers"].([]any)
	if len(markers) == 0 {
		t.Fatal("expected markers in test video")
	}
	for key, initial := range map[string]bool{
		"player.show_timeline_markers":      true,
		"player.default_muted":              false,
		"player.generate_marker_thumbnails": false,
	} {
		if got := a.get("settings")[key]; got != initial {
			t.Fatalf("default %s = %v, want %v", key, got, initial)
		}
		for _, enabled := range []bool{!initial, initial} {
			if got := a.call("PATCH", "settings", object{key: enabled})[key]; got != enabled {
				t.Fatalf("updated %s = %v, want %v", key, got, enabled)
			}
			for _, invalid := range []any{nil, "true", 1} {
				a.request("PATCH", "settings", object{key: invalid}, 400)
			}
			if got := a.get("settings")[key]; got != enabled {
				t.Fatalf("saved %s = %v, want %v", key, got, enabled)
			}
			if got := a.get("videos/1")["markers"]; !reflect.DeepEqual(got, markers) {
				t.Fatalf("changing %s affected video markers: %v", key, got)
			}
		}
	}
}

func TestMarkerThumbnailPreferencesAndQueue(t *testing.T) {
	a := seededLibrary(t) // Dispatch paused, video 6 has no markers.
	const path = "videos/6/markers"
	queued := func(want int) {
		t.Helper()
		if got := a.get("jobs?type=marker_thumbnail&status=queued")["total"]; got != float64(want) {
			t.Fatalf("queued marker captures = %v, want %d", got, want)
		}
	}
	add := func(input object) string {
		t.Helper()
		return fmt.Sprintf("%s/%.0f", path, a.call("POST", path, input)["id"])
	}
	first := add(object{"position_ms": 0})
	queued(0)
	second := add(object{"position_ms": 500, "generate_thumbnail": true})
	queued(1)
	a.call("PATCH", "settings", object{"player.generate_marker_thumbnails": true})
	third := add(object{"position_ms": 1500})
	add(object{"position_ms": 3000, "name": "Custom", "generate_thumbnail": false})
	queued(2)
	markers := a.get("videos/6")["markers"].([]any)
	for i, name := range []string{"Marker 1", "Marker 2", "Marker 3", "Custom"} {
		m := markers[i].(object)
		if m["name"] != name || m["thumbnail_url"] != nil {
			t.Fatal(m)
		}
	}
	a.request("GET", second+"/thumbnail", nil, 404)
	a.request("POST", path, object{"position_ms": 10, "generate_thumbnail": "yes"}, 400)
	a.changeMarker("PATCH", first, object{"generate_thumbnail": true}, 400)
	a.changeMarker("PATCH", first, object{"position_ms": 100}, 200)
	a.changeMarker("PATCH", third, object{"name": "Rename"}, 200)
	queued(2)
	a.changeMarker("PATCH", second, object{"position_ms": -1}, 400)
	a.changeMarker("PATCH", second, object{"position_ms": 850}, 200)
	queued(2)
	if a.get("jobs?type=marker_thumbnail&status=cancelled")["total"] != float64(1) {
		t.Fatal("moving a marker should supersede only its own capture")
	}
	a.call("POST", "videos/6/thumbnail", object{"position_ms": 500})
	queued(2)
	a.call("DELETE", "libraries/1/thumbnails", nil)
	queued(2)
	a.changeMarker("DELETE", second, nil, 200)
	queued(1)
	a.changeMarker("DELETE", third, nil, 200)
	queued(0)
}

func TestMarkerThumbnailFileLifecycle(t *testing.T) {
	a := seededLibrary(t)
	const edit = "videos/1/markers/1"
	moved := a.seedMarkerThumbnail(1)
	deleted := a.seedMarkerThumbnail(5)
	a.changeMarker("PATCH", edit, object{"name": "Renamed"}, 200)
	a.changeMarker("PATCH", edit, object{"position_ms": -1}, 400)
	a.call("DELETE", "libraries/1/thumbnails", nil)
	if got := a.request("GET", edit+"/thumbnail", nil, 200).Body.String(); got != "marker image" {
		t.Fatal(got)
	}
	a.changeMarker("PATCH", edit, object{"position_ms": 250}, 200)
	a.request("GET", edit+"/thumbnail", nil, 404)
	if _, err := os.Stat(moved); !os.IsNotExist(err) {
		t.Fatalf("old frame after moving marker: %v", err)
	}
	if got := a.get("jobs?type=marker_thumbnail&status=queued")["total"]; got != float64(1) {
		t.Fatalf("replacement jobs: %v", got)
	}
	a.request("GET", "videos/1/markers/5/thumbnail", nil, 200)
	a.changeMarker("DELETE", "videos/1/markers/5", nil, 200)
	if _, err := os.Stat(deleted); !os.IsNotExist(err) {
		t.Fatalf("frame after deleting marker: %v", err)
	}
}

func TestMarkersAndExternalStarts(t *testing.T) {
	a := seededLibrary(t)
	const path = "videos/1/markers"
	a.request("POST", path, object{"name": "  ", "position_ms": 0}, 400)
	a.request("POST", path, object{"name": "Start", "position_ms": -1}, 400)
	a.request("POST", path, object{"name": "End", "position_ms": 183251}, 400)
	a.request("POST", path, object{"name": "Start", "position_ms": 0, "version": "expired"}, 409)
	a.request("POST", "videos/5/markers", object{"name": "Unknown duration", "position_ms": 0}, 400)
	mid := int(a.call("POST", path, object{"name": "Moment", "position_ms": 183250})["id"].(float64))
	edit := fmt.Sprintf("%s/%d", path, mid)
	start := fmt.Sprintf("external-start?marker_id=%d", mid)
	if got := a.get("videos/1/" + start); got["start_ms"] != float64(183250) || got["external_playback_prefix"] != nil {
		t.Fatal(got)
	}
	a.request("GET", "videos/2/"+start, nil, 404)
	a.request("GET", "videos/1/external-start?marker_id=", nil, 404)
	for _, bad := range []string{"start_ms=1&marker_id=1", "start_ms=-1", "start_ms=183251", "start_ms=1&start_ms=2", "start_ms=00", "foo=1"} {
		a.request("GET", "videos/1/external-start?"+bad, nil, 400)
	}
	a.request("PATCH", "libraries/1", object{"folders": []object{{"id": 1, "external_playback_prefix": "ftp://account:secret@server/share"}}}, 400)
	a.call("PATCH", "libraries/1", object{"folders": []object{{"id": 1, "external_playback_prefix": "ftp://server/path to/share"}}})
	a.call("PATCH", "libraries/2", object{"folders": []object{{"id": 2, "external_playback_prefix": "smb://server/movies"}}})
	if got := a.get("videos/2/external-start?start_ms=0"); got["external_playback_prefix"] != "smb://server/movies" {
		t.Fatal(got)
	}
	a.changeMarker("PATCH", edit, object{"name": "Renamed", "position_ms": 77}, 200)
	a.checkVideos("q=moment", 0)
	a.checkVideos("q=renamed", 1, 1)
	got := a.get("videos/1/" + start)
	if len(got) != 4 || got["start_ms"] != float64(77) || got["external_playback_prefix"] != "ftp://server/path%20to/share" ||
		got["relative_path"] != "events/same.mp4" || got["media_root_id"] != float64(1) {
		t.Fatal(got)
	}
	markers := a.get("videos/1")["markers"].([]any)
	if len(markers) != 3 || markers[1].(object)["id"] != float64(mid) {
		t.Fatal(markers)
	}
	a.execSQL("UPDATE media_files SET duration_ms=40 WHERE id=1")
	a.request("GET", "videos/1/"+start, nil, 400)
	a.changeMarker("PATCH", edit, object{"name": "Retained"}, 200)
	a.changeMarker("PATCH", edit, object{"position_ms": 0}, 200)
	if a.get("videos/1/" + start)["start_ms"] != float64(0) {
		t.Fatal("valid zero rejected")
	}
	a.changeMarker("DELETE", edit, nil, 200)
	a.request("GET", "videos/1/"+start, nil, 404)
	a.checkVideos("q=retained", 0)
	if len(decodeResponse[[]object](t, a.request("GET", "playback/sessions", nil, 200))) != 0 {
		t.Fatal("external start created a browser session")
	}
}

func TestOriginalByteRanges(t *testing.T) {
	a := seededLibrary(t)
	const path = "videos/1/file"
	head := a.request(http.MethodHead, path, nil, 200)
	if head.Body.Len() != 0 || head.Header().Get("Accept-Ranges") != "bytes" || head.Header().Get("Content-Length") != "12" {
		t.Fatal(head.Header())
	}
	part := a.request("GET", path, nil, 206, "Range", "bytes=2-6")
	if part.Header().Get("Content-Range") != "bytes 2-6/12" || part.Body.String() != "c123a" {
		t.Fatal(part.Body.String(), part.Header())
	}
	a.request("GET", path, nil, 416, "Range", "bytes=12-")
	a.request("GET", path+"?v=old", nil, 409)
	full := a.request("GET", path, nil, 200)
	if full.Body.String() != "abc123abc123" {
		t.Fatal(full.Body.String())
	}
	file := filepath.Join(a.paths[0], "events", "same.mp4")
	if err := os.WriteFile(file, []byte("changed"), 0644); err != nil {
		t.Fatal(err)
	}
	a.request("GET", path, nil, 409)
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	a.request("GET", path, nil, 404)
	a.request("GET", "videos/1/external-start?start_ms=0", nil, 404)
}

func TestCrossRootRelinkKeepsMetadataAndCounts(t *testing.T) {
	a := seededLibrary(t)
	a.seedMarkerThumbnail(1)
	a.seedMarkerThumbnail(2)
	a.execSQL("UPDATE media_files SET status='missing' WHERE id=1")
	old := a.call("PATCH", "videos/1", object{"title": "Keep", "tags": []string{"one", "shared"}, "favorite": false})
	target := a.call("PATCH", "videos/2", object{"tags": []string{"two", "shared"}})
	data := object{"target": 2, "revision": old["updated_at"], "targetRevision": 1, "version": old["source_version"], "targetVersion": target["source_version"], "title": "old"}
	a.request("POST", "videos/1/relink", data, 409)
	a.checkVideos("root=1", 2, 6, 1)
	a.checkVideos("root=2", 2, 2, 3)
	data["targetRevision"] = target["updated_at"]
	merged := a.call("POST", "videos/1/relink", data)
	if merged["title"] != "Keep" || merged["is_favorite"] != true || merged["thumbnail_url"] != nil ||
		len(merged["markers"].([]any)) != 3 || len(merged["tags"].([]any)) != 3 {
		t.Fatal(merged)
	}
	a.request("GET", "videos/2", nil, 404)
	a.request("GET", "videos/2/markers/2/thumbnail", nil, 404)
	a.request("GET", "videos/1/markers/2/thumbnail", nil, 200)
	a.request("GET", "videos/1/markers/1/thumbnail", nil, 200)
	a.checkVideos("root=1", 1, 6)
	a.checkVideos("root=2", 2, 3, 1)
	a.checkVideos("library=1&root=2", 3, 6, 3, 1)
	a.checkVideos("library=2&root=2", 2, 3, 1)
	if cards := a.cards(); cards[0]["video_count"] != float64(1) || cards[1]["video_count"] != float64(2) {
		t.Fatal(cards)
	}
	a.checkVideos("root=99999", 0)
	roots := a.roots()
	if roots[0]["video_count"] != float64(1) || roots[1]["video_count"] != float64(2) {
		t.Fatal(roots)
	}
	a.checkVideos("q=same.mp4", 1, 1)
	if got := a.get("videos/1/external-start?marker_id=2"); got["media_root_id"] != float64(2) {
		t.Fatal(got)
	}
}

func (a *libraryAPI) waitForJobs() {
	a.Helper()
	deadline := time.Now().Add(45 * time.Second)
	for {
		summary := a.get("summary")
		if summary["failed"] != float64(0) || time.Now().After(deadline) {
			a.Fatal(a.get("jobs"))
		}
		if summary["queued"] == float64(0) && summary["running"] == float64(0) {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
}

func TestManualScanAndLocalizedMediaRoundTrip(t *testing.T) {
	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("media tools unavailable")
		}
	}
	data, err := os.ReadFile(filepath.Join("..", "..", "web", "src", "locales", "zh-CN.json"))
	if err != nil {
		t.Fatal(err)
	}
	var labels map[string]string
	if err = json.Unmarshal(data, &labels); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"home", "roots", "tasks", "settings"} {
		if labels[key] == "" {
			t.Fatalf("missing localized fixture %q", key)
		}
	}
	a := newLibrary(t)
	name := labels["home"] + " #1%.mp4"
	temp := filepath.Join(a.paths[0], "video.mp4")
	cmd := exec.CommandContext(t.Context(), "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=160x90:rate=25",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=44100", "-t", "1.6", "-c:v", "libx264", "-preset", "ultrafast", "-c:a", "aac", temp)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("encoding fixture: %s: %v", out, err)
	}
	path := filepath.Join(a.paths[0], name)
	if err = os.Rename(temp, path); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	a.checkVideos("", 0)
	a.call("PATCH", "settings", object{"queue.paused": true})
	submitted := a.call("POST", "scan-runs", object{"root_id": 1})
	duplicate := a.call("POST", "scan-runs", object{"root_id": 1})
	if submitted["ids"].([]any)[0] != duplicate["ids"].([]any)[0] {
		t.Fatal("scan not deduplicated")
	}
	a.checkVideos("", 0)
	a.call("PATCH", "settings", object{"queue.paused": false})
	a.waitForJobs()
	detail := a.get("videos/1")
	if detail["title"] != strings.TrimSuffix(name, ".mp4") || len(detail["streams"].([]any)) != 2 || detail["thumbnail_url"] != nil || a.get("jobs?type=thumbnail")["total"] != float64(0) {
		t.Fatal(detail)
	}
	settings := a.get("libraries/1")["thumbnail_settings"].(object)
	settings["rows"], settings["cols"] = 1, 1
	a.call("PATCH", "libraries/1", object{"thumbnail_settings": settings})
	a.call("POST", "libraries/1/thumbnails", object{})
	a.waitForJobs()
	detail = a.get("videos/1")
	picture := a.request("GET", strings.TrimPrefix(detail["thumbnail_url"].(string), "/api/"), nil, 200)
	if picture.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatal(picture.Header())
	}
	a.call("POST", "videos/1/reprobe", object{})
	a.waitForJobs()
	if got := a.get("videos/1"); got["thumbnail_url"] != detail["thumbnail_url"] || a.get("jobs?type=thumbnail")["total"] != float64(1) {
		t.Fatal(got)
	}
	a.call("PATCH", "videos/1", object{"title": labels["roots"], "tags": []string{labels["tasks"]}})
	settings["format"] = "webp"
	a.call("PATCH", "libraries/1", object{"thumbnail_settings": settings})
	marker := a.call("POST", "videos/1/markers", object{"position_ms": 1045, "name": labels["settings"], "generate_thumbnail": true})
	a.waitForJobs()
	readMarker := func() (string, []byte) {
		t.Helper()
		got := a.get("videos/1")
		if got["thumbnail_url"] != detail["thumbnail_url"] {
			t.Fatal("marker capture replaced the video thumbnail")
		}
		m := got["markers"].([]any)[0].(object)
		src, ok := m["thumbnail_url"].(string)
		if !ok {
			t.Fatal(m)
		}
		src = strings.TrimPrefix(src, "/api/")
		img := a.request("GET", src, nil, 200)
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(img.Body.Bytes()))
		if err != nil || img.Header().Get("Content-Type") != "image/jpeg" || max(cfg.Width, cfg.Height) != 160 {
			t.Fatalf("marker JPEG: %v, %v, %v", cfg, err, img.Header())
		}
		files, err := os.ReadDir(a.app.markerThumbs)
		if err != nil || len(files) != 1 {
			t.Fatal(files, err)
		}
		data, err := os.ReadFile(filepath.Join(a.app.markerThumbs, files[0].Name()))
		if err != nil || !bytes.Equal(data, img.Body.Bytes()) {
			t.Fatalf("marker file differs from response: %v", err)
		}
		return src, img.Body.Bytes()
	}
	src, originalFrame := readMarker()
	stats := a.get("statistics")
	if stats["videos"] != float64(1) || stats["markers"] != float64(1) || stats["tags"] != float64(1) ||
		stats["thumbnails"] != float64(1) || stats["thumbnail_bytes"] != float64(picture.Body.Len()) ||
		stats["marker_thumbnails"] != float64(1) || stats["marker_bytes"] != float64(len(originalFrame)) {
		t.Fatal(stats)
	}
	a.request("GET", strings.Replace(src, "videos/1/", "videos/2/", 1), nil, 404)
	for _, key := range []string{"home", "roots", "tasks", "settings"} {
		a.checkVideos("root=1&q="+url.QueryEscape(labels[key]), 1, 1)
	}
	start := a.get(fmt.Sprintf("videos/1/external-start?marker_id=%d", int(marker["id"].(float64))))
	if start["relative_path"] != name || start["start_ms"] != float64(1045) {
		t.Fatal(start)
	}
	if got := a.roots()[0]["video_count"]; got != float64(1) {
		t.Fatal(got)
	}
	edit := fmt.Sprintf("videos/1/markers/%.0f", marker["id"])
	a.changeMarker("PATCH", edit, object{"name": "Renamed"}, 200)
	if current, _ := readMarker(); current != src {
		t.Fatal("renaming a marker should preserve its frame")
	}
	a.changeMarker("PATCH", edit, object{"position_ms": 150}, 200)
	a.waitForJobs()
	next, nextFrame := readMarker()
	if src == next || bytes.Equal(originalFrame, nextFrame) {
		t.Fatal("moving a marker should capture its new frame")
	}
	a.call("DELETE", "libraries/1/thumbnails", nil)
	a.request("GET", next, nil, 200)
	a.changeMarker("DELETE", edit, nil, 200)
	a.request("GET", next, nil, 404)
	if files, err := os.ReadDir(a.app.markerThumbs); err != nil || len(files) != 0 {
		t.Fatal("orphaned marker file", files, err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("original changed")
	}
}

func TestUnknownSchemaIsRejected(t *testing.T) {
	opt := Options{Data: t.TempDir(), Cache: t.TempDir()}
	app, err := New(opt)
	if err != nil {
		t.Fatal(err)
	}
	_, err = app.db.Exec("PRAGMA user_version=999999")
	app.Close()
	if err != nil {
		t.Fatal(err)
	}
	if app, err = New(opt); err == nil {
		app.Close()
		t.Fatal("unknown schema version accepted")
	}
}
