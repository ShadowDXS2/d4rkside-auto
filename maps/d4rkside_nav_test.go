package main

import (
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/mrcyjanek/cargadgetd_app_maps/nav"
)

// A route that runs 1 km east, then 1 km north.
func d4Elbow() []nav.Point {
	const lat, lon = 40.0, -77.0
	east := 1000 / (111320 * math.Cos(lat*math.Pi/180))
	return []nav.Point{{Lat: lat, Lon: lon}, {Lat: lat, Lon: lon + east}, {Lat: lat + 1000.0/111320, Lon: lon + east}}
}

func TestTheRouteSaysWhichWayTheCarFaces(t *testing.T) {
	pts := d4Elbow()
	near := func(got, want float64) bool { return math.Abs(angDelta(got, want)) < 2 }
	if h, ok := d4RouteBearing(pts, pts[0].Lat, pts[0].Lon); !ok || !near(h, 90) {
		t.Fatalf("at the start: %v %v, want east", h, ok)
	}
	// A little off the line, as a car in a driveway is.
	if h, ok := d4RouteBearing(pts, pts[0].Lat+20.0/111320, pts[0].Lon+(pts[1].Lon-pts[0].Lon)/2); !ok || !near(h, 90) {
		t.Fatalf("halfway along the first leg: %v %v, want east", h, ok)
	}
	if h, ok := d4RouteBearing(pts, pts[1].Lat+500.0/111320, pts[1].Lon); !ok || !near(h, 0) {
		t.Fatalf("on the second leg: %v %v, want north", h, ok)
	}
	// Ten metres short of the corner the look-ahead is already round it.
	short := pts[1].Lon - (pts[1].Lon-pts[0].Lon)/100
	if h, ok := d4RouteBearing(pts, pts[0].Lat, short); !ok || h < 5 || h > 85 {
		t.Fatalf("just before the corner: %v %v, want between north and east", h, ok)
	}
}

func TestARouteTheCarIsNotOnSaysNothing(t *testing.T) {
	pts := d4Elbow()
	if _, ok := d4RouteBearing(pts, pts[0].Lat-0.01, pts[0].Lon); ok {
		t.Fatal("a kilometre from the route still gave a heading")
	}
	if _, ok := d4RouteBearing(pts[:1], pts[0].Lat, pts[0].Lon); ok {
		t.Fatal("one point gave a heading")
	}
	if _, ok := d4RouteBearing([]nav.Point{pts[0], pts[0]}, pts[0].Lat, pts[0].Lon); ok {
		t.Fatal("a route with no length gave a heading")
	}
}

func TestTheCameraFacesTheRouteWhileStanding(t *testing.T) {
	pts := d4Elbow()
	prev := openNav
	openNav = func(string) nav.Source { return stubNav{trip: nav.Trip{HasRoute: true}, path: pts} }
	t.Cleanup(func() { openNav = prev })
	d := &drive{navKind: "mock", w: 800, h: 480}
	parked := loc{HasPos: true, Lat: pts[0].Lat, Lon: pts[0].Lon, HasSpeed: true, Kmh: 0}
	d4rkFaceRoute(d, parked)
	if math.Abs(angDelta(d.cam.targetHead, 90)) > 2 {
		t.Fatalf("parked at the start the camera aims %v, want east", d.cam.targetHead)
	}
	// At speed the car's own course decides.
	d.cam.targetHead = 200
	moving := parked
	moving.Kmh, moving.HasCourse, moving.Course = 50, true, 200
	d4rkFaceRoute(d, moving)
	if d.cam.targetHead != 200 {
		t.Fatalf("at speed the route moved the camera to %v", d.cam.targetHead)
	}
	// Slowing for a light, the last course stands until the car has stopped.
	d.cam.following = true
	d4rkFaceRoute(d, parked)
	if d.cam.targetHead != 200 {
		t.Fatalf("while coasting the route moved the camera to %v", d.cam.targetHead)
	}
	// A finger on the map keeps it.
	d.cam.following, d.cam.browsing = false, true
	d4rkFaceRoute(d, parked)
	if d.cam.targetHead != 200 {
		t.Fatalf("while browsing the route moved the camera to %v", d.cam.targetHead)
	}
	d.closeNav()
}

