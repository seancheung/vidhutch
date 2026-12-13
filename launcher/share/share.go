// Package share validates media root prefixes for the server and Windows launcher.
package share

import (
	"errors"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	ErrPrefix = errors.New("invalid media prefix")
	ErrPath   = errors.New("invalid relative media path")
)

// ValidHost accepts IP literals and ordinary DNS or single-label LAN hosts.
func ValidHost(host string) bool {
	if addr, err := netip.ParseAddr(host); err == nil {
		return addr.Zone() == ""
	}
	if len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(strings.TrimSuffix(host, "."), ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
				return false
			}
		}
	}
	return true
}

// ValidAuthority checks the authority of a parsed URL, including the port.
func ValidAuthority(u *url.URL) bool {
	if u.User != nil || !ValidHost(u.Hostname()) || strings.HasSuffix(u.Host, ":") {
		return false
	}
	if strings.Contains(u.Hostname(), ":") != strings.HasPrefix(u.Host, "[") {
		return false
	}
	if port := u.Port(); port != "" {
		p, err := strconv.ParseUint(port, 10, 16)
		return err == nil && p > 0
	}
	return true
}

func segment(s string) bool {
	return s != "" && s != "." && s != ".." && utf8.ValidString(s) &&
		!strings.ContainsAny(s, "/\\") && strings.IndexFunc(s, unicode.IsControl) < 0
}

// Only leave unreserved characters unescaped, including in names containing @.
func encode(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

// Normalize returns the database representation. An empty value selects HTTP.
func Normalize(prefix string) (string, error) {
	if prefix == "" {
		return "", nil
	}
	u, err := url.Parse(prefix)
	if err == nil && u.Scheme == "file" {
		drive, parts, err := fileParts(prefix)
		if err != nil {
			return "", err
		}
		for i, part := range parts {
			parts[i] = encode(part)
		}
		return "file:///" + drive + "/" + strings.Join(parts, "/"), nil
	}
	if err != nil || !ValidAuthority(u) || (u.Scheme != "smb" && u.Scheme != "ftp") ||
		strings.ContainsAny(prefix, "?#\\") || strings.IndexFunc(prefix, unicode.IsControl) >= 0 {
		return "", ErrPrefix
	}
	base := u.Scheme + "://" + strings.ToLower(u.Host)
	path := u.EscapedPath()
	if path == "/" || path == "" {
		if u.Scheme == "smb" {
			return "", ErrPrefix
		}
		return base, nil
	}
	parts := strings.Split(strings.TrimSuffix(strings.TrimPrefix(path, "/"), "/"), "/")
	for i, part := range parts {
		decoded, err := url.PathUnescape(part)
		if err != nil || !segment(decoded) {
			return "", ErrPrefix
		}
		parts[i] = encode(decoded)
	}
	return base + "/" + strings.Join(parts, "/"), nil
}

// Join appends a raw relative media path to a playback prefix. Never parse media
// names as URIs or decode percent signs supplied by the filesystem.
func Join(prefix, relative string) (string, error) {
	base, err := Normalize(prefix)
	if err != nil || base == "" {
		return "", ErrPrefix
	}
	parts := strings.Split(relative, "/")
	if len(parts[0]) >= 2 && parts[0][1] == ':' {
		return "", ErrPath
	}
	local := strings.HasPrefix(base, "file:///")
	for i, part := range parts {
		if !segment(part) || local && !windowsName(part) {
			return "", ErrPath
		}
		parts[i] = encode(part)
	}
	return strings.TrimSuffix(base, "/") + "/" + strings.Join(parts, "/"), nil
}
