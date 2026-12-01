package main

import (
	"bufio"
	"encoding/binary"
	"image"
	"image/color"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// engine plays d4rkside-mapcore serve: the socket, the lines, and frames of
// one flat colour in memory laid out as service.hpp says.
type engine struct {
	t    *testing.T
	dir  string
	ln   net.Listener
	mu   sync.Mutex
	got  []string
	conn net.Conn
	mem  []byte
	w, h int
	gen  int
}

func startEngine(t *testing.T) *engine {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "d4rkside")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", filepath.Join(dir, "mapcore.sock"))
	if err != nil {
		t.Fatal(err)
	}
	e := &engine{t: t, dir: dir, ln: ln}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			e.mu.Lock()
			e.conn = c
			e.mu.Unlock()
			go e.serve(c)
		}
	}()
	return e
}

func (e *engine) serve(c net.Conn) {
	lines := bufio.NewScanner(c)
	for lines.Scan() {
		line := lines.Text()
		e.mu.Lock()
		e.got = append(e.got, line)
		w := strings.Fields(line)
		if len(w) >= 3 && w[0] == "size" {
			var fw, fh int
			for _, c := range w[1] {
				fw = fw*10 + int(c-'0')
			}
			for _, c := range w[2] {
				fh = fh*10 + int(c-'0')
			}
			path := e.resize(fw, fh)
			c.Write([]byte("frames " + path + " " + w[1] + " " + w[2] + "\n"))
		}
		if len(w) > 0 && w[0] == "hello" {
			c.Write([]byte("hello 1\n"))
		}
		e.mu.Unlock()
	}
}

func (e *engine) resize(w, h int) string {
	e.gen++
	path := filepath.Join(e.dir, "mapcore.frame."+string(rune('0'+e.gen)))
	size := frameHeader + w*h*8
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		e.t.Error(err)
		return ""
	}
	defer f.Close()
	if err := f.Truncate(int64(size)); err != nil {
		e.t.Error(err)
	}
	mem, err := syscall.Mmap(int(f.Fd()), 0, size, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	if err != nil {
		e.t.Error(err)
		return ""
	}
	copy(mem, frameMagic)
	binary.LittleEndian.PutUint32(mem[4:], 1)
	binary.LittleEndian.PutUint32(mem[8:], uint32(w))
	binary.LittleEndian.PutUint32(mem[12:], uint32(h))
	e.mem, e.w, e.h = mem, w, h
	return path
}

// put finishes one frame of a flat colour, the way the engine flips its two.
func (e *engine) put(c color.NRGBA) {
	e.mu.Lock()
	defer e.mu.Unlock()
	back := 1 - int(binary.LittleEndian.Uint32(e.mem[16:]))
	px := e.mem[frameHeader+back*e.w*e.h*4:][:e.w*e.h*4]
	for i := 0; i < len(px); i += 4 {
		px[i], px[i+1], px[i+2], px[i+3] = c.R, c.G, c.B, 255
	}
	binary.LittleEndian.PutUint32(e.mem[16:], uint32(back))
	binary.LittleEndian.PutUint64(e.mem[24:], binary.LittleEndian.Uint64(e.mem[24:])+1)
}

func (e *engine) tell(line string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.conn.Write([]byte(line + "\n"))
}

func (e *engine) heard(prefix string) []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []string
	for _, l := range e.got {
		if strings.HasPrefix(l, prefix) {
			out = append(out, l)
		}
	}
	return out
}

func wait(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("never happened: %s", what)
}

func testView(t *testing.T, dir string) *View {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir()) // no settings file: imperial
	v := newView(NewKit(t.TempDir()), newLink(dir))
	t.Cleanup(v.Stop)
	return v
}

// noon and midnight at a public building, for the Auto look.
var (
	noon     = time.Date(2026, 12, 1, 17, 0, 0, 0, time.UTC)
	midnight = time.Date(2026, 12, 1, 5, 0, 0, 0, time.UTC)
)

const testLat, testLon = 40.2644, -76.8836

