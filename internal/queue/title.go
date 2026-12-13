package queue

import (
	"bytes"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	invalidTitleRule problem = "invalid_title_rule"
	maxTitleBytes            = 4096
)

type TitleRule struct {
	Mode        string `json:"mode"`
	Pattern     string `json:"pattern"`
	Replacement string `json:"replacement"`
	expression  *regexp.Regexp
}

type TitleRules []TitleRule

type invalidRuleAt int

func (invalidRuleAt) Error() string { return invalidTitleRule.Error() }
func (invalidRuleAt) Unwrap() error { return invalidTitleRule }

// InvalidTitleRuleIndex returns the one-based row, or zero for a list error.
func InvalidTitleRuleIndex(err error) int {
	var index invalidRuleAt
	errors.As(err, &index)
	return int(index)
}

// ParseTitleRules compiles each expression once for all filenames in a scan.
// An omitted list keeps the library setting, while [] clears it.
func ParseTitleRules(raw []byte) (TitleRules, error) {
	if raw == nil {
		return nil, nil
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if start, err := d.Token(); err != nil || start != json.Delim('[') || !utf8.Valid(raw) || !json.Valid(raw) {
		return nil, invalidTitleRule
	}
	rules := TitleRules{}
	for d.More() {
		if len(rules) == 32 {
			return nil, invalidTitleRule
		}
		// An empty replacement removes matches. A missing or null value is invalid.
		var in struct {
			Mode        string  `json:"mode"`
			Pattern     string  `json:"pattern"`
			Replacement *string `json:"replacement"`
		}
		if d.Decode(&in) != nil || in.Replacement == nil || in.Mode != "text" && in.Mode != "regex" ||
			in.Pattern == "" || len(in.Pattern) > 1024 || len(*in.Replacement) > 1024 ||
			strings.IndexByte(in.Pattern, 0) >= 0 || strings.IndexByte(*in.Replacement, 0) >= 0 {
			return nil, invalidRuleAt(len(rules) + 1)
		}
		rule := TitleRule{Mode: in.Mode, Pattern: in.Pattern, Replacement: *in.Replacement}
		if rule.Mode == "regex" {
			var err error
			if rule.expression, err = regexp.Compile(rule.Pattern); err != nil {
				return nil, invalidRuleAt(len(rules) + 1)
			}
		}
		rules = append(rules, rule)
	}
	return rules, nil
}

func (rules TitleRules) Value() (driver.Value, error) {
	if rules == nil {
		return nil, nil
	}
	raw, err := json.Marshal(rules)
	return string(raw), err
}

func (rules *TitleRules) Scan(src any) error {
	raw, ok := src.(string)
	if !ok {
		return invalidTitleRule
	}
	var err error
	*rules, err = ParseTitleRules([]byte(raw))
	return err
}

func (rules TitleRules) Title(filename string) string {
	title, _ := rules.Extract(filename, nil)
	return title
}

// Extract removes the extension once, then extracts tags before applying title rules.
func (rules TitleRules) Extract(filename string, extraction *TagExtraction) (string, []string) {
	stem := strings.TrimSuffix(filename, path.Ext(filename))
	title, tags := stem, []string{}
	if extraction.Configured() && extraction.Enabled {
		title, tags = extraction.extract(stem)
	}
	fallback := strings.TrimSpace(title)
	if fallback == "" {
		fallback = strings.TrimSpace(stem)
	}
	if fallback == "" {
		fallback = strings.TrimSpace(filename)
	}
	return rules.apply(title, fallback), tags
}

func (rules TitleRules) apply(title, fallback string) string {
	for _, rule := range rules {
		if rule.expression != nil {
			// Go advances past zero-width matches and expands capture references.
			title = rule.expression.ReplaceAllString(title, rule.Replacement)
		} else {
			growth := len(rule.Replacement) - len(rule.Pattern)
			if growth > 0 && len(title)+growth*strings.Count(title, rule.Pattern) > maxTitleBytes {
				return fallback
			}
			title = strings.ReplaceAll(title, rule.Pattern, rule.Replacement)
		}
		// Stop at the first oversized result before a later rule can amplify it.
		if len(title) > maxTitleBytes {
			return fallback
		}
	}
	title = strings.TrimSpace(title)
	if title == "" {
		return fallback
	}
	return title
}
