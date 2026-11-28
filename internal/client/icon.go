package client

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
)

// iconPNG: the picture TVs show next to the server's name — a play sign on a blue tile.
var iconPNG = func() []byte {
	const n = 120
	img := image.NewRGBA(image.Rect(0, 0, n, n))
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			// rounded corners
			r := 22
			cx, cy := x, y
			if cx < r {
				cx = r
			} else if cx > n-1-r {
				cx = n - 1 - r
			}
			if cy < r {
				cy = r
			} else if cy > n-1-r {
				cy = n - 1 - r
			}
			if (x-cx)*(x-cx)+(y-cy)*(y-cy) > r*r {
				continue
			}
			t := float64(x+y) / float64(2*n)
			c := color.RGBA{uint8(46 + 40*t), uint8(110 + 30*t), uint8(230 - 30*t), 255}
			// the play triangle
			if x >= 46 && x <= 84 {
				h := float64(x-46) / 38 * 22
				if float64(y) >= 60-(22-h) && float64(y) <= 60+(22-h) {
					c = color.RGBA{255, 255, 255, 255}
				}
			}
			img.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	return b.Bytes()
}()