func TestTheEnginesFrameIsWhatIsShown(t *testing.T) {
	e := startEngine(t)
	v := testView(t, e.dir)
	dst := image.NewRGBA(image.Rect(0, 0, 640, 360))

	v.Draw(dst, noon)
	wait(t, "the size is asked for", func() bool { return len(e.heard("size 640 360")) == 1 })
	if got := dst.RGBAAt(320, 180); got != (color.RGBA{0x12, 0x12, 0x12, 0xFF}) && got.A != 0xFF {
		t.Fatalf("before any frame the backdrop is drawn, got %v", got)
	}
	e.put(color.NRGBA{200, 30, 40, 255})
	wait(t, "the frame is mapped and shown", func() bool {
		v.Draw(dst, noon)
		return dst.RGBAAt(320, 100) == color.RGBA{200, 30, 40, 255}
	})
	e.put(color.NRGBA{10, 220, 30, 255})
	v.Draw(dst, noon)
	if got := dst.RGBAAt(320, 100); got != (color.RGBA{10, 220, 30, 255}) {
		t.Fatalf("the newer frame is the one shown, got %v", got)
	}
	// The credit is on every frame of the map: its corner is not the frame's colour.
	differs := 0
	for x := 440; x < 630; x++ {
		if dst.RGBAAt(x, 345) != (color.RGBA{10, 220, 30, 255}) {
			differs++
		}
	}
	if differs < 30 {
		t.Fatalf("the data's credit is not in the corner (%d pixels drawn there)", differs)
	}
}

func TestAResizedScreenGetsANewFrameFile(t *testing.T) {
	e := startEngine(t)
	v := testView(t, e.dir)
	small := image.NewRGBA(image.Rect(0, 0, 640, 360))
	v.Draw(small, noon)
	wait(t, "first size", func() bool { return len(e.heard("size 640 360")) == 1 })
	e.put(color.NRGBA{1, 2, 3, 255})
	big := image.NewRGBA(image.Rect(0, 0, 800, 480))
	v.Draw(big, noon)
	wait(t, "second size", func() bool { return len(e.heard("size 800 480")) == 1 })
	e.put(color.NRGBA{90, 80, 70, 255})
	wait(t, "the new size's frame is shown", func() bool {
		v.Draw(big, noon)
		return big.RGBAAt(400, 100) == color.RGBA{90, 80, 70, 255}
	})
}

func TestOnlyTheEnginesOwnFileIsMapped(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "d4rkside")
	os.Mkdir(dir, 0o700)
	other := filepath.Join(t.TempDir(), "mapcore.frame.1")
	os.WriteFile(other, make([]byte, frameHeader+640*360*8), 0o600)
	for _, path := range []string{other, filepath.Join(dir, "..", "mapcore.frame.1"), filepath.Join(dir, "passwd"), "/etc/passwd"} {
		if f, err := openFrames(dir, path, 640, 360); err == nil {
			f.close()
			t.Errorf("%s was mapped", path)
		}
	}
	// And a file of the right name that is too short, or says another size.
	short := filepath.Join(dir, "mapcore.frame.2")
	os.WriteFile(short, []byte(frameMagic), 0o600)
	if _, err := openFrames(dir, short, 640, 360); err == nil {
		t.Error("a short file was mapped")
	}
}

