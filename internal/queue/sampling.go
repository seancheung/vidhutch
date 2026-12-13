package queue

import (
	"context"
	"image"
	"math"
	"strconv"
)

// All positions are seconds on the source timeline. Only chosen cells
// contribute to the similarity check, including cells from earlier rows.
type gridSampler struct {
	ThumbnailSettings
	start, end float64
	seen       []frameSignature
}

func newGridSampler(p ThumbnailSettings, durationMS int64) gridSampler {
	return gridSampler{
		ThumbnailSettings: p,
		start:             p.StartOffset,
		end:               float64(durationMS-int64(math.Round(p.EndOffset*1000))) / 1000,
	}
}

// Start with the exact target and try at most four nearby positions. Keeping
// searches inside half the spacing preserves the chronological order of cells.
func (g *gridSampler) positions(i int) [5]float64 {
	n := g.Rows * g.Cols
	step := (g.end - g.start) / float64(max(1, n-1))
	radius := min(30, 0.45*step)
	if n > 1 && (i == 0 || i == n-1) {
		at, direction := g.start, 1.0
		if i != 0 {
			at, direction = g.end, -1.0
		}
		return [5]float64{at, at + direction*min(1, radius/4), at + direction*min(3, radius/2),
			at + direction*min(10, 3*radius/4), at + direction*radius}
	}
	at := g.start + step*float64(i)
	if n == 1 {
		at = (g.start + g.end) / 2
	}
	near := min(1, radius/3)
	return [5]float64{at, at - near, at + near, at - radius, at + radius}
}

func seconds(at float64) string {
	return strconv.FormatFloat(at, 'f', 6, 64)
}

func (g *gridSampler) frame(ctx context.Context, s *source, at float64, filter string) (image.Image, error) {
	// Seeking to the duration usually returns no video packet. Seek into the
	// final second, then round its frames into a single fps bucket. FFmpeg
	// keeps the last frame in that bucket, even at variable frame rates.
	last := at == g.end
	if last {
		at = max(g.start, g.end-1)
		filter = "fps=1/2:round=down:eof_action=pass," + filter
	}
	if last || g.EndOffset > 0 {
		// trim's end is exclusive. Include a frame exactly on the endpoint.
		filter = "settb=AVTB,trim=end=" + seconds(g.end-at+0.000001) + "," + filter
	}
	return s.frame(ctx, seconds(at), filter)
}

func (g *gridSampler) choose(i int, read func(float64) (image.Image, error)) (image.Image, error) {
	var best image.Image
	var signature frameSignature
	positions := g.positions(i)
	for attempt, at := range positions {
		// The midpoint of a single-frame clip can be past its only packet.
		if attempt == 1 && best == nil && g.Rows*g.Cols == 1 {
			at = g.start
		}
		frame, err := read(at)
		if err != nil {
			if best != nil && err == thumbnailFailed {
				continue
			}
			return nil, err
		}
		if frame == nil {
			continue
		}
		if !g.FilterBlackFrames && !g.DeduplicateSimilar {
			return frame, nil
		}
		candidate := describeFrame(frame)
		black := g.FilterBlackFrames && candidate.black
		// Keep the original on ties. A non-black duplicate is preferable
		// to a black cell if nothing satisfies both filters.
		if best == nil || (g.FilterBlackFrames && signature.black && !black) {
			best, signature = frame, candidate
		}
		if !black && !candidate.matchesAny(g.seen) {
			best, signature = frame, candidate
			break
		}
	}
	if best != nil && g.DeduplicateSimilar {
		g.seen = append(g.seen, signature)
	}
	return best, nil
}
