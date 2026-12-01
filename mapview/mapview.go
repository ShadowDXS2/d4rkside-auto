package main

// The map on the car screen, drawn by the CoMaps engine in a program of its
// own (apps/auto/mapcore). This app is the glass over it: it shows the
// engine's frames, passes the car's position and the driver's fingers on,
// and draws what a driver glances at on top: the speed, the keys, and whose
// data the map is.
//
// The car's position goes to the engine and stays in memory, here and there.
// It is never written or logged; the day or night sum uses the last fix.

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
)

const (
	lookAuto  = "auto"
	lookDay   = "day"
	lookNight = "night"

	// Dusk and dawn, with a gap between so a sun sitting on the horizon does
	// not flip the map back and forth (as tools/auto/maps/d4rkside_day.go).
	sunDown = -1.5
	sunUp   = 0.5

	// The daemon draws about thirty times a second while this app is on the
	// screen; this long without a draw and it is not.
	offScreenAfter = 1500 * time.Millisecond
	// A fix older than this is not where the car is.
	fixStale = 6 * time.Second
)

// hangUpAfter is how long off the screen before the line to the engine is
// dropped, which lets the engine stop (it leaves half a minute after).
const hangUpAfter = 20 * time.Second

func nextLook(v string) string {
	switch v {
	case lookAuto:
		return lookDay
	case lookDay:
		return lookNight
	default:
		return lookAuto
	}
}

// sunElevation is how far the sun is above the horizon, in degrees, at a
// place and a moment. NOAA's short form: good to a fraction of a degree.
func sunElevation(lat, lon float64, at time.Time) float64 {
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

// daylight decides day or night for the Auto look.
func daylight(was, decided, have bool, lat, lon float64, now time.Time) bool {
	if !have {
		// No fix yet: the clock on the phone, roughly.
		h := now.Hour()
		return h >= 7 && h < 18
	}
	up := sunElevation(lat, lon, now)
	switch {
	case !decided:
		return up > (sunDown+sunUp)/2
	case was:
		return up > sunDown
	default:
		return up > sunUp
	}
}

// readUnits is [maps] units in the shell's settings: imperial unless it says metric.
func readUnits(path string) string {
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

func shellConfig() string {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "d4rkside", "config")
}

func speedText(kmh int, units string) (string, string) {
	if kmh < 0 {
		kmh = 0
	}
	if units == "metric" {
		return strconv.Itoa(kmh), "km/h"
	}
	return strconv.Itoa(int(float64(kmh)*0.621371 + 0.5)), "mph"
}

type key struct {
	r  image.Rectangle
	id string
}

// finger is one of the fingers on the glass.
type finger struct{ id, x, y int32 }

// View is the app.
type View struct {
	mu   sync.Mutex
	kit  *Kit
	link *link

	// The last fix, in memory only.
	hasPos, hasSpeed bool
	lat, lon         float64
	kmh              int
	fixAt            time.Time

	look         string // what the key is set to
	day, decided bool

	units   string
	unitsAt time.Time

	// Search: what is typed, and which search the engine was last asked for.
	searching bool
	query     string
	typedAt   time.Time
	asked     string
	askedID   int
	// Why the last route failed, shown for a while under the Search key.
	errText  string
	errUntil time.Time
	lastTrip string

	keys     []key
	held     map[int32]string // a finger that went down on a key, and which
	lastDraw time.Time
	hangUp   time.Duration
	stop     chan struct{}
}

func newView(kit *Kit, l *link) *View {
	v := &View{kit: kit, link: l, look: lookAuto, held: map[int32]string{}, hangUp: hangUpAfter, stop: make(chan struct{})}
	go v.watch()
	return v
}

// watch tells the engine to rest when the daemon stops drawing this app.
func (v *View) watch() {
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-v.stop:
			return
		case now := <-tick.C:
			v.mu.Lock()
			off := time.Duration(0)
			if !v.lastDraw.IsZero() {
				off = now.Sub(v.lastDraw)
			}
			hangUp := v.hangUp
			v.mu.Unlock()
			switch {
			case off > hangUp:
				v.link.release()
			case off > offScreenAfter:
				v.link.setActive(false)
			}
		}
	}
}

func (v *View) Stop() {
	select {
	case <-v.stop:
	default:
		close(v.stop)
	}
	v.link.close()
}

// Rest is the daemon saying the app has left the screen.
func (v *View) Rest() { v.link.setActive(false) }

