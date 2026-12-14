package queue

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestMediaFailureDetailsAndRetries(t *testing.T) {
	q, dir := fixture(t)
	fake(t, filepath.Join(dir, "sample.mp4"))
	scanRoot(t, q, 1)
	fail := func(j job, err error) {
		t.Helper()
		check(t, q.write(func(tx *sql.Tx) error { return q.fail(tx, j, err) }))
	}
	detail := func(id int64) sql.NullString {
		t.Helper()
		return value[sql.NullString](t, q, "SELECT json_extract(payload,'$.error_detail') FROM jobs WHERE id=?", id)
	}

	probe := next(t, q, "probe")
	fail(probe, fmt.Errorf("%w: ffprobe: %w", probeFailed, context.DeadlineExceeded))
	expect(t, detail(probe.id).Valid, false)
	retried := next(t, q, "probe")
	expect(t, retried.id, probe.id)
	fail(retried, fmt.Errorf("%w: ffprobe: bad input", probeFailed))
	expect(t, detail(probe.id), sql.NullString{String: "ffprobe: bad input", Valid: true})
	retry, err := q.Retry(probe.id)
	check(t, err)
	expect(t, detail(retry).Valid, false)
	check(t, q.Cancel(retry))

	stmt(t, q, "UPDATE media_files SET status='ready',duration_ms=8000")
	position := int64(1234)
	id, err := q.GenerateThumbnail(1, nil, &position)
	check(t, err)
	thumb := next(t, q, "thumbnail")
	expect(t, thumb.id, id)
	const diagnostic = "ffmpeg: exit status 1\ninvalid \"packet\""
	fail(thumb, fmt.Errorf("frame at 1.234s: %w", fmt.Errorf("%w: %s", thumbnailFailed, diagnostic)))
	expect(t, value[string](t, q, "SELECT error_message FROM jobs WHERE id=?", id), "thumbnail_failed")
	retry, err = q.Retry(id)
	check(t, err)
	expect(t, detail(id), sql.NullString{String: "frame at 1.234s: " + diagnostic, Valid: true})
	expect(t, detail(retry).Valid, false)
	expect(t, value[int64](t, q, "SELECT json_extract(payload,'$.position_ms') FROM jobs WHERE id=?", retry), position)
}

func TestTaskDetailBoundaries(t *testing.T) {
	for _, err := range []error{thumbnailFailed, probeFailed, errors.New("private error"), fmt.Errorf("%w: private path", fileUnavailable)} {
		expect(t, mediaDiagnostic(err), "")
	}
	expect(t, mediaDiagnostic(fmt.Errorf("%w: ffprobe", toolMissing)), "ffprobe")
	expect(t, mediaDiagnostic(fmt.Errorf("missing frame: %w", thumbnailFailed)), "missing frame")
	raw := "frame at 1s\xff\x00" + strings.Repeat("失败", 5000) + "invalid input"
	detail := taskDetail(raw)
	if !utf8.ValidString(detail) || strings.ContainsRune(detail, 0) || len(detail) > 4096 ||
		!strings.HasPrefix(detail, "frame at 1s") || !strings.HasSuffix(detail, "invalid input") {
		t.Fatalf("invalid diagnostic (%d bytes)", len(detail))
	}
}

func TestToolDiagnosticsRetainStartAndEnd(t *testing.T) {
	var stderr toolDiagnostics
	for _, part := range []string{"first error\n", strings.Repeat("x", 65536), strings.Repeat("z", 4096), "last error"} {
		n, err := stderr.Write([]byte(part))
		check(t, err)
		expect(t, n, len(part))
	}
	detail := string(stderr.data)
	if len(detail) > 64<<10 || !strings.HasPrefix(detail, "first error") ||
		!strings.Contains(detail, "[stderr truncated]") || !strings.HasSuffix(detail, "last error") {
		t.Fatalf("invalid stderr excerpt (%d bytes)", len(detail))
	}
}

func TestMissingProbeToolLoggedWithJobID(t *testing.T) {
	q, dir := fixture(t)
	fake(t, filepath.Join(dir, "sample.mp4"))
	scanRoot(t, q, 1)
	t.Setenv("PATH", t.TempDir())
	var output bytes.Buffer
	defer log.SetOutput(log.Writer())
	log.SetOutput(&output)
	j := run(t, q, "probe", "failed")
	expect(t, value[string](t, q, "SELECT error_message FROM jobs WHERE id=?", j.id), "media_tool_missing")
	detail := value[string](t, q, "SELECT json_extract(payload,'$.error_detail') FROM jobs WHERE id=?", j.id)
	if !strings.Contains(detail, "ffprobe") || !strings.Contains(output.String(), fmt.Sprintf("job %d ", j.id)) ||
		!strings.Contains(output.String(), detail) {
		t.Fatal(detail, output.String())
	}
}
