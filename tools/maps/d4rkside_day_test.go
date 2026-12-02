package main

import (
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mrcyjanek/cargadgetd_app_maps/nav"
)

func TestTheSunIsWhereAnAlmanacPutsIt(t *testing.T) {
	at := func(y int, mo time.Month, d, h, mi int) time.Time { return time.Date(y, mo, d, h, mi, 0, 0, time.UTC) }
	for _, c := range []struct {
		name     string
		lat, lon float64
		when     time.Time
		want     float64
	}{
		// Solar noon at the June solstice, 40 north: 90 - 40 + 23.44.
		{"midsummer noon", 40, -75, at(2026, 6, 21, 17, 2), 73.4},
		// Solar noon at the December solstice, same place: 90 - 40 - 23.44.
		{"midwinter noon", 40, -75, at(2026, 12, 21, 16, 58), 26.6},
		// The equator at an equinox noon: overhead.
		{"equinox overhead", 0, 0, at(2026, 3, 20, 12, 7), 90},
		// Local midnight in midwinter: as far under as it gets there.
		{"midwinter midnight", 40, -75, at(2026, 12, 21, 4, 58), -73.4},
	} {
		got := d4SunElevation(c.lat, c.lon, c.when)
		if math.Abs(got-c.want) > 1.5 {
			t.Errorf("%s: %.1f degrees, want about %.1f", c.name, got, c.want)
		}
	}
	// Mid-afternoon on the first of December in the eastern United States,
	// which is when the black map could not be read: the sun is up.
	if up := d4SunElevation(40, -77, at(2026, 12, 1, 20, 10)); up < 5 || up > 25 {
		t.Fatalf("15:10 on 1 December: %.1f degrees", up)
	}
}

func TestDayAndNightDoNotFlickerAtTheHorizon(t *testing.T) {
	const lat, lon = 40.0, -77.0
	day := time.Date(2026, 12, 1, 18, 0, 0, 0, time.UTC)  // 13:00 local
	night := time.Date(2026, 12, 2, 2, 0, 0, 0, time.UTC) // 21:00 local
	if !d4Daylight(false, false, true, lat, lon, day) {
		t.Fatal("one in the afternoon was called night")
	}
	if d4Daylight(true, false, true, lat, lon, night) {
		t.Fatal("nine at night was called day")
	}
	// Walk through a sunset a minute at a time: one change, and no way back.
	at := time.Date(2026, 12, 1, 20, 30, 0, 0, time.UTC)
	was, changes := true, 0
	for i := 0; i < 180; i++ {
		now := d4Daylight(was, true, true, lat, lon, at.Add(time.Duration(i)*time.Minute))
		if now != was {
			changes++
		}
		was = now
	}
	if changes != 1 || was {
		t.Fatalf("through a sunset the map changed %d times and ended day=%v", changes, was)
	}
	// With the sun between the two marks, it stays whatever it was.
	var dusk time.Time
	for i := 0; i < 180; i++ {
		when := at.Add(time.Duration(i) * time.Minute)
		if up := d4SunElevation(lat, lon, when); up < d4SunUp-0.1 && up > d4SunDown+0.1 {
			dusk = when
			break
		}
	}
	if dusk.IsZero() {
		t.Fatal("no minute of that sunset had the sun between the marks")
	}
	if !d4Daylight(true, true, true, lat, lon, dusk) || d4Daylight(false, true, true, lat, lon, dusk) {
		t.Fatal("a sun on the horizon changed the map's mind")
	}
}

func TestWithNoFixTheClockDecides(t *testing.T) {
	noon := time.Date(2026, 12, 1, 12, 0, 0, 0, time.Local)
	late := time.Date(2026, 12, 1, 23, 0, 0, 0, time.Local)
	if !d4Daylight(false, false, false, 0, 0, noon) || d4Daylight(true, true, false, 0, 0, late) {
		t.Fatal("without a fix, noon should be day and eleven at night should be night")
	}
}

