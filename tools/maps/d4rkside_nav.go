// D4RKSIDE's addition to cargadgetd_app_maps (MIT): the things a driver
// reads at a glance. A turn card sized for a dashboard, a camera that faces
// along the route while the car is standing, and a compass.

package main

import (
	"image"
	"image/color"
	"math"
	"sync"

	"github.com/mrcyjanek/cargadgetd_app_maps/nav"
)

// d4rkNavScale is how much bigger than the app's own sizes the turn card and
// the time left are drawn. They were laid out for a small map; a car's is
// twice that wide, and read from an arm's length away.
func d4rkNavScale(w int) float32 {
	k := float32(w) / 570
	if k < 1 {
		return 1
	}
	if k > 2 {
		return 2
	}
	return k
}

// d4rkExitSize is the roundabout exit number on the turn card's sign.
func d4rkExitSize(w int) float32 { return 18 * d4rkNavScale(w) }

// d4rkTileCap is how many tiles one drawing of the map may hold. The app's
// own 80 is fewer than a tilted 720p view needs when the zoom is just above
// a whole level (up to 121): the far corners then fall off what was drawn,
// and the app fills them with its no-map streaks. Its tile cache holds 160,
// so this stops short of that.
func d4rkTileCap(w, h int) int {
	n := w * h / 6500
	if n < plateTileCap {
		return plateTileCap
	}
	if n > 150 {
		return 150
	}
	return n
}

// The view turns with the car.
//
// Upstream slews at 3.5 degrees a second, which is right for a motorway and
// nothing else: a right-angle turn takes the map 25 seconds, a U-turn 51, and
// in town the next turn arrives before the last one has finished. On its
// first real drive (2026-12-01) the map was reported as spinning slowly and
// facing some other way than the truck, with the receiver's course correct
// all along. The course was never the trouble; this was.
//
// So the view closes on the course the way the position closes on the fix:
// by a share of what is left, each frame. d4HeadTau is how far behind it
// trails. The receiver gives a course once a second, and a truck in a turn
// moves it twenty or thirty degrees between two of them; a little over half
// a second turns those steps into one sweep without the view visibly
// lagging the windscreen. d4HeadRate is a ceiling, for the one course in a
// thousand that is wild: the view then moves toward it for a frame or two
// and comes back, where a jump would have thrown the whole map.
const (
	d4HeadTau  = 0.6   // seconds
	d4HeadRate = 120.0 // degrees a second
)

// d4rkSlew is the camera's turn for one frame, in place of their slewHead.
func d4rkSlew(c *mapCam, dt float64) {
	d := angDelta(c.heading, c.targetHead)
	if dt <= 0 {
		return
	}
	if math.Abs(d) < 0.05 {
		c.heading = c.targetHead
		return
	}
	step := d * (1 - math.Exp(-dt/d4HeadTau))
	if most := d4HeadRate * dt; step > most {
		step = most
	} else if step < -most {
		step = -most
	}
	c.heading = normDeg(c.heading + step)
}

// d4rkFaceRoute points the camera along the route while GPS has no course to
// give: standing at the start, at a light, creeping in traffic. Above the
// camera's own following speed the car's real course decides, as before.
func d4rkFaceRoute(s *drive, fix loc) {
	if !fix.HasPos || (fix.HasSpeed && float64(fix.Kmh) >= camHeadFast && fix.HasCourse) {
		return
	}
	src := s.navSource()
	if src == nil || !src.Snapshot().HasRoute {
		return
	}
	head, ok := d4faced.bearing(src.Route(), fix.Lat, fix.Lon)
	if !ok {
		return
	}
	s.mu.Lock()
	// Still coasting down from speed, the last real course stands.
	if !s.cam.browsing && !s.cam.following {
		s.cam.targetHead = head
	}
	s.mu.Unlock()
}

// d4faced keeps the last answer: this is asked every frame, and the answer
// only changes when the fix or the route does.
var d4faced d4Faced

type d4Faced struct {
	mu       sync.Mutex
	first    *nav.Point
	n        int
	lat, lon float64
	head     float64
	ok       bool
}

