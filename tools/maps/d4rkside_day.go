// D4RKSIDE's addition to cargadgetd_app_maps (MIT), dropped into its tree by
// D4RKSIDE-Linux's device/cheetah/58-auto.sh: a map for a windscreen, in daylight and at
// night, and how fast the car is going.
//
// # Why the map does not wear the phone's theme any more
//
// It used to: land the phone's backdrop, roads the phone's neutrals, the
// biggest roads a mix toward the phone's text colour. On a phone set to
// black with red text that is thin grey lines on black with red motorways
// and a red route, and on its first real drive (2026-12-01, mid-afternoon,
// sun on the screen) it could not be read. A theme is chosen to look right
// in a hand; a map is read at a glance through glare, and the two do not
// want the same colours.
//
// So the map has two looks of its own, and takes one thing from the phone:
// the accent, kept for what the driver is following. The route and the car
// are the accent; no road ever is.
//
//   - Day is ink on paper: pale land, roads darker the bigger they are.
//     Dark on light is what survives glare.
//   - Night is the reverse: dark land (black, on a phone whose theme is
//     black), roads lighter the bigger they are, the biggest nearly white.
//
// Which one is up is the sun's doing unless the driver says otherwise: the
// round key at the bottom right goes Auto, Day, Night. Auto works out where
// the sun is from the last fix and the clock. The position is used for that
// sum and kept in memory only; nothing here writes it anywhere.

package main

import (
	"bufio"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mrcyjanek/cargadgetd_sdk/cfg"
)

const (
	d4LookAuto  = "auto"
	d4LookDay   = "day"
	d4LookNight = "night"
)

func d4NormalLook(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case d4LookDay:
		return d4LookDay
	case d4LookNight:
		return d4LookNight
	default:
		return d4LookAuto
	}
}

// d4NextLook is what the key goes to from each.
func d4NextLook(v string) string {
	switch d4NormalLook(v) {
	case d4LookAuto:
		return d4LookDay
	case d4LookDay:
		return d4LookNight
	default:
		return d4LookAuto
	}
}

// d4SunElevation is how far the sun is above the horizon, in degrees, at a
// place and a moment. NOAA's short form: good to a fraction of a degree,
// which is far finer than deciding whether it is dark needs.
func d4SunElevation(lat, lon float64, at time.Time) float64 {
	t := at.UTC()
	hour := float64(t.Hour()) + float64(t.Minute())/60 + float64(t.Second())/3600
	g := 2 * math.Pi / 365 * (float64(t.YearDay()) - 1 + (hour-12)/24)
	eq := 229.18 * (0.000075 + 0.001868*math.Cos(g) - 0.032077*math.Sin(g) -
		0.014615*math.Cos(2*g) - 0.040849*math.Sin(2*g))
	decl := 0.006918 - 0.399912*math.Cos(g) + 0.070257*math.Sin(g) -
		0.006758*math.Cos(2*g) + 0.000907*math.Sin(2*g) -
		0.002697*math.Cos(3*g) + 0.00148*math.Sin(3*g)
	solar := hour*60 + eq + 4*lon // minutes of true solar time
	ha := (solar/4 - 180) * math.Pi / 180
	phi := lat * math.Pi / 180
	cosZenith := math.Sin(phi)*math.Sin(decl) + math.Cos(phi)*math.Cos(decl)*math.Cos(ha)
	return 90 - math.Acos(math.Max(-1, math.Min(1, cosZenith)))*180/math.Pi
}

// Dusk and dawn, with a gap between so a sun sitting on the horizon does not
// flip the map back and forth: night once it is this far down, day again
// once it is this far up.
const (
	d4SunDown = -1.5
	d4SunUp   = 0.5
)

// d4Sky is what is known about daylight: the look asked for, the last place
// the car was, and what was decided last time.
type d4Sky struct {
	mu       sync.Mutex
	lat, lon float64
	have     bool
	day      bool
	decided  bool
	look     string
	lookAt   time.Time
}

var d4sky = &d4Sky{}

// note is the car's position, from the frame that drew it. Memory only.
func (s *d4Sky) note(lat, lon float64, have bool) {
	if !have {
		return
	}
	s.mu.Lock()
	s.lat, s.lon, s.have = lat, lon, true
	s.mu.Unlock()
}

// asked is the look the driver chose, read from the app's own settings and
// remembered for a few seconds so a frame does not open a file.
func (s *d4Sky) asked(now time.Time) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.look == "" || now.Sub(s.lookAt) > 3*time.Second {
		v, _ := cfg.OwnGet("maps", "look")
		s.look, s.lookAt = d4NormalLook(v), now
	}
	return s.look
}

// choose sets the look and keeps it.
func (s *d4Sky) choose(look string, now time.Time) {
	look = d4NormalLook(look)
	s.mu.Lock()
	s.look, s.lookAt = look, now
	s.mu.Unlock()
	_ = cfg.OwnSet("maps", "look", look)
}

