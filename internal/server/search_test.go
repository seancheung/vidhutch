package server

import "testing"

func TestVideoSearchFields(t *testing.T) {
	a := seededLibrary(t)
	a.call("PATCH", "videos/3", object{"title": "Same.mp4 export"})
	a.call("PATCH", "videos/4", object{"tags": []string{"From same.mp4", "SAME.mp4 %_"}})
	a.call("POST", "videos/6/markers", object{"name": "Review same.mp4", "position_ms": 250})

	const query = "q=%20sAMe.mp4%20&sort=size"
	a.checkVideos(query, 5, 1, 3, 6, 4, 2)
	a.checkVideos(query+"&fields=title,path,tags,markers", 5, 1, 3, 6, 4, 2)
	a.checkVideos(query+"&fields=title", 1, 3)
	a.checkVideos(query+"&fields=path", 2, 1, 2)
	a.checkVideos(query+"&fields=tags", 1, 4)
	a.checkVideos(query+"&fields=markers", 1, 6)
	a.checkVideos(query+"&fields=tags,markers,tags", 2, 6, 4)
	a.checkVideos(query+"&fields=path%2Ctitle", 3, 1, 3, 2)
	a.checkVideos("q=home/events/same&fields=path", 1, 1)
	a.checkVideos("q=home%5Cevents%5Csame.mp4&fields=path", 1, 1)
	a.checkVideos("q=home/events/same&fields=title,tags,markers", 0)
	a.checkVideos("q=%25_&fields=tags", 1, 4)
	a.checkVideos("q=%20&fields=markers", 6, 2, 6, 4, 5, 3, 1)

	const page = query + "&fields=title,path,markers&order=desc&root=1&library=2&favorite=1&status=ready&limit=1"
	a.checkVideos(page, 3, 2)
	a.checkVideos(page+"&offset=1", 3, 6)
	a.checkVideos(page+"&offset=2", 3, 1)
	a.checkVideos(page+"&offset=3", 3)
}

func TestVideoSearchRejectsInvalidFields(t *testing.T) {
	a := seededLibrary(t)
	for _, bad := range []string{"", "unknown", "title,", ",tags", "path,,tags", "title,marker", "title&fields=path", "title%29%20OR%201"} {
		a.request("GET", "videos?q=same&fields="+bad, nil, 400)
	}
	a.request("GET", "videos?fields=", nil, 400)
}
