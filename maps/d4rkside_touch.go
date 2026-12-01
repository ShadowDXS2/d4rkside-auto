// D4RKSIDE's addition to cargadgetd_app_maps (MIT): the map under fingers.
// Pinch to zoom, two fingers to move, two fingers twisted to turn the map,
// double tap to zoom in, two-finger tap to zoom out, a double tap held and
// dragged to zoom with one finger, keys that zoom for as long as they are
// held, and a way back to the car.

package main

/*
#include <stdint.h>
*/
import "C"

import (
	"image"
	"image/color"
	"math"
	"time"
	"unsafe"
)

// d4rkZoomKeys keeps the app's own two zoom squares off the screen: the keys
// drawn here take their place.
const d4rkZoomKeys = true

// cargadgetd_app_maps_touches is every finger on the glass, from a shell that
// passes them on: n triplets of id, x, y, the one this is about included.
// action is as touch (0 up, 1 down, 2 move); index is the finger that came
// down or lifted. A shell that calls this does not also call touch.
//
//export cargadgetd_app_maps_touches
func cargadgetd_app_maps_touches(pts *C.int32_t, n, action, index C.int) {
	if pts == nil || n < 1 || n > 32 {
		return
	}
	raw := unsafe.Slice((*int32)(unsafe.Pointer(pts)), int(n)*3)
	d4hands.event(app, append([]int32(nil), raw...), int(action), int(index), time.Now())
}

const (
	d4TapTime    = 350 * time.Millisecond // a tap, and the gap inside a double tap
	d4Reveal     = 6 * time.Second        // the zoom keys stay this long after a touch
	d4KeyHold    = 400 * time.Millisecond // a zoom key held this long keeps zooming
	d4KeyRate    = 1.6                    // levels a second while it is held
	d4GlideRate  = 5.0                    // levels a second, a tap's one level
	d4HandsIdle  = 0
	d4HandsOne   = 1
	d4HandsPinch = 2
	d4HandsSpent = 3 // a pinch is over and a finger is still down

	// Two fingers spreading are never quite parallel to where they began,
	// and a map that swings a few degrees with every pinch is a map that
	// cannot be zoomed straight. So a gesture is one or the other: the map
	// turns once the fingers have twisted this far, unless they had already
	// pinched this much, and then it only zooms until they lift.
	d4TwistStart = 12.0 // degrees
	d4PinchFirst = 0.32 // zoom levels, a quarter further apart or closer
	d4TurnOpen   = 0    // not yet either
	d4TurnOn     = 1
	d4TurnOff    = 2
)

// d4Hands follows the fingers of one gesture.
type d4Hands struct {
	mode           int
	lead, a, b     int32
	ax, ay, bx, by float64 // the two pinching fingers, as last seen
	startD         float64
	startX, startY float64
	moved          bool
	began          time.Time
	turn           int     // d4TurnOpen and the rest
	twist          float64 // degrees the fingers have turned while it was open
}

var d4hands = &d4Hands{}

func d4finger(pts []int32, id int32) (x, y float64, ok bool) {
	for i := 0; i+2 < len(pts); i += 3 {
		if pts[i] == id {
			return float64(pts[i+1]), float64(pts[i+2]), true
		}
	}
	return 0, 0, false
}

