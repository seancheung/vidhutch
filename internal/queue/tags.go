package queue

import (
	"bytes"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"regexp"
	"regexp/syntax"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	invalidTagPattern        problem = "invalid_tag_pattern"
	invalidTagExclusion      problem = "invalid_tag_exclusion"
	ErrTagExtractionDisabled problem = "tag_extraction_disabled"
)

type TagExtraction struct {
	Enabled         bool   `json:"enabled"`
	Pattern         string `json:"pattern"`
	ExcludePattern  string `json:"exclude_pattern"`
	RemoveFromTitle bool   `json:"remove_from_title"`
	suffix, exclude *regexp.Regexp
}

// A pattern enables manual extraction. Enabled only controls extraction on scans.
func (t *TagExtraction) Configured() bool {
	return t != nil && strings.TrimSpace(t.Pattern) != ""
}

func ParseTagExtraction(raw []byte) (*TagExtraction, error) {
	if raw == nil {
		return nil, nil
	}
	var in struct {
		Enabled         *bool   `json:"enabled"`
		Pattern         *string `json:"pattern"`
		ExcludePattern  *string `json:"exclude_pattern"`
		RemoveFromTitle *bool   `json:"remove_from_title"`
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if !utf8.Valid(raw) || !json.Valid(raw) || d.Decode(&in) != nil ||
		in.Enabled == nil || in.Pattern == nil || in.ExcludePattern == nil || in.RemoveFromTitle == nil {
		return nil, invalidTagPattern
	}
	tags := &TagExtraction{
		Enabled: *in.Enabled, Pattern: *in.Pattern, ExcludePattern: *in.ExcludePattern,
		RemoveFromTitle: *in.RemoveFromTitle,
	}
	if !tags.Configured() {
		tags.Pattern = ""
		tags.Enabled = false
		return tags, nil
	}
	if err := tags.compile(); err != nil {
		return nil, err
	}
	return tags, nil
}

func (t *TagExtraction) compile() error {
	if len(t.Pattern) > 1024 || strings.IndexByte(t.Pattern, 0) >= 0 {
		return invalidTagPattern
	}
	// Validate the pattern on its own before anchoring all alternatives.
	expr, err := syntax.Parse(t.Pattern, syntax.Perl)
	if err != nil || expr.MaxCap() < 1 {
		return invalidTagPattern
	}
	t.suffix, err = regexp.Compile("(?:" + expr.String() + `)\z`)
	if err != nil {
		return invalidTagPattern
	}
	if t.ExcludePattern != "" {
		if len(t.ExcludePattern) > 1024 || strings.IndexByte(t.ExcludePattern, 0) >= 0 {
			return invalidTagExclusion
		}
		t.exclude, err = regexp.Compile(t.ExcludePattern)
		if err != nil {
			return invalidTagExclusion
		}
	}
	return nil
}

func (t *TagExtraction) Value() (driver.Value, error) {
	if t == nil {
		return nil, nil
	}
	raw, err := json.Marshal(t)
	return string(raw), err
}

func (t *TagExtraction) Scan(src any) error {
	raw, ok := src.(string)
	if !ok {
		return invalidTagPattern
	}
	parsed, err := ParseTagExtraction([]byte(raw))
	if err != nil {
		return err
	}
	*t = *parsed
	return nil
}

// TagKey mirrors the ASCII-only case folding of SQLite's NOCASE collation.
func TagKey(name string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + ('a' - 'A')
		}
		return r
	}, name)
}

func (t TagExtraction) extract(stem string) (string, []string) {
	names := []string{}
	if t.suffix == nil && t.compile() != nil {
		return stem, names
	}
	rest := stem
	var kept []string
	for rest != "" {
		match := t.suffix.FindStringSubmatchIndex(rest)
		if match == nil || match[0] == match[1] || match[2] < 0 {
			break
		}
		name := strings.TrimSpace(rest[match[2]:match[3]])
		if name == "" {
			break
		}
		if t.exclude != nil && t.exclude.MatchString(name) {
			// Keep the original delimiter and spelling, but continue to the left.
			kept = append(kept, rest[match[0]:])
		} else {
			names = append(names, name)
		}
		rest = rest[:match[0]]
	}
	if t.RemoveFromTitle {
		slices.Reverse(kept)
		stem = rest + strings.Join(kept, "")
	}
	// Prefer the first spelling in filename order when repeats differ in case.
	slices.Reverse(names)
	seen := make(map[string]bool, len(names))
	unique := names[:0]
	for _, name := range names {
		key := TagKey(name)
		if !seen[key] {
			unique = append(unique, name)
			seen[key] = true
		}
	}
	return stem, unique
}

// MissingTags applies the manual extraction rules even when extraction on scan is off.
func MissingTags(filename string, extraction *TagExtraction, linked []string) []string {
	if !extraction.Configured() {
		return []string{}
	}
	manual := *extraction
	manual.Enabled = true
	_, names := TitleRules(nil).Extract(filename, &manual)
	if len(names) == 0 || len(linked) == 0 {
		return names
	}
	existing := make(map[string]bool, len(linked))
	for _, name := range linked {
		existing[TagKey(name)] = true
	}
	return slices.DeleteFunc(names, func(name string) bool { return existing[TagKey(name)] })
}

// AddVideoTags links the supplied tags without replacing existing associations.
func AddVideoTags(tx *sql.Tx, videoID int64, names []string) error {
	_, err := addVideoTags(tx, videoID, names)
	return err
}

func addVideoTags(tx *sql.Tx, videoID int64, names []string) (bool, error) {
	stamp := now()
	changed := false
	for _, raw := range names {
		name := strings.TrimSpace(raw)
		if name == "" || len(name) > 4096 || strings.IndexByte(name, 0) >= 0 {
			return false, problem("invalid_request")
		}
		if _, err := tx.Exec("INSERT INTO tags(name,created_at) VALUES(?,?) ON CONFLICT(name) DO NOTHING", name, stamp); err != nil {
			return false, err
		}
		result, err := tx.Exec("INSERT OR IGNORE INTO video_tags SELECT ?,id FROM tags WHERE name=?", videoID, name)
		if err != nil {
			return false, err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return false, err
		}
		changed = changed || n > 0
	}
	return changed, nil
}
