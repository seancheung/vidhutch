package queue

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTagExtractionSettings(t *testing.T) {
	omitted, err := ParseTagExtraction(nil)
	check(t, err)
	expect(t, omitted, nil)
	q, _ := fixture(t)
	var defaults TagExtraction
	check(t, q.db.QueryRow("SELECT tag_extraction FROM media_libraries").Scan(&defaults))
	expect(t, defaults.Enabled, false)
	expect(t, defaults.Pattern, "")
	expect(t, defaults.Configured(), false)
	expect(t, defaults.ExcludePattern, "")
	expect(t, defaults.RemoveFromTitle, true)
	expect(t, len(MissingTags("Film.Part.one.42.mp4", &defaults, nil)), 0)
	defaults.Pattern = `\.([a-z0-9]+)$`
	expect(t, defaults.Configured(), true)
	expect(t, strings.Join(MissingTags("Film.Part.one.42.mp4", &defaults, nil), ","), "one,42")
	defaults.Enabled = true
	title, names := TitleRules(nil).Extract("Film.Part.one.42.mp4", &defaults)
	expect(t, title, "Film.Part")
	expect(t, strings.Join(names, ","), "one,42")

	const valid = `{"enabled":true,"pattern":" ([a-z]+) ","exclude_pattern":" x ","remove_from_title":false}`
	settings, err := ParseTagExtraction([]byte(valid))
	check(t, err)
	stored, err := settings.Value()
	check(t, err)
	expect(t, stored.(string), valid)
	for _, raw := range []string{
		"", "null", "[]", "{}", valid + " true", strings.Replace(valid, "true", "null", 1),
		strings.Replace(valid, `"remove_from_title":false`, `"unknown":true`, 1),
		strings.Replace(valid, `"enabled":`, `"extra":0,"enabled":`, 1),
		strings.Replace(valid, `"exclude_pattern":" x ",`, "", 1),
	} {
		_, err := ParseTagExtraction([]byte(raw))
		expect(t, Code(err), "invalid_tag_pattern")
	}
	for _, pattern := range []string{"[", "(?:abc)", "abc)|(def", "(a)\x00", strings.Repeat("片", 342) + "(x)"} {
		raw, err := json.Marshal(TagExtraction{Pattern: pattern})
		check(t, err)
		_, err = ParseTagExtraction(raw)
		expect(t, Code(err), "invalid_tag_pattern")
	}
	for _, pattern := range []string{"[", "x\x00", strings.Repeat("x", 1025)} {
		raw, err := json.Marshal(TagExtraction{Pattern: "(x)", ExcludePattern: pattern})
		check(t, err)
		_, err = ParseTagExtraction(raw)
		expect(t, Code(err), "invalid_tag_exclusion")
	}
}

func TestEmptyTagPatternLeavesTitlesAndTagsAlone(t *testing.T) {
	for _, pattern := range []string{"", " \t\n", "　"} {
		raw, err := json.Marshal(TagExtraction{Enabled: true, Pattern: pattern, ExcludePattern: "[", RemoveFromTitle: true})
		check(t, err)
		settings, err := ParseTagExtraction(raw)
		check(t, err)
		expect(t, settings.Pattern, "")
		expect(t, settings.Enabled, false)
		expect(t, settings.Configured(), false)
		title, names := TitleRules(nil).Extract("Film.lake.sun.mp4", settings)
		expect(t, title, "Film.lake.sun")
		expect(t, len(names), 0)
		expect(t, len(MissingTags("Film.lake.sun.mp4", settings, nil)), 0)
	}
}

