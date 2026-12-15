package server

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

const bulkEditPath = "videos/bulk-edit"

func bulkSelection(videos ...object) []object {
	selection := make([]object, 0, len(videos))
	for _, v := range videos {
		selection = append(selection, object{"id": v["id"], "revision": v["updated_at"], "version": v["source_version"]})
	}
	return selection
}

func TestBulkEditTags(t *testing.T) {
	a := seededLibrary(t)
	one := a.call("PATCH", "videos/1", object{"tags": []string{"Trip", "50%_off", "First"}})
	two := a.call("PATCH", "videos/2", object{"tags": []string{"Second", "50XXoff"}})
	other := a.call("PATCH", "videos/3", object{"tags": []string{"Trip"}})
	check := func(before object, tags ...any) object {
		t.Helper()
		path := fmt.Sprintf("videos/%.0f", before["id"])
		after := a.get(path)
		if after["updated_at"].(float64) <= before["updated_at"].(float64) {
			t.Fatal("unchanged revision", after)
		}
		a.request("PATCH", path, object{"tags": []string{"stale"}, "revision": before["updated_at"]}, 409)
		before["updated_at"], before["tags"] = after["updated_at"], tags
		if !reflect.DeepEqual(before, after) {
			t.Fatal(before, after)
		}
		return after
	}
	edit := func(action string, count int, names ...string) {
		t.Helper()
		payload := object{"action": action, "videos": bulkSelection(one, two), "tags": names}
		if result := a.call("POST", bulkEditPath, payload); result["updated"] != float64(count) {
			t.Fatal(result)
		}
	}
	edit("add_tags", 1, " trip ", "TRIP")
	two = check(two, "50XXoff", "Second", "Trip")
	if !reflect.DeepEqual(one, a.get("videos/1")) {
		t.Fatal("no-op addition changed video 1")
	}
	edit("add_tags", 2, " New tag ", "new TAG", "自驾", "Å", "å")
	one = check(one, "50%_off", "First", "New tag", "Trip", "Å", "å", "自驾")
	two = check(two, "50XXoff", "New tag", "Second", "Trip", "Å", "å", "自驾")
	edit("remove_tags", 2, "50%_off", "NEW TAG", "TRIP", "Å", "Missing")
	one = check(one, "First", "å", "自驾")
	two = check(two, "50XXoff", "Second", "å", "自驾")
	edit("remove_tags", 0, "Trip", "Missing")
	if !reflect.DeepEqual(one, a.get("videos/1")) || !reflect.DeepEqual(two, a.get("videos/2")) ||
		!reflect.DeepEqual(other, a.get("videos/3")) || a.get("tags/manage?q=Missing")["total"] != float64(0) {
		t.Fatal("removal changed unrelated data")
	}
}

func TestBulkEditFavorites(t *testing.T) {
	a := seededLibrary(t)
	one := a.get("videos/1")
	three := a.call("PATCH", "videos/3", object{"tags": []string{"Keep"}})
	result := a.call("POST", bulkEditPath, object{"action": "favorite", "videos": bulkSelection(one, three)})
	if result["updated"] != float64(1) || !reflect.DeepEqual(one, a.get("videos/1")) {
		t.Fatal(result)
	}
	after := a.get("videos/3")
	if after["updated_at"].(float64) <= three["updated_at"].(float64) {
		t.Fatal("unchanged revision", after)
	}
	three["is_favorite"], three["updated_at"] = true, after["updated_at"]
	if !reflect.DeepEqual(three, after) {
		t.Fatal(three, after)
	}
	result = a.call("POST", bulkEditPath, object{"action": "unfavorite", "videos": bulkSelection(one, after)})
	if result["updated"] != float64(2) {
		t.Fatal(result)
	}
	a.checkVideos("favorite=1", 4, 2, 6, 4, 5)
}

func TestBulkEditRejectsStaleSelection(t *testing.T) {
	a := seededLibrary(t)
	one, two := a.get("videos/1"), a.get("videos/2")
	selection := bulkSelection(one, two)
	a.call("PATCH", "videos/2", object{"title": "New title"})
	a.request("POST", bulkEditPath, object{"action": "unfavorite", "videos": selection}, 409)
	selection = bulkSelection(one, a.get("videos/2"))
	a.execSQL("UPDATE media_files SET source_version='replacement' WHERE id=2")
	payload := object{"action": "add_tags", "videos": selection, "tags": []string{"Stale"}}
	a.request("POST", bulkEditPath, payload, 409)
	a.execSQL("DELETE FROM videos WHERE id=2")
	a.request("POST", bulkEditPath, payload, 409)
	if !reflect.DeepEqual(one, a.get("videos/1")) || a.get("tags/manage")["total"] != float64(0) {
		t.Fatal("stale selection partially applied")
	}
}

func TestBulkEditTagLimitRollsBack(t *testing.T) {
	a := seededLibrary(t)
	tags := make([]string, maxVideoTags)
	for i := range tags {
		tags[i] = fmt.Sprintf("Tag %d", i)
	}
	one := a.get("videos/1")
	two := a.call("PATCH", "videos/2", object{"tags": tags})
	payload := object{"action": "add_tags", "videos": bulkSelection(one, two), "tags": []string{"New"}}
	if code := decodeResponse[object](t, a.request("POST", bulkEditPath, payload, 400))["code"]; code != "tag_limit" {
		t.Fatal(code)
	}
	if !reflect.DeepEqual(one, a.get("videos/1")) || !reflect.DeepEqual(two, a.get("videos/2")) ||
		a.get("tags/manage?q=New")["total"] != float64(0) {
		t.Fatal("tag limit did not roll back the entire batch")
	}
	payload["tags"] = []string{"tag 0"}
	if got := a.call("POST", bulkEditPath, payload); got["updated"] != float64(1) {
		t.Fatal(got)
	}
}

func TestBulkEditValidation(t *testing.T) {
	a := seededLibrary(t)
	one := a.get("videos/1")
	valid := bulkSelection(one)
	tooMany := make([]object, maxBulkVideos+1)
	for i := range tooMany {
		tooMany[i] = object{"id": i + 1, "revision": 1, "version": "v"}
	}
	for _, videos := range [][]object{nil, {}, tooMany, bulkSelection(one, one), {{"id": 1, "revision": 1}},
		{{"id": 1, "version": "v"}}, {{"id": 0, "revision": 1, "version": "v"}}} {
		a.request("POST", bulkEditPath, object{"action": "unfavorite", "videos": videos}, 400)
	}
	for _, tags := range [][]string{nil, {}, {"   "}, {"a\x00b"}, {strings.Repeat("x", 4097)}} {
		a.request("POST", bulkEditPath, object{"action": "add_tags", "videos": valid, "tags": tags}, 400)
	}
	a.request("POST", bulkEditPath, object{"action": "delete", "videos": valid}, 400)
	a.request("POST", bulkEditPath, object{"action": "favorite", "videos": valid, "tags": []string{"Extra"}}, 400)
	a.request("POST", bulkEditPath+"?all=1", object{"action": "unfavorite", "videos": valid}, 400)
	a.request("POST", bulkEditPath, object{"action": "unfavorite", "videos": valid}, 403, "Origin", "https://another.test")
	if !reflect.DeepEqual(one, a.get("videos/1")) {
		t.Fatal("invalid batch changed video 1")
	}
}