// d4turn runs the camera's turning for a while, a frame at a time.
func d4turn(c *mapCam, seconds float64) {
	const frame = 1.0 / 30
	for at := 0.0; at < seconds; at += frame {
		d4rkSlew(c, frame)
	}
}

func TestTheViewKeepsUpWithATurn(t *testing.T) {
	// The truck has turned right at a junction: the course is east, the map
	// still has north at the top.
	c := mapCam{heading: 0, targetHead: 90}
	d4turn(&c, 1)
	if left := math.Abs(angDelta(c.heading, 90)); left > 25 {
		t.Fatalf("a second after the turn the view is still %.0f degrees behind", left)
	}
	d4turn(&c, 2)
	if left := math.Abs(angDelta(c.heading, 90)); left > 1.5 {
		t.Fatalf("three seconds after the turn the view is still %.1f degrees behind", left)
	}
	// What it replaced: three and a half degrees for every second.
	theirs := mapCam{heading: 0, targetHead: 90}
	for i := 0; i < 90; i++ {
		theirs.slewHead(1.0 / 30)
	}
	if left := math.Abs(angDelta(theirs.heading, 90)); left < 75 {
		t.Fatalf("their camera was expected to be most of the turn behind after three seconds, and is %.0f", left)
	}
}

func TestTheViewTurnsTheShortWayRoundNorth(t *testing.T) {
	c := mapCam{heading: 350, targetHead: 10}
	seen := []float64{}
	for i := 0; i < 60; i++ {
		d4rkSlew(&c, 1.0/30)
		seen = append(seen, c.heading)
	}
	for _, h := range seen {
		if h > 11 && h < 349 {
			t.Fatalf("went the long way: passed through %.0f", h)
		}
	}
	if math.Abs(angDelta(c.heading, 10)) > 2 {
		t.Fatalf("after two seconds at %.1f, want 10", c.heading)
	}
}

func TestOneWildCourseDoesNotThrowTheMap(t *testing.T) {
	// A course half a circle away, for the length of one fix, and then the
	// true one again.
	c := mapCam{heading: 90, targetHead: 270}
	d4rkSlew(&c, camDTMax)
	if moved := math.Abs(angDelta(90, c.heading)); moved > d4HeadRate*camDTMax+0.001 {
		t.Fatalf("one frame moved the view %.0f degrees", moved)
	}
	c.targetHead = 90
	d4turn(&c, 3)
	if math.Abs(angDelta(c.heading, 90)) > 1.5 {
		t.Fatalf("did not come back: %.1f", c.heading)
	}
}

func TestAViewThatHasArrivedStaysPut(t *testing.T) {
	c := mapCam{heading: 123.4, targetHead: 123.4}
	d4turn(&c, 1)
	if c.heading != 123.4 {
		t.Fatalf("drifted to %v", c.heading)
	}
	// And a frame of no time at all moves nothing.
	c.targetHead = 200
	d4rkSlew(&c, 0)
	if c.heading != 123.4 {
		t.Fatalf("moved in no time: %v", c.heading)
	}
}

func TestNoRouteLeavesTheCameraAlone(t *testing.T) {
	prev := openNav
	openNav = func(string) nav.Source { return stubNav{} }
	t.Cleanup(func() { openNav = prev })
	d := &drive{navKind: "mock", w: 800, h: 480}
	d.cam.targetHead = 123
	d4rkFaceRoute(d, loc{HasPos: true, Lat: 40, Lon: -77})
	if d.cam.targetHead != 123 {
		t.Fatalf("with no route the camera moved to %v", d.cam.targetHead)
	}
	d.closeNav()
}

