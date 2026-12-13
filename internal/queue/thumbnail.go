package queue

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"time"
)

// Divide the output bounds by the actual column and row counts. Rounding
// each budget down avoids exceeding the long edge for non-divisible grids.
// FFmpeg applies display rotation first. Fit the display aspect ratio within
// both the source and cell bounds so even anamorphic inputs never upscale.
func (p ThumbnailSettings) filter() string {
	w, h := p.MaxEdge/p.Cols, p.MaxEdge/p.Rows
	return fmt.Sprintf("scale=w='max(1,round(min(min(iw,%d),min(ih,%d)*dar)))':h='max(1,round(min(min(ih,%d),min(iw,%d)/dar)))',setsar=1", w, h, h, w)
}

func (s *source) frame(ctx context.Context, at string, filter string) (image.Image, error) {
	opts := []string{"-nostdin", "-threads", "2"}
	if at != "" {
		opts = append(opts, "-ss", at)
	}
	data, err := s.run(ctx, "ffmpeg", opts, []string{
		"-map", "0:" + strconv.Itoa(s.stream), "-an", "-sn", "-dn", "-frames:v", "1",
		"-vf", filter, "-threads", "1", "-pix_fmt", "rgb24", "-c:v", "png", "-f", "image2pipe", "pipe:1",
	}, thumbnailFailed)
	if err != nil || len(data) == 0 {
		return nil, err
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, thumbnailFailed
	}
	return img, nil
}

func (s *source) capture(ctx context.Context, position int64, filter string) (image.Image, error) {
	// A paused player can report a time just beyond the final packet.
	// Try the preceding frames instead of substituting the first.
	for _, back := range []int64{0, 40, 250, 1000} {
		at := max(0, position-back)
		frame, err := s.frame(ctx, strconv.FormatFloat(float64(at)/1000, 'f', 3, 64), filter)
		if err != nil || frame != nil {
			return frame, err
		}
		if at == 0 {
			break
		}
	}
	return nil, thumbnailFailed
}

func (q *Queue) render(ctx context.Context, j job, s *source, p thumbnailJob) (*image.RGBA, error) {
	if s.duration <= 0 || s.stream < 0 {
		return nil, thumbnailFailed
	}
	grid := newGridSampler(p.ThumbnailSettings, s.duration)
	if grid.start >= grid.end {
		return nil, invalidOffsets
	}
	filter := p.filter()
	read := func(at float64) (image.Image, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if q.playing() {
			return nil, yieldToPlayback
		}
		return grid.frame(ctx, s, at, filter)
	}
	var sheet *image.RGBA
	var prev image.Image
	count := p.Rows * p.Cols
	for i := 0; i < count; i++ {
		var frame image.Image
		var err error
		if p.PositionMS != nil {
			frame, err = s.capture(ctx, *p.PositionMS, filter)
		} else {
			frame, err = grid.choose(i, read)
		}
		if err != nil {
			return nil, err
		}
		if frame == nil {
			// A very short clip may have fewer frames than cells.
			frame = prev
			if frame == nil {
				return nil, thumbnailFailed
			}
		}
		if single, ok := frame.(*image.RGBA); count == 1 && ok {
			return single, nil
		}
		if sheet == nil {
			bounds := frame.Bounds()
			sheet = image.NewRGBA(image.Rect(0, 0, bounds.Dx()*p.Cols, bounds.Dy()*p.Rows))
		}
		w, h := sheet.Rect.Dx()/p.Cols, sheet.Rect.Dy()/p.Rows
		if frame.Bounds().Dx() != w || frame.Bounds().Dy() != h {
			return nil, thumbnailFailed
		}
		x, y := (i%p.Cols)*w, (i/p.Cols)*h
		tile := image.Rect(x, y, x+w, y+h)
		draw.Draw(sheet, tile, frame, frame.Bounds().Min, draw.Src)
		prev = sheet.SubImage(tile)
		result, err := q.db.Exec(`UPDATE jobs SET progress=? WHERE id=? AND status='running' AND attempts=?`,
			(i+1)*95/count, j.id, j.attempt)
		if err != nil {
			return nil, err
		}
		if n, _ := result.RowsAffected(); n != 1 {
			return nil, conflict
		}
		q.notify()
	}
	return sheet, nil
}

