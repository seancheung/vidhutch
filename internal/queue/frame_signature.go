package queue

import (
	"image"
	"math/bits"
)

// A horizontal difference hash captures structure. Block colors keep flat
// frames of different brightness or hue from having identical signatures.
type frameSignature struct {
	hash   uint64
	colors [9 * 8 * 3]uint8
	black  bool
}

func describeFrame(img image.Image) frameSignature {
	var sig frameSignature
	bounds := img.Bounds()
	// Sample 4×4 points per block, independent of the output resolution.
	const samples = 4
	const width, height = 9 * samples, 8 * samples
	dark := 0
	for row := 0; row < 8; row++ {
		previous := 0
		for col := 0; col < 9; col++ {
			var red, green, blue int
			for dy := 0; dy < samples; dy++ {
				y := bounds.Min.Y + (2*(row*samples+dy)+1)*bounds.Dy()/(2*height)
				for dx := 0; dx < samples; dx++ {
					x := bounds.Min.X + (2*(col*samples+dx)+1)*bounds.Dx()/(2*width)
					r, g, b, _ := img.At(x, y).RGBA()
					r, g, b = r>>8, g>>8, b>>8
					if (77*r+150*g+29*b)>>8 <= 20 {
						dark++
					}
					red += int(r)
					green += int(g)
					blue += int(b)
				}
			}
			const area = samples * samples
			k := (row*9 + col) * 3
			sig.colors[k], sig.colors[k+1], sig.colors[k+2] = uint8(red/area), uint8(green/area), uint8(blue/area)
			luma := (77*red + 150*green + 29*blue) / (256 * area)
			if col > 0 {
				sig.hash <<= 1
				if previous > luma+2 {
					sig.hash |= 1
				}
			}
			previous = luma
		}
	}
	sig.black = dark*100 >= width*height*98
	return sig
}

func (sig *frameSignature) matchesAny(seen []frameSignature) bool {
	for i := range seen {
		other := &seen[i]
		if bits.OnesCount64(sig.hash^other.hash) > 8 {
			continue
		}
		difference := 0
		for j, c := range sig.colors {
			d := int(c) - int(other.colors[j])
			difference += max(d, -d)
		}
		if difference <= 12*len(sig.colors) {
			return true
		}
	}
	return false
}
