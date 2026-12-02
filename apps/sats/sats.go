package main

import (
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
)

// sky is gps.Sky as the daemon sends it. There is no position in it.
type sky struct {
	Mode     int     `json:"mode"`
	Quality  string  `json:"quality"`
	Used     int     `json:"used"`
	Visible  int     `json:"visible"`
	PDOP     float64 `json:"pdop"`
	HDOP     float64 `json:"hdop"`
	VDOP     float64 `json:"vdop"`
	HasAlt   bool    `json:"has_alt"`
	AltM     float64 `json:"alt_m"`
	HasGeoid bool    `json:"has_geoid"`
	GeoidM   float64 `json:"geoid_m"`
	UTC      string  `json:"utc"`
	Sats     []bird  `json:"sats"`
}

type bird struct {
	PRN    int    `json:"prn"`
	Name   string `json:"name"`
	System string `json:"system"`
	Flag   string `json:"flag"`
	El     int    `json:"el"`
	Az     int    `json:"az"`
	SNR    int    `json:"snr"`
	Used   bool   `json:"used"`
}

// skyStale: the daemon tells the sky every second; this long without one and
// what is on the screen is no longer what is overhead.
const skyStale = 6 * time.Second

// eventHold is how long the last lock or drop stays on the screen.
const eventHold = 12 * time.Second

type hit struct {
	r   image.Rectangle
	prn int
}

// Sats is the app: what the receiver last said, and what was touched.
type Sats struct {
	mu  sync.Mutex
	kit *Kit

	sky     sky
	haveSky bool
	skyAt   time.Time

	hasPos, hasSpeed, hasCourse bool
	accM, course                float64
	kmh                         int
	fixAt                       time.Time

	event   string
	eventOK bool
	eventAt time.Time

	picked  int // the satellite touched, 0 for none
	hits    []hit
	downPRN int
}

func newSats(k *Kit) *Sats { return &Sats{kit: k} }

// Sky takes the daemon's JSON. "{}" is the receiver having gone.
func (s *Sats) Sky(doc string, now time.Time) {
	var v sky
	if err := json.Unmarshal([]byte(doc), &v); err != nil {
		return
	}
	sort.SliceStable(v.Sats, func(i, j int) bool {
		a, b := systemOrder(v.Sats[i].System), systemOrder(v.Sats[j].System)
		if a != b {
			return a < b
		}
		return v.Sats[i].PRN < v.Sats[j].PRN
	})
	s.mu.Lock()
	s.sky, s.haveSky, s.skyAt = v, strings.TrimSpace(doc) != "{}", now
	s.mu.Unlock()
}

// Fix keeps how good the fix is and how the car moves. Not where it is.
func (s *Sats) Fix(hasPos bool, accM float64, hasSpeed bool, kmh int, hasCourse bool, course float64, now time.Time) {
	s.mu.Lock()
	s.hasPos, s.accM, s.hasSpeed, s.kmh, s.hasCourse, s.course, s.fixAt = hasPos, accM, hasSpeed, kmh, hasCourse, course, now
	s.mu.Unlock()
}

// Event is one satellite coming into the fix or leaving it.
func (s *Sats) Event(gain bool, name, network string, now time.Time) {
	if i := strings.IndexAny(network, "|-/·"); i >= 0 {
		network = network[:i]
	}
	network = strings.TrimSpace(network)
	text := "Lost " + name
	if gain {
		text = "Locked " + name
	}
	if network != "" {
		text += " (" + network + ")"
	}
	s.mu.Lock()
	s.event, s.eventOK, s.eventAt = text, gain, now
	s.mu.Unlock()
}

// Touch picks the satellite under the finger, on the sky or among the bars;
// the same one again, or anywhere else, lets it go.
func (s *Sats) Touch(x, y, action int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	at := 0
	for i := len(s.hits) - 1; i >= 0; i-- {
		if image.Pt(x, y).In(s.hits[i].r) {
			at = s.hits[i].prn
			break
		}
	}
	switch action {
	case 1:
		s.downPRN = at
	case 0:
		if at == s.downPRN {
			if at == s.picked {
				at = 0
			}
			s.picked = at
		}
		s.downPRN = 0
	}
}

