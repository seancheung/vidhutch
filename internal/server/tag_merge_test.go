package server

import (
	"reflect"
	"testing"
)

func TestTagMerge(t *testing.T) {
	a := seededLibrary(t)
	a.execSQL("INSERT INTO tags(id,name,created_at) VALUES(1,'Source',1),(2,'Target',1),(3,'Other',1)")
	a.execSQL("INSERT INTO video_tags(video_id,tag_id) VALUES(1,1),(1,3),(2,1),(2,2),(3,2)")
	a.call("POST", "collections", object{"name": "Both", "query": "tag=source&tag=Target"})
	a.call("POST", "collections", object{"name": "Excluding", "query": "exclude_tag=SOURCE"})
	before := a.get("videos/1")
	both := a.get("videos/2")
	untouched := a.get("videos/3")
	if targets := a.get("tags/manage?exclude=1&q=r"); targets["total"] != float64(2) {
		t.Fatal(targets)
	}
	const path = "tags/1/merge"
	preview := a.get(path + "?target=2")
	if preview["source_name"] != "Source" || preview["target_name"] != "Target" ||
		preview["source_count"] != float64(2) || preview["target_count"] != float64(2) || preview["overlap"] != float64(1) {
		t.Fatal(preview)
	}
	payload := object{"target": 2, "token": preview["token"]}
	a.call("POST", path, payload)
	first, second := a.get("videos/1"), a.get("videos/2")
	if !reflect.DeepEqual(first["tags"], []any{"Other", "Target"}) ||
		!reflect.DeepEqual(second["tags"], []any{"Target"}) ||
		!reflect.DeepEqual(untouched, a.get("videos/3")) {
		t.Fatal(first, second)
	}
	for video, original := range map[string]object{"videos/1": before, "videos/2": both} {
		a.request("PATCH", video, object{"tags": original["tags"], "revision": original["updated_at"]}, 409)
	}
	views := decodeResponse[[]object](t, a.request("GET", "collections", nil, 200))
	if views[0]["query"] != "tag=Target" || views[1]["query"] != "exclude_tag=Target" {
		t.Fatal(views)
	}
	if a.get("tags/manage?q=Source")["total"] != float64(0) ||
		a.get("tags/manage?q=Target")["items"].([]any)[0].(object)["video_count"] != float64(3) {
		t.Fatal("incorrect merged tag counts")
	}
	a.request("POST", path, payload, 409)
}

func TestTagMergeRejectsStalePreview(t *testing.T) {
	a := seededLibrary(t)
	a.execSQL("INSERT INTO tags(id,name,created_at) VALUES(1,'Source',1),(2,'Target',1),(3,'Other',1)")
	a.execSQL("INSERT INTO video_tags(video_id,tag_id) VALUES(1,1),(2,2)")
	const path = "tags/1/merge"
	for _, query := range []string{"", "?target=0", "?target=1", "?target=2&target=3"} {
		a.request("GET", path+query, nil, 400)
	}
	a.request("GET", path+"?target=99", nil, 404)
	a.request("POST", path, object{"target": 2}, 400)
	token := a.get(path + "?target=2")["token"]
	payload := object{"target": 2, "token": token}
	a.request("POST", path, object{"target": 1, "token": token}, 400)
	a.request("POST", path, object{"target": 3, "token": token}, 409)
	a.execSQL("UPDATE video_tags SET video_id=3 WHERE tag_id=1")
	a.request("POST", path, payload, 409)
	payload["token"] = a.get(path + "?target=2")["token"]
	a.execSQL("UPDATE tags SET name='New target' WHERE id=2")
	a.request("POST", path, payload, 409)
	if !reflect.DeepEqual(a.get("videos/3")["tags"], []any{"Source"}) {
		t.Fatal("stale confirmation merged the tags")
	}
}
