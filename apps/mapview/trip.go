package main

// Search, the route and the guidance, as drawn over the map. The engine does
// the finding and the routing (apps/auto/mapcore); this is its face, laid
// out the way the map it stands beside lays its own out
// (tools/auto/maps/d4rkside_ui.go), so the two feel like one car.

import (
	"image"
	"image/color"
	"math"
	"strconv"
	"time"
)

// parkedKmh: typing is for a car that is not moving.
const parkedKmh = 8

var (
	keyRows    = []string{"1234567890", "qwertyuiop", "asdfghjkl", "zxcvbnm<"}
	categories = []string{"Gas", "Charging", "Food", "Coffee", "Parking", "Groceries", "Hospital", "Pharmacy", "Hotel", "Rest area"}
	// Over the limit: the one colour here that is not the theme's.
	overLimit = color.NRGBA{0xE5, 0x39, 0x35, 0xFF}
)

// dot goes between two facts on one line. The stand-in font a phone with no
// theme kit falls back to has no middle dot.
func (v *View) dot() string {
	if v.kit.Face(20) == nil {
		return "  -  "
	}
	return "  ·  "
}

func mix(a, b color.NRGBA, t float64) color.NRGBA {
	f := func(x, y uint8) uint8 { return uint8(float64(x)*(1-t) + float64(y)*t + 0.5) }
	return color.NRGBA{f(a.R, b.R), f(a.G, b.G), f(a.B, b.B), 0xFF}
}

// distanceText is a length for a driver: feet or metres close by, then miles
// or kilometres.
func distanceText(metres int, units string) string {
	if metres < 0 {
		metres = 0
	}
	if units == "metric" {
		switch {
		case metres < 1000:
			return strconv.Itoa((metres+25)/50*50) + " m"
		case metres < 10000:
			return strconv.FormatFloat(float64(metres)/1000, 'f', 1, 64) + " km"
		}
		return strconv.Itoa((metres+500)/1000) + " km"
	}
	feet := float64(metres) * 3.28084
	miles := float64(metres) / 1609.344
	switch {
	case miles < 0.1:
		return strconv.Itoa(int(feet+25)/50*50) + " ft"
	case miles < 10:
		return strconv.FormatFloat(miles, 'f', 1, 64) + " mi"
	}
	return strconv.Itoa(int(miles+0.5)) + " mi"
}

func durationText(seconds int) string {
	m := (seconds + 30) / 60
	if m < 1 {
		m = 1
	}
	if m < 60 {
		return strconv.Itoa(m) + " min"
	}
	return strconv.Itoa(m/60) + " h " + strconv.Itoa(m%60) + " min"
}

// limitText is the number on the sign: the road's limit in the driver's
// units, as signs give it (to the five). Empty when there is none to show.
func limitText(kmh float64, units string) string {
	if kmh <= 0 {
		return ""
	}
	if units != "metric" {
		kmh *= 0.621371
	}
	return strconv.Itoa(int(kmh/5+0.5) * 5)
}

func magnifier(dst *image.RGBA, cx, cy, s float64, c color.NRGBA) {
	ring(dst, cx-s*0.12, cy-s*0.12, s*0.32, s*0.1, c)
	line(dst, cx+s*0.12, cy+s*0.12, cx+s*0.4, cy+s*0.4, s*0.12, c)
}

func cross(dst *image.RGBA, cx, cy, s float64, c color.NRGBA) {
	line(dst, cx-s/2, cy-s/2, cx+s/2, cy+s/2, s*0.16, c)
	line(dst, cx-s/2, cy+s/2, cx+s/2, cy-s/2, s*0.16, c)
}

func backArrow(dst *image.RGBA, cx, cy, s float64, c color.NRGBA) {
	line(dst, cx-s/2, cy, cx+s/2, cy, s*0.14, c)
	line(dst, cx-s/2, cy, cx-s*0.1, cy-s*0.4, s*0.14, c)
	line(dst, cx-s/2, cy, cx-s*0.1, cy+s*0.4, s*0.14, c)
}

