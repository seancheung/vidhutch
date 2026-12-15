package server

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestChangeLogCoalescesPerReader(t *testing.T) {
	var changes changeLog
	changes.notify("queue")
	changes.notify("playback")
	first := changes.since(0)
	changes.notify("queue")
	changes.notify("queue")
	if got := changes.since(first.Revision); got.Revision != 4 || !slices.Equal(got.Resources, []string{"queue"}) {
		t.Fatal(got)
	}
	slow := changes.since(0)
	slices.Sort(slow.Resources)
	if !slices.Equal(slow.Resources, []string{"playback", "queue"}) || len(changes.since(slow.Revision).Resources) != 0 {
		t.Fatal(slow)
	}
}

func TestResourceNotificationsAndReconnect(t *testing.T) {
	a := seededLibrary(t)
	changes := &a.app.changes
	before := changes.since(0)
	a.call("PATCH", "settings", object{"player.default_muted": true})
	settings := changes.since(before.Revision)
	if !slices.Equal(settings.Resources, []string{"settings"}) {
		t.Fatal(settings)
	}
	video := a.call("PATCH", "videos/1", object{"title": "New title"})
	catalog := changes.since(settings.Revision)
	if !slices.Equal(catalog.Resources, []string{"catalog"}) {
		t.Fatal(catalog)
	}
	a.request("POST", "playback/sessions", object{"video_id": 1, "source_version": video["source_version"], "direct": true}, 201)
	playback := changes.since(catalog.Revision)
	if !slices.Equal(playback.Resources, []string{"playback"}) {
		t.Fatal(playback)
	}
	// A new connection always starts with a full refresh, even with a
	// Last-Event-ID from an earlier server process. Stop after the first flush.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	req := httptest.NewRequestWithContext(ctx, "GET", "/api/events", nil)
	req.Header.Set("Last-Event-ID", "99999")
	w := httptest.NewRecorder()
	a.app.ServeHTTP(w, req)
	_, data, ok := strings.Cut(w.Body.String(), "\ndata: ")
	var event changeEvent
	if !ok || json.Unmarshal([]byte(data), &event) != nil || event.Revision != playback.Revision || event.Resources != nil {
		t.Fatal(w.Body.String())
	}
}