// Fix is the receiver's latest. A fix without a position changes nothing on
// the map; the speed card goes when it is stale.
func (v *View) Fix(hasPos bool, lat, lon, acc float64, hasSpeed bool, kmh int, hasCourse bool, course float64, now time.Time) {
	v.mu.Lock()
	v.hasSpeed, v.kmh = hasSpeed, kmh
	if hasPos {
		v.hasPos, v.lat, v.lon = true, lat, lon
	}
	v.fixAt = now
	v.mu.Unlock()
	if !hasPos {
		return
	}
	if !hasSpeed {
		kmh = -1
	}
	if !hasCourse {
		course = -1
	}
	v.link.setFix(lat, lon, acc, kmh, course)
}

// scaleFor is the engine's "visual scale" for a screen: 2 on the truck's 882
// lines, where its names and signs are a size to read from the driver's seat.
func scaleFor(h int) float64 {
	s := math.Round(float64(h)/441*4) / 4
	return math.Max(1, math.Min(3, s))
}

// Draw is one frame of the app, the size of dst.
func (v *View) Draw(dst *image.RGBA, now time.Time) {
	b := dst.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 320 || h < 240 {
		return
	}
	lk, _ := v.kit.Look(now)
	px := func(d float64) int { return int(d*float64(h)/720 + 0.5) }

	v.mu.Lock()
	v.lastDraw = now
	day := v.look == lookDay
	if v.look == lookAuto {
		v.day = daylight(v.day, v.decided, v.hasPos, v.lat, v.lon, now)
		v.decided = true
		day = v.day
	}
	if v.units == "" || now.Sub(v.unitsAt) > 5*time.Second {
		v.units, v.unitsAt = readUnits(shellConfig()), now
	}
	units, look := v.units, v.look
	kmh, haveSpeed := v.kmh, v.hasSpeed && now.Sub(v.fixAt) < fixStale
	held := map[string]bool{}
	for _, id := range v.held {
		held[id] = true
	}
	// A search goes to the engine a moment after the typing stops.
	ask, askID := "", 0
	if v.searching && v.query != v.asked && (v.query == "" || now.Sub(v.typedAt) > 350*time.Millisecond) {
		v.asked = v.query
		v.askedID++
		ask, askID = v.query, v.askedID
	}
	searching, query, askedID := v.searching, v.query, v.askedID
	v.mu.Unlock()
	if askID != 0 && ask != "" {
		v.link.search(askID, ask)
	}

	v.link.setSize(w, h, scaleFor(h))
	if day {
		v.link.setLook("day")
	} else {
		v.link.setLook("night")
	}
	v.link.setActive(true)
	up, downFor, mode := v.link.state(now)

	var keys []key
	if !v.link.paint(dst) {
		// No frame yet: the phone's own backdrop and a line saying why.
		fill(dst, b, lk.Background)
		line := "Starting the map"
		switch {
		case v.link.dir == "":
			line = "The map has nowhere to run"
		case !up && downFor > 8*time.Second:
			line = "The map engine did not start"
		}
		textFace(v.kit, px(30)).draw(dst, line, b.Min.X+w/2, b.Min.Y+h/2, lk.DimInk, true)
	} else if searching {
		list, id, whole := v.link.found()
		if id != askedID || query == "" {
			list, whole = nil, false // an answer to a question no longer asked
		}
		keys = v.drawSearch(dst, lk, px, held, query, list, !whole, kmh, haveSpeed, units)
	} else {
		t, g, haveGuide, limit := v.link.route()
		v.mu.Lock()
		if t.state == "error" && v.lastTrip != "error" {
			v.errText, v.errUntil = t.why, now.Add(8*time.Second)
		}
		v.lastTrip = t.state
		errText := ""
		if now.Before(v.errUntil) {
			errText = v.errText
		}
		v.mu.Unlock()
		keys = v.overlay(dst, lk, px, mode, look, held, haveSpeed, kmh, units, t, g, haveGuide, limit, errText, now)
	}
	v.mu.Lock()
	v.keys = keys
	v.mu.Unlock()
}