// arrowHead is a filled head at (x, y) pointing along angle a (0 up,
// clockwise), size s.
func arrowHead(dst *image.RGBA, x, y, a, s float64, c color.NRGBA) {
	sin, cos := math.Sincos(a)
	tx, ty := x+sin*s, y-cos*s
	lx, ly := x-cos*s*0.62, y-sin*s*0.62
	rx, ry := x+cos*s*0.62, y+sin*s*0.62
	triangle(dst, tx, ty, lx, ly, rx, ry, c)
}

// turnGlyph draws what to do next, in a square of side s centred on (cx, cy).
// turn is CoMaps' CarDirection (routing/turns.hpp).
func turnGlyph(dst *image.RGBA, k *Kit, turn, exit int, cx, cy, s float64, ink, ground color.NRGBA) {
	w := s * 0.13
	bend := func(deg float64) {
		// Up the stem, then off at an angle.
		a := deg * math.Pi / 180
		by := cy + s*0.08
		line(dst, cx, cy+s*0.42, cx, by, w, ink)
		sin, cos := math.Sincos(a)
		ex, ey := cx+sin*s*0.30, by-cos*s*0.30
		line(dst, cx, by, ex, ey, w, ink)
		arrowHead(dst, ex, ey, a, s*0.24, ink)
	}
	uturn := func(side float64) {
		r := s * 0.16
		line(dst, cx+side*r, cy+s*0.42, cx+side*r, cy-s*0.10, w, ink)
		for i := 0; i < 12; i++ {
			a0, a1 := float64(i)*math.Pi/12, float64(i+1)*math.Pi/12
			line(dst, cx+side*r*math.Cos(a0), cy-s*0.10-r*math.Sin(a0), cx+side*r*math.Cos(a1), cy-s*0.10-r*math.Sin(a1), w, ink)
		}
		line(dst, cx-side*r, cy-s*0.10, cx-side*r, cy+s*0.10, w, ink)
		arrowHead(dst, cx-side*r, cy+s*0.10, math.Pi, s*0.24, ink)
	}
	switch turn {
	case 2:
		bend(90)
	case 3:
		bend(135)
	case 4, 16:
		bend(45)
	case 5:
		bend(-90)
	case 6:
		bend(-135)
	case 7, 15:
		bend(-45)
	case 8:
		uturn(1)
	case 9:
		uturn(-1)
	case 10, 11, 12:
		// A roundabout, with which way out it is.
		ring(dst, cx, cy, s*0.26, w, ink)
		line(dst, cx, cy+s*0.44, cx, cy+s*0.30, w, ink)
		arrowHead(dst, cx+s*0.30, cy-s*0.20, 55*math.Pi/180, s*0.20, ink)
		if exit > 0 {
			textFace(k, int(s*0.30)).draw(dst, strconv.Itoa(exit), int(cx), int(cy), ink, true)
		}
	case 14:
		// There.
		fillCircle(dst, cx, cy-s*0.06, s*0.26, ink)
		fillCircle(dst, cx, cy-s*0.06, s*0.11, ground)
		triangle(dst, cx-s*0.20, cy+s*0.10, cx+s*0.20, cy+s*0.10, cx, cy+s*0.44, ink)
	default:
		line(dst, cx, cy+s*0.42, cx, cy-s*0.20, w, ink)
		arrowHead(dst, cx, cy-s*0.20, 0, s*0.26, ink)
	}
}

func turnWords(turn, exit int) string {
	switch turn {
	case 2, 3:
		return "Turn right"
	case 4:
		return "Keep right"
	case 5, 6:
		return "Turn left"
	case 7:
		return "Keep left"
	case 8, 9:
		return "Make a U-turn"
	case 10, 11, 12:
		if exit > 0 {
			return "Roundabout, exit " + strconv.Itoa(exit)
		}
		return "Roundabout"
	case 14:
		return "Arriving"
	case 15:
		return "Exit left"
	case 16:
		return "Exit right"
	}
	return "Continue"
}