func encode(ctx context.Context, sheet *image.RGBA, p ThumbnailSettings) ([]byte, error) {
	if p.Format == "jpeg" {
		var buf bytes.Buffer
		err := jpeg.Encode(&buf, sheet, &jpeg.Options{Quality: p.JPEGQuality})
		return buf.Bytes(), err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	size := fmt.Sprintf("%dx%d", sheet.Rect.Dx(), sheet.Rect.Dy())
	cmd := exec.CommandContext(ctx, "ffmpeg", "-v", "error", "-nostdin", "-f", "rawvideo", "-pixel_format", "rgba",
		"-video_size", size, "-i", "pipe:0", "-frames:v", "1", "-c:v", "libwebp", "-quality", "82", "-f", "webp", "pipe:1")
	cmd.Stdin = bytes.NewReader(sheet.Pix)
	return toolOutput(ctx, cmd, thumbnailFailed)
}

func (q *Queue) thumbnail(ctx context.Context, j job) error {
	var p thumbnailJob
	if json.Unmarshal([]byte(j.payload), &p) != nil || !p.validFor(j.kind) {
		return thumbnailFailed
	}
	s, err := q.input(j)
	if err != nil {
		return err
	}
	defer s.file.Close()
	if s.video != p.Video {
		return conflict
	}
	sheet, err := q.render(ctx, j, s, p)
	if err != nil {
		return err
	}
	if p.PositionMS == nil && q.playing() {
		return yieldToPlayback
	}
	data, err := encode(ctx, sheet, p.ThumbnailSettings)
	if err != nil {
		return err
	}
	if err = s.verify(); err != nil {
		return err
	}
	if p.Marker != 0 {
		return q.publish(ctx, j, func(tx *sql.Tx) error {
			// The marker may have been moved, relinked or deleted while
			// FFmpeg was running. Never replace a more recent capture.
			res, err := tx.Exec(`INSERT INTO marker_thumbnails(marker_id,data,generated_at)
				SELECT m.id,?,? FROM markers m JOIN videos v ON v.id=m.video_id
				JOIN media_files f ON f.id=v.media_file_id
				WHERE m.id=? AND m.video_id=? AND m.position_ms=?
					AND f.id=? AND f.source_version=? AND f.status='ready'
				ON CONFLICT(marker_id) DO NOTHING`,
				data, now(), p.Marker, p.Video, *p.PositionMS, j.file, j.version)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err == nil && n == 0 {
				return conflict
			}
			return err
		})
	}
	staged, err := q.stageThumbnail(p.Video, data, p.Format, sheet.Rect.Dx(), sheet.Rect.Dy())
	if err != nil {
		return err
	}
	err = q.publish(ctx, j, func(tx *sql.Tx) error {
		var valid bool
		err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM videos v JOIN media_files f ON f.id=v.media_file_id
			WHERE v.id=? AND f.id=? AND f.source_version=? AND f.status='ready')`, p.Video, j.file, j.version).Scan(&valid)
		if err != nil {
			return err
		}
		if !valid {
			return conflict
		}
		return staged.replace(tx, j.version)
	})
	q.RemoveThumbnail(staged.discardedPath(err))
	return err
}

// UploadThumbnail stores the validated original image without decoding or
// recompressing it. A previously queued worker must not replace this upload.
func (q *Queue) UploadThumbnail(video int64, data []byte, format string, width, height int) error {
	staged, err := q.stageThumbnail(video, data, format, width, height)
	if err != nil {
		return err
	}
	err = q.write(func(tx *sql.Tx) error {
		var file int64
		var version string
		err := tx.QueryRow(`SELECT f.id,f.source_version FROM videos v JOIN media_files f ON f.id=v.media_file_id
			WHERE v.id=?`, video).Scan(&file, &version)
		if err != nil {
			return err
		}
		if err := cancelThumbnail(tx, file); err != nil {
			return err
		}
		return staged.replace(tx, version)
	})
	q.RemoveThumbnail(staged.discardedPath(err))
	if err == nil {
		q.signal()
	}
	return err
}

type stagedThumbnail struct {
	video               int64
	width, height, size int
	path, old           string
}

// The unique file is unreachable through the API until the DB pointer commits.
func (q *Queue) stageThumbnail(video int64, data []byte, format string, width, height int) (*stagedThumbnail, error) {
	if len(data) == 0 || (format != "jpeg" && format != "png" && format != "webp") {
		return nil, thumbnailFailed
	}
	f, err := os.CreateTemp(q.dir, fmt.Sprintf("thumb-%d-*.%s", video, format))
	if err != nil {
		return nil, thumbnailFailed
	}
	_, writeErr := f.Write(data)
	closeErr := f.Close()
	if writeErr != nil || closeErr != nil {
		os.Remove(f.Name())
		return nil, thumbnailFailed
	}
	return &stagedThumbnail{video: video, path: filepath.Base(f.Name()), width: width, height: height, size: len(data)}, nil
}

func (t *stagedThumbnail) replace(tx *sql.Tx, version string) error {
	err := tx.QueryRow("SELECT path FROM thumbnails WHERE video_id=?", t.video).Scan(&t.old)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	_, err = tx.Exec(`INSERT INTO thumbnails(video_id,path,width,height,size_bytes,source_version,generated_at)
		VALUES(?,?,?,?,?,?,?) ON CONFLICT(video_id) DO UPDATE SET path=excluded.path,
		width=excluded.width,height=excluded.height,size_bytes=excluded.size_bytes,
		source_version=excluded.source_version,generated_at=max(thumbnails.generated_at+1,excluded.generated_at)`,
		t.video, t.path, t.width, t.height, t.size, version, now())
	return err
}

func (t *stagedThumbnail) discardedPath(err error) string {
	if err != nil {
		return t.path
	}
	return t.old
}

var generatedName = regexp.MustCompile(`^thumb-[0-9]+-[0-9]+\.(?:webp|jpeg|png)$`)

func (q *Queue) RemoveThumbnail(name string) {
	if generatedName.MatchString(name) {
		os.Remove(filepath.Join(q.dir, name))
	}
}

// Recover unreferenced files left by crashes between file creation, commit,
// and retirement of the previous version. Leave unrelated files untouched.
func (q *Queue) cleanThumbnails() error {
	rows, err := q.db.Query("SELECT path FROM thumbnails")
	if err != nil {
		return err
	}
	defer rows.Close()
	keep := make(map[string]bool)
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return err
		}
		keep[path] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	entries, err := os.ReadDir(q.dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Type().IsRegular() && generatedName.MatchString(entry.Name()) && !keep[entry.Name()] {
			os.Remove(filepath.Join(q.dir, entry.Name()))
		}
	}
	return nil
}
