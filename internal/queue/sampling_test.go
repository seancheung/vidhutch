package queue

import (
	"image"
	"image/color"
	"testing"
)

func TestGridSearchStaysInsideOffsetsAndInOrder(t *testing.T) {
	for _, duration := range []int64{3001, 9000, 5400000} {
		for _, size := range []int{1, 2, 3, 4} {
			g := newGridSampler(ThumbnailSettings{Rows: size, Cols: size, StartOffset: 1, EndOffset: 2}, duration)
			previous := -1.0
			for i := range size * size {
				targets := g.positions(i)
				latest := 0.0
				for _, at := range targets {
					if at < g.start || at > g.end || at <= previous {
						t.Fatalf("cell %d: time %v outside the cell window for %v", i, at, g)
					}
					latest = max(latest, at)
				}
				previous = latest
			}
		}
	}
}

func TestGridFiltersAndFallback(t *testing.T) {
	gray := func(level uint8) *image.Gray {
		img := image.NewGray(image.Rect(0, 0, 36, 32))
		for i := range img.Pix {
			img.Pix[i] = level
		}
		return img
	}
	black, dim, first := gray(0), gray(12), gray(90)
	g := newGridSampler(ThumbnailSettings{Rows: 1, Cols: 3, FilterBlackFrames: true, DeduplicateSimilar: true}, 8000)
	calls := 0
	got, err := g.choose(0, func(float64) (image.Image, error) {
		calls++
		if calls == 1 {
			return black, nil
		}
		return dim, nil
	})
	check(t, err)
	expect(t, calls, 5)
	expect[image.Image](t, got, black)

	got, err = g.choose(1, func(float64) (image.Image, error) { return first, nil })
	check(t, err)
	expect[image.Image](t, got, first)
	similar := gray(93)
	similar.SetGray(9, 10, color.Gray{Y: 255})
	distinct := gray(170)
	calls = 0
	got, err = g.choose(2, func(float64) (image.Image, error) {
		calls++
		if calls == 1 {
			return similar, nil
		}
		return distinct, nil
	})
	check(t, err)
	expect(t, calls, 2)
	expect[image.Image](t, got, distinct)

	// A request to yield to playback must still stop an alternative search.
	_, err = g.choose(0, func(at float64) (image.Image, error) {
		if at == 0 {
			return black, nil
		}
		return nil, yieldToPlayback
	})
	expect(t, err, yieldToPlayback)
}
