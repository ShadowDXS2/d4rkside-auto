package main

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// writeKit builds a kit like carkit.rs writes, into dir.
func writeKit(t *testing.T, dir, accent, mode string, wall bool) {
	t.Helper()
	os.MkdirAll(filepath.Join(dir, "icons"), 0o755)
	ic := image.NewRGBA(image.Rect(0, 0, 192, 192))
	for y := 0; y < 192; y++ {
		for x := 0; x < 192; x++ {
			dx, dy := x-96, y-96
			if dx*dx+dy*dy < 80*80 {
				ic.Set(x, y, color.NRGBA{R: uint8(x), G: 120, B: uint8(255 - y), A: 255})
			}
		}
	}
	put := func(name string, img image.Image) {
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		png.Encode(f, img)
		f.Close()
	}
	put("icons/maps.png", ic)
	put("icons/music.png", ic)
	wp := ""
	if wall {
		w := image.NewRGBA(image.Rect(0, 0, 1280, 720))
		for y := 0; y < 720; y++ {
			for x := 0; x < 1280; x++ {
				w.Set(x, y, color.NRGBA{R: uint8(x / 10), G: uint8(y / 8), B: 60, A: 255})
			}
		}
		put("wallpaper.png", w)
		wp = "wallpaper.png"
	}
	font := os.Getenv("PREVIEW_FONT")
	bg, ink := "#0c0d11", "#e2e6ee"
	if mode == "light" {
		bg, ink = "#f6f7fa", "#1a1c22"
	}
	json := `{"version":1,"mode":"` + mode + `","dark":` + map[bool]string{true: "true", false: "false"}[mode != "light"] +
		`,"background":"` + bg + `","surface":"#1a1c22","surface_high":"#24272f","track":"#33373f","outline":"#505562",` +
		`"ink":"` + ink + `","dim_ink":"#8c93a1","accent":"` + accent + `","on_accent":"#ffffff","accent_soft":"#3a1d1d",` +
		`"radius":16,"tile_opacity":60,"panel_opacity":85,"font":"` + font + `","wallpaper":"` + wp + `","icons":["maps","music"]}`
	os.WriteFile(filepath.Join(dir, "status.json"), []byte(`{"cellular": 3, "tech": "5G", "carrier": "Carrier", "wifi": 4, "battery": 81, "charging": false}`), 0o644)
	os.WriteFile(filepath.Join(dir, "palette.json"), []byte(json), 0o644)
}

func frame(s *Shell, at time.Time) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	s.Draw(dst, at)
	return dst
}

func newShell(t *testing.T, dir string) *Shell {
	s := New(1280, 720, dir)
	for _, a := range []struct{ id, name string }{{"maps", "Maps"}, {"music", "Music"}, {"settings", "Settings"}, {"sats", "Satellites"}, {"shells", "Shells"}} {
		s.Add(&App{ID: a.id, Name: a.name})
	}
	return s
}

func TestKitColoursReachTheScreen(t *testing.T) {
	dir := t.TempDir()
	writeKit(t, dir, "#ff2020", "dark", false)
	s := newShell(t, dir)
	img := frame(s, time.Now())
	// The rail's home tile is lit with accent_soft; the backdrop is the kit's.
	if c := img.RGBAAt(1279, 719); c.R != 0x0c || c.G != 0x0d || c.B != 0x11 {
		t.Fatalf("backdrop %v, want the kit's background", c)
	}
	if os.Getenv("PREVIEW") != "" {
		save(t, img, "dark")
	}
}

func TestAReloadedKitIsWorn(t *testing.T) {
	dir := t.TempDir()
	writeKit(t, dir, "#ff2020", "dark", false)
	s := newShell(t, dir)
	now := time.Now()
	frame(s, now)
	writeKit(t, dir, "#20ff20", "light", true)
	future := time.Now().Add(time.Second)
	os.Chtimes(filepath.Join(dir, "palette.json"), future, future)
	s.kit.poll()
	img := frame(s, now.Add(3*time.Second))
	if c := img.RGBAAt(1279, 719); c.R == 0x0c && c.G == 0x0d {
		t.Fatalf("still the old backdrop %v after the kit changed", c)
	}
	if os.Getenv("PREVIEW") != "" {
		save(t, img, "light-wall")
	}
}

func TestNoKitIsTheBuiltInLook(t *testing.T) {
	s := newShell(t, t.TempDir())
	img := frame(s, time.Now())
	if c := img.RGBAAt(1279, 719); c.R != 0x0c {
		t.Fatalf("backdrop %v", c)
	}
}

func TestTapOpensAndRailComesBack(t *testing.T) {
	dir := t.TempDir()
	writeKit(t, dir, "#ff2020", "dark", false)
	s := newShell(t, dir)
	opened := false
	s.byID["maps"].resume = func() { opened = true }
	frame(s, time.Now())
	area := image.Rect(railWidth(1280, 720), 0, 1280, 720)
	c := cells(area, 720, 5)[0]
	pt := c.tile.Min.Add(image.Pt(c.tile.Dx()/2, c.tile.Dy()/2))
	s.Touch(pt.X, pt.Y, 1)
	s.Touch(pt.X, pt.Y, 0)
	if s.fg != "maps" || !opened {
		t.Fatalf("tap on Maps opened %q (resumed %v)", s.fg, opened)
	}
	if len(s.recent) != 1 || s.recent[0] != "maps" {
		t.Fatalf("recent %v", s.recent)
	}
	home, _ := railSlots(1280, 720, 1)
	hp := home.Min.Add(image.Pt(5, 5))
	s.Touch(hp.X, hp.Y, 1)
	s.Touch(hp.X, hp.Y, 0)
	if s.fg != "" {
		t.Fatalf("home did not go home: %q", s.fg)
	}
	if os.Getenv("PREVIEW") != "" {
		s.Notify("Messages", "Navigation is ready", nil, time.Now())
		save(t, frame(s, time.Now()), "banner")
	}
}