func (g *d4Hands) event(m *mapsPlugin, pts []int32, action, index int, now time.Time) {
	n := len(pts) / 3
	if n < 1 {
		return
	}
	if index < 0 || index >= n {
		index = 0
	}
	id := pts[index*3]
	slop := d4slop(m)
	switch action {
	case 1:
		if n == 1 {
			if g.mode == d4HandsOne {
				d4cancel(m)
			}
			g.mode, g.lead = d4HandsOne, id
			m.touch(int(pts[1]), int(pts[2]), 1)
			return
		}
		if g.mode != d4HandsOne || n != 2 {
			return
		}
		// A second finger: the first was not a tap or a drag after all.
		d4cancel(m)
		other := pts[0]
		if other == g.lead {
			other = pts[3]
		}
		g.mode, g.a, g.b = d4HandsPinch, g.lead, other
		g.ax, g.ay, _ = d4finger(pts, g.a)
		g.bx, g.by, _ = d4finger(pts, g.b)
		g.startD = math.Hypot(g.bx-g.ax, g.by-g.ay)
		g.startX, g.startY = (g.ax+g.bx)/2, (g.ay+g.by)/2
		g.moved, g.began = false, now
		g.turn, g.twist = d4TurnOpen, 0
		d4ui.reveal(now)
	case 2:
		switch g.mode {
		case d4HandsOne:
			if x, y, ok := d4finger(pts, g.lead); ok {
				m.touch(int(x), int(y), 2)
			}
		case d4HandsPinch:
			ax, ay, okA := d4finger(pts, g.a)
			bx, by, okB := d4finger(pts, g.b)
			if !okA || !okB {
				return
			}
			d := math.Hypot(bx-ax, by-ay)
			mx, my := (ax+bx)/2, (ay+by)/2
			if !g.moved {
				// Two fingers resting are not yet a pinch; when they
				// become one, it starts from where they are, not with
				// a jump for the slack. A twist about their middle moves
				// neither the middle nor the gap, so it is asked for too.
				swing := math.Abs(d4twist(g.ax, g.ay, g.bx, g.by, ax, ay, bx, by)) * math.Pi / 180 * d / 2
				if math.Abs(d-g.startD) < slop && math.Hypot(mx-g.startX, my-g.startY) < slop && swing < slop {
					return
				}
				g.moved = true
				g.twist = d4twist(g.ax, g.ay, g.bx, g.by, ax, ay, bx, by)
				g.ax, g.ay, g.bx, g.by = ax, ay, bx, by
				return
			}
			was := math.Hypot(g.bx-g.ax, g.by-g.ay)
			wasX, wasY := (g.ax+g.bx)/2, (g.ay+g.by)/2
			delta, turn := 0.0, 0.0
			if d > slop && was > slop {
				delta = math.Log2(d / was)
			}
			// Fingers nearly touching have no direction worth following.
			if d > slop*3 && was > slop*3 {
				turn = d4twist(g.ax, g.ay, g.bx, g.by, ax, ay, bx, by)
			}
			switch g.turn {
			case d4TurnOpen:
				g.twist += turn
				turn = 0
				if math.Abs(g.twist) >= d4TwistStart {
					g.turn = d4TurnOn
				} else if g.startD > slop && math.Abs(math.Log2(d/g.startD)) >= d4PinchFirst {
					g.turn = d4TurnOff
				}
			case d4TurnOff:
				turn = 0
			}
			d4zoomAt(m.d, mx, my, delta, turn, mx-wasX, my-wasY, true)
			g.ax, g.ay, g.bx, g.by = ax, ay, bx, by
			d4ui.reveal(now)
		}
	default:
		switch {
		case g.mode == d4HandsOne && id == g.lead:
			m.touch(int(pts[index*3+1]), int(pts[index*3+2]), 0)
			g.mode = d4HandsIdle
		case g.mode == d4HandsPinch && (id == g.a || id == g.b):
			if !g.moved && now.Sub(g.began) < d4TapTime {
				// Two fingers, down and up: out one level.
				d4ui.glide(-1, g.startX, g.startY)
			}
			d4letGo(m.d)
			g.mode = d4HandsSpent
		}
		if n == 1 {
			g.mode = d4HandsIdle
		}
	}
}

// d4twist is how far the line from finger a to finger b has turned, in
// degrees, clockwise as the driver sees it.
func d4twist(ax0, ay0, bx0, by0, ax1, ay1, bx1, by1 float64) float64 {
	was := math.Atan2(by0-ay0, bx0-ax0)
	is := math.Atan2(by1-ay1, bx1-ax1)
	return angDelta(was*180/math.Pi, is*180/math.Pi)
}

