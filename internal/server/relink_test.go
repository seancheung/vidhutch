package server

import (
	"os"
	"slices"
	"testing"
)

func TestRelinkThumbnail(t *testing.T) {
	for _, tc := range []struct {
		name, mode, original, target, want string
		jobs                               int
	}{
		{"prefer original", "auto", "old", "new", "old", 0},
		{"use target", "auto", "", "new", "new", 0},
		{"missing image", "auto", "missing", "new", "new", 0},
		{"generate", "auto", "", "", "", 1},
		{"manual", "manual", "", "", "", 0},
		{"disabled", "disabled", "", "", "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := seededLibrary(t)
			for i, data := range []string{tc.original, tc.target} {
				if data == "" {
					continue
				}
				if err := a.app.queue.UploadThumbnail(int64(i+1), []byte(data), "jpeg", 1, 1); err != nil {
					t.Fatal(err)
				}
				if data == "missing" {
					var path string
					if err := a.app.db.QueryRow("SELECT path FROM thumbnails WHERE video_id=1").Scan(&path); err != nil {
						t.Fatal(err)
					}
					a.app.queue.RemoveThumbnail(path)
				}
			}
			a.execSQL("UPDATE media_libraries SET thumbnail_mode=? WHERE id=2", tc.mode)
			a.execSQL("UPDATE media_files SET status='missing' WHERE id=1")
			old, next := a.get("videos/1"), a.get("videos/2")
			merged := a.call("POST", "videos/1/relink", object{
				"target": 2, "title": "new", "revision": old["updated_at"], "targetRevision": next["updated_at"],
				"version": old["source_version"], "targetVersion": next["source_version"],
			})
			wantFiles := 0
			if tc.want != "" {
				wantFiles = 1
				if got := a.request("GET", "videos/1/thumbnail", nil, 200).Body.String(); got != tc.want {
					t.Fatalf("thumbnail %q, want %q", got, tc.want)
				}
			} else if merged["thumbnail_url"] != nil {
				t.Fatal(merged)
			}
			if jobs := a.get("jobs?type=thumbnail&status=queued"); jobs["total"] != float64(tc.jobs) {
				t.Fatal(jobs)
			}
			if files, err := os.ReadDir(a.app.thumbs); err != nil || len(files) != wantFiles {
				t.Fatal(files, err)
			}
		})
	}
}

func TestIndexedRelinkRechecksScanScope(t *testing.T) {
	a := seededLibrary(t)
	a.execSQL("UPDATE media_files SET status='missing' WHERE id=1")
	old, target := a.get("videos/1"), a.get("videos/2")
	merge := object{
		"target": 2, "title": "old", "revision": old["updated_at"], "targetRevision": target["updated_at"],
		"version": old["source_version"], "targetVersion": target["source_version"],
	}
	// Until the next scan, previously indexed files remain available for playback.
	a.call("PATCH", "libraries/2", object{"folders": []object{{"id": 2, "include_subfolders": false}}})
	a.checkVideos("root=2&available=1", 2, 2, 3)
	a.checkVideos("root=2&available=1&relink=1", 1, 3)
	a.request("POST", "videos/1/relink", merge, 409)
	a.checkVideos("status=missing", 1, 1)
	a.call("PATCH", "libraries/2", object{"folders": []object{{"id": 2, "include_subfolders": true}}})
	a.call("PATCH", "libraries/2", object{"ignore_patterns": []string{"**/events/"}})
	a.checkVideos("root=2&available=1", 2, 2, 3)
	a.checkVideos("root=2&available=1&relink=1&limit=1", 1, 3)
	a.request("POST", "videos/1/relink", merge, 409)
	a.checkVideos("status=missing", 1, 1)
	a.call("PATCH", "libraries/2", object{"ignore_patterns": []string{"oth?r.mp4"}})
	a.checkVideos("root=2&available=1&relink=1", 1, 2)
	a.call("POST", "videos/1/relink", merge)
}

func TestRelinkCandidates(t *testing.T) {
	a := seededLibrary(t)
	const endpoint = "videos/1/relink-candidates"
	a.request("GET", endpoint, nil, 404)
	a.execSQL("UPDATE media_files SET status='missing' WHERE id=1")
	a.moveFolder(2, 2, 1)
	// Even an exact match in a different library must not be suggested.
	a.execSQL("UPDATE media_files SET size_bytes=12,duration_ms=183251,width=1920,height=1080,modified_at=1")
	a.execSQL("UPDATE media_files SET modified_at=2 WHERE id=3")
	check := func(query string, total int, want ...int) {
		t.Helper()
		page := a.get(endpoint + query)
		var got []int
		for _, raw := range page["items"].([]any) {
			item := raw.(object)
			if item["available"] != true || item["library_id"] != float64(1) || item["status"] != "ready" {
				t.Fatal(item)
			}
			got = append(got, int(item["id"].(float64)))
		}
		if page["total"] != float64(total) || !slices.Equal(got, want) {
			t.Fatalf("got %v of %v, want %v of %d", got, page["total"], want, total)
		}
	}
	check("", 3, 6, 2, 3)
	check("?limit=1&offset=1", 3, 2)
	a.execSQL("UPDATE media_roots SET include_subfolders=0 WHERE id=2")
	check("", 2, 6, 3)
	a.execSQL("UPDATE media_roots SET include_subfolders=1 WHERE id=2")
	a.call("PATCH", "libraries/1", object{"ignore_patterns": []string{"events/same.*"}})
	check("?limit=1&offset=1", 2, 3)
	a.call("PATCH", "libraries/1", object{"ignore_patterns": []string{}})
	a.execSQL("UPDATE media_files SET modified_at=2 WHERE id=6")
	check("", 3, 2, 6, 3)
	a.execSQL("UPDATE media_files SET size_bytes=13 WHERE id=6")
	a.execSQL("UPDATE media_files SET duration_ms=183252 WHERE id=2")
	a.execSQL("UPDATE media_files SET height=720 WHERE id=3")
	check("", 0)
	a.execSQL("UPDATE media_files SET height=1080,status='pending' WHERE id=3")
	check("", 0)
	a.execSQL("UPDATE media_files SET status='ready' WHERE id=3")
	a.execSQL("UPDATE media_files SET duration_ms=NULL WHERE id=1")
	check("", 0)
	a.execSQL("UPDATE media_files SET duration_ms=183251 WHERE id=1")
	a.execSQL("UPDATE media_roots SET enabled=0 WHERE id=2")
	check("", 0)
	a.execSQL("UPDATE media_roots SET enabled=1 WHERE id=2")
	check("", 1, 3)
	if err := os.Rename(a.paths[1], a.paths[1]+"-offline"); err != nil {
		t.Fatal(err)
	}
	check("", 0)
	a.checkVideos("status=missing", 1, 1)
}
