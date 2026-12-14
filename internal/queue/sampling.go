package queue

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"strconv"
)

// All positions are seconds on the source timeline. Only chosen cells
// contribute to the similarity check, including cells from earlier rows.
type gridSampler struct {
	ThumbnailSettings
	start, end   float64
	midpointOnly bool
	seen         []frameSignature
}

func newGridSampler(p ThumbnailSettings, durationMS int64) gridSampler {
	// Only the default offsets can fall back to the full video's midpoint.
	if durationMS <= 2000 && p.StartOffset == 1 && p.EndOffset == 1 {
		p.StartOffset, p.EndOffset = 0, 0
	}
	startMS := int64(math.Round(p.StartOffset * 1000))
	endMS := durationMS - int64(math.Round(p.EndOffset*1000))
	midpointOnly := startMS < endMS && endMS-startMS < 60_000
	if midpointOnly {
		p.Rows, p.Cols = 1, 1
	}
	return gridSampler{
		ThumbnailSettings: p,
		start:             p.StartOffset,
		end:               float64(endMS) / 1000,
		midpointOnly:      midpointOnly,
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

func (g *gridSampler) frame(ctx context.Context, s *source, at float64, filter string, precise bool) (image.Image, error) {
	// For a short clip, the frame displayed at the midpoint may have
	// started earlier, even before the first requested sampling time.
	start, end := g.start, g.end
	if g.midpointOnly {
		start, end = 0, at
	}
	// Keep the last frame at or before the target in a single fps bucket.
	last := at == end
	if last {
		at = max(start, end-1)
		filter = "fps=1/2:round=down:eof_action=pass," + filter
	}
	if last || g.EndOffset > 0 {
		// trim's end is exclusive. Include a frame exactly on the endpoint.
		filter = "settb=AVTB,trim=end=" + seconds(end-at+0.000001) + "," + filter
	}
	return s.frame(ctx, at, filter, precise)
}

// Only a local decoding failure can be worked around by trying another frame.
// Timeouts belong to the queue's retry policy, not the per-cell search.
func recoverableFrameError(err error) bool {
	return errors.Is(err, thumbnailFailed) && !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled)
}

// Keep one representative diagnostic instead of accumulating stderr for
// every attempt. Prefer a decoder failure to an empty seek near EOF.
func frameError(first, next error) error {
	if first == nil || (errors.Is(first, noToolOutput) && !errors.Is(next, noToolOutput)) {
		return next
	}
	return first
}

type frameReader func(at float64, precise bool) (image.Image, error)

func (read frameReader) sample(at float64, primary bool) (image.Image, error) {
	img, err := read(at, false)
	if !primary || !recoverableFrameError(err) {
		return img, err
	}
	// Spend the extra decode only on the requested time, not its neighbors.
	img, retryErr := read(at, true)
	if recoverableFrameError(retryErr) {
		return nil, frameError(err, retryErr)
	}
	return img, retryErr
}

func capture(position, duration int64, read frameReader) (image.Image, error) {
	var failure error
	// Prefer an earlier frame on ties. At the start of a damaged clip only
	// forward candidates are available, and at EOF only earlier ones are.
	triedStart := false
	for _, offset := range []int64{0, -40, 40, -250, 250, -1000, 1000} {
		if offset > 0 && offset >= duration-position {
			continue
		}
		at := max(0, position+offset)
		if at == 0 {
			if triedStart {
				continue
			}
			triedStart = true
		}
		frame, err := read.sample(float64(at)/1000, offset == 0)
		if !recoverableFrameError(err) {
			return frame, err
		}
		failure = frameError(failure, err)
	}
	return nil, fmt.Errorf("capture at %d ms: %w", position, failure)
}

func (g *gridSampler) choose(i int, read frameReader) (image.Image, error) {
	var best image.Image
	var failure error
	var signature frameSignature
	positions := g.positions(i)
	for attempt, at := range positions {
		// The midpoint of a single-frame clip can be past its only packet.
		if attempt == len(positions)-1 && best == nil && g.Rows*g.Cols == 1 {
			at = g.start
		}
		frame, err := read.sample(at, attempt == 0)
		if err != nil {
			if !recoverableFrameError(err) {
				return nil, err
			}
			failure = frameError(failure, err)
			continue
		}
		if g.midpointOnly || (!g.FilterBlackFrames && !g.DeduplicateSimilar) {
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
	if best == nil {
		return nil, fmt.Errorf("grid cell %d at %s s: %w", i+1, seconds(positions[0]), failure)
	}
	if g.DeduplicateSimilar {
		g.seen = append(g.seen, signature)
	}
	return best, nil
}
