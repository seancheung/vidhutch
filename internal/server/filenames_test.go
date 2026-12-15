package server

import (
	"reflect"
	"strings"
	"testing"
)

func manualTagExtraction() object {
	return object{"enabled": false, "pattern": `\.([a-z0-9]+)$`, "exclude_pattern": "", "remove_from_title": true}
}

func (a *libraryAPI) validateExtractionRules(draft object) {
	a.Helper()
	if got := a.call("POST", "titles/validate", draft); !reflect.DeepEqual(got, object{}) {
		a.Fatal(got)
	}
}

func TestTagExtractionSettingsAndValidation(t *testing.T) {
	a := newLibrary(t)
	defaults := object{"enabled": false, "pattern": "", "exclude_pattern": "", "remove_from_title": true}
	before := a.get("libraries/1")
	if !reflect.DeepEqual(before["tag_extraction"], defaults) || !reflect.DeepEqual(a.cards()[0]["tag_extraction"], defaults) {
		t.Fatal(before)
	}
	settings := manualTagExtraction()
	draft := object{"tag_extraction": settings}
	a.validateExtractionRules(draft)
	settings["enabled"] = true
	a.validateExtractionRules(draft)
	settings["exclude_pattern"] = "^tagb$"
	draft["title_rules"] = []object{{"mode": "text", "pattern": "video.tagb", "replacement": "clip"}}
	a.validateExtractionRules(draft)
	for key, code := range map[string]string{"pattern": "invalid_tag_pattern", "exclude_pattern": "invalid_tag_exclusion"} {
		old := settings[key]
		settings[key] = "["
		res := a.request("PATCH", "libraries/1", object{"name": "Lost", "tag_extraction": settings}, 400)
		if decodeResponse[object](t, res)["code"] != code || !reflect.DeepEqual(before, a.get("libraries/1")) {
			t.Fatalf("invalid %s was not rejected atomically", key)
		}
		res = a.request("POST", "titles/validate", draft, 400)
		if got := decodeResponse[object](t, res)["code"]; got != code {
			t.Fatal(key, got)
		}
		settings[key] = old
	}
	created := a.call("POST", "libraries", object{"name": "Tagged", "tag_extraction": settings})
	renamed := a.call("PATCH", "libraries/5", object{"name": "Clips"})
	if !reflect.DeepEqual(created["tag_extraction"], settings) || !reflect.DeepEqual(renamed["tag_extraction"], settings) {
		t.Fatal(created, renamed)
	}
}

func TestVideoPreviewsWithTagRules(t *testing.T) {
	a := seededLibrary(t)
	a.execSQL("UPDATE media_files SET filename='my video.tag1.tagb.mp4' WHERE id=1")
	settings := manualTagExtraction()
	check := func(want string, tags ...any) {
		t.Helper()
		a.call("PATCH", "libraries/1", object{
			"tag_extraction": settings,
			"title_rules":    []object{{"mode": "text", "pattern": "video.tagb", "replacement": "clip"}},
		})
		title := a.get("videos/1/titles/preview")["items"].([]any)[0].(object)["extracted"]
		names := a.get("videos/1/tags/preview")["items"].([]any)[0].(object)["tags"]
		if title != want || !reflect.DeepEqual(names, tags) {
			t.Fatal(title, names)
		}
	}
	check("my video.tag1.tagb", "tag1", "tagb")
	settings["enabled"] = true
	check("my video", "tag1", "tagb")
	settings["exclude_pattern"] = "^tagb$"
	check("my clip", "tag1")
}

