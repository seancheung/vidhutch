package server

import (
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestBrowseOnlyImmediateMountedMedia(t *testing.T) {
	a := seededLibrary(t)
	base := a.paths[0]
	for _, dir := range []string{"@eaDir", "#recycle", ".trash", "letters", "alpha", "events/deeper"} {
		if err := os.MkdirAll(filepath.Join(base, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"letters.txt", "@eaDir/hidden.mp4", "#recycle/private.mkv", ".trash/hidden.mp4", "events/.copy.mp4", "events/deeper/deep.ts", "B.MKV", "A.mp4"} {
		if err := os.WriteFile(filepath.Join(base, name), []byte("sample"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	linkErr := os.Symlink(a.paths[1], filepath.Join(base, "alias"))
	type entries struct{ Directories, Files []string }
	top := decodeResponse[entries](t, a.request("GET", "roots/1/browse", nil, 200))
	if !slices.Equal(top.Directories, []string{"alpha", "events", "letters"}) || !slices.Equal(top.Files, []string{"A.mp4", "B.MKV"}) {
		t.Fatal(top)
	}
	sub := decodeResponse[entries](t, a.request("GET", "roots/1/browse?dir=events", nil, 200))
	if !slices.Equal(sub.Directories, []string{"deeper"}) || !slices.Equal(sub.Files, []string{"different.mkv", "same.mp4"}) {
		t.Fatal(sub)
	}
	if got := a.get("roots/4/browse?dir="); got["directories"] == nil || got["files"] == nil {
		t.Fatal(got)
	}
	for _, name := range []string{".", "..", "../video", "/absolute", "D:/video", "folder\\sub", "@eaDir", "#recycle", "events/../hidden", "events//more", "folder\nnew"} {
		a.request("GET", "roots/1/browse?dir="+url.QueryEscape(name), nil, 400)
		a.request("GET", "roots/1/candidate?path="+url.QueryEscape(name+"/test.mp4"), nil, 400)
	}
	a.request("GET", "roots/1/browse?dir=&dir=events", nil, 400)
	a.request("GET", "roots/1/candidate?path=letters.txt", nil, 400)
	a.request("GET", "roots/1/candidate?path=events/.copy.mp4", nil, 400)
	a.request("GET", "roots/1/candidate?path=.trash/hidden.mp4", nil, 400)
	a.request("GET", "roots/1/candidate?path=events/same.mp4&path=A.mp4", nil, 400)
	if linkErr == nil {
		a.request("GET", "roots/1/browse?dir=alias", nil, 409)
		a.request("GET", "roots/1/candidate?path=alias/other.mp4", nil, 409)
	}
	a.call("PATCH", "libraries/1", object{"folders": []object{{"id": 1, "enabled": false}}})
	a.request("GET", "roots/1/browse", nil, 409)
	a.request("GET", "roots/1/candidate?path=events/same.mp4", nil, 409)
	a.request("GET", "roots/99/browse", nil, 404)
	if got := a.get("jobs"); got["total"] != float64(0) {
		t.Fatal(got)
	}
}

func TestIgnorePatternsApplyToRelinking(t *testing.T) {
	a := seededLibrary(t)
	old := a.get("videos/1")
	target := a.get("roots/2/candidate?path=events/same.mp4")
	a.call("PATCH", "libraries/2", object{"ignore_patterns": []string{"**/events/", "oth?r.mp4"}})
	if got := a.get("roots/2/browse"); len(got["directories"].([]any)) != 0 || len(got["files"].([]any)) != 0 {
		t.Fatal(got)
	}
	a.request("GET", "roots/2/browse?dir=events", nil, 400)
	a.request("GET", "roots/2/candidate?path=events/same.mp4", nil, 400)
	a.request("GET", "roots/2/candidate?path=other.mp4", nil, 400)
	a.request("POST", "videos/1/bind", binding(old, target, 2), 400)
	a.get("roots/1/candidate?path=events/same.mp4")
	a.call("PATCH", "libraries/2", object{"ignore_patterns": []string{"events/same.*"}})
	if got := a.get("roots/2/browse?dir=events"); len(got["files"].([]any)) != 0 {
		t.Fatal(got)
	}
}

func TestBrowseExcludesSubfoldersOutsideScanScope(t *testing.T) {
	a := seededLibrary(t)
	a.call("PATCH", "libraries/2", object{"folders": []object{{"id": 2, "include_subfolders": false}}})
	top := a.get("roots/2/browse")
	files := top["files"].([]any)
	if len(top["directories"].([]any)) != 0 || len(files) != 1 || files[0] != "other.mp4" {
		t.Fatal(top)
	}
	a.get("roots/2/candidate?path=other.mp4")
	a.request("GET", "roots/2/browse?dir=events", nil, 400)
	a.request("GET", "roots/2/candidate?path=events/same.mp4", nil, 400)
}

func binding(old, candidate object, root int) object {
	return object{"root_id": root, "relative_path": candidate["relative_path"], "size_bytes": candidate["size_bytes"],
		"modified_at": candidate["modified_at"], "revision": old["updated_at"], "version": old["source_version"]}
}

func TestIndexedPreviewDoesNotBypassMerge(t *testing.T) {
	a := seededLibrary(t)
	a.execSQL("UPDATE media_files SET status='missing' WHERE id=1")
	a.execSQL("UPDATE media_files SET status='pending',duration_ms=NULL WHERE id=2")
	old := a.get("videos/1")
	target := a.get("roots/2/candidate?path=events/same.mp4")
	if target["target_id"] != float64(2) || target["duration_ms"] != nil || target["size_bytes"] != float64(96) {
		t.Fatal(target)
	}
	data := binding(old, target, 2)
	a.request("POST", "videos/1/bind", data, 409)
	data["relative_path"] = "EVENTS/same.mp4"
	a.request("POST", "videos/1/bind", data, 409)
	data["relative_path"] = "events/SAME.mp4"
	a.request("POST", "videos/1/bind", data, 409)
	data["relative_path"] = "../same.mp4"
	a.request("POST", "videos/1/bind", data, 400)
	a.checkVideos("root=1", 2, 6, 1)
	a.checkVideos("root=2", 2, 2, 3)
	if got := a.get("jobs"); got["total"] != float64(0) {
		t.Fatal(got)
	}
}

func TestUnindexedPreviewAndBind(t *testing.T) {
	t.Run("manual", func(t *testing.T) { testUnindexedBind(t, "manual", false) })
	t.Run("generate", func(t *testing.T) { testUnindexedBind(t, "auto", false) })
	t.Run("preserve", func(t *testing.T) { testUnindexedBind(t, "auto", true) })
}

func testUnindexedBind(t *testing.T, mode string, preserve bool) {
	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("media tools unavailable")
		}
	}
	a := seededLibrary(t)
	a.execSQL(`UPDATE media_libraries SET thumbnail_mode=?,thumbnail_settings=json_set(thumbnail_settings,
		'$.rows',1,'$.cols',1,'$.start_offset',0,'$.end_offset',0) WHERE id=4`, mode)
	if preserve {
		if err := a.app.queue.UploadThumbnail(1, []byte("original"), "jpeg", 1, 1); err != nil {
			t.Fatal(err)
		}
	}
	a.execSQL("UPDATE media_files SET status='missing' WHERE id=1")
	old := a.call("PATCH", "videos/1", object{"title": "Preserved", "tags": []string{"Home", "Travel"}})
	const relative = "new folder/day #1%.mp4"
	path := filepath.Join(a.paths[3], filepath.FromSlash(relative))
	if err := os.Mkdir(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=160x90:rate=25",
		"-t", "2", "-c:v", "libx264", "-preset", "ultrafast", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture: %v: %s", err, out)
	}
	preview := "roots/4/candidate?path=" + url.QueryEscape(relative)
	candidate := a.get(preview)
	if candidate["target_id"] != nil || candidate["duration_ms"] != float64(2000) || candidate["relative_path"] != relative {
		t.Fatal(candidate)
	}
	// Leaving a preview or sending stale metadata must not change either
	// library membership or job history.
	unchanged := func() {
		t.Helper()
		a.checkVideos("root=4", 0)
		a.checkVideos("root=1", 2, 6, 1)
		if jobs := a.get("jobs"); jobs["total"] != float64(0) {
			t.Fatal(jobs)
		}
		if got := a.get("videos/1"); got["updated_at"] != old["updated_at"] || got["source_version"] != old["source_version"] {
			t.Fatal(got)
		}
		var count int
		if err := a.app.db.QueryRow("SELECT count(*) FROM media_files").Scan(&count); err != nil || count != 6 {
			t.Fatal(count, err)
		}
	}
	unchanged()
	for key, val := range (object{"revision": 1, "version": "old", "size_bytes": 0, "modified_at": 0}) {
		data := binding(old, candidate, 4)
		data[key] = val
		a.request("POST", "videos/1/bind", data, 409)
	}
	data := binding(old, candidate, 4)
	delete(data, "size_bytes")
	a.request("POST", "videos/1/bind", data, 400)
	stamp := time.Unix(1499999999, 0)
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	a.request("POST", "videos/1/bind", binding(old, candidate, 4), 409)
	unchanged()
	candidate = a.get(preview)
	data = binding(old, candidate, 4)
	a.call("PATCH", "libraries/4", object{"folders": []object{{"id": 4, "enabled": false}}})
	a.request("POST", "videos/1/bind", data, 409)
	// A nested candidate that was valid at preview may be excluded before binding.
	a.call("PATCH", "libraries/4", object{"folders": []object{{"id": 4, "enabled": true, "include_subfolders": false}}})
	a.request("POST", "videos/1/bind", data, 400)
	a.call("PATCH", "libraries/4", object{"folders": []object{{"id": 4, "include_subfolders": true}}})
	unchanged()
	bound := a.call("POST", "videos/1/bind", data)
	if bound["status"] != "pending" || bound["id"] != float64(1) || bound["title"] != "Preserved" || bound["media_root_id"] != float64(4) ||
		bound["source_version"] == old["source_version"] || len(bound["tags"].([]any)) != 2 || len(bound["markers"].([]any)) != 2 ||
		bound["is_favorite"] != true {
		t.Fatal(bound)
	}
	a.checkVideos("root=4", 1, 1)
	a.checkVideos("root=1", 1, 6)
	if got := a.get(preview); got["target_id"] != float64(1) {
		t.Fatal(got)
	}
	if jobs := a.get("jobs?type=probe&status=queued"); jobs["total"] != float64(1) {
		t.Fatal(jobs)
	}
	a.request("POST", "videos/1/bind", data, 409)
	a.call("PATCH", "settings", object{"queue.paused": false})
	a.waitForJobs()
	if got := a.get("videos/1"); got["duration_ms"] != float64(2000) || (got["thumbnail_url"] != nil) != (preserve || mode == "auto") || got["status"] != "ready" {
		t.Fatal(got)
	}
	if preserve {
		if got := a.request("GET", "videos/1/thumbnail", nil, 200).Body.String(); got != "original" {
			t.Fatal("original thumbnail replaced")
		}
	}
	if got := a.get("scan-runs"); got["total"] != float64(0) {
		t.Fatal(got)
	}
	if got := a.get("videos/1/external-start?marker_id=1"); got["relative_path"] != relative || got["start_ms"] != float64(123) {
		t.Fatal(got)
	}
}
