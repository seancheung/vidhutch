package server

import "testing"

func TestMarkedVideoFilter(t *testing.T) {
	a := seededLibrary(t)
	// Video 1 has two markers, neither of which has a thumbnail.
	a.checkVideos("marked=0", 6, 2, 6, 4, 3, 5, 1)
	a.checkVideos("marked=1", 4, 2, 4, 3, 1)
	a.checkVideos("marked=1&limit=2&offset=2", 4, 3, 1)
	a.checkVideos("marked=1&limit=2&offset=4", 4)
	a.checkVideos("marked=1&library=1&root=2&favorite=1", 2, 2, 1)
	a.checkVideos("marked=1&fields=path&q=events", 2, 2, 1)
	a.checkVideos("marked=1&fields=markers&q=again", 1, 1)

	a.execSQL("UPDATE media_files SET status='missing' WHERE id=2")
	a.checkVideos("marked=1", 4, 2, 4, 3, 1)
	a.checkVideos("marked=1&available=1", 3, 4, 3, 1)

	a.changeMarker("DELETE", "videos/1/markers/1", nil, 200)
	a.checkVideos("marked=1&root=1", 1, 1)
	a.changeMarker("DELETE", "videos/1/markers/5", nil, 200)
	a.checkVideos("marked=1&root=1", 0)
	a.call("POST", "videos/6/markers", object{"position_ms": 100})
	a.checkVideos("marked=1&root=1", 1, 6)
}
