package server

import (
	"os"
	"slices"
	"testing"
)

func TestRelinkCandidates(t *testing.T) {
	a := seededLibrary(t)
	const endpoint = "videos/1/relink-candidates"
	a.request("GET", endpoint, nil, 404)
	a.execSQL("UPDATE media_files SET status='missing' WHERE id=1")
	a.call("POST", "roots/2/move", object{"from_library_id": 2, "library_id": 1})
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