// drawSearch is the search screen: the field and what was found down the
// left, the keyboard beside it. It returns the keys it drew.
func (v *View) drawSearch(dst *image.RGBA, lk *Look, px func(float64) int, held map[string]bool,
	query string, list []result, waiting bool, kmh int, moving bool, units string) []key {
	b := dst.Bounds()
	var keys []key
	hit := func(r image.Rectangle, id string) { keys = append(keys, key{r, id}) }
	lit := func(id string, c color.NRGBA) color.NRGBA {
		if held[id] {
			return mix(c, lk.Accent, 0.25)
		}
		return c
	}
	sheetW := min(px(560), b.Dx()*52/100)
	sheet := image.Rect(b.Min.X, b.Min.Y, b.Min.X+sheetW, b.Max.Y)
	fill(dst, sheet, lk.Surface)
	fill(dst, image.Rect(sheet.Max.X, sheet.Min.Y, sheet.Max.X+1, sheet.Max.Y), mix(lk.Outline, lk.Surface, 0.5))

	// The field.
	top := b.Min.Y + px(16)
	back := image.Rect(sheet.Min.X+px(12), top, sheet.Min.X+px(12)+px(64), top+px(64))
	fillRound(dst, back, px(32), lit("back", lk.Surface))
	backArrow(dst, float64((back.Min.X+back.Max.X)/2), float64((back.Min.Y+back.Max.Y)/2), float64(px(26)), lk.Ink)
	hit(back, "back")
	field := image.Rect(back.Max.X+px(8), top, sheet.Max.X-px(16), top+px(64))
	fillRound(dst, field, px(32), lk.SurfaceHigh)
	ff := textFace(v.kit, px(24))
	mid := (field.Min.Y + field.Max.Y) / 2
	if query == "" {
		ff.draw(dst, "Search places or addresses", field.Min.X+px(22), mid, lk.DimInk, false)
	} else {
		shown := ff.fit(query, field.Dx()-px(90))
		ff.draw(dst, shown, field.Min.X+px(22), mid, lk.Ink, false)
		cx := field.Min.X + px(22) + ff.width(shown) + px(3)
		fill(dst, image.Rect(cx, field.Min.Y+px(18), cx+px(2), field.Max.Y-px(18)), lk.Accent)
		clear := image.Rect(field.Max.X-px(60), field.Min.Y, field.Max.X, field.Max.Y)
		cross(dst, float64((clear.Min.X+clear.Max.X)/2), float64(mid), float64(px(16)), lk.DimInk)
		hit(clear, "clear")
	}

	y := field.Max.Y + px(16)
	if query == "" {
		// Categories, two columns.
		cf := textFace(v.kit, px(22))
		cw := (sheetW - px(16)*3) / 2
		ch := px(66)
		for i, c := range categories {
			col, row := i%2, i/2
			r := image.Rect(sheet.Min.X+px(16)+col*(cw+px(16)), y+row*(ch+px(12)), sheet.Min.X+px(16)+col*(cw+px(16))+cw, y+row*(ch+px(12))+ch)
			if r.Max.Y > b.Max.Y-px(8) {
				break
			}
			id := "cat:" + c
			fillRound(dst, r, lk.Radius*ch/64, lit(id, lk.SurfaceHigh))
			magnifier(dst, float64(r.Min.X+px(32)), float64((r.Min.Y+r.Max.Y)/2), float64(px(22)), lk.Accent)
			cf.draw(dst, c, r.Min.X+px(58), (r.Min.Y+r.Max.Y)/2, lk.Ink, false)
			hit(r, id)
		}
	} else {
		nf := textFace(v.kit, px(24))
		df := textFace(v.kit, px(19))
		rowH := px(84)
		if len(list) == 0 {
			msg := "No matches"
			if waiting {
				msg = "Searching…"
			}
			df.draw(dst, msg, sheet.Min.X+px(28), y+px(36), lk.DimInk, false)
		}
		for i, r := range list {
			row := image.Rect(sheet.Min.X+px(8), y+i*rowH, sheet.Max.X-px(8), y+(i+1)*rowH)
			if row.Max.Y > b.Max.Y-px(4) {
				break
			}
			id := "res:" + strconv.Itoa(i)
			if held[id] {
				fillRound(dst, row, lk.Radius*rowH/64, lk.AccentSoft)
			}
			room := row.Dx() - px(40)
			nf.draw(dst, nf.fit(r.name, room), row.Min.X+px(20), row.Min.Y+px(30), lk.Ink, false)
			detail := r.address
			if r.metres >= 0 {
				if detail != "" {
					detail += v.dot()
				}
				detail += distanceText(r.metres, units)
			}
			df.draw(dst, df.fit(detail, room), row.Min.X+px(20), row.Min.Y+px(60), lk.DimInk, false)
			if i < len(list)-1 {
				fill(dst, image.Rect(row.Min.X+px(20), row.Max.Y-1, row.Max.X-px(20), row.Max.Y), mix(lk.Outline, lk.Surface, 0.6))
			}
			hit(row, id)
		}
	}

	// The keyboard, beside the sheet, or why there is none.
	area := image.Rect(sheet.Max.X+px(16), b.Min.Y+px(16), b.Max.X-px(16), b.Max.Y-px(16))
	if moving && kmh > parkedKmh {
		note := image.Rect(area.Min.X, area.Max.Y-px(120), area.Max.X, area.Max.Y)
		fillRound(dst, note, lk.Radius, lk.Surface)
		f := textFace(v.kit, px(22))
		f.draw(dst, f.fit("Typing is off while the car is moving", note.Dx()-px(40)), note.Min.X+px(24), note.Min.Y+px(44), lk.Ink, false)
		g := textFace(v.kit, px(19))
		g.draw(dst, g.fit("Pick a category, or search when stopped", note.Dx()-px(40)), note.Min.X+px(24), note.Min.Y+px(82), lk.DimInk, false)
		return keys
	}
	keyH, gap := px(70), px(8)
	rows := len(keyRows) + 1
	kb := image.Rect(area.Min.X, area.Max.Y-rows*keyH-(rows-1)*gap-px(24), area.Max.X, area.Max.Y)
	fillRound(dst, kb, lk.Radius, mix(lk.Surface, lk.Background, 0.3))
	inner := kb.Inset(px(12))
	kf := textFace(v.kit, px(26))
	kw := (inner.Dx() - 9*gap) / 10
	kr := lk.Radius*keyH/64/2 + px(4)
	for ri, row := range keyRows {
		ks := []rune(row)
		ky := inner.Min.Y + ri*(keyH+gap)
		x := inner.Min.X + (inner.Dx()-(len(ks)*kw+(len(ks)-1)*gap))/2
		for _, k := range ks {
			r := image.Rect(x, ky, x+kw, ky+keyH)
			id := "key:" + string(k)
			c := lk.SurfaceHigh
			if k == '<' {
				c = lk.Track
			}
			fillRound(dst, r, kr, lit(id, c))
			if k == '<' {
				backArrow(dst, float64((r.Min.X+r.Max.X)/2), float64((r.Min.Y+r.Max.Y)/2), float64(px(24)), lk.Ink)
			} else {
				kf.draw(dst, string(k), (r.Min.X+r.Max.X)/2, (r.Min.Y+r.Max.Y)/2, lk.Ink, true)
			}
			hit(r, id)
			x += kw + gap
		}
	}
	ky := inner.Min.Y + len(keyRows)*(keyH+gap)
	space := image.Rect(inner.Min.X+kw+gap, ky, inner.Max.X-2*(kw+gap), ky+keyH)
	fillRound(dst, space, kr, lit("key: ", lk.SurfaceHigh))
	textFace(v.kit, px(20)).draw(dst, "space", (space.Min.X+space.Max.X)/2, (space.Min.Y+space.Max.Y)/2, lk.DimInk, true)
	hit(space, "key: ")
	gobtn := image.Rect(space.Max.X+gap, ky, inner.Max.X, ky+keyH)
	fillRound(dst, gobtn, kr, lit("go", lk.Accent))
	magnifier(dst, float64((gobtn.Min.X+gobtn.Max.X)/2), float64((gobtn.Min.Y+gobtn.Max.Y)/2), float64(px(30)), lk.OnAccent)
	hit(gobtn, "go")
	return keys
}