func TestTheKeyGoesRoundTheThreeLooks(t *testing.T) {
	seen := []string{}
	look := d4LookAuto
	for i := 0; i < 3; i++ {
		look = d4NextLook(look)
		seen = append(seen, look)
	}
	if seen[0] != d4LookDay || seen[1] != d4LookNight || seen[2] != d4LookAuto {
		t.Fatalf("auto went to %v", seen)
	}
	if d4NormalLook("") != d4LookAuto || d4NormalLook(" Day ") != d4LookDay || d4NormalLook("phone") != d4LookAuto {
		t.Fatal("a look that is not one of the three should be auto")
	}
}

// d4lum is how bright a colour is, the way a contrast ratio counts it.
func d4lum(c color.NRGBA) float64 {
	lin := func(v uint8) float64 {
		x := float64(v) / 255
		if x <= 0.03928 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
}

func d4contrast(a, b color.NRGBA) float64 {
	hi, lo := d4lum(a), d4lum(b)
	if hi < lo {
		hi, lo = lo, hi
	}
	return (hi + 0.05) / (lo + 0.05)
}

func TestBothMapsCanBeReadAndNoRoadIsTheAccent(t *testing.T) {
	// The phone this was driven on: black, with red for accent and for text.
	black := color.NRGBA{A: 255}
	red := color.NRGBA{R: 255, A: 255}
	keep := [...]color.NRGBA{colLand, colBldg, colWater, colPark, colRoadMinor, colRoadMid, colRoadMajor, colRoute, colLime, colArrowEdge, colFG}
	wasInk, wasDay := d4rkInk, d4mapDay
	defer func() {
		colLand, colBldg, colWater, colPark, colRoadMinor, colRoadMid, colRoadMajor = keep[0], keep[1], keep[2], keep[3], keep[4], keep[5], keep[6]
		colRoute, colLime, colArrowEdge, colFG = keep[7], keep[8], keep[9], keep[10]
		d4rkInk, d4mapDay = wasInk, wasDay
	}()
	for _, day := range []bool{true, false} {
		d4rkMu.Lock()
		d4rkPaintMap(day, black, red, true)
		d4rkMu.Unlock()
		name := map[bool]string{true: "day", false: "night"}[day]
		// Each bigger road stands further off the land than the one below it,
		// and the biggest by a wide margin: that is what is read at a glance.
		minor, mid, major := d4contrast(colRoadMinor, colLand), d4contrast(colRoadMid, colLand), d4contrast(colRoadMajor, colLand)
		if !(minor < mid && mid < major) {
			t.Errorf("%s: roads are not in order of weight: %.1f %.1f %.1f", name, minor, mid, major)
		}
		if minor < 1.8 || major < 9 {
			t.Errorf("%s: a side street at %.1f and a main road at %.1f against the land", name, minor, major)
		}
		for _, road := range []color.NRGBA{colRoadMinor, colRoadMid, colRoadMajor} {
			if road == red {
				t.Errorf("%s: a road is the accent", name)
			}
			// Grey, whatever the phone's text colour is.
			if d := int(road.R) - int(road.B); d > 24 || d < -40 {
				t.Errorf("%s: a road has a colour of its own: %v", name, road)
			}
		}
		if colRoute != red || colLime != red {
			t.Errorf("%s: the route and the car are not the accent", name)
		}
		if d4contrast(colLime, colArrowEdge) < 3 {
			t.Errorf("%s: the arrow's edge does not part it from anything", name)
		}
	}
	d4rkMu.Lock()
	d4rkPaintMap(true, black, red, true)
	paper := colLand
	d4rkPaintMap(false, black, red, true)
	dark := colLand
	d4rkPaintMap(false, color.NRGBA{R: 246, G: 247, B: 250, A: 255}, red, false)
	lightPhone := colLand
	d4rkMu.Unlock()
	if d4lum(paper) < 0.7 {
		t.Fatalf("the day map's land is not pale: %v", paper)
	}
	if dark != black {
		t.Fatalf("at night a black phone's map is not black: %v", dark)
	}
	if d4lum(lightPhone) > 0.05 {
		t.Fatalf("at night a light phone's map is still light: %v", lightPhone)
	}
}

func TestTheSpeedIsInTheUnitsTheTripIsIn(t *testing.T) {
	if n, u := d4Speed(100, "imperial"); n != "62" || u != "mph" {
		t.Fatalf("100 km/h is %s %s", n, u)
	}
	if n, u := d4Speed(100, "metric"); n != "100" || u != "km/h" {
		t.Fatalf("100 km/h is %s %s", n, u)
	}
	if n, _ := d4Speed(-3, "imperial"); n != "0" {
		t.Fatalf("a speed below nothing is %s", n)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config")
	if got := d4ReadUnits(path); got != "imperial" {
		t.Fatalf("no settings file: %s", got)
	}
	os.WriteFile(path, []byte("[theme]\nunits = metric\n\n[maps]\nunits = metric\n"), 0o644)
	if got := d4ReadUnits(path); got != "metric" {
		t.Fatalf("[maps] units = metric read as %s", got)
	}
	os.WriteFile(path, []byte("[theme]\nunits = metric\n\n[maps]\nother = 1\n"), 0o644)
	if got := d4ReadUnits(path); got != "imperial" {
		t.Fatalf("units under another heading was taken for the map's: %s", got)
	}
}

func TestTheDashIsDrawnAndTheKeyAnswers(t *testing.T) {
	m := d4Map(t)
	m.d.mu.Lock()
	m.d.fix.HasPos, m.d.fix.HasSpeed, m.d.fix.Kmh = true, true, 72
	m.d.mu.Unlock()
	u := &d4UI{faces: d4ui.faces}
	dst := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	lk := d4Theme()
	px := func(v float64) int { return int(v + 0.5) }
	lit := func(_ string, c color.NRGBA) color.NRGBA { return c }
	d4dash(m, u, dst, lk, px, lit, "idle", time.Now())
	// The speed card, bottom left.
	if d4Ink(dst, image.Rect(16, 720-16-124, 16+148, 720-16), color.RGBA{}) == 0 {
		t.Fatal("no speed card")
	}
	var key image.Rectangle
	for _, h := range u.hits {
		if h.id == "look" {
			key = h.r
		}
	}
	if key.Empty() || key.Max.X > 1280 || key.Max.Y > 720-24 {
		t.Fatalf("the look key is at %v: off the screen, or over the credit", key)
	}
	// With no speed there is no card, and the key is still there.
	m.d.mu.Lock()
	m.d.fix.HasSpeed = false
	m.d.mu.Unlock()
	bare := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	u.hits = nil
	d4dash(m, u, bare, lk, px, lit, "idle", time.Now())
	if d4Ink(bare, image.Rect(16, 720-16-124, 16+148, 720-16), color.RGBA{}) != 0 {
		t.Fatal("a speed card with no speed to show")
	}
	if len(u.hits) != 1 {
		t.Fatalf("hits %v", u.hits)
	}
}

func TestMarksAreSizedForACarsScreen(t *testing.T) {
	if w := d4rkRouteWide(720); w < 7 {
		t.Fatalf("the route on a 720-line screen is %d pixels", w)
	}
	if small, big := d4rkRouteWide(480), d4rkRouteWide(1080); small < 7 || big <= d4rkRouteWide(720) {
		t.Fatalf("the route is %d on a small screen and %d on a big one", small, big)
	}
}

// D4_FRAME=dir writes the two maps as the driver would see them, over a
// made-up few streets: a look to be judged by looking.
func TestTheTwoMapsAsPictures(t *testing.T) {
	out := os.Getenv("D4_FRAME")
	if out == "" {
		t.Skip("set D4_FRAME to a directory to write the pictures")
	}
	keep := [...]color.NRGBA{colLand, colBldg, colWater, colPark, colRoadMinor, colRoadMid, colRoadMajor, colRoute, colLime, colArrowEdge, colFG}
	wasInk, wasDay := d4rkInk, d4mapDay
	defer func() {
		colLand, colBldg, colWater, colPark, colRoadMinor, colRoadMid, colRoadMajor = keep[0], keep[1], keep[2], keep[3], keep[4], keep[5], keep[6]
		colRoute, colLime, colArrowEdge, colFG = keep[7], keep[8], keep[9], keep[10]
		d4rkInk, d4mapDay = wasInk, wasDay
	}()
	const z, tx, ty = 14, 4690, 6200
	const w, h = 1640, 882
	lat, lon := latLonAtTile(z, float64(tx)+0.5, float64(ty)+0.5)
	black, red := color.NRGBA{A: 255}, color.NRGBA{R: 255, A: 255}
	for _, day := range []bool{true, false} {
		d4rkMu.Lock()
		d4rkPaintMap(day, black, red, true)
		d4look.bg, d4look.surface, d4look.high = black, color.NRGBA{R: 14, G: 14, B: 16, A: 255}, color.NRGBA{R: 28, G: 28, B: 32, A: 255}
		d4look.ink, d4look.dim, d4look.accent = red, color.NRGBA{R: 150, G: 40, B: 40, A: 255}, red
		d4rkMu.Unlock()
		// First: it puts up an atlas that will draw zoom 14, which is where
		// these streets are.
		m := d4Map(t)
		if font := os.Getenv("D4_FONT"); font != "" {
			d4rkMu.Lock()
			d4look.font = font
			d4rkMu.Unlock()
		}
		var g mapGeom
		g.addPoly(kindWater, [][]pt2{{{0.05, 0.62}, {0.30, 0.58}, {0.34, 0.80}, {0.08, 0.86}, {0.05, 0.62}}})
		g.addPoly(kindPark, [][]pt2{{{0.60, 0.20}, {0.86, 0.22}, {0.84, 0.42}, {0.62, 0.40}, {0.60, 0.20}}})
		for i := 0; i < 5; i++ {
			x := float32(0.42 + 0.03*float64(i))
			g.addPoly(kindBuilding, [][]pt2{{{x, 0.52}, {x + 0.018, 0.52}, {x + 0.018, 0.545}, {x, 0.545}, {x, 0.52}}})
		}
		for i := 0; i < 9; i++ {
			v := float32(0.1 + 0.1*float64(i))
			g.addLine(kindRoad, rankMinor, []pt2{{v, 0.02}, {v, 0.98}})
			g.addLine(kindRoad, rankMinor, []pt2{{0.02, v}, {0.98, v}})
		}
		g.addLine(kindRoad, rankMid, []pt2{{0.02, 0.35}, {0.98, 0.45}})
		g.addLine(kindRoad, rankMid, []pt2{{0.65, 0.02}, {0.55, 0.98}})
		g.addLine(kindRoad, rankMajor, []pt2{{0.02, 0.75}, {0.5, 0.5}, {0.98, 0.12}})
		cam := mapCam{lat: lat, lon: lon, zoom: 16.2, has: true, hasCar: true, carLat: lat, carLon: lon, heading: 20, targetHead: 20, pitch: 1, tilt: tiltAlways, ahead: aheadDefault}
		dst := image.NewRGBA(image.Rect(0, 0, w, h))
		paintView(dst, cam, map[tileKey]*mapGeom{{z: z, x: tx, y: ty}: &g})
		a := func(fx, fy float64) nav.Point {
			la, lo := latLonAtTile(z, float64(tx)+fx, float64(ty)+fy)
			return nav.Point{Lat: la, Lon: lo}
		}
		paintRouteLine(dst, cam, []nav.Point{a(0.5, 0.9), a(0.5, 0.5), a(0.98, 0.12)})
		paintCarArrow(dst, cam, dst.Bounds())
		m.d.w, m.d.h, m.d.cam = w, h, cam
		m.d.fix.HasPos, m.d.fix.HasSpeed, m.d.fix.Kmh = true, true, 72
		px := func(v float64) int { return int(v*float64(h)/720 + 0.5) }
		lit := func(_ string, c color.NRGBA) color.NRGBA { return c }
		lk := d4Theme()
		d4compass(m, d4ui, dst, lk, px)
		d4dash(m, d4ui, dst, lk, px, lit, "idle", time.Now())
		d4rkCredit(dst)
		save := filepath.Join(out, map[bool]string{true: "map-day.png", false: "map-night.png"}[day])
		f, err := os.Create(save)
		if err != nil {
			t.Fatal(err)
		}
		png.Encode(f, dst)
		f.Close()
	}
}
