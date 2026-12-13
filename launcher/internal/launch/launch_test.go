package launch

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

func TestParse(t *testing.T) {
	const link = "vidhutch://play?video_id=42&player=mpv&server=http%3A%2F%2FNAS%3A8080&"
	for arg, want := range map[string]Request{
		link + "start_ms=0":           {Server: "http://nas:8080", VideoID: 42, Player: "mpv"},
		link + "marker_id=7&via=http": {Server: "http://nas:8080", VideoID: 42, Player: "mpv", MarkerID: 7, HTTP: true},
		"vidhutch://play/?start_ms=3000000&player=vlc&video_id=12&server=https%3A%2F%2F%5B%3A%3A1%5D%3A443": {Server: "https://[::1]", VideoID: 12, Player: "vlc", StartMS: 3000000},
	} {
		if r, err := Parse([]string{arg}); err != nil || r != want {
			t.Errorf("%v %v", r, err)
		}
	}
	for _, args := range [][]string{nil, {link + "start_ms=0", "--extra"}, {"http://play?player=mpv&video_id=1&start_ms=0"},
		{"vidhutch://run?video_id=1&player=mpv&start_ms=0"}, {"vidhutch://play?video_id=0&player=mpv&start_ms=0"},
		{"vidhutch://play?video_id=1&player=mpv.exe&start_ms=0"}, {"vidhutch://play?video_id=1&start_ms=0"}} {
		if _, err := Parse(args); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
	for _, query := range []string{"", "marker_id=0", "start_ms=-1", "start_ms=+1", "start_ms=0.2", "marker_id=9223372036854775808",
		"start_ms=0&marker_id=2", "marker_id=1&marker_id=2", "start_ms=0&player=vlc", "start_ms=0&video_id=12",
		"start_ms=1&via=smb", "start_ms=1&via=http&via=http", "start_ms=0&path=file", "start_ms=0&url=http://host",
		"start_ms=0&--start=1", "start_ms=%31", "start_ms=1#fragment", "marker_id=2&",
		"start_ms=0&server=http%3A%2F%2Fother", "start_ms=0&full_trust=true"} {
		if _, err := Parse([]string{link + query}); err == nil {
			t.Errorf("accepted %q", query)
		}
	}
	const play = "vidhutch://play?video_id=42&player=mpv&start_ms=0"
	for _, suffix := range []string{"", "&server=", "&server=%zz", "&server=file%3A%2F%2F%2FD%3A%2FVideos",
		"&server=https://user@nas", "&server=http://nas:0", "&server=http://nas/api", "&server=https://nas%2F..",
		"&server=http://nas%3Fa=b", "&server=https://nas%23other", "&server=http://nas%5Cfoo", "&server=//nas",
		"&server=http://nas%0D%0A", "&server=http%253A%252F%252Fnas", "&server=http://nas%26via=http"} {
		if _, err := Parse([]string{play + suffix}); err == nil {
			t.Errorf("accepted origin %q", suffix)
		}
	}
}

func TestTrustedOrigin(t *testing.T) {
	for _, v := range []string{"", "not a url", "http://", "https://x:0", "file://host/media", "http://x:65536",
		"http://user:secret@nas", "https://nas#", "http://nas?q", "http://nas/../other", "http://nas/%2E%2e/other"} {
		if _, err := Server(v); err == nil {
			t.Error(v)
		}
	}
	if v, err := Server("HTTPS://NAS:8000/reverse/"); err != nil || v != "https://nas:8000/reverse" {
		t.Error(v, err)
	}
}

func TestResolve(t *testing.T) {
	name := Text("zh-CN", "language")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Error(r.Method)
		}
		switch r.URL.RequestURI() {
		case "/api/roots":
			fmt.Fprint(w, `[{"id":2,"library_id":1,"name":"Films","available":true,"enabled":true,"external_playback_prefix":"smb://nas/Films"}]`)
		case "/api/videos/42/external-start?marker_id=7":
			json.NewEncoder(w).Encode(map[string]any{"media_root_id": 2, "relative_path": "clips/" + name + " #1%.mp4", "external_playback_prefix": "smb://nas/Films", "start_ms": 183250})
		case "/api/videos/42/external-start?start_ms=3000000":
			fmt.Fprint(w, `{"media_root_id":3,"relative_path":"file.mkv","start_ms":3000000}`)
		default:
			t.Errorf("unexpected path %q", r.URL.RequestURI())
		}
	}))
	defer server.Close()
	ctx := context.Background()
	roots, err := Roots(ctx, server.URL)
	if err != nil || len(roots) != 1 || roots[0].ID != 2 || roots[0].LibraryID != 1 || !roots[0].Available || !roots[0].Enabled {
		t.Fatal(roots, err)
	}
	key := Key(server.URL, 2)
	cfg := Settings{Server: server.URL, Overrides: map[string]string{Key("https://other", 2): "http"}, TrustedServers: map[string]bool{}}
	r := Request{VideoID: 42, Player: "mpv", MarkerID: 7}
	file := server.URL + "/api/videos/42/file"
	p, err := Resolve(ctx, cfg, r)
	if err != nil || p.Target != "\\\\nas\\Films\\clips\\"+name+" #1%.mp4" || !p.Confirm || p.StartMS != 183250 || p.FileURL != file {
		t.Fatal(p, err)
	}
	if got := r.Arguments(p.Target, p.StartMS); !slices.Equal(got, []string{"--resume-playback=no", "--start=+183.250", "--", p.Target}) {
		t.Fatal(got)
	}
	cfg.TrustedServers[p.Server] = true
	p, err = Resolve(ctx, cfg, r)
	if err != nil || p.Confirm {
		t.Fatal(p, err)
	}
	cfg.Overrides[key] = "ftp://nas/path to/media2"
	p, err = Resolve(ctx, cfg, r)
	if err != nil || p.Confirm || p.Target != "ftp://nas/path%20to/media2/clips/"+url.PathEscape(name)+"%20%231%25.mp4" {
		t.Fatal(p, err)
	}
	r.HTTP = true
	p, err = Resolve(ctx, cfg, r)
	if err != nil || p.Target != file || p.Confirm || p.StartMS != 183250 || cfg.Overrides[key] == "http" {
		t.Fatal(p, err)
	}
	r.HTTP = false
	cfg.Overrides[key] = "http"
	p, err = Resolve(ctx, cfg, r)
	if err != nil || p.Target != file || p.Confirm {
		t.Fatal(p, err)
	}
	delete(cfg.Overrides, key)
	p, err = Resolve(ctx, cfg, r)
	if err != nil || p.Confirm || !strings.HasPrefix(p.Target, `\\nas\Films\`) {
		t.Fatal(p, err)
	}
	r = Request{VideoID: 42, Player: "vlc", StartMS: 3000000}
	p, err = Resolve(ctx, cfg, r)
	if err != nil || p.Target != file || p.Confirm {
		t.Fatal(p, err)
	}
	if got := r.Arguments(file, p.StartMS); !slices.Equal(got, []string{"--no-one-instance", "--qt-continue=0", file, ":start-time=3000.000"}) {
		t.Fatal(got)
	}
}

func TestPlaybackAfterLibraryMove(t *testing.T) {
	var library atomic.Int64
	const prefix = "ftp://192.168.3.2/path%20to/media2"
	const override = "smb://nas/Archive"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.RequestURI() {
		case "GET /api/roots":
			fmt.Fprintf(w, `[
				{"id":5,"library_id":%d,"name":"Films","mount_path":"/media/archive/films","enabled":true,"available":true,"video_count":1,"external_playback_prefix":%q},
				{"id":6,"library_id":3,"name":"Films","mount_path":"/media/video/films","enabled":true,"available":false,"video_count":0,"external_playback_prefix":null}
			]`, library.Load(), prefix)
		case "GET /api/videos/42/external-start?marker_id=7", "GET /api/videos/42/external-start?start_ms=183250":
			fmt.Fprintf(w, `{"media_root_id":5,"relative_path":"Clips/A #1%%.mkv","external_playback_prefix":%q,"start_ms":183250}`, prefix)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.RequestURI())
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	file := server.URL + "/api/videos/42/file"
	key := Key(server.URL, 5)
	for _, tc := range []struct {
		name, local, via, target string
	}{
		{"server prefix", "", "", prefix + "/Clips/A%20%231%25.mkv"},
		{"local share", override, "", `\\nas\Archive\Clips\A #1%.mkv`},
		{"local drive", "file:///d:/My Videos", "", `D:\My Videos\Clips\A #1%.mkv`},
		{"local HTTP", "http", "", file},
		{"one-time HTTP", override, "&via=http", file},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Settings{Server: server.URL, Overrides: map[string]string{
				key: tc.local, Key(server.URL, 2): "http", Key(server.URL, 3): "http",
				Key(server.URL, 6): "smb://nas/Other",
			}, TrustedServers: map[string]bool{server.URL: true}}
			expected := Plan{StartMS: 183250, Server: server.URL, Target: tc.target, FileURL: file}
			arguments := map[string][]string{
				"mpv": {"--resume-playback=no", "--start=+183.250", "--", tc.target},
				"vlc": {"--no-one-instance", "--qt-continue=0", tc.target, ":start-time=183.250"},
			}
			for _, id := range []int64{2, 3} {
				library.Store(id)
				roots, err := Roots(t.Context(), cfg.Server)
				if err != nil || len(roots) != 2 || roots[0].LibraryID != id || roots[0].ID != 5 ||
					!roots[0].Available || roots[1].Available || roots[0].Prefix != prefix {
					t.Fatal(roots, err)
				}
				for _, selector := range []string{"marker_id=7", "start_ms=183250"} {
					for player, want := range arguments {
						link := "vidhutch://play?video_id=42&player=" + player + "&" + selector + tc.via + "&server=" + url.QueryEscape(server.URL)
						request, err := Parse([]string{link})
						if err != nil {
							t.Fatal(err)
						}
						plan, err := Resolve(t.Context(), cfg, request)
						if err != nil || plan != expected || cfg.Overrides[key] != tc.local {
							t.Fatalf("library %d, %s: %+v %v", id, link, plan, err)
						}
						if args := request.Arguments(plan.Target, plan.StartMS); !slices.Equal(args, want) {
							t.Fatalf("library %d, %s: %v", id, link, args)
						}
					}
				}
			}
		})
	}
}