func TestTagExtractionDisabled(t *testing.T) {
	a := seededLibrary(t)
	a.execSQL("UPDATE media_files SET filename='CAM-River.travel.mp4' WHERE id=1")
	if a.get("videos/1")["tag_extraction_configured"] != false {
		t.Fatal("tag extraction should be disabled by default")
	}
	a.call("PATCH", "libraries/1", object{"tag_extraction": manualTagExtraction()})
	if a.get("videos/1")["tag_extraction_configured"] != true {
		t.Fatal("a manual-only pattern should allow tag extraction")
	}
	token := a.get("videos/1/tags/preview")["token"]
	rules := []object{{"mode": "text", "pattern": "CAM-", "replacement": ""}}
	for _, exclude := range []string{"[", strings.Repeat("a", 1025)} {
		settings := object{"enabled": true, "pattern": " \t ", "exclude_pattern": exclude, "remove_from_title": true}
		draft := object{"tag_extraction": settings, "title_rules": rules}
		a.validateExtractionRules(draft)
		saved := a.call("PATCH", "libraries/1", draft)
		settings["enabled"], settings["pattern"] = false, ""
		if !reflect.DeepEqual(saved["tag_extraction"], settings) {
			t.Fatal(saved)
		}
	}
	before := a.get("videos/1")
	if before["tag_extraction_configured"] != false {
		t.Fatal(before)
	}
	for _, req := range []struct {
		method, path string
		body         object
	}{
		{"GET", "videos/1/tags/preview", nil},
		{"POST", "videos/1/tags/extract", object{"token": token}},
		{"POST", "libraries/1/tags/extract", object{}},
	} {
		res := a.request(req.method, req.path, req.body, 400)
		if code := decodeResponse[object](t, res)["code"]; code != "tag_extraction_disabled" {
			t.Fatal(req.path, code)
		}
	}
	if a.get("jobs")["total"] != float64(0) || !reflect.DeepEqual(before, a.get("videos/1")) {
		t.Fatal("disabled tag extraction should not change videos or enqueue jobs")
	}
	p := a.get("videos/1/titles/preview")
	a.call("POST", "videos/1/titles/extract", object{"token": p["token"]})
	if got := a.get("videos/1")["title"]; got != "River.travel" {
		t.Fatal(got)
	}
}

func TestExtractLibraryTags(t *testing.T) {
	a := seededLibrary(t)
	a.call("PATCH", "libraries/1", object{"tag_extraction": manualTagExtraction()})
	const path = "libraries/1/tags/extract"
	a.execSQL("UPDATE media_files SET filename='my video.tag1.tagb.tag1.mp4' WHERE id IN (1,2)")
	a.execSQL("UPDATE media_files SET filename='also.tag1.coast.mkv',status='missing' WHERE id=6")
	other := a.get("videos/2")
	manual := a.call("PATCH", "videos/1", object{"title": "Custom", "tags": []string{"Tag1", "keep"}})
	job := a.call("POST", path, object{})
	queued := a.get("jobs?type=extract_tags&status=queued")
	if queued["total"] != float64(1) || queued["items"].([]any)[0].(object)["id"] != job["id"] ||
		!reflect.DeepEqual(manual, a.get("videos/1")) {
		t.Fatal("expected a queued tag job without synchronous changes", job, queued)
	}
	a.call("PATCH", "settings", object{"queue.paused": false})
	a.waitForJobs()
	after := a.get("videos/1")
	if after["updated_at"].(float64) <= manual["updated_at"].(float64) {
		t.Fatal(after)
	}
	manual["updated_at"], manual["tags"] = after["updated_at"], []any{"keep", "Tag1", "tagb"}
	if !reflect.DeepEqual(after, manual) || !reflect.DeepEqual(other, a.get("videos/2")) ||
		!reflect.DeepEqual(a.get("videos/6")["tags"], []any{"coast", "Tag1"}) {
		t.Fatal("unexpected changes after extraction", after)
	}
	done := a.get("jobs?type=extract_tags&status=completed")["items"].([]any)[0].(object)
	if done["total_files"] != float64(2) || done["processed_files"] != float64(2) || done["updated_files"] != float64(2) {
		t.Fatal(done)
	}
	a.call("POST", path, object{})
	a.waitForJobs()
	if !reflect.DeepEqual(after, a.get("videos/1")) {
		t.Fatal("repeated tag extraction modified an unchanged video")
	}
}

