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
)

// d4Map is the maps app with a car on a served map, as it is on the screen.
func d4Map(t *testing.T) *mapsPlugin {
	t.Helper()
	prev := liveAtlas
	a := newAtlas()
	a.maxOK, a.blockAbove, a.blockZ = 14, true, 15
	liveAtlas = a
	prevUI := d4ui
	d4ui = &d4UI{faces: d4ui.faces, fontPath: d4ui.fontPath, ttf: d4ui.ttf}
	prevHands := d4hands
	d4hands = &d4Hands{}
	t.Cleanup(func() { liveAtlas, d4ui, d4hands = prev, prevUI, prevHands })
	d := &drive{navKind: "mock", w: 1148, h: 720}
	d.cam = mapCam{lat: 40.2, lon: -76.9, zoom: 14, has: true, hasCar: true, carLat: 40.2, carLon: -76.9, tilt: tiltAlways, pitch: 1, ahead: aheadDefault}
	t.Cleanup(d.closeNav)
	return &mapsPlugin{d: d}
}

func d4Draw(m *mapsPlugin, now time.Time) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, m.d.w, m.d.h))
	fillRect(dst, dst.Bounds(), color.RGBA{R: 38, G: 44, B: 52, A: 255})
	px := func(v float64) int { return int(v*float64(m.d.h)/720 + 0.5) }
	same := func(_ string, c color.NRGBA) color.NRGBA { return c }
	d4ui.hits = d4ui.hits[:0]
	d4controls(m, d4ui, dst, d4Theme(), px, same, "idle", now)
	return dst
}

// d4Settle draws frames until a tap's zoom has finished.
func d4Settle(m *mapsPlugin, from time.Time) time.Time {
	for i := 0; i < 40; i++ {
		from = from.Add(33 * time.Millisecond)
		d4Draw(m, from)
	}
	return from
}

func d4Under(m *mapsPlugin, x, y float64) (lat, lon float64) {
	c := m.d.cam
	z := c.sampleZoom()
	wx, wy := c.screenWorldF(x, y, m.d.w, m.d.h, z)
	return worldToLatLon(wx, wy, z)
}

func TestAPinchZoomsAboutTheFingers(t *testing.T) {
	m := d4Map(t)
	now := time.Now()
	lat0, lon0 := d4Under(m, 600, 400)
	d4hands.event(m, []int32{0, 560, 400}, 1, 0, now)
	d4hands.event(m, []int32{0, 560, 400, 1, 640, 400}, 1, 1, now)
	// The fingers go from 80 apart to 320, about the same middle.
	for i := 1; i <= 24; i++ {
		half := int32(40 + i*5)
		d4hands.event(m, []int32{0, 600 - half, 400, 1, 600 + half, 400}, 2, 0, now.Add(time.Duration(i)*16*time.Millisecond))
	}
	c := m.d.cam
	if c.zoom < 15.5 || c.zoom > 16.1 {
		t.Fatalf("fingers four times as far apart took zoom 14 to %.2f, want about 16", c.zoom)
	}
	if !c.browsing || !c.dragging {
		t.Fatalf("the view is not the driver's: browsing %v dragging %v", c.browsing, c.dragging)
	}
	lat1, lon1 := d4Under(m, 600, 400)
	if d := metersBetween(lat0, lon0, lat1, lon1); d > 25 {
		t.Fatalf("the ground between the fingers moved %.0f m", d)
	}
	d4hands.event(m, []int32{0, 440, 400, 1, 760, 400}, 0, 1, now.Add(time.Second))
	d4hands.event(m, []int32{0, 440, 400}, 0, 0, now.Add(time.Second))
	if m.d.cam.dragging || !m.d.cam.browsing || d4hands.mode != d4HandsIdle {
		t.Fatalf("after the fingers lift: dragging %v browsing %v mode %d", m.d.cam.dragging, m.d.cam.browsing, d4hands.mode)
	}
	// And back together is back out.
	z := m.d.cam.zoom
	d4hands.event(m, []int32{3, 300, 300}, 1, 0, now)
	d4hands.event(m, []int32{3, 300, 300, 4, 700, 300}, 1, 1, now)
	for i := 1; i <= 20; i++ {
		d4hands.event(m, []int32{3, 300 + int32(i)*5, 300, 4, 700 - int32(i)*5, 300}, 2, 0, now)
	}
	if m.d.cam.zoom > z-0.6 {
		t.Fatalf("pinching in left zoom at %.2f from %.2f", m.d.cam.zoom, z)
	}
}