// d4slop is how far a finger may wander and still be resting.
func d4slop(m *mapsPlugin) float64 {
	m.d.mu.Lock()
	h := m.d.h
	m.d.mu.Unlock()
	if h < 240 {
		h = 240
	}
	return float64(h) / 720 * 14
}

// d4cancel ends a one-finger touch without it counting as a tap or a press.
func d4cancel(m *mapsPlugin) {
	u := d4ui
	u.mu.Lock()
	u.down, u.dbl, u.onMap, u.tapAt = "", false, false, time.Time{}
	u.mu.Unlock()
	if m.chromeTap {
		m.d.touchChrome(-10000, -10000, 0)
		m.chromeTap = false
	}
	m.d.endMapDrag()
}

// d4zoomAt zooms by delta levels and turns the map by turn degrees, clockwise
// on the glass, with the ground under (x, y) staying under it, after moving
// the view (dx, dy) pixels with the fingers. The view then belongs to the
// driver until it is handed back; a turned map eases round to the car's way
// again when it is.
func d4zoomAt(s *drive, x, y, delta, turn, dx, dy float64, held bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := &s.cam
	w, h := s.w, s.h
	if !c.has || w < 1 || h < 1 {
		return
	}
	if dx != 0 || dy != 0 {
		c.pan(x, y, dx, dy, w, h)
	}
	if delta != 0 || turn != 0 {
		z := c.sampleZoom()
		wx, wy := c.screenWorldF(x, y, w, h, z)
		lat, lon := worldToLatLon(wx, wy, z)
		if delta != 0 {
			c.nudgeZoom(delta)
		}
		// The heading is the compass bearing at the top of the screen: the
		// map going round clockwise is that bearing going down.
		c.heading = normDeg(c.heading - turn)
		z = c.sampleZoom()
		gx, gy := worldPx(lat, lon, z)
		ux, uy := c.screenWorldF(x, y, w, h, z)
		cx, cy := worldPx(c.lat, c.lon, z)
		c.lat, c.lon = worldToLatLon(cx+(gx-ux), cy+(gy-uy), z)
	}
	c.browsing, c.returning, c.dragging = true, false, held
	c.browseUntil = s.holdUntil()
}

// d4letGo is the fingers leaving a view they moved.
func d4letGo(s *drive) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cam.browsing {
		s.cam.dragging = false
		s.cam.browseUntil = s.holdUntil()
	}
}

// d4follow puts the view back behind the car at once: on it, facing the way
// it is going, at the zoom its speed calls for.
func d4follow(s *drive) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := &s.cam
	c.browsing, c.returning, c.dragging = false, false, false
	c.browseUntil = time.Time{}
	if !c.has {
		return
	}
	if c.hasCar {
		c.lat, c.lon = c.carLat, c.carLon
	}
	c.heading = c.targetHead
	c.zoom = c.zoomTarget()
	c.pitch = c.wantPitch()
	c.holdZoomMiss()
}

// d4away is whether the view has been taken off the car.
func d4away(s *drive) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cam.has && s.cam.showZoom()
}

func (u *d4UI) reveal(now time.Time) {
	u.mu.Lock()
	u.shown = now.Add(d4Reveal)
	u.mu.Unlock()
}

// glide zooms by levels over a moment, about (x, y).
func (u *d4UI) glide(levels, x, y float64) {
	u.mu.Lock()
	u.glideLeft += levels
	u.glideX, u.glideY = x, y
	u.mu.Unlock()
}