func TestLibraryTitleRulesAndValidation(t *testing.T) {
	a := seededLibrary(t)
	rules := []object{
		{"mode": "text", "pattern": "[HD]", "replacement": ""},
		{"mode": "regex", "pattern": "^([0-9]+)_(.+)$", "replacement": "$2 • $1"},
	}
	before := a.get("libraries/1")
	if len(before["title_rules"].([]any)) != 0 {
		t.Fatal(before)
	}
	revision := a.app.changes.since(0).Revision
	a.validateExtractionRules(object{"title_rules": rules})
	a.request("POST", "titles/preview", object{}, 404)
	a.request("POST", "titles/validate", object{"filename": "example.mp4", "title_rules": rules}, 400)
	a.request("POST", "titles/validate?filename=example.mp4", object{"title_rules": rules}, 400)
	a.request("POST", "titles/validate", object{"title_rules": nil}, 400)
	bad := []object{rules[0], {"mode": "regex", "pattern": "[", "replacement": ""}}
	if p := a.call("POST", "titles/validate", object{"title_rules": bad}); !reflect.DeepEqual(p, object{"invalid_rule": float64(2)}) {
		t.Fatal(p)
	}
	if a.app.changes.since(0).Revision != revision {
		t.Fatal("validation should not trigger a library refresh")
	}
	res := a.request("PATCH", "libraries/1", object{"name": "Lost", "title_rules": bad}, 400)
	if decodeResponse[object](t, res)["code"] != "invalid_title_rule" || !reflect.DeepEqual(before, a.get("libraries/1")) {
		t.Fatal("invalid rules changed the library")
	}
	a.execSQL("UPDATE media_files SET filename='03_钢琴[HD].mkv' WHERE id=1")
	a.call("PATCH", "libraries/1", object{"title_rules": rules})
	if got := a.get("videos/1/titles/preview")["items"].([]any)[0].(object)["extracted"]; got != "钢琴 • 03" {
		t.Fatal(got)
	}
	a.call("POST", "libraries", object{"name": "Custom", "title_rules": rules})
	saved := a.call("PATCH", "libraries/5", object{"name": "Renamed"})
	if !reflect.DeepEqual(saved["title_rules"], []any{rules[0], rules[1]}) {
		t.Fatal(saved)
	}
	if cleared := a.call("PATCH", "libraries/5", object{"title_rules": []object{}}); len(cleared["title_rules"].([]any)) != 0 {
		t.Fatal(cleared)
	}
}

func TestExtractLibraryTitles(t *testing.T) {
	a := seededLibrary(t)
	const path = "libraries/1/titles/extract"
	rules := []object{{"mode": "regex", "pattern": "^", "replacement": "Film "}}
	a.call("PATCH", "libraries/1", object{"title_rules": rules})
	other := a.get("videos/2")
	// Submitting the unmodified title alongside tags does not make it manual.
	first := a.call("PATCH", "videos/1", object{"title": "Zulu", "tags": []string{"Trip"}})
	a.execSQL("UPDATE media_files SET status='missing' WHERE id=6")
	manual := a.call("PATCH", "videos/6", object{"title": "My video"})
	job := a.call("POST", path, object{})
	queued := a.get("jobs?type=extract_titles&status=queued")
	if queued["total"] != float64(1) || queued["items"].([]any)[0].(object)["id"] != job["id"] ||
		!reflect.DeepEqual(first, a.get("videos/1")) {
		t.Fatal("expected a queued title job without synchronous changes", job, queued)
	}
	a.call("PATCH", "settings", object{"queue.paused": false})
	a.waitForJobs()
	after := a.get("videos/1")
	if after["updated_at"].(float64) <= first["updated_at"].(float64) {
		t.Fatal(after)
	}
	first["title"], first["updated_at"] = "Film same", after["updated_at"]
	if !reflect.DeepEqual(first, after) || !reflect.DeepEqual(manual, a.get("videos/6")) {
		t.Fatal("unrelated metadata or an edited title changed")
	}
	a.call("PATCH", "libraries/1", object{"title_rules": []object{}})
	a.call("POST", path, object{"include_edited": true})
	a.waitForJobs()
	if a.get("videos/1")["title"] != "same" || a.get("videos/6")["title"] != "different" || !reflect.DeepEqual(other, a.get("videos/2")) {
		t.Fatal("extraction did not respect original filenames or library scope")
	}
	a.call("PATCH", "libraries/1", object{"title_rules": rules})
	if p := a.get("videos/6/titles/preview"); p["total"] != float64(1) || p["edited"] != float64(0) {
		t.Fatal("extracted title should now be automatic", p)
	}
}

