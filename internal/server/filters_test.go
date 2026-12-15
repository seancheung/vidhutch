package server

import (
	"fmt"
	"net/url"
	"testing"
	"time"
)

func TestAdvancedFilters(t *testing.T) {
	a := seededLibrary(t)
	a.execSQL("UPDATE media_files SET width=height WHERE id=2")
	a.execSQL("UPDATE media_files SET width=320 WHERE id=1")
	a.execSQL("UPDATE videos SET created_at=?,updated_at=? WHERE id=2", time.Now().UnixMilli(), time.Now().UnixMilli())
	a.execSQL("INSERT INTO media_streams(media_file_id,stream_index,type,codec) VALUES(2,1,'video','hevc'),(1,1,'audio','aac')")
	a.execSQL("INSERT INTO thumbnails(video_id,path,width,height,size_bytes,source_version,generated_at) SELECT 1,'poster.jpg',100,100,100,source_version,1 FROM media_files WHERE id=1")
	a.call("PATCH", "videos/1", object{"title": "Zulu edited", "tags": []string{"Film", "50%_off"}})
	a.call("PATCH", "videos/2", object{"tags": []string{"Film festival", "50%_off"}})
	a.call("PATCH", "videos/3", object{"tags": []string{"FILM"}})
	a.checkVideos("min_seconds=183.251&max_seconds=220", 2, 4, 1)
	a.checkVideos("min_mb=0.000012&max_mb=0.000024", 2, 5, 1)
	a.checkVideos("added_days=7&favorite=1&codec=HEVC", 1, 2)
	a.checkVideos("codec=aac", 0)
	a.checkVideos("orientation=square", 1, 2)
	a.checkVideos("orientation=portrait&edited=1&thumbnail=1", 1, 1)
	a.checkVideos("orientation=landscape&tagged=0&thumbnail=0&edited=0", 2, 6, 4)
	a.checkVideos("tag=film&tag=50%25_off", 1, 1)
	a.checkVideos("tag=film&tag=50%25_off&tag_mode=any&limit=2&offset=1", 3, 3, 1)
	a.checkVideos("tag=film&exclude_tag=50%25_off", 1, 3)
	a.checkVideos("tag=film&exclude_tag=FILM", 0)
	a.checkVideos("tag=film+festival&library=2&marked=1&q=Alpha", 1, 2)
	codecs := decodeResponse[[]object](t, a.request("GET", "video-codecs", nil, 200))
	if len(codecs) != 1 || codecs[0]["codec"] != "hevc" {
		t.Fatal(codecs)
	}
	for _, bad := range []string{"tag=", "tag_mode=none", "orientation=other", "min_mb=-1", "max_mb=1&min_mb=2", "max_seconds=NaN", "min_seconds=1&min_seconds=2", "added_days=0", "edited=3", "thumbnail=on", "codec="} {
		a.request("GET", "videos?"+bad, nil, 400)
	}
}

func TestSmartCollections(t *testing.T) {
	a := seededLibrary(t)
	a.call("PATCH", "videos/1", object{"tags": []string{"Travel", "Tour"}})
	raw := "tag=TRAVEL&tag=Tour&sort=duration&order=desc&root=1&root=2"
	item := a.call("POST", "collections", object{"name": " Trips ", "query": raw})
	if item["name"] != "Trips" {
		t.Fatal(item)
	}
	a.request("POST", "collections", object{"name": "trips", "query": raw}, 400)
	for _, bad := range []string{"page=2", "root=-1", "sort=bad", "offset=30", "relink=1", "min_seconds=5&max_seconds=2", "q=%", "tagged=99"} {
		a.request("POST", "collections", object{"name": "invalid", "query": bad}, 400)
	}
	saved := func() object {
		return decodeResponse[[]object](t, a.request("GET", "collections", nil, 200))[0]
	}
	a.checkVideos(saved()["query"].(string), 1, 1)
	a.call("PATCH", "videos/2", object{"tags": []string{"Travel", "Tour"}})
	a.checkVideos(saved()["query"].(string), 2, 2, 1)
	tags := decodeResponse[[]object](t, a.request("GET", "tags", nil, 200))
	var travel, tour string
	for _, tag := range tags {
		if tag["name"] == "Travel" {
			travel = fmt.Sprint(tag["id"])
		} else {
			tour = fmt.Sprint(tag["id"])
		}
	}
	a.call("PATCH", "tags/"+travel, object{"name": "Voyage"})
	a.checkVideos(saved()["query"].(string), 2, 2, 1)
	plan := a.get("tags/" + travel + "/merge?target=" + tour)
	a.call("POST", "tags/"+travel+"/merge", object{"target": number(tour), "token": plan["token"]})
	after := saved()
	q, err := url.ParseQuery(after["query"].(string))
	if err != nil || len(q["tag"]) != 1 || q.Get("tag") != "Tour" {
		t.Fatal(q, err)
	}
	a.request("PATCH", "collections/1", object{"name": "Test", "revision": item["revision"], "query": raw}, 409)
	updated := a.call("PATCH", "collections/1", object{"name": "Other", "revision": after["revision"], "query": "root=3&sort=size"})
	a.checkVideos(updated["query"].(string), 2, 5, 4)
	a.request("DELETE", "collections/1", object{"revision": after["revision"]}, 409)
	a.call("DELETE", "collections/1", object{"revision": updated["revision"]})
	if left := decodeResponse[[]object](t, a.request("GET", "collections", nil, 200)); len(left) != 0 {
		t.Fatal(left)
	}
	a.checkVideos("tag=Tour", 2, 2, 1)
}
