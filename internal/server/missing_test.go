package server

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestDeleteMissingVideo(t *testing.T) {
	a := seededLibrary(t)
	original := a.request("GET", "videos/1/file", nil, 200).Body.Bytes()
	a.call("PATCH", "videos/1", object{"tags": []string{"Shared", "Only here"}})
	a.call("PATCH", "videos/6", object{"tags": []string{"Shared"}})
	if err := a.app.queue.UploadThumbnail(1, []byte("image"), "jpeg", 1, 1); err != nil {
		t.Fatal(err)
	}
	a.seedMarkerThumbnail(1)
	a.seedMarkerThumbnail(5)
	a.execSQL("INSERT INTO media_streams(media_file_id,stream_index,type,codec) VALUES(1,0,'video','h264')")
	a.call("POST", "videos/1/thumbnail", object{"position_ms": 100})
	a.execSQL("UPDATE media_files SET status='missing' WHERE media_root_id=1")
	video := a.get("videos/1")
	confirm := object{"revision": video["updated_at"], "version": video["source_version"]}
	a.request("DELETE", "videos/1", nil, 400)
	a.request("DELETE", "videos/1", object{"revision": video["updated_at"], "version": "stale"}, 409)
	a.request("DELETE", "videos/1", object{"revision": 1, "version": video["source_version"]}, 409)
	a.execSQL("UPDATE media_files SET status='ready' WHERE id=1")
	a.request("DELETE", "videos/1", confirm, 409)
	a.execSQL("UPDATE media_files SET status='missing' WHERE id=1")
	a.checkVideos("status=missing", 2, 6, 1)
	a.request("GET", "videos/1/thumbnail", nil, 200)
	a.request("GET", "videos/1/markers/1/thumbnail", nil, 200)

	if got := a.call("DELETE", "videos/1", confirm); got["deleted"] != float64(1) {
		t.Fatal(got)
	}
	a.checkVideos("status=missing", 1, 6)
	a.request("GET", "videos/1", nil, 404)
	for table, want := range map[string]int{
		"media_files WHERE id=1": 0, "media_streams": 0, "markers WHERE video_id=1": 0,
		"jobs": 0, "tags": 1, "video_tags": 1, "thumbnails": 0, "marker_thumbnails": 0,
	} {
		var got int
		if err := a.app.db.QueryRow("SELECT count(*) FROM " + table).Scan(&got); err != nil || got != want {
			t.Errorf("%s: got %d, want %d, error %v", table, got, want, err)
		}
	}
	for _, dir := range []string{a.app.thumbs, a.app.markerThumbs} {
		if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
			t.Fatal(dir, files, err)
		}
	}
	if data, err := os.ReadFile(filepath.Join(a.paths[0], "events", "same.mp4")); err != nil || !bytes.Equal(data, original) {
		t.Fatal("original video changed", err)
	}
}

func TestClearMissingVideosByLibrary(t *testing.T) {
	a := seededLibrary(t)
	a.moveFolder(3, 3, 1)
	a.seedMarkerThumbnail(2)
	path := a.seedMarkerThumbnail(4)
	a.execSQL("UPDATE media_files SET status='missing' WHERE id IN (1,2,4,5)")
	// A relinked video can leave its old missing path unowned.
	a.execSQL("DELETE FROM videos WHERE id=5")
	library := a.get("libraries/1")
	folders := library["folders"].([]any)
	count := folders[0].(object)["missing"].(float64) + folders[1].(object)["missing"].(float64)
	if count != 2 {
		t.Fatal(folders)
	}
	const endpoint = "libraries/1/missing"
	confirm := a.get(endpoint)
	if confirm["count"] != count || confirm["revision"] != library["updated_at"] {
		t.Fatal(confirm)
	}
	a.request("GET", "libraries/99/missing", nil, 404)
	a.request("GET", endpoint+"?root=1", nil, 400)
	a.request("DELETE", endpoint, object{"revision": library["updated_at"]}, 400)
	a.request("DELETE", endpoint, object{"revision": library["updated_at"], "count": count}, 400)
	a.request("DELETE", endpoint+"?root=1", confirm, 400)
	a.request("DELETE", endpoint, object{"revision": 1, "count": count, "token": confirm["token"]}, 409)
	a.request("DELETE", endpoint, object{"revision": confirm["revision"], "count": 1, "token": confirm["token"]}, 409)
	a.execSQL("UPDATE media_files SET status='ready' WHERE id=1")
	a.request("DELETE", endpoint, confirm, 409)
	a.request("GET", "videos/4/markers/4/thumbnail", nil, 200)
	a.execSQL("UPDATE media_files SET status='missing' WHERE id=1")
	if got := a.call("DELETE", endpoint, confirm); got["deleted"] != count {
		t.Fatal(got)
	}
	a.checkVideos("library=1", 1, 6)
	a.checkVideos("status=missing", 1, 2)
	a.request("GET", "videos/2/markers/2/thumbnail", nil, 200)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("expected marker image removal", err)
	}
	if got := a.get("libraries/1"); got["folder_count"] != float64(2) || got["video_count"] != float64(1) {
		t.Fatal(got)
	}
}

func TestClearMissingRejectsChangedSelection(t *testing.T) {
	a := seededLibrary(t)
	const endpoint = "libraries/1/missing"
	a.execSQL("UPDATE media_files SET status='missing' WHERE id=6")
	confirm := a.get(endpoint)
	if confirm["count"] != float64(1) {
		t.Fatal(confirm)
	}
	checkConflict := func() {
		t.Helper()
		current := a.get(endpoint)
		if current["count"] != confirm["count"] || current["revision"] != confirm["revision"] ||
			current["token"] == confirm["token"] {
			t.Fatalf("before: %v, after: %v", confirm, current)
		}
		a.request("DELETE", endpoint, confirm, 409)
		a.checkVideos("status=missing", 1, 1)
		a.request("GET", "videos/1/markers/1/thumbnail", nil, 200)
		confirm = current
	}

	// A scan restores video 6 and marks video 1 missing. The count is unchanged.
	a.seedMarkerThumbnail(1)
	a.execSQL("UPDATE media_files SET status='ready' WHERE id=6")
	a.execSQL("UPDATE media_files SET status='missing' WHERE id=1")
	checkConflict()
	a.changeMarker("PATCH", "videos/1/markers/1", object{"name": "Edited while confirming"}, 200)
	checkConflict()
	a.call("PATCH", "videos/1", object{"title": "Changed while confirming"})
	checkConflict()
	a.execSQL("UPDATE media_files SET source_version='replacement' WHERE id=1")
	checkConflict()

	// Unrelated edits must not prevent a freshly confirmed deletion.
	a.call("PATCH", "videos/6", object{"title": "Unrelated"})
	a.call("DELETE", endpoint, confirm)
	a.request("GET", "videos/1", nil, 404)
	a.request("GET", "videos/6", nil, 200)
}