// overlay draws what sits on the map and returns the keys it drew.
func (v *View) overlay(dst *image.RGBA, lk *Look, px func(float64) int, mode int, look string, held map[string]bool,
	haveSpeed bool, kmh int, units string, t trip, g guide, haveGuide bool, limit float64, errText string, now time.Time) []key {
	b := dst.Bounds()
	shadow := color.NRGBA{A: 70}
	// The route first: it says how much of the bottom left it takes.
	keys, lift, hideSpeed := v.drawTrip(dst, lk, px, held, t, g, haveGuide, errText, units, now)
	lit := func(id string, c color.NRGBA) color.NRGBA {
		if held[id] {
			return lk.SurfaceHigh
		}
		return c
	}

	// Whose data this is, in the corner, as its licence asks.
	credit := "© OpenStreetMap contributors · CoMaps"
	if v.kit.Face(px(15)) == nil {
		credit = "(c) OpenStreetMap contributors, CoMaps" // the stand-in font has no ©
	}
	ct := textFace(v.kit, px(15))
	cw := ct.width(credit) + px(16)
	plate := image.Rect(b.Max.X-cw-px(8), b.Max.Y-px(30), b.Max.X-px(8), b.Max.Y-px(6))
	fillRound(dst, plate, px(8), withAlpha(lk.Surface, 80))
	ct.draw(dst, credit, plate.Min.X+px(8), (plate.Min.Y+plate.Max.Y)/2, lk.DimInk, false)

	// The speed, bottom left, with the road's limit beside it. Red when over.
	if haveSpeed && !hideSpeed {
		number, unit := speedText(kmh, units)
		sign := limitText(limit, units)
		cardW, cardH := px(148), px(124)
		bottom := b.Max.Y - px(16) - lift
		card := image.Rect(b.Min.X+px(16), bottom-cardH, b.Min.X+px(16)+cardW, bottom)
		fillRound(dst, card.Add(image.Pt(0, px(3))), px(26), shadow)
		fillRound(dst, card, px(26), lk.Surface)
		mid := (card.Min.X + card.Max.X) / 2
		ink := lk.Ink
		if shown, _ := strconv.Atoi(number); sign != "" {
			if over, _ := strconv.Atoi(sign); shown > over+4 {
				ink = overLimit
			}
		}
		textFace(v.kit, px(66)).draw(dst, number, mid, card.Min.Y+px(50), ink, true)
		textFace(v.kit, px(22)).draw(dst, unit, mid, card.Max.Y-px(24), lk.DimInk, true)
		if sign != "" {
			v.limitSign(dst, px, image.Rect(card.Max.X+px(12), card.Min.Y+px(8), card.Max.X+px(12)+px(92), card.Max.Y-px(8)), sign, units)
		}
	}

	// The keys, up the right edge: the look, then further and nearer.
	rad := px(34)
	cx := b.Max.X - px(18) - rad
	cy := b.Max.Y - px(40) - rad
	round := func(id string, cy int) (int, int) {
		r := image.Rect(cx-rad, cy-rad, cx+rad, cy+rad)
		fillRound(dst, r.Add(image.Pt(0, px(3))), rad, shadow)
		fillRound(dst, r, rad, lit(id, lk.Surface))
		keys = append(keys, key{r, id})
		return cx, cy
	}
	x, y := round("look", cy)
	lookGlyph(dst, look, float64(x), float64(y), float64(rad)*0.5, lk.Ink, lit("look", lk.Surface))
	bar := float64(rad) * 0.42
	thick := math.Max(3, float64(rad)*0.16)
	x, y = round("out", cy-2*rad-px(14))
	line(dst, float64(x)-bar, float64(y), float64(x)+bar, float64(y), thick, lk.Ink)
	x, y = round("in", cy-4*rad-px(28))
	line(dst, float64(x)-bar, float64(y), float64(x)+bar, float64(y), thick, lk.Ink)
	line(dst, float64(x), float64(y)-bar, float64(x), float64(y)+bar, thick, lk.Ink)

	// Back behind the car, offered once the map has been moved off it.
	if mode == modeNotFollow && t.state != "routing" && t.state != "preview" {
		label := "Re-center"
		t := textFace(v.kit, px(26))
		pw, ph := t.width(label)+px(56), px(60)
		r := image.Rect(b.Min.X+(b.Dx()-pw)/2, b.Max.Y-px(20)-ph-lift, b.Min.X+(b.Dx()+pw)/2, b.Max.Y-px(20)-lift)
		fillRound(dst, r.Add(image.Pt(0, px(3))), ph/2, shadow)
		ground := lk.Accent
		if held["center"] {
			ground = lk.AccentSoft
		}
		fillRound(dst, r, ph/2, ground)
		t.draw(dst, label, (r.Min.X+r.Max.X)/2, (r.Min.Y+r.Max.Y)/2, lk.OnAccent, true)
		keys = append(keys, key{r, "center"})
	}
	return keys
}

// lookGlyph is a sun, a moon, or a disc half of each for Auto.
func lookGlyph(dst *image.RGBA, look string, cx, cy, s float64, ink, ground color.NRGBA) {
	switch look {
	case lookDay:
		fillCircle(dst, cx, cy, s*0.52, ink)
		for i := 0; i < 8; i++ {
			sin, cos := math.Sincos(float64(i) * math.Pi / 4)
			line(dst, cx+sin*s*0.78, cy-cos*s*0.78, cx+sin*s*1.08, cy-cos*s*1.08, s*0.16, ink)
		}
	case lookNight:
		fillCircle(dst, cx, cy, s*0.86, ink)
		fillCircle(dst, cx+s*0.38, cy-s*0.26, s*0.74, ground)
	default:
		ring(dst, cx, cy, s*0.86, s*0.16, ink)
		// The left half filled: half day, half night.
		r := s * 0.86
		for dy := -r; dy <= r; dy++ {
			half := math.Sqrt(r*r - dy*dy)
			fill(dst, image.Rect(int(cx-half+0.5), int(cy+dy), int(cx+0.5), int(cy+dy)+1), ink)
		}
	}
}