func TestLibraryExtractionJobs(t *testing.T) {
	a := seededLibrary(t)
	a.call("PATCH", "libraries/1", object{"tag_extraction": manualTagExtraction()})
	const titles, tags = "libraries/1/titles/extract", "libraries/1/tags/extract"
	a.request("GET", "libraries/1/titles/preview", nil, 404)
	a.request("GET", "libraries/1/tags/preview", nil, 404)
	a.request("POST", "libraries/999/titles/extract", object{}, 404)
	a.request("POST", "libraries/999/tags/extract", object{}, 404)
	a.request("POST", titles, object{"include_edited": "yes"}, 400)
	a.request("POST", tags, object{"include_edited": true}, 400)
	for _, path := range []string{titles, tags} {
		a.request("POST", path, object{"token": "unwanted"}, 400)
		a.request("POST", path+"?library_id=2", object{}, 400)
	}
	if got := a.get("jobs")["total"]; got != float64(0) {
		t.Fatal(got)
	}
	titleJob := a.call("POST", titles, object{"include_edited": false})
	tagJob := a.call("POST", tags, object{})
	a.call("POST", "scan-runs", object{"root_id": 1})
	a.execSQL("UPDATE scan_runs SET total_files=17")
	scan := a.get("jobs?type=scan")["items"].([]any)[0].(object)
	if scan["total_files"] != float64(17) || scan["mount_path"] != a.paths[0] {
		t.Fatal(scan)
	}
	for kind, job := range map[string]object{"extract_titles": titleJob, "extract_tags": tagJob} {
		jobs := a.get("jobs?type=" + kind + "&status=queued")
		if jobs["total"] != float64(1) {
			t.Fatal(jobs)
		}
		item := jobs["items"].([]any)[0].(object)
		if item["id"] != job["id"] || item["target"] != "home" || item["library_id"] != float64(1) ||
			item["mount_path"] != nil || item["processed_files"] != float64(0) || item["updated_files"] != float64(0) {
			t.Fatal(item)
		}
	}
	a.execSQL("UPDATE jobs SET status='failed',finished_at=created_at WHERE id=?", titleJob["id"])
	a.call("POST", "libraries/2/titles/extract", object{})
	if a.get("summary")["failed"] != float64(1) {
		t.Fatal("another library should not hide the failure")
	}
	a.call("POST", titles, object{})
	if a.get("summary")["failed"] != float64(0) {
		t.Fatal("superseded failure still counted")
	}
	a.call("DELETE", "libraries/1", nil)
	if jobs := a.get("jobs"); jobs["total"] != float64(1) || jobs["items"].([]any)[0].(object)["target"] != "home-archive" {
		t.Fatal(jobs)
	}
}