func TestTwoFingersMoveTheMap(t *testing.T) {
	m := d4Map(t)
	now := time.Now()
	d4hands.event(m, []int32{0, 500, 400}, 1, 0, now)
	d4hands.event(m, []int32{0, 500, 400, 1, 700, 400}, 1, 1, now)
	lat0, lon0 := d4Under(m, 600, 400)
	for i := 1; i <= 20; i++ {
		d := int32(i * 6)
		d4hands.event(m, []int32{0, 500 + d, 400 + d, 1, 700 + d, 400 + d}, 2, 0, now)
	}
	if math.Abs(m.d.cam.zoom-14) > 0.01 {
		t.Fatalf("a two-finger drag changed the zoom to %.2f", m.d.cam.zoom)
	}
	// What was between the fingers is still between them, 120 px on. The
	// first few pixels are the slack before it counts as a move.
	lat1, lon1 := d4Under(m, 720, 520)
	lat2, lon2 := d4Under(m, 600, 400)
	if metersBetween(lat0, lon0, lat1, lon1) > metersBetween(lat0, lon0, lat2, lon2)/4 {
		t.Fatalf("the map did not go with the fingers")
	}
}

func TestATwoFingerTapZoomsOut(t *testing.T) {
	m := d4Map(t)
	now := time.Now()
	d4hands.event(m, []int32{0, 500, 400}, 1, 0, now)
	d4hands.event(m, []int32{0, 500, 400, 1, 700, 410}, 1, 1, now.Add(20*time.Millisecond))
	d4hands.event(m, []int32{0, 500, 400, 1, 700, 410}, 0, 0, now.Add(120*time.Millisecond))
	d4hands.event(m, []int32{1, 700, 410}, 0, 0, now.Add(130*time.Millisecond))
	d4Settle(m, now)
	if z := m.d.cam.zoom; math.Abs(z-13) > 0.02 {
		t.Fatalf("zoom %.2f after a two-finger tap from 14", z)
	}
	if !m.d.cam.browsing {
		t.Fatal("the view went back to the car by itself")
	}
}

func TestADoubleTapZoomsInAndADragAfterItZooms(t *testing.T) {
	m := d4Map(t)
	lat0, lon0 := d4Under(m, 300, 500)
	tap := func(action int) { m.touch(300, 500, action) }
	tap(1)
	tap(0)
	if m.d.cam.browsing {
		t.Fatal("one tap took the view off the car")
	}
	tap(1)
	tap(0)
	now := d4Settle(m, time.Now())
	if z := m.d.cam.zoom; math.Abs(z-15) > 0.02 {
		t.Fatalf("zoom %.2f after a double tap from 14", z)
	}
	lat1, lon1 := d4Under(m, 300, 500)
	if d := metersBetween(lat0, lon0, lat1, lon1); d > 25 {
		t.Fatalf("the ground under the tap moved %.0f m", d)
	}
	// Tap, then down again and drag up the screen: out.
	tap(1)
	tap(0)
	tap(1)
	for y := 500; y >= 260; y -= 20 {
		m.touch(300, y, 2)
	}
	d4Draw(m, now.Add(time.Second))
	m.touch(300, 260, 0)
	d4Draw(m, now.Add(1100*time.Millisecond))
	if z := m.d.cam.zoom; z > 14.3 || z < 13.7 {
		t.Fatalf("zoom %.2f after dragging a third of the screen up from 15", z)
	}
	if m.d.cam.dragging {
		t.Fatal("the view is still held after the finger lifted")
	}
}

