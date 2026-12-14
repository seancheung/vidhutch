package server

import "testing"

func TestTaskErrorDetail(t *testing.T) {
	a := newLibrary(t)
	a.call("PATCH", "settings", object{"queue.paused": true})
	a.call("POST", "scan-runs", object{"root_id": 1})
	for _, path := range []string{"jobs", "scan-runs"} {
		item := a.get(path)["items"].([]any)[0].(object)
		if value, exists := item["error_detail"]; !exists || value != nil {
			t.Fatal(path, item)
		}
	}
	const detail = "line one\nline two"
	a.execSQL(`UPDATE jobs SET status='failed',finished_at=created_at,error_message='probe_failed',
		payload=json_set(payload,'$.error_detail',?)`, detail)
	a.execSQL("UPDATE scan_runs SET status='failed',finished_at=1")
	for _, path := range []string{"jobs", "scan-runs"} {
		item := a.get(path)["items"].([]any)[0].(object)
		if item["error_message"] != "probe_failed" || item["error_detail"] != detail {
			t.Fatal(path, item)
		}
	}
}