func (v *View) keyAt(x, y int32) string {
	p := image.Pt(int(x), int(y))
	for _, k := range v.keys {
		if p.In(k.r) {
			return k.id
		}
	}
	return ""
}

// Touches is every finger on the glass (cg_shell.h): action 0 up, 1 down,
// 2 move; index is the finger that came down or lifted. A finger that goes
// down on one of our keys is ours until it lifts; the rest are the map's.
func (v *View) Touches(all []finger, action, index int) {
	if len(all) == 0 || index < 0 || index >= len(all) {
		return
	}
	v.mu.Lock()
	about := all[index]
	fire, mine := "", false
	switch action {
	case 1:
		if id := v.keyAt(about.x, about.y); id != "" {
			v.held[about.id] = id
			mine = true
		}
	case 0:
		if id, ok := v.held[about.id]; ok {
			delete(v.held, about.id)
			mine = true
			if v.keyAt(about.x, about.y) == id {
				fire = id
			}
		}
	}
	// The map's fingers: those not on a key. The engine takes two.
	var rest []finger
	at := -1
	for i, f := range all {
		if _, ok := v.held[f.id]; ok {
			continue
		}
		if i == index && !mine {
			at = len(rest)
		}
		if len(rest) < 2 {
			rest = append(rest, f)
		}
	}
	say := ""
	switch {
	case fire == "look":
		v.look = nextLook(v.look)
		v.decided = false
	case fire == "in":
		say = "zoom in"
	case fire == "out":
		say = "zoom out"
	case fire == "center":
		say = "follow"
	case fire == "open":
		v.searching, v.query, v.asked = true, "", ""
	case fire == "back":
		v.searching = false
	case fire == "clear":
		v.query, v.typedAt = "", time.Time{}
	case fire == "go":
		v.typedAt = time.Time{} // ask now
	case strings.HasPrefix(fire, "cat:"):
		v.query, v.typedAt = strings.ToLower(fire[4:]), time.Time{}
	case strings.HasPrefix(fire, "key:"):
		if k := fire[4:]; k == "<" {
			if r := []rune(v.query); len(r) > 0 {
				v.query = string(r[:len(r)-1])
			}
		} else if len(v.query) < 80 {
			v.query += k
		}
		v.typedAt = time.Now()
	case strings.HasPrefix(fire, "res:"):
		// By place and by name: the engine may have a fuller list by now.
		list, _, _ := v.link.found()
		if i, err := strconv.Atoi(fire[4:]); err == nil && i < len(list) {
			say = "route " + fire[4:] + "\t" + list[i].name
			v.searching = false
		}
	case fire == "start":
		say = "go"
	case fire == "cancel", fire == "end":
		say = "end"
		v.errUntil = time.Time{}
	}
	modal := v.searching || fire == "back" || strings.HasPrefix(fire, "res:")
	v.mu.Unlock()

	if say != "" {
		v.link.say(say)
	}
	// Under the search screen the map is not to be moved by a stray finger.
	if mine || modal || len(rest) == 0 {
		return
	}
	if action == 2 {
		at = 0
	}
	if at < 0 || at > 1 {
		return // a third finger came or went: the two the engine has are unchanged
	}
	line := "t " + strconv.Itoa(action) + " " + strconv.Itoa(at) + " " + strconv.Itoa(len(rest))
	for _, f := range rest {
		line += " " + strconv.Itoa(int(f.id)) + " " + strconv.Itoa(int(f.x)) + " " + strconv.Itoa(int(f.y))
	}
	v.link.say(line)
}

// Touch is the one-finger call of a shell that does not pass every finger on.
func (v *View) Touch(x, y, action int) {
	v.Touches([]finger{{0, int32(x), int32(y)}}, action, 0)
}

// appIcon is the app's tile: the car's arrow on a map-coloured ground.
func appIcon(n int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, n, n))
	lk := builtin()
	fillRound(img, img.Rect, n/5, lk.Surface)
	s := float64(n)
	line(img, s*0.12, s*0.70, s*0.88, s*0.34, s*0.07, lk.Outline)
	line(img, s*0.30, s*0.12, s*0.52, s*0.88, s*0.07, lk.Outline)
	triangle(img, s*0.50, s*0.24, s*0.32, s*0.72, s*0.50, s*0.60, lk.Accent)
	triangle(img, s*0.50, s*0.24, s*0.68, s*0.72, s*0.50, s*0.60, lk.AccentSoft)
	return img
}