// isDay is whether the day map is the one to show now.
func (s *d4Sky) isDay(now time.Time) bool {
	switch s.asked(now) {
	case d4LookDay:
		return true
	case d4LookNight:
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.day = d4Daylight(s.day, s.decided, s.have, s.lat, s.lon, now)
	s.decided = true
	return s.day
}

// d4Daylight is the sum itself: was it day, was that ever decided, is there
// a place to work from, and when.
func d4Daylight(was, decided, have bool, lat, lon float64, now time.Time) bool {
	if !have {
		// No fix yet: the clock on the phone, roughly.
		h := now.Hour()
		return h >= 7 && h < 18
	}
	up := d4SunElevation(lat, lon, now)
	switch {
	case !decided:
		return up > (d4SunDown+d4SunUp)/2
	case was:
		return up > d4SunDown
	default:
		return up > d4SunUp
	}
}

// d4MapColours is one look of the map.
type d4MapColours struct {
	land, bldg, water, park color.NRGBA
	minor, mid, major       color.NRGBA
	ink, edge               color.NRGBA
}

func d4rgb(hex uint32) color.NRGBA {
	return color.NRGBA{R: uint8(hex >> 16), G: uint8(hex >> 8), B: uint8(hex), A: 255}
}

// d4DayMap is ink on paper.
func d4DayMap() d4MapColours {
	return d4MapColours{
		land: d4rgb(0xEFECE5), bldg: d4rgb(0xDDD8CE), water: d4rgb(0x9DC6EF), park: d4rgb(0xBFDFB1),
		minor: d4rgb(0xA4ABB5), mid: d4rgb(0x6A7380), major: d4rgb(0x2B323D),
		ink: d4rgb(0x14171C), edge: d4rgb(0x14171C),
	}
}

// d4NightMap is the reverse, on the phone's own backdrop when that is dark:
// black land on a phone themed black.
func d4NightMap(phoneBG color.NRGBA, phoneDark bool) d4MapColours {
	land := d4rgb(0x0E1116)
	if phoneDark {
		land = phoneBG
	}
	return d4MapColours{
		land: land, bldg: d4rkMix(land, d4rgb(0xFFFFFF), 0.10),
		water: d4rkMix(land, d4rgb(0x2F7FE0), 0.34), park: d4rkMix(land, d4rgb(0x2FA24A), 0.24),
		minor: d4rgb(0x59616E), mid: d4rgb(0x8E97A5), major: d4rgb(0xE4E8EF),
		ink: d4rgb(0xE8ECF0), edge: d4rgb(0xFFFFFF),
	}
}

// d4rkPaintMap gives the map its colours: one of the two looks, and the
// phone's accent for the route and the car. The caller holds d4rkMu.
func d4rkPaintMap(day bool, phoneBG, accent color.NRGBA, phoneDark bool) {
	m := d4NightMap(phoneBG, phoneDark)
	if day {
		m = d4DayMap()
	}
	colLand, colBldg, colWater, colPark = m.land, m.bldg, m.water, m.park
	colRoadMinor, colRoadMid, colRoadMajor = m.minor, m.mid, m.major
	colRoute, colLime = accent, accent
	colArrowEdge = m.edge
	colFG, d4rkInk = m.ink, m.ink
	d4mapDay = day
}

// d4mapDay is the look the map is wearing. Under d4rkMu.
var d4mapDay bool

// d4rkSkyTurned repaints the map when day has become night, or the driver
// has pressed the key, and says whether it did. Called from the same tick
// that watches the phone's palette.
func d4rkSkyTurned(now time.Time) bool {
	day := d4sky.isDay(now)
	d4rkMu.Lock()
	defer d4rkMu.Unlock()
	if day == d4mapDay {
		return false
	}
	d4rkPaintMap(day, d4look.bg, d4look.accent, d4look.dark)
	return true
}

// ---- the speed, and the key

// d4Units is [maps] units in the shell's settings file, the one the trip's
// distances already follow: imperial unless it says metric.
func d4Units(now time.Time) string {
	d4unit.mu.Lock()
	defer d4unit.mu.Unlock()
	if d4unit.v != "" && now.Sub(d4unit.at) < 5*time.Second {
		return d4unit.v
	}
	d4unit.v, d4unit.at = d4ReadUnits(d4ShellConfig()), now
	return d4unit.v
}

var d4unit struct {
	mu sync.Mutex
	v  string
	at time.Time
}

func d4ShellConfig() string {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "d4rkside", "config")
}