func TestOneFingerStillPans(t *testing.T) {
	m := d4Map(t)
	now := time.Now()
	lat, lon := m.d.cam.lat, m.d.cam.lon
	d4hands.event(m, []int32{0, 600, 400}, 1, 0, now)
	for i := 1; i <= 10; i++ {
		d4hands.event(m, []int32{0, 600 + int32(i)*12, 400}, 2, 0, now.Add(time.Second))
	}
	d4hands.event(m, []int32{0, 720, 400}, 0, 0, now.Add(2*time.Second))
	if !m.d.cam.browsing || metersBetween(lat, lon, m.d.cam.lat, m.d.cam.lon) < 100 {
		t.Fatalf("a one-finger drag did not move the map (browsing %v)", m.d.cam.browsing)
	}
}

func d4Find(t *testing.T, id string) image.Point {
	t.Helper()
	for _, h := range d4ui.hits {
		if h.id == id {
			return image.Pt((h.r.Min.X+h.r.Max.X)/2, (h.r.Min.Y+h.r.Max.Y)/2)
		}
	}
	t.Fatalf("no %q on the screen; there is %v", id, d4ui.hits)
	return image.Point{}
}

func TestAHeldZoomKeyKeepsZooming(t *testing.T) {
	m := d4Map(t)
	// Nothing to press until the map is touched.
	now := time.Now()
	d4Draw(m, now)
	if len(d4ui.hits) != 0 {
		t.Fatalf("controls on an untouched map: %v", d4ui.hits)
	}
	m.touch(300, 500, 1)
	m.touch(300, 500, 0)
	now = time.Now().Add(time.Second) // past a double tap
	d4ui.tapAt = time.Time{}
	d4Draw(m, now)
	in := d4Find(t, "zin")
	m.touch(in.X, in.Y, 1)
	for i := 0; i < 60; i++ { // two seconds held
		now = now.Add(33 * time.Millisecond)
		d4Draw(m, now)
	}
	m.touch(in.X, in.Y, 0)
	now = d4Settle(m, now)
	// One level for the press, then 1.6 a second after the first 0.4 s; the
	// map stops at 16.3, as close as its tiles go.
	if z := m.d.cam.zoom; z < 16.2 {
		t.Fatalf("zoom %.2f after holding + for two seconds from 14", z)
	}
	z := m.d.cam.zoom
	d4Settle(m, now)
	if m.d.cam.zoom != z {
		t.Fatal("it kept zooming after the key was let go")
	}
	out := d4Find(t, "zout")
	m.touch(out.X, out.Y, 1)
	m.touch(out.X, out.Y, 0)
	d4Settle(m, now)
	if got := m.d.cam.zoom; math.Abs(got-(z-1)) > 0.02 {
		t.Fatalf("one press of - took %.2f to %.2f", z, got)
	}
}

func TestReCentrePutsTheViewBackBehindTheCar(t *testing.T) {
	m := d4Map(t)
	m.d.cam.targetHead = 135
	now := time.Now()
	d4Draw(m, now)
	for _, h := range d4ui.hits {
		if h.id == "follow" {
			t.Fatal("Re-centre is up while the view is on the car")
		}
	}
	d4hands.event(m, []int32{0, 560, 400}, 1, 0, now)
	d4hands.event(m, []int32{0, 560, 400, 1, 640, 400}, 1, 1, now)
	for i := 1; i <= 24; i++ {
		d4hands.event(m, []int32{0, 560 - int32(i)*5, 400 + int32(i)*3, 1, 640 + int32(i)*5, 400 + int32(i)*3}, 2, 0, now)
	}
	d4hands.event(m, []int32{0, 440, 472, 1, 760, 472}, 0, 1, now)
	d4hands.event(m, []int32{0, 440, 472}, 0, 0, now)
	if m.d.cam.zoom < 15 || metersBetween(m.d.cam.lat, m.d.cam.lon, 40.2, -76.9) < 20 {
		t.Fatalf("the pinch did not move the view: zoom %.2f", m.d.cam.zoom)
	}
	d4Draw(m, now.Add(time.Second))
	at := d4Find(t, "follow")
	if at.Y < m.d.h*3/4 {
		t.Fatalf("Re-centre is at %v, not along the bottom", at)
	}
	m.touch(at.X, at.Y, 1)
	m.touch(at.X, at.Y, 0)
	c := m.d.cam
	if c.browsing || c.returning || c.lat != 40.2 || c.lon != -76.9 || c.heading != 135 || c.pitch != 1 {
		t.Fatalf("after Re-centre: %+v", c)
	}
	if want := c.zoomTarget(); math.Abs(c.zoom-want) > 1e-9 {
		t.Fatalf("zoom %.2f, want the driving zoom %.2f", c.zoom, want)
	}
	// A minute on, nothing is left on the screen.
	d4Draw(m, now.Add(time.Minute))
	if len(d4ui.hits) != 0 {
		t.Fatalf("controls still up: %v", d4ui.hits)
	}
}

