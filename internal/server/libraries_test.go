package server

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"

	"vidhutch/internal/imagefile"
)

func (a *libraryAPI) cards() []object {
	a.Helper()
	return decodeResponse[[]object](a.T, a.request("GET", "libraries", nil, 200))
}

func folder(mount int, relative string) object {
	return object{"mount_id": mount, "relative_path": relative}
}

func TestLibraryThumbnailMode(t *testing.T) {
	a := seededLibrary(t)
	const key = "thumbnail_mode"
	original := a.get("libraries/1")
	if original[key] != "manual" || a.cards()[0][key] != "manual" || a.get("videos/1")[key] != "manual" {
		t.Fatal("thumbnail generation should default to manual", original)
	}
	created := a.call("POST", "libraries", object{"name": "Movies", key: "disabled"})
	if created[key] != "disabled" || a.get("libraries/5")[key] != "disabled" || a.cards()[4][key] != "disabled" {
		t.Fatal("missing create setting", created)
	}
	enabled := a.call("PATCH", "libraries/1", object{key: "auto"})
	saved := a.call("PATCH", "libraries/1", object{"name": "Renamed", "thumbnail_settings": original["thumbnail_settings"]})
	if enabled[key] != "auto" || saved[key] != "auto" || a.cards()[0][key] != "auto" ||
		a.get("videos/1")[key] != "auto" || a.get("videos/2")[key] != "manual" {
		t.Fatal("partial edit changed per-library defaults", saved)
	}
	for _, bad := range []any{nil, 0, true, false, "", "AUTO", "off", " auto ", object{}, []any{}} {
		a.request("POST", "libraries", object{"name": "Invalid", key: bad}, 400)
		a.request("PATCH", "libraries/1", object{"name": "Lost", key: bad}, 400)
	}
	if !reflect.DeepEqual(saved, a.get("libraries/1")) || len(a.cards()) != 5 {
		t.Fatal("invalid settings changed the library")
	}
	for _, mode := range []string{"disabled", "manual"} {
		updated := a.call("PATCH", "libraries/1", object{key: mode})
		if updated[key] != mode || a.get("videos/6")[key] != mode || a.cards()[0][key] != mode ||
			!reflect.DeepEqual(updated["thumbnail_settings"], original["thumbnail_settings"]) || a.get("jobs")["total"] != float64(0) {
			t.Fatal("mode change affected settings or queued work", updated)
		}
	}
}

func TestLibraryIgnorePatterns(t *testing.T) {
	a := newLibrary(t)
	if got := a.get("libraries/1")["ignore_patterns"]; !reflect.DeepEqual(got, []any{}) {
		t.Fatal(got)
	}
	patterns := []any{"**/Extras/", "片段[0-9].{mp4,mkv}"}
	created := a.call("POST", "libraries", object{"name": "Test", "ignore_patterns": patterns})
	if !reflect.DeepEqual(created["ignore_patterns"], patterns) {
		t.Fatal(created)
	}
	a.call("PATCH", "libraries/1", object{"ignore_patterns": patterns})
	saved := a.call("PATCH", "libraries/1", object{"name": "Movies"})
	if !reflect.DeepEqual(saved["ignore_patterns"], patterns) || !reflect.DeepEqual(a.cards()[0]["ignore_patterns"], patterns) {
		t.Fatal(saved)
	}
	for _, bad := range []any{nil, "*.mp4", []any{nil}, []string{"*.mp4", "bad["}, []string{"a\nb"},
		[]string{"/abs"}, []string{"C:/abs"}, []string{"../outside"}, []string{"a//b"}, []string{" "}, []string{"**/{bad"},
		[]string{strings.Repeat("x", 1025)}, []string{strings.Repeat("{a,b}", 13)}} {
		res := a.request("PATCH", "libraries/1", object{"name": "Lost", "ignore_patterns": bad}, 400)
		if got := decodeResponse[object](t, res)["code"]; got != "invalid_ignore_pattern" {
			t.Fatalf("rules %v: %v", bad, got)
		}
	}
	if !reflect.DeepEqual(a.get("libraries/1"), saved) {
		t.Fatal("invalid edit changed the library")
	}
	cleared := a.call("PATCH", "libraries/1", object{"ignore_patterns": []string{}})
	if !reflect.DeepEqual(cleared["ignore_patterns"], []any{}) || a.get("jobs")["total"] != float64(0) {
		t.Fatal(cleared)
	}
}