func d4ReadUnits(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return "imperial"
	}
	defer f.Close()
	section := ""
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		line := strings.TrimSpace(lines.Text())
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.TrimSpace(line[1 : len(line)-1])
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok && section == "maps" && strings.TrimSpace(k) == "units" {
			if strings.TrimSpace(v) == "metric" {
				return "metric"
			}
			return "imperial"
		}
	}
	return "imperial"
}

// d4Speed is the number on the card and the word under it.
func d4Speed(kmh int, units string) (string, string) {
	if kmh < 0 {
		kmh = 0
	}
	if units == "metric" {
		return strconv.Itoa(kmh), "km/h"
	}
	return strconv.Itoa(int(float64(kmh)*0.621371 + 0.5)), "mph"
}

// d4speedNow is the receiver's own speed, if it is giving one.
func d4speedNow(m *mapsPlugin) (int, bool) {
	m.d.mu.Lock()
	defer m.d.mu.Unlock()
	return m.d.fix.Kmh, m.d.fix.HasPos && m.d.fix.HasSpeed
}

// d4dash draws what a driver glances at: the speed, bottom left, and the
// key that chooses the map's look, bottom right.
func d4dash(m *mapsPlugin, u *d4UI, dst *image.RGBA, lk d4Look, px func(float64) int,
	lit func(string, color.NRGBA) color.NRGBA, state string, now time.Time) {
	b := dst.Bounds()
	shadow := color.NRGBA{A: 70}

	// The speed. Not over the trip's card, which is only up while parked.
	kmh, ok := d4speedNow(m)
	if ok && state != "preview" && state != "routing" && state != "error" {
		number, unit := d4Speed(kmh, d4Units(now))
		w, h := px(148), px(124)
		bottom := b.Max.Y - px(16)
		if state == "navigating" || state == "arrived" {
			bottom -= px(60) + px(12) // above End
		}
		card := image.Rect(b.Min.X+px(16), bottom-h, b.Min.X+px(16)+w, bottom)
		d4round(dst, card.Add(image.Pt(0, px(3))), px(26), shadow)
		d4round(dst, card, px(26), lk.surface)
		mid := (card.Min.X + card.Max.X) / 2
		d4text(dst, u.face(px(66), lk), number, mid, card.Min.Y+px(50), lk.ink, true)
		d4text(dst, u.face(px(22), lk), unit, mid, card.Max.Y-px(24), lk.dim, true)
	}

	// The look. Clear of the data's credit in the corner under it.
	rad := px(34)
	cx, cy := b.Max.X-px(18)-rad, b.Max.Y-px(40)-rad
	key := image.Rect(cx-rad, cy-rad, cx+rad, cy+rad)
	d4round(dst, key.Add(image.Pt(0, px(3))), rad, shadow)
	d4round(dst, key, rad, lit("look", lk.surface))
	d4lookGlyph(dst, d4sky.asked(now), float64(cx), float64(cy), float64(rad)*0.5, lk.ink, lit("look", lk.surface))
	u.hit(key, "look")
}

// d4lookGlyph is a sun, a moon, or a disc half of each for Auto.
func d4lookGlyph(dst *image.RGBA, look string, cx, cy, s float64, ink, ground color.NRGBA) {
	disc := func(x, y, r float64, c color.NRGBA) {
		d4round(dst, image.Rect(int(x-r+0.5), int(y-r+0.5), int(x+r+0.5), int(y+r+0.5)), int(r+0.5), c)
	}
	switch look {
	case d4LookDay:
		disc(cx, cy, s*0.52, ink)
		for i := 0; i < 8; i++ {
			sin, cos := math.Sincos(float64(i) * math.Pi / 4)
			d4line(dst, cx+sin*s*0.78, cy-cos*s*0.78, cx+sin*s*1.08, cy-cos*s*1.08, s*0.16, ink)
		}
	case d4LookNight:
		disc(cx, cy, s*0.86, ink)
		disc(cx+s*0.38, cy-s*0.26, s*0.74, ground)
	default:
		d4ring(dst, cx, cy, s*0.86, s*0.16, ink)
		// The left half filled: half day, half night.
		r := s * 0.86
		for dy := -r; dy <= r; dy++ {
			half := math.Sqrt(r*r - dy*dy)
			d4fill(dst, image.Rect(int(cx-half+0.5), int(cy+dy), int(cx+0.5), int(cy+dy)+1), ink)
		}
	}
}

// ---- the car and the route, at a size for the screen they are on

// d4Big is how much larger than the app's own 720-line sizes a mark is
// drawn: a car's screen is further away than a phone, and the arrow and the
// route are the two things on it that must be found without looking for
// them.
func d4Big(h int) float64 {
	k := float64(h) / 720 * 1.8
	if k < 1.4 {
		k = 1.4
	}
	return k
}

// d4rkRouteWide is the route's width, in place of their five pixels.
func d4rkRouteWide(h int) int {
	return int(5*d4Big(h) + 0.5)
}