// D4_FRAME=dir writes the controls as the driver sees them.
func TestDrawTheZoomControls(t *testing.T) {
	out := os.Getenv("D4_FRAME")
	if out == "" {
		t.Skip("set D4_FRAME to a directory")
	}
	m := d4Map(t)
	if font := os.Getenv("D4_FONT"); font != "" {
		d4rkMu.Lock()
		keep := d4look.font
		d4look.font = font
		d4rkMu.Unlock()
		t.Cleanup(func() { d4rkMu.Lock(); d4look.font = keep; d4rkMu.Unlock() })
	}
	d4zoomAt(m.d, 600, 400, 0.5, 0, 30, 0, false)
	dst := image.NewRGBA(image.Rect(0, 0, m.d.w, m.d.h))
	fillRect(dst, dst.Bounds(), color.RGBA{R: 38, G: 44, B: 52, A: 255})
	d4rkOverlay(m, dst)
	f, err := os.Create(filepath.Join(out, "controls.png"))
	if err != nil {
		t.Fatal(err)
	}
	png.Encode(f, dst)
	f.Close()
}

// d4Twist turns two fingers about (600, 400), 120 px either side of it, from
// level to deg degrees clockwise, in steps a finger would take.
func d4Twist(m *mapsPlugin, deg float64, reach float64, now time.Time) time.Time {
	at := func(a float64) []int32 {
		sin, cos := math.Sincos(a * math.Pi / 180)
		return []int32{0, int32(math.Round(600 - reach*cos)), int32(math.Round(400 - reach*sin)),
			1, int32(math.Round(600 + reach*cos)), int32(math.Round(400 + reach*sin))}
	}
	first := at(0)
	d4hands.event(m, first[:3], 1, 0, now)
	d4hands.event(m, first, 1, 1, now)
	steps := int(math.Abs(deg)) * 2
	for i := 1; i <= steps; i++ {
		now = now.Add(16 * time.Millisecond)
		d4hands.event(m, at(deg*float64(i)/float64(steps)), 2, 0, now)
	}
	return now
}

func TestTwoFingersTwistedTurnTheMap(t *testing.T) {
	m := d4Map(t)
	m.d.cam.pitch, m.d.cam.tilt = 0, tiltNever
	now := time.Now()
	lat0, lon0 := d4Under(m, 600, 400)
	// What is under the right-hand finger when the turn takes hold, 12
	// degrees in, should still be under it at 60.
	now = d4Twist(m, 12.5, 120, now)
	c := m.d.cam
	if math.Abs(angDelta(0, c.heading)) > 1.5 {
		t.Fatalf("the map turned %.1f degrees before the fingers had twisted far enough to mean it", angDelta(0, c.heading))
	}
	at := func(a float64) (float64, float64) {
		sin, cos := math.Sincos(a * math.Pi / 180)
		return math.Round(600 + 120*cos), math.Round(400 + 120*sin)
	}
	x, y := at(12.5)
	fLat, fLon := d4Under(m, x, y)
	for a := 13.0; a <= 60; a += 0.5 {
		now = now.Add(16 * time.Millisecond)
		bx, by := at(a)
		d4hands.event(m, []int32{0, int32(1200 - bx), int32(800 - by), 1, int32(bx), int32(by)}, 2, 0, now)
	}
	c = m.d.cam
	// Clockwise on the glass: what was at the top has gone to the right, so
	// the bearing at the top is now one from the left of it, west of north.
	if got := angDelta(0, c.heading); got > -45.5 || got < -49.5 {
		t.Fatalf("fingers twisted 60 degrees clockwise, 48 of them after it took hold, turned the map %.1f, want about -48", got)
	}
	if math.Abs(c.zoom-14) > 0.05 {
		t.Fatalf("a twist changed the zoom to %.2f", c.zoom)
	}
	if !c.browsing || !c.dragging {
		t.Fatalf("the view is not the driver's: browsing %v dragging %v", c.browsing, c.dragging)
	}
	x, y = at(60)
	gLat, gLon := d4Under(m, x, y)
	if d := metersBetween(fLat, fLon, gLat, gLon); d > 30 {
		t.Fatalf("the ground under the finger slid %.0f m as it turned", d)
	}
	lat1, lon1 := d4Under(m, 600, 400)
	if d := metersBetween(lat0, lon0, lat1, lon1); d > 25 {
		t.Fatalf("the ground between the fingers moved %.0f m", d)
	}
}

