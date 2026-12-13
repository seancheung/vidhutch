package server

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestTagSuggestions(t *testing.T) {
	a := seededLibrary(t)
	names := []string{"A", "B", "C", "D", "E", "F", "Trip 1", "Trip 2", "Trip 3", "Trip 4", "Trip 5", "Trip 6"}
	a.call("PATCH", "videos/1", object{"tags": names})
	a.execSQL("INSERT INTO tags(name,created_at) VALUES('Trip 0',1)")
	for path, want := range map[string][]string{
		"tags":              names[:5],
		"tags?q=%20trip%20": names[6:11],
		"tags?limit=11":     names[:11],
	} {
		var got []string
		for _, item := range decodeResponse[[]object](t, a.request("GET", path, nil, 200)) {
			got = append(got, item["name"].(string))
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: got %v, want %v", path, got, want)
		}
	}
}

func TestTagManagementSearchAndPagination(t *testing.T) {
	a := seededLibrary(t)
	names := []string{"Other", "clip 00"}
	for i := 29; i > 0; i-- {
		names = append(names, fmt.Sprintf("Clip %02d", i))
	}
	a.call("PATCH", "videos/1", object{"tags": names})
	a.call("PATCH", "videos/2", object{"tags": []string{"CLIP 00"}})
	a.execSQL("INSERT INTO tags(name,created_at) VALUES('Clip Z%_unused',1)")
	if total := a.get("tags/manage")["total"]; total != float64(32) {
		t.Fatal(total)
	}
	const query = "tags/manage?q=LiP&limit=30"
	first, last := a.get(query), a.get(query+"&offset=30")
	items := first["items"].([]any)
	if first["total"] != float64(31) || last["total"] != float64(31) || len(items) != 30 {
		t.Fatal(first, last)
	}
	for i, item := range items {
		tag := item.(object)
		count := 1
		if i == 0 {
			count = 2
		}
		if tag["id"].(float64) <= 0 || strings.ToLower(tag["name"].(string)) != fmt.Sprintf("clip %02d", i) ||
			tag["video_count"] != float64(count) {
			t.Fatalf("item %d: %v", i, tag)
		}
	}
	unused := a.get("tags/manage?q=%25_")
	if unused["total"] != float64(1) || !reflect.DeepEqual(unused["items"], last["items"]) {
		t.Fatal(unused, last)
	}
	tag := unused["items"].([]any)[0].(object)
	if tag["name"] != "Clip Z%_unused" || tag["video_count"] != float64(0) {
		t.Fatal(tag)
	}
}

func TestTagManagementRenameAndDelete(t *testing.T) {
	a := seededLibrary(t)
	one := a.call("PATCH", "videos/1", object{"tags": []string{"Trip", "Keep"}})
	two := a.call("PATCH", "videos/2", object{"tags": []string{"Trip"}})
	other := a.call("PATCH", "videos/3", object{"tags": []string{"Keep"}})
	tag := a.get("tags/manage?q=trip")["items"].([]any)[0].(object)
	path := fmt.Sprintf("tags/%.0f", tag["id"])
	for _, name := range []any{nil, 1, "  ", "a\x00b", strings.Repeat("x", 4097)} {
		a.request("PATCH", path, object{"expected_name": "Trip", "name": name}, 400)
	}
	res := a.request("PATCH", path, object{"expected_name": "Trip", "name": "KEEP"}, 400)
	if decodeResponse[object](t, res)["code"] != "tag_exists" || !reflect.DeepEqual(one, a.get("videos/1")) {
		t.Fatal("duplicate name merged or modified a tag")
	}

	check := func(before object, tags ...any) object {
		t.Helper()
		video := fmt.Sprintf("videos/%.0f", before["id"])
		after := a.get(video)
		if after["updated_at"].(float64) <= before["updated_at"].(float64) {
			t.Fatal("unchanged video revision", after)
		}
		a.request("PATCH", video, object{"tags": before["tags"], "revision": before["updated_at"]}, 409)
		before["updated_at"], before["tags"] = after["updated_at"], append([]any{}, tags...)
		if !reflect.DeepEqual(before, after) {
			t.Fatal("unexpected video changes", before, after)
		}
		return after
	}
	a.request("PATCH", path, object{"expected_name": "Trip", "name": "TRIP"}, 200)
	one, two = check(one, "Keep", "TRIP"), check(two, "TRIP")
	for method, data := range map[string]object{
		"PATCH":  {"expected_name": "Trip", "name": "Lost"},
		"DELETE": {"expected_name": "Trip"},
	} {
		if got := decodeResponse[object](t, a.request(method, path, data, 409)); got["code"] != "conflict" {
			t.Fatal(got)
		}
	}
	a.request("PATCH", path, object{"expected_name": "TRIP", "name": "Journey"}, 200)
	a.checkVideos("q=trip", 0)
	a.checkVideos("q=journey", 2, 2, 1)
	one, two = check(one, "Journey", "Keep"), check(two, "Journey")
	a.request("DELETE", path, object{"expected_name": "Journey"}, 200)
	check(one, "Keep")
	check(two)
	if !reflect.DeepEqual(other, a.get("videos/3")) || a.get("tags/manage?q=journey")["total"] != float64(0) {
		t.Fatal("deletion changed an unrelated video or left the tag behind")
	}
	a.request("DELETE", path, object{"expected_name": "Journey"}, 404)
	a.request("PATCH", path, object{"expected_name": "Journey", "name": "Lost"}, 404)
}