func TestLocalPlayback(t *testing.T) {
	const prefix = "file:///D:/My%20Videos"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.RequestURI() {
		case "/api/roots":
			fmt.Fprintf(w, `[{"id":2,"library_id":1,"external_playback_prefix":%q}]`, prefix)
		case "/api/videos/42/external-start?marker_id=7":
			fmt.Fprintf(w, `{"media_root_id":2,"relative_path":"旅行/A #1%%20.mkv","external_playback_prefix":%q,"start_ms":12345}`, prefix)
		default:
			t.Errorf("unexpected request %s", r.URL.RequestURI())
		}
	}))
	defer server.Close()
	roots, err := Roots(t.Context(), server.URL)
	if err != nil || len(roots) != 1 || roots[0].Prefix != prefix {
		t.Fatal(roots, err)
	}
	key := Key(server.URL, 2)
	cfg := Settings{Server: server.URL, TrustedServers: map[string]bool{}, Overrides: map[string]string{}}
	req := Request{VideoID: 42, Player: "mpv", MarkerID: 7}
	plan, err := Resolve(t.Context(), cfg, req)
	if err != nil || !plan.Confirm || plan.Server != server.URL || plan.StartMS != 12345 ||
		plan.Target != `D:\My Videos\旅行\A #1%20.mkv` {
		t.Fatal(plan, err)
	}
	cfg.TrustedServers[plan.Server] = true
	if plan, err = Resolve(t.Context(), cfg, req); err != nil || plan.Confirm {
		t.Fatal(plan, err)
	}
	cfg.Overrides[key] = "file:///E:/"
	if plan, err = Resolve(t.Context(), cfg, req); err != nil || plan.Confirm || plan.Target != `E:\旅行\A #1%20.mkv` {
		t.Fatal(plan, err)
	}
	req.HTTP = true
	if plan, err = Resolve(t.Context(), cfg, req); err != nil || plan.Confirm || plan.Target != server.URL+"/api/videos/42/file" || plan.StartMS != 12345 {
		t.Fatal(plan, err)
	}
}