func TestTheFixGoesToTheEngineAndTheSpeedOnTheCard(t *testing.T) {
	e := startEngine(t)
	v := testView(t, e.dir)
	dst := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	v.Draw(dst, noon)
	wait(t, "size", func() bool { return len(e.heard("size ")) == 1 })
	e.put(color.NRGBA{250, 250, 250, 255})

	v.Fix(true, testLat, testLon, 4, true, 80, true, 123.4, noon)
	wait(t, "the fix is passed on", func() bool { return len(e.heard("fix 40.264400 -76.883600 4.0 80 123.4")) == 1 })
	v.Fix(true, testLat, testLon, 4, false, 0, false, 0, noon)
	wait(t, "no speed and no course are said as such", func() bool { return len(e.heard("fix 40.264400 -76.883600 4.0 -1 -1.0")) == 1 })

	card := func(now time.Time) int {
		wait(t, "a frame", func() bool { v.Draw(dst, now); return dst.RGBAAt(640, 100) == color.RGBA{250, 250, 250, 255} })
		n := 0
		for y := 600; y < 700; y++ {
			for x := 20; x < 160; x++ {
				if dst.RGBAAt(x, y) != (color.RGBA{250, 250, 250, 255}) {
					n++
				}
			}
		}
		return n
	}
	if n := card(noon); n > 0 {
		t.Fatalf("a speed card with no speed (%d pixels)", n)
	}
	v.Fix(true, testLat, testLon, 4, true, 80, true, 10, noon)
	if n := card(noon); n < 5000 {
		t.Fatalf("no speed card with a speed (%d pixels)", n)
	}
	if n := card(noon.Add(time.Minute)); n > 0 {
		t.Fatalf("a stale speed is still shown (%d pixels)", n)
	}
	if a, b := speedText(80, "imperial"); a != "50" || b != "mph" {
		t.Fatalf("80 km/h is %s %s", a, b)
	}
	if a, b := speedText(80, "metric"); a != "80" || b != "km/h" {
		t.Fatalf("80 km/h is %s %s", a, b)
	}
}

func TestTheLookFollowsTheSunUntilTheKeySaysOtherwise(t *testing.T) {
	e := startEngine(t)
	v := testView(t, e.dir)
	dst := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	v.Fix(true, testLat, testLon, 4, false, 0, false, 0, noon)
	v.Draw(dst, noon)
	wait(t, "day at noon", func() bool { l := e.heard("look "); return len(l) == 1 && l[0] == "look day" })
	v.Draw(dst, midnight)
	wait(t, "night at midnight", func() bool { l := e.heard("look "); return len(l) == 2 && l[1] == "look night" })

	// The look key: Auto to Day, held through the night.
	e.put(color.NRGBA{9, 9, 9, 255})
	wait(t, "keys are drawn", func() bool { v.Draw(dst, midnight); v.mu.Lock(); defer v.mu.Unlock(); return len(v.keys) >= 3 })
	var look image.Rectangle
	v.mu.Lock()
	for _, k := range v.keys {
		if k.id == "look" {
			look = k.r
		}
	}
	v.mu.Unlock()
	x, y := int32((look.Min.X+look.Max.X)/2), int32((look.Min.Y+look.Max.Y)/2)
	v.Touches([]finger{{5, x, y}}, 1, 0)
	v.Touches([]finger{{5, x, y}}, 0, 0)
	v.Draw(dst, midnight)
	wait(t, "day by the key, at midnight", func() bool { l := e.heard("look "); return len(l) == 3 && l[2] == "look day" })
	if n := len(e.heard("t ")); n != 0 {
		t.Fatalf("a finger on a key reached the map (%d lines)", n)
	}
	if up := sunElevation(testLat, testLon, noon); up < 20 || up > 30 {
		t.Fatalf("the sun at noon there in December is about 27 degrees up, got %.1f", up)
	}
}