// Tilted, on a car's screen, every part of the view is on the map that was
// drawn for it, at any zoom and facing any way. Off it, the app paints its
// no-map streaks: at 80 tiles the far corners were, just above each whole zoom.
func TestATiltedViewStaysOnItsMap(t *testing.T) {
	prev := liveAtlas
	a := newAtlas()
	a.maxOK, a.blockAbove, a.blockZ = 14, true, 15
	liveAtlas = a
	t.Cleanup(func() { liveAtlas = prev })
	for _, size := range [][2]int{{800, 480}, {1148, 720}, {1280, 720}} {
		w, h := size[0], size[1]
		for zoom := 10.0; zoom <= 14+camClose; zoom += 0.05 {
			for head := 0.0; head < 360; head += 10 {
				c := mapCam{lat: 40.2, lon: -76.9, heading: head, zoom: zoom, pitch: 1, has: true}
				z, keys, minX, minY, maxX, maxY := plateTiles(c, w, h)
				if len(keys) > 150 {
					t.Fatalf("%dx%d zoom %.2f heading %v: %d tiles, more than the cache keeps", w, h, zoom, head, len(keys))
				}
				for sy := 0; sy < h; sy += 3 {
					for _, sx := range []int{0, w / 2, w - 1} {
						wx, wy := c.screenWorld(sx, sy, w, h, z)
						if wx < minX || wy < minY || wx >= maxX || wy >= maxY {
							t.Fatalf("%dx%d zoom %.2f heading %v: screen %d,%d is off the map drawn (%d tiles)", w, h, zoom, head, sx, sy, len(keys))
						}
					}
				}
			}
		}
	}
}

func TestCardinals(t *testing.T) {
	for deg, want := range map[float64]string{0: "N", 22: "N", 23: "NE", 90: "E", 135: "SE", 180: "S", 225: "SW", 270: "W", 315: "NW", 338: "N", 359.9: "N", -90: "W"} {
		if got := d4Cardinal(deg); got != want {
			t.Errorf("%v reads %q, want %q", deg, got, want)
		}
	}
}

func TestTheTurnCardGrowsWithTheScreen(t *testing.T) {
	if k := d4rkNavScale(570); k != 1 {
		t.Fatalf("a 570-wide map scales by %v", k)
	}
	if k := d4rkNavScale(320); k != 1 {
		t.Fatalf("a small map scales by %v", k)
	}
	if k := d4rkNavScale(4000); k != 2 {
		t.Fatalf("a huge map scales by %v", k)
	}
	g0, d0, b0, _ := navMetrics(570)
	g1, d1, b1, col := navMetrics(1148)
	if g1 < g0*2 || d1 < d0*2 || b1 < b0*2 {
		t.Fatalf("on a car's screen: glyph %d dist %v body %v", g1, d1, b1)
	}
	if col > 1148/2 {
		t.Fatalf("the card is %v wide on a 1148 map", col)
	}
}

func d4Ink(dst *image.RGBA, r image.Rectangle, fill color.RGBA) int {
	n := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if dst.RGBAAt(x, y) != fill {
				n++
			}
		}
	}
	return n
}

