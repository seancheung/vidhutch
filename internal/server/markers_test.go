package server

import (
	"net/url"
	"slices"
	"testing"
)

func TestBrowseMarkers(t *testing.T) {
	a := seededLibrary(t)
	a.execSQL("UPDATE markers SET created_at=1")
	a.seedMarkerThumbnail(5)
	check := func(query string, total int, want ...int) {
		t.Helper()
		page := a.get("markers?" + query)
		var ids []int
		for _, row := range page["items"].([]any) {
			ids = append(ids, int(row.(object)["id"].(float64)))
		}
		if page["total"] != float64(total) || !slices.Equal(ids, want) {
			t.Fatal(query, page)
		}
	}
	check("", 5, 5, 4, 3, 2, 1)
	check("sort=added&order=asc&limit=2&offset=1", 5, 2, 3)
	check("sort=name&order=asc&root=1&library=1&root=2", 4, 1, 2, 3, 5)
	check("sort=video&order=asc", 5, 2, 4, 3, 5, 1)
	check("sort=video&order=desc", 5, 5, 1, 3, 4, 2)
	check("sort=position&order=asc&library=1", 2, 5, 1)
	check("q=spot+ZULU", 2, 5, 1)
	check("q="+url.QueryEscape(`"Spotlight again"`), 1, 5)
	check("q=again&root=2", 0)
	check("q=spot+again", 1, 5)
	check("q=%25_", 0)
	a.execSQL("UPDATE media_files SET status='missing' WHERE id=1")
	item := a.get("markers?q=again")["items"].([]any)[0].(object)
	if item["title"] != "Zulu" || item["video_id"] != float64(1) || item["position_ms"] != float64(42) ||
		item["thumbnail_url"] != "/api/videos/1/markers/5/thumbnail?v=1" || item["status"] != "missing" || item["library_name"] != "home" {
		t.Fatal(item)
	}
	for _, query := range []string{"root=01", "library=1&library=0", "sort=unknown", "order=x", "root=%zz"} {
		a.request("GET", "markers?"+query, nil, 400)
	}
}
