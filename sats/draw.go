package main

import (
	"image"
	"image/color"
	"math"
)

// line is a stroke of width w with round ends, anti-aliased.
func line(dst *image.RGBA, x0, y0, x1, y1, w float64, c color.NRGBA) {
	half := w / 2
	minX, maxX := int(math.Floor(math.Min(x0, x1)-half-1)), int(math.Ceil(math.Max(x0, x1)+half+1))
	minY, maxY := int(math.Floor(math.Min(y0, y1)-half-1)), int(math.Ceil(math.Max(y0, y1)+half+1))
	dx, dy := x1-x0, y1-y0
	l2 := dx*dx + dy*dy
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			px, py := float64(x)+0.5, float64(y)+0.5
			t := 0.0
			if l2 > 0 {
				t = math.Max(0, math.Min(1, ((px-x0)*dx+(py-y0)*dy)/l2))
			}
			d := math.Hypot(px-(x0+t*dx), py-(y0+t*dy))
			blend(dst, x, y, c, half+0.5-d)
		}
	}
}

// ring is a circle's outline, width w, centred on its radius.
func ring(dst *image.RGBA, cx, cy, rad, w float64, c color.NRGBA) {
	half := w / 2
	out := rad + half + 1
	for y := int(math.Floor(cy - out)); y <= int(math.Ceil(cy+out)); y++ {
		for x := int(math.Floor(cx - out)); x <= int(math.Ceil(cx+out)); x++ {
			d := math.Abs(math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy) - rad)
			blend(dst, x, y, c, half+0.5-d)
		}
	}
}

// triangle is filled, with hard edges softened by sampling.
func triangle(dst *image.RGBA, x0, y0, x1, y1, x2, y2 float64, c color.NRGBA) {
	minX, maxX := int(math.Floor(math.Min(x0, math.Min(x1, x2)))), int(math.Ceil(math.Max(x0, math.Max(x1, x2))))
	minY, maxY := int(math.Floor(math.Min(y0, math.Min(y1, y2)))), int(math.Ceil(math.Max(y0, math.Max(y1, y2))))
	edge := func(ax, ay, bx, by, px, py float64) float64 { return (bx-ax)*(py-ay) - (by-ay)*(px-ax) }
	inside := func(px, py float64) bool {
		a, b, d := edge(x0, y0, x1, y1, px, py), edge(x1, y1, x2, y2, px, py), edge(x2, y2, x0, y0, px, py)
		return (a >= 0 && b >= 0 && d >= 0) || (a <= 0 && b <= 0 && d <= 0)
	}
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			n := 0
			for _, o := range [4][2]float64{{0.25, 0.25}, {0.75, 0.25}, {0.25, 0.75}, {0.75, 0.75}} {
				if inside(float64(x)+o[0], float64(y)+o[1]) {
					n++
				}
			}
			blend(dst, x, y, c, float64(n)/4)
		}
	}
}
