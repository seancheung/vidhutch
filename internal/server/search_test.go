package server

import (
	"net/url"
	"testing"
)

func TestVideoSearchTermsAndPhrases(t *testing.T) {
	a := seededLibrary(t)
	a.call("PATCH", "videos/1", object{"title": "Trip abc 123 part 1"})
	a.call("PATCH", "videos/2", object{"title": "123 before ABC"})
	a.call("PATCH", "videos/3", object{"title": "xyz 123 and abc"})
	a.call("PATCH", "videos/4", object{"title": "abc xyz  123"})
	a.call("PATCH", "videos/5", object{"title": "abc only"})
	a.call("PATCH", "videos/6", object{"title": "123 only"})

	check := func(query string, want ...int) {
		t.Helper()
		a.checkVideos("fields=title&sort=size&q="+url.QueryEscape(query), len(want), want...)
	}
	check("abc 123", 1, 3, 4, 2)
	check("  123   abc  ", 1, 3, 4, 2)
	check(`"abc 123"`, 1)
	check(`abc "xyz 123"`, 3)
	check(`"xyz 123" ABC`, 3)
	check(`"abc" "xyz  123"`, 4)
	check(`abc "xyz 123`, 3)
	check(`abc "" 123`, 1, 3, 4, 2)
	check(`"" "  "`, 1, 5, 3, 6, 4, 2)
	check(`abc 123 missing`)
	a.checkVideos("q=abc+123&fields=title&sort=size&limit=2&offset=1", 4, 3, 4)
}

func TestVideoSearchAcrossFields(t *testing.T) {
	a := seededLibrary(t)
	a.call("PATCH", "videos/1", object{"tags": []string{"Summer trip", "50%_off"}})
	a.call("POST", "videos/1/markers", object{"name": "夜景", "position_ms": 500})

	q := "q=" + url.QueryEscape(`Zulu "summer trip" 夜景 home\events`)
	a.checkVideos(q, 1, 1)
	a.checkVideos(q+"&fields=title,tags,path", 0)
	a.checkVideos(q+"&fields=title,tags,markers", 0)
	a.checkVideos("q=trip+%25_&fields=tags", 1, 1)
	a.checkVideos("q="+url.QueryEscape(`夜景 "Spotlight again"`)+"&fields=markers", 1, 1)
	a.checkVideos("q="+url.QueryEscape(`"Zulu Summer"`), 0)
}

func TestVideoTagSearchPhrase(t *testing.T) {
	a := seededLibrary(t)
	a.call("PATCH", "videos/1", object{"tags": []string{`Summer "A&B" trip`}})
	a.call("PATCH", "videos/2", object{"tags": []string{"Summer", `"A&B"`, "trip"}})
	a.call("PATCH", "videos/3", object{"title": `Summer "A&B" trip`})
	a.call("PATCH", "videos/4", object{"tags": []string{"Summer A&B trip"}})
	query := "q=" + url.QueryEscape(`"Summer ""A&B"" trip"`)
	a.checkVideos(query+"&fields=tags", 1, 1)
	a.checkVideos(query+"&sort=size", 2, 1, 3)
}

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