// d4mapTouch is one finger on the map itself: nothing of ours or the app's
// was under it. It reports whether the touch was used up here, which a
// double tap is; anything else goes on to pan the map.
func d4mapTouch(m *mapsPlugin, x, y, action int, now time.Time) bool {
	u := d4ui
	slop := d4slop(m)
	u.mu.Lock()
	defer u.mu.Unlock()
	switch action {
	case 1:
		u.shown = now.Add(d4Reveal)
		if !u.tapAt.IsZero() && now.Sub(u.tapAt) < d4TapTime && math.Hypot(float64(x-u.tapX), float64(y-u.tapY)) < slop*4 {
			u.dbl, u.dblMoved, u.tapAt = true, false, time.Time{}
			u.downX, u.downY, u.dblY = x, y, y
			return true
		}
		u.onMap, u.downAt, u.downX, u.downY = true, now, x, y
		return false
	case 2:
		if u.dbl {
			if !u.dblMoved {
				if math.Abs(float64(y-u.downY)) < slop {
					return true
				}
				u.dblMoved, u.dblY = true, y
				return true
			}
			// Down the screen is closer, a third of its height a level.
			h := u.lastH
			if h < 240 {
				h = 720
			}
			u.pendZoom += float64(y-u.dblY) / (float64(h) / 3)
			u.pendX, u.pendY = float64(u.downX), float64(u.downY)
			u.dblY = y
			u.shown = now.Add(d4Reveal)
			return true
		}
		if u.onMap && math.Hypot(float64(x-u.downX), float64(y-u.downY)) > slop {
			u.onMap = false
		}
		return false
	default:
		if u.dbl {
			u.dbl = false
			if !u.dblMoved {
				u.glideLeft++
				u.glideX, u.glideY = float64(u.downX), float64(u.downY)
			}
			u.letGo = true
			return true
		}
		if u.onMap && now.Sub(u.downAt) < d4TapTime {
			u.tapAt, u.tapX, u.tapY = now, x, y
		}
		u.onMap = false
		return false
	}
}

