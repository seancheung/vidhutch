package server

import (
	"reflect"
	"strings"
	"testing"
)

func (a *libraryAPI) markerSnapshot(path string) object {
	a.Helper()
	video, id, _ := strings.Cut(path, "/markers/")
	v := a.get(video)
	for _, raw := range v["markers"].([]any) {
		m := raw.(object)
		if m["id"] == float64(number(id)) {
			return object{"version": v["source_version"], "revision": m["updated_at"]}
		}
	}
	a.Fatalf("marker not found: %s", path)
	return nil
}

func (a *libraryAPI) changeMarker(method, path string, fields object, status int) {
	a.Helper()
	data := a.markerSnapshot(path)
	for k, v := range fields {
		data[k] = v
	}
	a.request(method, path, data, status)
}

func TestMarkerRevisionProtectsEditsAndDeletion(t *testing.T) {
	a := seededLibrary(t)
	const path = "videos/1/markers/1"
	// Exercise two writes without relying on the clock advancing.
	a.execSQL("UPDATE markers SET updated_at=4000000000000 WHERE id=1")
	stale := a.markerSnapshot(path)
	a.changeMarker("PATCH", path, object{"position_ms": 1200}, 200)
	current := a.markerSnapshot(path)
	if current["revision"] != float64(4000000000001) {
		t.Fatal(current)
	}
	a.seedMarkerThumbnail(1)
	before := a.get("videos/1")
	for _, method := range []string{"PATCH", "DELETE"} {
		a.request(method, path, nil, 400)
		a.request(method, path, object{"version": current["version"]}, 400)
		a.request(method, path, object{"revision": current["revision"]}, 400)
		a.request(method, path, object{"version": "old", "revision": current["revision"]}, 409)
	}
	a.request("DELETE", path, stale, 409)
	stale["name"], stale["position_ms"] = "Old draft", 123
	a.request("PATCH", path, stale, 409)
	if !reflect.DeepEqual(before, a.get("videos/1")) || a.get("jobs")["total"] != float64(0) {
		t.Fatal("stale edit changed marker data or queued a capture")
	}
	a.request("GET", path+"/thumbnail", nil, 200)
	// A different marker on the same video has its own revision.
	a.changeMarker("PATCH", "videos/1/markers/5", object{"name": "Other"}, 200)
	a.request("DELETE", path, current, 200)
	a.request("GET", path+"/thumbnail", nil, 404)
}