func TestIncludeSubfoldersIsPerFolder(t *testing.T) {
	a := newLibrary(t)
	if a.roots()[0]["include_subfolders"] != true {
		t.Fatal("new folders should include subfolders by default")
	}
	a.call("PATCH", "libraries/2", object{"folders": []object{}})
	flat := folder(2, "")
	flat["include_subfolders"] = false
	saved := a.call("PATCH", "libraries/1", object{"folders": []object{{"id": 1}, flat}})
	folders := saved["folders"].([]any)
	if folders[0].(object)["include_subfolders"] != true || folders[1].(object)["include_subfolders"] != false {
		t.Fatal(folders)
	}
	flatID := folders[1].(object)["id"]
	saved = a.call("PATCH", "libraries/1", object{"folders": []object{{"id": 1, "include_subfolders": false}, {"id": flatID, "name": "Flat"}}})
	for _, f := range saved["folders"].([]any) {
		if f.(object)["include_subfolders"] != false {
			t.Fatal(f)
		}
	}
	a.call("PATCH", "libraries/1", object{"folders": []object{{"id": 1}}})
	saved = a.call("PATCH", "libraries/2", object{"folders": []object{folder(2, "")}})
	fresh := saved["folders"].([]any)[0].(object)
	if fresh["id"] == flatID || fresh["include_subfolders"] != true || a.get("jobs")["total"] != float64(0) {
		t.Fatal(fresh)
	}
}

func TestLibrariesStartEmptyAndRestoreWithoutScanning(t *testing.T) {
	mounts := []string{t.TempDir(), t.TempDir()}
	opt := Options{Data: t.TempDir(), Cache: t.TempDir(), Mounts: mounts}
	a := &libraryAPI{T: t}
	start := func() {
		app, err := New(opt)
		if err != nil {
			t.Fatal(err)
		}
		a.app = app
	}
	start()
	defer func() { a.app.Close() }()
	if len(a.roots()) != 0 || len(a.cards()) != 0 || a.get("summary")["eligible"] != float64(0) {
		t.Fatal("startup imported a mount")
	}
	for i, name := range []string{"movies", "films"} {
		if err := os.Mkdir(filepath.Join(mounts[i], name), 0755); err != nil {
			t.Fatal(err)
		}
	}
	first := a.call("POST", "libraries", object{"name": "  Movies ", "folders": []object{folder(1, "movies"), folder(2, "films")}})
	a.call("POST", "libraries", object{"name": "Empty", "sort_order": -1})
	a.app.Close()
	// Simulate an interruption after writing files but before committing their names.
	var orphans []string
	for _, folder := range []string{"thumbnails", "markers", "covers"} {
		dir := filepath.Join(opt.Data, folder)
		name, err := imagefile.Write(dir, []byte("orphan"), "jpeg")
		if err != nil {
			t.Fatal(err)
		}
		orphans = append(orphans, filepath.Join(dir, name))
	}
	start()
	for _, path := range orphans {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("orphan after restart: %s, %v", path, err)
		}
	}
	if got := a.get("libraries/1"); !reflect.DeepEqual(got, first) || got["name"] != "Movies" || got["folder_count"] != float64(2) || got["video_count"] != float64(0) {
		t.Fatal(got)
	}
	if cards := a.cards(); len(cards) != 2 || cards[0]["name"] != "Empty" || cards[0]["folder_count"] != float64(0) {
		t.Fatal(cards)
	}
	if len(a.roots()) != 2 || a.get("jobs")["total"] != float64(0) {
		t.Fatal("restart created work or lost a folder")
	}
	a.call("PATCH", "libraries/1", object{"name": "Events", "revision": first["updated_at"]})
	a.request("PATCH", "libraries/1", object{"folders": []object{}, "revision": first["updated_at"]}, 409)
	a.request("DELETE", "libraries/1", object{"revision": first["updated_at"]}, 409)
	a.app.Close()
	opt.Mounts = mounts[1:]
	start()
	roots := a.roots()
	if len(roots) != 2 || roots[0]["available"] != false || roots[0]["enabled"] != true || roots[1]["available"] != true || a.get("summary")["eligible"] != float64(1) {
		t.Fatal(roots)
	}
	a.call("PATCH", "libraries/1", object{"folders": []object{{"id": 1, "enabled": false}, {"id": 2}}})
	a.request("PATCH", "libraries/1", object{"folders": []object{{"id": 1, "enabled": true}}}, 409)
	if len(a.roots()) != 2 || a.roots()[0]["enabled"] != false {
		t.Fatal("unavailable folder changed")
	}
}