// d4controls draws what the driver zooms with and steps the zoom that is
// under way. Called every frame, before the trip's own controls.
func d4controls(m *mapsPlugin, u *d4UI, dst *image.RGBA, lk d4Look, px func(float64) int,
	lit func(string, color.NRGBA) color.NRGBA, state string, now time.Time) {
	b := dst.Bounds()
	u.mu.Lock()
	dt := now.Sub(u.lastDraw).Seconds()
	u.lastDraw, u.lastH = now, b.Dy()
	if dt < 0 || dt > 0.25 {
		dt = 0
	}
	// A key that is still held keeps going.
	held := 0.0
	if (u.down == "zin" || u.down == "zout") && !u.keyAt.IsZero() && now.Sub(u.keyAt) > d4KeyHold {
		held = d4KeyRate * dt
		if u.down == "zout" {
			held = -held
		}
		u.shown = now.Add(d4Reveal)
	}
	glide := 0.0
	if u.glideLeft != 0 {
		glide = math.Copysign(math.Min(math.Abs(u.glideLeft), d4GlideRate*dt), u.glideLeft)
		u.glideLeft -= glide
		if math.Abs(u.glideLeft) < 1e-6 {
			u.glideLeft = 0
		}
	}
	pend, pendX, pendY := u.pendZoom, u.pendX, u.pendY
	u.pendZoom = 0
	letGo := u.letGo
	u.letGo = false
	shown := now.Before(u.shown)
	u.mu.Unlock()

	midX, midY := float64(b.Dx())/2, float64(b.Dy())*camAnchor
	gx, gy := midX, midY
	u.mu.Lock()
	if u.glideX >= 0 {
		gx, gy = u.glideX, u.glideY
	}
	u.mu.Unlock()
	if held != 0 {
		d4zoomAt(m.d, midX, midY, held, 0, 0, 0, true)
	}
	if glide != 0 {
		d4zoomAt(m.d, gx, gy, glide, 0, 0, 0, false)
	}
	if pend != 0 {
		d4zoomAt(m.d, pendX, pendY, pend, 0, 0, 0, true)
	}
	if letGo {
		d4letGo(m.d)
	}

	away := d4away(m.d)
	if !shown && !away {
		return
	}
	shadow := color.NRGBA{A: 70}
	// The keys: under the compass, each a thumb wide.
	_, dist, _, _ := navMetrics(b.Dx())
	side := px(84)
	cx := b.Max.X - px(18) - px(60)
	top := b.Min.Y + int(dist*1.6) + px(34) + px(120) + px(22)
	for i, id := range [...]string{"zin", "zout"} {
		r := image.Rect(cx-side/2, top+i*(side+px(14)), cx+side/2, top+i*(side+px(14))+side)
		if r.Max.Y > b.Max.Y-px(8) {
			break
		}
		d4round(dst, r.Add(image.Pt(0, px(3))), side/2, shadow)
		d4round(dst, r, side/2, lit(id, lk.surface))
		mx, my := float64(r.Min.X+r.Max.X)/2, float64(r.Min.Y+r.Max.Y)/2
		arm, thick := float64(side)*0.22, float64(side)*0.075
		d4line(dst, mx-arm, my, mx+arm, my, thick, lk.ink)
		if id == "zin" {
			d4line(dst, mx, my-arm, mx, my+arm, thick, lk.ink)
		}
		u.hit(r, id)
	}
	if !away {
		return
	}
	// The way back, along the bottom, clear of the trip's card.
	left := b.Min.X
	switch state {
	case "preview", "routing", "error":
		left += px(16) + min(px(470), b.Dx()-px(32))
	}
	f := u.face(px(25), lk)
	label := "Re-center"
	pw, ph := d4width(f, label)+px(96), px(68)
	mid := (left + b.Max.X) / 2
	pill := image.Rect(mid-pw/2, b.Max.Y-px(18)-ph, mid+pw/2, b.Max.Y-px(18))
	d4round(dst, pill.Add(image.Pt(0, px(3))), ph/2, shadow)
	d4round(dst, pill, ph/2, lit("follow", lk.accent))
	ax, ay, s := float64(pill.Min.X+px(40)), float64(pill.Min.Y+pill.Max.Y)/2, float64(px(15))
	on := color.NRGBA{R: lk.onAccent.R, G: lk.onAccent.G, B: lk.onAccent.B, A: 255}
	fillTriPx(dst, ax, ay-s, ax-s*0.8, ay+s*0.85, ax, ay+s*0.4, on)
	fillTriPx(dst, ax, ay-s, ax+s*0.8, ay+s*0.85, ax, ay+s*0.4, on)
	d4text(dst, f, label, pill.Min.X+px(66), (pill.Min.Y+pill.Max.Y)/2, lk.onAccent, false)
	u.hit(pill, "follow")
}

// d4rkArrow draws the car. The app's own arrow points up the screen, which is
// the way the car is going for as long as the map has that at the top. On a
// map the driver has turned it would point at nothing, so there it is drawn
// facing the way the car faces on the map.
//
// And bigger than theirs: forty pixels of arrow is a phone's arrow, and on a
// screen an arm's length away at any zoom but the closest it was a red speck
// (d4Big).
func d4rkArrow(dst *image.RGBA, cam mapCam, cx, cy int) {
	turn := angDelta(cam.heading, cam.targetHead)
	if math.Abs(turn) < 1 {
		turn = 0
	}
	k := d4Big(dst.Bounds().Dy())
	sin, cos := math.Sincos(turn * math.Pi / 180)
	at := func(x, y float64) (float64, float64) {
		return float64(cx) + x*cos - y*sin, float64(cy) + x*sin + y*cos
	}
	tri := func(tip, half, tail float64, c color.NRGBA) {
		x0, y0 := at(0, -tip*k)
		x1, y1 := at(-half*k, tail*k)
		x2, y2 := at(half*k, tail*k)
		fillTriPx(dst, x0, y0, x1, y1, x2, y2, c)
	}
	// The edge is a fixed few pixels, not a share of the arrow: it is there
	// to part the arrow from the road under it, and a thick one eats the
	// colour.
	rim := 3.0 / k
	tri(16+2*rim, 12+1.6*rim, 10+rim, colArrowEdge)
	tri(16, 12, 10, colLime)
}
