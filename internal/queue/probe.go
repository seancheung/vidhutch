package queue

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

type stream struct {
	Index         int
	Type          string `json:"codec_type"`
	Codec         string `json:"codec_name"`
	Profile       string
	Level         int
	Width, Height int
	PixelFormat   string `json:"pix_fmt"`
	Bits          string `json:"bits_per_raw_sample"`
	Rate          string `json:"avg_frame_rate"`
	NominalRate   string `json:"r_frame_rate"`
	Channels      int
	SampleRate    string `json:"sample_rate"`
	Duration      string
	Disposition   struct {
		Default int
		Picture int `json:"attached_pic"`
	}
	Tags     struct{ Language, Rotate string }
	SideData []struct{ Rotation *int } `json:"side_data_list"`
}

type metadata struct {
	Format struct {
		Name     string `json:"format_name"`
		Duration string
		Bitrate  string `json:"bit_rate"`
	}
	Streams []stream
}

func (s stream) rotation() int {
	for _, sd := range s.SideData {
		if sd.Rotation != nil {
			return *sd.Rotation
		}
	}
	rotation, _ := strconv.Atoi(s.Tags.Rotate)
	return rotation
}

func ms(seconds string) int64 {
	n, err := strconv.ParseFloat(seconds, 64)
	if err != nil || n <= 0 || math.IsNaN(n) || n >= math.MaxInt64/1000.0 {
		return 0
	}
	return max(1, int64(math.Round(n*1000)))
}

func positive(s string) int64 {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

var pixelDepth = regexp.MustCompile(`(?:p|p0|gray|xyz|gbrp)(9|10|12|14|16)(?:be|le)?$`)

func (s stream) bitDepth() int64 {
	if n := positive(s.Bits); n > 0 {
		return n
	}
	if s.Type != "video" || s.PixelFormat == "" {
		return 0
	}
	if match := pixelDepth.FindStringSubmatch(s.PixelFormat); match != nil {
		return positive(match[1])
	}
	if strings.HasPrefix(s.PixelFormat, "yuv") || s.PixelFormat == "nv12" || s.PixelFormat == "rgb24" {
		return 8
	}
	return 0
}

func (m metadata) primary() (stream, int64, error) {
	var video stream
	for _, s := range m.Streams {
		if s.Type == "video" && s.Disposition.Picture == 0 && s.Codec != "" && s.Width > 0 && s.Height > 0 &&
			(video.Codec == "" || s.Disposition.Default > video.Disposition.Default) {
			video = s
		}
	}
	if video.Codec == "" {
		return stream{}, 0, fmt.Errorf("%w: ffprobe found no usable video stream with a codec and dimensions", probeFailed)
	}
	duration := ms(m.Format.Duration)
	if duration == 0 {
		duration = ms(video.Duration)
	}
	return video, duration, nil
}

func (s stream) insert(tx *sql.Tx, file int64) error {
	if s.Codec == "" || s.Disposition.Picture != 0 || (s.Type != "video" && s.Type != "audio" && s.Type != "subtitle") {
		return nil
	}
	if s.Type == "video" && (s.Width <= 0 || s.Height <= 0) {
		return nil
	}
	if s.Rate == "0/0" || s.Rate == "" {
		s.Rate = s.NominalRate
	}
	if s.Rate == "0/0" {
		s.Rate = ""
	}
	var rotation any
	if s.Type == "video" {
		rotation = s.rotation()
	}
	_, err := tx.Exec(`INSERT INTO media_streams(media_file_id,stream_index,type,codec,profile,level,pixel_format,
        bit_depth,width,height,rotation,frame_rate,channels,sample_rate,language,is_default)
        VALUES(?,?,?,?,nullif(?,''),nullif(?,0),nullif(?,''),nullif(?,0),nullif(?,0),nullif(?,0),
            ?,nullif(?,''),nullif(?,0),nullif(?,0),nullif(?,''),?)`, file, s.Index, s.Type, s.Codec, s.Profile, max(0, s.Level),
		s.PixelFormat, s.bitDepth(), s.Width, s.Height, rotation, s.Rate, s.Channels, positive(s.SampleRate), s.Tags.Language, s.Disposition.Default)
	return err
}

func (q *Queue) probe(ctx context.Context, j job) error {
	s, err := q.input(j)
	if err != nil {
		return err
	}
	defer s.file.Close()
	// Avoid loading embedded artwork, arbitrary tags, or raw frame data.
	entries := "format=format_name,duration,bit_rate:stream=index,codec_type,codec_name,profile,level,width,height,pix_fmt,bits_per_raw_sample,avg_frame_rate,r_frame_rate,channels,sample_rate,duration:stream_tags=language,rotate:stream_disposition=default,attached_pic:stream_side_data=rotation"
	data, err := s.run(ctx, "ffprobe", []string{"-show_entries", entries, "-of", "json"}, nil, probeFailed)
	if err != nil {
		return err
	}
	var m metadata
	if err := json.Unmarshal(data, &m); err != nil {
		return fmt.Errorf("%w: decode ffprobe JSON: %w", probeFailed, err)
	}
	video, duration, err := m.primary()
	if err != nil {
		return err
	}
	if err = s.verify(); err != nil {
		return err
	}
	width, height := video.Width, video.Height
	if video.rotation()%180 != 0 {
		width, height = height, width
	}
	return q.publish(ctx, j, func(tx *sql.Tx) error {
		result, err := tx.Exec(`UPDATE media_files SET status='ready',probed_at=?,duration_ms=nullif(?,0),
            width=?,height=?,container_format=nullif(?,''),bitrate=nullif(?,0)
            WHERE id=? AND source_version=? AND status='pending'`, now(), duration, width, height, m.Format.Name, positive(m.Format.Bitrate), j.file, j.version)
		if err != nil {
			return err
		}
		if n, _ := result.RowsAffected(); n != 1 {
			return sourceChanged
		}
		if _, err := tx.Exec("DELETE FROM media_streams WHERE media_file_id=?", j.file); err != nil {
			return err
		}
		for _, track := range m.Streams {
			if err := track.insert(tx, j.file); err != nil {
				return err
			}
		}
		// A scan can attach to a probe even after the worker claimed it.
		var run int64
		var relink bool
		if err := tx.QueryRow(`SELECT coalesce(scan_run_id,0),coalesce(json_extract(payload,'$.relink'),0)
			FROM jobs WHERE id=?`, j.id).Scan(&run, &relink); err != nil {
			return err
		}
		if run == 0 && !relink {
			return nil
		}
		return q.EnqueueAutoThumbnail(tx, run, j.file)
	})
}
