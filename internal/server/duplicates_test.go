package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestDuplicateGroups(t *testing.T) {
	a := seededLibrary(t)
	if got := a.get("duplicates")["total"]; got != float64(0) {
		t.Fatal(got)
	}
	a.execSQL("UPDATE media_files SET size_bytes=12 WHERE id=2")
	a.execSQL("UPDATE media_files SET size_bytes=48 WHERE id=4")
	a.execSQL("UPDATE media_files SET size_bytes=0 WHERE id IN (5,6)")
	a.execSQL("INSERT INTO thumbnails(video_id,path,width,height,size_bytes,source_version,generated_at) SELECT 1,'a.jpg',1,1,1,source_version,99 FROM media_files WHERE id=1")
	page := a.get("duplicates?limit=1")
	if page["total"] != float64(2) || len(page["items"].([]any)) != 1 || page["items"].([]any)[0].(object)["size_bytes"] != float64(48) {
		t.Fatal(page)
	}
	group := a.get("duplicates?limit=1&offset=1")["items"].([]any)[0].(object)
	videos := group["videos"].([]any)
	if group["size_bytes"] != float64(12) || len(videos) != 2 || videos[0].(object)["id"] != float64(1) ||
		videos[1].(object)["id"] != float64(2) || videos[0].(object)["source_version"] != a.get("videos/1")["source_version"] ||
		videos[0].(object)["thumbnail_url"] != "/api/videos/1/thumbnail?v=99" || videos[1].(object)["mount_path"] != a.paths[1] {
		t.Fatal(group)
	}
	a.execSQL("UPDATE media_files SET status='missing' WHERE id=2")
	if got := a.get("duplicates")["total"]; got != float64(1) {
		t.Fatal(got)
	}
	a.execSQL("UPDATE media_roots SET enabled=0 WHERE id=3")
	if got := a.get("duplicates")["total"]; got != float64(0) {
		t.Fatal(got)
	}
	a.execSQL("UPDATE media_roots SET enabled=1,path=? WHERE id=3", filepath.Join(a.paths[2], "unavailable"))
	if got := a.get("duplicates")["total"]; got != float64(0) {
		t.Fatal(got)
	}
}

func TestDuplicateVerification(t *testing.T) {
	a := seededLibrary(t)
	data := bytes.Repeat([]byte("abcdefgh"), 150000)
	sum := fmt.Sprintf("%x", sha256.Sum256(data))
	before := a.app.changes.since(0)
	for i, name := range []string{"events/same.mp4", "events/same.mp4", "other.mp4"} {
		if i == 2 {
			data[len(data)-1]++
		}
		vid := i + 1
		item := a.get(fmt.Sprintf("videos/%d", vid))
		path := filepath.Join(item["mount_path"].(string), filepath.FromSlash(name))
		if err := os.WriteFile(path, data, 0644); err != nil {
			t.Fatal(err)
		}
		stat, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		a.execSQL("UPDATE media_files SET size_bytes=?, modified_at=? WHERE id=?", len(data), stat.ModTime().UnixMilli(), vid)
		got := a.call("POST", fmt.Sprintf("duplicates/%d/verify", vid), object{"source_version": item["source_version"], "size_bytes": len(data)})["sha256"]
		if (got == sum) != (i < 2) || got != fmt.Sprintf("%x", sha256.Sum256(data)) {
			t.Fatal(got)
		}
		if raw, err := os.ReadFile(path); err != nil || !bytes.Equal(raw, data) {
			t.Fatal("verification changed the file", err)
		}
	}
	if got := a.app.changes.since(before.Revision); len(got.Resources) != 0 {
		t.Fatal(got)
	}
}

func TestDuplicateVerificationGuards(t *testing.T) {
	a := seededLibrary(t)
	version := a.get("videos/1")["source_version"].(string)
	valid := object{"source_version": version, "size_bytes": 12}
	const path = "duplicates/1/verify"
	a.request("POST", "duplicates/0/verify", valid, 400)
	a.request("POST", path, valid, 403, "Origin", "https://another.test")
	a.request("POST", path, object{"source_version": version, "size_bytes": 12, "path": "other.mp4"}, 400)
	a.request("POST", path, object{"size_bytes": 12}, 400)
	a.request("POST", path, object{"source_version": version, "size_bytes": 600}, 409)
	a.request("POST", path, object{"source_version": "stale", "size_bytes": 12}, 409)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := a.app.duplicateHash(ctx, 1, version, 12); err != context.Canceled {
		t.Fatal(err)
	}
	a.app.duplicateRead.Lock()
	w := a.request("POST", path, valid, 409)
	a.app.duplicateRead.Unlock()
	if code := decodeResponse[object](t, w)["code"]; code != "duplicate_busy" {
		t.Fatal(code)
	}
	if err := os.WriteFile(filepath.Join(a.paths[0], "events", "same.mp4"), []byte("changed"), 0644); err != nil {
		t.Fatal(err)
	}
	a.request("POST", path, valid, 409)
	a.execSQL("UPDATE media_roots SET enabled=0 WHERE id=1")
	a.request("POST", path, valid, 404)
}