func TestDirectoryPickerAndAtomicLibraryEdits(t *testing.T) {
	mount := t.TempDir()
	app, err := New(Options{Data: t.TempDir(), Cache: t.TempDir(), Mounts: []string{mount}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	a := &libraryAPI{T: t, app: app}
	for _, name := range []string{"film/child", "films", "@eaDir", "#recycle", ".hidden/inside", "path #1%"} {
		if err := os.MkdirAll(filepath.Join(mount, name), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(mount, "sample.mp4"), nil, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(mount, "alias")); err != nil {
		t.Log("symlink unavailable", err)
	}
	got := a.get("mounts/1/browse")
	if !reflect.DeepEqual(got, object{"directories": []any{"film", "films", "path #1%"}}) {
		t.Fatal(got)
	}
	a.get("mounts/1/browse?dir=" + url.QueryEscape("path #1%"))
	a.request("GET", "mounts/1/browse?dir=film&dir=child", nil, 400)
	a.request("GET", "mounts/2/browse", nil, 400)
	a.call("POST", "libraries", object{"name": "Movies", "folders": []object{{"mount_id": 1, "relative_path": "film", "enabled": false}}})
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 3, 7))); err != nil {
		t.Fatal(err)
	}
	cover := "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
	before := a.call("POST", "libraries", object{"name": "Other", "cover": cover})
	if stats := a.get("statistics"); stats["covers"] != float64(1) || stats["cover_bytes"] != float64(buf.Len()) || stats["libraries"] != float64(2) {
		t.Fatal(stats)
	}
	coverPath := strings.TrimPrefix(before["cover_url"].(string), "/api/")
	if !bytes.Equal(a.request("GET", coverPath, nil, 200).Body.Bytes(), buf.Bytes()) {
		t.Fatal("cover changed")
	}
	for _, bad := range []string{"../", "/abs", "..", "./film", "film/../films", "film//child", "alias", "sample.mp4", `..\data`, "@eaDir", "#recycle", ".hidden", ".hidden/inside"} {
		a.request("GET", "mounts/1/browse?dir="+url.QueryEscape(bad), nil, 400)
		a.request("PATCH", "libraries/2", object{"name": "Lost", "folders": []object{folder(1, "films"), folder(1, bad)}}, 400)
	}
	for _, bad := range []object{folder(1, ""), folder(1, "film"), folder(1, "film/child"), folder(1, "films"), {"id": 1}, {"mount_id": 1, "relative_path": "path #1%", "external_playback_prefix": "ftp://user@host/share"}} {
		a.request("PATCH", "libraries/2", object{"name": "Lost", "cover": cover, "folders": []object{folder(1, "films"), bad}}, 400)
	}
	for _, bad := range []object{{"folders": nil}, {"folders": []object{{"path": mount}}}, {"name": " "}, {"cover": "data:image/png;base64,YWJj"}, {"cover_path": "../outside"}} {
		a.request("PATCH", "libraries/2", bad, 400)
	}
	if got := a.get("libraries/2"); !reflect.DeepEqual(got, before) || len(a.roots()) != 1 {
		t.Fatal(got)
	}
	if files, err := os.ReadDir(app.covers); err != nil || len(files) != 1 {
		t.Fatal("cover rollback", files, err)
	} else if id, err := uuid.Parse(strings.TrimSuffix(files[0].Name(), ".png")); err != nil || id.Version() != 4 || files[0].Name() != id.String()+".png" {
		t.Fatalf("unexpected cover filename %q", files[0].Name())
	}
	a.call("PATCH", "libraries/2", object{"folders": []object{folder(1, "films"), folder(1, "path #1%")}, "cover": ""})
	a.request("GET", coverPath, nil, 404)
	if stats := a.get("statistics"); stats["covers"] != float64(0) || stats["cover_bytes"] != float64(0) || stats["unknown_covers"] != float64(0) {
		t.Fatal(stats)
	}
	if files, err := os.ReadDir(app.covers); err != nil || len(files) != 0 || len(a.roots()) != 3 {
		t.Fatal(files, err, a.roots())
	}
}

