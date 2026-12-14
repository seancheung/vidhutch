package queue

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"os/exec"
	"strconv"
	"time"

	"golang.org/x/image/draw"

	"vidhutch/internal/imagefile"
)

// Divide the output bounds by the actual column and row counts. Rounding
// each budget down avoids exceeding the long edge for non-divisible grids.
// FFmpeg applies display rotation first. Fit the display aspect ratio within
// both the source and cell bounds so even anamorphic inputs never upscale.
func (p ThumbnailSettings) filter() string {
	w, h := p.MaxEdge/p.Cols, p.MaxEdge/p.Rows
	return fmt.Sprintf("scale=w='max(1,round(min(min(iw,%d),min(ih,%d)*dar)))':h='max(1,round(min(min(ih,%d),min(iw,%d)/dar)))',setsar=1", w, h, h, w)
}

func (s *source) frame(ctx context.Context, at float64, filter string, precise bool) (image.Image, error) {
	opts := []string{"-nostdin", "-threads", "2"}
	seek := at
	mode := "seek"
	if precise {
		// Start decoding earlier to avoid a bad seek point. Trim before the
		// grid's end/fps filters and restore their original time origin.
		mode = "decode from earlier position"
		lead := min(at, 5)
		seek -= lead
		if lead > 0 {
			filter = "settb=AVTB,trim=start=" + seconds(lead) + ",setpts=PTS-" + seconds(lead) + "/TB," + filter
		}
	}
	if seek > 0 || !precise {
		opts = append(opts, "-ss", seconds(seek))
	}
	data, err := s.run(ctx, "ffmpeg", opts, []string{
		"-map", "0:" + strconv.Itoa(s.stream), "-an", "-sn", "-dn", "-frames:v", "1",
		"-vf", filter, "-threads", "1", "-pix_fmt", "rgb24", "-c:v", "png", "-f", "image2pipe", "pipe:1",
	}, thumbnailFailed)
	if err != nil {
		return nil, fmt.Errorf("extract frame at %s s (%s): %w", seconds(at), mode, err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: decode PNG at %s s: %w", thumbnailFailed, seconds(at), err)
	}
	return img, nil
}

func (q *Queue) render(ctx context.Context, j job, s *source, p thumbnailJob) (*image.RGBA, error) {
	if s.duration <= 0 || s.stream < 0 {
		return nil, fmt.Errorf("%w: invalid video metadata (duration %d ms, stream %d)", thumbnailFailed, s.duration, s.stream)
	}
	grid := newGridSampler(p.ThumbnailSettings, s.duration)
	if grid.start >= grid.end {
		return nil, invalidOffsets
	}
	filter := grid.filter()
	read := func(at float64, precise bool) (image.Image, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if p.PositionMS != nil {
			return s.frame(ctx, at, filter, precise)
		}
		if q.playing() {
			return nil, yieldToPlayback
		}
		return grid.frame(ctx, s, at, filter, precise)
	}
	return composeGrid(grid.ThumbnailSettings, func(i int) (image.Image, error) {
		if p.PositionMS != nil {
			return capture(*p.PositionMS, s.duration, read)
		}
		img, readErr := grid.choose(i, read)
		if readErr != nil && !recoverableFrameError(readErr) {
			return nil, readErr
		}
		result, err := q.db.Exec(`UPDATE jobs SET progress=? WHERE id=? AND status='running' AND attempts=?`,
			(i+1)*95/(grid.Rows*grid.Cols), j.id, j.attempt)
		if err != nil {
			return nil, err
		}
		if n, _ := result.RowsAffected(); n != 1 {
			return nil, conflict
		}
		q.notify()
		return img, readErr
	})
}

func composeGrid(p ThumbnailSettings, read func(int) (image.Image, error)) (*image.RGBA, error) {
	var sheet *image.RGBA
	var failure error
	count := p.Rows * p.Cols
	var size image.Point
	cell := func(i int) image.Rectangle {
		start := image.Pt(i%p.Cols*size.X, i/p.Cols*size.Y)
		return image.Rectangle{Min: start, Max: start.Add(size)}
	}
	last := -1
	for i := range count {
		frame, err := read(i)
		if err != nil {
			if !recoverableFrameError(err) {
				return nil, err
			}
			failure = frameError(failure, err)
			continue
		}
		if single, ok := frame.(*image.RGBA); count == 1 && ok {
			return single, nil
		}
		if sheet == nil {
			size = frame.Bounds().Size()
			sheet = image.NewRGBA(image.Rect(0, 0, size.X*p.Cols, size.Y*p.Rows))
		}
		if frame.Bounds().Size() == size {
			draw.Draw(sheet, cell(i), frame, frame.Bounds().Min, draw.Src)
		} else {
			// Resolution may change within a video.
			draw.ApproxBiLinear.Scale(sheet, cell(i), frame, frame.Bounds(), draw.Src, nil)
		}
		// Fill each gap from its nearest successful neighbor, including
		// leading gaps. Copy directly within the sheet to bound memory.
		for gap := last + 1; gap < i; gap++ {
			from := i
			if last >= 0 && gap-last <= i-gap {
				from = last
			}
			draw.Draw(sheet, cell(gap), sheet, cell(from).Min, draw.Src)
		}
		last = i
	}
	if sheet == nil {
		return nil, failure
	}
	for gap := last + 1; gap < count; gap++ {
		draw.Draw(sheet, cell(gap), sheet, cell(last).Min, draw.Src)
	}
	return sheet, nil
}

func encode(ctx context.Context, sheet *image.RGBA, p ThumbnailSettings) ([]byte, error) {
	if p.Format == "jpeg" {
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, sheet, &jpeg.Options{Quality: p.JPEGQuality}); err != nil {
			return nil, fmt.Errorf("%w: encode JPEG: %w", thumbnailFailed, err)
		}
		return buf.Bytes(), nil
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	size := fmt.Sprintf("%dx%d", sheet.Rect.Dx(), sheet.Rect.Dy())
	cmd := exec.CommandContext(ctx, "ffmpeg", "-v", "error", "-nostdin", "-f", "rawvideo", "-pixel_format", "rgba",
		"-video_size", size, "-i", "pipe:0", "-frames:v", "1", "-c:v", "libwebp", "-quality", "82", "-f", "webp", "pipe:1")
	cmd.Stdin = bytes.NewReader(sheet.Pix)
	data, err := toolOutput(ctx, cmd, thumbnailFailed)
	if err != nil {
		return nil, fmt.Errorf("encode WebP: %w", err)
	}
	return data, nil
}

func (q *Queue) thumbnail(ctx context.Context, j job) error {
	var p thumbnailJob
	if json.Unmarshal([]byte(j.payload), &p) != nil || !p.validFor(j.kind) {
		return fmt.Errorf("%w: invalid thumbnail job settings", thumbnailFailed)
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
	dir := q.dir
	if p.Marker != 0 {
		dir = q.markerDir
	}
	staged, err := stageThumbnail(dir, p.Video, data, p.Format, sheet.Rect.Dx(), sheet.Rect.Dy())
	if err != nil {
		return err
	}
	err = q.publish(ctx, j, func(tx *sql.Tx) error {
		if p.Marker != 0 {
			// The marker may have been moved, relinked or deleted while
			// FFmpeg was running. Never replace a more recent capture.
			res, err := tx.Exec(`INSERT INTO marker_thumbnails(marker_id,path,generated_at,size_bytes)
				SELECT m.id,?,?,? FROM markers m JOIN videos v ON v.id=m.video_id
				JOIN media_files f ON f.id=v.media_file_id
				WHERE m.id=? AND m.video_id=? AND m.position_ms=?
					AND f.id=? AND f.source_version=? AND f.status='ready'
				ON CONFLICT(marker_id) DO NOTHING`,
				staged.path, now(), staged.size, p.Marker, p.Video, *p.PositionMS, j.file, j.version)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err == nil && n == 0 {
				return conflict
			}
			return err
		}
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
	staged.finish(err)
	return err
}

// UploadThumbnail stores the validated original image without decoding or
// recompressing it. A previously queued worker must not replace this upload.
func (q *Queue) UploadThumbnail(video int64, data []byte, format string, width, height int) error {
	staged, err := stageThumbnail(q.dir, video, data, format, width, height)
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
	staged.finish(err)
	if err == nil {
		q.signal()
	}
	return err
}

type stagedThumbnail struct {
	video               int64
	width, height, size int
	dir, path, old      string
}

// The unique file is unreachable through the API until the DB pointer commits.
func stageThumbnail(dir string, video int64, data []byte, format string, width, height int) (*stagedThumbnail, error) {
	name, err := imagefile.Write(dir, data, format)
	if err != nil {
		return nil, fmt.Errorf("%w: save thumbnail: %w", thumbnailFailed, err)
	}
	return &stagedThumbnail{dir: dir, video: video, path: name, width: width, height: height, size: len(data)}, nil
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

func (t *stagedThumbnail) finish(err error) {
	if err != nil {
		imagefile.Remove(t.dir, t.path)
	} else {
		imagefile.Remove(t.dir, t.old)
	}
}

func (q *Queue) RemoveThumbnail(name string) {
	imagefile.Remove(q.dir, name)
}

func (q *Queue) RemoveMarkerThumbnail(name string) {
	imagefile.Remove(q.markerDir, name)
}

func (q *Queue) cleanThumbnails() error {
	if err := imagefile.Clean(q.db, q.dir, "SELECT path FROM thumbnails"); err != nil {
		return err
	}
	return imagefile.Clean(q.db, q.markerDir, "SELECT path FROM marker_thumbnails")
}
