package launch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"vidhutch/launcher/share"
)

// Trust applies to a server, while playback overrides apply to individual
// folders on that server. Both are local to this Windows user.
type Settings struct {
	Server         string            `json:"server"`
	FullTrust      bool              `json:"full_trust"`
	Language       string            `json:"language"`
	MPV            string            `json:"mpv"`
	VLC            string            `json:"vlc"`
	Overrides      map[string]string `json:"overrides"`
	TrustedServers map[string]bool   `json:"trusted_servers"`
}

func Key(server string, id int64) string {
	return server + "#" + strconv.FormatInt(id, 10)
}

type Root struct {
	ID        int64  `json:"id"`
	LibraryID int64  `json:"library_id"`
	Name      string `json:"name"`
	MountPath string `json:"mount_path"`
	Prefix    string `json:"external_playback_prefix"`
	Enabled   bool   `json:"enabled"`
	Available bool   `json:"available"`
}

type startResponse struct {
	RootID int64  `json:"media_root_id"`
	Start  *int64 `json:"start_ms"`
	Path   string `json:"relative_path"`
	Prefix string `json:"external_playback_prefix"`
}

type Plan struct {
	StartMS int64
	Target  string
	FileURL string
	Server  string
	Confirm bool
}

var client = &http.Client{
	Transport:     &http.Transport{DisableKeepAlives: true},
	Timeout:       8 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func get(ctx context.Context, target string, result any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return ErrServer
	}
	resp, err := client.Do(req)
	if err != nil {
		return ErrConnection
	}
	defer resp.Body.Close()
	const bound = 1 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, bound+1))
	if err != nil || len(body) > bound {
		return ErrResponse
	}
	if resp.StatusCode != http.StatusOK {
		var failure struct{ Code string }
		if json.Unmarshal(body, &failure) == nil {
			switch failure.Code {
			case "invalid_request", "file_missing", "invalid_marker", "out_of_range", "not_found", "unavailable", "source_changed":
				return errors.New(failure.Code)
			case "root_unavailable", "file_unavailable":
				return errors.New("unavailable")
			}
		}
		return ErrResponse
	}
	if json.Unmarshal(body, result) != nil {
		return ErrResponse
	}
	return nil
}

func Roots(ctx context.Context, base string) ([]Root, error) {
	base, err := Server(base)
	if err != nil {
		return nil, err
	}
	var roots []Root
	if err = get(ctx, base+"/api/roots", &roots); err != nil {
		return nil, err
	}
	if len(roots) == 0 {
		return nil, ErrEmpty
	}
	for i, r := range roots {
		prefix, err := share.Normalize(r.Prefix)
		if err != nil || r.ID <= 0 || r.LibraryID <= 0 {
			return nil, ErrResponse
		}
		roots[i].Prefix = prefix
	}
	return roots, nil
}

func Resolve(ctx context.Context, cfg Settings, request Request) (Plan, error) {
	// Only a local opt-in lets a link choose the server to contact.
	address := cfg.Server
	if cfg.FullTrust {
		address = request.Server
	}
	base, err := Server(address)
	if err != nil {
		return Plan{}, err
	}
	video := fmt.Sprintf("%s/api/videos/%d", base, request.VideoID)
	var data startResponse
	if err = get(ctx, video+"/external-start?"+request.query(), &data); err != nil {
		return Plan{}, err
	}
	if data.Start == nil || *data.Start < 0 || data.RootID <= 0 || data.Path == "" ||
		(request.MarkerID == 0 && *data.Start != request.StartMS) {
		return Plan{}, ErrResponse
	}
	p := Plan{StartMS: *data.Start, FileURL: video + "/file", Target: video + "/file", Server: base}
	override := cfg.Overrides[Key(base, data.RootID)]
	if request.HTTP || override == "http" {
		return p, nil
	}
	if override != "" {
		data.Prefix = override
	}
	if data.Prefix == "" {
		return p, nil
	}
	p.Target, err = sharedTarget(data.Prefix, data.Path)
	if err != nil {
		return Plan{}, err
	}
	p.Confirm = !cfg.FullTrust && !cfg.TrustedServers[base]
	return p, nil
}