func (f *d4Faced) bearing(pts []nav.Point, lat, lon float64) (float64, bool) {
	if len(pts) < 2 {
		return 0, false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.first != &pts[0] || f.n != len(pts) || f.lat != lat || f.lon != lon {
		f.first, f.n, f.lat, f.lon = &pts[0], len(pts), lat, lon
		f.head, f.ok = d4RouteBearing(pts, lat, lon)
	}
	return f.head, f.ok
}

const (
	// d4OnRoute: further than this from every part of the route, the car
	// is not on it and the route says nothing about which way it faces.
	d4OnRoute = 300.0
	// d4Ahead: the bearing is to the point this far along the route, so a
	// kink of a few metres at a junction does not turn the whole map.
	d4Ahead = 40.0
)

// d4RouteBearing is the direction of travel, in degrees clockwise from
// north, along pts at the place nearest (lat, lon).
func d4RouteBearing(pts []nav.Point, lat, lon float64) (float64, bool) {
	if len(pts) < 2 {
		return 0, false
	}
	const mPerDeg = 111320.0
	kx := math.Cos(lat*math.Pi/180) * mPerDeg
	xy := func(p nav.Point) (float64, float64) { return (p.Lon - lon) * kx, (p.Lat - lat) * mPerDeg }
	best, at, along := math.Inf(1), -1, 0.0
	for i := 0; i+1 < len(pts); i++ {
		ax, ay := xy(pts[i])
		bx, by := xy(pts[i+1])
		dx, dy := bx-ax, by-ay
		t := 0.0
		if l2 := dx*dx + dy*dy; l2 > 0 {
			t = math.Max(0, math.Min(1, -(ax*dx+ay*dy)/l2))
		}
		px, py := ax+t*dx, ay+t*dy
		if d := px*px + py*py; d < best {
			best, at, along = d, i, t
		}
	}
	if at < 0 || best > d4OnRoute*d4OnRoute {
		return 0, false
	}
	ax, ay := xy(pts[at])
	ex, ey := xy(pts[at+1])
	sx, sy := ax+along*(ex-ax), ay+along*(ey-ay)
	cx, cy, left := sx, sy, d4Ahead
	for i := at + 1; ; i++ {
		seg := math.Hypot(ex-cx, ey-cy)
		if seg >= left || i+1 >= len(pts) {
			if seg > 0 {
				f := math.Min(1, left/seg)
				cx, cy = cx+f*(ex-cx), cy+f*(ey-cy)
			}
			break
		}
		left -= seg
		cx, cy = ex, ey
		ex, ey = xy(pts[i+1])
	}
	if math.Hypot(cx-sx, cy-sy) < 1 {
		return 0, false
	}
	return normDeg(math.Atan2(cx-sx, cy-sy) * 180 / math.Pi), true
}

// d4Cardinal is a heading as a driver says it.
func d4Cardinal(deg float64) string {
	names := [...]string{"N", "NE", "E", "SE", "S", "SW", "W", "NW"}
	return names[int(math.Floor(normDeg(deg)/45+0.5))%8]
}

// d4compass draws which way the car faces: the letters in the middle, and
// an N on the rim that stays on north as the map turns under it. It sits
// under the time left, in the corner the turn card never reaches.
func d4compass(m *mapsPlugin, u *d4UI, dst *image.RGBA, lk d4Look, px func(float64) int) {
	m.d.mu.Lock()
	head, have := m.d.cam.heading, m.d.cam.has
	m.d.mu.Unlock()
	if !have {
		return
	}
	b := dst.Bounds()
	_, dist, _, _ := navMetrics(b.Dx())
	rad := px(60)
	cx, cy := b.Max.X-px(18)-rad, b.Min.Y+int(dist*1.6)+px(34)+rad
	disc := image.Rect(cx-rad, cy-rad, cx+rad, cy+rad)
	d4round(dst, disc.Add(image.Pt(0, px(3))), rad, color.NRGBA{A: 70})
	d4round(dst, disc, rad, lk.surface)
	d4ring(dst, float64(cx), float64(cy), float64(rad)-float64(px(2)), float64(px(2)), lk.outline)
	// The map has the car's heading at the top, so north is that far round
	// to the left of it.
	rim := float64(rad) - float64(px(17))
	for quarter, name := range [...]string{"N", "E", "S", "W"} {
		sin, cos := math.Sincos((float64(quarter)*90 - head) * math.Pi / 180)
		x, y := float64(cx)+sin*rim, float64(cy)-cos*rim
		if name == "N" {
			d4text(dst, u.face(px(22), lk), name, int(x+0.5), int(y+0.5), lk.accent, true)
			continue
		}
		dot := px(4)
		d4round(dst, image.Rect(int(x)-dot, int(y)-dot, int(x)+dot, int(y)+dot), dot, lk.dim)
	}
	d4text(dst, u.face(px(36), lk), d4Cardinal(head), cx, cy, lk.ink, true)
}