var systems = []struct {
	name string
	c    color.NRGBA
}{
	{"GPS", color.NRGBA{R: 0x4c, G: 0x9a, B: 0xff, A: 255}},
	{"GLONASS", color.NRGBA{R: 0xff, G: 0x6b, B: 0x6b, A: 255}},
	{"Galileo", color.NRGBA{R: 0xff, G: 0xc2, B: 0x47, A: 255}},
	{"BeiDou", color.NRGBA{R: 0x3d, G: 0xdc, B: 0x84, A: 255}},
	{"QZSS", color.NRGBA{R: 0xc5, G: 0x8c, B: 0xff, A: 255}},
	{"SBAS", color.NRGBA{R: 0x9a, G: 0xa3, B: 0xb2, A: 255}},
}

var otherSystem = color.NRGBA{R: 0x70, G: 0xdc, B: 0xe6, A: 255}

func systemOrder(name string) int {
	for i, s := range systems {
		if s.name == name {
			return i
		}
	}
	return len(systems)
}

func systemColour(name string) color.NRGBA {
	if i := systemOrder(name); i < len(systems) {
		return systems[i].c
	}
	return otherSystem
}

var compass = [...]string{"N", "NE", "E", "SE", "S", "SW", "W", "NW"}

func cardinal(deg float64) string {
	deg = math.Mod(math.Mod(deg, 360)+360, 360)
	return compass[int(math.Floor(deg/45+0.5))%8]
}

// thousands is 12345 as 12,345.
func thousands(n int) string {
	s := fmt.Sprint(n)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	if neg {
		return "-" + s
	}
	return s
}

// dopWord is how good a dilution of precision is, in a word.
func dopWord(v float64) string {
	switch {
	case v <= 0:
		return ""
	case v < 1:
		return "ideal"
	case v < 2:
		return "excellent"
	case v < 5:
		return "good"
	case v < 10:
		return "fair"
	default:
		return "poor"
	}
}