// drawTrip is the route over the map: the Search key when there is none, the
// card that offers one, and the next turn and how far is left while it is
// followed. It returns its keys and how far up from the bottom left it
// reaches, so the speed can sit above it.
func (v *View) drawTrip(dst *image.RGBA, lk *Look, px func(float64) int, held map[string]bool,
	t trip, g guide, haveGuide bool, errText string, units string, now time.Time) (keys []key, lift int, hideSpeed bool) {
	b := dst.Bounds()
	shadow := color.NRGBA{A: 70}
	hit := func(r image.Rectangle, id string) { keys = append(keys, key{r, id}) }
	lit := func(id string, c color.NRGBA) color.NRGBA {
		if held[id] {
			return mix(c, lk.Accent, 0.25)
		}
		return c
	}
	pillKey := func(r image.Rectangle, id, label string, ground, ink color.NRGBA) {
		fillRound(dst, r, r.Dy()/2, lit(id, ground))
		textFace(v.kit, px(23)).draw(dst, label, (r.Min.X+r.Max.X)/2, (r.Min.Y+r.Max.Y)/2, ink, true)
		hit(r, id)
	}

	switch t.state {
	case "routing", "preview":
		cw := min(px(470), b.Dx()-px(32))
		ch := px(214)
		card := image.Rect(b.Min.X+px(16), b.Max.Y-px(16)-ch, b.Min.X+px(16)+cw, b.Max.Y-px(16))
		fillRound(dst, card.Add(image.Pt(0, px(3))), lk.Radius, shadow)
		fillRound(dst, card, lk.Radius, lk.Surface)
		title := textFace(v.kit, px(28))
		x, room := card.Min.X+px(24), cw-px(48)
		title.draw(dst, title.fit(t.name, room), x, card.Min.Y+px(44), lk.Ink, false)
		if t.state == "routing" {
			textFace(v.kit, px(21)).draw(dst, "Finding a route…", x, card.Min.Y+px(86), lk.DimInk, false)
		} else {
			textFace(v.kit, px(26)).draw(dst, durationText(t.seconds)+v.dot()+distanceText(t.metres, units), x, card.Min.Y+px(84), lk.Accent, false)
			arrive := "arrive " + now.Add(time.Duration(t.seconds)*time.Second).Format("3:04 PM")
			textFace(v.kit, px(20)).draw(dst, arrive, x, card.Min.Y+px(114), lk.DimInk, false)
		}
		by := card.Max.Y - px(20) - px(52)
		if t.state == "preview" {
			pillKey(image.Rect(x, by, x+px(190), by+px(52)), "start", "Start", lk.Accent, lk.OnAccent)
		}
		pillKey(image.Rect(card.Max.X-px(24)-px(150), by, card.Max.X-px(24), by+px(52)), "cancel", "Cancel", lk.SurfaceHigh, lk.Ink)
		return keys, 0, true

	case "navigating", "arrived":
		// The next turn, top left: big enough to take in at a glance.
		cw, ch := min(px(430), b.Dx()-px(32)), px(150)
		card := image.Rect(b.Min.X+px(16), b.Min.Y+px(16), b.Min.X+px(16)+cw, b.Min.Y+px(16)+ch)
		fillRound(dst, card.Add(image.Pt(0, px(3))), lk.Radius, shadow)
		fillRound(dst, card, lk.Radius, lk.Surface)
		gs := float64(px(104))
		gx, gy := float64(card.Min.X+px(20))+gs/2, float64(card.Min.Y+card.Max.Y)/2
		tx, room := card.Min.X+px(20)+int(gs)+px(18), cw-px(20)-int(gs)-px(18)-px(20)
		big, small := textFace(v.kit, px(46)), textFace(v.kit, px(22))
		switch {
		case t.state == "arrived":
			turnGlyph(dst, v.kit, 14, 0, gx, gy, gs, lk.Accent, lk.Surface)
			big.draw(dst, "Arrived", tx, card.Min.Y+px(58), lk.Ink, false)
			small.draw(dst, small.fit(t.name, room), tx, card.Min.Y+px(106), lk.DimInk, false)
		case haveGuide:
			turnGlyph(dst, v.kit, g.turn, g.exit, gx, gy, gs, lk.Accent, lk.Surface)
			big.draw(dst, distanceText(g.toTurn, units), tx, card.Min.Y+px(58), lk.Ink, false)
			where := g.street
			if where == "" {
				where = turnWords(g.turn, g.exit)
			}
			small.draw(dst, small.fit(where, room), tx, card.Min.Y+px(106), lk.DimInk, false)
		default:
			small.draw(dst, "Starting the route…", card.Min.X+px(24), (card.Min.Y+card.Max.Y)/2, lk.DimInk, false)
		}

		// End, bottom left, and beside it what is left of the trip.
		end := image.Rect(b.Min.X+px(16), b.Max.Y-px(16)-px(60), b.Min.X+px(16)+px(140), b.Max.Y-px(16))
		fillRound(dst, end.Add(image.Pt(0, px(3))), px(30), shadow)
		fillRound(dst, end, px(30), lit("end", lk.Surface))
		cross(dst, float64(end.Min.X+px(34)), float64((end.Min.Y+end.Max.Y)/2), float64(px(18)), lk.Ink)
		textFace(v.kit, px(23)).draw(dst, "End", end.Min.X+px(58), (end.Min.Y+end.Max.Y)/2, lk.Ink, false)
		hit(end, "end")
		if t.state == "navigating" && haveGuide {
			f := textFace(v.kit, px(22))
			left := durationText(g.seconds) + v.dot() + distanceText(g.metres, units) + v.dot() +
				now.Add(time.Duration(g.seconds)*time.Second).Format("3:04 PM")
			strip := image.Rect(end.Max.X+px(12), end.Min.Y, end.Max.X+px(12)+f.width(left)+px(44), end.Max.Y)
			fillRound(dst, strip.Add(image.Pt(0, px(3))), px(30), shadow)
			fillRound(dst, strip, px(30), lk.Surface)
			f.draw(dst, left, strip.Min.X+px(22), (strip.Min.Y+strip.Max.Y)/2, lk.Ink, false)
		}
		return keys, px(60) + px(12), false
	}

	// No route: the Search key, and under it why the last one failed.
	pill := image.Rect(b.Min.X+px(16), b.Min.Y+px(16), b.Min.X+px(16)+px(210), b.Min.Y+px(16)+px(64))
	fillRound(dst, pill.Add(image.Pt(0, px(3))), px(32), shadow)
	fillRound(dst, pill, px(32), lit("open", lk.Surface))
	magnifier(dst, float64(pill.Min.X+px(38)), float64((pill.Min.Y+pill.Max.Y)/2), float64(px(30)), lk.Accent)
	textFace(v.kit, px(24)).draw(dst, "Search", pill.Min.X+px(66), (pill.Min.Y+pill.Max.Y)/2, lk.Ink, false)
	hit(pill, "open")
	if errText != "" {
		f := textFace(v.kit, px(19))
		tr := image.Rect(pill.Min.X, pill.Max.Y+px(10), pill.Min.X+f.width(errText)+px(32), pill.Max.Y+px(54))
		fillRound(dst, tr, px(22), lk.SurfaceHigh)
		f.draw(dst, errText, tr.Min.X+px(16), (tr.Min.Y+tr.Max.Y)/2, lk.Ink, false)
	}
	return keys, 0, false
}