func TestServerTrustAndFullTrust(t *testing.T) {
	// Both servers have the same video and folder IDs, but independent paths.
	newServer := func(folder string) string {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var root int
			var prefix string
			switch r.URL.RequestURI() {
			case "/api/videos/1/external-start?start_ms=250":
				root, prefix = 1, "file:///D:/"+folder
			case "/api/videos/2/external-start?start_ms=250":
				root, prefix = 2, "smb://nas/"+folder
			default:
				t.Errorf("unexpected request %s", r.URL.RequestURI())
				http.NotFound(w, r)
				return
			}
			fmt.Fprintf(w, `{"media_root_id":%d,"relative_path":"clip.mp4","external_playback_prefix":%q,"start_ms":250}`, root, prefix)
		}))
		t.Cleanup(ts.Close)
		return ts.URL
	}
	first, second := newServer("First"), newServer("Second")
	cfg := Settings{Server: first + "/", TrustedServers: map[string]bool{}, Overrides: map[string]string{}}
	resolve := func(origin string, video int, once bool) Plan {
		t.Helper()
		link := fmt.Sprintf("vidhutch://play?video_id=%d&player=vlc&start_ms=250&server=%s", video, url.QueryEscape(origin))
		if once {
			link += "&via=http"
		}
		request, err := Parse([]string{link})
		if err != nil {
			t.Fatal(err)
		}
		plan, err := Resolve(t.Context(), cfg, request)
		if err != nil || plan.StartMS != 250 {
			t.Fatal(plan, err)
		}
		return plan
	}
	// In normal mode the link cannot override the configured server.
	firstPlan := resolve(second, 1, false)
	if !firstPlan.Confirm || firstPlan.Server != first || firstPlan.Target != `D:\First\clip.mp4` {
		t.Fatal(firstPlan)
	}
	cfg.TrustedServers[firstPlan.Server] = true
	if p := resolve(first, 2, false); p.Confirm || p.Target != `\\nas\First\clip.mp4` {
		t.Fatal(p)
	}
	cfg.Server = second
	if p := resolve(second, 1, true); p.Confirm || p.Target != second+"/api/videos/1/file" {
		t.Fatal(p)
	}
	if p := resolve(second, 1, false); !p.Confirm {
		t.Fatal("approval leaked between servers or from one-time HTTP")
	}

	cfg.FullTrust = true
	cfg.Server = ""
	cfg.Overrides[Key(first, 1)] = "file:///E:/Override"
	for _, tc := range []struct{ origin, target string }{
		{first, `E:\Override\clip.mp4`},
		{second, `D:\Second\clip.mp4`},
	} {
		p := resolve(tc.origin, 1, false)
		if p.Confirm || p.Server != tc.origin || p.Target != tc.target || p.FileURL != tc.origin+"/api/videos/1/file" {
			t.Fatal(p)
		}
	}
	cfg.Server = first
	if p := resolve(second, 2, false); p.Confirm || p.Target != `\\nas\Second\clip.mp4` {
		t.Fatal(p)
	}
	if p := resolve(second, 2, true); p.Confirm || p.Target != second+"/api/videos/2/file" {
		t.Fatal(p)
	}
	cfg.FullTrust, cfg.Server = false, second
	if p := resolve(second, 2, false); !p.Confirm {
		t.Fatal("full trust persisted approval after being disabled")
	}
	cfg.Server = first
	if p := resolve(first, 1, false); p.Confirm {
		t.Fatal("switching servers lost the original approval")
	}
}