func TestGenerateFilenameTags(t *testing.T) {
	rules, err := ParseTitleRules([]byte(`[{"mode":"regex","pattern":"^clip-(.+)\\.1080p$","replacement":"$1 HD"}]`))
	check(t, err)
	for _, test := range []struct {
		filename, pattern, exclude string
		remove                     bool
		title, names               string
	}{
		{"clip-Film.red.1080p.blue.mp4", `\.([a-z0-9]+)`, "^1080p$", true, "Film HD", "red,blue"},
		{"Film.one.1080p.two.2024.mkv", `\.([a-z0-9]+)`, "^([0-9]+p?)$", true, "Film.1080p.2024", "one,two"},
		{"Film.one.two.mkv", `\.([a-z]+)`, "", false, "Film.one.two", "one,two"},
		{"Film.one.OTHER.two.mkv", `\.([a-z]+)`, "", true, "Film.one.OTHER", "two"},
		{"Film[Hike][夜景][hike][Ü][ü].mkv", `\[([^\]]+)\]`, "", true, "Film", "Hike,夜景,Ü,ü"},
		{"Film-[ A ]-[ B ].MOV", `-\[([^\]]+)(\])`, "^A$", true, "Film-[ A ]", "B"},
		{"film.abc text.mp4", `\.(abc)|def`, "", true, "film.abc text", ""},
		{"Film.one.mp4", "()$", "", true, "Film.one", ""},
		{"Film.one.mp4", `\.(a)?one`, "", true, "Film.one", ""},
		{"Film.mp4", "(.+)", "", true, "Film", "Film"},
	} {
		extraction := TagExtraction{Enabled: true, Pattern: test.pattern, ExcludePattern: test.exclude, RemoveFromTitle: test.remove}
		title, tags := rules.Extract(test.filename, &extraction)
		if title != test.title || tags == nil || strings.Join(tags, ",") != test.names {
			t.Errorf("%q: got %q with tags %v", test.filename, title, tags)
		}
	}
	for _, extraction := range []*TagExtraction{nil, {Pattern: `\.([a-z]+)`, RemoveFromTitle: true}} {
		title, names := rules.Extract("Film.one.mp4", extraction)
		expect(t, title, "Film.one")
		expect(t, len(names), 0)
	}
}

func TestScanAddsTagsOnlyWhenCreatingVideo(t *testing.T) {
	q, dir := fixture(t)
	file := filepath.Join(dir, "Film.hike.night.hike.mp4")
	fake(t, file)
	stmt(t, q, "UPDATE media_libraries SET tag_extraction=?", &TagExtraction{
		Enabled: true, Pattern: `\.([a-z0-9]+)$`, RemoveFromTitle: true,
	})
	_, err := q.Scan(1)
	check(t, err)
	stmt(t, q, `UPDATE media_libraries SET tag_extraction=json_set(tag_extraction,'$.enabled',json('false'))`)
	run(t, q, "scan", "completed")
	expect(t, value[string](t, q, "SELECT title FROM videos"), "Film")
	expect(t, value[int](t, q, "SELECT count(*) FROM video_tags"), 2)
	check(t, q.write(func(tx *sql.Tx) error {
		return AddVideoTags(tx, 1, []string{" HIKE ", "manual", "MANUAL"})
	}))
	expect(t, value[int](t, q, "SELECT count(*) FROM tags"), 3)
	stmt(t, q, "DELETE FROM video_tags WHERE tag_id=(SELECT id FROM tags WHERE name='night')")
	fake(t, filepath.Join(dir, "Other.walk.mp4"))
	scanRoot(t, q, 1)
	expect(t, value[string](t, q, "SELECT title FROM videos WHERE id=2"), "Other.walk")

	stmt(t, q, `UPDATE media_libraries SET tag_extraction=json_set(tag_extraction,'$.enabled',json('true'))`)
	keepManual := func() {
		t.Helper()
		scanRoot(t, q, 1)
		expect(t, value[string](t, q, `SELECT group_concat(name,',' ORDER BY name) FROM tags
			JOIN video_tags ON tags.id=tag_id WHERE video_id=1`), "hike,manual")
		expect(t, value[int](t, q, "SELECT count(*) FROM video_tags WHERE video_id=2"), 0)
	}
	keepManual()
	check(t, os.WriteFile(file, []byte("changed"), 0644))
	keepManual()
	check(t, os.Remove(file))
	keepManual()
	expect(t, value[string](t, q, "SELECT status FROM media_files WHERE id=1"), "missing")
	fake(t, file)
	keepManual()
	for _, name := range []string{"  ", "invalid\x00tag", strings.Repeat("a", 4097)} {
		err := q.write(func(tx *sql.Tx) error { return AddVideoTags(tx, 1, []string{"temporary", name}) })
		expect(t, Code(err), "invalid_request")
	}
	expect(t, value[int](t, q, "SELECT count(*) FROM tags WHERE name='temporary'"), 0)
}