// limitSign is the road's limit beside the speed: the black-on-white plate
// of a US sign, or the red ring of everywhere else.
func (v *View) limitSign(dst *image.RGBA, px func(float64) int, at image.Rectangle, text, units string) {
	white, black := color.NRGBA{0xFF, 0xFF, 0xFF, 0xFF}, color.NRGBA{0x10, 0x10, 0x10, 0xFF}
	if units == "metric" {
		cx, cy := float64(at.Min.X+at.Max.X)/2, float64(at.Min.Y+at.Max.Y)/2
		r := float64(min(at.Dx(), at.Dy())) / 2
		fillCircle(dst, cx, cy, r, overLimit)
		fillCircle(dst, cx, cy, r*0.76, white)
		textFace(v.kit, int(r*0.8)).draw(dst, text, int(cx), int(cy), black, true)
		return
	}
	fillRound(dst, at, px(12), black)
	fillRound(dst, at.Inset(px(4)), px(9), white)
	mid := (at.Min.X + at.Max.X) / 2
	textFace(v.kit, px(13)).draw(dst, "SPEED", mid, at.Min.Y+px(22), black, true)
	textFace(v.kit, px(13)).draw(dst, "LIMIT", mid, at.Min.Y+px(38), black, true)
	textFace(v.kit, px(44)).draw(dst, text, mid, at.Min.Y+px(78), black, true)
}
