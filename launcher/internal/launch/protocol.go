// Package launch contains the platform-independent launcher and its protocol.
package launch

import (
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	"vidhutch/launcher/share"
)

var (
	ErrRequest    = errors.New("invalid_request")
	ErrPlayer     = errors.New("missing_player")
	ErrServer     = errors.New("invalid_server")
	ErrResponse   = errors.New("invalid_response")
	ErrShare      = errors.New("invalid_share")
	ErrConnection = errors.New("connection")
	ErrEmpty      = errors.New("empty_roots")
)

type Request struct {
	Server   string
	VideoID  int64
	Player   string
	StartMS  int64
	MarkerID int64
	HTTP     bool
}

// Parse accepts a web origin and a fixed set of playback selectors. Media
// paths, player switches and the trust mode never come from the link.
func Parse(args []string) (Request, error) {
	if len(args) != 1 || len(args[0]) > 1024 {
		return Request{}, ErrRequest
	}
	action, query, ok := strings.Cut(args[0], "?")
	if !ok || (action != "vidhutch://play" && action != "vidhutch://play/") {
		return Request{}, ErrRequest
	}
	fields := make(map[string]string)
	for _, pair := range strings.Split(query, "&") {
		key, val, found := strings.Cut(pair, "=")
		if !found || val == "" || fields[key] != "" {
			return Request{}, ErrRequest
		}
		switch key {
		case "server":
			raw, err := url.QueryUnescape(val)
			if err != nil {
				return Request{}, ErrRequest
			}
			val, err = serverOrigin(raw)
			if err != nil {
				return Request{}, ErrRequest
			}
		case "video_id", "marker_id", "start_ms":
			n, err := strconv.ParseUint(val, 10, 63)
			if err != nil || (key != "start_ms" && n == 0) {
				return Request{}, ErrRequest
			}
		case "player":
			if val != "mpv" && val != "vlc" {
				return Request{}, ErrRequest
			}
		case "via":
			if val != "http" {
				return Request{}, ErrRequest
			}
		default:
			return Request{}, ErrRequest
		}
		fields[key] = val
	}
	if fields["server"] == "" || fields["player"] == "" || fields["video_id"] == "" || (fields["start_ms"] == "") == (fields["marker_id"] == "") {
		return Request{}, ErrRequest
	}
	id := func(key string) int64 {
		n, _ := strconv.ParseInt(fields[key], 10, 64)
		return n
	}
	return Request{
		Server: fields["server"], VideoID: id("video_id"), Player: fields["player"],
		StartMS: id("start_ms"), MarkerID: id("marker_id"), HTTP: fields["via"] == "http",
	}, nil
}

// The browser sends location.origin, never an API path or a media URL.
func serverOrigin(raw string) (string, error) {
	_, authority, ok := strings.Cut(strings.TrimSuffix(raw, "/"), "://")
	if !ok || strings.ContainsAny(authority, "/%") {
		return "", ErrServer
	}
	return Server(raw)
}

func (r Request) query() string {
	if r.MarkerID > 0 {
		return "marker_id=" + strconv.FormatInt(r.MarkerID, 10)
	}
	return "start_ms=" + strconv.FormatInt(r.StartMS, 10)
}

func (r Request) Arguments(target string, startMS int64) []string {
	seconds := fmt.Sprintf("%d.%03d", startMS/1000, startMS%1000)
	if r.Player == "mpv" {
		return []string{"--resume-playback=no", "--start=+" + seconds, "--", target}
	}
	return []string{"--no-one-instance", "--qt-continue=0", target, ":start-time=" + seconds}
}

// Server pins the origin and optional reverse proxy base path. Reject parts
// that could change the meaning of the API URLs appended below it.
func Server(base string) (string, error) {
	u, err := url.Parse(base)
	if err != nil || !share.ValidAuthority(u) || (u.Scheme != "http" && u.Scheme != "https") || strings.ContainsAny(base, "?#\\") {
		return "", ErrServer
	}
	u.Host = strings.ToLower(u.Host)
	if u.Scheme == "http" && u.Port() == "80" || u.Scheme == "https" && u.Port() == "443" {
		u.Host = strings.TrimSuffix(u.Host, ":"+u.Port())
	}
	u.Path = strings.TrimSuffix(u.Path, "/")
	if u.Path != "" && (!filepath.IsLocal(strings.TrimPrefix(u.Path, "/")) || strings.Contains(u.Path, "..") || strings.ContainsAny(u.Path, "\\\r\n\x00")) {
		return "", ErrServer
	}
	return strings.TrimSuffix(u.String(), "/"), nil
}

func sharedTarget(prefix, relative string) (string, error) {
	addr, err := share.Join(prefix, relative)
	if err != nil {
		return "", ErrShare
	}
	if strings.HasPrefix(addr, "file:///") {
		local, err := share.LocalPath(addr)
		if err != nil {
			return "", ErrShare
		}
		return local, nil
	}
	u, err := url.Parse(addr)
	if err != nil {
		return "", ErrShare
	}
	if u.Scheme != "smb" || strings.Contains(u.Host, ":") {
		return addr, nil
	}
	// A standard SMB share can use Windows credentials and works even if the
	// player's own SMB module is absent. Never accept device or stream paths.
	for _, s := range strings.Split(strings.TrimPrefix(u.Path, "/"), "/") {
		if !filepath.IsLocal(s) || strings.ContainsAny(s, ":*?\"<>|") || strings.HasSuffix(s, ".") || strings.HasSuffix(s, " ") {
			return "", ErrShare
		}
	}
	return "\\\\" + u.Host + strings.ReplaceAll(u.Path, "/", "\\"), nil
}
