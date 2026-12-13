package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Exercise ML-03 without racing the worker. Each submitted job remains active
// during the next request, including requests for overlapping scopes.
func TestScanScopesAndFolderLabels(t *testing.T) {
	mount, archive := t.TempDir(), t.TempDir()
	app, err := New(Options{Data: t.TempDir(), Cache: t.TempDir(), Mounts: []string{mount, archive}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	api := &libraryAPI{T: t, app: app}
	api.call("PATCH", "settings", object{"queue.paused": true})
	scan := func(body string, status int, code string) []int64 {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "http://library.test/api/scan-runs", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		app.ServeHTTP(w, req)
		var out struct {
			IDs  []int64
			Code string
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != status || out.Code != code {
			t.Fatalf("scan %q returned %d, %s; expected %d %q", body, w.Code, w.Body.String(), status, code)
		}
		return out.IDs
	}
	scan("{}", 400, "empty_scope")
	api.execSQL(`INSERT INTO media_libraries(id,name,created_at,updated_at)
        VALUES(1,'Movies',1,1),(2,'Trips',1,1),(3,'Empty',1,1)`)
	paths := []string{filepath.Join(mount, "film"), filepath.Join(archive, "film"), filepath.Join(mount, "films"),
		filepath.Join(mount, "disabled"), filepath.Join(archive, "offline"), t.TempDir()}
	for i, path := range paths {
		if i != 4 {
			if err := os.MkdirAll(path, 0755); err != nil {
				t.Fatal(err)
			}
		}
		library := 1
		if i == 2 {
			library = 2
		}
		api.execSQL("INSERT INTO media_roots(id,library_id,name,path,enabled) VALUES(?,?,'Video',?,?)", i+1, library, path, i != 3)
		if i < 3 && !app.allowedFolder(path) {
			resolved, err := filepath.EvalSymlinks(path)
			t.Fatalf("inaccessible fixture %s (resolved %s, %v)", path, resolved, err)
		}
	}
	for _, raw := range []string{"", "null", "1", "[]", "[{}]", "{}{}", "{} trailing", `{"root_id":null}`,
		`{"library_id":null}`, `{"root_id":0}`, `{"library_id":-1}`, `{"root_id":1.5}`,
		`{"root_id":"1"}`, `{"library_id":false}`, `{"library_id":9223372036854775808}`,
		`{"root_id":1,"library_id":1}`, `{"root_id":1,"root_id":1}`, `{"library_id":1,"library_id":2}`,
		`{"root":1}`, `{"Root_ID":1}`, `{"library_id":1,"extra":0}`} {
		scan(raw, 400, "invalid_request")
	}
	for _, raw := range []string{`{"library_id":3}`, `{"root_id":4}`, `{"root_id":5}`, `{"root_id":6}`} {
		scan(raw, 400, "empty_scope")
	}
	scan(`{"library_id":99}`, 404, "not_found")
	scan(`{"root_id":99}`, 404, "not_found")
	api.request("POST", "scan-runs?library_id=1", object{}, 400)
	if got := api.get("jobs"); got["total"] != float64(0) {
		t.Fatal(got)
	}
	single := scan(`{"root_id":1}`, 200, "")
	library := scan(`{"library_id":1}`, 200, "")
	all := scan("{}", 200, "")
	if len(single) != 1 || len(library) != 2 || len(all) != 3 || single[0] != library[0] || !slices.Equal(all[:2], library) {
		t.Fatalf("scope IDs %v %v %v", single, library, all)
	}
	if repeated := scan(`{ "library_id" : 2 }`, 200, ""); !slices.Equal(repeated, all[2:]) {
		t.Fatal(repeated)
	}
	for _, route := range []string{"jobs", "scan-runs"} {
		result := api.get(route)
		items := result["items"].([]any)
		if result["total"] != float64(3) || len(items) != 3 {
			t.Fatal(result)
		}
		for i, item := range items {
			row := item.(object)
			if row["mount_path"] != paths[2-i] || row["status"] != "queued" {
				t.Fatal(row)
			}
		}
	}
	// A library move changes only future scope selection. It reuses the
	// existing job associated with the same physical folder.
	api.execSQL("UPDATE media_roots SET library_id=2 WHERE id=2")
	if got := scan(`{"library_id":1}`, 200, ""); !slices.Equal(got, single) {
		t.Fatal(got)
	}
	if got := scan(`{"library_id":2}`, 200, ""); !slices.Equal(got, all[1:]) {
		t.Fatal(got)
	}
	api.call("DELETE", "libraries/2", nil)
	for _, route := range []string{"jobs", "scan-runs"} {
		result := api.get(route)
		items := result["items"].([]any)
		if result["total"] != float64(1) || len(items) != 1 || items[0].(object)["mount_path"] != paths[0] {
			t.Fatal(result)
		}
	}
	api.request("POST", fmt.Sprintf("jobs/%d/retry", all[1]), nil, 404)
	scan(`{"root_id":2}`, 404, "not_found")

	// Generating thumbnails must skip disabled, offline and disallowed folders.
	api.execSQL(`INSERT INTO media_files(media_root_id,relative_path,filename,size_bytes,modified_at,status)
        SELECT id,'sample.mp4','sample.mp4',1,1,'ready' FROM media_roots`)
	api.execSQL(`INSERT INTO videos(media_file_id,title,created_at,updated_at) SELECT id,'Sample',1,1 FROM media_files`)
	for i, route := range []string{"libraries/1/thumbnails", "thumbnails/generate"} {
		result := api.call("POST", route, object{})
		if len(result["ids"].([]any)) != 1-i {
			t.Fatal(result)
		}
	}
	thumbs := api.get("jobs?type=thumbnail")
	if thumbs["total"] != float64(1) || thumbs["items"].([]any)[0].(object)["mount_path"] != paths[0] {
		t.Fatal(thumbs)
	}
}

func TestCancelQueuedJobs(t *testing.T) {
	a := seededLibrary(t) // Dispatch is paused so we can stage a mixed queue.
	a.call("POST", "scan-runs", object{})
	a.call("POST", "libraries/1/thumbnails", object{})
	a.call("POST", "videos/2/reprobe", nil)
	a.call("POST", "videos/3/markers", object{"position_ms": 450, "generate_thumbnail": true})
	a.execSQL("UPDATE scan_runs SET status='awaiting_confirmation' WHERE id=1")
	a.execSQL("UPDATE scan_runs SET status='running' WHERE id=2")
	a.execSQL("UPDATE scan_runs SET status='completed',finished_at=1 WHERE id=4")
	a.execSQL("UPDATE jobs SET status='completed',finished_at=created_at WHERE scan_run_id IN (1,4)")
	a.execSQL("UPDATE jobs SET status='running',started_at=created_at,attempts=1 WHERE scan_run_id=2 OR media_file_id=1")

	const path = "jobs/cancel-queued"
	a.request("POST", path+"?type=scan", nil, 400)
	a.request("POST", path, object{"status": "running"}, 400)
	if got := a.get("summary")["queued"]; got != float64(4) {
		t.Fatal(got)
	}
	a.call("POST", path, object{})
	a.call("POST", path, nil) // Another client may have already emptied the queue.
	if s := a.get("summary"); s["queued"] != float64(0) || s["running"] != float64(2) ||
		s["scanning"] != float64(1) || s["awaiting"] != float64(1) || s["paused"] != true {
		t.Fatal(s)
	}
	for status, count := range map[string]int{"completed": 1, "awaiting_confirmation": 1, "running": 2, "cancelled": 4} {
		if jobs := a.get("jobs?status=" + status); jobs["total"] != float64(count) {
			t.Fatalf("%s: %v", status, jobs)
		}
	}
	if root := a.roots()[2]; root["scan"].(object)["status"] != "cancelled" {
		t.Fatal(root)
	}
	a.call("POST", "scan-runs", object{"root_id": 3})
	if got := a.get("summary")["queued"]; got != float64(1) {
		t.Fatal("new requests must still be accepted", got)
	}
}

func TestClearJobsPreservesActiveWorkAndConfirmation(t *testing.T) {
	a := seededLibrary(t)
	checkCanClear := func(want bool) {
		t.Helper()
		if got := a.get("summary")["can_clear_jobs"]; got != want {
			t.Fatalf("can_clear_jobs = %v, want %v", got, want)
		}
	}
	checkCanClear(false)
	a.call("POST", "scan-runs", object{})
	checkCanClear(false)
	a.execSQL("UPDATE scan_runs SET status='awaiting_confirmation' WHERE media_root_id=1")
	a.execSQL("UPDATE scan_runs SET status='failed',finished_at=1 WHERE media_root_id=2")
	a.execSQL("UPDATE scan_runs SET status='completed',finished_at=1 WHERE media_root_id=3")
	a.execSQL(`UPDATE jobs SET status=CASE WHEN scan_run_id=2 THEN 'failed' ELSE 'completed' END,
		finished_at=created_at WHERE scan_run_id IN (1,2,3)`)
	a.execSQL("UPDATE media_files SET last_seen_scan_id=media_root_id WHERE media_root_id IN (2,3)")
	a.call("POST", "libraries/1/thumbnails", object{})
	a.execSQL("UPDATE jobs SET status='running',started_at=created_at,attempts=1 WHERE media_file_id=1")
	a.execSQL("UPDATE jobs SET status='cancelled',finished_at=created_at WHERE media_file_id=6")
	checkCanClear(true)
	a.request("DELETE", "jobs?status=queued", nil, 400)
	a.call("DELETE", "jobs", object{})
	checkCanClear(false)
	if summary := a.get("summary"); summary["running"] != float64(1) || summary["queued"] != float64(1) ||
		summary["awaiting"] != float64(1) || summary["failed"] != float64(0) {
		t.Fatal(summary)
	}
	if jobs := a.get("jobs"); jobs["total"] != float64(3) {
		t.Fatal(jobs)
	}
	if a.get("jobs?status=completed")["total"] != float64(0) || a.get("jobs?status=awaiting_confirmation")["total"] != float64(1) {
		t.Fatal("pending confirmation shown as a completed task")
	}
	if scans := a.get("scan-runs"); scans["total"] != float64(2) || scans["items"].([]any)[0].(object)["status"] != "awaiting_confirmation" {
		t.Fatal(scans)
	}
	if roots := a.roots(); roots[1]["scan"] != nil || roots[2]["scan"] != nil {
		t.Fatal(roots)
	}
	a.call("POST", "scan-runs/1/confirm", object{"accept": false})
	checkCanClear(true)
	a.call("DELETE", "jobs", nil)
	checkCanClear(false)
	if jobs := a.get("jobs"); jobs["total"] != float64(2) {
		t.Fatal(jobs)
	}
	a.checkVideos("", 6, 2, 6, 4, 3, 5, 1)
}