func TestFingersOnTheMapReachTheEngineAndKeysDoNot(t *testing.T) {
	e := startEngine(t)
	v := testView(t, e.dir)
	dst := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	v.Draw(dst, noon)
	wait(t, "size", func() bool { return len(e.heard("size ")) == 1 })
	e.put(color.NRGBA{9, 9, 9, 255})
	e.tell("mode 2")
	wait(t, "the keys, Re-center among them", func() bool { v.Draw(dst, noon); v.mu.Lock(); defer v.mu.Unlock(); return len(v.keys) == 5 })

	// One finger drags, a second joins, the first lifts, the second lifts.
	v.Touches([]finger{{1, 300, 300}}, 1, 0)
	v.Touches([]finger{{1, 310, 300}}, 2, 0)
	v.Touches([]finger{{1, 310, 300}, {2, 500, 320}}, 1, 1)
	v.Touches([]finger{{1, 300, 300}, {2, 520, 320}}, 2, 0)
	v.Touches([]finger{{1, 300, 300}, {2, 520, 320}}, 0, 0)
	v.Touches([]finger{{2, 520, 320}}, 0, 0)
	want := []string{
		"t 1 0 1 1 300 300",
		"t 2 0 1 1 310 300",
		"t 1 1 2 1 310 300 2 500 320",
		"t 2 0 2 1 300 300 2 520 320",
		"t 0 0 2 1 300 300 2 520 320",
		"t 0 0 1 2 520 320",
	}
	wait(t, "six lines", func() bool { return len(e.heard("t ")) == len(want) })
	for i, l := range e.heard("t ") {
		if l != want[i] {
			t.Errorf("line %d: got %q, want %q", i, l, want[i])
		}
	}

	// The keys: nearer, further, back behind the car.
	press := func(id string) {
		v.mu.Lock()
		var r image.Rectangle
		for _, k := range v.keys {
			if k.id == id {
				r = k.r
			}
		}
		v.mu.Unlock()
		if r.Empty() {
			t.Fatalf("no %s key", id)
		}
		x, y := int32((r.Min.X+r.Max.X)/2), int32((r.Min.Y+r.Max.Y)/2)
		v.Touches([]finger{{9, x, y}}, 1, 0)
		v.Touches([]finger{{9, x, y}}, 0, 0)
	}
	press("in")
	press("out")
	press("center")
	wait(t, "the keys' words", func() bool {
		return len(e.heard("zoom in")) == 1 && len(e.heard("zoom out")) == 1 && len(e.heard("follow")) == 1
	})
	if n := len(e.heard("t ")); n != len(want) {
		t.Fatalf("a key press reached the map: %d finger lines, want %d", n, len(want))
	}
	// A finger that slides off its key before lifting does nothing.
	v.mu.Lock()
	r := v.keys[0].r
	v.mu.Unlock()
	v.Touches([]finger{{9, int32(r.Min.X + 5), int32(r.Min.Y + 5)}}, 1, 0)
	v.Touches([]finger{{9, 100, 100}}, 0, 0)
	time.Sleep(50 * time.Millisecond)
	if len(e.heard("zoom ")) != 2 || len(e.heard("t ")) != len(want) {
		t.Fatal("a finger that slid off a key still did something")
	}
	// Once following again the Re-center key goes.
	e.tell("mode 4")
	wait(t, "four keys", func() bool { v.Draw(dst, noon); v.mu.Lock(); defer v.mu.Unlock(); return len(v.keys) == 4 })
}

// tap presses and lifts one finger on a key the last frame drew.
func tap(t *testing.T, v *View, id string) {
	t.Helper()
	v.mu.Lock()
	var r image.Rectangle
	for _, k := range v.keys {
		if k.id == id {
			r = k.r
		}
	}
	v.mu.Unlock()
	if r.Empty() {
		t.Fatalf("no %q key on the screen", id)
	}
	x, y := int32((r.Min.X+r.Max.X)/2), int32((r.Min.Y+r.Max.Y)/2)
	v.Touches([]finger{{3, x, y}}, 1, 0)
	v.Touches([]finger{{3, x, y}}, 0, 0)
}

func hasKey(v *View, id string) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, k := range v.keys {
		if k.id == id {
			return true
		}
	}
	return false
}