func (a *libraryAPI) moveFolder(root, from, to int) object {
	a.Helper()
	revision := a.get(fmt.Sprintf("libraries/%d", from))["updated_at"]
	return a.call("POST", fmt.Sprintf("roots/%d/move", root), object{
		"from_library_id": from, "library_id": to, "revision": revision,
	})
}

func TestMoveFencesConcurrentFolderChanges(t *testing.T) {
	a := seededLibrary(t)
	a.seedMarkerThumbnail(2)
	a.seedMarkerThumbnail(4)
	if err := a.app.queue.UploadThumbnail(4, []byte("image"), "jpeg", 1, 1); err != nil {
		t.Fatal(err)
	}
	draft := a.get("libraries/1")
	a.request("POST", "roots/1/move", object{"from_library_id": 1, "library_id": 3}, 400)

	// A second editor adds folder 2 while the move dialog is open.
	a.moveFolder(2, 2, 1)
	before := a.cards()
	a.request("POST", "roots/1/move", object{
		"from_library_id": 1, "library_id": 3, "revision": draft["updated_at"],
	}, 409)
	if !reflect.DeepEqual(a.cards(), before) {
		t.Fatal("rejected move changed source or destination")
	}
	a.checkVideos("library=1", 4, 2, 6, 3, 1)

	// The move succeeds after reopening. Another folder arrives after the
	// commit but before the editor can save its remaining local changes.
	moved := a.moveFolder(1, 1, 3)
	if moved["revision"] != a.get("libraries/1")["updated_at"] || moved["revision"] == before[0]["updated_at"] {
		t.Fatal("expected the source revision from the move", moved)
	}
	a.moveFolder(3, 3, 1)
	a.request("PATCH", "libraries/1", object{
		"revision": moved["revision"], "folders": []object{{"id": 2}},
	}, 409)
	a.checkVideos("library=1", 4, 2, 4, 3, 5)
	a.request("GET", "videos/2/markers/2/thumbnail", nil, 200)
	a.request("GET", "videos/4/markers/4/thumbnail", nil, 200)
	a.request("GET", "videos/4/thumbnail", nil, 200)
}

