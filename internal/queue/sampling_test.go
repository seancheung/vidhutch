package queue

import (
	"image"
	"image/color"
	"testing"
)

func TestDefaultOffsetsForShortClips(t *testing.T) {
	p := ThumbnailSettings{Rows: 3, Cols: 3, StartOffset: 1, EndOffset: 1}
	for _, duration := range []int64{40, 1600, 1999, 2000} {
		g := newGridSampler(p, duration)
		expect(t, g.start, 0.0)
		expect(t, g.end, float64(duration)/1000)
		expect(t, g.EndOffset, 0.0)
		expect(t, g.Rows*g.Cols, 1)
		expect(t, g.positions(0)[0], float64(duration)/2000)
	}
	g := newGridSampler(p, 2001)
	expect(t, g.Rows*g.Cols, 1)
	expect(t, g.start, 1.0)
	expect(t, g.end, 1.001)
	p.StartOffset, p.EndOffset = 0.5, 1.5
	g = newGridSampler(p, 2000)
	expect(t, g.start, 0.5)
	expect(t, g.end, 0.5)
}

func TestGridDurationThreshold(t *testing.T) {
	for _, tc := range []struct {
		durationMS int64
		start, end float64
		cells      int
	}{
		{59_999, 0, 0, 1},
		{60_000, 0, 0, 9},
		{61_999, 1, 1, 1},
		{62_000, 1, 1, 9},
		{65_000, 4.125, 0.876, 1},
		{65_000, 4.125, 0.875, 9},
		{65_000, 4.125, 0.874, 9},
	} {
		p := ThumbnailSettings{Rows: 3, Cols: 3, StartOffset: tc.start, EndOffset: tc.end}
		g := newGridSampler(p, tc.durationMS)
		if got := g.Rows * g.Cols; got != tc.cells {
			t.Errorf("duration %d ms, offsets %v and %v: got %d cells, want %d", tc.durationMS, tc.start, tc.end, got, tc.cells)
		}
	}
}

func TestShortGridKeepsBlackMidpoint(t *testing.T) {
	p := ThumbnailSettings{Rows: 3, Cols: 3, FilterBlackFrames: true, DeduplicateSimilar: true}
	g := newGridSampler(p, 120)
	calls := 0
	_, err := g.choose(0, func(at float64, precise bool) (image.Image, error) {
		calls++
		expect(t, at, 0.06)
		return image.NewGray(image.Rect(0, 0, 16, 16)), nil
	})
	check(t, err)
	expect(t, calls, 1)
	expect(t, p.Rows*p.Cols, 9)
}

func TestGridSearchStaysInsideOffsetsAndInOrder(t *testing.T) {
	for _, duration := range []int64{3001, 9000, 63000, 5400000} {
		for _, size := range []int{1, 2, 3, 4} {
			g := newGridSampler(ThumbnailSettings{Rows: size, Cols: size, StartOffset: 1, EndOffset: 2}, duration)
			previous := -1.0
			for i := range g.Rows * g.Cols {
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
	g := newGridSampler(ThumbnailSettings{Rows: 1, Cols: 3, FilterBlackFrames: true, DeduplicateSimilar: true}, 60000)
	calls := 0
	got, err := g.choose(0, func(float64, bool) (image.Image, error) {
		calls++
		if calls == 1 {
			return black, nil
		}
		return dim, nil
	})
	check(t, err)
	expect(t, calls, 5)
	expect[image.Image](t, got, black)

	got, err = g.choose(1, func(float64, bool) (image.Image, error) { return first, nil })
	check(t, err)
	expect[image.Image](t, got, first)
	similar := gray(93)
	similar.SetGray(9, 10, color.Gray{Y: 255})
	distinct := gray(170)
	calls = 0
	got, err = g.choose(2, func(float64, bool) (image.Image, error) {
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
	_, err = g.choose(0, func(at float64, precise bool) (image.Image, error) {
		if at == 0 {
			return black, nil
		}
		return nil, yieldToPlayback
	})
	expect(t, err, yieldToPlayback)
}