func TestASearchARouteAndTheWayThere(t *testing.T) {
	e := startEngine(t)
	v := testView(t, e.dir)
	dst := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	draw := func() { v.Draw(dst, time.Now()) }
	draw()
	wait(t, "size", func() bool { return len(e.heard("size ")) == 1 })
	e.put(color.NRGBA{30, 30, 30, 255})
	wait(t, "the Search key", func() bool { draw(); return hasKey(v, "open") })

	// Search: typed, asked a moment after the typing stops, answered.
	tap(t, v, "open")
	draw()
	for _, k := range "gas" {
		tap(t, v, "key:"+string(k))
		draw()
	}
	if n := len(e.heard("search ")); n != 0 {
		t.Fatalf("asked on every key (%d)", n)
	}
	wait(t, "the search goes once the typing stops", func() bool { draw(); l := e.heard("search "); return len(l) == 1 && l[0] == "search 1 gas" })
	// A finger on the map under the search screen moves nothing.
	v.Touches([]finger{{8, 1000, 100}}, 1, 0)
	v.Touches([]finger{{8, 1000, 100}}, 0, 0)
	if n := len(e.heard("t ")); n != 0 {
		t.Fatalf("the map was touched under the search screen (%d)", n)
	}
	e.tell("r 1\tCorner Fuel\tMarket Street, 100\t800\nr 1\tFar Fuel\tState Street, 9\t4200\nresults 1 2 1")
	wait(t, "two results to touch", func() bool { draw(); return hasKey(v, "res:1") })

	// A result: the route is asked for by place and by name, and the screen goes back to the map.
	tap(t, v, "res:1")
	wait(t, "the route is asked for", func() bool { l := e.heard("route "); return len(l) == 1 && l[0] == "route 1\tFar Fuel" })
	e.tell("trip routing\tFar Fuel")
	wait(t, "finding a route: only Cancel", func() bool { draw(); return hasKey(v, "cancel") && !hasKey(v, "start") && !hasKey(v, "open") })
	e.tell("trip preview 4200 420\tFar Fuel")
	wait(t, "the route is offered", func() bool { draw(); return hasKey(v, "start") })
	tap(t, v, "start")
	wait(t, "go", func() bool { return len(e.heard("go")) == 1 })

	// On the way: the turn, what is left, the limit, and End.
	e.tell("trip navigating\tFar Fuel\nnav 2 0 290 4200 420\tNorth 3rd Street\nlimit 40.00")
	wait(t, "End, and no Search or Start", func() bool { draw(); return hasKey(v, "end") && !hasKey(v, "start") && !hasKey(v, "open") })
	_, g, have, limit := v.link.route()
	if !have || g.turn != 2 || g.toTurn != 290 || g.street != "North 3rd Street" || limit != 40 {
		t.Fatalf("the guidance as heard: %+v have=%v limit=%v", g, have, limit)
	}
	e.tell("trip arrived\tFar Fuel")
	wait(t, "arrived keeps End", func() bool { draw(); tr, _, _, _ := v.link.route(); return tr.state == "arrived" && hasKey(v, "end") })
	tap(t, v, "end")
	wait(t, "end", func() bool { return len(e.heard("end")) == 1 })
	e.tell("trip idle")
	wait(t, "Search again", func() bool { draw(); return hasKey(v, "open") })

	// A route that cannot be: said under the Search key, with no card.
	e.tell("trip error\tNo way there by road")
	wait(t, "the reason is kept to show", func() bool {
		draw()
		v.mu.Lock()
		defer v.mu.Unlock()
		return v.errText == "No way there by road"
	})
	if hasKey(v, "start") || !hasKey(v, "open") {
		t.Fatal("a failed route left a card up or took Search away")
	}
}

func TestTypingIsForACarThatIsNotMoving(t *testing.T) {
	e := startEngine(t)
	v := testView(t, e.dir)
	dst := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	now := time.Now()
	v.Draw(dst, now)
	wait(t, "size", func() bool { return len(e.heard("size ")) == 1 })
	e.put(color.NRGBA{30, 30, 30, 255})
	wait(t, "the Search key", func() bool { v.Draw(dst, now); return hasKey(v, "open") })
	tap(t, v, "open")
	v.Fix(true, testLat, testLon, 4, true, 3, false, 0, now)
	v.Draw(dst, now)
	if !hasKey(v, "key:q") || !hasKey(v, "cat:Gas") {
		t.Fatal("parked: there should be a keyboard and the categories")
	}
	v.Fix(true, testLat, testLon, 4, true, 40, true, 90, now)
	v.Draw(dst, now)
	if hasKey(v, "key:q") {
		t.Fatal("a keyboard while the car is moving")
	}
	if !hasKey(v, "cat:Gas") || !hasKey(v, "back") {
		t.Fatal("moving: the categories and the way back should still be there")
	}
	tap(t, v, "cat:Gas")
	wait(t, "a category searches at once", func() bool { v.Draw(dst, now); l := e.heard("search "); return len(l) == 1 && l[0] == "search 1 gas" })
}