func TestMovePreservesRecordsAndRemovalIsPermanent(t *testing.T) {
	a := seededLibrary(t)
	a.call("PATCH", "libraries/1", object{"folders": []object{{"id": 1, "external_playback_prefix": "ftp://server/path to/share"}}})
	video := a.call("PATCH", "videos/1", object{"title": "Winter", "tags": []string{"Travel"}})
	a.execSQL("UPDATE media_roots SET last_scanned_at=1234 WHERE id=1")
	const ext = "videos/1/external-start?marker_id=1"
	start := a.get(ext)
	original := a.request("GET", "videos/1/file", nil, 200).Body.Bytes()
	moved := a.moveFolder(1, 1, 2)
	a.request("POST", "roots/1/move", object{"from_library_id": 1, "library_id": 3, "revision": moved["revision"]}, 409)
	a.call("PATCH", "libraries/1", object{"name": "Draft", "folders": []object{}, "revision": moved["revision"]})
	if got := a.get(ext); !reflect.DeepEqual(got, start) || got["start_ms"] != float64(123) || got["media_root_id"] != float64(1) {
		t.Fatal(got)
	}
	if cards := a.cards(); cards[0]["video_count"] != float64(0) || cards[1]["video_count"] != float64(4) || a.get("jobs")["total"] != float64(0) {
		t.Fatal(cards)
	}
	a.checkVideos("library=1", 0)
	a.checkVideos("library=1&root=1", 2, 6, 1)
	a.checkVideos("library=2&root=1", 4, 2, 6, 3, 1)
	a.checkVideos("library=3&root=1", 4, 6, 4, 5, 1)
	a.checkVideos("root=1", 2, 6, 1)
	video["library_id"] = float64(2)
	if v := a.get("videos/1"); !reflect.DeepEqual(v, video) || !bytes.Equal(original, a.request("GET", "videos/1/file", nil, 200).Body.Bytes()) {
		t.Fatal(v)
	}
	a.request("POST", "playback/sessions", object{"video_id": 1, "source_version": video["source_version"], "direct": true}, 201)
	a.call("PATCH", "libraries/2", object{"folders": []object{{"id": 2}}})
	if sessions := decodeResponse[[]object](t, a.request("GET", "playback/sessions", nil, 200)); len(sessions) != 0 {
		t.Fatal(sessions)
	}
	a.checkVideos("root=1", 0)
	a.checkVideos("library=2&root=1", 2, 2, 3)
	a.checkVideos("", 4, 2, 4, 3, 5)
	for _, path := range []string{ext, "videos/1", "videos/1/file", "videos/1/thumbnail", "roots/1/browse"} {
		a.request("GET", path, nil, 404)
	}
	a.request("PATCH", "videos/1", object{"title": "Lost"}, 404)
	if tags := decodeResponse[[]object](t, a.request("GET", "tags", nil, 200)); len(tags) != 0 {
		t.Fatal(tags)
	}
	a.call("DELETE", "libraries/2", nil)
	a.checkVideos("", 2, 4, 5)
	if a.get("summary")["videos"] != float64(2) || len(a.roots()) != 2 {
		t.Fatal(a.get("summary"))
	}
	for _, path := range a.paths[:2] {
		if data, err := os.ReadFile(filepath.Join(path, "events", "same.mp4")); err != nil || len(data) == 0 {
			t.Fatal("original changed", err)
		}
	}
	saved := a.call("PATCH", "libraries/1", object{"folders": []object{folder(1, ""), folder(2, "")}})
	a.checkVideos("library=1", 0)
	a.request("GET", "videos/1", nil, 404)
	for _, item := range saved["folders"].([]any) {
		root := item.(object)
		if root["last_scanned_at"] != nil || root["external_playback_prefix"] != nil || root["id"].(float64) <= 4 {
			t.Fatal(root)
		}
	}
}

func (a *libraryAPI) seedMarkerThumbnail(marker int) string {
	a.Helper()
	name, err := imagefile.Write(a.app.markerThumbs, []byte("marker image"), "jpeg")
	if err != nil {
		a.Fatal(err)
	}
	a.execSQL("INSERT INTO marker_thumbnails(marker_id,generated_at,path) VALUES(?,1,?)", marker, name)
	return filepath.Join(a.app.markerThumbs, name)
}