func TestAPinchThatDriftsDoesNotTurnTheMap(t *testing.T) {
	m := d4Map(t)
	now := time.Now()
	d4hands.event(m, []int32{0, 560, 400}, 1, 0, now)
	d4hands.event(m, []int32{0, 560, 400, 1, 640, 400}, 1, 1, now)
	// Spreading from 80 apart to 320, and swinging 20 degrees on the way,
	// most of it after the spread is well under way.
	for i := 1; i <= 48; i++ {
		half := 40 + float64(i)*2.5
		a := 20 * math.Pow(float64(i)/48, 2)
		sin, cos := math.Sincos(a * math.Pi / 180)
		now = now.Add(16 * time.Millisecond)
		d4hands.event(m, []int32{0, int32(600 - half*cos), int32(400 - half*sin), 1, int32(600 + half*cos), int32(400 + half*sin)}, 2, 0, now)
	}
	c := m.d.cam
	if c.heading != 0 {
		t.Fatalf("a pinch that swung as it spread turned the map %.1f degrees", angDelta(0, c.heading))
	}
	if c.zoom < 15.5 {
		t.Fatalf("and did not zoom: %.2f", c.zoom)
	}
}

func TestATurnedMapComesBackRoundToTheCar(t *testing.T) {
	m := d4Map(t)
	m.d.cam.targetHead = 0
	now := time.Now()
	now = d4Twist(m, -70, 120, now)
	turned := angDelta(0, m.d.cam.heading)
	if turned < 50 {
		t.Fatalf("an anticlockwise twist turned the map %.1f, want it the other way round from a clockwise one", turned)
	}
	if !d4away(m.d) {
		t.Fatal("a turned map is not off the car, so nothing offers the way back")
	}
	// The car's arrow faces where the car faces on the turned map.
	img := image.NewRGBA(image.Rect(0, 0, 200, 200))
	d4rkArrow(img, m.d.cam, 100, 100)
	// The same arrow on a map that has the car's heading at the top.
	behind := m.d.cam
	behind.heading = behind.targetHead
	up := image.NewRGBA(image.Rect(0, 0, 200, 200))
	d4rkArrow(up, behind, 100, 100)
	if d4Ink(img, image.Rect(60, 60, 140, 140), color.RGBA{}) == 0 {
		t.Fatal("no arrow was drawn")
	}
	same := true
	for i := range img.Pix {
		if img.Pix[i] != up.Pix[i] {
			same = false
			break
		}
	}
	if same {
		t.Fatal("the arrow on a turned map still points up the screen")
	}
	d4follow(m.d)
	if m.d.cam.heading != 0 || d4away(m.d) {
		t.Fatalf("Re-center left the map at %.1f, away %v", m.d.cam.heading, d4away(m.d))
	}
	straight := image.NewRGBA(image.Rect(0, 0, 200, 200))
	d4rkArrow(straight, m.d.cam, 100, 100)
	for i := range straight.Pix {
		if straight.Pix[i] != up.Pix[i] {
			t.Fatal("behind the car the arrow does not point up the screen")
		}
	}
	// And it is a car's arrow, not a phone's: wider than theirs on the same
	// picture.
	theirs := image.NewRGBA(image.Rect(0, 0, 200, 200))
	paintArrow(theirs, 100, 100)
	if ours, small := d4Ink(straight, straight.Rect, color.RGBA{}), d4Ink(theirs, theirs.Rect, color.RGBA{}); ours < small*3/2 {
		t.Fatalf("our arrow covers %d pixels and theirs %d: it should be clearly the bigger", ours, small)
	}
}
