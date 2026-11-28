package main

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"strings"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

// blend puts c at alpha a (0..1) over one opaque pixel.
func blend(dst *image.RGBA, x, y int, c color.NRGBA, a float64) {
	if a <= 0 || !image.Pt(x, y).In(dst.Rect) {
		return
	}
	a *= float64(c.A) / 255
	if a > 1 {
		a = 1
	}
	i := dst.PixOffset(x, y)
	p := dst.Pix[i : i+4 : i+4]
	k := 1 - a
	p[0] = uint8(float64(c.R)*a + float64(p[0])*k + 0.5)
	p[1] = uint8(float64(c.G)*a + float64(p[1])*k + 0.5)
	p[2] = uint8(float64(c.B)*a + float64(p[2])*k + 0.5)
	p[3] = 255
}

func withAlpha(c color.NRGBA, pct int) color.NRGBA {
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	c.A = uint8(int(c.A) * pct / 100)
	return c
}

func fill(dst *image.RGBA, r image.Rectangle, c color.NRGBA) {
	r = r.Intersect(dst.Rect)
	if r.Empty() {
		return
	}
	if c.A == 255 {
		draw.Draw(dst, r, &image.Uniform{C: c}, image.Point{}, draw.Src)
		return
	}
	draw.Draw(dst, r, &image.Uniform{C: c}, image.Point{}, draw.Over)
}

// fillRound is a rectangle with corners of radius rad, anti-aliased.
func fillRound(dst *image.RGBA, r image.Rectangle, rad int, c color.NRGBA) {
	if r.Empty() || c.A == 0 {
		return
	}
	if m := min(r.Dx(), r.Dy()) / 2; rad > m {
		rad = m
	}
	if rad <= 0 {
		fill(dst, r, c)
		return
	}
	// The middle band and the two side bands are plain fills.
	fill(dst, image.Rect(r.Min.X, r.Min.Y+rad, r.Max.X, r.Max.Y-rad), c)
	fill(dst, image.Rect(r.Min.X+rad, r.Min.Y, r.Max.X-rad, r.Min.Y+rad), c)
	fill(dst, image.Rect(r.Min.X+rad, r.Max.Y-rad, r.Max.X-rad, r.Max.Y), c)
	R := float64(rad)
	corner := func(x0, y0 int, cx, cy float64) {
		for y := y0; y < y0+rad; y++ {
			for x := x0; x < x0+rad; x++ {
				d := math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy)
				cov := R - d + 0.5
				if cov > 1 {
					cov = 1
				}
				blend(dst, x, y, c, cov)
			}
		}
	}
	corner(r.Min.X, r.Min.Y, float64(r.Min.X+rad), float64(r.Min.Y+rad))
	corner(r.Max.X-rad, r.Min.Y, float64(r.Max.X-rad), float64(r.Min.Y+rad))
	corner(r.Min.X, r.Max.Y-rad, float64(r.Min.X+rad), float64(r.Max.Y-rad))
	corner(r.Max.X-rad, r.Max.Y-rad, float64(r.Max.X-rad), float64(r.Max.Y-rad))
}

func fillCircle(dst *image.RGBA, cx, cy, rad float64, c color.NRGBA) {
	for y := int(cy - rad - 1); y <= int(cy+rad+1); y++ {
		for x := int(cx - rad - 1); x <= int(cx+rad+1); x++ {
			d := math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy)
			cov := rad - d + 0.5
			if cov > 1 {
				cov = 1
			}
			blend(dst, x, y, c, cov)
		}
	}
}

// scaled is src fitted into an n×n square, cached by the caller.
func scaled(src *image.RGBA, n int) *image.RGBA {
	if src == nil || n < 1 {
		return nil
	}
	dst := image.NewRGBA(image.Rect(0, 0, n, n))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), xdraw.Src, nil)
	return dst
}

// cover scales src to fill w×h, cropping the overflow, centred.
func cover(src *image.RGBA, w, h int) *image.RGBA {
	if src == nil || w < 1 || h < 1 {
		return nil
	}
	sb := src.Bounds()
	sx := float64(w) / float64(sb.Dx())
	sy := float64(h) / float64(sb.Dy())
	s := math.Max(sx, sy)
	cw := int(math.Round(float64(w) / s))
	ch := int(math.Round(float64(h) / s))
	x0 := sb.Min.X + (sb.Dx()-cw)/2
	y0 := sb.Min.Y + (sb.Dy()-ch)/2
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, image.Rect(x0, y0, x0+cw, y0+ch), xdraw.Src, nil)
	return dst
}

// Text is a face, or the bitmap font scaled when the kit has none.
type Text struct {
	face  font.Face
	px    int
	scale int
}

func textFace(k *Kit, px int) Text {
	if f := k.Face(px); f != nil {
		return Text{face: f, px: px}
	}
	s := px / 13
	if s < 1 {
		s = 1
	}
	return Text{face: basicfont.Face7x13, px: 13 * s, scale: s}
}

func (t Text) width(s string) int {
	w := font.MeasureString(t.face, s).Ceil()
	if t.scale > 1 {
		w *= t.scale
	}
	return w
}

// fit cuts s with an ellipsis to max pixels.
func (t Text) fit(s string, max int) string {
	s = strings.TrimSpace(s)
	if t.width(s) <= max {
		return s
	}
	r := []rune(s)
	for len(r) > 0 {
		r = r[:len(r)-1]
		if c := strings.TrimSpace(string(r)) + "…"; t.width(c) <= max {
			return c
		}
	}
	return ""
}

// draw puts s with its vertical centre at cy; x is the left edge, or the
// centre when centred.
func (t Text) draw(dst *image.RGBA, s string, x, cy int, c color.NRGBA, centred bool) {
	if s == "" {
		return
	}
	w := t.width(s)
	if centred {
		x -= w / 2
	}
	if t.scale > 1 {
		t.drawScaled(dst, s, x, cy, c)
		return
	}
	m := t.face.Metrics()
	asc, desc := m.Ascent.Ceil(), m.Descent.Ceil()
	base := cy + (asc-desc)/2
	d := &font.Drawer{Dst: dst, Src: image.NewUniform(c), Face: t.face, Dot: fixed.P(x, base)}
	d.DrawString(s)
}

func (t Text) drawScaled(dst *image.RGBA, s string, x, cy int, c color.NRGBA) {
	face := basicfont.Face7x13
	w := font.MeasureString(face, s).Ceil()
	tmp := image.NewAlpha(image.Rect(0, 0, w+2, face.Height+2))
	d := &font.Drawer{Dst: tmp, Src: image.Opaque, Face: face, Dot: fixed.P(1, face.Ascent)}
	d.DrawString(s)
	y0 := cy - (face.Height*t.scale)/2
	for py := 0; py < tmp.Rect.Dy(); py++ {
		for px := 0; px < tmp.Rect.Dx(); px++ {
			a := tmp.AlphaAt(px, py).A
			if a == 0 {
				continue
			}
			for sy := 0; sy < t.scale; sy++ {
				for sx := 0; sx < t.scale; sx++ {
					blend(dst, x+px*t.scale+sx, y0+py*t.scale+sy, c, float64(a)/255)
				}
			}
		}
	}
}