func TestRemovalDeletesOwnedRecordsAndThumbnails(t *testing.T) {
	for _, action := range []string{"remove folder", "delete library"} {
		t.Run(action, func(t *testing.T) {
			a := seededLibrary(t)
			a.moveFolder(3, 3, 1)
			a.call("PATCH", "videos/1", object{"tags": []string{"Shared", "Only here"}})
			a.call("PATCH", "videos/2", object{"tags": []string{"Shared"}})
			for _, video := range []int64{1, 2, 4} {
				if err := a.app.queue.UploadThumbnail(video, []byte("image"), "jpeg", 1, 1); err != nil {
					t.Fatal(err)
				}
			}
			for _, marker := range []int{1, 2, 4, 5} {
				a.seedMarkerThumbnail(marker)
			}
			// A missing video without its own thumbnail can still have a marker image.
			added := a.call("POST", "videos/6/markers", object{"position_ms": 1000})
			a.seedMarkerThumbnail(int(added["id"].(float64)))
			a.execSQL("INSERT INTO media_streams(media_file_id,stream_index,type,codec) VALUES(1,0,'video','h264')")
			a.execSQL("UPDATE media_files SET status='missing' WHERE id=6")
			a.call("POST", "scan-runs", object{"root_id": 1})
			a.execSQL("UPDATE media_files SET last_seen_scan_id=(SELECT id FROM scan_runs WHERE media_root_id=1) WHERE id=1")
			a.call("POST", "videos/1/markers", object{"position_ms": 1000, "generate_thumbnail": true})
			a.call("POST", "videos/1/thumbnail", object{"position_ms": 100})
			original := a.request("GET", "videos/1/file", nil, 200).Body.Bytes()
			wantImages := 1
			if action == "remove folder" {
				a.call("PATCH", "libraries/1", object{"folders": []object{{"id": 3}}})
				a.checkVideos("library=1", 2, 4, 5)
				a.request("GET", "videos/4/thumbnail", nil, 200)
				a.request("GET", "videos/4/markers/4/thumbnail", nil, 200)
				wantImages++
			} else {
				a.call("DELETE", "libraries/1", nil)
				a.request("GET", "libraries/1", nil, 404)
				a.checkVideos("", 2, 2, 3)
			}
			for table, want := range map[string]int{
				"media_roots WHERE id=1": 0, "media_files WHERE media_root_id=1": 0, "media_streams": 0,
				"videos WHERE id IN (1,6)": 0, "markers WHERE video_id=1": 0, "tags": 1, "video_tags": 1,
				"scan_runs": 0, "jobs": 0, "thumbnails": wantImages, "marker_thumbnails": wantImages,
			} {
				var got int
				if err := a.app.db.QueryRow("SELECT count(*) FROM " + table).Scan(&got); err != nil || got != want {
					t.Errorf("%s: got %d, want %d, error %v", table, got, want, err)
				}
			}
			for _, dir := range []string{a.app.thumbs, a.app.markerThumbs} {
				if files, err := os.ReadDir(dir); err != nil || len(files) != wantImages {
					t.Fatal(dir, files, err)
				}
			}
			if tags := a.get("videos/2")["tags"]; !reflect.DeepEqual(tags, []any{"Shared"}) {
				t.Fatal(tags)
			}
			a.request("GET", "videos/2/thumbnail", nil, 200)
			a.request("GET", "videos/2/markers/2/thumbnail", nil, 200)
			a.request("GET", "videos/1/thumbnail", nil, 404)
			a.request("GET", "videos/1/markers/1/thumbnail", nil, 404)
			if data, err := os.ReadFile(filepath.Join(a.paths[0], "events", "same.mp4")); err != nil || !bytes.Equal(data, original) {
				t.Fatal("original video changed", err)
			}
		})
	}
}

func TestMissingScanAndDisableKeepRecordsAndThumbnails(t *testing.T) {
	a := seededLibrary(t)
	if err := a.app.queue.UploadThumbnail(1, []byte("image"), "jpeg", 1, 1); err != nil {
		t.Fatal(err)
	}
	a.seedMarkerThumbnail(1)
	video := a.call("PATCH", "videos/1", object{"title": "Winter", "tags": []string{"Travel"}})
	path := filepath.Join(a.paths[0], "events", "same.mp4")
	if err := os.Rename(path, path+".offline"); err != nil {
		t.Fatal(err)
	}
	a.call("POST", "scan-runs", object{"root_id": 1})
	a.call("PATCH", "settings", object{"queue.paused": false})
	a.waitForJobs()
	for _, enabled := range []bool{true, false} {
		if !enabled {
			a.call("PATCH", "libraries/1", object{"folders": []object{{"id": 1, "enabled": false}}})
		}
		got := a.get("videos/1")
		if got["status"] != "missing" || got["enabled"] != enabled {
			t.Fatal(got)
		}
		for _, key := range []string{"id", "title", "tags", "is_favorite", "markers", "thumbnail_url"} {
			if !reflect.DeepEqual(got[key], video[key]) {
				t.Fatalf("%s changed: %v", key, got[key])
			}
		}
		a.request("GET", "videos/1/thumbnail", nil, 200)
		a.request("GET", "videos/1/markers/1/thumbnail", nil, 200)
	}
}

