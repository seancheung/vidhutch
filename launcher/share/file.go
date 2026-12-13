package share

import (
	"net/url"
	"strings"
)

// Check Windows names on the server too, even when it runs on Linux.
// Device names are reserved even with extensions. Colons can select streams.
func windowsName(name string) bool {
	if strings.ContainsAny(name, ":*?\"<>|") || strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return false
	}
	stem, _, _ := strings.Cut(name, ".")
	stem = strings.ToUpper(strings.TrimRight(stem, " "))
	switch stem {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return false
	}
	if strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT") {
		switch stem[3:] {
		case "1", "2", "3", "4", "5", "6", "7", "8", "9", "¹", "²", "³":
			return false
		}
	}
	return true
}

// fileParts accepts a drive-qualified local URI, including the common
// file://D:/Videos shorthand. Split before decoding so escaped separators
// can never change the selected directory.
func fileParts(uri string) (string, []string, error) {
	scheme, raw, ok := strings.Cut(uri, "://")
	if !ok || !strings.EqualFold(scheme, "file") || strings.ContainsAny(raw, "?#\\") {
		return "", nil, ErrPrefix
	}
	drive, rest, ok := strings.Cut(raw, "/")
	if drive == "" || strings.EqualFold(drive, "localhost") {
		drive, rest, ok = strings.Cut(rest, "/")
	}
	drive, err := url.PathUnescape(drive)
	if err != nil || !ok || len(drive) != 2 || drive[1] != ':' ||
		!(drive[0] >= 'a' && drive[0] <= 'z' || drive[0] >= 'A' && drive[0] <= 'Z') {
		return "", nil, ErrPrefix
	}
	drive = strings.ToUpper(drive)
	if rest == "" {
		return drive, nil, nil
	}
	parts := strings.Split(strings.TrimSuffix(rest, "/"), "/")
	for i, part := range parts {
		decoded, err := url.PathUnescape(part)
		if err != nil || !segment(decoded) || !windowsName(decoded) {
			return "", nil, ErrPrefix
		}
		parts[i] = decoded
	}
	return drive, parts, nil
}

// LocalPath returns a native absolute path for the Windows player's argv.
func LocalPath(uri string) (string, error) {
	drive, parts, err := fileParts(uri)
	if err != nil {
		return "", err
	}
	return drive + "\\" + strings.Join(parts, "\\"), nil
}
