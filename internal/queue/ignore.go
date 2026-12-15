package queue

import (
	"database/sql/driver"
	"encoding/json"
	"io/fs"
	"path"
	"strings"
	"unicode"

	"github.com/bmatcuk/doublestar/v4"
	"modernc.org/sqlite"
)

const invalidPattern problem = "invalid_ignore_pattern"

type IgnorePatterns []string

// Relink lookups must apply the same stored globs as the scanner before
// counting and paginating results. json_each supplies one rule at a time.
func init() {
	sqlite.MustRegisterDeterministicScalarFunction("vidhutch_ignored", 2,
		func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			pattern, ok := args[0].(string)
			relative, valid := args[1].(string)
			if !ok || !valid {
				return nil, invalidPattern
			}
			if (IgnorePatterns{pattern}).ignoresPath(relative, false) {
				return int64(1), nil
			}
			return int64(0), nil
		})
}

// ParseIgnorePatterns validates the entire list before any library changes
// are applied. A missing field keeps the old rules. An empty list clears them.
func ParseIgnorePatterns(raw []byte) (IgnorePatterns, error) {
	if raw == nil {
		return nil, nil
	}
	var patterns IgnorePatterns
	if json.Unmarshal(raw, &patterns) != nil || patterns == nil || len(patterns) > 256 {
		return nil, invalidPattern
	}
	for i, pattern := range patterns {
		pattern = strings.TrimSpace(pattern)
		glob := strings.TrimSuffix(pattern, "/")
		if len(pattern) > 1024 || glob == "." || !fs.ValidPath(glob) || strings.IndexFunc(glob, unicode.IsControl) >= 0 ||
			len(glob) > 1 && glob[1] == ':' || !doublestar.ValidatePattern(glob) {
			return nil, invalidPattern
		}
		// Multiple brace groups can multiply the alternatives for every
		// directory entry. Bound the work for these patterns.
		if strings.Count(glob, "{") > 1 && strings.Count(glob, ",") > 12 {
			return nil, invalidPattern
		}
		patterns[i] = pattern
	}
	return patterns, nil
}

func (patterns IgnorePatterns) Value() (driver.Value, error) {
	if patterns == nil {
		return nil, nil
	}
	raw, err := json.Marshal(patterns)
	return string(raw), err
}

func (patterns *IgnorePatterns) Scan(src any) error {
	raw, ok := src.(string)
	if !ok {
		return invalidPattern
	}
	var err error
	*patterns, err = ParseIgnorePatterns([]byte(raw))
	return err
}

// The walker prunes matching directories, so it only has to check the
// current entry. A trailing slash restricts a glob to directories.
func (patterns IgnorePatterns) ignores(relative string, dir bool) bool {
	name := path.Base(relative)
	if strings.HasPrefix(name, ".") || strings.EqualFold(name, "@eaDir") || strings.EqualFold(name, "#recycle") {
		return true
	}
	for _, pattern := range patterns {
		glob, dirOnly := strings.CutSuffix(pattern, "/")
		if dirOnly && !dir {
			continue
		}
		target := name
		if strings.Contains(glob, "/") {
			target = relative
		}
		if doublestar.MatchUnvalidated(glob, target) {
			return true
		}
	}
	return false
}

// Direct selections and catalog lookups must also check every parent
// directory that the walker would have skipped.
func (patterns IgnorePatterns) ignoresPath(relative string, dir bool) bool {
	for {
		if patterns.ignores(relative, dir) {
			return true
		}
		i := strings.LastIndexByte(relative, '/')
		if i < 0 {
			return false
		}
		relative, dir = relative[:i], true
	}
}