func TestExtractVideoTitle(t *testing.T) {
	a := seededLibrary(t)
	const preview, apply = "videos/6/titles/preview", "videos/6/titles/extract"
	a.execSQL("UPDATE media_files SET filename='CAM-River.travel.mkv',status='missing' WHERE id=6")
	a.call("PATCH", "libraries/1", object{
		"title_rules":    []object{{"mode": "text", "pattern": "CAM-", "replacement": ""}},
		"tag_extraction": object{"enabled": true, "pattern": `\.([a-z]+)$`, "exclude_pattern": "", "remove_from_title": true},
	})
	other := a.get("videos/1")
	manual := a.call("PATCH", "videos/6", object{"title": "My video", "tags": []string{"keep"}})
	p := a.get(preview)
	want := object{"id": float64(6), "filename": "CAM-River.travel.mkv", "current": "My video", "extracted": "River", "edited": true}
	if p["name"] != "home" || p["total"] != float64(1) || p["edited"] != float64(1) ||
		!reflect.DeepEqual(p["items"], []any{want}) || !reflect.DeepEqual(manual, a.get("videos/6")) {
		t.Fatal(p)
	}
	a.request("GET", "videos/999/titles/preview", nil, 404)
	a.request("POST", apply, object{}, 400)
	a.request("POST", apply, object{"token": p["token"], "include_edited": true}, 400)
	a.request("POST", "videos/1/titles/extract", object{"token": p["token"]}, 409)
	a.request("POST", "videos/6/tags/extract", object{"token": p["token"]}, 409)
	a.call("PATCH", "videos/6", object{"title": "Edited again"})
	a.request("POST", apply, object{"token": p["token"]}, 409)
	if a.get("videos/6")["title"] != "Edited again" {
		t.Fatal("stale preview overwrote a manual edit")
	}
	p = a.get(preview)
	if got := a.call("POST", apply, object{"token": p["token"]}); got["updated"] != float64(1) {
		t.Fatal(got)
	}
	after := a.get("videos/6")
	manual["title"], manual["updated_at"] = "River", after["updated_at"]
	if !reflect.DeepEqual(after, manual) || !reflect.DeepEqual(a.get("videos/1"), other) || a.get(preview)["total"] != float64(0) {
		t.Fatal("unexpected changes after extracting the title", after)
	}
	a.call("PATCH", "libraries/1", object{"title_rules": []object{}})
	if p = a.get(preview); p["total"] != float64(1) || p["edited"] != float64(0) {
		t.Fatal("extracted title should now be automatic", p)
	}
}

func TestExtractVideoTags(t *testing.T) {
	a := seededLibrary(t)
	const preview, apply = "videos/1/tags/preview", "videos/1/tags/extract"
	a.execSQL("UPDATE media_files SET filename='My clip#tag1#skip#tag2#tag2.mp4' WHERE id=1")
	settings := object{"enabled": false, "pattern": `#([a-z0-9]+)$`, "exclude_pattern": "^skip$", "remove_from_title": true}
	a.call("PATCH", "libraries/1", object{"tag_extraction": settings})
	other := a.get("videos/6")
	manual := a.call("PATCH", "videos/1", object{"title": "My title", "tags": []string{"Tag1", "keep"}})
	p := a.get(preview)
	want := object{"id": float64(1), "filename": "My clip#tag1#skip#tag2#tag2.mp4", "tags": []any{"tag2"}, "edited": false}
	if p["name"] != "home" || p["total"] != float64(1) || !reflect.DeepEqual(p["items"], []any{want}) {
		t.Fatal(p)
	}
	a.request("POST", "videos/6/tags/extract", object{"token": p["token"]}, 409)
	a.request("POST", "libraries/1/tags/extract", object{"token": p["token"]}, 400)
	a.execSQL("UPDATE media_files SET source_version='new-source' WHERE id=1")
	a.request("POST", apply, object{"token": p["token"]}, 409)
	manual["source_version"] = "new-source"
	p = a.get(preview)
	a.call("PATCH", "libraries/1", object{"name": "Renamed"})
	a.request("POST", apply, object{"token": p["token"]}, 409)
	p = a.get(preview)
	if got := a.call("POST", apply, object{"token": p["token"]}); got["updated"] != float64(1) {
		t.Fatal(got)
	}
	a.request("POST", apply, object{"token": p["token"]}, 409)
	after := a.get("videos/1")
	manual["tags"], manual["updated_at"] = []any{"keep", "Tag1", "tag2"}, after["updated_at"]
	if !reflect.DeepEqual(after, manual) || !reflect.DeepEqual(a.get("videos/6"), other) || a.get(preview)["total"] != float64(0) {
		t.Fatal("unexpected changes after extracting tags", after)
	}
}