func TestLengthsTimesAndLimitsAreSaidTheWayADriverReadsThem(t *testing.T) {
	for _, c := range []struct {
		m     int
		units string
		want  string
	}{
		{90, "imperial", "300 ft"}, {290, "imperial", "0.2 mi"}, {2400, "imperial", "1.5 mi"}, {40000, "imperial", "25 mi"},
		{90, "metric", "100 m"}, {290, "metric", "300 m"}, {2400, "metric", "2.4 km"}, {40000, "metric", "40 km"},
	} {
		if got := distanceText(c.m, c.units); got != c.want {
			t.Errorf("%d m in %s: %q, want %q", c.m, c.units, got, c.want)
		}
	}
	for s, want := range map[int]string{20: "1 min", 343: "6 min", 3600: "1 h 0 min", 5400: "1 h 30 min"} {
		if got := durationText(s); got != want {
			t.Errorf("%d s: %q, want %q", s, got, want)
		}
	}
	// What the engine gave for a 25 and a 55 mph road in the container: 40 and 88 km/h.
	for _, c := range []struct {
		kmh         float64
		units, want string
	}{{40, "imperial", "25"}, {88, "imperial", "55"}, {50, "metric", "50"}, {0, "imperial", ""}, {-1, "metric", ""}} {
		if got := limitText(c.kmh, c.units); got != c.want {
			t.Errorf("%.0f km/h in %s: %q, want %q", c.kmh, c.units, got, c.want)
		}
	}
}

func TestEveryTurnHasASign(t *testing.T) {
	lk := builtin()
	k := NewKit(t.TempDir())
	seen := map[int]int{}
	for turn := 0; turn <= 16; turn++ {
		img := image.NewRGBA(image.Rect(0, 0, 120, 120))
		turnGlyph(img, k, turn, 2, 60, 60, 104, lk.Accent, lk.Surface)
		n, left, right := 0, 0, 0
		for y := 0; y < 120; y++ {
			for x := 0; x < 120; x++ {
				if img.RGBAAt(x, y).A != 0 {
					n++
					if x < 50 {
						left++
					} else if x >= 70 {
						right++
					}
				}
			}
		}
		if n < 300 {
			t.Errorf("turn %d draws almost nothing (%d pixels)", turn, n)
		}
		seen[turn] = right - left
		if turnWords(turn, 2) == "" {
			t.Errorf("turn %d has no words", turn)
		}
	}
	// Right turns lean right and left turns left.
	for _, r := range []int{2, 3, 4, 16} {
		if seen[r] <= 0 {
			t.Errorf("turn %d (a right) does not lean right", r)
		}
	}
	for _, l := range []int{5, 6, 7, 15} {
		if seen[l] >= 0 {
			t.Errorf("turn %d (a left) does not lean left", l)
		}
	}
}

func TestTheEngineRestsWhenTheAppIsOffTheScreen(t *testing.T) {
	e := startEngine(t)
	v := testView(t, e.dir)
	dst := image.NewRGBA(image.Rect(0, 0, 640, 360))
	v.Draw(dst, time.Now())
	wait(t, "size", func() bool { return len(e.heard("size ")) == 1 })
	// A line that came up before the first draw has already said "rest": the
	// app was not on the screen then either.
	before := len(e.heard("active 0"))
	wait(t, "rest after the draws stop", func() bool { return len(e.heard("active 0")) == before+1 })
	woke := len(e.heard("active 1"))
	v.Draw(dst, time.Now())
	wait(t, "awake on the next draw", func() bool { return len(e.heard("active 1")) == woke+1 })
	if l := e.heard("active "); l[len(l)-1] != "active 1" {
		t.Fatalf("the last word while being drawn is %q", l[len(l)-1])
	}
}

