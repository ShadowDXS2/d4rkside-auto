package main

import (
	"image"
	"image/color"
	"strconv"
)

// lowBattery is the one colour not from the theme: a battery about to die
// should not look like the accent.
var lowBattery = color.NRGBA{R: 0xe5, G: 0x48, B: 0x4d, A: 255}

// statusScale: the car's status is read at arm's length, at a glance, so it is
// drawn nearly twice the phone's size (Android Auto's own is about this big).
const statusScale = 1.9

// drawStatus is the block above the clock, centred on cx: signal bars
// (cellular, or Wi-Fi on a phone with no modem) and the network generation
// on one row with its middle at cy1, the battery and its percentage on the
// next at cy2. Two rows, because at this size one does not fit the rail.
func (s *Shell) drawStatus(dst *image.RGBA, look *Look, st Status, cx, cy1, cy2 int) {
	h := dst.Rect.Dy()
	u := func(v float64) int { return px(h, v*statusScale) }
	small := textFace(s.kit, u(14))

	bars := st.Cellular
	tech := st.Tech
	if bars == nil && st.Wifi != nil {
		bars, tech = st.Wifi, ""
	}
	if bars != nil {
		barW, barGap := u(4), u(2)
		sigW := 4*barW + 3*barGap
		techW := 0
		if tech != "" {
			techW = small.width(tech) + u(3)
		}
		x := cx - (sigW+techW)/2
		for i := 0; i < 4; i++ {
			bh := u(float64(5 + 3*i))
			c := look.Track
			if i < *bars {
				c = look.Ink
			}
			r := image.Rect(x, cy1+u(7)-bh, x+barW, cy1+u(7))
			fillRound(dst, r, barW/3, c)
			x += barW + barGap
		}
		x -= barGap
		if techW > 0 {
			small.draw(dst, tech, x+u(3), cy1, look.Ink, false)
		}
	}
	if st.Battery == nil {
		return
	}
	level := *st.Battery
	pct := strconv.Itoa(level)
	batW, batH := u(23), u(12)
	pctW := small.width(pct) + u(3)
	x := cx - (pctW+batW)/2
	small.draw(dst, pct, x, cy2, look.Ink, false)
	x += pctW
	body := image.Rect(x, cy2-batH/2, x+batW-u(2), cy2+batH/2)
	fillRound(dst, body, u(3), look.Outline)
	inner := body.Inset(u(1.5))
	fillRound(dst, inner, u(2), look.Background)
	fill := inner.Inset(u(1))
	fill.Max.X = fill.Min.X + fill.Dx()*clamp(level, 0, 100)/100
	c := look.Ink
	switch {
	case st.Charging:
		c = look.Accent
	case level <= 15:
		c = lowBattery
	}
	fillRound(dst, fill, u(1), c)
	nub := image.Rect(body.Max.X, cy2-u(3), body.Max.X+u(2), cy2+u(3))
	fillRound(dst, nub, u(1), look.Outline)
	if st.Charging {
		drawBolt(dst, body, look.Ink)
	}
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// drawBolt is a small lightning mark over the battery while charging.
func drawBolt(dst *image.RGBA, r image.Rectangle, c color.NRGBA) {
	cx, cy := (r.Min.X+r.Max.X)/2, (r.Min.Y+r.Max.Y)/2
	hh := r.Dy() / 2
	for y := -hh + 1; y < hh; y++ {
		off := -y / 2
		if y > 0 {
			off = -y/2 + 1
		}
		x := cx + off
		blend(dst, x, cy+y, c, 1)
		blend(dst, x+1, cy+y, c, 0.6)
	}
}
