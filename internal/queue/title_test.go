package queue

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTitleRulesParsing(t *testing.T) {
	for _, raw := range [][]byte{nil, []byte("[]")} {
		rules, err := ParseTitleRules(raw)
		check(t, err)
		stored, err := rules.Value()
		check(t, err)
		if raw == nil {
			expect(t, stored == nil, true)
		} else {
			expect(t, stored.(string), "[]")
		}
		expect(t, rules.Title("  Film.part.1.MP4"), "Film.part.1")
	}
	const literal = `{"mode":"text","pattern":" ","replacement":""}`
	for _, raw := range []string{"null", "{}", "[] true", "[", " ", "[" + strings.Repeat(literal+",", 32) + literal + "]"} {
		_, err := ParseTitleRules([]byte(raw))
		if Code(err) != "invalid_title_rule" || InvalidTitleRuleIndex(err) != 0 {
			t.Fatalf("invalid rule list %.80q: %v, row %d", raw, err, InvalidTitleRuleIndex(err))
		}
	}
	for _, row := range []string{
		"null", "1", "{}", "[]", `{"mode":"text","pattern":"x"}`,
		`{"mode":"text","pattern":"x","replacement":null}`,
		`{"mode":"text","pattern":1,"replacement":""}`,
		`{"mode":"text","pattern":"","replacement":""}`,
		`{"mode":"text","pattern":"x","replacement":"\u0000"}`,
		`{"mode":"regex","pattern":"[","replacement":""}`,
		`{"mode":"unknown","pattern":"x","replacement":""}`,
		`{"mode":"text","pattern":"x","replacement":"","extra":false}`,
		strings.Replace(literal, `" "`, `"`+strings.Repeat("片", 342)+`"`, 1),
		strings.Replace(literal, `""`, `"`+strings.Repeat("x", 1025)+`"`, 1),
	} {
		_, err := ParseTitleRules([]byte("[" + literal + "," + row + "]"))
		if Code(err) != "invalid_title_rule" || InvalidTitleRuleIndex(fmt.Errorf("preview: %w", err)) != 2 {
			t.Fatalf("invalid second rule %q: %v", row, err)
		}
	}
}

func TestTitleRulesReplacement(t *testing.T) {
	text := func(pattern, replacement string) TitleRule {
		return TitleRule{Mode: "text", Pattern: pattern, Replacement: replacement}
	}
	regex := func(pattern, replacement string) TitleRule {
		return TitleRule{Mode: "regex", Pattern: pattern, Replacement: replacement}
	}
	for _, test := range []struct {
		filename string
		rules    TitleRules
		want     string
	}{
		{"  A.1[HD].[HD]  .mkv", TitleRules{text("[HD]", "$1")}, "A.1$1.$1"},
		{"A_01 B_22.mp4", TitleRules{text("_", ""), regex(`(?P<part>[A-Z])([0-9]+)`, "$2-${part}")}, "01-A 22-B"},
		{"电 影.MOV", TitleRules{text(" ", ""), regex("^|$", "·")}, "·电影·"},
		{"ABC.mp4", TitleRules{text("ABC", ""), regex("^$", "new")}, "new"},
		{"Film.Part.2.mkv", TitleRules{regex(".+", "   ")}, "Film.Part.2"},
		{"Show.ts", TitleRules{text("Show", strings.Repeat("x", 1024)), text("x", "xxxxx")}, "Show"},
		{"Show.ts", TitleRules{text("Show", strings.Repeat("x", 1024)), regex("(.+)", "$1$1$1$1$1")}, "Show"},
	} {
		raw, err := json.Marshal(test.rules)
		check(t, err)
		var rules TitleRules
		check(t, rules.Scan(string(raw)))
		expect(t, rules.Title(test.filename), test.want)
		stored, err := rules.Value()
		check(t, err)
		expect(t, stored.(string), string(raw))
	}
}

func TestScanSnapshotsTitleRulesOnlyForNewVideos(t *testing.T) {
	q, dir := fixture(t)
	setRules := func(prefix string) {
		t.Helper()
		rules, err := ParseTitleRules([]byte(`[{"mode":"regex","pattern":"^clip-","replacement":"` + prefix + `"}]`))
		check(t, err)
		stmt(t, q, "UPDATE media_libraries SET title_rules=? WHERE id=1", rules)
	}
	old := filepath.Join(dir, "clips", "clip-one.mp4")
	fake(t, old)
	fake(t, filepath.Join(dir, "clip-two.mp4"))
	setRules("Old ")
	_, err := q.Scan(1)
	check(t, err)
	setRules("New ")
	run(t, q, "scan", "completed")
	expect(t, value[int](t, q, "SELECT count(*) FROM videos WHERE title LIKE 'Old %' AND title_edited=0"), 2)

	stmt(t, q, "UPDATE videos SET title='Manual',title_edited=1 WHERE title='Old two'")
	check(t, os.WriteFile(old, []byte("changed"), 0644))
	fake(t, filepath.Join(dir, "clip-three.mp4"))
	scanRoot(t, q, 1)
	expect(t, value[int](t, q, "SELECT count(*) FROM videos WHERE title IN ('Old one','New three') AND title_edited=0"), 2)
	expect(t, value[int](t, q, "SELECT count(*) FROM videos WHERE title='Manual' AND title_edited=1"), 1)
}