func TestAPhoneAwayFromTheCarHoldsNoLineToTheEngine(t *testing.T) {
	e := startEngine(t)
	v := testView(t, e.dir)
	v.mu.Lock()
	v.hangUp = 2 * time.Second
	v.mu.Unlock()
	// Loaded but never shown: no call at all, whatever the receiver says.
	v.Fix(true, testLat, testLon, 4, true, 30, true, 90, time.Now())
	time.Sleep(400 * time.Millisecond)
	if n := len(e.heard("")); n != 0 {
		t.Fatalf("the engine was called by an app nobody has opened (%d lines)", n)
	}
	// Shown: the call, and the fix that came before it.
	dst := image.NewRGBA(image.Rect(0, 0, 640, 360))
	v.Draw(dst, time.Now())
	wait(t, "the call and the fix", func() bool { return len(e.heard("hello")) == 1 && len(e.heard("fix ")) == 1 })
	// Off the screen for good: the line drops, so the engine can leave.
	e.mu.Lock()
	conn := e.conn
	e.mu.Unlock()
	gone := make(chan struct{})
	go func() {
		// The stand-in's reader ends when the app hangs up; a second read sees it too.
		buf := make([]byte, 1)
		for {
			conn.SetReadDeadline(time.Now().Add(5 * time.Second))
			if _, err := conn.Read(buf); err != nil {
				close(gone)
				return
			}
		}
	}()
	select {
	case <-gone:
	case <-time.After(5 * time.Second):
		t.Fatal("the line was still held long after the app left the screen")
	}
	// And back on the screen: it calls again.
	v.Draw(dst, time.Now())
	wait(t, "a second call", func() bool { return len(e.heard("hello")) == 2 })
}

