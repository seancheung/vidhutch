package queue

import (
	"bytes"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestThumbnailFrameSelection(t *testing.T) {
	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("media tools unavailable")
		}
	}
	q, dir := fixture(t)
	// A 12-second clip. At 8s the first non-black scene reappears briefly
	// between two brighter scenes. The 3s–5s interval is completely static.
	var frames bytes.Buffer
	for _, scene := range []struct {
		count int
		gray  byte
	}{
		{15, 0}, {35, 60}, {100, 120}, {40, 180},
		{20, 60}, {40, 180}, {35, 240}, {15, 0},
	} {
		frames.Write(bytes.Repeat([]byte{scene.gray}, scene.count*80*48))
	}
	cmd := exec.CommandContext(t.Context(), "ffmpeg", "-v", "error", "-f", "rawvideo", "-pixel_format", "gray",
		"-video_size", "80x48", "-framerate", "25", "-i", "pipe:0", "-c:v", "libx264", "-pix_fmt", "yuv420p",
		"-preset", "ultrafast", "-crf", "10", filepath.Join(dir, "scenes.mp4"))
	cmd.Stdin = &frames
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture: %v: %s", err, out)
	}
	scanRoot(t, q, 1)
	run(t, q, "probe", "completed")
	stmt(t, q, `UPDATE media_libraries SET thumbnail_settings=json_set(thumbnail_settings,'$.rows',2,'$.cols',2,'$.max_edge',160)`)
	checkCells := func(p *ThumbnailSettings, at *int64, want ...int) {
		t.Helper()
		_, err := q.GenerateThumbnail(1, p, at)
		check(t, err)
		run(t, q, "thumbnail", "completed")
		name := value[string](t, q, "SELECT path FROM thumbnails WHERE video_id=1")
		data, err := os.ReadFile(filepath.Join(q.dir, name))
		check(t, err)
		img, err := jpeg.Decode(bytes.NewReader(data))
		check(t, err)
		cols := min(2, len(want))
		w, h := img.Bounds().Dx()/cols, img.Bounds().Dy()/(len(want)/cols)
		for i, gray := range want {
			r, _, _, _ := img.At((i%cols)*w+w/2, (i/cols)*h+h/2).RGBA()
			if got := int(r >> 8); got < gray-6 || got > gray+6 {
				t.Fatalf("cell %d: brightness %d, want about %d", i+1, got, gray)
			}
		}
	}
	// The default library filters black frames but keeps repeated scenes.
	checkCells(nil, nil, 60, 120, 60, 240)
	p := ThumbnailSettings{Rows: 2, Cols: 2, MaxEdge: 160, Format: "jpeg", JPEGQuality: 80}
	checkCells(&p, nil, 0, 120, 60, 0)
	p.FilterBlackFrames, p.DeduplicateSimilar = true, true
	checkCells(&p, nil, 60, 120, 180, 240)
	p.Rows, p.StartOffset, p.EndOffset = 1, 3, 7
	checkCells(&p, nil, 120, 120)
	// Exact player captures keep the requested black frame.
	position := int64(100)
	checkCells(nil, &position, 0)
}