// The compass is under the time left, clear of it and of the turn card, and
// its N goes round with the map. D4_FRAME=dir writes what the driver sees.
func TestTheCompassTurnsWithTheMap(t *testing.T) {
	out := os.Getenv("D4_FRAME")
	if font := os.Getenv("D4_FONT"); font != "" {
		d4rkMu.Lock()
		keep := d4look.font
		d4look.font = font
		d4rkMu.Unlock()
		t.Cleanup(func() { d4rkMu.Lock(); d4look.font = keep; d4rkMu.Unlock() })
	}
	prev := openNav
	openNav = func(string) nav.Source {
		return stubNav{trip: nav.Trip{
			HasRoute: true, Icon: "turn-right", ManDist: "0.4 mi", Street: "Example Road",
			Narrative: "Turn right onto Example Road", DestTime: "18 min", DestDist: "12 mi",
		}}
	}
	t.Cleanup(func() { openNav = prev })
	dir := t.TempDir()
	prevDirs := nav.GlyphDirs
	nav.GlyphDirs = []string{dir}
	t.Cleanup(func() { nav.GlyphDirs = prevDirs })
	svg := `<svg xmlns="http://www.w3.org/2000/svg" width="48" height="48"><path d="M10 40 V20 H34 M26 12 L34 20 L26 28" stroke="#ffffff" stroke-width="5" fill="none"/></svg>`
	if err := os.WriteFile(filepath.Join(dir, "turn-right-white.svg"), []byte(svg), 0o644); err != nil {
		t.Fatal(err)
	}
	const w, h = 1148, 720
	fill := color.RGBA{R: 38, G: 44, B: 52, A: 255}
	px := func(v float64) int { return int(v*float64(h)/720 + 0.5) }
	lk := d4Theme()
	accent := color.RGBA{R: lk.accent.R, G: lk.accent.G, B: lk.accent.B, A: 255}
	north := func(dst *image.RGBA, r image.Rectangle) int {
		n := 0
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				if dst.RGBAAt(x, y) == accent {
					n++
				}
			}
		}
		return n
	}
	for _, head := range []float64{0, 90, 250} {
		d := &drive{navKind: "mock", w: w, h: h}
		d.cam.has, d.cam.heading = true, head
		m := &mapsPlugin{d: d}
		dst := image.NewRGBA(image.Rect(0, 0, w, h))
		fillRect(dst, dst.Bounds(), fill)
		d.syncChrome()
		d.overlayChrome(dst)
		under := image.NewRGBA(dst.Bounds())
		copy(under.Pix, dst.Pix)
		d4compass(m, d4ui, dst, lk, px)
		// Nothing the app drew itself is under it.
		box := image.Rectangle{}
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				if dst.RGBAAt(x, y) != under.RGBAAt(x, y) {
					box = box.Union(image.Rect(x, y, x+1, y+1))
				}
			}
		}
		if box.Empty() || box.Dx() < 100 {
			t.Fatalf("heading %v: no compass (%v)", head, box)
		}
		if n := d4Ink(under, box, fill); n != 0 {
			t.Fatalf("heading %v: the compass at %v covers %d pixels of the app's own", head, box, n)
		}
		// Heading east, north is on the left of the dial; heading north, on top.
		mid := image.Pt((box.Min.X+box.Max.X)/2, (box.Min.Y+box.Max.Y)/2)
		top := north(dst, image.Rect(box.Min.X, box.Min.Y, box.Max.X, mid.Y-box.Dy()/5))
		left := north(dst, image.Rect(box.Min.X, box.Min.Y, mid.X-box.Dx()/5, box.Max.Y))
		switch head {
		case 0:
			if top == 0 || left >= top {
				t.Fatalf("heading north: N has %d pixels at the top, %d at the left", top, left)
			}
		case 90:
			if left == 0 || top >= left {
				t.Fatalf("heading east: N has %d pixels at the left, %d at the top", left, top)
			}
		}
		if out != "" {
			f, err := os.Create(filepath.Join(out, "frame-"+d4Cardinal(head)+".png"))
			if err != nil {
				t.Fatal(err)
			}
			png.Encode(f, dst)
			f.Close()
		}
		d.closeNav()
	}
	// And the overlay is what draws it.
	d := &drive{navKind: "mock", w: w, h: h}
	d.cam.has = true
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	fillRect(dst, dst.Bounds(), fill)
	d4rkOverlay(&mapsPlugin{d: d}, dst)
	if d4Ink(dst, image.Rect(w/2, 0, w, h/2), fill) < 2000 {
		t.Fatal("the overlay drew no compass")
	}
	d.closeNav()
}