func TestTheRailIsSolidBesideAnApp(t *testing.T) {
	dir := t.TempDir()
	writeKit(t, dir, "#ff2020", "dark", true)
	s := newShell(t, dir)
	surface := color.RGBA{R: 0x1a, G: 0x1c, B: 0x22, A: 0xff}
	// A corner of the rail with nothing drawn on it.
	at := image.Pt(2, 717)

	home := frame(s, time.Now()).RGBAAt(at.X, at.Y)
	if home == surface {
		t.Fatalf("on the home screen the rail should let the wallpaper through, and is the bare surface %v", home)
	}
	s.mu.Lock()
	s.fg = "maps"
	s.mu.Unlock()
	beside := frame(s, time.Now()).RGBAAt(at.X, at.Y)
	if beside != surface {
		t.Fatalf("beside an app the rail is %v, want the solid surface %v", beside, surface)
	}
}

func TestKitNamesStayInTheKit(t *testing.T) {
	for _, bad := range []string{"../x", "a/b", "", strings.Repeat("a", 65)} {
		if safeName(bad) {
			t.Fatalf("%q accepted", bad)
		}
	}
}

func save(t *testing.T, img image.Image, name string) {
	out := filepath.Join(os.Getenv("PREVIEW"), name+".png")
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	png.Encode(f, img)
	f.Close()
}

// fingerApp records what an app is handed.
type fingerApp struct {
	one  [][3]int
	many [][]int32
}

func (f *fingerApp) touch(x, y, action int) { f.one = append(f.one, [3]int{x, y, action}) }
func (f *fingerApp) touches(pts []int32, action, index int) {
	f.many = append(f.many, append([]int32{int32(action), int32(index)}, pts...))
}

func TestAnAppThatTakesFingersGetsEveryOne(t *testing.T) {
	s := New(1280, 720, t.TempDir())
	got := &fingerApp{}
	s.Add(&App{ID: "maps", Name: "Maps", touch: got.touch, touches: got.touches})
	s.open("maps")
	rw := int32(railWidth(1280, 720))
	s.Touches([]int32{0, 600, 300}, 1, 0)
	s.Touches([]int32{0, 600, 300, 1, 800, 320}, 1, 1)
	s.Touches([]int32{0, 580, 300, 1, 830, 320}, 2, 0)
	s.Touches([]int32{0, 580, 300, 1, 830, 320}, 0, 1)
	s.Touches([]int32{0, 580, 300}, 0, 0)
	if len(got.one) != 0 {
		t.Fatalf("the single-finger call was used as well: %v", got.one)
	}
	if len(got.many) != 5 {
		t.Fatalf("%d events, want 5: %v", len(got.many), got.many)
	}
	// In the app's own pixels, which start right of the rail.
	if e := got.many[1]; len(e) != 8 || e[0] != 1 || e[1] != 1 || e[3] != 600-rw || e[6] != 800-rw || e[7] != 320 {
		t.Fatalf("second finger down: %v", e)
	}
	// The next gesture is a new one: it starts on the rail and is the shell's.
	s.Touches([]int32{0, 10, 40}, 1, 0)
	s.Touches([]int32{0, 10, 40}, 0, 0)
	if len(got.many) != 5 {
		t.Fatalf("a touch on the rail reached the app: %v", got.many[5:])
	}
}

func TestAOneFingerAppFollowsTheFirstFinger(t *testing.T) {
	s := New(1280, 720, t.TempDir())
	got := &fingerApp{}
	s.Add(&App{ID: "music", Name: "Music", touch: got.touch})
	s.open("music")
	rw := railWidth(1280, 720)
	s.Touches([]int32{4, 600, 300}, 1, 0)
	s.Touches([]int32{4, 600, 300, 7, 800, 320}, 1, 1) // a second finger: not its business
	s.Touches([]int32{4, 610, 305, 7, 830, 320}, 2, 0)
	s.Touches([]int32{4, 610, 305, 7, 830, 320}, 0, 1) // the second lifts
	s.Touches([]int32{4, 610, 305}, 0, 0)
	want := [][3]int{{600 - rw, 300, 1}, {610 - rw, 305, 2}, {610 - rw, 305, 0}}
	if len(got.one) != len(want) {
		t.Fatalf("%v, want %v", got.one, want)
	}
	for i := range want {
		if got.one[i] != want[i] {
			t.Fatalf("%v, want %v", got.one, want)
		}
	}
}

func TestTheRailStillWorksFromFingers(t *testing.T) {
	s := newShell(t, t.TempDir())
	s.open("maps")
	x, y := 0, 0
	rw := railWidth(1280, 720)
	for yy := 0; yy < 720 && x == 0; yy += 4 {
		if s.railHit(rw/2, yy) == "home" {
			x, y = rw/2, yy
		}
	}
	if x == 0 {
		t.Skip("no home key on the rail")
	}
	s.Touches([]int32{0, int32(x), int32(y)}, 1, 0)
	s.Touches([]int32{0, int32(x), int32(y)}, 0, 0)
	s.mu.Lock()
	fg := s.fg
	s.mu.Unlock()
	if fg != "" {
		t.Fatalf("home on the rail left %q in front", fg)
	}
}