// Draw paints the whole app.
func (s *Sats) Draw(dst *image.RGBA, now time.Time) {
	if dst == nil || dst.Rect.Empty() {
		return
	}
	lk, _ := s.kit.Look(now)
	b := dst.Bounds()
	w, h := b.Dx(), b.Dy()
	k := float64(h) / 720
	u := func(v float64) int { return int(v*k + 0.5) }
	fill(dst, b, lk.Background)

	s.mu.Lock()
	v := s.sky
	live := s.haveSky && now.Sub(s.skyAt) < skyStale
	fresh := now.Sub(s.fixAt) < skyStale
	hasPos, hasSpeed, hasCourse := s.hasPos && fresh, s.hasSpeed && fresh, s.hasCourse && fresh
	accM, course, kmh := s.accM, s.course, s.kmh
	event, eventOK := s.event, s.eventOK
	if now.Sub(s.eventAt) > eventHold {
		event = ""
	}
	picked := s.picked
	s.hits = s.hits[:0]
	s.mu.Unlock()
	if !live {
		v = sky{}
	}
	var chosen *bird
	for i := range v.Sats {
		if v.Sats[i].PRN == picked && picked != 0 {
			chosen = &v.Sats[i]
		}
	}

	pad := u(20)
	rad := lk.Radius * h / 720
	card := func(r image.Rectangle) { fillRound(dst, r, rad, lk.Surface) }
	barsH := u(236)
	top := image.Rect(b.Min.X+pad, b.Min.Y+pad, b.Max.X-pad, b.Max.Y-pad-barsH-pad)
	plot := image.Rect(top.Min.X, top.Min.Y, top.Min.X+top.Dy(), top.Max.Y)
	info := image.Rect(plot.Max.X+pad, top.Min.Y, top.Max.X, top.Max.Y)
	bars := image.Rect(b.Min.X+pad, top.Max.Y+pad, b.Max.X-pad, b.Max.Y-pad)
	_ = w

	// ---- the sky: north up, the horizon at the rim, overhead in the middle
	card(plot)
	cx, cy := float64(plot.Min.X+plot.Max.X)/2, float64(plot.Min.Y+plot.Max.Y)/2
	rim := float64(plot.Dy())/2 - float64(u(34))
	grid := lk.Outline
	for _, el := range []float64{0, 30, 60} {
		ring(dst, cx, cy, rim*(90-el)/90, float64(u(2)), withAlpha(grid, 70))
	}
	line(dst, cx-rim, cy, cx+rim, cy, float64(u(1.5)), withAlpha(grid, 45))
	line(dst, cx, cy-rim, cx, cy+rim, float64(u(1.5)), withAlpha(grid, 45))
	ends := textFace(s.kit, u(24))
	for i, name := range [...]string{"N", "E", "S", "W"} {
		sin, cos := math.Sincos(float64(i) * math.Pi / 2)
		c := lk.DimInk
		if i == 0 {
			c = lk.Accent
		}
		ends.draw(dst, name, int(cx+sin*(rim+float64(u(18)))+0.5), int(cy-cos*(rim+float64(u(18)))+0.5), c, true)
	}
	// Which way the car is going, on the rim.
	if hasCourse && hasSpeed && kmh > 0 {
		sin, cos := math.Sincos(course * math.Pi / 180)
		tx, ty := cx+sin*rim, cy-cos*rim
		bx, by := cx+sin*(rim-float64(u(22))), cy-cos*(rim-float64(u(22)))
		half := float64(u(9))
		triangle(dst, tx, ty, bx-cos*half, by-sin*half, bx+cos*half, by+sin*half, lk.Ink)
	}
	names := textFace(s.kit, u(20))
	for i := range v.Sats {
		sat := &v.Sats[i]
		// Heard, but not yet placed in the sky: only among the bars.
		if sat.El == 0 && sat.Az == 0 {
			continue
		}
		el := math.Max(0, math.Min(90, float64(sat.El)))
		r := rim * (90 - el) / 90
		sin, cos := math.Sincos(float64(sat.Az) * math.Pi / 180)
		x, y := cx+sin*r, cy-cos*r
		c := systemColour(sat.System)
		size := float64(u(7)) + float64(u(8))*math.Min(1, float64(sat.SNR)/45)
		switch {
		case sat.Used:
			fillCircle(dst, x, y, size, c)
		case sat.SNR > 0:
			ring(dst, x, y, size, float64(u(3)), c)
		default:
			ring(dst, x, y, size, float64(u(2)), withAlpha(c, 45))
		}
		if chosen == sat {
			ring(dst, x, y, size+float64(u(6)), float64(u(3)), lk.Ink)
		}
		ink := lk.Ink
		if !sat.Used {
			ink = lk.DimInk
		}
		names.draw(dst, sat.Name, int(x+0.5), int(y+size+float64(u(11))+0.5), ink, true)
		reach := int(size) + u(14)
		s.hits = append(s.hits, hit{image.Rect(int(x)-reach, int(y)-reach, int(x)+reach, int(y)+reach), sat.PRN})
	}
	if !live {
		msg := textFace(s.kit, u(26))
		msg.draw(dst, "No satellites yet", int(cx), int(cy)-u(18), lk.Ink, true)
		textFace(s.kit, u(20)).draw(dst, "Location on, and a view of the sky", int(cx), int(cy)+u(18), lk.DimInk, true)
	}

	// ---- the fix
	card(info)
	x0 := info.Min.X + u(26)
	room := info.Dx() - u(52)
	state, stateInk := "Searching", lk.DimInk
	switch {
	case !live:
		state = "No receiver"
	case v.Mode >= 3:
		state, stateInk = "3D fix", lk.Ink
	case v.Mode == 2:
		state, stateInk = "2D fix", lk.Ink
	}
	head := textFace(s.kit, u(46))
	head.draw(dst, state, x0, info.Min.Y+u(48), stateInk, false)
	if live {
		dot := systemColour("BeiDou")
		if v.Mode < 2 {
			dot = lk.DimInk
		}
		fillCircle(dst, float64(x0+head.width(state)+u(22)), float64(info.Min.Y+u(50)), float64(u(9)), dot)
	}
	sub := textFace(s.kit, u(25))
	count := ""
	if live {
		count = fmt.Sprintf("%d of %d satellites in use", v.Used, v.Visible)
		if v.Quality != "" && v.Quality != "GPS" {
			count += "  ·  " + v.Quality
		}
	}
	sub.draw(dst, sub.fit(count, room), x0, info.Min.Y+u(96), lk.DimInk, false)

	type stat struct{ label, value, note string }
	dash := "—"
	stats := []stat{{"Accuracy", dash, ""}, {"Altitude", dash, ""}, {"Speed", dash, ""}, {"Heading", dash, ""}, {"Precision", dash, ""}, {"Satellite time", dash, ""}}
	if hasPos && accM > 0 {
		stats[0].value = fmt.Sprintf("±%d ft", int(accM*3.28084+0.5))
		stats[0].note = fmt.Sprintf("%.0f m", accM)
	}
	if live && v.HasAlt {
		stats[1].value = thousands(int(math.Round(v.AltM*3.28084))) + " ft"
		stats[1].note = thousands(int(math.Round(v.AltM))) + " m"
	}
	if hasSpeed {
		stats[2].value = fmt.Sprintf("%d mph", int(float64(kmh)*0.621371+0.5))
		stats[2].note = fmt.Sprintf("%d km/h", kmh)
	}
	if hasCourse && hasSpeed && kmh > 0 {
		stats[3].value = fmt.Sprintf("%s %d°", cardinal(course), int(course+0.5)%360)
	}
	if live && v.HDOP > 0 {
		stats[4].value = fmt.Sprintf("%.1f", v.HDOP)
		stats[4].note = "HDOP, " + dopWord(v.HDOP)
		if v.PDOP > 0 && v.VDOP > 0 {
			stats[4].note = fmt.Sprintf("%s  ·  P %.1f  V %.1f", dopWord(v.HDOP), v.PDOP, v.VDOP)
		}
	}
	if live && v.UTC != "" {
		if t, err := time.Parse(time.RFC3339, v.UTC); err == nil {
			stats[5].value = t.Format("15:04:05")
			stats[5].note = "UTC  ·  " + t.Format("Jan 2, 2006")
		}
	}
	label := textFace(s.kit, u(21))
	value := textFace(s.kit, u(40))
	note := textFace(s.kit, u(19))
	cols := 3
	colW := room / cols
	rowH := u(108)
	gridY := info.Min.Y + u(132)
	for i, st := range stats {
		x := x0 + (i%cols)*colW
		y := gridY + (i/cols)*rowH
		label.draw(dst, st.label, x, y+u(12), lk.DimInk, false)
		ink := lk.Ink
		if st.value == dash {
			ink = lk.DimInk
		}
		value.draw(dst, value.fit(st.value, colW-u(12)), x, y+u(52), ink, false)
		note.draw(dst, note.fit(st.note, colW-u(12)), x, y+u(88), lk.DimInk, false)
	}
	// Each system: how many of its satellites are in the fix, of those heard.
	chipY := info.Max.Y - u(30)
	chip := textFace(s.kit, u(21))
	x := x0
	for _, sys := range append(systems, struct {
		name string
		c    color.NRGBA
	}{"", otherSystem}) {
		used, seen := 0, 0
		for _, sat := range v.Sats {
			if (sys.name != "" && sat.System == sys.name) || (sys.name == "" && systemOrder(sat.System) == len(systems)) {
				seen++
				if sat.Used {
					used++
				}
			}
		}
		if seen == 0 {
			continue
		}
		name := sys.name
		if name == "" {
			name = "Other"
		}
		text := fmt.Sprintf("%s %d/%d", name, used, seen)
		if x+u(22)+chip.width(text) > info.Max.X-u(20) {
			break
		}
		fillCircle(dst, float64(x+u(8)), float64(chipY), float64(u(8)), sys.c)
		chip.draw(dst, text, x+u(22), chipY, lk.Ink, false)
		x += u(22) + chip.width(text) + u(24)
	}
	if event != "" {
		ink := lk.DimInk
		if eventOK {
			ink = lk.Ink
		}
		// Beside the state, at the card's right edge.
		ev := textFace(s.kit, u(22))
		text := ev.fit(event, room-head.width(state)-u(70))
		ev.draw(dst, text, info.Max.X-u(26)-ev.width(text), info.Min.Y+u(50), ink, false)
	}

	// ---- signal: a bar a satellite, by system
	card(bars)
	title := textFace(s.kit, u(21))
	headline := "Signal strength, dB-Hz"
	headInk := lk.DimInk
	if chosen != nil {
		use := "not in the fix"
		if chosen.Used {
			use = "in the fix"
		}
		headline = fmt.Sprintf("%s  ·  %s  ·  %d dB-Hz  ·  %s", chosen.Name, chosen.System, chosen.SNR, use)
		if chosen.El != 0 || chosen.Az != 0 {
			headline += fmt.Sprintf("  ·  %d° up, %s %d°", chosen.El, cardinal(float64(chosen.Az)), chosen.Az)
		}
		headInk = lk.Ink
	}
	title.draw(dst, title.fit(headline, bars.Dx()-u(52)), bars.Min.X+u(26), bars.Min.Y+u(28), headInk, false)
	if n := len(v.Sats); n > 0 {
		inner := image.Rect(bars.Min.X+u(22), bars.Min.Y+u(52), bars.Max.X-u(22), bars.Max.Y-u(14))
		slot := float64(inner.Dx()) / float64(n)
		if slot > float64(u(64)) {
			slot = float64(u(64))
		}
		// Names big enough to read: when the bars are too close for that,
		// every other name drops to a second row.
		tag := textFace(s.kit, u(22))
		num := textFace(s.kit, u(18))
		rowsOfNames := 1
		if slot < float64(u(56)) {
			rowsOfNames = 2
		}
		rowOfNames := u(26)
		nameH := rowOfNames*rowsOfNames + u(4)
		numH := u(22)
		full := inner.Dy() - nameH - numH
		barW := int(slot * 0.62)
		if barW < u(6) {
			barW = u(6)
		}
		for i := range v.Sats {
			sat := &v.Sats[i]
			mid := inner.Min.X + int(slot*(float64(i)+0.5))
			c := systemColour(sat.System)
			hgt := int(float64(full) * math.Min(1, float64(sat.SNR)/50))
			base := inner.Max.Y - nameH
			slotR := image.Rect(mid-int(slot/2), inner.Min.Y, mid+int(slot/2), inner.Max.Y)
			if chosen == sat {
				fillRound(dst, slotR, u(8), lk.SurfaceHigh)
			}
			// What a full signal would be, faintly, so a weak one reads as weak.
			fillRound(dst, image.Rect(mid-barW/2, base-full, mid+barW/2, base), u(5), withAlpha(lk.Track, 55))
			if hgt > 0 {
				bar := c
				if !sat.Used {
					bar = withAlpha(c, 40)
				}
				fillRound(dst, image.Rect(mid-barW/2, base-hgt, mid+barW/2, base), u(5), bar)
			}
			if sat.SNR > 0 && slot >= float64(u(28)) {
				num.draw(dst, fmt.Sprint(sat.SNR), mid, base-hgt-numH/2, lk.DimInk, true)
			}
			ink := lk.Ink
			if !sat.Used {
				ink = lk.DimInk
			}
			nameY := base + u(4) + rowOfNames/2 + (i%rowsOfNames)*rowOfNames
			tag.draw(dst, sat.Name, mid, nameY, ink, true)
			s.hits = append(s.hits, hit{slotR, sat.PRN})
		}
	}
}

// appIcon is the app's own picture for a shell with none for it: a
// satellite's orbit around a point.
func appIcon(n int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, n, n))
	lk := builtin()
	fillRound(img, img.Rect, n/5, lk.Surface)
	c := float64(n) / 2
	ring(img, c, c, float64(n)*0.30, float64(n)*0.045, lk.Outline)
	fillCircle(img, c, c, float64(n)*0.09, lk.Ink)
	fillCircle(img, c+float64(n)*0.21, c-float64(n)*0.21, float64(n)*0.08, lk.Accent)
	return img
}