func TestRejectedEditRestoresFolderAndQueuedWork(t *testing.T) {
	a := seededLibrary(t)
	if err := a.app.queue.UploadThumbnail(1, []byte("original"), "jpeg", 1, 1); err != nil {
		t.Fatal(err)
	}
	a.seedMarkerThumbnail(1)
	a.call("POST", "scan-runs", object{"root_id": 1})
	before := a.get("libraries/1")
	// Omitting folder 1 stages its removal. A conflict with another library
	// must roll back both membership and cancellation of its queued scan.
	a.request("PATCH", "libraries/1", object{"name": "Lost", "folders": []object{folder(2, "")}}, 400)
	if after := a.get("libraries/1"); !reflect.DeepEqual(before, after) {
		t.Fatal(after)
	}
	if jobs := a.get("jobs?type=scan&status=queued"); jobs["total"] != float64(1) {
		t.Fatal(jobs)
	}
	if got := a.request("GET", "videos/1/thumbnail", nil, 200).Body.String(); got != "original" {
		t.Fatal(got)
	}
	if got := a.request("GET", "videos/1/markers/1/thumbnail", nil, 200).Body.String(); got != "marker image" {
		t.Fatal(got)
	}
	a.checkVideos("library=1", 2, 6, 1)
}

func TestCombinedLibraryFilters(t *testing.T) {
	a := seededLibrary(t)
	a.checkVideos("library=2&root=3", 4, 2, 4, 3, 5)
	a.checkVideos("library=2&library=1&library=1&root=1&root=2&root=3&root=3", 6, 2, 6, 4, 3, 5, 1)
	const bookmark = "library=3&library=1&root=1&root=2&q=spotlight&favorite=1&sort=duration&order=desc&limit=1"
	a.checkVideos(bookmark, 3, 2)
	a.checkVideos(bookmark+"&offset=1", 3, 4)
	a.checkVideos(bookmark+"&offset=2", 3, 1)
	a.checkVideos(bookmark+"&offset=3", 3)
	a.checkVideos("library=200&root=1", 2, 6, 1)
	a.checkVideos("library=2&root=999", 2, 2, 3)
	a.checkVideos("library=200&root=999", 0)
	for _, bad := range []string{"", "-1", "+1", "0", "abc", "2.5", "1,2", "%zz", "9223372036854775808"} {
		a.request("GET", "videos?library=1&library="+bad+"&root=1", nil, 400)
		a.request("GET", "videos?library=1&root=1&root="+bad, nil, 400)
	}
	a.execSQL("UPDATE media_files SET status='missing' WHERE id=1")
	a.call("PATCH", "libraries/2", object{"folders": []object{{"id": 2, "enabled": false}}})
	a.checkVideos("library=1&library=2", 4, 2, 6, 3, 1)
	a.checkVideos("library=1&library=2&available=1", 1, 6)
	a.checkVideos("library=1&root=2&status=missing", 1, 1)
	a.checkVideos("library=2&root=1&available=1", 1, 6)
	if cards := a.cards(); cards[0]["video_count"] != float64(2) || cards[1]["video_count"] != float64(2) {
		t.Fatal(cards)
	}
	if err := os.Rename(a.paths[0], a.paths[0]+"-offline"); err != nil {
		t.Fatal(err)
	}
	a.checkVideos("library=1", 2, 6, 1)
	a.checkVideos("library=1&available=1", 0)
	a.request("POST", "scan-runs", object{"library_id": 1}, 400)
	if root := a.roots()[0]; root["missing"] != float64(1) || root["available"] != false {
		t.Fatal(root)
	}
}