func TestNoFallback(t *testing.T) {
	for _, tc := range []struct {
		status     int
		body, code string
	}{
		{200, `{"media_root_id":1,"relative_path":"a"}`, "invalid_response"},
		{200, `{"media_root_id":1,"relative_path":"a","start_ms":0}`, "invalid_response"},
		{200, `{"media_root_id":1,"relative_path":"../a","start_ms":12,"external_playback_prefix":"smb://nas/path"}`, "invalid_share"},
		{200, `{"media_root_id":1,"relative_path":"../a","start_ms":12,"external_playback_prefix":"file:///D:/Films"}`, "invalid_share"},
		{200, `{"media_root_id":1,"relative_path":"a.mkv","start_ms":12,"external_playback_prefix":"file://server/share"}`, "invalid_share"},
		{404, `{"code":"invalid_marker"}`, "invalid_marker"},
		{404, `{"code":"file_missing"}`, "file_missing"},
		{409, `{"code":"source_changed"}`, "source_changed"},
		{409, `{"code":"root_unavailable"}`, "unavailable"},
		{400, `{"code":"out_of_range"}`, "out_of_range"},
		{500, `{"code":"untrusted_message"}`, "invalid_response"},
		{302, "", "invalid_response"},
	} {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/other" {
				t.Error("followed redirect")
			}
			w.Header().Set("Location", "/other")
			w.WriteHeader(tc.status)
			fmt.Fprint(w, tc.body)
		}))
		for _, cfg := range []Settings{{Server: ts.URL}, {FullTrust: true}} {
			_, err := Resolve(t.Context(), cfg, Request{Server: ts.URL, VideoID: 1, Player: "mpv", StartMS: 12})
			if err == nil || err.Error() != tc.code {
				t.Errorf("expected %q, got %v", tc.code, err)
			}
		}
		ts.Close()
	}
}

func TestLanguages(t *testing.T) {
	if Language("en", "zh-CN") != "en" || Language("", "zh-SG") != "zh-CN" || Language("", "zh-Hans") != "zh-CN" || Language("", "fr") != "en" {
		t.Fatal("language selection")
	}
	if Language("", "fr", "zh-Hans", "en") != "zh-CN" || Language("", "en-GB", "zh-CN") != "en" {
		t.Fatal("preference order")
	}
	if Text("zh-CN", "unknown") != Text("zh-CN", "generic") {
		t.Error("unsafe fallback")
	}
	en, zh := locales["en"], locales["zh-CN"]
	if len(en) != len(zh) {
		t.Error("key counts differ")
	}
	re := regexp.MustCompile(`\{[A-Za-z]+\}`)
	for k, v := range en {
		a, b := re.FindAllString(v, -1), re.FindAllString(zh[k], -1)
		slices.Sort(a)
		slices.Sort(b)
		if strings.TrimSpace(zh[k]) == "" || !reflect.DeepEqual(a, b) {
			t.Errorf("locale mismatch %q", k)
		}
	}
}
