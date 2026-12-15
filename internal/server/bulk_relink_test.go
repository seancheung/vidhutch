package server

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

const bulkRelinkPath = "libraries/1/relink"

func seedRelinkPairs(t *testing.T) *libraryAPI {
	t.Helper()
	a := seededLibrary(t)
	a.moveFolder(2, 2, 1)
	for old, target := range map[int]int{1: 2, 6: 3} {
		a.execSQL(`UPDATE media_files SET status='missing', (size_bytes,duration_ms,width,height)=
			(SELECT size_bytes,duration_ms,width,height FROM media_files WHERE id=?) WHERE id=?`, target, old)
	}
	return a
}

func (a *libraryAPI) relinkSelection() []object {
	a.Helper()
	items := a.get(bulkRelinkPath)["items"].([]any)
	var pairs []object
	for _, row := range items {
		item := row.(object)
		if item["target"] != nil {
			pairs = append(pairs, object{
				"id": item["id"], "target": item["target"], "title": "old",
				"revision": item["revision"], "targetRevision": item["target_revision"],
				"version": item["version"], "targetVersion": item["target_version"],
			})
		}
	}
	return pairs
}

func TestBulkRelinkSelection(t *testing.T) {
	a := seedRelinkPairs(t)
	a.call("PATCH", "videos/6", object{"tags": []string{"Old", "Shared"}, "favorite": false})
	a.call("PATCH", "videos/3", object{"tags": []string{"New", "Shared"}, "favorite": true})
	a.seedMarkerThumbnail(3)
	a.request("GET", "libraries/99/relink", nil, 404)
	a.request("GET", bulkRelinkPath+"?root=1", nil, 400)
	items := a.get(bulkRelinkPath)["items"].([]any)
	if len(items) != 2 {
		t.Fatal(items)
	}
	row := items[0].(object)
	if row["id"] != float64(6) || row["target"] != float64(3) || row["ambiguous"] != false ||
		row["relative_path"] != "events/different.mkv" || row["target_path"] != "other.mp4" {
		t.Fatal(items)
	}
	pairs := a.relinkSelection()
	pairs[0]["title"] = "new"
	single := object{"pairs": pairs[:1]}
	a.request("POST", bulkRelinkPath, object{"pairs": []object{}}, 400)
	a.request("POST", bulkRelinkPath, object{"pairs": []object{pairs[0], pairs[0]}}, 400)
	a.request("POST", bulkRelinkPath+"?root=2", single, 400)
	a.request("POST", "libraries/3/relink", single, 409)
	if got := a.call("POST", bulkRelinkPath, single); got["relinked"] != float64(1) {
		t.Fatal(got)
	}
	a.checkVideos("status=missing", 1, 1)
	merged := a.get("videos/6")
	if merged["title"] != "Gamma" || merged["is_favorite"] != true || merged["status"] != "ready" ||
		!slices.Equal(merged["tags"].([]any), []any{"New", "Old", "Shared"}) || len(merged["markers"].([]any)) != 1 {
		t.Fatal(merged)
	}
	a.request("GET", "videos/6/markers/3/thumbnail", nil, 200)
	a.request("GET", "videos/3", nil, 404)
	a.request("GET", "videos/2", nil, 200)
}

func TestBulkRelinkRejectsAmbiguousAndStalePairs(t *testing.T) {
	a := seedRelinkPairs(t)
	payload := object{"pairs": a.relinkSelection()}
	// An identical candidate in a different library does not introduce ambiguity.
	a.execSQL(`UPDATE media_files SET (size_bytes,duration_ms,width,height)=
		(SELECT size_bytes,duration_ms,width,height FROM media_files WHERE id=2) WHERE id=4`)
	if len(a.relinkSelection()) != 2 {
		t.Fatal("candidate crossed library boundary")
	}
	a.moveFolder(3, 3, 1)
	for _, status := range []string{"ready", "missing"} {
		a.execSQL("UPDATE media_files SET status=? WHERE id=4", status)
		// Both one-to-many and many-to-one matches require a manual choice.
		items := a.get(bulkRelinkPath)["items"].([]any)
		if len(a.relinkSelection()) != 1 || items[1].(object)["ambiguous"] != true {
			t.Fatal(items)
		}
		a.request("POST", bulkRelinkPath, payload, 409)
	}
	a.moveFolder(3, 1, 3)
	a.call("PATCH", "libraries/1", object{"ignore_patterns": []string{"other.mp4"}})
	items := a.get(bulkRelinkPath)["items"].([]any)
	if len(a.relinkSelection()) != 1 || items[1].(object)["ambiguous"] != false {
		t.Fatal(items)
	}
	a.request("POST", bulkRelinkPath, payload, 409)
	a.call("PATCH", "libraries/1", object{"ignore_patterns": []string{}})
	if err := os.WriteFile(filepath.Join(a.paths[1], "other.mp4"), []byte("changed"), 0644); err != nil {
		t.Fatal(err)
	}
	a.request("POST", bulkRelinkPath, payload, 409)
	a.checkVideos("library=1&status=missing", 2, 6, 1)
}

func TestBulkRelinkAtomic(t *testing.T) {
	a := seedRelinkPairs(t)
	for _, video := range []int64{3, 6} {
		if err := a.app.queue.UploadThumbnail(video, []byte("image"), "jpeg", 1, 1); err != nil {
			t.Fatal(err)
		}
	}
	pairs := a.relinkSelection()
	a.call("PATCH", "videos/2", object{"title": "Edited after preview"})
	a.request("POST", bulkRelinkPath, object{"pairs": pairs}, 409)
	// The first pair and its thumbnail were rolled back when the second failed.
	a.checkVideos("status=missing", 2, 6, 1)
	a.request("GET", "videos/3/thumbnail", nil, 200)
	a.request("GET", "videos/6/thumbnail", nil, 200)
	if got := a.call("POST", bulkRelinkPath, object{"pairs": a.relinkSelection()}); got["relinked"] != float64(2) {
		t.Fatal(got)
	}
	a.checkVideos("status=missing", 0)
	if video := a.get("videos/1"); video["title"] != "Zulu" || len(video["markers"].([]any)) != 3 {
		t.Fatal(video)
	}
	if files, err := os.ReadDir(a.app.thumbs); err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
}