func TestWithNoEngineTheScreenSaysSoAndKeepsCalling(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "d4rkside")
	os.Mkdir(dir, 0o700)
	v := testView(t, dir)
	dst := image.NewRGBA(image.Rect(0, 0, 640, 360))
	v.Draw(dst, time.Now())
	lk := builtin()
	if got := dst.RGBAAt(5, 5); got != (color.RGBA{lk.Background.R, lk.Background.G, lk.Background.B, 255}) {
		t.Fatalf("no engine: the backdrop, got %v", got)
	}
	if len(v.keys) != 0 {
		t.Fatal("keys over a map that is not there")
	}
	// The engine arrives later: the app finds it without being told.
	ln, err := net.Listen("unix", filepath.Join(dir, "mapcore.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	got := make(chan string, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		line, _ := bufio.NewReader(c).ReadString('\n')
		got <- line
	}()
	select {
	case line := <-got:
		if line != "hello 1\n" {
			t.Fatalf("first words: %q", line)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("the app never called the engine that came up later")
	}
}

// With D4_MAPCORE set to a built d4rkside-mapcore (and its MWM_* settings in
// the environment), the real engine: a drive, and a frame that is a map.
func TestAgainstTheRealEngine(t *testing.T) {
	bin := os.Getenv("D4_MAPCORE")
	if bin == "" {
		t.Skip("D4_MAPCORE is not set")
	}
	run := t.TempDir()
	cmd := exec.Command(bin, "serve")
	cmd.Env = append(os.Environ(), "XDG_RUNTIME_DIR="+run)
	if os.Getenv("D4_MAPCORE_TRACE") != "" {
		cmd.Stderr = os.Stderr // first words only: no place is in it
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cmd.Process.Signal(syscall.SIGTERM); cmd.Wait() }()
	v := testView(t, filepath.Join(run, "d4rkside"))
	dst := image.NewRGBA(image.Rect(0, 0, 1920, 882))
	lat, lon := testLat, testLon
	now := time.Now()
	// A fix every third of a second, not faster: without a graphics chip the
	// engine draws a few frames a second, and it takes in one message a
	// frame when a frame is slow (frontend_renderer.cpp). Fed faster than it
	// draws, it falls behind by tens of seconds. The phone's chip drew 190.
	for i := 0; i < 24; i++ {
		lat += 0.0001
		lon += 0.0001
		v.Fix(true, lat, lon, 5, true, 50, true, 37, now)
		for k := 0; k < 3; k++ {
			now = time.Now()
			v.Draw(dst, now)
			time.Sleep(100 * time.Millisecond)
		}
	}
	colours := map[color.RGBA]int{}
	for y := 0; y < 882; y += 7 {
		for x := 0; x < 1920; x += 7 {
			colours[dst.RGBAAt(x, y)]++
		}
	}
	if len(colours) < 40 {
		t.Fatalf("the frame is not a map: %d colours in it", len(colours))
	}
	_, _, mode := v.link.state(now)
	if mode != modeRotate {
		t.Fatalf("the engine is not behind the car and turning with it: mode %d", mode)
	}
	out := os.Getenv("D4_FRAME")
	shot := func(name string) {
		if out != "" {
			savePNG(t, filepath.Join(out, name), dst)
		}
	}
	shot("mapview.png")

	// Parked: search, a route, and the way there, all by the keys on the glass.
	spin := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(40 * time.Second); time.Now().Before(end); time.Sleep(150 * time.Millisecond) {
			now = time.Now()
			v.Draw(dst, now)
			if ok() {
				return
			}
		}
		t.Fatalf("never happened: %s", what)
	}
	v.Fix(true, lat, lon, 5, true, 0, true, 37, time.Now())
	spin("the Search key", func() bool { return hasKey(v, "open") })
	tap(t, v, "open")
	spin("the keyboard", func() bool { return hasKey(v, "key:m") })
	for _, k := range "museum" {
		tap(t, v, "key:"+string(k))
	}
	spin("results", func() bool { return hasKey(v, "res:0") })
	spin("the whole list", func() bool { _, _, whole := v.link.found(); return whole })
	shot("mapview-search.png")
	tap(t, v, "res:0")
	spin("a route offered", func() bool { return hasKey(v, "start") })
	// The engine lets go of the car to show the whole route.
	began := time.Now()
	spin("the view leaves the car for the route", func() bool { _, _, m := v.link.state(time.Now()); return m == modeNotFollow })
	t.Logf("the view left the car %.1f s after the route was offered", time.Since(began).Seconds())
	for i := 0; i < 60; i++ { // and settles on it
		v.Draw(dst, time.Now())
		time.Sleep(33 * time.Millisecond)
	}
	shot("mapview-preview.png")
	tr, _, _, _ := v.link.route()
	if tr.state != "preview" || tr.metres <= 0 || tr.seconds <= 0 || tr.name == "" {
		t.Fatalf("the route as offered: %+v", tr)
	}
	tap(t, v, "start")
	spin("guidance", func() bool {
		tr, _, have, _ := v.link.route()
		return tr.state == "navigating" && have && hasKey(v, "end")
	})
	began = time.Now()
	spin("behind the car again, turning with it", func() bool { _, _, m := v.link.state(time.Now()); return m == modeRotate })
	t.Logf("behind the car %.1f s after Start", time.Since(began).Seconds())
	for i := 0; i < 90; i++ {
		if i%30 == 0 {
			v.Fix(true, lat, lon, 5, true, 30, true, 37, time.Now())
		}
		v.Draw(dst, time.Now())
		time.Sleep(33 * time.Millisecond)
	}
	shot("mapview-navigating.png")
	_, g, _, _ := v.link.route()
	if g.metres <= 0 || g.seconds <= 0 {
		t.Fatalf("the guidance: %+v", g)
	}
	tap(t, v, "end")
	spin("no route again", func() bool { tr, _, _, _ := v.link.route(); return tr.state == "idle" && hasKey(v, "open") })
}
