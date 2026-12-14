package queue

import (
	"bytes"
	"image"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestShortClipGridUsesTrimmedDuration(t *testing.T) {
	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("media tools unavailable")
		}
	}
	grayAt := func(frame int) int { return 40 + frame%13*15 }
	for _, tc := range []struct {
		name, rate    string
		frames        int
		start, end    float64
		midpointFrame int // -1 for the full grid
	}{
		{"midpoint", "25", 12, 0, 0, 6},
		{"between frames", "25", 3, 0, 0, 1},
		{"trimmed below 60s", "1", 64, 5, 1, 34}, // [5, 63] has its midpoint at 34 s.
		{"exactly 60s", "1", 64, 3, 1, -1},       // [3, 63] still uses the full grid.
	} {
		t.Run(tc.name, func(t *testing.T) {
			q, dir := fixture(t)
			var frames bytes.Buffer
			for i := 0; i < tc.frames; i++ {
				frames.Write(bytes.Repeat([]byte{byte(grayAt(i))}, 80*48))
			}
			cmd := exec.CommandContext(t.Context(), "ffmpeg", "-v", "error", "-f", "rawvideo", "-pixel_format", "gray",
				"-video_size", "80x48", "-framerate", tc.rate, "-i", "pipe:0", "-c:v", "libx264", "-pix_fmt", "yuv420p",
				"-preset", "ultrafast", "-crf", "10", filepath.Join(dir, "short.mp4"))
			cmd.Stdin = &frames
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("fixture: %v: %s", err, out)
			}
			scanRoot(t, q, 1)
			run(t, q, "probe", "completed")
			settings := ThumbnailSettings{Rows: 3, Cols: 3, MaxEdge: 180, Format: "jpeg", JPEGQuality: 80}
			settings.StartOffset, settings.EndOffset = tc.start, tc.end
			_, err := q.GenerateThumbnail(1, &settings, nil)
			check(t, err)
			run(t, q, "thumbnail", "completed")
			path := value[string](t, q, "SELECT path FROM thumbnails")
			data, err := os.ReadFile(filepath.Join(q.dir, path))
			check(t, err)
			img, err := jpeg.Decode(bytes.NewReader(data))
			check(t, err)
			checkGray := func(x, y, want int) {
				t.Helper()
				r, _, _, _ := img.At(x, y).RGBA()
				if got := int(r >> 8); got < want-6 || got > want+6 {
					t.Fatalf("brightness at (%d,%d) = %d, want about %d", x, y, got, want)
				}
			}
			if tc.midpointFrame >= 0 {
				expect(t, img.Bounds().Size(), image.Pt(80, 48))
				checkGray(40, 24, grayAt(tc.midpointFrame))
			} else {
				expect(t, img.Bounds().Size(), image.Pt(180, 108))
				checkGray(30, 18, grayAt(3))
				checkGray(150, 90, grayAt(63))
			}
		})
	}
}
