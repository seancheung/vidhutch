package queue

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestFrameRecoveryOrder(t *testing.T) {
	g := newGridSampler(ThumbnailSettings{Rows: 1, Cols: 3}, 60000)
	target := g.positions(1)
	good := image.NewRGBA(image.Rect(0, 0, 1, 1))
	bad := fmt.Errorf("%w: ffmpeg: damaged packet", thumbnailFailed)
	type attempt struct {
		at      float64
		precise bool
	}
	for _, tc := range []struct {
		capture bool
		want    []attempt
	}{
		{false, []attempt{{30, false}, {30, true}}},
		{false, []attempt{{30, false}, {30, true}, {target[1], false}, {target[2], false}}},
		{true, []attempt{{6, false}, {6, true}, {5.96, false}, {6.04, false}, {5.75, false}}},
	} {
		var calls []attempt
		read := func(at float64, precise bool) (image.Image, error) {
			calls = append(calls, attempt{at, precise})
			if len(calls) == len(tc.want) {
				return good, nil
			}
			return nil, bad
		}
		var got image.Image
		var err error
		if tc.capture {
			got, err = capture(6000, 12000, read)
		} else {
			got, err = g.choose(1, read)
		}
		check(t, err)
		if got != good || !slices.Equal(calls, tc.want) {
			t.Fatalf("got %v, want %v", calls, tc.want)
		}
	}
	for _, position := range []int64{0, 12000} {
		calls := 0
		got, err := capture(position, 12000, func(at float64, precise bool) (image.Image, error) {
			calls++
			if at < 0 || at > 12 {
				t.Fatalf("capture outside timeline at %f", at)
			}
			if at == 0 || at == 12 {
				return nil, bad
			}
			return good, nil
		})
		check(t, err)
		expect(t, calls, 3)
		expect[image.Image](t, got, good)
	}
	// Keep a black candidate if all alternatives fail to decode.
	g.FilterBlackFrames = true
	kept, err := g.choose(0, func(at float64, precise bool) (image.Image, error) {
		if at == 0 {
			return good, nil
		}
		return nil, bad
	})
	check(t, err)
	expect[image.Image](t, kept, good)
}

func TestFrameRecoveryStopsOnTerminalError(t *testing.T) {
	p := ThumbnailSettings{Rows: 1, Cols: 3}
	g := newGridSampler(p, 60000)
	for _, stop := range []error{yieldToPlayback, toolMissing, conflict, sourceChanged, context.Canceled,
		fmt.Errorf("%w: %w", thumbnailFailed, context.DeadlineExceeded)} {
		calls := 0
		read := func(float64, bool) (image.Image, error) {
			calls++
			return nil, stop
		}
		_, err := composeGrid(p, func(i int) (image.Image, error) {
			if i == 0 {
				return image.NewRGBA(image.Rect(0, 0, 2, 2)), nil
			}
			return g.choose(i, read)
		})
		expect(t, err, stop)
		expect(t, calls, 1)
		_, err = capture(1000, 5000, read)
		expect(t, err, stop)
		expect(t, calls, 2)
	}
}

func TestGridFillsGapsFromNearestSuccessfulCells(t *testing.T) {
	p := ThumbnailSettings{Rows: 2, Cols: 3}
	bad := fmt.Errorf("%w: ffmpeg: corrupted stream", thumbnailFailed)
	got, err := composeGrid(p, func(i int) (image.Image, error) {
		if i != 1 && i != 4 {
			return nil, bad
		}
		frame := image.NewGray(image.Rect(0, 0, i+1, i+1))
		for j := range frame.Pix {
			frame.Pix[j] = byte(50 * i)
		}
		return frame, nil
	})
	check(t, err)
	expect(t, got.Bounds(), image.Rect(0, 0, 6, 4))
	for i, want := range []uint8{50, 50, 50, 200, 200, 200} {
		expect(t, got.RGBAAt(2*(i%3)+1, 2*(i/3)+1).R, want)
	}
	calls := 0
	g := newGridSampler(p, 60000)
	got, err = composeGrid(p, func(i int) (image.Image, error) {
		return g.choose(i, func(at float64, precise bool) (image.Image, error) {
			calls++
			if i == 2 && precise {
				return nil, bad
			}
			return nil, fmt.Errorf("%w: %w", thumbnailFailed, noToolOutput)
		})
	})
	expect(t, calls, 6*6)
	if got != nil || !errors.Is(err, bad) || !strings.Contains(err.Error(), "cell 3") {
		t.Fatal(got, err)
	}
}

func TestPreciseFrameRecoveryOnTimeline(t *testing.T) {
	dir := t.TempDir()
	name := "ramp.mp4"
	path := filepath.Join(dir, name)
	ramp(t, path)
	f, err := os.Open(path)
	check(t, err)
	defer f.Close()
	s := &source{dir: dir, relative: name, file: f, duration: 8000}
	p := ThumbnailSettings{Rows: 1, Cols: 2, MaxEdge: 320, EndOffset: 0.88}
	g := newGridSampler(p, s.duration)
	for _, at := range []float64{0, 2.04, 6.28, g.end} {
		read := frameReader(func(at float64, precise bool) (image.Image, error) {
			if !precise {
				return nil, thumbnailFailed
			}
			return g.frame(t.Context(), s, at, p.filter(), precise)
		})
		frame, err := read.sample(at, true)
		check(t, err)
		r, _, _, _ := frame.At(50, 30).RGBA()
		if math.Abs(float64(r>>8)-(26+at*25)) > 5 {
			t.Fatalf("precise seek to %.3fs got brightness %d", at, r>>8)
		}
	}
}

func TestCorruptMediaDiagnostics(t *testing.T) {
	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("media tools unavailable")
		}
	}
	q, dir := fixture(t)
	fake(t, filepath.Join(dir, "broken.mp4"))
	scanRoot(t, q, 1)
	verify := func(j job, tool string) {
		t.Helper()
		detail := value[string](t, q, "SELECT json_extract(payload,'$.error_detail') FROM jobs WHERE id=?", j.id)
		if !strings.Contains(detail, tool) || !strings.Contains(detail, "exit status") || !strings.Contains(detail, "\n") ||
			(tool == "ffmpeg" && !strings.Contains(detail, "4.000000 s")) {
			t.Fatal(detail)
		}
	}
	verify(run(t, q, "probe", "failed"), "ffprobe")
	// Simulate a file whose metadata was available before decoding failed.
	stmt(t, q, "UPDATE media_files SET status='ready',duration_ms=8000")
	stmt(t, q, "INSERT INTO media_streams(media_file_id,stream_index,type,codec) VALUES(1,0,'video','h264')")
	check(t, q.UploadThumbnail(1, []byte("prior image"), "jpeg", 1, 1))
	settings := ThumbnailSettings{Rows: 1, Cols: 1, Format: "jpeg", MaxEdge: 320, JPEGQuality: 80}
	_, err := q.GenerateThumbnail(1, &settings, nil)
	check(t, err)
	verify(run(t, q, "thumbnail", "failed"), "ffmpeg")
	expect(t, value[int](t, q, "SELECT size_bytes FROM thumbnails WHERE video_id=1"), len("prior image"))
}
